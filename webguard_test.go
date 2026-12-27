// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func guardedMux(t *testing.T) (*webGuard, http.Handler) {
	t.Helper()
	g := newWebGuard("tunnelswitch", 8765, newGuardKey(), slog.New(slog.DiscardHandler))
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("page")) })                        // ignore: test handler
	mux.HandleFunc("/api/delete", requireJSON(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("done")) })) // ignore: test handler
	return g, g.wrap(mux)
}

func call(h http.Handler, method, target, host string, cookie *http.Cookie, contentType string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader("{}"))
	r.Host = host
	if cookie != nil {
		r.AddCookie(cookie)
	}
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestGuardKeyIsRandomAndLongEnough(t *testing.T) {
	a, b := newGuardKey(), newGuardKey()
	if !guardKeyOK(a) || len(a) != 2*guardKeyBytes || a == b || guardKeyOK("") || guardKeyOK(a[2:]) || guardKeyOK("x"+a[1:]) {
		t.Fatal("the key must be 32 random bytes, new each time")
	}
}

func TestGuardListensOnLoopbackOnly(t *testing.T) {
	if guardListenAddr(8765) != "127.0.0.1:8765" {
		t.Fatal(guardListenAddr(8765))
	}
}

func TestGuardRefusesForeignHostEvenWithKey(t *testing.T) {
	g, h := guardedMux(t)
	if w := call(h, "GET", "/?t="+g.key, "evil.example:8765", nil, ""); w.Code != http.StatusForbidden {
		t.Fatalf("foreign host: %d", w.Code)
	}
}

func TestGuardRefusesWithoutKey(t *testing.T) {
	_, h := guardedMux(t)
	for _, target := range []string{"/", "/api/delete", "/?t=wrong"} {
		if w := call(h, "GET", target, "127.0.0.1:8765", nil, ""); w.Code != http.StatusForbidden {
			t.Errorf("%s without key: %d", target, w.Code)
		}
	}
}

func TestGuardKeyInAddressBecomesCookie(t *testing.T) {
	g, h := guardedMux(t)
	w := call(h, "GET", "/?t="+g.key, "localhost:8765", nil, "")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Fatalf("want a redirect to the bare address, got %d %q", w.Code, w.Header().Get("Location"))
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "tunnelswitch_8765" || !cookies[0].HttpOnly || cookies[0].MaxAge != cookieAge || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie: %+v", cookies)
	}
	if w := call(h, "GET", "/", "127.0.0.1:8765", cookies[0], ""); w.Code != http.StatusOK {
		t.Fatalf("with the cookie: %d", w.Code)
	}
}

func TestChangingRequestsNeedPOSTWithJSON(t *testing.T) {
	g, h := guardedMux(t)
	c := &http.Cookie{Name: g.cookie, Value: g.key}
	if w := call(h, "GET", "/api/delete", "127.0.0.1:8765", c, ""); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", w.Code)
	}
	if w := call(h, "POST", "/api/delete", "127.0.0.1:8765", c, "application/x-www-form-urlencoded"); w.Code != http.StatusUnsupportedMediaType {
		t.Errorf("a form: %d", w.Code)
	}
	if w := call(h, "POST", "/api/delete", "127.0.0.1:8765", c, "application/json; charset=utf-8"); w.Code != http.StatusOK {
		t.Errorf("JSON: %d", w.Code)
	}
}

// What a foreign page may do: link to the page. It carries no cookie of ours
// any more that would keep it out, so where a request comes from decides.
func TestGuardTakesNothingFromOtherPages(t *testing.T) {
	g, h := guardedMux(t)
	key := &http.Cookie{Name: g.cookie, Value: g.key}
	for _, c := range []struct {
		name, method, path string
		header             map[string]string
		want               int
	}{
		{"address bar", "GET", "/", map[string]string{"Sec-Fetch-Site": "none"}, 200},
		{"the page itself", "POST", "/api/delete", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://127.0.0.1:8765"}, 200},
		{"no browser", "POST", "/api/delete", nil, 200},
		{"a link elsewhere", "GET", "/", map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, 200},
		{"a link to an action", "GET", "/api/delete", map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, 403},
		{"a frame", "GET", "/", map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "iframe"}, 403},
		{"a script elsewhere", "GET", "/", map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "no-cors", "Sec-Fetch-Dest": "script"}, 403},
		{"a form elsewhere", "POST", "/", map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, 403},
		{"another program's page here", "POST", "/api/delete", map[string]string{"Sec-Fetch-Site": "same-site", "Origin": "http://127.0.0.1:9000"}, 403},
		{"an old browser, elsewhere", "POST", "/api/delete", map[string]string{"Origin": "https://evil.example"}, 403},
		{"an old browser, a page without a name", "POST", "/api/delete", map[string]string{"Origin": "null"}, 403},
	} {
		r := httptest.NewRequest(c.method, c.path, strings.NewReader("{}"))
		r.Host = "127.0.0.1:8765"
		r.AddCookie(key)
		r.Header.Set("Content-Type", "application/json")
		for k, v := range c.header {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s: %d, want %d", c.name, w.Code, c.want)
		}
	}
}
