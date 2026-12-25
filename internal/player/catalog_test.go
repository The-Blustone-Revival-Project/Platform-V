// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCatalogAppCode(t *testing.T) {
	const path = "/v2/purchase/ReqIAPRef"
	const native = "pv_ver=2.0.0.0&app_ver=2.8.0.1&market=1"
	for _, tc := range []struct {
		route, form string
		want        int
	}{
		{path, native, 1},
		{path, native + "&app_code=_SR", 1},
		{path, native + "&app_code=", 2},
		{path, native + "&app_code=other", 2},
		{path, native + "&app_code=_SR&app_code=_SR", 2},
		{path, "pv_ver=2.0.0.0&market=1", 2},
		{"/relation/GetList", native + "&pvid=1&otp=test", 2},
	} {
		r := httptest.NewRequest("POST", tc.route, strings.NewReader(tc.form))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		new(Service).Relations(w, r)
		var got struct {
			Code int              `json:"result_code"`
			Data map[string][]any `json:"ret_data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Code != tc.want || w.Code != 200 {
			t.Fatalf("%s %s: %s", tc.route, tc.form, w.Body.String())
		}
		if tc.want == 1 {
			for _, key := range []string{"coin_list", "bundle_list", "item_list"} {
				if got.Data[key] == nil || len(got.Data[key]) != 0 {
					t.Errorf("expected empty array for %s", key)
				}
			}
		}
	}
}
