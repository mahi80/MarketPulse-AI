package httpapi

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// handleSPA serves the built web SPA from WEB_DIR: existing files are served
// as-is, extension-less paths fall back to index.html for client-side routing,
// and unknown /api paths (not matched by a registered API route) keep returning
// a JSON 404 instead of the SPA shell. Hashed build assets get a long immutable
// cache; index.html is always revalidated.
func (s *Server) handleSPA(w http.ResponseWriter, r *http.Request) {
	if isAPIPath(r.URL.Path) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	rel := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if rel != "" {
		full := filepath.Join(s.cfg.WebDir, filepath.FromSlash(rel))
		if st, err := os.Stat(full); err == nil && !st.IsDir() {
			if strings.HasPrefix(rel, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			http.ServeFile(w, r, full)
			return
		}
		if path.Ext(rel) != "" {
			http.NotFound(w, r)
			return
		}
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, filepath.Join(s.cfg.WebDir, "index.html"))
}
