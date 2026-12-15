package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/aminshahid573/url-shortener/api"
	"github.com/aminshahid573/url-shortener/internal/analytics"
)

// documentedOperations reads "path -> methods" from the OpenAPI document with
// a line scanner; the layout is regular enough that a YAML parser would only
// add a dependency.
func documentedOperations(t *testing.T) map[string]bool {
	t.Helper()
	pathLine := regexp.MustCompile(`^  (/\S*):$`)
	methodLine := regexp.MustCompile(`^    (get|post|put|patch|delete):$`)

	ops := make(map[string]bool)
	var current string
	inPaths := false
	sc := bufio.NewScanner(bytes.NewReader(api.OpenAPI))
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "paths:":
			inPaths = true
		case inPaths && line != "" && !strings.HasPrefix(line, " "):
			inPaths = false
		case inPaths && pathLine.MatchString(line):
			current = pathLine.FindStringSubmatch(line)[1]
		case inPaths && methodLine.MatchString(line):
			ops[strings.ToUpper(methodLine.FindStringSubmatch(line)[1])+" "+current] = true
		}
	}
	return ops
}

// The router and the document must describe the same API.
func TestOpenAPICoversEveryRoute(t *testing.T) {
	routes := []string{
		"GET /healthz",
		"GET /readyz",
		"POST /api/v1/links",
		"GET /api/v1/links",
		"POST /api/v1/links/batch",
		"GET /api/v1/links/{code}",
		"PATCH /api/v1/links/{code}",
		"DELETE /api/v1/links/{code}",
		"GET /api/v1/links/{code}/stats",
		"GET /api/v1/links/{code}/qr",
		"GET /api/v1/openapi.yaml",
		"GET /{code}",
	}

	documented := documentedOperations(t)
	for _, r := range routes {
		if !documented[r] {
			t.Errorf("route %q is not in api/openapi.yaml", r)
		}
		delete(documented, r)
	}
	for op := range documented {
		t.Errorf("api/openapi.yaml documents %q, which the router does not serve", op)
	}

	// Every listed route must actually be routed, not fall through to 404/405.
	h := newTestRouter(t, func(o *Options) { o.Stats = statsReaderStub{} })
	for _, r := range routes {
		method, path, _ := strings.Cut(r, " ")
		path = strings.ReplaceAll(path, "{code}", "abc")
		rec := do(t, h, method, path, "")
		if rec.Code == http.StatusMethodNotAllowed {
			t.Errorf("%s: method not allowed", r)
		}
	}
}

func TestServeOpenAPI(t *testing.T) {
	rec := do(t, newTestRouter(t), http.MethodGet, "/api/v1/openapi.yaml", "")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), "openapi: 3.1.0") {
		t.Fatalf("status %d, body starts %.40q", rec.Code, rec.Body.String())
	}
}

type statsReaderStub struct{}

func (statsReaderStub) Stats(context.Context, string, int) (analytics.Stats, error) {
	return analytics.Stats{}, nil
}
