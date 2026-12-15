package analytics

import "testing"

func TestClassifyUserAgent(t *testing.T) {
	tests := []struct {
		ua     string
		device string
		bot    bool
	}{
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/131.0 Safari/537.36", DeviceDesktop, false},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 14_5) AppleWebKit/605.1.15 Version/17.5 Safari/605.1.15", DeviceDesktop, false},
		{"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0", DeviceDesktop, false},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148", DeviceMobile, false},
		{"Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 Chrome/131.0 Mobile Safari/537.36", DeviceMobile, false},
		{"Mozilla/5.0 (iPad; CPU OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148", DeviceTablet, false},
		{"Mozilla/5.0 (Linux; Android 14; SM-X710) AppleWebKit/537.36 Chrome/131.0 Safari/537.36", DeviceTablet, false},
		{"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)", DeviceOther, true},
		{"Slackbot-LinkExpanding 1.0 (+https://api.slack.com/robots)", DeviceOther, true},
		{"facebookexternalhit/1.1 (+http://www.facebook.com/externalhit_uatext.php)", DeviceOther, true},
		{"WhatsApp/2.23.20.0", DeviceOther, true},
		{"TelegramBot (like TwitterBot)", DeviceOther, true},
		{"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 HeadlessChrome/120.0 Safari/537.36", DeviceOther, true},
		{"curl/8.5.0", DeviceOther, false},
		{"", DeviceOther, false},
	}
	for _, tt := range tests {
		device, bot := ClassifyUserAgent(tt.ua)
		if device != tt.device || bot != tt.bot {
			t.Errorf("ClassifyUserAgent(%q) = %s, %v; want %s, %v", tt.ua, device, bot, tt.device, tt.bot)
		}
	}
}

func BenchmarkClassifyUserAgent(b *testing.B) {
	ua := "Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 Chrome/131.0 Mobile Safari/537.36"
	for b.Loop() {
		ClassifyUserAgent(ua)
	}
}
