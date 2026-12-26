package calendars

import (
	"net/url"
	"testing"
)

func TestWhereThePasswordMayGo(t *testing.T) {
	for _, c := range []struct {
		base, to string
		want     bool
	}{
		{"https://caldav.icloud.com", "https://p42-caldav.icloud.com/1/", true},
		{"https://caldav.icloud.com", "http://p42-caldav.icloud.com/1/", false},
		{"https://caldav.icloud.com", "https://icloud.example/1/", false},
		{"https://ada.github.io", "https://bob.github.io/", false},
		{"http://nas:5232", "http://nas:5232/ada/", true},
		{"http://nas:5232", "http://nas:5233/ada/", false},
		{"https://192.168.0.5", "https://192.168.0.5/dav/", true},
		{"https://192.168.0.5", "https://203.0.0.5/dav/", false}, // only the last numbers are the same
	} {
		base, _ := url.Parse(c.base)
		to, _ := url.Parse(c.to)
		if got := (&dav{base: base}).mine(to); got != c.want {
			t.Errorf("%s to %s: %v", c.base, c.to, got)
		}
	}
}
