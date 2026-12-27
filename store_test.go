// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestParseAddress(t *testing.T) {
	for in, want := range map[string]struct {
		user, host string
		port       int
	}{
		"server.example.com":           {"", "server.example.com", 0},
		"Server.Example.com:2222":      {"", "server.example.com", 2222},
		" root@192.0.2.7 ":             {"root", "192.0.2.7", 0},
		"ssh://root@192.0.2.7:2222/":   {"root", "192.0.2.7", 2222},
		"ssh -p 2222 root@example.com": {"root", "example.com", 2222},
		"ssh root@example.com -p 23":   {"root", "example.com", 23},
		"2001:db8::1":                  {"", "2001:db8::1", 0},
		"[2001:db8::1]:2222":           {"", "2001:db8::1", 2222},
	} {
		user, host, port, err := parseAddress(in)
		if err != nil || user != want.user || host != want.host || port != want.port {
			t.Errorf("%q: %q %q %d %v", in, user, host, port, err)
		}
	}
	for _, in := range []string{"", "a b", "-oProxyCommand=calc", "x@-host", "host:0", "host:99999", "ro ot@host", "a&calc", "http://x/y", "ssh -p x host"} {
		if user, host, port, err := parseAddress(in); err == nil {
			t.Errorf("%q was taken: %q %q %d", in, user, host, port)
		}
	}
}

func goodServer(id string, port int) server {
	return server{ID: id, Name: id, Host: "example.com", Port: 22, User: "root", Auth: authPassword, ProxyPort: port}
}

func TestCheckServer(t *testing.T) {
	bad := map[string]func(*server){
		"name":        func(s *server) { s.Name = "" },
		"host":        func(s *server) { s.Host = "a b" },
		"option host": func(s *server) { s.Host = "-x" },
		"user":        func(s *server) { s.User = "a&b" },
		"port":        func(s *server) { s.Port = 0 },
		"proxy port":  func(s *server) { s.ProxyPort = 70000 },
		"target":      func(s *server) { s.Forwards = []forward{{"x", kindRDP, 1, "nowhere"}} },
		"kind":        func(s *server) { s.Forwards = []forward{{"x", "exe", 1, "a:1"}} },
		"own port":    func(s *server) { s.Forwards = []forward{{"x", kindRDP, s.ProxyPort, "a:1"}} },
	}
	for name, change := range bad {
		s := goodServer("a", 1080)
		change(&s)
		if checkServer(s, []server{s}) == nil {
			t.Errorf("%s was taken", name)
		}
	}
	a, b := goodServer("a", 1080), goodServer("b", 1080)
	if err := checkServer(a, []server{a}); err != nil {
		t.Error(err)
	}
	if checkServer(b, []server{a, b}) == nil {
		t.Error("the same port twice")
	}
	if p := freePort([]server{a, goodServer("b", 1081)}, 1080); p != 1082 {
		t.Error(p)
	}
}

func TestStoreKeepsWhatWasThere(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.json")
	st, _, err := openStore(path, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.put(goodServer("a", 1080)); err != nil {
		t.Fatal(err)
	}
	if st.put(goodServer("b", 1080)) == nil || len(st.get().Servers) != 1 {
		t.Fatal("an entry that is refused must not stay")
	}
	again, _, err := openStore(path, time.Now())
	if err != nil || len(again.get().Servers) != 1 || again.get().Servers[0].Name != "a" || !again.get().CheckIP {
		t.Fatalf("%+v %v", again.get(), err)
	}

	if err := os.WriteFile(path, []byte(`{"servers": [`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, warning, err := openStore(path, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	if err != nil || warning == nil || len(st.get().Servers) != 0 {
		t.Fatal(warning, err)
	}
	if raw, err := os.ReadFile(path + ".broken-20260102-030405"); err != nil || string(raw) != `{"servers": [` {
		t.Fatalf("the damaged file is gone: %q %v", raw, err)
	}
	if err := os.WriteFile(path, []byte(`{"version": 99}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := openStore(path, time.Now()); err == nil {
		t.Fatal("a newer file would lose what this version does not know")
	}
}

func TestKeyFiles(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	locked, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte("open"))
	if err != nil {
		t.Fatal(err)
	}
	file := string(pem.EncodeToMemory(locked))
	for _, c := range []struct{ data, phrase, want string }{
		{file, "", "has a passphrase"},
		{file, "wrong", "does not open"},
		{"PuTTY-User-Key-File-3: ssh-ed25519", "", "PuTTY"},
		{"ssh-ed25519 AAAA me", "", "public half"},
		{"hello", "", "not a private SSH key"},
	} {
		if _, _, err := readKeyFile(c.data, c.phrase); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%.20q: %v, want %q", c.data, err, c.want)
		}
	}
	plain, signer, err := readKeyFile(strings.ReplaceAll(file, "\n", "\r\n"), "open")
	if err != nil {
		t.Fatal(err)
	}
	same, err := ssh.ParsePrivateKey(plain) // without the passphrase now
	if err != nil || string(same.PublicKey().Marshal()) != string(signer.PublicKey().Marshal()) {
		t.Fatal(err)
	}
}

func TestSealing(t *testing.T) {
	sealed, err := seal([]byte("secret"))
	if err != nil || strings.Contains(sealed, "secret") {
		t.Fatal(sealed, err)
	}
	if plain, err := unseal(sealed); err != nil || string(plain) != "secret" {
		t.Fatalf("%q %v", plain, err)
	}
	if _, err := unseal("AAAA"); err == nil {
		t.Error("nonsense was opened")
	}
}

func TestScriptTakesNothingForeign(t *testing.T) {
	for _, key := range []string{"ssh-ed25519 AAAA\nrm -rf /", "ssh-ed25519 $(id)", `x "`} {
		if _, err := fillSetup(key, "00ff", origin{place: "aa", label: "on-PC-2026-12-27"}, othersAsk); err == nil {
			t.Errorf("%q went into the script", key)
		}
	}
	for _, bad := range []origin{{place: "a b", label: "on-PC-2026-12-27"}, {place: "aa"}, {place: "aa", label: "on-$(id)-2026-12-27"}, {place: "aa", label: "on-PC-2026-12-27", ids: []string{"x|y"}}} {
		if _, err := fillSetup("ssh-ed25519 AAAA", "00ff", bad, othersAsk); err == nil {
			t.Errorf("%v went into the script", bad)
		}
	}
	if _, err := fillRemove(".*"); err == nil {
		t.Error("a pattern went into the script")
	}
	if l := labelOf(`My PC; "x" $(id)`+strings.Repeat("y", 40), time.Now()); !reLabel.MatchString(l) || len(l) > 50 {
		t.Error(l)
	}
	if _, err := fillSetup("ssh-ed25519 AAAA", "00ff", origin{place: "aa", label: "on-PC-2026-12-27"}, "x; id"); err == nil {
		t.Error("a foreign answer went into the script")
	}
	s, err := fillSetup("ssh-ed25519 AAAA+/=", "00ff", origin{place: "aa", label: "on-PC-2026-12-27", ids: []string{"00ff", "11"}}, othersKeep)
	if err != nil || regexp.MustCompile(`@[A-Z]+@`).MatchString(s) || !strings.Contains(s, "restrict,port-forwarding ssh-ed25519 AAAA+/= tunnelswitch-00ff on-PC-2026-12-27 from-aa") || !strings.Contains(s, "(none|tunnelswitch-11) (.* )?from-aa") {
		t.Fatal(err, s)
	}
}

// A file of 0.1.0-beta.1 has no openPage and goes on opening the page.
func TestPageAtStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"servers":[{"id":"0123456789ab"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, warning, err := openStore(path, time.Now())
	if err != nil || warning != nil {
		t.Fatal(err, warning)
	}
	s := st.get()
	if !s.pageAtStart() {
		t.Error("an older file closes the page")
	}
	s.OpenPage = false
	if s.pageAtStart() {
		t.Error("opened although it is off")
	}
	s.Servers = nil
	if !s.pageAtStart() {
		t.Error("without a server there has to be a page")
	}
}

// A port another program has is passed over.
func TestFreePortPassesOverTaken(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	taken := l.Addr().(*net.TCPAddr).Port
	if p := freePort(nil, taken); p <= taken {
		t.Errorf("%d although %d is taken", p, taken)
	}
}
