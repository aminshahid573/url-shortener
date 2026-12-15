package analytics

import "strings"

const (
	DeviceDesktop = "desktop"
	DeviceMobile  = "mobile"
	DeviceTablet  = "tablet"
	DeviceOther   = "other"
)

// botMarkers identify crawlers and link preview fetchers. Chat apps and social
// networks fetch every link that is shared to render a preview, which would
// otherwise count as a click.
var botMarkers = []string{
	"bot", "crawler", "spider", "slurp",
	"facebookexternalhit", "facebot", "embedly", "skypeuripreview",
	"whatsapp", "headlesschrome", "lighthouse", "pingdom", "preview",
}

// ClassifyUserAgent sorts a User-Agent into a device class and reports
// whether it belongs to an automated client. It is a cheap heuristic, good
// enough for aggregate statistics.
func ClassifyUserAgent(ua string) (device string, bot bool) {
	if ua == "" {
		return DeviceOther, false
	}
	s := strings.ToLower(ua)

	for _, m := range botMarkers {
		if strings.Contains(s, m) {
			return DeviceOther, true
		}
	}

	switch {
	case strings.Contains(s, "ipad"), strings.Contains(s, "tablet"),
		strings.Contains(s, "android") && !strings.Contains(s, "mobile"):
		return DeviceTablet, false
	case strings.Contains(s, "mobi"), strings.Contains(s, "iphone"), strings.Contains(s, "android"):
		return DeviceMobile, false
	case strings.Contains(s, "windows"), strings.Contains(s, "macintosh"),
		strings.Contains(s, "x11"), strings.Contains(s, "cros"), strings.Contains(s, "linux"):
		return DeviceDesktop, false
	default:
		return DeviceOther, false
	}
}
