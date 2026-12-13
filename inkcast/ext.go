package main

import (
	"bytes"
	"net/http"
)

// extension adds routes and a section of the setup page; a build adds one with a file in this package that appends
// to extensions from init. Files named private_* stay out of this repository.
type extension struct {
	routes func(s *server, mux *http.ServeMux)
	// panel is HTML put into the setup page's side column, with its own style and script.
	panel string
}

var extensions []extension

// withPanels puts the extensions' panels where the page has its panels marker.
//
// @example withPanels([]byte("<aside><!-- panels --></aside>"), []extension{{panel: "<section></section>"}})
// // Returns: []byte("<aside><section></section></aside>")
func withPanels(page []byte, exts []extension) []byte {
	var panels []byte
	for _, e := range exts {
		panels = append(panels, e.panel...)
	}
	return bytes.Replace(page, []byte("<!-- panels -->"), panels, 1)
}
