package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
)

// pluginFiles are the files a Kobo may fetch to update its plugin; config.lua with its token never leaves the Kobo.
var pluginFiles = []string{"main.lua", "_meta.lua"}

// pluginStore holds the current Kobo plugin, read once at start from PLUGIN_DIR.
type pluginStore struct {
	files map[string][]byte
	sums  map[string]string
}

func loadPlugin(dir string) *pluginStore {
	p := &pluginStore{files: map[string][]byte{}, sums: map[string]string{}}
	for _, name := range pluginFiles {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			log.Printf("plugin updates off: %v", err)
			return &pluginStore{}
		}
		sum := sha256.Sum256(b)
		p.files[name], p.sums[name] = b, hex.EncodeToString(sum[:])
	}
	return p
}

// manifest answers with the SHA-256 of each plugin file, so the Kobo fetches only what differs.
func (p *pluginStore) manifest(w http.ResponseWriter, r *http.Request) {
	if len(p.sums) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"files": p.sums})
}

func (p *pluginStore) file(w http.ResponseWriter, r *http.Request) {
	b, ok := p.files[r.PathValue("name")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.Write(b)
}
