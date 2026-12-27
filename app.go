// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// What the program can do, for the page and for the icon alike: one tunnel
// per server of the list, any number of them at the same time.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
)

// What a tunnel needs from the user before it can go on.
const (
	askNothing    = ""
	askPassword   = "password"
	askHostKey    = "hostkey"        // never seen, say yes to the fingerprint
	askHostKeyNew = "hostkeyChanged" // another one than before
)

type app struct {
	logger *slog.Logger
	paths  appPaths
	store  *store

	// onChange and onEvent reach the icon; they must return at once.
	onChange func()
	onEvent  func(title, text string, warning bool)
	// onAsk: a tunnel waits for an answer only the page can ask for.
	onAsk func()

	mu      sync.Mutex
	tunnels map[string]*tunnel
	// passwords typed for this run only ("do not save"), by server.
	typed map[string]string
}

func newApp(logger *slog.Logger, paths appPaths, st *store) *app {
	return &app{
		logger: logger, paths: paths, store: st,
		onChange: func() {}, onEvent: func(string, string, bool) {}, onAsk: func() {},
		tunnels: map[string]*tunnel{}, typed: map[string]string{},
	}
}

func (a *app) tr() translator { return translatorFor(a.store.get().Language) }

func (a *app) tunnel(id string) *tunnel {
	a.mu.Lock()
	defer a.mu.Unlock()
	t := a.tunnels[id]
	if t == nil {
		t = &tunnel{
			id: id, logger: a.logger, state: stateOff, tr: a.tr,
			changed: func() { a.onChange() },
			event:   a.event,
			checkIP: func() bool { return a.store.get().CheckIP },
		}
		a.tunnels[id] = t
	}
	return t
}

// event tells the user what happened while the page may be closed.
func (a *app) event(id, state string) {
	s, err := a.store.server(id)
	if err != nil {
		return
	}
	v := a.tunnel(id).view()
	if state == stateError && a.askFor(s, v.Err) != askNothing {
		a.onAsk()
		return
	}
	if !a.store.get().Notify {
		return
	}
	tr := a.tr()
	switch state {
	case stateOn:
		a.onEvent(sprintf(tr.T("Connected to %s"), s.Name), sprintf(tr.T("Address for the browser: %s"), proxyAddress(s)), false)
	case stateWaiting:
		a.onEvent(sprintf(tr.T("The connection to %s was lost"), s.Name), tr.T("TunnelSwitch connects again by itself."), true)
	case stateError:
		if v.Err != nil {
			a.onEvent(sprintf(tr.T("Not connected to %s"), s.Name), errorText(tr, v.Err), true)
		}
	}
}

func proxyAddress(s server) string { return fmt.Sprintf("127.0.0.1:%d", s.ProxyPort) }

// askFor says what the user has to do about an error, if it is not simply
// an error.
func (a *app) askFor(s server, err error) string {
	var hk *hostKeyError
	switch {
	case errors.As(err, &hk) && hk.Known:
		return askHostKeyNew
	case errors.As(err, &hk):
		return askHostKey
	case errors.Is(err, errNeedPassword):
		return askPassword
	}
	return askNothing
}

var errNeedPassword = errors.New("a password is needed")

// loginOf finds the login of a server: sealed in the list, or typed before.
func (a *app) loginOf(s server) (login, error) {
	l := login{User: s.User}
	var secret []byte
	if s.Secret != "" {
		plain, err := unseal(s.Secret)
		if err != nil {
			if s.Auth == authPassword {
				a.logger.Warn("saved password not readable", "server", s.ID, "err", err)
				return l, errNeedPassword
			}
			return l, userError(err, "The saved key cannot be opened", "It belongs to another Windows account. Set up the server again here.")
		}
		secret = plain
	}
	if s.Auth == authKey {
		signer, err := ssh.ParsePrivateKey(secret)
		if err != nil {
			return l, userError(err, "The saved key cannot be opened", "It belongs to another Windows account. Set up the server again here.")
		}
		l.Signer = signer
		return l, nil
	}
	l.Password = string(secret)
	if l.Password == "" {
		a.mu.Lock()
		l.Password = a.typed[s.ID]
		a.mu.Unlock()
	}
	if l.Password == "" {
		return l, errNeedPassword
	}
	return l, nil
}

// connect switches a server on. What it needs from the user shows in the
// state of the tunnel (askFor).
func (a *app) connect(id string, patient bool) error {
	s, err := a.store.server(id)
	if err != nil {
		return err
	}
	t := a.tunnel(id)
	l, err := a.loginOf(s)
	if err != nil {
		t.fail(err)
		a.onChange()
		if errors.Is(err, errNeedPassword) {
			a.onAsk()
			return nil
		}
		return err
	}
	err = t.start(s, l, patient)
	a.onChange()
	return err
}

// fail shows an error that came before the tunnel was even tried.
func (t *tunnel) fail(err error) {
	t.stop()
	t.mu.Lock()
	t.state, t.err = stateError, err
	t.mu.Unlock()
}

func (a *app) disconnect(id string) {
	a.tunnel(id).stop()
	a.mu.Lock()
	delete(a.typed, id)
	a.mu.Unlock()
	a.onChange()
}

// connectWith takes the password the page asked for.
func (a *app) connectWith(id, password string, remember bool) error {
	if password == "" {
		return userError(nil, "The password is missing", "Type it in.")
	}
	if remember {
		sealed, err := seal([]byte(password))
		if err != nil {
			return err
		}
		if err := a.store.edit(id, func(s *server) { s.Secret = sealed }); err != nil {
			return err
		}
	} else {
		a.mu.Lock()
		a.typed[id] = password
		a.mu.Unlock()
	}
	return a.connect(id, false)
}

// trust saves the server key the user said yes to: exactly the one that was
// shown, not whatever the server shows by now.
func (a *app) trust(id, key string) error {
	var hk *hostKeyError
	if !errors.As(a.tunnel(id).view().Err, &hk) || publicLine(hk.Key) != key {
		return userError(nil, "The server shows another key by now", "Connect again and compare it once more.")
	}
	if err := a.store.edit(id, func(s *server) { s.HostKey = key }); err != nil {
		return err
	}
	a.logger.Info("server key trusted", "server", id, "fingerprint", ssh.FingerprintSHA256(hk.Key))
	return a.connect(id, false)
}

// probe looks who answers at an address, without signing in.
func (a *app) probe(ctx context.Context, address string, port int) (probeResult, error) {
	user, host, p, err := parseAddress(address)
	if err != nil {
		return probeResult{}, err
	}
	if p == 0 {
		p = port
	}
	if p == 0 {
		p = defaultSSHPort
	}
	if !validPort(p) {
		return probeResult{}, errPortRange()
	}
	client, err := dialSSH(ctx, host, p, "", login{User: "root"})
	var hk *hostKeyError
	if errors.As(err, &hk) {
		return probeResult{User: user, Host: host, Port: p, Key: publicLine(hk.Key), Fingerprint: ssh.FingerprintSHA256(hk.Key), Kind: hk.Key.Type()}, nil
	}
	if err == nil { // cannot be: without a known key nobody is signed in
		client.Close()
		err = errors.New("the server showed no key")
	}
	return probeResult{}, err
}

type probeResult struct {
	User        string `json:"user"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Key         string `json:"key"`
	Fingerprint string `json:"fingerprint"`
	Kind        string `json:"kind"`
}

// typedLogin is what the page sends for a login.
type typedLogin struct {
	User       string `json:"user"`
	Password   string `json:"password"`
	Key        string `json:"key"` // content of a key file
	Passphrase string `json:"passphrase"`
}

func (t typedLogin) read() (l login, key []byte, err error) {
	l = login{User: strings.TrimSpace(t.User), Password: t.Password}
	if !reUser.MatchString(l.User) {
		return l, nil, userError(nil, "%q is not a user name", "Use letters, digits, dot, dash and underscore.", l.User)
	}
	if strings.TrimSpace(t.Key) != "" {
		key, l.Signer, err = readKeyFile(t.Key, t.Passphrase)
		if err != nil {
			return l, nil, err
		}
	}
	if l.empty() {
		return l, nil, userError(nil, "Password or key file is missing", "One of the two is needed to sign in.")
	}
	return l, key, nil
}

// The ways a server gets its login.
const (
	wayTunnelUser = "tunnelUser" // make the tunnel user now, with an administrator's login
	wayPaste      = "paste"      // the same, but the user runs the script
	wayLogin      = "login"      // use a login that exists, root too
)

// loginRequest is how a server is to be signed in to from now on.
type loginRequest struct {
	Way      string     `json:"way"`
	Login    typedLogin `json:"login"`
	Remember bool       `json:"remember"` // save the password
	Others   string     `json:"others"`   // othersRemove, othersKeep; "" asks
}

// addServer makes a new entry. Nothing is saved unless the server took the
// login. script is for wayPaste.
func (a *app) addServer(ctx context.Context, name, host string, port int, hostKey string, req loginRequest) (s server, script string, err error) {
	id, err := newID()
	if err != nil {
		return s, "", err
	}
	all := a.store.get().Servers
	name = strings.TrimSpace(name)
	if name == "" {
		name = host
	}
	s = server{ID: id, Name: name, Host: host, Port: port, HostKey: hostKey, ProxyPort: freePort(all, firstProxyPort)}
	if hostKey == "" {
		return s, "", errors.New("the server key is missing")
	}
	script, err = a.giveLogin(ctx, &s, req)
	if err != nil {
		return s, "", err
	}
	if err := a.store.put(s); err != nil {
		return s, "", err
	}
	a.logger.Info("server added", "server", s.ID, "way", req.Way)
	a.onChange()
	return s, script, nil
}

// changeLogin gives an entry another way to sign in.
func (a *app) changeLogin(ctx context.Context, id string, req loginRequest) (script string, err error) {
	s, err := a.store.server(id)
	if err != nil {
		return "", err
	}
	if s.HostKey == "" {
		return "", userError(nil, "TunnelSwitch does not know this server yet", "Connect once and say yes to its fingerprint.")
	}
	script, err = a.giveLogin(ctx, &s, req)
	if err != nil {
		return "", err
	}
	a.disconnect(id)
	err = a.store.edit(id, func(now *server) {
		now.User, now.Auth, now.Secret, now.TunnelUser, now.AdminUser = s.User, s.Auth, s.Secret, s.TunnelUser, s.AdminUser
	})
	a.logger.Info("login changed", "server", id, "way", req.Way)
	return script, err
}

// giveLogin fills in user, kind and sealed secret, after trying them.
func (a *app) giveLogin(ctx context.Context, s *server, req loginRequest) (script string, err error) {
	if req.Way == wayLogin {
		l, key, err := req.Login.read()
		if err != nil {
			return "", err
		}
		client, err := dialSSH(ctx, s.Host, s.Port, s.HostKey, l)
		if err != nil {
			return "", err
		}
		err = mayForward(ctx, client, s.Port)
		client.Close()
		if err != nil {
			return "", err
		}
		s.User, s.TunnelUser, s.AdminUser, s.Secret = l.User, false, l.User, ""
		if key != nil {
			s.Auth = authKey
			s.Secret, err = seal(key)
			return "", err
		}
		s.Auth = authPassword
		if req.Remember {
			s.Secret, err = seal([]byte(l.Password))
			return "", err
		}
		a.mu.Lock()
		a.typed[s.ID] = l.Password
		a.mu.Unlock()
		return "", nil
	}

	private, public, err := newKeyPair(markOf(s.ID))
	if err != nil {
		return "", err
	}
	sealed, err := seal(private)
	if err != nil {
		return "", err
	}
	switch req.Way {
	case wayTunnelUser:
		admin, _, err := req.Login.read()
		if err != nil {
			return "", err
		}
		if err := setupTunnelUser(ctx, *s, a.origin(), cmp.Or(req.Others, othersAsk), admin, private, public); err != nil {
			return "", err
		}
		s.AdminUser = admin.User
	case wayPaste:
		filled, err := fillSetup(public, s.ID, a.origin(), othersKeep) // pasted, so nobody can be asked
		if err != nil {
			return "", err
		}
		script = pasteBlock(filled)
	default:
		return "", fmt.Errorf("unknown way %q", req.Way)
	}
	s.User, s.Auth, s.Secret, s.TunnelUser = tunnelUserName, authKey, sealed, true
	return script, nil
}

// cleanServer takes the tunnel user off the server again.
func (a *app) cleanServer(ctx context.Context, id string, admin typedLogin) error {
	s, err := a.store.server(id)
	if err != nil {
		return err
	}
	l, _, err := admin.read()
	if err != nil {
		return err
	}
	a.disconnect(id)
	if err := removeTunnelUser(ctx, s, l); err != nil {
		return err
	}
	a.logger.Info("tunnel user removed from the server", "server", id)
	return a.removeServer(id)
}

// editRequest is what the settings of a server can change.
type editRequest struct {
	Name           string    `json:"name"`
	Host           string    `json:"host"`
	Port           int       `json:"port"`
	ProxyPort      int       `json:"proxyPort"`
	ConnectOnStart bool      `json:"connectOnStart"`
	Forwards       []forward `json:"forwards"`
}

func (a *app) editServer(id string, req editRequest) error {
	before, err := a.store.server(id)
	if err != nil {
		return err
	}
	err = a.store.edit(id, func(s *server) {
		if s.Host != req.Host || s.Port != req.Port {
			s.HostKey = "" // maybe another computer: ask again
		}
		s.Name, s.Host, s.Port = strings.TrimSpace(req.Name), strings.TrimSpace(req.Host), req.Port
		s.ProxyPort, s.ConnectOnStart = req.ProxyPort, req.ConnectOnStart
		s.Forwards = nil
		for _, f := range req.Forwards {
			f.Name, f.Target = strings.TrimSpace(f.Name), strings.TrimSpace(f.Target)
			s.Forwards = append(s.Forwards, f)
		}
	})
	if err != nil {
		return err
	}
	after, err := a.store.server(id)
	if err != nil {
		return err
	}
	if sameTunnel(before, after) {
		a.onChange()
		return nil
	}
	t := a.tunnel(id)
	running := active(t.view().State)
	if before.ProxyPort != after.ProxyPort {
		t.close()
	}
	if running {
		return a.connect(id, false)
	}
	a.reserve(after)
	a.onChange()
	return nil
}

// sameTunnel: nothing changed that a running tunnel would have to take over.
func sameTunnel(a, b server) bool {
	return a.Host == b.Host && a.Port == b.Port && a.ProxyPort == b.ProxyPort && fmt.Sprint(a.Forwards) == fmt.Sprint(b.Forwards)
}

func (a *app) removeServer(id string) error {
	if err := a.store.remove(id); err != nil {
		return err
	}
	a.mu.Lock()
	t := a.tunnels[id]
	delete(a.tunnels, id)
	delete(a.typed, id)
	a.mu.Unlock()
	if t != nil {
		t.close()
	}
	removeProfiles(a.logger, filepath.Join(a.paths.DataDir, "browser"), id)
	a.logger.Info("server removed", "server", id)
	a.onChange()
	return nil
}

// activeTunnels are the servers whose tunnel is on or on the way.
func (a *app) activeTunnels() (ids []string) {
	for _, s := range a.store.get().Servers {
		if active(a.tunnel(s.ID).view().State) {
			ids = append(ids, s.ID)
		}
	}
	return ids
}

// startAll connects what is marked "connect at start". The addresses of the
// others are there too, and refuse.
func (a *app) startAll(again []string) {
	for _, s := range a.store.get().Servers {
		if !s.ConnectOnStart && !slices.Contains(again, s.ID) {
			a.reserve(s)
			continue
		}
		if err := a.connect(s.ID, true); err != nil {
			a.logger.Warn("connect at start", "server", s.ID, "err", err)
			a.event(s.ID, stateError)
		}
	}
}

// reserve opens the address of a server that is off. If that fails,
// connecting says so to the user.
func (a *app) reserve(s server) {
	if err := a.tunnel(s.ID).reserve(s); err != nil {
		a.logger.Warn("address not open yet", "server", s.ID, "err", err)
	}
}

// closeAll ends every tunnel, side by side.
func (a *app) closeAll() {
	a.mu.Lock()
	var wg sync.WaitGroup
	for _, t := range a.tunnels {
		wg.Go(t.close)
	}
	a.mu.Unlock()
	wg.Wait()
}

// overall is the one state the icon shows.
func (a *app) overall() string {
	a.mu.Lock()
	tunnels := make([]*tunnel, 0, len(a.tunnels))
	for _, t := range a.tunnels {
		tunnels = append(tunnels, t)
	}
	a.mu.Unlock()
	rank := map[string]int{stateOff: 0, stateOn: 1, stateConnecting: 2, stateWaiting: 3, stateError: 4}
	worst := stateOff
	for _, t := range tunnels {
		if s := t.view().State; rank[s] > rank[worst] {
			worst = s
		}
	}
	return worst
}

// active: the switch of a tunnel in this state is on.
func active(state string) bool { return state != stateOff && state != stateError }

// summary is the text at the icon: what is connected.
func (a *app) summary() string {
	tr := a.tr()
	var lines []string
	for _, s := range a.store.get().Servers {
		switch a.tunnel(s.ID).view().State {
		case stateOn:
			lines = append(lines, sprintf(tr.T("Connected to %s"), s.Name))
		case stateConnecting, stateWaiting:
			lines = append(lines, sprintf(tr.T("Connecting to %s"), s.Name))
		case stateError:
			lines = append(lines, sprintf(tr.T("Not connected to %s"), s.Name))
		}
	}
	if len(lines) == 0 {
		return appName + ": " + tr.T("off")
	}
	return strings.Join(lines, "\n")
}

// openBrowser starts a browser that goes through the tunnel of a server.
func (a *app) openBrowser(id, browserID string) error {
	s, err := a.store.server(id)
	if err != nil {
		return err
	}
	if a.tunnel(id).view().State != stateOn {
		return errNotConnected()
	}
	for _, b := range findBrowsers() {
		if b.ID != browserID {
			continue
		}
		if err := startBrowser(b, filepath.Join(a.paths.DataDir, "browser"), s, ""); err != nil {
			return err
		}
		a.logger.Info("browser started", "server", id, "browser", b.Name)
		return a.store.edit(id, func(s *server) { s.Browser = b.ID })
	}
	return userError(nil, "This browser is no longer there", "Choose another one.")
}

func errNotConnected() error {
	return userError(nil, "The tunnel is not connected", "Connect first.")
}

// openForward opens a service with the program for it.
func (a *app) openForward(id string, index int) error {
	s, err := a.store.server(id)
	if err != nil {
		return err
	}
	if a.tunnel(id).view().State != stateOn {
		return errNotConnected()
	}
	if index < 0 || index >= len(s.Forwards) {
		return userError(nil, "This service is no longer in the list", "Load the page again.")
	}
	// A web page is opened by the page itself, in the browser it is in.
	if f := s.Forwards[index]; f.Kind == kindRDP {
		return startRemoteDesktop(fmt.Sprintf("127.0.0.1:%d", f.Port))
	}
	return userError(nil, "There is no program for this service", "Use its address in the program you need it for.")
}

// openTerminal opens a window with ssh, which asks for the login itself.
func (a *app) openTerminal(id string) error {
	s, err := a.store.server(id)
	if err != nil {
		return err
	}
	return startTerminal(terminalUser(s), s.Host, s.Port)
}

// terminalUser: the tunnel user has no shell, so it is the login the
// server was set up with, else root.
func terminalUser(s server) string {
	switch {
	case s.AdminUser != "":
		return s.AdminUser
	case s.TunnelUser:
		return "root"
	}
	return s.User
}
