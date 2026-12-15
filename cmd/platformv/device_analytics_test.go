// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDeviceAnalyticsOptInAndDisableCleanup(t *testing.T) {
	base := t.TempDir()
	for _, v := range []struct{ k, v string }{{"DEVICE_ANALYTICS_COLLECTION_DIR", filepath.Join(base, "collection")}, {"DEVICE_ANALYTICS_KEY_DIR", filepath.Join(base, "keys")}, {"DEVICE_ANALYTICS_REPORT_DIR", filepath.Join(base, "reports")}} {
		t.Setenv(v.k, v.v)
	}
	t.Setenv("DEVICE_ANALYTICS_ENABLED", "false")
	c, e := deviceAnalyticsRuntime()
	if e != nil || c != nil {
		t.Fatal("default enabled collection")
	}
	t.Setenv("DEVICE_ANALYTICS_ENABLED", "invalid")
	if _, e = deviceAnalyticsRuntime(); e == nil {
		t.Fatal("invalid switch accepted")
	}
	t.Setenv("DEVICE_ANALYTICS_ENABLED", "true")
	t.Setenv("DEVICE_ANALYTICS_MINIMUM", "1")
	if _, e = deviceAnalyticsRuntime(); e == nil {
		t.Fatal("minimum of one accepted")
	}
	t.Setenv("DEVICE_ANALYTICS_MINIMUM", "2")
	c, e = deviceAnalyticsRuntime()
	if e != nil {
		t.Fatal(e)
	}
	c.Now = func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) }
	if e = c.Observe(context.Background(), "device-one", `{"os_type":"Android"}`); e != nil {
		t.Fatal(e)
	}
	c.Close()
	keys, _ := os.ReadDir(filepath.Join(base, "keys"))
	if len(keys) != 1 {
		t.Fatal("fixture observation absent")
	}
	t.Setenv("DEVICE_ANALYTICS_ENABLED", "false")
	c, e = deviceAnalyticsRuntime()
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	keys, _ = os.ReadDir(filepath.Join(base, "keys"))
	if len(keys) != 0 {
		t.Fatal("disable retained period key")
	}
}
