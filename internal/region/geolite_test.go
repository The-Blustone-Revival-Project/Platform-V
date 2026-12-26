// SPDX-License-Identifier: GPL-3.0-only
package region

import (
	"bytes"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Set TEST_GEOLITE_CITY_FIXTURE to MaxMind's public GeoLite2-City-Test.mmdb
// for decoder and live replacement coverage. No production data is needed.
func TestGeoReload(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	missing := filepath.Join(t.TempDir(), "missing.mmdb")
	ip := netip.MustParseAddr("81.2.69.160")
	geo := OpenGeo(missing, log)
	defer geo.Close()
	if geo.Estimate(ip) != "" || !strings.Contains(buf.String(), "geoip_city_unavailable") || strings.Contains(buf.String(), missing) {
		t.Fatal("bad missing-database fallback")
	}
	if fixture := os.Getenv("TEST_GEOLITE_CITY_FIXTURE"); fixture != "" {
		geo.reload(fixture, log)
		if zone := geo.Estimate(ip); zone != "Europe/London" {
			t.Fatalf("zone %q", zone)
		}
		geo.reload(missing, log)
		if geo.Estimate(ip) != "Europe/London" {
			t.Fatal("lost prior good database")
		}
	}
	if strings.Contains(buf.String(), ip.String()) {
		t.Fatal("logged IP")
	}
}
