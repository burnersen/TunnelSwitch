// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

//go:build linux

// The setup of the server against the real OpenSSH. It makes users and
// changes the SSH server of this machine, so it only runs where that is
// wanted: as root with TUNNELSWITCH_TEST_SSHD=1 (the CI, a container).
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const sshdExtra = "/etc/ssh/sshd_config.d/00-tunnelswitch-test.conf"

func sh(t *testing.T, command string) string {
	t.Helper()
	out, err := exec.Command("sh", "-c", command).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", command, err, out)
	}
	return string(out)
}

// realSSHD starts the server of the machine with extra settings.
func realSSHD(t *testing.T, extra string) int {
	t.Helper()
	port := freeTCPPort(t)
	keys := t.TempDir()
	if err := os.Chmod(keys, 0o755); err != nil {
		t.Fatal(err)
	}
	conf := fmt.Sprintf("Port %d\nListenAddress 127.0.0.1\nPasswordAuthentication yes\nPermitRootLogin prohibit-password\n%s\n", port, extra)
	if err := os.WriteFile(sshdExtra, []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}
	sh(t, "mkdir -p /run/sshd && ssh-keygen -A")
	cmd := exec.Command("/usr/sbin/sshd", "-D", "-e")
	log := &strings.Builder{}
	cmd.Stderr = log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		os.Remove(sshdExtra)
		if t.Failed() {
			t.Log("sshd:\n" + log.String())
		}
	})
	for range 100 {
		if c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
			c.Close()
			return port
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("sshd does not start")
	return 0
}

func TestRealServer(t *testing.T) {
	if os.Getenv("TUNNELSWITCH_TEST_SSHD") == "" || os.Getuid() != 0 {
		t.Skip("needs root and TUNNELSWITCH_TEST_SSHD=1: it makes users on this machine")
	}
	clean := func() {
		for _, u := range []string{"tsadmin", "tsplain", tunnelUserName} {
			_ = exec.Command("userdel", "-r", u).Run() // may not exist
		}
		os.RemoveAll("/var/lib/tunnelswitch")
		os.Remove("/etc/sudoers.d/tsadmin")
	}
	clean()
	t.Cleanup(clean)
	// -k: GitHub's runners hold gigabytes in /etc/skel, which a new home gets.
	sh(t, "useradd -m -k "+t.TempDir()+" -s /bin/bash tsadmin && useradd -m -k "+t.TempDir()+" -s /bin/bash tsplain && printf \"tsadmin:ad min'x\\ntsplain:plain1\\n\" | chpasswd")
	sh(t, "echo 'tsadmin ALL=(ALL) ALL' > /etc/sudoers.d/tsadmin && chmod 440 /etc/sudoers.d/tsadmin")
	rootKeys := filepath.Join(t.TempDir(), "root_keys")
	rootKey, rootPub, err := newKeyPair("root")
	if err != nil {
		t.Fatal(err)
	}
	// StrictModes looks at every folder above; /tmp may be open to all.
	if err := os.WriteFile(rootKeys, []byte(rootPub+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rootKeysPlace := "/etc/ssh/ts_test_root_keys"
	sh(t, "cp "+rootKeys+" "+rootKeysPlace)
	t.Cleanup(func() { os.Remove(rootKeysPlace) })
	rootLine := "Match User root\n  AuthorizedKeysFile " + rootKeysPlace + "\nMatch all"

	admin := typedLogin{User: "tsadmin", Password: "ad min'x"}
	root := typedLogin{User: "root", Key: string(rootKey)}
	ctx := context.Background()
	site := newTestServer(t).site("from the server ")
	siteAddr := site.Listener.Addr().String()

	add := func(a *app, port int, l typedLogin) (server, error) {
		p, err := a.probe(ctx, "127.0.0.1", port)
		if err != nil {
			t.Fatal(err)
		}
		s, _, err := a.addServer(ctx, "real", p.Host, p.Port, p.Key, loginRequest{Way: wayTunnelUser, Login: l, Others: othersKeep})
		return s, err
	}
	use := func(t *testing.T, a *app, s server) {
		t.Helper()
		if err := a.store.edit(s.ID, func(e *server) { e.ProxyPort = freeTCPPort(t) }); err != nil {
			t.Fatal(err)
		}
		s, _ = a.store.server(s.ID)
		if err := a.connect(s.ID, false); err != nil {
			t.Fatal(err)
		}
		waitState(t, a, s.ID, stateOn)
		if _, body, err := read(through(t, "socks5", s.ProxyPort), "http://"+siteAddr+"/"); err != nil || body != "from the server /" {
			t.Fatalf("%q %v", body, err)
		}
	}

	t.Run("setup with sudo and with root, remove", func(t *testing.T) {
		port := realSSHD(t, rootLine)
		a, b := testApp(t), testApp(t)
		first, err := add(a, port, admin)
		if err != nil {
			t.Fatal(err)
		}
		if first.User != tunnelUserName || !first.TunnelUser || first.AdminUser != "tsadmin" || terminalUser(first) != "tsadmin" {
			t.Fatalf("%+v", first)
		}
		if strings.Contains(sh(t, "cat "+a.paths.ConfigFile), "ad min") {
			t.Error("the password of the administrator was saved")
		}
		use(t, a, first)
		second, err := add(b, port, root) // another computer, the same server
		if err != nil {
			t.Fatal(err)
		}
		use(t, b, second)
		use(t, a, first) // still welcome

		// The key may tunnel and nothing else.
		l, err := a.loginOf(first)
		if err != nil {
			t.Fatal(err)
		}
		c, err := dialSSH(ctx, first.Host, first.Port, first.HostKey, l)
		if err != nil {
			t.Fatal(err)
		}
		if out, _, err := runRemote(ctx, c, "id", ""); err == nil || strings.Contains(out, "uid=") {
			t.Errorf("the tunnel user runs commands: %q", out)
		}
		c.Close()
		if _, err := dialSSH(ctx, first.Host, first.Port, first.HostKey, login{User: tunnelUserName, Password: "*"}); err == nil {
			t.Error("the tunnel user signs in with a password")
		}

		if err := a.cleanServer(ctx, first.ID, admin); err != nil {
			t.Fatal(err)
		}
		use(t, b, second) // the other key stays
		if err := b.cleanServer(ctx, second.ID, root); err != nil {
			t.Fatal(err)
		}
		if exec.Command("id", tunnelUserName).Run() == nil {
			t.Error("the user is still there without a key")
		}
		if _, err := os.Stat("/var/lib/tunnelswitch"); err == nil {
			t.Error("its folder is still there")
		}
	})

	// The files of TunnelSwitch are gone and the server is added again: the
	// old key goes, those of other places and other entries stay.
	t.Run("a second setup clears up", func(t *testing.T) {
		port := realSSHD(t, rootLine)
		file := "/var/lib/tunnelswitch/.ssh/authorized_keys"
		a, other := testApp(t), testApp(t)
		elsewhere, err := add(other, port, admin)
		if err != nil {
			t.Fatal(err)
		}
		lost, err := add(a, port, admin)
		if err != nil {
			t.Fatal(err)
		}
		// One of 0.1.0-beta.1, without a place, and one somebody put in by hand.
		sh(t, "printf 'restrict,port-forwarding ssh-ed25519 AAAA tunnelswitch-0123456789ab\nssh-ed25519 BBBB me@home\n' >> "+file)
		if err := a.removeServer(lost.ID); err != nil {
			t.Fatal(err)
		}
		first, err := add(a, port, root)
		if err != nil {
			t.Fatal(err)
		}
		twice, err := add(a, port, admin) // the same server a second time
		if err != nil {
			t.Fatal(err)
		}
		keys := sh(t, "cat "+file)
		if strings.Contains(keys, markOf(lost.ID)) {
			t.Error("the lost key is still there")
		}
		for _, want := range []string{markOf(elsewhere.ID), markOf(first.ID), markOf(twice.ID), "tunnelswitch-0123456789ab", "me@home"} {
			if strings.Count(keys, want) != 1 {
				t.Errorf("%s: %d times\n%s", want, strings.Count(keys, want), keys)
			}
		}
		use(t, other, elsewhere)
		use(t, a, first)
		use(t, a, twice)
		a.closeAll()
		other.closeAll()
		sh(t, "pkill -u tunnelswitch; sleep 0.5; userdel tunnelswitch && rm -rf /var/lib/tunnelswitch")
	})

	// The user is asked about the keys of other computers before anything
	// changes, and "delete" leaves only this one.
	t.Run("other computers have access", func(t *testing.T) {
		port := realSSHD(t, rootLine)
		file := "/var/lib/tunnelswitch/.ssh/authorized_keys"
		a, other := testApp(t), testApp(t)
		old, err := add(other, port, admin)
		if err != nil {
			t.Fatal(err)
		}
		use(t, other, old)
		sh(t, "printf 'restrict,port-forwarding ssh-ed25519 AAAA tunnelswitch-0123456789ab\nssh-ed25519 BBBB me@home\n' >> "+file)
		before := sh(t, "cat "+file)

		ask := func(others string) (server, error) {
			s, _, err := a.addServer(ctx, "real", old.Host, old.Port, old.HostKey, loginRequest{Way: wayTunnelUser, Login: admin, Others: others})
			return s, err
		}
		_, err = ask("")
		var question *othersError
		if !errors.As(err, &question) {
			t.Fatal("not asked:", err)
		}
		host, _ := os.Hostname()
		if l := question.list; len(l) != 2 || l[0].Date != time.Now().Format("2006-01-02") || !strings.Contains(labelOf(host, time.Now()), l[0].Computer) || l[0].Computer == "" || l[1] != (otherKey{}) {
			t.Errorf("%+v", l)
		}
		if after := sh(t, "cat "+file); after != before || len(a.store.get().Servers) != 0 {
			t.Error("the question changed something:\n" + after)
		}

		mine, err := ask(othersRemove)
		if err != nil {
			t.Fatal(err)
		}
		if keys := sh(t, "cat "+file); strings.Count(keys, "tunnelswitch-") != 1 || !strings.Contains(keys, markOf(mine.ID)) || !strings.Contains(keys, "me@home") {
			t.Error(keys)
		}
		use(t, a, mine)
		if v := waitState(t, other, old.ID, stateError); !errors.Is(v.Err, errAuth) {
			t.Errorf("the other computer: %v", v.Err)
		}
		// Asked no more when only the own one is there.
		if _, err := a.changeLogin(ctx, mine.ID, loginRequest{Way: wayTunnelUser, Login: root}); err != nil {
			t.Error(err)
		}
		a.closeAll()
		sh(t, "pkill -u tunnelswitch; sleep 0.5; userdel tunnelswitch && rm -rf /var/lib/tunnelswitch")
	})

	t.Run("no right to set up", func(t *testing.T) {
		port := realSSHD(t, rootLine)
		a := testApp(t)
		if _, err := add(a, port, typedLogin{User: "tsplain", Password: "plain1"}); err == nil || !strings.Contains(err.Error(), "may not use sudo") {
			t.Error(err)
		}
		if _, err := add(a, port, typedLogin{User: "root", Password: "x"}); err == nil || !strings.Contains(err.Error(), "wrong") {
			t.Error(err)
		}
		if exec.Command("id", tunnelUserName).Run() == nil || len(a.store.get().Servers) != 0 {
			t.Error("something was left behind")
		}
	})

	t.Run("run by hand", func(t *testing.T) {
		port := realSSHD(t, rootLine)
		a := testApp(t)
		p, err := a.probe(ctx, "127.0.0.1", port)
		if err != nil {
			t.Fatal(err)
		}
		s, script, err := a.addServer(ctx, "", p.Host, p.Port, p.Key, loginRequest{Way: wayPaste})
		if err != nil {
			t.Fatal(err)
		}
		if out := sh(t, script); !strings.Contains(out, "TS:ok") {
			t.Fatal(out)
		}
		use(t, a, s)
		if err := a.cleanServer(ctx, s.ID, admin); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("server lets only some in", func(t *testing.T) {
		port := realSSHD(t, "AllowUsers tsadmin root\n"+rootLine)
		_, err := add(testApp(t), port, admin)
		if err == nil || !strings.Contains(err.Error(), "only lets certain users in") {
			t.Fatal(err)
		}
		if exec.Command("id", tunnelUserName).Run() == nil {
			t.Error("a user that is of no use was left behind")
		}
	})

	t.Run("server forbids tunnels, or passwords", func(t *testing.T) {
		port := realSSHD(t, "AllowTcpForwarding no\n"+rootLine)
		if _, err := add(testApp(t), port, admin); err == nil || !strings.Contains(err.Error(), "allows no tunnels") {
			t.Fatal(err)
		}
	})
	t.Run("server takes no passwords", func(t *testing.T) {
		port := realSSHD(t, rootLine+"\nKbdInteractiveAuthentication no\nMatch User tsadmin\n  PasswordAuthentication no\nMatch all")
		if _, err := add(testApp(t), port, admin); err == nil || !strings.Contains(err.Error(), "does not accept a password") {
			t.Fatal(err)
		}
	})
}
