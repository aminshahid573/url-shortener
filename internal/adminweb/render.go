package adminweb

import (
	"fmt"
	"html/template"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aminshahid573/url-shortener/internal/analytics"
)

var pageNames = []string{"login", "dashboard", "links", "link", "keys", "audit", "notfound"}

func parseTemplates() (map[string]*template.Template, error) {
	funcs := template.FuncMap{
		"number":   formatNumber,
		"date":     func(t time.Time) string { return t.UTC().Format("2 Jan 2006") },
		"datetime": func(t time.Time) string { return t.UTC().Format("2 Jan 2006, 15:04 UTC") },
		"ago":      func(t time.Time) string { return timeAgo(time.Now(), t) },
		"truncate": truncate,
		"chart":    barChart,
		"percent":  percent,
		"last":     lastDay,
		"now":      time.Now,
	}
	out := make(map[string]*template.Template, len(pageNames))
	for _, name := range pageNames {
		t, err := template.New(name).Funcs(funcs).ParseFS(templateFS, "templates/layout.html", "templates/"+name+".html")
		if err != nil {
			return nil, fmt.Errorf("parse template %s: %w", name, err)
		}
		out[name] = t
	}
	return out, nil
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func urlEscape(s string) string { return url.QueryEscape(s) }

// formatNumber adds thousands separators: 1234567 becomes 1,234,567.
func formatNumber(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func percent(part, total int64) int64 {
	if total == 0 {
		return 0
	}
	return part * 100 / total
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// barChart draws daily counts as an SVG bar chart, with the first, middle
// and last dates underneath as HTML so they stay readable on small screens.
// It uses presentation attributes rather than inline styles, which the
// page's Content Security Policy would block, and a <title> per bar so
// hovering shows the value.
func barChart(days []analytics.DailyCount) template.HTML {
	const (
		width   = 720
		height  = 140
		padding = 2
	)
	if len(days) == 0 {
		return ""
	}
	var peak int64
	for _, d := range days {
		peak = max(peak, d.Clicks)
	}

	slot := float64(width) / float64(len(days))
	barWidth := max(slot-padding, 1)
	plot := float64(height - 1)

	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="chart" viewBox="0 0 %d %d" preserveAspectRatio="none" role="img" aria-label="Clicks per day">`, width, height)
	fmt.Fprintf(&b, `<line x1="0" y1="%.0f" x2="%d" y2="%.0f" stroke="#d0d5dd" stroke-width="1"/>`, plot, width, plot)
	for i, d := range days {
		h := 0.0
		if peak > 0 {
			h = plot * float64(d.Clicks) / float64(peak)
		}
		if d.Clicks > 0 && h < 2 {
			h = 2
		}
		x := float64(i) * slot
		label := d.Date.Format("2 Jan")
		fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="#4f46e5"><title>%s: %s clicks</title></rect>`,
			x+padding/2, plot-h, barWidth, h, template.HTMLEscapeString(label), formatNumber(d.Clicks))
	}
	b.WriteString(`</svg>`)

	first, mid, last := days[0].Date, days[len(days)/2].Date, days[len(days)-1].Date
	fmt.Fprintf(&b, `<div class="axis"><span>%s</span><span>%s</span><span>%s</span></div>`,
		first.Format("2 Jan"), mid.Format("2 Jan"), last.Format("2 Jan"))
	// Every value written above is a number or escaped text.
	return template.HTML(b.String())
}

// lastDay returns the most recent entry of a daily series.
func lastDay(days []analytics.DailyCount) analytics.DailyCount {
	if len(days) == 0 {
		return analytics.DailyCount{}
	}
	return days[len(days)-1]
}
