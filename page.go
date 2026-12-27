// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// The page: a small web server for the browser tab the program opened
// (webguard.go), with the state of all tunnels and one address per action.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"sync/atomic"
	"time"
)

const (
	// pagePort is tried first, so the address stays the same.
	pagePort = 8791
	// bodyMax: the largest thing the page sends is a key file.
	bodyMax = 256 << 10
	// slowAction: setting up a server may take a while.
	slowAction = 3 * time.Minute
)

type pageServer struct {
	app       *app
	guard     *webGuard
	server    *http.Server
	quit      func()
	autostart autostarter
	updates   *updater
	working   atomic.Int32 // actions of the page that run
	seen      atomic.Int64 // when the page last asked, Unix time
}

// autostarter is "Start with Windows", a stand-in in tests.
type autostarter struct {
	enabled func() bool
	set     func(bool) error
}

func startPage(a *app, quit func()) (*pageServer, error) {
	ln, err := net.Listen("tcp4", guardListenAddr(pagePort))
	if err != nil {
		ln, err = net.Listen("tcp4", guardListenAddr(0)) // taken: any free port
	}
	if err != nil {
		return nil, userError(err, "TunnelSwitch cannot open its page", "Something blocks connections inside this computer, maybe security software.")
	}
	guard := newWebGuard(appID, ln.Addr().(*net.TCPAddr).Port, a.pageKey(), a.logger)
	guard.stranger = func(w http.ResponseWriter, _ *http.Request) {
		tr := a.tr()
		writePage(w, http.StatusForbidden, tr.T("TunnelSwitch does not know whose browser this is"),
			tr.T("It only lets the Windows user in who started it. If that is you: right click the icon of TunnelSwitch at the bottom right of the taskbar, choose “Copy the address of the page with the switches” and paste it here once. After that a bookmark is enough."))
	}
	p := &pageServer{app: a, guard: guard, quit: quit, autostart: autostarter{autostartEnabled, setAutostart}}
	p.updates = newUpdater(a, quit, &p.working, p.isOpen)
	p.server = &http.Server{Handler: guard.wrap(p.routes()), ReadHeaderTimeout: 10 * time.Second, ErrorLog: quietLog(), ConnContext: guard.connContext}
	go func() {
		if err := p.server.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			a.logger.Error("page server ended", "err", err)
		}
	}()
	return p, nil
}

func quietLog() *log.Logger { return slog.NewLogLogger(slog.DiscardHandler, slog.LevelError) }

func (p *pageServer) close() { p.server.Close() }

// address is the one for every browser of this user, and for a bookmark.
func (p *pageServer) address() string {
	return fmt.Sprintf("http://%s/", guardListenAddr(p.guard.port))
}

// copyAddress is the one for the clipboard: the bare one, but with the key
// after a browser was refused.
func (p *pageServer) copyAddress() string {
	if p.guard.refused.Load() {
		return p.guard.url()
	}
	return p.address()
}

// pageKey is the key of the page. If it cannot be read or saved, this run
// has one of its own and bookmarks work again after the address was copied.
func (a *app) pageKey() string {
	if plain, err := unseal(a.store.get().PageKey); err == nil && guardKeyOK(string(plain)) {
		return string(plain)
	}
	key := newGuardKey()
	sealed, err := seal([]byte(key))
	if err == nil {
		err = a.store.change(func(s *settings) error { s.PageKey = sealed; return nil })
	}
	if err != nil {
		a.logger.Warn("key of the page not saved", "err", err)
	}
	return key
}

// show opens the page in the browser the user chose. False: the user opens
// it, or the browser is gone. Never another one instead.
func (p *pageServer) show() bool {
	choice := p.app.store.get().PageBrowser
	if choice == pageOwn {
		return false
	}
	var err error
	if choice == "" || choice == pageStandard {
		err = openURL(p.guard.url())
	} else {
		list := findBrowsers()
		i := slices.IndexFunc(list, func(b browser) bool { return b.ID == choice })
		if i < 0 {
			return false
		}
		err = startProgram(list[i].exe, p.guard.url())
	}
	if err != nil {
		p.app.logger.Error("page not opened", "err", err)
	}
	return err == nil
}

// isOpen: a tab asked for the state just now.
func (p *pageServer) isOpen() bool { return time.Now().Unix()-p.seen.Load() <= 5 }

func (p *pageServer) routes() http.Handler {
	mux := http.NewServeMux()
	files, err := fs.Sub(uiFiles, "ui")
	if err != nil {
		panic(err) // embedded, cannot fail
	}
	static := http.FileServerFS(files)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		static.ServeHTTP(w, r)
	})
	mux.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		p.seen.Store(time.Now().Unix())
		p.answer(w, p.state(), nil)
	})

	action(mux, p, "connect", func(_ context.Context, q struct {
		ID       string `json:"id"`
		Password string `json:"password"`
		Remember bool   `json:"remember"`
	}) (any, error) {
		if q.Password != "" {
			return nil, p.app.connectWith(q.ID, q.Password, q.Remember)
		}
		return nil, p.app.connect(q.ID, false)
	})
	action(mux, p, "disconnect", func(_ context.Context, q idRequest) (any, error) {
		p.app.disconnect(q.ID)
		return nil, nil
	})
	action(mux, p, "trust", func(_ context.Context, q struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}) (any, error) {
		return nil, p.app.trust(q.ID, q.Key)
	})
	action(mux, p, "probe", func(ctx context.Context, q struct {
		Address string `json:"address"`
		Port    int    `json:"port"`
	}) (any, error) {
		return p.app.probe(ctx, q.Address, q.Port)
	})
	action(mux, p, "server/add", func(ctx context.Context, q struct {
		Name    string       `json:"name"`
		Host    string       `json:"host"`
		Port    int          `json:"port"`
		HostKey string       `json:"hostKey"`
		Login   loginRequest `json:"login"`
	}) (any, error) {
		s, script, err := p.app.addServer(ctx, q.Name, q.Host, q.Port, q.HostKey, q.Login)
		return map[string]string{"id": s.ID, "script": script}, err
	})
	action(mux, p, "server/login", func(ctx context.Context, q struct {
		ID    string       `json:"id"`
		Login loginRequest `json:"login"`
	}) (any, error) {
		script, err := p.app.changeLogin(ctx, q.ID, q.Login)
		return map[string]string{"id": q.ID, "script": script}, err
	})
	action(mux, p, "server/edit", func(_ context.Context, q struct {
		ID string `json:"id"`
		editRequest
	}) (any, error) {
		return nil, p.app.editServer(q.ID, q.editRequest)
	})
	action(mux, p, "server/remove", func(_ context.Context, q idRequest) (any, error) {
		return nil, p.app.removeServer(q.ID)
	})
	action(mux, p, "server/clean", func(ctx context.Context, q struct {
		ID    string     `json:"id"`
		Login typedLogin `json:"login"`
	}) (any, error) {
		return nil, p.app.cleanServer(ctx, q.ID, q.Login)
	})
	action(mux, p, "browser", func(_ context.Context, q struct {
		ID      string `json:"id"`
		Browser string `json:"browser"`
	}) (any, error) {
		return nil, p.app.openBrowser(q.ID, q.Browser)
	})
	action(mux, p, "forward", func(_ context.Context, q struct {
		ID    string `json:"id"`
		Index int    `json:"index"`
	}) (any, error) {
		return nil, p.app.openForward(q.ID, q.Index)
	})
	action(mux, p, "terminal", func(_ context.Context, q idRequest) (any, error) {
		return nil, p.app.openTerminal(q.ID)
	})
	action(mux, p, "settings", func(_ context.Context, q settingsRequest) (any, error) {
		return nil, p.saveSettings(q)
	})
	action(mux, p, "update/look", func(ctx context.Context, _ struct{}) (any, error) {
		found, err := p.updates.look(ctx)
		return map[string]string{"version": found}, err
	})
	action(mux, p, "update/install", func(context.Context, struct{}) (any, error) {
		return nil, p.updates.start()
	})
	action(mux, p, "update/back", func(context.Context, struct{}) (any, error) {
		return nil, p.updates.back()
	})
	action(mux, p, "quit", func(_ context.Context, _ struct{}) (any, error) {
		// The answer still has to reach the page.
		time.AfterFunc(300*time.Millisecond, p.quit)
		return nil, nil
	})
	return mux
}

type idRequest struct {
	ID string `json:"id"`
}

// action adds POST /api/NAME with a JSON body of type Q.
func action[Q any](mux *http.ServeMux, p *pageServer, name string, f func(context.Context, Q) (any, error)) {
	mux.HandleFunc("/api/"+name, requireJSON(func(w http.ResponseWriter, r *http.Request) {
		var q Q
		if err := json.NewDecoder(io.LimitReader(r.Body, bodyMax)).Decode(&q); err != nil {
			http.Error(w, "Bad request.", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), slowAction)
		defer cancel()
		p.working.Add(1)
		defer p.working.Add(-1)
		result, err := f(ctx, q)
		p.answer(w, result, err)
	}))
}

// answer sends the result, or the error in the language of the user. The
// technical cause only goes to the log.
func (p *pageServer) answer(w http.ResponseWriter, result any, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	var others *othersError
	if errors.As(err, &others) { // no failure: a question
		result, err = map[string]any{"others": others.list}, nil
	}
	if err != nil {
		p.app.logger.Warn("action failed", "err", err)
		w.WriteHeader(http.StatusUnprocessableEntity)
		result = p.problem(err)
	}
	if err := json.NewEncoder(w).Encode(result); err != nil {
		p.app.logger.Debug("answer not sent", "err", err)
	}
}

type problem struct {
	Msg  string `json:"msg"`
	Hint string `json:"hint"`
}

func (p *pageServer) problem(err error) *problem {
	if err == nil {
		return nil
	}
	tr := p.app.tr()
	var ue *UserError
	if errors.As(err, &ue) {
		return &problem{ue.message(tr), tr.T(ue.Hint)}
	}
	return &problem{tr.T("Something went wrong"), sprintf(tr.T("The log has the details: %s"), p.app.paths.LogFile)}
}

type settingsRequest struct {
	Language       string `json:"language"`
	CheckIP        bool   `json:"checkIP"`
	Notify         bool   `json:"notify"`
	OpenPage       bool   `json:"openPage"`
	Browser        string `json:"browser"` // the one for this page
	Autostart      bool   `json:"autostart"`
	LookForUpdates bool   `json:"lookForUpdates"`
	AutoUpdate     bool   `json:"autoUpdate"`
}

func (p *pageServer) saveSettings(q settingsRequest) error {
	switch q.Language {
	case langAuto, langEN, langDE:
	default:
		return fmt.Errorf("unknown language %q", q.Language)
	}
	if !validPageBrowser(q.Browser) {
		return fmt.Errorf("unknown browser %q", q.Browser)
	}
	if p.autostart.enabled() != q.Autostart {
		if err := p.autostart.set(q.Autostart); err != nil {
			return userError(err, "Start with Windows could not be changed", "Look in the settings of Windows under Apps > Startup.")
		}
	}
	err := p.app.store.change(func(s *settings) error {
		s.Language, s.CheckIP, s.Notify, s.OpenPage, s.PageBrowser = q.Language, q.CheckIP, q.Notify, q.OpenPage, q.Browser
		s.LookForUpdates, s.AutoUpdate = q.LookForUpdates, q.AutoUpdate
		return nil
	})
	p.app.onChange()
	return err
}

// ---- state -------------------------------------------------------------------

type pageState struct {
	Version  string          `json:"version"`
	Language string          `json:"language"` // the one to show
	Settings settingsRequest `json:"settings"`
	LogFile  string          `json:"logFile"`
	Update   updateState     `json:"update"`
	Browsers []pageBrowser   `json:"browsers"`
	Servers  []pageItem      `json:"servers"`
	// NextForward: a free port to suggest for a new service.
	NextForward int `json:"nextForward"`
}

type pageBrowser struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// pageItem is a server without its secrets.
type pageItem struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Host           string    `json:"host"`
	Port           int       `json:"port"`
	User           string    `json:"user"`
	Auth           string    `json:"auth"`
	Saved          bool      `json:"saved"` // the login is saved
	TunnelUser     bool      `json:"tunnelUser"`
	AdminUser      string    `json:"adminUser"`
	Terminal       string    `json:"terminal"` // the user of the terminal button
	Fingerprint    string    `json:"fingerprint"`
	ProxyPort      int       `json:"proxyPort"`
	ConnectOnStart bool      `json:"connectOnStart"`
	Browser        string    `json:"browser"`
	Forwards       []forward `json:"forwards"`

	State    string   `json:"state"`
	Problem  *problem `json:"problem"`
	Ask      string   `json:"ask"`
	AskKey   string   `json:"askKey"`   // the server key to say yes to
	AskPrint string   `json:"askPrint"` // its fingerprint
	Since    int64    `json:"since"`    // seconds connected
	Retry    int64    `json:"retry"`    // seconds until the next try
	ExitIP   string   `json:"exitIP"`
	Up       int64    `json:"up"`
	Down     int64    `json:"down"`
	Open     int64    `json:"open"`
}

func (p *pageServer) state() pageState {
	set := p.app.store.get()
	out := pageState{
		Version: version, Language: translatorFor(set.Language).lang, LogFile: p.app.paths.LogFile,
		Settings:    settingsRequest{set.Language, set.CheckIP, set.Notify, set.OpenPage, cmp.Or(set.PageBrowser, pageStandard), p.autostart.enabled(), set.LookForUpdates, set.AutoUpdate},
		Update:      p.updateState(),
		Browsers:    []pageBrowser{},
		Servers:     []pageItem{},
		NextForward: freePort(set.Servers, firstForwardPort),
	}
	for _, b := range findBrowsers() {
		out.Browsers = append(out.Browsers, pageBrowser{b.ID, b.Name})
	}
	for _, s := range set.Servers {
		out.Servers = append(out.Servers, p.item(s))
	}
	return out
}

func (p *pageServer) item(s server) pageItem {
	v := p.app.tunnel(s.ID).view()
	it := pageItem{
		ID: s.ID, Name: s.Name, Host: s.Host, Port: s.Port, User: s.User, Auth: s.Auth, Saved: s.Secret != "",
		TunnelUser: s.TunnelUser, AdminUser: s.AdminUser, Terminal: terminalUser(s), Fingerprint: fingerprintOf(s.HostKey),
		ProxyPort: s.ProxyPort, ConnectOnStart: s.ConnectOnStart, Browser: s.Browser, Forwards: s.Forwards,
		State: v.State, ExitIP: v.ExitIP, Up: v.Up, Down: v.Down, Open: v.Open,
	}
	if it.Forwards == nil {
		it.Forwards = []forward{}
	}
	if v.State == stateOn {
		it.Since = int64(time.Since(v.Since).Seconds())
	}
	if !v.RetryAt.IsZero() {
		it.Retry = max(0, int64(time.Until(v.RetryAt).Seconds()+0.5))
	}
	if v.Err != nil {
		it.Ask = p.app.askFor(s, v.Err)
		var hk *hostKeyError
		if errors.As(v.Err, &hk) {
			it.AskKey, it.AskPrint = publicLine(hk.Key), fingerprintOf(publicLine(hk.Key))
		}
		if it.Ask == askNothing {
			it.Problem = p.problem(v.Err)
		}
	}
	return it
}
