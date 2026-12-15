package httpapi

import (
	"bytes"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestQRCode(t *testing.T) {
	h := newTestRouter(t)
	do(t, h, http.MethodPost, "/api/v1/links", `{"url":"https://example.com","alias":"qrme"}`)

	rec := do(t, h, http.MethodGet, "/api/v1/links/qrme/qr?size=300", "")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("png: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	img, err := png.Decode(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 300 || b.Dy() != 300 {
		t.Fatalf("png size = %v, want 300x300", b)
	}

	etag := rec.Header().Get("ETag")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/links/qrme/qr?size=300", nil)
	req.Header.Set("If-None-Match", etag)
	cached := httptest.NewRecorder()
	h.ServeHTTP(cached, req)
	if cached.Code != http.StatusNotModified || cached.Body.Len() != 0 {
		t.Fatalf("conditional request: %d with %d bytes", cached.Code, cached.Body.Len())
	}

	svg := do(t, h, http.MethodGet, "/api/v1/links/qrme/qr?format=svg", "")
	if svg.Code != http.StatusOK || svg.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("svg: %d %s", svg.Code, svg.Header().Get("Content-Type"))
	}
	body := svg.Body.String()
	if !strings.HasPrefix(body, "<svg") || !strings.HasSuffix(body, "</svg>") || !strings.Contains(body, `width="256"`) {
		t.Fatalf("unexpected svg: %.200s", body)
	}
	if svg.Header().Get("ETag") == etag {
		t.Fatal("different formats must have different ETags")
	}

	for _, q := range []string{"format=gif", "size=10", "size=5000", "size=x"} {
		if rec := do(t, h, http.MethodGet, "/api/v1/links/qrme/qr?"+q, ""); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", q, rec.Code)
		}
	}
	if rec := do(t, h, http.MethodGet, "/api/v1/links/missing/qr", ""); rec.Code != http.StatusNotFound {
		t.Errorf("missing link: status %d", rec.Code)
	}
}

func TestRenderSVGMergesRuns(t *testing.T) {
	got := string(renderSVG([][]bool{{true, true, false, true}, {false, false, false, false}}, 64))
	if !strings.Contains(got, "M0 0h2v1h-2z") || !strings.Contains(got, "M3 0h1v1h-1z") {
		t.Fatalf("runs not merged: %s", got)
	}
	if strings.Count(got, "M") != 2 {
		t.Fatalf("expected 2 path segments: %s", got)
	}
}
