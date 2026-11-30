package httpapi

import (
	"encoding/json"
	"net/http"
	"os"

	"github.com/irgipaulius/dory/internal/paths"
)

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

func (s *Server) favicon(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "image/svg+xml")
	_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><ellipse cx="34" cy="34" rx="18" ry="12" fill="#2f6fed"/><polygon points="10,34 22,24 22,44" fill="#f2c14e"/></svg>`))
}

func (s *Server) configJS(w http.ResponseWriter, _ *http.Request) {
	payload, _ := json.Marshal(map[string]string{"api": s.APIOrigin, "page": s.PageOrigin})
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	_, _ = w.Write([]byte("window.DORY_CONFIG="))
	_, _ = w.Write(payload)
	_, _ = w.Write([]byte(";\n"))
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
