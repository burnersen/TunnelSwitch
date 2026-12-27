// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// Servers and settings, one JSON file only the program writes. Passwords
// and keys in it are sealed for the Windows account (secret_windows.go).
package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	storeVersion = 1

	firstProxyPort = 1080
	defaultSSHPort = 22
	rdpPort        = 3389
	// firstForwardPort: where the page starts to suggest ports for services.
	firstForwardPort = 13389

	authKey      = "key"
	authPassword = "password"

	maxNameLen  = 60
	maxServers  = 100
	maxForwards = 50
)

// server is one entry of the list.
type server struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Host string `json:"host"`
	Port int    `json:"port"`
	User string `json:"user"`

	Auth   string `json:"auth"`             // authKey or authPassword
	Secret string `json:"secret,omitempty"` // sealed key (PEM) or password; empty: ask

	// HostKey is the key the server proved itself with when the user said
	// yes to its fingerprint ("ssh-ed25519 AAAA..."). Another one stops
	// the connection.
	HostKey string `json:"hostKey,omitempty"`

	// TunnelUser: TunnelSwitch made the user of this entry on the server.
	// AdminUser is the login it was made with, for the terminal button.
	TunnelUser bool   `json:"tunnelUser,omitempty"`
	AdminUser  string `json:"adminUser,omitempty"`

	ProxyPort      int       `json:"proxyPort"`
	ConnectOnStart bool      `json:"connectOnStart,omitempty"`
	Browser        string    `json:"browser,omitempty"` // the one used last
	Forwards       []forward `json:"forwards,omitempty"`
}

// forward makes one service behind the server reachable at a port of this
// computer.
type forward struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"` // "rdp", "web" or "other": what the open button does
	Port   int    `json:"port"` // on this computer
	Target string `json:"target"`
}

const (
	kindRDP   = "rdp"
	kindWeb   = "web"
	kindOther = "other"
)

// settings is the whole file.
type settings struct {
	Version  int    `json:"version"`
	Language string `json:"language"`
	CheckIP  bool   `json:"checkIP"`
	Notify   bool   `json:"notify"`
	OpenPage bool   `json:"openPage"` // show the page at a start by hand
	// PageBrowser opens the page: "" not asked yet, pageStandard, pageOwn
	// (the user opens it, with a bookmark) or the ID of a browser.
	PageBrowser string `json:"pageBrowser"`
	PageKey     string `json:"pageKey"` // sealed; the same for ever, or a bookmark would end
	// LookForUpdates once a day; AutoUpdate installs by itself.
	LookForUpdates bool     `json:"lookForUpdates"`
	AutoUpdate     bool     `json:"autoUpdate"`
	Servers        []server `json:"servers"`
}

const (
	pageStandard = "standard"
	pageOwn      = "own"
)

func validPageBrowser(id string) bool {
	_, known := knownBrowsers[id]
	return known || id == pageStandard || id == pageOwn
}

func defaultSettings() settings {
	return settings{Version: storeVersion, Language: langAuto, CheckIP: true, Notify: true, OpenPage: true, LookForUpdates: true, Servers: []server{}}
}

// store guards the settings. Everything outside works with copies.
type store struct {
	mu   sync.Mutex
	path string
	data settings
}

// openStore reads the file. A file that cannot be understood is never
// written over: it is kept beside as .broken-DATE and the list starts empty.
func openStore(path string, now time.Time) (st *store, warning error, err error) {
	st = &store{path: path, data: defaultSettings()}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil, nil
	}
	if err != nil {
		return nil, nil, fileError(err, path)
	}
	data := defaultSettings()
	if err := json.Unmarshal(raw, &data); err != nil {
		kept := path + ".broken-" + now.Format("20060102-150405")
		if err := os.Rename(path, kept); err != nil {
			return nil, nil, fileError(err, path)
		}
		return st, userError(err, "The list of servers was damaged and starts empty", "The damaged file is kept beside it, with .broken in its name."), nil
	}
	if data.Version > storeVersion {
		return nil, nil, userError(nil, "The list of servers comes from a newer version of TunnelSwitch", "Use the newer version, or move the file TunnelSwitch.json away.")
	}
	data.Version = storeVersion
	if data.Servers == nil {
		data.Servers = []server{}
	}
	st.data = data
	return st, nil, nil
}

func (st *store) get() settings {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.data.clone()
}

// pageAtStart: without a server there is nothing to do but add one.
func (s settings) pageAtStart() bool { return s.OpenPage || len(s.Servers) == 0 }

func (s settings) clone() settings {
	s.Servers = slices.Clone(s.Servers)
	for i := range s.Servers {
		s.Servers[i].Forwards = slices.Clone(s.Servers[i].Forwards)
	}
	return s
}

// change applies f to a copy and keeps it only when it could be saved.
func (st *store) change(f func(*settings) error) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	next := st.data.clone()
	if err := f(&next); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFileAtomic(st.path, append(raw, '\n'), 0o600); err != nil {
		return fileError(err, st.path)
	}
	st.data = next
	return nil
}

func (st *store) server(id string) (server, error) {
	for _, s := range st.get().Servers {
		if s.ID == id {
			return s, nil
		}
	}
	return server{}, errNoServer()
}

func errNoServer() error {
	return userError(nil, "This server is no longer in the list", "Load the page again.")
}

// put adds or replaces one server.
func (st *store) put(s server) error {
	return st.change(func(all *settings) error {
		for i := range all.Servers {
			if all.Servers[i].ID == s.ID {
				all.Servers[i] = s
				return checkServer(s, all.Servers)
			}
		}
		if len(all.Servers) >= maxServers {
			return userError(nil, "The list is full", "Remove a server you no longer need.")
		}
		all.Servers = append(all.Servers, s)
		return checkServer(s, all.Servers)
	})
}

// edit changes one server that must still be in the list.
func (st *store) edit(id string, f func(*server)) error {
	return st.change(func(all *settings) error {
		for i := range all.Servers {
			if all.Servers[i].ID == id {
				f(&all.Servers[i])
				return checkServer(all.Servers[i], all.Servers)
			}
		}
		return errNoServer()
	})
}

func (st *store) remove(id string) error {
	return st.change(func(all *settings) error {
		all.Servers = slices.DeleteFunc(all.Servers, func(s server) bool { return s.ID == id })
		return nil
	})
}

func newID() (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("make an id: %w", err)
	}
	return hex.EncodeToString(b), nil
}

var (
	reHost = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	// reUser: what Linux and Windows allow as a login name, without
	// anything a command line could take for something else.
	reUser = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`)
)

func validHost(h string) bool {
	if reHost.MatchString(h) {
		return true
	}
	a, err := netip.ParseAddr(h)
	return err == nil && a.Zone() == ""
}

func validPort(p int) bool { return p >= 1 && p <= 65535 }

// checkServer checks an entry before it is saved: also against the ports
// of all the others, because several tunnels may be on at once.
func checkServer(s server, all []server) error {
	if s.Name == "" || len([]rune(s.Name)) > maxNameLen {
		return userError(nil, "The name is missing or too long", "Use up to 60 characters.")
	}
	if !validHost(s.Host) {
		return userError(nil, "%q is not an address", "Type a name such as server.example.com or an IP address.", s.Host)
	}
	if !reUser.MatchString(s.User) {
		return userError(nil, "%q is not a user name", "Use letters, digits, dot, dash and underscore.", s.User)
	}
	if !validPort(s.Port) || !validPort(s.ProxyPort) {
		return errPortRange()
	}
	if len(s.Forwards) > maxForwards {
		return userError(nil, "The list is full", "Remove a service you no longer need.")
	}
	for _, f := range s.Forwards {
		if f.Name == "" || len([]rune(f.Name)) > maxNameLen {
			return userError(nil, "The name is missing or too long", "Use up to 60 characters.")
		}
		if !validPort(f.Port) {
			return errPortRange()
		}
		if _, _, err := splitTarget(f.Target); err != nil {
			return err
		}
		if f.Kind != kindRDP && f.Kind != kindWeb && f.Kind != kindOther {
			return fmt.Errorf("unknown kind of service %q", f.Kind)
		}
	}
	used := map[int]string{}
	for _, o := range all {
		ports := []int{o.ProxyPort}
		for _, f := range o.Forwards {
			ports = append(ports, f.Port)
		}
		for _, p := range ports {
			if name, taken := used[p]; taken {
				return userError(nil, "Port %d is used twice, by %s and %s", "Every address on this computer needs its own port.", p, name, o.Name)
			}
			used[p] = o.Name
		}
	}
	return nil
}

func errPortRange() error {
	return userError(nil, "A port must be between 1 and 65535", "Correct the number.")
}

// freePort is the first port from start on that no entry and no other program
// uses.
func freePort(all []server, start int) int {
	used := map[int]bool{}
	for _, s := range all {
		used[s.ProxyPort] = true
		for _, f := range s.Forwards {
			used[f.Port] = true
		}
	}
	for p := start; p <= 65535; p++ {
		if !used[p] && portOpens(p) {
			return p
		}
	}
	return start
}

func portOpens(port int) bool {
	l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	_ = l.Close() // ignore: only tried
	return true
}

// splitTarget reads "127.0.0.1:3389", "[::1]:80" or "nas.local:5000".
func splitTarget(t string) (host string, port int, err error) {
	host, port, ok := cutPort(t)
	if !ok || port == 0 || !validHost(host) {
		return "", 0, userError(nil, "%q is not an address with a port", "Type it like 127.0.0.1:3389.", t)
	}
	return host, port, nil
}

// cutPort splits host and port; port is 0 when there is none.
func cutPort(s string) (host string, port int, ok bool) {
	if a, err := netip.ParseAddr(strings.Trim(s, "[]")); err == nil {
		return a.String(), 0, true
	}
	i := strings.LastIndexByte(s, ':')
	if i < 0 {
		return s, 0, s != ""
	}
	n, err := strconv.Atoi(s[i+1:])
	if err != nil || !validPort(n) {
		return "", 0, false
	}
	return strings.Trim(s[:i], "[]"), n, true
}

// parseAddress reads what people paste as a server: "server.example.com",
// "root@1.2.3.4:2222", "ssh://root@server" or "ssh -p 2222 root@server".
// user and port are empty and 0 when they are not in it.
func parseAddress(in string) (user, host string, port int, err error) {
	bad := userError(nil, "%q is not an address", "Type a name such as server.example.com or an IP address.", in)
	fields := strings.Fields(in)
	if len(fields) > 1 && fields[0] == "ssh" {
		fields = fields[1:]
		for i := 0; i+1 < len(fields); i++ {
			if fields[i] == "-p" {
				n, err := strconv.Atoi(fields[i+1])
				if err != nil || !validPort(n) {
					return "", "", 0, errPortRange()
				}
				port = n
				fields = slices.Delete(fields, i, i+2)
				break
			}
		}
	}
	if len(fields) != 1 {
		return "", "", 0, bad
	}
	rest := strings.TrimSuffix(strings.TrimPrefix(fields[0], "ssh://"), "/")
	if u, h, found := strings.Cut(rest, "@"); found {
		user, rest = u, h
		if !reUser.MatchString(user) {
			return "", "", 0, userError(nil, "%q is not a user name", "Use letters, digits, dot, dash and underscore.", user)
		}
	}
	h, p, ok := cutPort(rest)
	if !ok || !validHost(h) {
		return "", "", 0, bad
	}
	if p != 0 {
		port = p
	}
	return user, strings.ToLower(h), port, nil
}
