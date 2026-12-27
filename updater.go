// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// Updates: looks once a day whether GitHub has a newer release, tells the
// user, and installs it on a click, or by itself if the user ticked that (his
// wish of 27.12.2026; both can be switched off). The file is checked against
// SHA256SUMS.txt of the release and started once before it takes the place of
// the running one, which stays as NAME.bak. The tunnels that were on come
// back after the restart.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// releaseBase is where the releases are. Only a test build has another one
// (-ldflags "-X main.releaseBase=...").
var releaseBase = "https://github.com/burnersen/TunnelSwitch/releases"

const (
	updateEvery = 24 * time.Hour
	updateMax   = 100 << 20 // a program of 10 MB; more is not ours
)

type updater struct {
	app    *app
	exe    string // this program; asked at the start, before anything is renamed
	client *http.Client
	quit   func()
	// working counts what the page is doing right now (setting up a server):
	// no restart in the middle of that.
	working *atomic.Int32
	watched func() bool // somebody looks at the page

	mu      sync.Mutex
	latest  string // a newer version, "" for none
	busy    bool
	percent int
	err     error
	told    string // the version the user was told of
}

func newUpdater(a *app, quit func(), working *atomic.Int32, watched func() bool) *updater {
	exe, err := os.Executable()
	if err != nil {
		a.logger.Warn("path of the program not known, no updates", "err", err)
	}
	return &updater{app: a, exe: exe, quit: quit, working: working, watched: watched, client: &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 20 * time.Second}).DialContext,
			TLSHandshakeTimeout:   20 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
		},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > 5 || via[0].URL.Scheme == "https" && r.URL.Scheme != "https" {
				return errors.New("led astray to " + r.URL.Host)
			}
			return nil
		},
	}}
}

// releaseFile is the name of this program in a release.
func releaseFile() string {
	if runtime.GOARCH == "arm64" {
		return appName + "-arm64.exe"
	}
	return appName + ".exe"
}

func (u *updater) get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", appName)
	resp, err := u.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close() // only read
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	return resp, nil
}

// newest is the version of the newest release that is no preview: GitHub
// leads .../releases/latest to .../releases/tag/v1.2.3.
func (u *updater) newest(ctx context.Context) (string, error) {
	resp, err := u.get(ctx, releaseBase+"/latest")
	if err != nil {
		return "", err
	}
	resp.Body.Close() // only the address counts
	dir, tag := path.Split(resp.Request.URL.Path)
	found := strings.TrimPrefix(tag, "v")
	if _, ok := parseVersion(found); !ok || !strings.HasSuffix(dir, "/tag/") {
		return "", fmt.Errorf("no release behind %s", resp.Request.URL.Path)
	}
	return found, nil
}

// look asks for the newest version and keeps it if it is newer.
func (u *updater) look(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if _, ok := parseVersion(version); !ok {
		return "", userError(nil, "This is a test build, it has no updates", "Get a release from GitHub.")
	}
	found, err := u.newest(ctx)
	if err != nil {
		return "", userError(err, "GitHub could not be asked for a new version", "Check your internet connection and try again later.")
	}
	if c, ok := compareVersions(found, version); !ok || c <= 0 {
		found = ""
	}
	u.app.logger.Info("looked for updates", "newer", found)
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.busy {
		u.latest, u.err = found, nil
	}
	return found, nil
}

// watch looks once a day, by the clock on the wall: a computer that sleeps
// does not count the hours.
func (u *updater) watch(ctx context.Context) {
	if _, ok := parseVersion(version); !ok {
		return
	}
	var last time.Time
	for wait := 20 * time.Second; ; wait = 5 * time.Minute {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		set := u.app.store.get()
		if !set.LookForUpdates {
			continue
		}
		if now := time.Now().Round(0); now.Sub(last) >= updateEvery || now.Before(last) {
			last = now
			if _, err := u.look(ctx); err != nil {
				u.app.logger.Warn("look for updates", "err", err)
			}
		}
		u.tell(set)
	}
}

// tell installs a new version if the user wants that and nothing is going
// on, else it says once that there is one.
func (u *updater) tell(set settings) {
	u.mu.Lock()
	found, failed, told := u.latest, u.err != nil, u.told
	u.mu.Unlock()
	if found == "" {
		return
	}
	if set.AutoUpdate && !failed {
		if len(u.app.activeTunnels()) == 0 && !u.watched() && u.working.Load() == 0 {
			if err := u.install(); err != nil {
				u.app.logger.Warn("update by itself", "err", err)
			}
		}
		return
	}
	if told != found {
		u.mu.Lock()
		u.told = found
		u.mu.Unlock()
		tr := u.app.tr()
		u.app.onEvent(sprintf(tr.T("TunnelSwitch %s is out"), found), tr.T("Click here to update."), false)
	}
}

// start installs in the background; the page shows how far it is.
func (u *updater) start() error {
	if u.working.Load() > 1 { // this call is one of them
		return userError(nil, "Something is still running", "Wait until it is done, then update.")
	}
	go func() {
		if err := u.install(); err != nil {
			u.app.logger.Error("update", "err", err)
		}
	}()
	return nil
}

// install fetches the newest version, puts it in place and starts it.
func (u *updater) install() (err error) {
	u.mu.Lock()
	if u.busy {
		u.mu.Unlock()
		return nil
	}
	u.busy, u.percent, u.err = true, 0, nil
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		if err != nil { // else it stays busy until the program ends
			u.busy, u.err = false, err
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	found, err := u.newest(ctx)
	if err != nil {
		return errDownload(err)
	}
	if c, ok := compareVersions(found, version); !ok || c <= 0 {
		return userError(nil, "You have the newest version", "")
	}
	fresh := strings.TrimSuffix(u.exe, ".exe") + ".new.exe"
	defer os.Remove(fresh) // gone already when all went well
	if err := u.download(ctx, releaseBase+"/download/v"+found+"/", fresh); err != nil {
		return err
	}
	if err := checkStarts(ctx, fresh, found); err != nil {
		return userError(err, "The new version does not start on this computer", "Nothing was changed, the version you have goes on.")
	}
	if err := swapInNew(u.exe, fresh); err != nil {
		return errReplace(err)
	}
	u.app.logger.Info("update in place", "version", found)
	return u.restart()
}

func (u *updater) download(ctx context.Context, from, to string) error {
	resp, err := u.get(ctx, from+"SHA256SUMS.txt")
	if err != nil {
		return errDownload(err)
	}
	list, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close() // only read
	if err != nil {
		return errDownload(err)
	}
	want := parseSums(string(list))[releaseFile()]
	if want == "" {
		return errDownload(errors.New("no checksum for " + releaseFile()))
	}

	resp, err = u.get(ctx, from+releaseFile())
	if err != nil {
		return errDownload(err)
	}
	defer resp.Body.Close() // only read
	f, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return errReplace(err)
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, sum, &progress{u: u, all: resp.ContentLength}), io.LimitReader(resp.Body, updateMax))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return errDownload(err)
	}
	if have := hex.EncodeToString(sum.Sum(nil)); have != want {
		return errDownload(fmt.Errorf("checksum of %d bytes is %s, not %s", n, have, want))
	}
	return nil
}

type progress struct {
	u         *updater
	have, all int64
}

func (p *progress) Write(b []byte) (int, error) {
	p.have += int64(len(b))
	if p.all > 0 {
		p.u.mu.Lock()
		p.u.percent = int(min(100, p.have*100/p.all))
		p.u.mu.Unlock()
	}
	return len(b), nil
}

// restart starts the file that is in place now and ends this program. The
// new one waits for that (-after-update).
func (u *updater) restart() error {
	args := []string{"-autostart", fmt.Sprintf("-after-update=%d", os.Getpid())}
	if on := u.app.activeTunnels(); len(on) > 0 {
		args = append(args, "-connect="+strings.Join(on, ","))
	}
	if err := startProgram(u.exe, args...); err != nil {
		if back := restoreBackup(u.exe); back != nil {
			err = errors.Join(err, back)
		}
		return userError(err, "The new version does not start on this computer", "Nothing was changed, the version you have goes on.")
	}
	u.quit()
	return nil
}

// back brings the version before back. It would be updated again at once, so
// updating by itself is off afterwards.
func (u *updater) back() error {
	if u.working.Load() > 1 {
		return userError(nil, "Something is still running", "Wait until it is done, then update.")
	}
	if err := u.app.store.change(func(s *settings) error { s.AutoUpdate = false; return nil }); err != nil {
		return err
	}
	if err := restoreBackup(u.exe); err != nil {
		return errReplace(err)
	}
	u.app.logger.Info("version before is back")
	time.AfterFunc(300*time.Millisecond, func() { // the answer still has to reach the page
		if err := u.restart(); err != nil {
			u.app.logger.Error("restart", "err", err)
		}
	})
	return nil
}

func errDownload(err error) error {
	return userError(err, "The new version could not be loaded", "Nothing was changed. Try again later, or get it from GitHub yourself.")
}

func errReplace(err error) error {
	return userError(err, "TunnelSwitch cannot replace its own file", "Maybe it lies in a folder you may not write to. Get the new version from GitHub and replace the file yourself.")
}

type updateState struct {
	Version string   `json:"version"` // a newer one, "" for none
	Notes   string   `json:"notes"`
	Busy    bool     `json:"busy"`
	Percent int      `json:"percent"`
	Problem *problem `json:"problem"`
	Back    bool     `json:"back"` // the version before is there
}

func (p *pageServer) updateState() updateState {
	u := p.updates
	u.mu.Lock()
	defer u.mu.Unlock()
	out := updateState{Version: u.latest, Busy: u.busy, Percent: u.percent, Problem: p.problem(u.err)}
	if u.latest != "" {
		out.Notes = releaseBase + "/tag/v" + u.latest
	}
	_, err := os.Stat(u.exe + ".bak")
	out.Back = err == nil
	return out
}
