// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// One SSH connection: reaching the server, making sure it is the right one,
// signing in. What goes wrong becomes a sentence the user can act on.
package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	dialTimeout      = 15 * time.Second
	handshakeTimeout = 30 * time.Second
)

// login is what somebody signs in with. It lives in memory only.
type login struct {
	User     string
	Password string
	Signer   ssh.Signer
}

func (l login) empty() bool { return l.Password == "" && l.Signer == nil }

// hostKeyError: the server shows a key the user has not said yes to. Known
// tells whether another one was expected.
type hostKeyError struct {
	Key   ssh.PublicKey
	Known bool
}

func (e *hostKeyError) Error() string {
	if e.Known {
		return "the server shows another key than before: " + ssh.FingerprintSHA256(e.Key)
	}
	return "unknown server key " + ssh.FingerprintSHA256(e.Key)
}

// errAuth marks a refused sign in: trying again with the same login makes
// no sense and gets the computer locked out by fail2ban.
var errAuth = errors.New("sign in refused")

// errForbidden: signed in, but the server does not let anything through.
var errForbidden = errors.New("the server forbids tunnels")

// permanent tells whether waiting and trying again cannot help.
func permanent(err error) bool {
	var hk *hostKeyError
	var neg *ssh.AlgorithmNegotiationError
	return errors.Is(err, errAuth) || errors.Is(err, errForbidden) || errors.As(err, &hk) || errors.As(err, &neg)
}

// dialSSH connects and signs in. hostKey is the key the server must have
// (authorized_keys form); empty means none is known yet, then the result is
// a *hostKeyError and no password has left this computer.
func dialSSH(ctx context.Context, host string, port int, hostKey string, l login) (*ssh.Client, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	var known ssh.PublicKey
	if hostKey != "" {
		k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(hostKey))
		if err != nil {
			return nil, fmt.Errorf("saved server key: %w", err)
		}
		known = k
	}
	var shown *hostKeyError
	cfg := &ssh.ClientConfig{
		User:          l.User,
		ClientVersion: "SSH-2.0-" + appName,
		Auth:          authMethods(l),
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if known != nil && bytes.Equal(known.Marshal(), key.Marshal()) {
				return nil
			}
			shown = &hostKeyError{Key: key, Known: known != nil}
			return shown
		},
	}
	if known != nil {
		// Servers have several keys; ask for the kind that is known.
		cfg.HostKeyAlgorithms = algorithmsFor(known.Type())
	}

	d := net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, explainDial(err, host, addr)
	}
	// The handshake knows no context: closing the connection ends it.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err := conn.SetDeadline(time.Now().Add(handshakeTimeout)); err != nil {
		conn.Close()
		return nil, err
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		conn.Close()
		if shown != nil {
			return nil, shown
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, explainHandshake(err, addr, l)
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		c.Close()
		return nil, err
	}
	return ssh.NewClient(c, chans, reqs), nil
}

func authMethods(l login) []ssh.AuthMethod {
	var out []ssh.AuthMethod
	if l.Signer != nil {
		out = append(out, ssh.PublicKeys(l.Signer))
	}
	if l.Password != "" {
		// Many servers ask for the password as a question (PAM). Only a
		// hidden question gets it, and only the first round: a second one
		// asks for a code, or for the same password again.
		asked := false
		out = append(out, ssh.Password(l.Password), ssh.KeyboardInteractive(
			func(_, _ string, questions []string, echos []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range questions {
					if echos[i] || asked {
						return nil, errors.New("the server asks for more than a password")
					}
					answers[i], asked = l.Password, true
				}
				return answers, nil
			}))
	}
	return out
}

// algorithmsFor: an RSA key signs with SHA-2 today; the old SHA-1 is not
// offered.
func algorithmsFor(keyType string) []string {
	if keyType == ssh.KeyAlgoRSA {
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	}
	return []string{keyType}
}

func explainDial(err error, host, addr string) error {
	var dns *net.DNSError
	var timeout net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return err
	case errors.As(err, &dns):
		return userError(err, "The address %s cannot be found", "Check the spelling and your internet connection.", host)
	case errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, wsaConnRefused):
		return userError(err, "Nothing answers at %s", "Check the port. SSH is usually on port 22.", addr)
	case errors.As(err, &timeout) && timeout.Timeout():
		return userError(err, "No answer from %s", "Check address, port and the firewall of the server.", addr)
	}
	return userError(err, "Cannot reach %s", "Check address, port and your internet connection.", addr)
}

func explainHandshake(err error, addr string, l login) error {
	var neg *ssh.AlgorithmNegotiationError
	text := err.Error()
	switch {
	case errors.As(err, &neg):
		return userError(err, "The server only speaks an old, unsafe kind of SSH", "Update the SSH server there.")
	case strings.Contains(text, "unable to authenticate"):
		err = errors.Join(errAuth, err)
		if l.Signer == nil && !strings.Contains(text, " password") && !strings.Contains(text, "keyboard-interactive") {
			return userError(err, "The server does not accept a password from %s", "Use a key file, or another user who may use sudo.", l.User)
		}
		if l.Signer != nil && l.Password == "" && l.User == tunnelUserName {
			return userError(err, "This computer has no access to the server any more", "Another computer signed it out, or the server was set up anew. Click \"Change login\" to give it a new access key.")
		}
		if l.Signer != nil && l.Password == "" {
			return userError(err, "The server does not accept the key of %s", "The key must be in the file authorized_keys of this user on the server.", l.User)
		}
		return userError(err, "User or password is wrong, or %s may not sign in with a password", "Check both. For root many servers only allow a key: then use a key file, or another user who may use sudo.", l.User)
	}
	return userError(err, "%s does not answer like an SSH server", "Check the port. If it worked before, the server may have locked you out for a while (fail2ban).", addr)
}

// newKeyPair makes a key for one server entry: the private half as PEM, the
// public half as an authorized_keys line without options.
func newKeyPair(comment string) (private []byte, public string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", fmt.Errorf("make a key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(priv, comment)
	if err != nil {
		return nil, "", fmt.Errorf("write the key: %w", err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		return nil, "", fmt.Errorf("write the public key: %w", err)
	}
	return pem.EncodeToMemory(block), publicLine(sshPub), nil
}

func publicLine(k ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
}

// readKeyFile understands the private keys ssh-keygen writes. The result is
// the key without its passphrase, ready to be sealed.
func readKeyFile(data, passphrase string) ([]byte, ssh.Signer, error) {
	raw := []byte(strings.TrimSpace(strings.ReplaceAll(data, "\r\n", "\n")) + "\n")
	if strings.HasPrefix(data, "PuTTY-User-Key-File") {
		return nil, nil, userError(nil, "This is a key of PuTTY", "Open it in PuTTYgen, choose Conversions > Export OpenSSH key and take that file.")
	}
	if strings.HasPrefix(data, "ssh-") || strings.HasPrefix(data, "ecdsa-") {
		return nil, nil, userError(nil, "This is the public half of a key", "Take the file without .pub at the end.")
	}
	signer, err := ssh.ParsePrivateKey(raw)
	if err == nil {
		return raw, signer, nil
	}
	var missing *ssh.PassphraseMissingError
	if !errors.As(err, &missing) {
		return nil, nil, userError(err, "This is not a private SSH key", "Take the file ssh-keygen made, usually id_ed25519 in the folder .ssh.")
	}
	if passphrase == "" {
		return nil, nil, userError(err, "The key file has a passphrase", "Type it in too.")
	}
	key, err := ssh.ParseRawPrivateKeyWithPassphrase(raw, []byte(passphrase))
	if err != nil {
		return nil, nil, userError(err, "The passphrase does not open the key file", "Check it.")
	}
	block, err := ssh.MarshalPrivateKey(key, "")
	if err != nil {
		return nil, nil, fmt.Errorf("write the key: %w", err)
	}
	plain := pem.EncodeToMemory(block)
	signer, err = ssh.ParsePrivateKey(plain)
	if err != nil {
		return nil, nil, fmt.Errorf("read the key again: %w", err)
	}
	return plain, signer, nil
}

// fingerprintOf shows a saved server key the way ssh does.
func fingerprintOf(line string) string {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(k)
}
