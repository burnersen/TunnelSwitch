// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestMain(m *testing.M) {
	retryAfter = []time.Duration{10 * time.Millisecond, 50 * time.Millisecond}
	aliveEvery, aliveWait = 50*time.Millisecond, 300*time.Millisecond
	os.Exit(m.Run())
}

func through(t *testing.T, scheme string, port int) *http.Client {
	t.Helper()
	u, err := url.Parse(fmt.Sprintf("%s://127.0.0.1:%d", scheme, port))
	if err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{Proxy: http.ProxyURL(u), DisableKeepAlives: true}
	return &http.Client{Transport: tr, Timeout: 10 * time.Second}
}

func read(c *http.Client, url string) (int, string, error) {
	resp, err := c.Get(url)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw), err
}

// Both kinds of proxy on one port, and the server looks the name up.
func TestOneAddressForBothKinds(t *testing.T) {
	s, a := newTestServer(t), testApp(t)
	s.site("hello ")
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "secret") }))
	defer secure.Close()
	s.host("example.com:443", secure.Listener.Addr().String())
	e := s.entry(a, nil)
	if err := a.connect(e.ID, false); err != nil {
		t.Fatal(err)
	}
	waitState(t, a, e.ID, stateOn)
	for _, scheme := range []string{"socks5", "http"} {
		c := through(t, scheme, e.ProxyPort)
		if code, body, err := read(c, "http://only-there.test/x?a=1;b=%zz"); err != nil || code != 200 || body != "hello /x?a=1;b=%zz" {
			t.Errorf("%s: %d %q %v", scheme, code, body, err)
		}
		c.Transport.(*http.Transport).TLSClientConfig = secure.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
		if code, body, err := read(c, "https://example.com/"); err != nil || code != 200 || body != "secret" {
			t.Errorf("%s with TLS: %d %q %v", scheme, code, body, err)
		}
	}
	if v := a.tunnel(e.ID).view(); v.Up == 0 || v.Down == 0 {
		t.Errorf("nothing counted: %+v", v)
	}
	if code, body, err := read(through(t, "http", e.ProxyPort), "http://nowhere.test/"); err != nil || code != http.StatusBadGateway || !strings.Contains(body, "cannot reach") {
		t.Errorf("unknown page: %d %q %v", code, body, err)
	}
	// Typed into the address bar it explains itself.
	if code, body, err := read(http.DefaultClient, fmt.Sprintf("http://127.0.0.1:%d/", e.ProxyPort)); err != nil || code != 200 || !strings.Contains(body, "proxy settings") {
		t.Errorf("opened as a page: %d %q %v", code, body, err)
	}
}

// Off means refused, never the direct way: the site here is reachable
// directly as well and must not see a request.
func TestOffRefusesInsteadOfGoingDirect(t *testing.T) {
	s, a := newTestServer(t), testApp(t)
	hits := 0
	direct := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer direct.Close()
	e := s.entry(a, nil)
	refuses := func(when string, port int) {
		t.Helper()
		code, body, err := read(through(t, "http", port), direct.URL)
		if err != nil || code != http.StatusServiceUnavailable || !strings.Contains(body, "is off") {
			t.Errorf("%s: %d %q %v", when, code, body, err)
		}
		if _, _, err := read(through(t, "socks5", port), direct.URL); err == nil {
			t.Errorf("%s: SOCKS answered", when)
		}
	}
	a.startAll(nil)
	refuses("never connected", e.ProxyPort)
	if err := a.connect(e.ID, false); err != nil {
		t.Fatal(err)
	}
	waitState(t, a, e.ID, stateOn)
	a.disconnect(e.ID)
	refuses("switched off", e.ProxyPort)
	port := freeTCPPort(t)
	if err := a.editServer(e.ID, editRequest{Name: e.Name, Host: e.Host, Port: e.Port, ProxyPort: port}); err != nil {
		t.Fatal(err)
	}
	refuses("another port", port)
	if hits != 0 {
		t.Errorf("%d requests went the direct way", hits)
	}
}

func TestLostConnectionComesBack(t *testing.T) {
	s, a := newTestServer(t), testApp(t)
	s.site("back ")
	e := s.entry(a, nil)
	if err := a.connect(e.ID, false); err != nil {
		t.Fatal(err)
	}
	waitState(t, a, e.ID, stateOn)
	addr := s.ln.Addr().String()
	s.ln.Close()
	s.drop()
	waitState(t, a, e.ID, stateWaiting)
	if code, _, err := read(through(t, "http", e.ProxyPort), "http://only-there.test/"); err != nil || code != http.StatusServiceUnavailable {
		t.Errorf("while it is gone: %d %v", code, err)
	}
	s.listen(addr)
	waitState(t, a, e.ID, stateOn)
	if code, body, err := read(through(t, "socks5", e.ProxyPort), "http://only-there.test/"); err != nil || code != 200 || body != "back /" {
		t.Errorf("%d %q %v", code, body, err)
	}
}

// A line that is dead without saying so (sleep, router) is noticed.
func TestSilentServerIsNoticed(t *testing.T) {
	s, a := newTestServer(t), testApp(t)
	e := s.entry(a, nil)
	if err := a.connect(e.ID, false); err != nil {
		t.Fatal(err)
	}
	waitState(t, a, e.ID, stateOn)
	s.deaf.Store(true)
	waitState(t, a, e.ID, stateWaiting)
	s.deaf.Store(false)
	waitState(t, a, e.ID, stateOn)
}

func TestWrongPasswordIsTriedOnce(t *testing.T) {
	s, a := newTestServer(t), testApp(t)
	e := s.entry(a, func(e *server) { e.Secret, _ = seal([]byte("wrong")) })
	if err := a.connect(e.ID, true); err != nil {
		t.Fatal(err)
	}
	v := waitState(t, a, e.ID, stateError)
	if !errors.Is(v.Err, errAuth) {
		t.Fatal(v.Err)
	}
	time.Sleep(200 * time.Millisecond)
	if n := s.attempts.Load(); n != 1 {
		t.Errorf("%d tries: fail2ban locks people out for that", n)
	}
}

func TestUnknownServerGetsNoPassword(t *testing.T) {
	s, a := newTestServer(t), testApp(t)
	asked := make(chan bool, 9)
	a.onAsk = func() { asked <- true }
	e := s.entry(a, func(e *server) { e.HostKey = "" })
	if err := a.connect(e.ID, false); err != nil {
		t.Fatal(err)
	}
	v := waitState(t, a, e.ID, stateError)
	if a.askFor(e, v.Err) != askHostKey || s.attempts.Load() != 0 {
		t.Fatalf("%v, %d attempts", v.Err, s.attempts.Load())
	}
	if err := a.trust(e.ID, "ssh-ed25519 AAAA"); err == nil {
		t.Error("a key that was not shown was taken")
	}
	if err := a.trust(e.ID, s.hostKey()); err != nil {
		t.Fatal(err)
	}
	waitState(t, a, e.ID, stateOn)

	// Another server behind the same address.
	other := newTestServer(t)
	if err := a.store.edit(e.ID, func(e *server) { e.Port = other.port }); err != nil {
		t.Fatal(err)
	}
	if err := a.connect(e.ID, true); err != nil {
		t.Fatal(err)
	}
	v = waitState(t, a, e.ID, stateError)
	if a.askFor(e, v.Err) != askHostKeyNew || other.attempts.Load() != 0 {
		t.Fatalf("%v, %d attempts", v.Err, other.attempts.Load())
	}
	for range 2 {
		select {
		case <-asked:
		case <-time.After(5 * time.Second):
			t.Fatal("the user was not asked both times")
		}
	}
}

func TestPasswordForThisRunOnly(t *testing.T) {
	s, a := newTestServer(t), testApp(t)
	e := s.entry(a, func(e *server) { e.Secret = "" })
	if err := a.connect(e.ID, false); err != nil {
		t.Fatal(err)
	}
	if v := waitState(t, a, e.ID, stateError); a.askFor(e, v.Err) != askPassword {
		t.Fatal(v.Err)
	}
	if err := a.connectWith(e.ID, "right", false); err != nil {
		t.Fatal(err)
	}
	waitState(t, a, e.ID, stateOn)
	if now, _ := a.store.server(e.ID); now.Secret != "" {
		t.Error("saved without being asked to")
	}
	a.disconnect(e.ID)
	if err := a.connect(e.ID, false); err != nil {
		t.Fatal(err)
	}
	waitState(t, a, e.ID, stateError) // forgotten after disconnecting
	if err := a.connectWith(e.ID, "right", true); err != nil {
		t.Fatal(err)
	}
	waitState(t, a, e.ID, stateOn)
	if now, _ := a.store.server(e.ID); now.Secret == "" || strings.Contains(now.Secret, "right") {
		t.Errorf("secret %q", now.Secret)
	}
}

func TestServerThatForbidsTunnels(t *testing.T) {
	s, a := newTestServer(t), testApp(t)
	s.forbid.Store(true)
	e := s.entry(a, nil)
	if err := a.connect(e.ID, true); err != nil {
		t.Fatal(err)
	}
	if v := waitState(t, a, e.ID, stateError); !errors.Is(v.Err, errForbidden) {
		t.Fatal(v.Err)
	}
}

func TestServiceAtAPortOfThisComputer(t *testing.T) {
	s, a := newTestServer(t), testApp(t)
	w := s.site("desktop ")
	s.host("127.0.0.1:3389", w.Listener.Addr().String())
	port := freeTCPPort(t)
	e := s.entry(a, func(e *server) { e.Forwards = []forward{{"Desktop", kindOther, port, "127.0.0.1:3389"}} })
	if err := a.connect(e.ID, false); err != nil {
		t.Fatal(err)
	}
	waitState(t, a, e.ID, stateOn)
	if _, body, err := read(&http.Client{Transport: &http.Transport{}}, fmt.Sprintf("http://127.0.0.1:%d/", port)); err != nil || body != "desktop /" {
		t.Fatalf("%q %v", body, err)
	}
	a.disconnect(e.ID)
	if c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
		c.Close()
		t.Error("the port of the service is still open")
	}
}

func TestTakenPortIsExplained(t *testing.T) {
	s, a := newTestServer(t), testApp(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	e := s.entry(a, func(e *server) { e.ProxyPort = ln.Addr().(*net.TCPAddr).Port })
	if err := a.connect(e.ID, false); err == nil || !strings.Contains(err.Error(), "taken by another program") {
		t.Fatal(err)
	}
}

// Adding a server with a login that exists: tried before it is saved.
func TestAddServerWithALogin(t *testing.T) {
	s, a := newTestServer(t), testApp(t)
	ctx := context.Background()
	p, err := a.probe(ctx, fmt.Sprintf("root@127.0.0.1:%d", s.port), 0)
	if err != nil || p.User != "root" || p.Port != s.port || p.Key != s.hostKey() || s.attempts.Load() != 0 {
		t.Fatalf("%+v %v", p, err)
	}
	req := loginRequest{Way: wayLogin, Login: typedLogin{User: "root", Password: "wrong"}}
	if _, _, err := a.addServer(ctx, "", p.Host, p.Port, p.Key, req); err == nil || len(a.store.get().Servers) != 0 {
		t.Fatalf("saved with a wrong password: %v", err)
	}
	req.Login.Password = "right"
	e, _, err := a.addServer(ctx, "", p.Host, p.Port, p.Key, req)
	if err != nil || e.Name != "127.0.0.1" || e.Secret != "" || e.ProxyPort != firstProxyPort {
		t.Fatalf("%+v %v", e, err)
	}
	priv, pub, err := newKeyPair("x")
	if err != nil {
		t.Fatal(err)
	}
	if s.key, _, _, _, err = ssh.ParseAuthorizedKey([]byte(pub)); err != nil {
		t.Fatal(err)
	}
	s.password = ""
	if _, err := a.changeLogin(ctx, e.ID, loginRequest{Way: wayLogin, Login: typedLogin{User: "root", Key: string(priv)}}); err != nil {
		t.Fatal(err)
	}
	if err := a.store.edit(e.ID, func(e *server) { e.ProxyPort = freeTCPPort(t) }); err != nil {
		t.Fatal(err)
	}
	if err := a.connect(e.ID, false); err != nil {
		t.Fatal(err)
	}
	waitState(t, a, e.ID, stateOn)
	if err := a.removeServer(e.ID); err != nil || len(a.store.get().Servers) != 0 {
		t.Fatal(err)
	}
}
