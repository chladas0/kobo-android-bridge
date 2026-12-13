// Command inkcast shows one Android app on an e-ink reader over HTTP.
package main

import (
	"embed"
	"image"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chladas0/kobo-android-bridge/inkcast/internal/adb"
)

//go:embed web
var webFS embed.FS

type server struct {
	adminToken string
	koboToken  string
	height     int
	allowed    []string
	dev        *Device
	screen     *Screen

	inputMu  sync.Mutex
	sentMu   sync.Mutex
	lastSent map[string]*image.Paletted
	gsfID    string
	// last is the window state seen after the previous input; only inputs change it.
	last WindowState
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "-healthcheck" {
		os.Exit(healthcheck())
	}
	adminToken, koboToken := os.Getenv("ADMIN_TOKEN"), os.Getenv("KOBO_TOKEN")
	if len(adminToken) < 16 || len(koboToken) < 16 || adminToken == koboToken {
		log.Fatal("ADMIN_TOKEN and KOBO_TOKEN must be two different values of at least 16 characters")
	}
	height, _ := strconv.Atoi(env("HEIGHT", "0"))
	app := os.Getenv("APP")
	if app == "" {
		log.Fatal("APP must name the Android package to show, like cz.albatros.palmknihy")
	}
	client := &adb.Client{Addr: env("ADB_ADDR", "android:5555")}
	var tc *touch
	// INPUT=input sends every input through Android's `input` command instead of kab-touch.
	if env("INPUT", "touch") != "input" {
		tc = newTouch(client, env("TOUCH_BIN", "/kab-touch"))
	}
	s := &server{
		adminToken: adminToken,
		koboToken:  koboToken,
		height:     height,
		allowed:    []string{app, "com.google.android.permissioncontroller", "com.android.permissioncontroller"},
		dev:        &Device{adb: client, app: app, touch: tc},
		screen:     NewScreen(client),
		lastSent:   map[string]*image.Paletted{},
	}
	go s.provisionWhenReady()
	plugin := loadPlugin(env("PLUGIN_DIR", "/plugin"))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.page)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("GET /api/frame", s.auth(roleKobo, s.frame))
	mux.HandleFunc("GET /api/input", s.auth(roleKobo, s.input))
	mux.HandleFunc("GET /api/status", s.auth(roleAdmin, s.status))
	mux.HandleFunc("POST /api/app/{action}", s.auth(roleAdmin, s.appAction))
	mux.HandleFunc("GET /api/plugin", s.auth(roleKobo, plugin.manifest))
	mux.HandleFunc("GET /api/plugin/{name}", s.auth(roleKobo, plugin.file))
	mux.HandleFunc("GET /healthz", s.healthz)
	for _, e := range extensions {
		if e.routes != nil {
			e.routes(s, mux)
		}
	}
	static, _ := fs.Sub(webFS, "web/static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", cacheFor(24*time.Hour, http.FileServer(http.FS(static)))))
	addr := env("LISTEN", ":8080")
	log.Printf("listening on %s, app %s", addr, app)
	log.Fatal(http.ListenAndServe(addr, mux))
}

// healthcheck asks the running bridge for /healthz and returns the process exit code; the image has no curl.
func healthcheck() int {
	addr := env("LISTEN", ":8080")
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Get("http://" + addr + "/healthz")
	if err != nil {
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func (s *server) provisionWhenReady() {
	for !s.dev.Ready() {
		time.Sleep(3 * time.Second)
	}
	if err := s.dev.Provision(); err != nil {
		log.Printf("provision: %v", err)
	}
	// Right after boot the app's window can stay without input focus until another activity takes the front once.
	s.dev.GoHome()
	time.Sleep(time.Second)
	s.dev.LaunchApp()
	log.Print("android ready")
}
