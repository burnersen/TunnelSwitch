// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// The address for the browser: one port on 127.0.0.1 that understands SOCKS5
// and HTTP proxies alike, told apart by the first byte. Names are never
// looked up on this computer, the server does that.
//
// While the tunnel is off the port keeps answering, with a refusal. A
// closed port could make a program fall back to the direct way.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"strconv"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// errTunnelOff: somebody uses the address while there is no connection.
var errTunnelOff = errors.New("the tunnel is off")

const (
	// firstByteTimeout: a client that connects and says nothing.
	firstByteTimeout = 30 * time.Second
	remoteTimeout    = 30 * time.Second

	socksVersion     = 5
	socksConnect     = 1
	socksOK          = 0
	socksFailed      = 1
	socksForbidden   = 2
	socksUnreachable = 4
	socksBadCommand  = 7
	socksBadAddress  = 8
)

type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// proxy serves one listener.
type proxy struct {
	dial dialFunc
	tr   func() translator
	name func() string // of the server, for the page that says the tunnel is off

	ln     net.Listener
	httpIn *connListener
	server *http.Server
	out    *http.Transport

	mu    sync.Mutex
	conns map[net.Conn]struct{}
	shut  bool
}

func newProxy(ln net.Listener, dial dialFunc, tr func() translator, name func() string) *proxy {
	p := &proxy{dial: dial, tr: tr, name: name, ln: ln, conns: map[net.Conn]struct{}{}}
	p.httpIn = &connListener{conns: make(chan net.Conn), done: make(chan struct{}), addr: ln.Addr()}
	// No Proxy: whatever is set in the environment of this computer must
	// not get in between.
	p.out = &http.Transport{DialContext: dial, DisableCompression: true, MaxIdleConnsPerHost: 8, IdleConnTimeout: 60 * time.Second, ResponseHeaderTimeout: 0}
	p.server = &http.Server{Handler: p.handler(), ReadHeaderTimeout: firstByteTimeout, IdleTimeout: 2 * time.Minute}
	go p.server.Serve(p.httpIn) // always ends with an error, when close is called
	go p.accept()
	return p
}

func (p *proxy) accept() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			p.mu.Lock()
			shut := p.shut
			p.mu.Unlock()
			if shut || errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(50 * time.Millisecond) // too many open files: give it a moment
			continue
		}
		if !p.track(c) {
			c.Close()
			return
		}
		go p.first(c)
	}
}

func (p *proxy) track(c net.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.shut {
		return false
	}
	p.conns[c] = struct{}{}
	return true
}

func (p *proxy) forget(c net.Conn) {
	p.mu.Lock()
	delete(p.conns, c)
	p.mu.Unlock()
}

// first looks at the first byte and hands the connection on.
func (p *proxy) first(c net.Conn) {
	br := bufio.NewReader(c)
	_ = c.SetReadDeadline(time.Now().Add(firstByteTimeout)) // ignore: a dead connection shows in the read below
	b, err := br.Peek(1)
	if err != nil {
		p.forget(c)
		c.Close()
		return
	}
	_ = c.SetReadDeadline(time.Time{}) // ignore: same
	pc := &peekedConn{Conn: c, r: br, closed: func() { p.forget(c) }}
	if b[0] == socksVersion {
		defer pc.Close()
		p.socks(pc)
		return
	}
	if !p.httpIn.give(pc) {
		pc.Close()
	}
}

func (p *proxy) close() {
	p.mu.Lock()
	p.shut = true
	open := make([]net.Conn, 0, len(p.conns))
	for c := range p.conns {
		open = append(open, c)
	}
	p.mu.Unlock()
	p.ln.Close()
	p.httpIn.Close()
	p.server.Close()
	p.out.CloseIdleConnections()
	for _, c := range open {
		c.Close()
	}
}

// ---- SOCKS5 (RFC 1928) -------------------------------------------------------

func (p *proxy) socks(c net.Conn) {
	_ = c.SetDeadline(time.Now().Add(firstByteTimeout)) // ignore: a dead connection shows below
	target, code, err := readSocksRequest(c)
	if err != nil {
		if code != 0 {
			socksReply(c, code)
		}
		return
	}
	_ = c.SetDeadline(time.Time{}) // ignore: same
	ctx, cancel := context.WithTimeout(context.Background(), remoteTimeout)
	defer cancel()
	remote, err := p.dial(ctx, "tcp", target)
	if err != nil {
		socksReply(c, socksCode(err))
		return
	}
	defer remote.Close()
	if err := socksReply(c, socksOK); err != nil {
		return
	}
	pipe(c, remote)
}

// readSocksRequest does the greeting (no password) and reads what the
// client wants. code is what to answer when it cannot have it.
func readSocksRequest(c io.ReadWriter) (target string, code byte, err error) {
	head := make([]byte, 2)
	if _, err := io.ReadFull(c, head); err != nil {
		return "", 0, err
	}
	methods := make([]byte, head[1])
	if _, err := io.ReadFull(c, methods); err != nil {
		return "", 0, err
	}
	ok := false
	for _, m := range methods {
		ok = ok || m == 0
	}
	if !ok {
		_, _ = c.Write([]byte{socksVersion, 0xFF}) // ignore: the connection ends either way
		return "", 0, errors.New("the client insists on a password")
	}
	if _, err := c.Write([]byte{socksVersion, 0}); err != nil {
		return "", 0, err
	}
	req := make([]byte, 4)
	if _, err := io.ReadFull(c, req); err != nil {
		return "", 0, err
	}
	if req[0] != socksVersion {
		return "", socksFailed, errors.New("not SOCKS5")
	}
	var host string
	switch req[3] {
	case 1, 4:
		ip := make([]byte, map[byte]int{1: net.IPv4len, 4: net.IPv6len}[req[3]])
		if _, err := io.ReadFull(c, ip); err != nil {
			return "", 0, err
		}
		host = net.IP(ip).String()
	case 3:
		n := make([]byte, 1)
		if _, err := io.ReadFull(c, n); err != nil {
			return "", 0, err
		}
		name := make([]byte, n[0])
		if _, err := io.ReadFull(c, name); err != nil {
			return "", 0, err
		}
		host = string(name)
	default:
		return "", socksBadAddress, errors.New("unknown kind of address")
	}
	port := make([]byte, 2)
	if _, err := io.ReadFull(c, port); err != nil {
		return "", 0, err
	}
	if req[1] != socksConnect {
		// UDP does not go through SSH.
		return "", socksBadCommand, errors.New("only CONNECT")
	}
	return net.JoinHostPort(host, strconv.Itoa(int(port[0])<<8|int(port[1]))), 0, nil
}

func socksReply(c io.Writer, code byte) error {
	_, err := c.Write([]byte{socksVersion, code, 0, 1, 0, 0, 0, 0, 0, 0})
	return err
}

func socksCode(err error) byte {
	var refused *ssh.OpenChannelError
	switch {
	case errors.As(err, &refused) && refused.Reason == ssh.Prohibited:
		return socksForbidden
	case errors.As(err, &refused):
		return socksUnreachable
	}
	return socksFailed
}

// ---- HTTP --------------------------------------------------------------------

func (p *proxy) handler() http.Handler {
	forwardProxy := &httputil.ReverseProxy{
		Transport: p.out,
		Rewrite: func(r *httputil.ProxyRequest) {
			// The address is the one the browser asked for; nothing is
			// added, not even that a proxy is in between.
			r.Out.URL.RawQuery = r.In.URL.RawQuery
			r.Out.Host = r.In.Host
		},
		FlushInterval: -1,
		ErrorHandler:  func(w http.ResponseWriter, _ *http.Request, err error) { p.refuse(w, err) },
		ErrorLog:      quietLog(),
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodConnect:
			p.connect(w, r)
		case r.URL.IsAbs() && r.URL.Scheme == "http" && r.URL.Host != "":
			forwardProxy.ServeHTTP(w, r)
		case r.URL.IsAbs():
			http.Error(w, "Unknown kind of address.", http.StatusBadRequest)
		default:
			// Somebody typed the address into the address bar.
			tr := p.tr()
			writePage(w, http.StatusOK, tr.T("This address belongs into the proxy settings"),
				tr.T("Do not open it like a web page: enter it in the settings of your browser or program. How that works is on the page of TunnelSwitch."))
		}
	})
}

func (p *proxy) connect(w http.ResponseWriter, r *http.Request) {
	if _, _, err := net.SplitHostPort(r.Host); err != nil {
		http.Error(w, "The port is missing.", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), remoteTimeout)
	defer cancel()
	remote, err := p.dial(ctx, "tcp", r.Host)
	if err != nil {
		p.refuse(w, err)
		return
	}
	defer remote.Close()
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "Not possible here.", http.StatusInternalServerError)
		return
	}
	c, buf, err := hj.Hijack()
	if err != nil {
		return // the client is gone
	}
	defer c.Close()
	_ = c.SetDeadline(time.Time{}) // ignore: a dead connection shows in the write below
	if _, err := io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	pipe(&peekedConn{Conn: c, r: buf.Reader}, remote)
}

func (p *proxy) refuse(w http.ResponseWriter, err error) {
	tr := p.tr()
	if errors.Is(err, errTunnelOff) {
		writePage(w, http.StatusServiceUnavailable, sprintf(tr.T("The tunnel to %s is off"), p.name()),
			tr.T("Nothing leaves this computer by the direct way instead. Connect in TunnelSwitch, or take the address out of the proxy settings again."))
		return
	}
	writePage(w, http.StatusBadGateway, tr.T("The server cannot reach this page"),
		tr.T("The tunnel works, but the page does not answer the server."))
}

// writePage is a page of its own with one message.
func writePage(w http.ResponseWriter, status int, title, text string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><meta name="color-scheme" content="light dark"><title>%s</title>`+
		`<body style="font:16px/1.5 system-ui,sans-serif;max-width:36em;margin:15vh auto;padding:0 1em"><h1 style="font-size:1.4em">%s</h1><p>%s</p>`,
		appName, html.EscapeString(title), html.EscapeString(text))
}

// ---- parts -------------------------------------------------------------------

// peekedConn reads what was already read ahead first.
type peekedConn struct {
	net.Conn
	r      *bufio.Reader
	closed func()
	once   sync.Once
}

func (c *peekedConn) Read(b []byte) (int, error) { return c.r.Read(b) }

func (c *peekedConn) Close() error {
	err := c.Conn.Close()
	if c.closed != nil {
		c.once.Do(c.closed)
	}
	return err
}

func (c *peekedConn) CloseWrite() error { return closeWrite(c.Conn) }

func closeWrite(c net.Conn) error {
	if h, ok := c.(interface{ CloseWrite() error }); ok {
		return h.CloseWrite()
	}
	return c.Close()
}

// pipe copies both ways until both are done. One side that has finished
// sending only ends its own direction.
func pipe(a, b net.Conn) {
	var wg sync.WaitGroup
	one := func(dst, src net.Conn) {
		defer wg.Done()
		if _, err := io.Copy(dst, src); err != nil {
			dst.Close()
			src.Close()
			return
		}
		_ = closeWrite(dst) // ignore: the other side may be gone already
	}
	wg.Add(2)
	go one(a, b)
	go one(b, a)
	wg.Wait()
}

// connListener feeds connections that were already accepted to http.Server.
type connListener struct {
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
	addr  net.Addr
}

func (l *connListener) give(c net.Conn) bool {
	select {
	case l.conns <- c:
		return true
	case <-l.done:
		return false
	}
}

func (l *connListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *connListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *connListener) Addr() net.Addr { return l.addr }
