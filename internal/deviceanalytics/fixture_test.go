// SPDX-License-Identifier: GPL-3.0-only
package deviceanalytics

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Opt-in QA fixture: the fake clock exists only in test code, never as a service
// environment option. All device IDs and observations here are synthetic.
func TestWriteSyntheticGrafanaFixture(t *testing.T) {
	dir := os.Getenv("PV_DEVICE_ANALYTICS_FIXTURE_DIR")
	if dir == "" {
		t.Skip("optional Grafana fixture")
	}
	c, e := Open(filepath.Join(dir, "collection"), filepath.Join(dir, "keys"), filepath.Join(dir, "reports"), Config{"month", 20})
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	now := time.Now().UTC()
	at := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -3, 0)
	c.Now = func() time.Time { return at }
	ctx := context.Background()
	if e = c.Tick(ctx); e != nil {
		t.Fatal(e)
	}
	for period := 0; period < 3; period++ {
		for i := 0; i < 40; i++ {
			extra := sample
			if i >= 20 {
				extra = `{"os_type":"iOS","device_model":"iPhone","lang":"en","resolution":"1170x2532","net_type":"WIFI"}`
			}
			if e = c.Observe(ctx, fmt.Sprintf("synthetic-device-%d", i), extra); e != nil {
				t.Fatal(e)
			}
		}
		at = at.AddDate(0, 1, 0)
		if e = c.Tick(ctx); e != nil {
			t.Fatal(e)
		}
	}
	t.Log("Generated three completed synthetic reporting periods; no original client data")
}
