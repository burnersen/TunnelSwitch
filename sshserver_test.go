// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// A small SSH server inside the tests. It knows names nobody else knows, so
// a request that arrives was looked up and sent by the server.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

type testServer struct {
	t      *testing.T
	ln     net.Listener
	signer ssh.Signer
	port   int

	password string
	key      ssh.PublicKey
	forbid   atomic.Bool // no tunnels allowed
	deaf     atomic.Bool // answers nothing any more
	attempts atomic.Int64
	dials    atomic.Int64

	mu    sync.Mutex
	hosts map[string]string // name:port -> real address
	conns []net.Conn
}

func newTestServer(t *testing.T) *testServer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	s := &testServer{t: t, signer: signer, password: "right", hosts: map[string]string{}}
	s.listen("127.0.0.1:0")
	t.Cleanup(func() { s.ln.Close(); s.drop() })
	return s
}

func (s *testServer) listen(addr string) {
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		s.t.Fatal(err)
	}
	s.ln, s.port = ln, ln.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, c)
			s.mu.Unlock()
			go s.serve(c)
		}
	}()
}

// drop cuts every connection, as a lost line does.
func (s *testServer) drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		c.Close()
	}
	s.conns = nil
}

func (s *testServer) hostKey() string { return publicLine(s.signer.PublicKey()) }

func (s *testServer) serve(c net.Conn) {
	cfg := &ssh.ServerConfig{
		MaxAuthTries: 3,
		PasswordCallback: func(_ ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			s.attempts.Add(1)
			if s.password != "" && string(pw) == s.password {
				return nil, nil
			}
			return nil, errors.New("no")
		},
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if s.key != nil && string(key.Marshal()) == string(s.key.Marshal()) {
				return nil, nil
			}
			return nil, errors.New("no")
		},
	}
	cfg.AddHostKey(s.signer)
	conn, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		c.Close()
		return
	}
	defer conn.Close()
	go func() {
		for r := range reqs {
			if r.WantReply && !s.deaf.Load() {
				_ = r.Reply(false, nil) // the test sees a missing answer
			}
		}
	}()
	for nc := range chans {
		if nc.ChannelType() != "direct-tcpip" {
			_ = nc.Reject(ssh.UnknownChannelType, "no") // same
			continue
		}
		go s.direct(nc)
	}
}

func (s *testServer) direct(nc ssh.NewChannel) {
	var want struct {
		Host   string
		Port   uint32
		Origin string
		OPort  uint32
	}
	if err := ssh.Unmarshal(nc.ExtraData(), &want); err != nil || s.forbid.Load() {
		_ = nc.Reject(ssh.Prohibited, "administratively prohibited") // the test sees it
		return
	}
	s.dials.Add(1)
	s.mu.Lock()
	addr := s.hosts[net.JoinHostPort(want.Host, strconv.Itoa(int(want.Port)))]
	s.mu.Unlock()
	remote, err := net.Dial("tcp", addr)
	if addr == "" || err != nil {
		_ = nc.Reject(ssh.ConnectionFailed, "unknown host") // same
		return
	}
	ch, reqs, err := nc.Accept()
	if err != nil {
		remote.Close()
		return
	}
	go ssh.DiscardRequests(reqs)
	go func() {
		_, _ = io.Copy(ch, remote) // ends when either side does
		_ = ch.CloseWrite()        // same
	}()
	_, _ = io.Copy(remote, ch)             // same
	_ = remote.(*net.TCPConn).CloseWrite() // same
}

func (s *testServer) host(name, addr string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hosts[name] = addr
}

// site is a web page only the server can reach, as http://only-there.test/.
func (s *testServer) site(answer string) *httptest.Server {
	w := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, h := range []string{"X-Forwarded-For", "Forwarded", "Via", "Proxy-Connection"} {
			if r.Header.Get(h) != "" {
				s.t.Errorf("the page sees %s: %s", h, r.Header.Get(h))
			}
		}
		_, _ = io.WriteString(w, answer+r.URL.RequestURI()) // the test sees a missing answer
	}))
	s.t.Cleanup(w.Close)
	s.host("only-there.test:80", w.Listener.Addr().String())
	return w
}

// testApp is the program without icon and page, in a folder of its own.
func testApp(t *testing.T) *app {
	t.Helper()
	dir := t.TempDir()
	paths := pathsBelow(dir)
	st, warning, err := openStore(paths.ConfigFile, time.Now())
	if err != nil || warning != nil {
		t.Fatal(err, warning)
	}
	if err := st.change(func(s *settings) error { s.CheckIP = false; s.Language = langEN; return nil }); err != nil {
		t.Fatal(err)
	}
	a := newApp(slog.New(slog.DiscardHandler), paths, st)
	t.Cleanup(a.closeAll)
	return a
}

// entry puts the test server into the list, with a free port for the proxy.
func (s *testServer) entry(a *app, change func(*server)) server {
	s.t.Helper()
	id, err := newID()
	if err != nil {
		s.t.Fatal(err)
	}
	sealed, err := seal([]byte(s.password))
	if err != nil {
		s.t.Fatal(err)
	}
	e := server{ID: id, Name: "Test", Host: "127.0.0.1", Port: s.port, User: "me", Auth: authPassword, Secret: sealed, HostKey: s.hostKey(), ProxyPort: freeTCPPort(s.t)}
	if change != nil {
		change(&e)
	}
	if err := a.store.put(e); err != nil {
		s.t.Fatal(err)
	}
	return e
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func waitState(t *testing.T, a *app, id, want string) tunnelView {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		v := a.tunnel(id).view()
		if v.State == want {
			return v
		}
		if time.Now().After(deadline) {
			t.Fatalf("state %s (%v), want %s", v.State, v.Err, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
