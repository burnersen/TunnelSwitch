// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

package main

// Building block "local web page" (kit 08-security.md S6). Files:
// webguard.go, webguard_test.go.
//
// The local web server answers the browsers of the user who runs the program,
// at a short address without anything secret in it (the user's wish of
// 27.12.2026), and nobody else. The checks on every request:
//
//   - Host header: 127.0.0.1:<port> or localhost:<port>. A foreign web page
//     can make its own name point at 127.0.0.1 (DNS rebinding); its requests
//     then still carry the foreign name and are refused.
//   - Where it comes from (Sec-Fetch-Site, Origin): the page itself or the
//     address bar. A foreign page may link to the page, nothing more.
//   - Who opened the connection: a program of the same user (sameuser_*.go).
//     Other users of the computer are refused.
//   - Key, only for when the computer does not say who that was (security
//     software in between, a browser started as administrator): 32 random
//     bytes, the same over starts (saved sealed, page.go). The browser gets
//     the key once in an address (?t=...); the guard turns it into a lasting
//     cookie and sends the browser on to the bare address. The cookie name
//     holds the port: cookies do not tell ports apart, and two running copies
//     must not overwrite each other's key.
//
// Changing requests also need POST with Content-Type application/json, so a
// foreign page cannot send a plain form (S6). The server listens on
// 127.0.0.1 only (guardListenAddr), never on all networks.
//
// Adapted from DupFinder (webguard.go).

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
)

const guardKeyBytes = 32

type webGuard struct {
	port   int
	key    string
	cookie string
	// stranger answers whoever is refused. refused: that happened, so the
	// next address that is copied carries the key.
	stranger http.HandlerFunc
	refused  atomic.Bool
	logger   *slog.Logger
}

// cookieAge: browsers keep a cookie for 400 days at most. Every visit
// starts it anew.
const cookieAge = 400 * 24 * 60 * 60

func newGuardKey() string {
	b := make([]byte, guardKeyBytes)
	rand.Read(b) // never fails, crypto/rand ends the program instead
	return hex.EncodeToString(b)
}

func guardKeyOK(key string) bool {
	b, err := hex.DecodeString(key)
	return err == nil && len(b) == guardKeyBytes
}

// newWebGuard makes the guard for a server on port; name goes into the
// cookie name (letters and digits only).
func newWebGuard(name string, port int, key string, logger *slog.Logger) *webGuard {
	return &webGuard{port: port, key: key, logger: logger, cookie: fmt.Sprintf("%s_%d", name, port), stranger: func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "Forbidden: open the page with the link the program shows.", http.StatusForbidden)
	}}
}

// guardListenAddr is where the server listens: the loopback address only.
func guardListenAddr(port int) string { return fmt.Sprintf("127.0.0.1:%d", port) }

// url is the address to open in the browser. It carries the key: show it
// on the screen, never write it to the log.
func (g *webGuard) url() string {
	return fmt.Sprintf("http://%s/?t=%s", guardListenAddr(g.port), g.key)
}

func (g *webGuard) hostOK(host string) bool {
	return host == guardListenAddr(g.port) || host == fmt.Sprintf("localhost:%d", g.port)
}

func (g *webGuard) keyOK(k string) bool {
	return subtle.ConstantTimeCompare([]byte(k), []byte(g.key)) == 1
}

// ownPage: the request comes from the page itself, from the address bar or a
// bookmark. A link on another page may open the page, but nothing below it.
func (g *webGuard) ownPage(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return true
	case "": // an old browser, or no browser
		origin := r.Header.Get("Origin")
		return origin == "" || origin == "http://"+r.Host
	}
	return r.Method == http.MethodGet && r.URL.Path == "/" &&
		r.Header.Get("Sec-Fetch-Mode") == "navigate" && r.Header.Get("Sec-Fetch-Dest") == "document"
}

type ownerKey struct{}

// connContext belongs into http.Server.ConnContext: who opened the
// connection is asked once, with its first request.
func (g *webGuard) connContext(ctx context.Context, c net.Conn) context.Context {
	return context.WithValue(ctx, ownerKey{}, sync.OnceValue(func() bool {
		client, err := netip.ParseAddrPort(c.RemoteAddr().String())
		if err != nil {
			return false
		}
		server, err := netip.ParseAddrPort(c.LocalAddr().String())
		if err != nil {
			return false
		}
		same, err := sameUser(client, server)
		if err != nil {
			g.logger.Warn("not known whose browser it is", "err", err)
		}
		return same
	}))
}

func ownUser(r *http.Request) bool {
	own, ok := r.Context().Value(ownerKey{}).(func() bool)
	return ok && own()
}

// wrap puts the checks in front of every handler. Wrap the whole mux, not
// single routes, so a new route can never be forgotten.
func (g *webGuard) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.hostOK(r.Host) {
			http.Error(w, "Forbidden: unknown host name.", http.StatusForbidden)
			return
		}
		if !g.ownPage(r) {
			http.Error(w, "Forbidden: another web page asks.", http.StatusForbidden)
			return
		}
		if k := r.URL.Query().Get("t"); k != "" && g.keyOK(k) {
			g.setCookie(w)
			if r.Method == http.MethodGet && r.URL.Path == "/" {
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if c, err := r.Cookie(g.cookie); err == nil && g.keyOK(c.Value) {
			if r.URL.Path == "/" {
				g.setCookie(w)
			}
			next.ServeHTTP(w, r)
			return
		}
		if ownUser(r) {
			next.ServeHTTP(w, r)
			return
		}
		g.refused.Store(true)
		g.stranger(w, r)
	})
}

func (g *webGuard) setCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: g.cookie, Value: g.key, Path: "/", MaxAge: cookieAge,
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

// requireJSON lets changing requests through only as POST with JSON.
func requireJSON(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed.", http.StatusMethodNotAllowed)
			return
		}
		if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
			http.Error(w, "Send JSON.", http.StatusUnsupportedMediaType)
			return
		}
		next(w, r)
	}
}
