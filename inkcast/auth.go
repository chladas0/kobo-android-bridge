package main

import (
	"crypto/subtle"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type role int

func (s *server) role(r *http.Request) role {
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if c, err := r.Cookie("kab"); err == nil && got == "" {
		got = c.Value
	}
	switch {
	case subtle.ConstantTimeCompare([]byte(got), []byte(s.adminToken)) == 1:
		return roleAdmin
	case subtle.ConstantTimeCompare([]byte(got), []byte(s.koboToken)) == 1:
		return roleKobo
	}
	return roleNone
}

const (
	roleNone role = iota
	// roleKobo sees and controls only the app.
	roleKobo
	// roleAdmin controls all of Android, for the setup page.
	roleAdmin
)

func (s *server) auth(min role, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.role(r) < min {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h(&timedWriter{ResponseWriter: w, start: time.Now()}, r)
	}
}

// client is "kobo" for the Kobo token whatever the request says, so that token cannot leave the app.
func (s *server) client(r *http.Request) string {
	if s.role(r) == roleKobo {
		return "kobo"
	}
	if c := r.URL.Query().Get("client"); c != "" {
		return c
	}
	return "web"
}

func (s *server) page(w http.ResponseWriter, r *http.Request) {
	b, _ := webFS.ReadFile("web/login.html")
	if s.role(r) == roleAdmin {
		b, _ = webFS.ReadFile("web/index.html")
		b = withPanels(b, extensions)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// A redeploy changes the page; never show an old copy.
	w.Header().Set("Cache-Control", "no-store")
	w.Write(b)
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.FormValue("token")), []byte(s.adminToken)) == 1 {
		http.SetCookie(w, &http.Cookie{Name: "kab", Value: s.adminToken, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 30 * 86400})
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// timedWriter adds X-Server-Ms, the time the bridge spent on the request, so the Kobo can tell server time from network time.
type timedWriter struct {
	http.ResponseWriter
	start time.Time
	sent  bool
}

func (t *timedWriter) WriteHeader(code int) {
	if !t.sent {
		t.sent = true
		t.Header().Set("X-Server-Ms", strconv.FormatInt(time.Since(t.start).Milliseconds(), 10))
	}
	t.ResponseWriter.WriteHeader(code)
}

func (t *timedWriter) Write(b []byte) (int, error) {
	if !t.sent {
		t.WriteHeader(http.StatusOK)
	}
	return t.ResponseWriter.Write(b)
}

func cacheFor(d time.Duration, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", fmt.Sprintf("public, max-age=%d", int(d.Seconds())))
		h.ServeHTTP(w, r)
	})
}
