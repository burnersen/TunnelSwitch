// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type pageClient struct {
	t    *testing.T
	base string
	http *http.Client
}

func openTestPage(t *testing.T, a *app) (*pageServer, *pageClient) {
	t.Helper()
	p, err := startPage(a, func() {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	p.autostart = autostarter{func() bool { return false }, func(bool) error { return errors.New("not in tests") }}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &pageClient{t, "http://" + guardListenAddr(p.guard.port), &http.Client{Jar: jar, Transport: &http.Transport{}}}
	if code, body, err := read(c.http, p.guard.url()); err != nil || code != 200 || !strings.Contains(body, "app.js") {
		t.Fatal(code, body, err)
	}
	return p, c
}

func (c *pageClient) post(name string, body, into any) (int, string) {
	c.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		c.t.Fatal(err)
	}
	resp, err := c.http.Post(c.base+"/api/"+name, "application/json", bytes.NewReader(raw))
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	if into != nil && resp.StatusCode == 200 {
		if err := json.Unmarshal(answer, into); err != nil {
			c.t.Fatal(err)
		}
	}
	return resp.StatusCode, string(answer)
}

func TestPageFromAddingToRemoving(t *testing.T) {
	s, a := newTestServer(t), testApp(t)
	_, c := openTestPage(t, a)
	var found probeResult
	if code, body := c.post("probe", map[string]any{"address": fmt.Sprintf("root@127.0.0.1:%d", s.port)}, &found); code != 200 {
		t.Fatal(body)
	}
	add := map[string]any{"name": "Mine", "host": found.Host, "port": found.Port, "hostKey": found.Key,
		"login": map[string]any{"way": "login", "remember": true, "login": map[string]any{"user": "root", "password": "wrong"}}}
	if code, body := c.post("server/add", add, nil); code != http.StatusUnprocessableEntity || !strings.Contains(body, `"hint"`) {
		t.Fatal(code, body)
	}
	add["login"].(map[string]any)["login"].(map[string]any)["password"] = "right"
	var added struct{ ID string }
	if code, body := c.post("server/add", add, &added); code != 200 || !reID.MatchString(added.ID) {
		t.Fatal(code, body)
	}
	edit := map[string]any{"id": added.ID, "name": "Other", "host": found.Host, "port": found.Port, "proxyPort": freeTCPPort(t),
		"forwards": []forward{{"Desktop", kindRDP, freeTCPPort(t), "127.0.0.1:3389"}}}
	if code, body := c.post("server/edit", edit, nil); code != 200 {
		t.Fatal(body)
	}
	if code, body := c.post("connect", map[string]any{"id": added.ID}, nil); code != 200 {
		t.Fatal(body)
	}
	waitState(t, a, added.ID, stateOn)
	_, body, err := read(c.http, c.base+"/api/state")
	if err != nil {
		t.Fatal(err)
	}
	now, _ := a.store.server(added.ID)
	if strings.Contains(body, now.Secret) || strings.Contains(body, "right") {
		t.Error("the page gets the secret")
	}
	var st pageState
	if err := json.Unmarshal([]byte(body), &st); err != nil {
		t.Fatal(err)
	}
	if it := st.Servers[0]; it.Name != "Other" || it.State != stateOn || !it.Saved || len(it.Forwards) != 1 || it.Fingerprint != found.Fingerprint {
		t.Errorf("%+v", it)
	}
	// A change of the ports takes over at once, the tunnel comes back.
	edit["proxyPort"] = freeTCPPort(t)
	if code, body := c.post("server/edit", edit, nil); code != 200 {
		t.Fatal(body)
	}
	waitState(t, a, added.ID, stateOn)
	s.site("new port ")
	if _, body, err := read(through(t, "http", edit["proxyPort"].(int)), "http://only-there.test/"); err != nil || body != "new port /" {
		t.Errorf("%q %v", body, err)
	}
	if code, body := c.post("server/remove", map[string]any{"id": added.ID}, nil); code != 200 || len(a.store.get().Servers) != 0 {
		t.Fatal(body)
	}
}

func TestSettingsThroughThePage(t *testing.T) {
	a := testApp(t)
	_, c := openTestPage(t, a)
	if code, body := c.post("settings", settingsRequest{Language: langDE, CheckIP: true, Browser: pageOwn}, nil); code != 200 || a.store.get().Language != langDE || a.store.get().OpenPage {
		t.Fatal(body)
	}
	if code, body := c.post("connect", map[string]any{"id": "nope"}, nil); code != 422 || !strings.Contains(body, "nicht mehr in der Liste") {
		t.Fatal(code, body)
	}
	if code, _ := c.post("settings", settingsRequest{Language: "xx", Browser: pageOwn}, nil); code != 422 {
		t.Error("an unknown language was taken")
	}
}

func TestBrowserCommands(t *testing.T) {
	for command, want := range map[string]string{
		`"C:\Program Files\Mozilla Firefox\firefox.exe"`:             "firefox",
		`C:\Program Files\Google\Chrome\Application\chrome.exe --x`:  "chrome",
		`"C:\Program Files (x86)\Microsoft\Edge\msedge.exe" --y "z"`: "msedge",
		`C:\Program Files\Internet Explorer\iexplore.exe`:            "",
	} {
		b, ok := browserFrom(exeOf(command))
		if ok != (want != "") || ok && b.ID != want {
			t.Errorf("%s: %+v", command, b)
		}
	}
	args := browserArgs(browser{ID: "chrome"}, "P", 1080, "")
	if !slices.Contains(args, "--proxy-server=socks5://127.0.0.1:1080") || !slices.Contains(args, "--user-data-dir=P") {
		t.Error(args)
	}
	if prefs := firefoxPrefs(1080); !strings.Contains(prefs, `"network.proxy.socks_port", 1080`) || !strings.Contains(prefs, "failover_direct\", false") {
		t.Error(prefs)
	}
}

func TestProfilesOfARemovedServer(t *testing.T) {
	root := t.TempDir()
	keep := filepath.Join(root, "aabbccddeeff")
	gone := filepath.Join(root, "001122334455")
	for _, d := range []string{keep, gone} {
		if err := os.MkdirAll(filepath.Join(d, "chrome"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	log := slog.New(slog.DiscardHandler)
	for _, id := range []string{"", ".", "..", "001122334455"} {
		removeProfiles(log, root, id)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Error("another server lost its profile")
	}
	if _, err := os.Stat(gone); err == nil {
		t.Error("the profile is still there")
	}
}

func TestIconShowsTheState(t *testing.T) {
	seen := map[string]bool{}
	for _, state := range []string{stateOff, stateOn, stateWaiting, stateError} {
		for _, size := range []int{16, 20, 32} {
			data, err := iconPNG(size, state)
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(data))
			if err != nil || img.Bounds().Dx() != size {
				t.Fatal(err)
			}
			if size == 16 {
				seen[fmt.Sprint(img.At(11, 11))] = true
			}
		}
	}
	if len(seen) != 4 {
		t.Errorf("the states look alike: %v", seen)
	}
}

// Every browser of this computer, for real: the page only exists on the
// test server, so what arrives came through the tunnel, name and all.
// TUNNELSWITCH_TEST_BROWSERS=1 (CI on Windows).
func TestRealBrowsers(t *testing.T) {
	if os.Getenv("TUNNELSWITCH_TEST_BROWSERS") == "" {
		t.Skip("opens windows: TUNNELSWITCH_TEST_BROWSERS=1")
	}
	list := findBrowsers()
	if want := os.Getenv("TUNNELSWITCH_TEST_BROWSERS_WANT"); want != "" {
		for _, id := range strings.Split(want, ",") {
			if !slices.ContainsFunc(list, func(b browser) bool { return b.ID == id }) {
				t.Errorf("%s was not found", id)
			}
		}
	}
	for _, b := range list {
		t.Run(b.ID, func(t *testing.T) {
			s, a := newTestServer(t), testApp(t)
			visits := make(chan string, 20)
			site := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { visits <- r.URL.Path })}
			ln, err := newLocalListener()
			if err != nil {
				t.Fatal(err)
			}
			go site.Serve(ln)
			defer site.Close()
			s.host("only-there.test:80", ln.Addr().String())
			e := s.entry(a, nil)
			if err := a.connect(e.ID, false); err != nil {
				t.Fatal(err)
			}
			waitState(t, a, e.ID, stateOn)
			root, err := os.MkdirTemp("", "tunnelswitch-browser")
			if err != nil {
				t.Fatal(err)
			}
			if err := startBrowser(b, root, e, "http://only-there.test/"+b.ID); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			for {
				select {
				case path := <-visits:
					if path == "/"+b.ID {
						return
					}
				case <-ctx.Done():
					t.Fatalf("%s did not come through the tunnel", b.Name)
				}
			}
		})
	}
}

// The user keeps the page as a bookmark in a browser of their choice: that
// has to work after TunnelSwitch was started again.
func TestBookmarkOutlivesARestart(t *testing.T) {
	a := testApp(t)
	first, c := openTestPage(t, a)
	link := first.guard.url()
	first.close()

	st, warning, err := openStore(a.paths.ConfigFile, time.Now())
	if err != nil || warning != nil {
		t.Fatal(err, warning)
	}
	again, _ := openTestPage(t, newApp(a.logger, a.paths, st))
	if again.address() != first.address() || again.guard.url() != link {
		t.Skip("another program took the port in between")
	}
	if code, body, err := read(c.http, again.address()); err != nil || code != 200 || !strings.Contains(body, "app.js") {
		t.Errorf("the bookmark: %d %q %v", code, body, err)
	}
	// Every other browser of this user too, without a key.
	if code, body, err := read(http.DefaultClient, again.address()); err != nil || code != 200 || !strings.Contains(body, "app.js") {
		t.Errorf("another browser: %d %q %v", code, body, err)
	}
	raw, err := os.ReadFile(a.paths.ConfigFile)
	if err != nil || strings.Contains(string(raw), again.guard.key) {
		t.Errorf("the key lies in the clear, or %v", err)
	}
}

// No browser opens that the user does not want.
func TestPageStaysClosed(t *testing.T) {
	a := testApp(t)
	p, c := openTestPage(t, a)
	for _, choice := range []string{pageOwn, "waterfox"} {
		if code, body := c.post("settings", settingsRequest{Language: langEN, Browser: choice}, nil); code != 200 {
			t.Fatal(code, body)
		}
		if slices.ContainsFunc(findBrowsers(), func(b browser) bool { return b.ID == choice }) {
			continue
		}
		if p.show() {
			t.Errorf("%s: a browser was opened", choice)
		}
	}
	if code, _ := c.post("settings", settingsRequest{Language: langEN, Browser: "calc"}, nil); code != 422 {
		t.Errorf("an unknown browser: %d", code)
	}
}

// Keys of other computers are a question for the page, not an error.
func TestOthersReachThePage(t *testing.T) {
	p, _ := openTestPage(t, testApp(t))
	w := httptest.NewRecorder()
	p.answer(w, nil, fmt.Errorf("add: %w", &othersError{readOthers("x\nTS:other tunnelswitch-00ff on-MY-PC-2026-12-27 from-aa\nTS:other tunnelswitch-11\nTS:ask\n")}))
	if want := `{"others":[{"computer":"MY-PC","date":"2026-12-27"},{"computer":"","date":""}]}`; w.Code != 200 || strings.TrimSpace(w.Body.String()) != want {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

// When the computer does not say whose browser it is, the page tells what to
// do, and the address that is copied then has the key.
func TestUnknownBrowserNeedsTheKey(t *testing.T) {
	p, _ := openTestPage(t, testApp(t))
	if p.copyAddress() != p.address() || strings.Contains(p.address(), "t=") {
		t.Errorf("copied: %s", p.copyAddress())
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", p.address(), nil) // over no connection
	p.server.Handler.ServeHTTP(w, r)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "whose browser") || strings.Contains(w.Body.String(), p.guard.key) {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if p.copyAddress() != p.guard.url() {
		t.Error("the copied address does not help")
	}
}
