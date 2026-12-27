// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crypto/sha256"
)

// fakeReleases is GitHub with one release.
type fakeReleases struct {
	*httptest.Server
	tag  atomic.Value // string
	file atomic.Value // []byte
	sums atomic.Value // string, "" for the right ones
}

func newFakeReleases(t *testing.T, tag string, file []byte) *fakeReleases {
	t.Helper()
	f := &fakeReleases{}
	f.tag.Store(tag)
	f.file.Store(file)
	f.sums.Store("")
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tag, file, sums := f.tag.Load().(string), f.file.Load().([]byte), f.sums.Load().(string)
		switch r.URL.Path {
		case "/latest":
			http.Redirect(w, r, "/tag/"+tag, http.StatusFound)
		case "/tag/" + tag:
		case "/download/" + tag + "/SHA256SUMS.txt":
			if sums == "" {
				sums = fmt.Sprintf("%x  %s\n", sha256.Sum256(file), releaseFile())
			}
			_, _ = io.WriteString(w, sums) // ignore: test server
		case "/download/" + tag + "/" + releaseFile():
			_, _ = w.Write(file) // ignore: test server
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func asVersion(t *testing.T, v, base string) {
	t.Helper()
	oldVersion, oldBase := version, releaseBase
	version, releaseBase = v, base
	t.Cleanup(func() { version, releaseBase = oldVersion, oldBase })
}

func TestLookForUpdates(t *testing.T) {
	f := newFakeReleases(t, "v0.2.0", nil)
	p, c := openTestPage(t, testApp(t))
	asVersion(t, "0.1.0", f.URL)
	for tag, want := range map[string]string{"v0.2.0": "0.2.0", "v0.1.0": "", "v0.0.9": "", "v0.10.0": "0.10.0"} {
		f.tag.Store(tag)
		var got struct{ Version string }
		if code, body := c.post("update/look", struct{}{}, &got); code != 200 || got.Version != want || p.updateState().Version != want {
			t.Errorf("%s: %d %s", tag, code, body)
		}
	}
	f.tag.Store("nightly")
	if code, body := c.post("update/look", struct{}{}, nil); code != 422 || !strings.Contains(body, "GitHub") {
		t.Error(code, body)
	}
	version = "dev"
	if code, _ := c.post("update/look", struct{}{}, nil); code != 422 {
		t.Error("a test build looked for updates")
	}
}

// Told once; by itself only when ticked and nothing is going on.
func TestWhenUpdatesComeByThemselves(t *testing.T) {
	a := testApp(t)
	f := newFakeReleases(t, "v0.2.0", []byte("x"))
	f.sums.Store("nothing")
	asVersion(t, "0.1.0", f.URL)
	told := 0
	a.onEvent = func(string, string, bool) { told++ }
	var working atomic.Int32
	watched := true
	u := newUpdater(a, func() { t.Error("ended") }, &working, func() bool { return watched })
	u.exe = filepath.Join(t.TempDir(), "TunnelSwitch.exe")
	if _, err := u.look(context.Background()); err != nil {
		t.Fatal(err)
	}
	u.tell(settings{})
	u.tell(settings{})
	if told != 1 || u.err != nil {
		t.Errorf("told %d times, %v", told, u.err)
	}
	u.tell(settings{AutoUpdate: true})
	watched = false
	working.Store(1)
	u.tell(settings{AutoUpdate: true})
	if u.err != nil {
		t.Error("installed while somebody was at work")
	}
	working.Store(0)
	u.tell(settings{AutoUpdate: true})
	if u.err == nil || u.busy {
		t.Error("not even tried")
	}
}

func TestDamagedDownloadChangesNothing(t *testing.T) {
	f := newFakeReleases(t, "v0.2.0", []byte("not what the list says"))
	asVersion(t, "0.1.0", f.URL)
	u := newUpdater(testApp(t), func() { t.Error("ended") }, &atomic.Int32{}, func() bool { return false })
	dir := t.TempDir()
	u.exe = filepath.Join(dir, "TunnelSwitch.exe")
	writeText(t, u.exe, "old")
	for name, sums := range map[string]string{"wrong": strings.Repeat("a", 64) + "  " + releaseFile() + "\n", "missing": "none", "not a program": ""} {
		f.sums.Store(sums)
		if err := u.install(); err == nil {
			t.Error(name, "was installed")
		}
		left, err := os.ReadDir(dir)
		if err != nil || len(left) != 1 || readText(t, u.exe) != "old" {
			t.Errorf("%s: %v %v", name, left, err)
		}
	}
}

// The whole way with real programs: an old version finds the new one, puts
// it in place, starts it, the tunnel comes back; then the old one again.
// Takes port 8791, so nothing else of TunnelSwitch may run.
func TestRealUpdate(t *testing.T) {
	if os.Getenv("TUNNELSWITCH_TEST_UPDATE") == "" {
		t.Skip("builds and starts real programs, set TUNNELSWITCH_TEST_UPDATE=1")
	}
	f := newFakeReleases(t, "v9.2.0", nil)
	dir, home := t.TempDir(), t.TempDir()
	build := func(v, to string) {
		flags := "-X main.version=" + v + " -X main.releaseBase=" + f.URL
		if runtime.GOOS == "windows" {
			flags += " -H windowsgui"
		}
		if out, err := exec.Command("go", "build", "-ldflags", flags, "-o", to, ".").CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	exe := filepath.Join(dir, "My TunnelSwitch.exe") // users rename files
	build("9.1.0", exe)
	fresh := filepath.Join(t.TempDir(), "new.exe")
	build("9.2.0", fresh)
	file, err := os.ReadFile(fresh)
	if err != nil {
		t.Fatal(err)
	}
	f.file.Store(file)

	// The settings with one server, connected by hand only.
	s := newTestServer(t)
	t.Setenv("TUNNELSWITCH_HOME", home)
	paths, err := defaultPaths()
	if err != nil {
		t.Fatal(err)
	}
	mine := testApp(t)
	mine.paths = paths
	if mine.store, _, err = openStore(paths.ConfigFile, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := mine.store.change(func(set *settings) error { set.PageBrowser, set.CheckIP = pageOwn, false; return nil }); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(exe)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go cmd.Wait() // only so it does not stay a zombie, waitForExit would wait for it
	c := &pageClient{t, fmt.Sprintf("http://127.0.0.1:%d", pagePort), &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 20 * time.Second}}
	t.Cleanup(func() {
		resp, err := c.http.Post(c.base+"/api/quit", "application/json", strings.NewReader("{}"))
		if err == nil {
			resp.Body.Close()
		}
		time.Sleep(2 * time.Second) // its files must be free before the folders go
		if t.Failed() {
			log, _ := os.ReadFile(paths.LogFile) // ignore: only to show it
			t.Logf("%s", log)
		}
	})
	waitFor := func(what string, ok func(pageState) bool) pageState {
		t.Helper()
		var st pageState
		var last string
		for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			code, body, err := read(c.http, c.base+"/api/state")
			last = fmt.Sprint(code, body, err)
			st = pageState{}
			if err == nil && code == 200 && json.Unmarshal([]byte(body), &st) == nil && ok(st) {
				return st
			}
		}
		t.Fatalf("%s: %s", what, last)
		return st
	}
	waitFor("the old version", func(st pageState) bool { return st.Version == "9.1.0" })

	var found probeResult
	if code, body := c.post("probe", map[string]any{"address": "127.0.0.1", "port": s.port}, &found); code != 200 {
		t.Fatal(body)
	}
	var added struct{ ID string }
	if code, body := c.post("server/add", map[string]any{"name": "Mine", "host": found.Host, "port": found.Port, "hostKey": found.Key,
		"login": map[string]any{"way": "login", "remember": true, "login": map[string]any{"user": "root", "password": "right"}}}, &added); code != 200 {
		t.Fatal(body)
	}
	if code, body := c.post("connect", map[string]any{"id": added.ID}, nil); code != 200 {
		t.Fatal(body)
	}
	on := func(st pageState) bool { return len(st.Servers) == 1 && st.Servers[0].State == stateOn }
	waitFor("the tunnel", on)

	if code, body := c.post("update/look", struct{}{}, nil); code != 200 || !strings.Contains(body, "9.2.0") {
		t.Fatal(code, body)
	}
	if code, body := c.post("update/install", struct{}{}, nil); code != 200 {
		t.Fatal(body)
	}
	st := waitFor("the new version with its tunnel", func(st pageState) bool { return st.Version == "9.2.0" && on(st) })
	if !st.Update.Back || st.Update.Version != "" {
		t.Errorf("%+v", st.Update)
	}
	if out, err := exec.Command(exe, "-version").CombinedOutput(); err != nil || !strings.Contains(string(out), "9.2.0") {
		t.Errorf("%s %v", out, err)
	}
	if left, err := filepath.Glob(filepath.Join(dir, "*.new.exe")); err != nil || len(left) != 0 {
		t.Error(left, err)
	}

	if code, body := c.post("update/back", struct{}{}, nil); code != 200 {
		t.Fatal(body)
	}
	waitFor("the version before", func(st pageState) bool { return st.Version == "9.1.0" && on(st) && !st.Settings.AutoUpdate })
}
