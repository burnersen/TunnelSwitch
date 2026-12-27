// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// The tunnel user on the server: made once with an administrator's login
// (root, or somebody who may use sudo), after that only its key is needed.
// It has no password, no shell, and its key may only tunnel.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	tunnelUserName = "tunnelswitch"
	setupTimeout   = 90 * time.Second
	// setupOutputMax: what is read from the server at most.
	setupOutputMax = 64 << 10
)

// setupScript makes the user and puts in the key @KEY@. It can run again:
// a key with the same mark @MARK@ is replaced. So is one from this place
// (@PLACE@) that is not in its list any more (@KEEP@): left behind by a
// TunnelSwitch whose files are gone. Other keys TunnelSwitch made (another
// computer, an earlier Windows) are up to the user, @OTHERS@: "ask" names
// them and changes nothing, "remove" takes them out and ends their
// connections, "keep" leaves them. Keys somebody put in by hand always stay.
// The folder belongs to root, so the user cannot give itself more rights.
const setupScript = `set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
user=tunnelswitch
home=/var/lib/tunnelswitch
file=$home/.ssh/authorized_keys
if [ "$(id -u)" != 0 ]; then echo "TS:notroot"; exit 1; fi
if id "$user" >/dev/null 2>&1; then
  if [ "$(getent passwd "$user" | cut -d: -f6)" != "$home" ]; then echo "TS:foreign"; exit 1; fi
  others=
  if [ -f "$file" ]; then
    others=$(grep -E " tunnelswitch-[0-9a-f]+( .*)?\$" "$file" | grep -vE " (@MARK@|@MARK@ .*|@PLACE@)\$" || true)
  fi
  if [ -n "$others" ] && [ "@OTHERS@" = ask ]; then
    echo "$others" | sed "s/^.* tunnelswitch-/TS:other tunnelswitch-/"
    echo "TS:ask"
    exit 0
  fi
else
  shell=/usr/sbin/nologin
  [ -x "$shell" ] || shell=/bin/false
  useradd --system --user-group --no-create-home --home-dir "$home" --shell "$shell" "$user"
  usermod -p "*" "$user"
fi
mkdir -p "$home/.ssh"
touch "$file"
drop="@MARK@|@MARK@ .*|@PLACE@"
if [ "@OTHERS@" = remove ]; then drop="tunnelswitch-[0-9a-f]+|tunnelswitch-[0-9a-f]+ .*"; fi
{
  grep -vE " ($drop)\$" "$file" || true
  grep -E " (@KEEP@) (.* )?@PLACE@\$" "$file" || true
  echo "restrict,port-forwarding @KEY@ @MARK@ @LABEL@ @PLACE@"
} >"$file.new"
chown -R root:root "$home"
chmod 755 "$home" "$home/.ssh"
chmod 644 "$file.new"
mv -f "$file.new" "$file"
if [ "@OTHERS@" = remove ]; then pkill -u "$user" || true; fi
if command -v restorecon >/dev/null 2>&1; then restorecon -R "$home" || true; fi
conf=$(sshd -T -C "user=$user,host=x,addr=127.0.0.1" 2>/dev/null || sshd -T 2>/dev/null || true)
echo "$conf" | grep -iE "^(allowusers|allowgroups|denyusers|denygroups|allowtcpforwarding|pubkeyauthentication|authorizedkeysfile) " | sed "s/^/TS:conf /" || true
echo "TS:ok"
`

// removeScript takes the key out again, and the user when no key is left.
const removeScript = `set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
user=tunnelswitch
home=/var/lib/tunnelswitch
if [ "$(id -u)" != 0 ]; then echo "TS:notroot"; exit 1; fi
if ! id "$user" >/dev/null 2>&1; then echo "TS:ok"; exit 0; fi
if [ "$(getent passwd "$user" | cut -d: -f6)" != "$home" ]; then echo "TS:foreign"; exit 1; fi
file=$home/.ssh/authorized_keys
if [ -f "$file" ]; then
  { grep -vE " @MARK@( |\$)" "$file" || true; } >"$file.new"
  chmod 644 "$file.new"
  mv -f "$file.new" "$file"
fi
if [ ! -s "$file" ]; then
  pkill -u "$user" || true
  sleep 1
  userdel "$user"
  rm -rf /var/lib/tunnelswitch
fi
echo "TS:ok"
`

func markOf(id string) string { return "tunnelswitch-" + id }

// reScriptKey: only what a public key line may hold gets into the script.
var reScriptKey = regexp.MustCompile(`^[a-z0-9@.-]+ [A-Za-z0-9+/=]+$`)

var reScriptID = regexp.MustCompile(`^[0-9a-f]+$`)

// origin says where a key comes from: the place (computer, account and
// folder of the settings), a label people can read, and the servers in the
// list there.
type origin struct {
	place string
	label string
	ids   []string
}

// What to do with the other keys TunnelSwitch made on this server.
const (
	othersAsk    = "ask"
	othersRemove = "remove"
	othersKeep   = "keep"
)

// othersError: there are some, and the user has to say what becomes of them.
type othersError struct{ list []otherKey }

type otherKey struct {
	Computer string `json:"computer"` // "" for one of 0.1.0-beta.1
	Date     string `json:"date"`     // 2026-12-27
}

func (e *othersError) Error() string {
	return fmt.Sprintf("the server has %d other keys of TunnelSwitch", len(e.list))
}

var reLabel = regexp.MustCompile(`^on-([A-Za-z0-9-]*)-([0-9]{4}-[0-9]{2}-[0-9]{2})$`)

func labelOf(host string, now time.Time) string {
	host = regexp.MustCompile(`[^A-Za-z0-9-]+`).ReplaceAllString(host, "-")
	return "on-" + host[:min(len(host), 32)] + now.Format("-2006-01-02")
}

func readOthers(out string) (list []otherKey) {
	for _, line := range strings.Split(out, "\n") {
		rest, found := strings.CutPrefix(line, "TS:other ")
		if !found {
			continue
		}
		var k otherKey
		for _, word := range strings.Fields(rest) {
			if m := reLabel.FindStringSubmatch(word); m != nil {
				k = otherKey{m[1], m[2]}
			}
		}
		list = append(list, k)
	}
	return list
}

func (a *app) origin() origin {
	host, _ := os.Hostname() // ignore: without a name the rest still tells
	sum := sha256.Sum256([]byte(strings.Join([]string{machineID(), host, a.paths.ConfigFile}, "\x00")))
	o := origin{place: hex.EncodeToString(sum[:6]), label: labelOf(host, time.Now())}
	for _, s := range a.store.get().Servers {
		o.ids = append(o.ids, s.ID)
	}
	return o
}

func fillSetup(publicKey, id string, from origin, others string) (string, error) {
	if others != othersAsk && others != othersRemove && others != othersKeep {
		return "", fmt.Errorf("unknown answer %q", others)
	}
	keep := []string{"none"}
	for _, other := range from.ids {
		if !reScriptID.MatchString(other) {
			return "", errors.New("an ID does not fit into the script")
		}
		if other != id {
			keep = append(keep, markOf(other))
		}
	}
	if !reScriptKey.MatchString(publicKey) || !reScriptID.MatchString(id) || !reScriptID.MatchString(from.place) || !reLabel.MatchString(from.label) {
		return "", errors.New("the key does not fit into the script")
	}
	return strings.NewReplacer("@KEY@", publicKey, "@MARK@", markOf(id), "@PLACE@", "from-"+from.place, "@KEEP@", strings.Join(keep, "|"), "@LABEL@", from.label, "@OTHERS@", others).Replace(setupScript), nil
}

func fillRemove(id string) (string, error) {
	if !reScriptID.MatchString(id) {
		return "", errors.New("the ID does not fit into the script")
	}
	return strings.ReplaceAll(removeScript, "@MARK@", markOf(id)), nil
}

// pasteBlock is the setup for people who prefer to run it themselves.
func pasteBlock(script string) string {
	return "sudo sh <<'TUNNELSWITCH'\n" + script + "TUNNELSWITCH\n"
}

// runAsRoot runs a script on the server, with sudo unless the user is root.
func runAsRoot(ctx context.Context, client *ssh.Client, l login, script string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	uid, _, err := runRemote(ctx, client, "id -u", "")
	if err != nil {
		return "", userError(err, "The server runs no commands for %s", "Use root, or a user who may use sudo.", l.User)
	}
	command, input := "sh -c "+shellQuote(script), ""
	if strings.TrimSpace(uid) != "0" {
		// -k: the password is asked for in any case, so a wrong one shows.
		command, input = "sudo -k -S -p '' "+command, l.Password+"\n"
		if l.Password == "" {
			command, input = "sudo -n sh -c "+shellQuote(script), ""
		}
	}
	out, errOut, err := runRemote(ctx, client, command, input)
	switch {
	case ctx.Err() != nil:
		return "", userError(ctx.Err(), "The server took too long", "Try again.")
	case strings.Contains(out, "TS:foreign"):
		return "", userError(err, "The server already has another user called tunnelswitch", "TunnelSwitch does not touch it. Use an existing login instead.")
	case strings.Contains(out, "TS:notroot"), err != nil && !strings.Contains(out, "TS:") && input != "" || err != nil && strings.Contains(command, "sudo -n"):
		return "", userError(fmt.Errorf("%w: %s", errOr(err), firstLine(errOut)), "%s may not use sudo on the server, or the password is wrong", "Use root, or a user who may use sudo.", l.User)
	case err == nil && strings.Contains(out, "TS:ask"):
		return "", &othersError{readOthers(out)}
	case err != nil || !strings.Contains(out, "TS:ok"):
		return "", userError(fmt.Errorf("%w: %s", errOr(err), firstLine(errOut)), "Setting up the server failed: %s", "Nothing else on the server was changed. The log has the details.", firstLine(errOut))
	}
	return out, nil
}

func errOr(err error) error {
	if err == nil {
		return errors.New("the script did not finish")
	}
	return err
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return shorten(line, 200)
}

// shellQuote makes one word for sh out of any text.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func runRemote(ctx context.Context, client *ssh.Client, command, input string) (stdout, stderr string, err error) {
	s, err := client.NewSession()
	if err != nil {
		return "", "", err
	}
	defer s.Close()
	stop := context.AfterFunc(ctx, func() { s.Close() })
	defer stop()
	var out, errOut limitedBuffer
	s.Stdout, s.Stderr, s.Stdin = &out, &errOut, strings.NewReader(input)
	err = s.Run(command)
	return out.String(), errOut.String(), err
}

type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := setupOutputMax - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

var _ io.Writer = (*limitedBuffer)(nil)

// setupTunnelUser makes the user and proves that its key works.
func setupTunnelUser(ctx context.Context, s server, from origin, others string, admin login, private []byte, public string) error {
	script, err := fillSetup(public, s.ID, from, others)
	if err != nil {
		return err
	}
	client, err := dialSSH(ctx, s.Host, s.Port, s.HostKey, admin)
	if err != nil {
		return err
	}
	defer client.Close()
	out, err := runAsRoot(ctx, client, admin, script)
	if err != nil {
		return err
	}
	if err := provesItself(ctx, s, private, out); err != nil {
		// Leave nothing behind that is of no use.
		if undo, undoErr := fillRemove(s.ID); undoErr == nil {
			_, _ = runAsRoot(ctx, client, admin, undo) // ignore: the first error is the one that counts
		}
		return err
	}
	return nil
}

// provesItself signs in with the new key and asks for a connection.
func provesItself(ctx context.Context, s server, private []byte, out string) error {
	signer, err := ssh.ParsePrivateKey(private)
	if err != nil {
		return err
	}
	test, err := dialSSH(ctx, s.Host, s.Port, s.HostKey, login{User: tunnelUserName, Signer: signer})
	if err != nil {
		if errors.Is(err, errAuth) {
			return explainConf(err, out)
		}
		return err
	}
	defer test.Close()
	return mayForward(ctx, test, s.Port)
}

// explainConf: the user is there, but the server does not let it in. The
// settings the script brought along usually say why.
func explainConf(err error, out string) error {
	for _, line := range strings.Split(out, "\n") {
		conf, found := strings.CutPrefix(line, "TS:conf ")
		if !found {
			continue
		}
		key, value, _ := strings.Cut(strings.TrimSpace(conf), " ")
		switch key = strings.ToLower(key); {
		case key == "pubkeyauthentication" && value == "no":
			return userError(err, "The server accepts no keys", "In its /etc/ssh/sshd_config PubkeyAuthentication must be yes.")
		case strings.HasPrefix(key, "allow") && key != "allowtcpforwarding", strings.HasPrefix(key, "deny"):
			return userError(err, "The server only lets certain users in (%s)", "Add tunnelswitch to this line in its /etc/ssh/sshd_config, restart SSH there and try again.", firstLine(conf))
		}
	}
	return userError(err, "The new user was made, but the server does not let it in", "Look into the log of the SSH server, usually with: journalctl -u ssh")
}

// removeTunnelUser undoes setupTunnelUser.
func removeTunnelUser(ctx context.Context, s server, admin login) error {
	script, err := fillRemove(s.ID)
	if err != nil {
		return err
	}
	client, err := dialSSH(ctx, s.Host, s.Port, s.HostKey, admin)
	if err != nil {
		return err
	}
	defer client.Close()
	_, err = runAsRoot(ctx, client, admin, script)
	return err
}
