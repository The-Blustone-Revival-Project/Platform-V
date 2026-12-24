// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"strings"
	"testing"
)

func TestExecutionMode(t *testing.T) {
	for cmd, want := range map[string]executionMode{"": {true, true}, "serve --with-workers": {true, true}, "serve": {true, false}, "worker": {false, true}, "worker --with-workers": {}, "serve garbage": {}, "other": {}} {
		got, ok := parseMode(strings.Fields(cmd))
		if got != want || ok != (want.api || want.workers) {
			t.Errorf("%q got %+v valid=%v", cmd, got, ok)
		}
	}
}

func TestWorkerLimits(t *testing.T) {
	for _, raw := range []string{"", "1", "2", "3", "4", "0", "-1", "abc"} {
		t.Setenv("PLAYER_WORKER_CONCURRENCY", raw)
		n, e := workerConcurrency()
		valid := raw == "" || raw == "1" || raw == "2" || raw == "3"
		if valid != (e == nil) || raw == "" && n != 1 {
			t.Errorf("%q got %d %v", raw, n, e)
		}
	}
}
func TestWorkerNoListenerSecrets(t *testing.T) {
	t.Setenv("NATARA_LISTEN_ADDR", ":8091")
	t.Setenv("NATARA_IDENTITIES_FILE", "missing")
	t.Setenv("PV_OWNER_DISCORD_IDS", "1234")
	t.Setenv("REGISTRY_SQLITE_PATH", t.TempDir()+"/registry.db")
	reg, listener, closeRegistry, e := registryRuntime(nil, false)
	if e != nil {
		t.Fatal(e)
	}
	defer closeRegistry()
	if reg == nil || listener != nil {
		t.Fatal("wrong worker wiring")
	}
	if _, _, _, e := registryRuntime(nil, true); e == nil {
		t.Fatal("API must still require valid management credentials")
	}
}
