package httpapi

import (
	"encoding/json"
	"net/http"
	"os"

	"github.com/irgipaulius/dory/internal/paths"
)

// MascotRel is the optional logo and favicon image operators drop into the repo.
const MascotRel = "web/mascot.png"

const placeholderIcon = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64" role="img" aria-label="Dory">
  <rect width="64" height="64" rx="16" fill="#14324f"/>
  <text x="32" y="44" text-anchor="middle" font-size="28" font-family="Georgia, serif" fill="#e7f4ff">Aa</text>
</svg>`

func mascotFile() (string, bool) {
	p := paths.Asset(MascotRel)
	_, err := os.Stat(p)
	return p, err == nil
}

func (s *Server) landing(w http.ResponseWriter, _ *http.Request) {
	s.file(w, "public/index.html", "text/html; charset=utf-8")
}

func (s *Server) docs(w http.ResponseWriter, _ *http.Request) {
	s.file(w, "public/docs/index.html", "text/html; charset=utf-8")
}

func (s *Server) adminPage(w http.ResponseWriter, _ *http.Request) {
	s.file(w, "admin/index.html", "text/html; charset=utf-8")
}

func (s *Server) adminAsset(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("file") {
	case "maplibre-gl.js":
		s.file(w, "admin/assets/maplibre-gl.js", "text/javascript; charset=utf-8")
	case "maplibre-gl.css":
		s.file(w, "admin/assets/maplibre-gl.css", "text/css; charset=utf-8")
	case "world-a2.json":
		s.file(w, "admin/assets/world-a2.json", "application/json")
	default:
		s.notFound(w, r)
	}
}

func (s *Server) mascot(w http.ResponseWriter, _ *http.Request) {
	s.icon(w)
}

func (s *Server) favicon(w http.ResponseWriter, _ *http.Request) {
	s.icon(w)
}

func (s *Server) icon(w http.ResponseWriter) {
	if path, ok := mascotFile(); ok {
		b, err := os.ReadFile(path)
		if err == nil {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(b)
			return
		}
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	_, _ = w.Write([]byte(placeholderIcon))
}

func (s *Server) configJS(w http.ResponseWriter, _ *http.Request) {
	origin := s.publicOrigin()
	_, hasMascot := mascotFile()
	payload, _ := json.Marshal(map[string]any{"api": origin, "page": origin, "mascot": hasMascot})
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	_, _ = w.Write([]byte("window.DORY_CONFIG="))
	_, _ = w.Write(payload)
	_, _ = w.Write([]byte(";\n"))
}

func (s *Server) publicOrigin() string {
	if o := trimOrigin(s.PageOrigin); o != "" {
		return o
	}
	return trimOrigin(s.APIOrigin)
}

func trimOrigin(s string) string {
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}

func (s *Server) openAPI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write([]byte(openAPISpec))
}

func (s *Server) file(w http.ResponseWriter, rel, contentType string) {
	b, err := os.ReadFile(paths.Asset(rel))
	if err != nil {
		http.Error(w, "missing "+rel, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(b)
}
