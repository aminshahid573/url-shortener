package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

const (
	defaultQRSize = 256
	minQRSize     = 64
	maxQRSize     = 1024
)

// qr renders the short URL of a link as a QR code, in PNG or SVG. The image
// only depends on the short URL, so it is safe to cache for a long time.
func (h *linkHandler) qr(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	format := q.Get("format")
	if format == "" {
		format = "png"
	}
	if format != "png" && format != "svg" {
		h.fail(w, r, &requestError{http.StatusBadRequest, "format must be png or svg"})
		return
	}

	size := defaultQRSize
	if raw := q.Get("size"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < minQRSize || n > maxQRSize {
			h.fail(w, r, &requestError{http.StatusBadRequest, fmt.Sprintf("size must be between %d and %d", minQRSize, maxQRSize)})
			return
		}
		size = n
	}

	link, err := h.links.GetOwned(r.Context(), ownerID(r), r.PathValue("code"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	target := h.baseURL + "/" + link.Code

	sum := sha256.Sum256([]byte(target + "|" + format + "|" + strconv.Itoa(size)))
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	if match := r.Header.Get("If-None-Match"); match != "" && strings.Contains(match, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	code, err := qrcode.New(target, qrcode.Medium)
	if err != nil {
		h.fail(w, r, fmt.Errorf("encode qr code: %w", err))
		return
	}

	if format == "svg" {
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = w.Write(renderSVG(code.Bitmap(), size))
		return
	}

	png, err := code.PNG(size)
	if err != nil {
		h.fail(w, r, fmt.Errorf("render qr code: %w", err))
		return
	}
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(png)
}

// renderSVG draws the module grid as one path, with one-module runs merged
// into horizontal rectangles so the file stays small.
func renderSVG(bitmap [][]bool, size int) []byte {
	n := len(bitmap)
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" shape-rendering="crispEdges">`, size, size, n, n)
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="#fff"/><path fill="#000" d="`, n, n)
	for y, row := range bitmap {
		for x := 0; x < len(row); {
			if !row[x] {
				x++
				continue
			}
			start := x
			for x < len(row) && row[x] {
				x++
			}
			fmt.Fprintf(&b, "M%d %dh%dv1h-%dz", start, y, x-start, x-start)
		}
	}
	b.WriteString(`"/></svg>`)
	return []byte(b.String())
}
