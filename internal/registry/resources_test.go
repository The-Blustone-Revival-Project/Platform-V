package registry

import (
	"encoding/json"
	"testing"
)

func TestResourceScope(t *testing.T) {
	st := State{Roles: map[string]string{"a": ServerOwner, "b": PVOwner}, Servers: map[int32]Server{
		2: {ID: 2, Owner: "a"}, 1: {ID: 1, Owner: "b"}, 3: {ID: 3, Owner: "b", Erased: true},
	}}
	if r := resources(&st, "a"); len(r) != 3 || r[1]["permission"] != "registrar" || r[2]["id"] != "2" || r[2]["permission"] != "owner" {
		t.Fatal(r)
	}
	if r := resources(&st, "b"); len(r) != 4 || r[1]["permission"] != "owner" || r[2]["permission"] != "owner" || r[3]["permission"] != "administrator" {
		t.Fatal(r)
	}
	delete(st.Roles, "a")
	if r := resources(&st, "a"); len(r) != 1 || r[0]["permission"] != "self" {
		t.Fatal(r)
	}
}

func TestResourcesAPI(t *testing.T) {
	f := setup(t)
	w := f.call("1001", "GET", "resources", nil, "", 0)
	var result struct{ Data []map[string]any }
	if w.Code != 200 || w.Header().Get("ETag") == "" || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Data) < 2 || result.Data[0]["type"] != "account" || result.Data[1]["type"] != "platform" {
		t.Fatalf("resource discovery %d %s", w.Code, w.Body.String())
	}
}
