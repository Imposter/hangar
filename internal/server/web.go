// SPDX-License-Identifier: MIT

package server

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// uiCSP is the web UI's content security policy: everything from this origin only.
const uiCSP = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; worker-src 'self' blob:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"

// handleUI serves the single-page app: a file from the build when the path names one,
// otherwise index.html, so the app's own router handles the path (including paths with
// dots, such as /p/x/releases/1.0.0). Server paths never get the app.
func (s *Server) handleUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	for _, pre := range []string{"/api", "/v1", "/auth", "/healthz", "/readyz", "/metrics"} {
		if r.URL.Path == pre || strings.HasPrefix(r.URL.Path, pre+"/") {
			writeError(w, http.StatusNotFound, "not_found", "no such endpoint")
			return
		}
	}
	if s.ui == nil {
		writeError(w, http.StatusNotFound, "not_found", "this server has no web UI")
		return
	}
	h := w.Header()
	h.Set("Content-Security-Policy", uiCSP)
	h.Set("Referrer-Policy", "same-origin")
	h.Set("X-Frame-Options", "DENY")
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name != "" && name != "index.html" && fs.ValidPath(name) {
		if st, err := fs.Stat(s.ui, name); err == nil && !st.IsDir() {
			if strings.HasPrefix(name, "assets/") {
				// Vite puts a content hash in every asset name.
				h.Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				h.Set("Cache-Control", "public, max-age=300")
			}
			http.ServeFileFS(w, r, s.ui, name)
			return
		}
		if strings.HasPrefix(name, "assets/") {
			// A missing hashed asset is a stale page asking for an old build: 404, not HTML.
			http.NotFound(w, r)
			return
		}
	}
	b, err := fs.ReadFile(s.ui, "index.html")
	if err != nil {
		http.Error(w, "the UI is not built", http.StatusInternalServerError)
		return
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	w.Write(b)
}
