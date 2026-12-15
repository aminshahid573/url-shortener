package httpapi

import (
	"net/http"

	"github.com/aminshahid573/url-shortener/api"
)

func serveOpenAPI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(api.OpenAPI)
}
