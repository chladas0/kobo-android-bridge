package main

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testServer() *server {
	return &server{adminToken: "admin-token-0123456789", koboToken: "kobo-token-0123456789"}
}

func TestRoles(t *testing.T) {
	s := testServer()
	ok := func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }
	tests := []struct {
		name  string
		min   role
		token string
		want  int
	}{
		{"kobo token on a kobo route", roleKobo, s.koboToken, 200},
		{"admin token on a kobo route", roleKobo, s.adminToken, 200},
		{"kobo token on an admin route", roleAdmin, s.koboToken, 401},
		{"admin token on an admin route", roleAdmin, s.adminToken, 200},
		{"no token", roleKobo, "", 401},
		{"wrong token", roleKobo, "kobo-token-012345678X", 401},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/api/x", nil)
			if tt.token != "" {
				r.Header.Set("Authorization", "Bearer "+tt.token)
			}
			w := httptest.NewRecorder()
			s.auth(tt.min, ok)(w, r)
			if w.Code != tt.want {
				t.Errorf("status %d, want %d", w.Code, tt.want)
			}
			if w.Code == 200 && w.Header().Get("X-Server-Ms") == "" {
				t.Error("missing X-Server-Ms")
			}
		})
	}
}

func TestKoboTokenCannotChooseClient(t *testing.T) {
	s := testServer()
	r := httptest.NewRequest("GET", "/api/input?client=web", nil)
	r.Header.Set("Authorization", "Bearer "+s.koboToken)
	if got := s.client(r); got != "kobo" {
		t.Errorf("client %q, want kobo", got)
	}
	r.Header.Set("Authorization", "Bearer "+s.adminToken)
	if got := s.client(r); got != "web" {
		t.Errorf("admin client %q, want web", got)
	}
}

func TestLoginCookieOnlyForAdmin(t *testing.T) {
	s := testServer()
	for token, want := range map[string]bool{s.adminToken: true, s.koboToken: false, "nope": false} {
		r := httptest.NewRequest("POST", "/login", nil)
		r.PostForm = map[string][]string{"token": {token}}
		w := httptest.NewRecorder()
		s.login(w, r)
		if got := len(w.Result().Cookies()) > 0; got != want {
			t.Errorf("token %q: cookie set %v, want %v", token[:4], got, want)
		}
	}
}

func TestPluginEndpoints(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{"main.lua": "return {}\n", "_meta.lua": "return { fullname = \"x\" }\n", "config.lua": "secret"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p := loadPlugin(dir)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/plugin", p.manifest)
	mux.HandleFunc("GET /api/plugin/{name}", p.file)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	if w := get("/api/plugin"); w.Code != 200 || !strings.Contains(w.Body.String(), p.sums["main.lua"]) {
		t.Errorf("manifest: %d %s", w.Code, w.Body)
	}
	if w := get("/api/plugin/main.lua"); w.Body.String() != "return {}\n" {
		t.Errorf("main.lua: %q", w.Body)
	}
	if w := get("/api/plugin/config.lua"); w.Code != 404 {
		t.Errorf("config.lua: status %d, want 404", w.Code)
	}
	if w := get("/api/plugin/..%2Fmain.go"); w.Code != 404 {
		t.Errorf("path outside: status %d, want 404", w.Code)
	}
}

func TestStaticFiles(t *testing.T) {
	static, _ := fs.Sub(webFS, "web/static")
	h := http.StripPrefix("/static/", http.FileServer(http.FS(static)))
	for _, p := range []string{"/static/logo.svg", "/static/fonts/fonts.css", "/static/fonts/Literata-latin.woff2"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		if w.Code != 200 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}

func TestPagePanels(t *testing.T) {
	got := string(withPanels([]byte("<aside><!-- panels --></aside>"), []extension{{panel: "<a>"}, {panel: "<b>"}}))
	if got != "<aside><a><b></aside>" {
		t.Errorf("got %q", got)
	}
	page, _ := webFS.ReadFile("web/index.html")
	if !strings.Contains(string(page), "<!-- panels -->") {
		t.Error("index.html has no panels marker")
	}
}
