package main

import (
	"encoding/json"
	"net/http"
)

func (s *server) status(w http.ResponseWriter, r *http.Request) {
	st := map[string]any{"ready": s.dev.Ready(), "app": s.dev.app}
	if st["ready"] == true {
		st["app_installed"] = s.dev.AppInstalled()
		ws, _ := s.dev.State()
		st["foreground"] = ws.Focus
		if s.gsfID == "" {
			s.gsfID, _ = s.dev.GSFID()
		}
		st["gsf_id"] = s.gsfID
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(st)
}

func (s *server) appAction(w http.ResponseWriter, r *http.Request) {
	var err error
	switch r.PathValue("action") {
	case "launch":
		err = s.dev.LaunchApp()
	case "store":
		err = s.dev.OpenStorePage()
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// healthz answers 200 while Android runs with the app installed, for Docker and external monitors; it needs no token.
func (s *server) healthz(w http.ResponseWriter, r *http.Request) {
	if !s.dev.Ready() || !s.dev.AppInstalled() {
		http.Error(w, "not ready", http.StatusServiceUnavailable)
		return
	}
	w.Write([]byte("ok\n"))
}
