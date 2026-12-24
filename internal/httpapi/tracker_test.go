// SPDX-License-Identifier: GPL-3.0-only
package httpapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
)

type unreadTelemetry struct{ t *testing.T }

func (b unreadTelemetry) Read([]byte) (int, error) {
	b.t.Fatal("MarkAP payload was read")
	return 0, nil
}
func (unreadTelemetry) Close() error { return nil }

func TestMarkAPAcknowledgesWithoutInspectingPayloadOrAccounts(t *testing.T) {
	// No database/logger is installed: this route must work without either and
	// must never hand account-linked AP telemetry to the device collector.
	h := Handler{DeviceObservation: func(context.Context, string, string) error { t.Fatal("MarkAP reached analytics"); return nil }}
	r := httptest.NewRequest("POST", "/pv_tracker/MarkAP", nil)
	r.Body = unreadTelemetry{t}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var body struct {
		Code int            `json:"result_code"`
		Data map[string]any `json:"ret_data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 200 || body.Code != 1 || body.Data == nil || len(body.Data) != 0 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Body.String(), err)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/pv_tracker/MarkAP", nil))
	if w.Code != 405 || w.Header().Get("Allow") != "POST" {
		t.Fatal("non-POST accepted")
	}
}
