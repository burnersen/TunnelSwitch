// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// One tunnel: connect, watch, connect again after a loss, disconnect.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
)

// The states of a tunnel, as the page and the icon know them.
const (
	stateOff        = "off"
	stateConnecting = "connecting"
	stateOn         = "on"
	stateWaiting    = "waiting" // lost, tries again by itself
	stateError      = "error"
)

var (
	// aliveEvery and aliveWait notice a dead line (router, sleep, WLAN)
	// after half a minute. Variables, so tests do not wait that long.
	aliveEvery = 15 * time.Second
	aliveWait  = 15 * time.Second
	// retryAfter: the pauses between tries, the last one again and again.
	retryAfter = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second, time.Minute}
	// steadyAfter: a connection that held this long starts the pauses anew.
	steadyAfter = time.Minute
)

// ipServices answer with the address they were called from, nothing else.
var ipServices = []string{"https://checkip.amazonaws.com", "https://api.ipify.org"}

// tunnel belongs to one server of the list.
type tunnel struct {
	id      string
	logger  *slog.Logger
	changed func()                 // something the user sees is different
	event   func(id, state string) // connected, lost, failed: for notifications
	tr      func() translator
	checkIP func() bool

	up, down atomic.Int64
	open     atomic.Int64

	// switching lets only one start or stop at a time change the tunnel.
	switching sync.Mutex

	mu       sync.Mutex
	srv      server
	state    string
	err      error
	since    time.Time
	retryAt  time.Time
	exitIP   string
	client   *ssh.Client
	cancel   context.CancelFunc
	finished chan struct{} // closed when run has ended
	proxy    *proxy
	forwards []*portForward
}

// tunnelView is a copy of what can be shown.
type tunnelView struct {
	State    string
	Err      error
	Since    time.Time
	RetryAt  time.Time
	ExitIP   string
	Up, Down int64
	Open     int64
}

func (t *tunnel) view() tunnelView {
	t.mu.Lock()
	defer t.mu.Unlock()
	return tunnelView{t.state, t.err, t.since, t.retryAt, t.exitIP, t.up.Load(), t.down.Load(), t.open.Load()}
}

// start switches the tunnel on. patient: nobody is watching (start of the
// program), so a server that cannot be reached yet is tried again.
func (t *tunnel) start(srv server, l login, patient bool) error {
	t.switching.Lock()
	defer t.switching.Unlock()
	t.stopNow()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.srv = srv
	if err := t.listenLocked(); err != nil {
		t.state, t.err = stateError, err
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.cancel, t.finished = cancel, make(chan struct{})
	t.state, t.err, t.exitIP, t.retryAt = stateConnecting, nil, "", time.Time{}
	t.up.Store(0)
	t.down.Store(0)
	go t.run(ctx, srv, l, patient, t.finished)
	return nil
}

// stop switches off and waits until everything is closed. The address for
// the browser stays and refuses.
func (t *tunnel) stop() {
	t.switching.Lock()
	defer t.switching.Unlock()
	t.stopNow()
}

func (t *tunnel) stopNow() {
	t.mu.Lock()
	cancel, finished := t.cancel, t.finished
	t.cancel, t.finished = nil, nil
	t.mu.Unlock()
	if cancel != nil {
		cancel()
		<-finished
	}
	t.mu.Lock()
	t.state, t.err, t.exitIP, t.retryAt = stateOff, nil, "", time.Time{}
	t.closeForwardsLocked()
	t.mu.Unlock()
}

// close is stop, and the address goes too (server removed, program ends).
func (t *tunnel) close() {
	t.stop()
	t.mu.Lock()
	p := t.proxy
	t.proxy = nil
	t.mu.Unlock()
	if p != nil {
		p.close()
	}
}

// reserve opens the address for the browser while the tunnel is off: it
// refuses, so a program that has it entered says why it gets nothing.
func (t *tunnel) reserve(srv server) error {
	t.switching.Lock()
	defer t.switching.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cancel != nil { // on already
		return nil
	}
	t.srv = srv
	return t.listenProxyLocked()
}

// listenLocked opens the ports on this computer, only for this computer.
func (t *tunnel) listenLocked() error {
	if err := t.listenProxyLocked(); err != nil {
		return err
	}
	for _, f := range t.srv.Forwards {
		pf, err := newPortForward(f, t.dial)
		if err != nil {
			t.closeForwardsLocked()
			return err
		}
		t.forwards = append(t.forwards, pf)
	}
	return nil
}

func (t *tunnel) listenProxyLocked() error {
	want := fmt.Sprintf("127.0.0.1:%d", t.srv.ProxyPort)
	if t.proxy != nil && t.proxy.ln.Addr().String() != want {
		t.proxy.close()
		t.proxy = nil
	}
	if t.proxy == nil {
		ln, err := net.Listen("tcp4", want)
		if err != nil {
			return errPortTaken(err, t.srv.ProxyPort)
		}
		t.proxy = newProxy(ln, t.dial, t.tr, func() string { t.mu.Lock(); defer t.mu.Unlock(); return t.srv.Name })
	}
	return nil
}

func errPortTaken(err error, port int) error {
	return userError(err, "Port %d on this computer is taken by another program", "Choose another port in the settings of this server.", port)
}

func (t *tunnel) closeForwardsLocked() {
	for _, f := range t.forwards {
		f.close()
	}
	t.forwards = nil
}

// run holds the connection until ctx ends or trying again is no use.
func (t *tunnel) run(ctx context.Context, srv server, l login, patient bool, finished chan struct{}) {
	defer close(finished)
	log := t.logger.With("server", srv.ID)
	tries := 0
	for {
		client, err := dialSSH(ctx, srv.Host, srv.Port, srv.HostKey, l)
		if err == nil {
			err = mayForward(ctx, client, srv.Port)
			if err != nil {
				client.Close()
			}
		}
		if err == nil {
			began := time.Now()
			log.Info("connected")
			t.set(stateOn, nil, client, time.Time{})
			t.event(srv.ID, stateOn)
			go t.askIP(ctx, client)
			err = t.hold(ctx, client)
			client.Close()
			t.set(stateWaiting, err, nil, time.Time{})
			if ctx.Err() == nil {
				log.Warn("connection lost", "err", err, "after", time.Since(began).Round(time.Second))
				t.event(srv.ID, stateWaiting)
				err = userError(err, "The connection to %s was lost", "TunnelSwitch connects again by itself.", srv.Name)
			}
			patient = true
			if time.Since(began) >= steadyAfter {
				tries = 0
			}
		}
		if ctx.Err() != nil {
			log.Info("disconnected")
			return
		}
		if permanent(err) || !patient {
			log.Warn("not connected", "err", err)
			t.set(stateError, err, nil, time.Time{})
			t.event(srv.ID, stateError)
			return
		}
		pause := retryAfter[min(tries, len(retryAfter)-1)]
		tries++
		log.Info("trying again", "in", pause, "err", err)
		t.set(stateWaiting, err, nil, time.Now().Add(pause))
		select {
		case <-ctx.Done():
			log.Info("disconnected")
			return
		case <-time.After(pause):
		}
	}
}

func (t *tunnel) set(state string, err error, client *ssh.Client, retryAt time.Time) {
	t.mu.Lock()
	t.state, t.err, t.client, t.retryAt = state, err, client, retryAt
	if state == stateOn {
		t.since = time.Now()
	} else {
		t.exitIP = ""
	}
	p := t.proxy
	t.mu.Unlock()
	if client == nil && p != nil {
		p.out.CloseIdleConnections()
	}
	t.changed()
}

// mayForward asks the server for one connection to itself. Only a clear
// "prohibited" counts; that nothing answers there is fine.
func mayForward(ctx context.Context, client *ssh.Client, port int) error {
	ctx, cancel := context.WithTimeout(ctx, remoteTimeout)
	defer cancel()
	c, err := client.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", fmt.Sprint(port)))
	if err == nil {
		c.Close()
		return nil
	}
	var refused *ssh.OpenChannelError
	if errors.As(err, &refused) && refused.Reason == ssh.Prohibited {
		return userError(errors.Join(errForbidden, err), "The server lets you sign in, but allows no tunnels", "In its /etc/ssh/sshd_config AllowTcpForwarding must be yes.")
	}
	return nil
}

// hold returns when the connection is gone or ctx ends.
func (t *tunnel) hold(ctx context.Context, client *ssh.Client) error {
	gone := make(chan error, 1)
	go func() { gone <- client.Wait() }()
	tick := time.NewTicker(aliveEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-gone:
			if err == nil {
				err = io.EOF
			}
			return err
		case <-tick.C:
			answered := make(chan error, 1)
			go func() {
				_, _, err := client.SendRequest("keepalive@openssh.com", true, nil)
				answered <- err
			}()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case err := <-answered:
				if err != nil {
					return err
				}
			case <-time.After(aliveWait):
				return errors.New("no sign of life from the server")
			}
		}
	}
}

// dial opens a connection from the server. It never falls back to this
// computer.
func (t *tunnel) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	t.mu.Lock()
	client := t.client
	t.mu.Unlock()
	if client == nil {
		return nil, errTunnelOff
	}
	c, err := client.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	t.open.Add(1)
	return &countedConn{Conn: c, up: &t.up, down: &t.down, open: &t.open}, nil
}

// askIP finds out what address web pages see now.
func (t *tunnel) askIP(ctx context.Context, client *ssh.Client) {
	if !t.checkIP() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, remoteTimeout)
	defer cancel()
	tr := &http.Transport{DialContext: client.DialContext, DisableKeepAlives: true}
	for _, url := range ipServices {
		ip, err := fetchIP(ctx, &http.Client{Transport: tr}, url)
		if err != nil {
			t.logger.Info("exit address not found out", "service", url, "err", err)
			continue
		}
		t.mu.Lock()
		if t.client == client {
			t.exitIP = ip
		}
		t.mu.Unlock()
		t.changed()
		return
	}
}

func fetchIP(ctx context.Context, c *http.Client, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 100))
	if err != nil {
		return "", err
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(string(raw)))
	if err != nil {
		return "", errors.New("the answer is not an address")
	}
	return ip.String(), nil
}

// countedConn counts what goes through, for the page.
type countedConn struct {
	net.Conn
	up, down, open *atomic.Int64
	once           sync.Once
}

func (c *countedConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.down.Add(int64(n))
	return n, err
}

func (c *countedConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.up.Add(int64(n))
	return n, err
}

func (c *countedConn) CloseWrite() error { return closeWrite(c.Conn) }

func (c *countedConn) Close() error {
	c.once.Do(func() { c.open.Add(-1) })
	return c.Conn.Close()
}

// ---- services at a port of this computer ---------------------------------------

type portForward struct {
	ln     net.Listener
	target string
	dial   dialFunc

	mu    sync.Mutex
	conns map[net.Conn]struct{}
	shut  bool
}

func newPortForward(f forward, dial dialFunc) (*portForward, error) {
	host, port, err := splitTarget(f.Target)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", f.Port))
	if err != nil {
		return nil, errPortTaken(err, f.Port)
	}
	p := &portForward{ln: ln, target: net.JoinHostPort(host, fmt.Sprint(port)), dial: dial, conns: map[net.Conn]struct{}{}}
	go p.accept()
	return p, nil
}

func (p *portForward) accept() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(50 * time.Millisecond) // too many open files: give it a moment
			continue
		}
		p.mu.Lock()
		if p.shut {
			p.mu.Unlock()
			c.Close()
			return
		}
		p.conns[c] = struct{}{}
		p.mu.Unlock()
		go p.serve(c)
	}
}

func (p *portForward) serve(c net.Conn) {
	defer func() {
		c.Close()
		p.mu.Lock()
		delete(p.conns, c)
		p.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), remoteTimeout)
	defer cancel()
	remote, err := p.dial(ctx, "tcp", p.target)
	if err != nil {
		return // the program at this end sees a closed connection
	}
	defer remote.Close()
	pipe(c, remote)
}

func (p *portForward) close() {
	p.ln.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.shut = true
	for c := range p.conns {
		c.Close()
	}
}
