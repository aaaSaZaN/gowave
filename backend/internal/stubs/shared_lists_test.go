package stubs

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gowave/internal/testdb"
)

func TestSharedListConfig(t *testing.T) {
	for _, raw := range []string{
		`{"items":[],"type":"ipList"}`,
		`{"items":["192.0.2.1","2001:db8::1","0.0.0.0/0","2001:db8::/128"],"type":"ipList"}`,
		`{"items":[1,4294967295],"type":"asList"}`,
	} {
		got, err := validateSharedListConfig(json.RawMessage(raw))
		if err != nil {
			t.Errorf("%s: %v", raw, err)
			continue
		}
		data, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != raw {
			t.Errorf("got %s, want %s", data, raw)
		}
	}
	for _, tc := range []struct{ raw, field string }{
		{`[]`, "config"},
		{`{"type":"ipList","items":null}`, "items"},
		{`{"items":[],"type":"unknown"}`, "type"},
		{`{"items":["::1","fe80::1%eth0"],"type":"ipList"}`, "items.1"},
		{`{"items":["192.0.2.1/33"],"type":"ipList"}`, "items.0"},
		{`{"items":["::/129"],"type":"ipList"}`, "items.0"},
		{`{"items":[1],"type":"ipList"}`, "items.0"},
		{`{"items":[0],"type":"asList"}`, "items.0"},
		{`{"items":[1,4294967296],"type":"asList"}`, "items.1"},
		{`{"items":[1.25],"type":"asList"}`, "items.0"},
		{`{"items":["1"],"type":"asList"}`, "items.0"},
	} {
		if _, err := validateSharedListConfig(json.RawMessage(tc.raw)); err == nil || !strings.Contains(err.Error(), tc.field) {
			t.Errorf("%s: want error for %s, got %v", tc.raw, tc.field, err)
		}
	}
}

func TestSharedListName(t *testing.T) {
	for _, name := range []string{"ab", "group-1/sub_list", strings.Repeat("a", 255)} {
		if !validSharedListName(name) {
			t.Errorf("rejected %q", name)
		}
	}
	for _, name := range []string{"a", "/ab", "ab/", "a//b", "a/../b", "a b", strings.Repeat("a", 256)} {
		if validSharedListName(name) {
			t.Errorf("accepted %q", name)
		}
	}
}

func TestSharedListLifecycle(t *testing.T) {
	h := &StubHandler{db: testdb.Open(t)}
	call := func(handler http.HandlerFunc, method, body string, status int, code string) string {
		t.Helper()
		r := httptest.NewRequest(method, "/shared-lists?name=group%2Fpublic", strings.NewReader(body))
		w := httptest.NewRecorder()
		handler(w, r)
		if w.Code != status {
			t.Fatalf("%s returned %d, want %d: %s", method, w.Code, status, w.Body.String())
		}
		if status == 204 {
			if w.Body.Len() != 0 {
				t.Fatal("unexpected response after delete")
			}
			return ""
		}
		var result struct {
			Response  json.RawMessage
			ErrorCode string
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.ErrorCode != code {
			t.Fatalf("expected error code %q, got %s", code, w.Body.String())
		}
		return string(result.Response)
	}
	const original = `{"name":"group/public","config":{"type":"asList","items":[1,2]}}`
	const updated = `{"name":"group/public","config":{"type":"ipList","items":["192.0.2.0/24"]}}`
	call(h.UpdateSharedList, "PATCH", original, 404, "A245")
	call(h.CreateSharedList, "POST", original, 200, "")
	call(h.CreateSharedList, "POST", updated, 400, "A246")
	call(h.UpdateSharedList, "PATCH", `{"name":"group/public","config":{"type":"asList","items":[0]}}`, 400, "A252")
	preview := call(h.GetSharedLists, "GET", "", 200, "")
	var list struct {
		Total       int
		SharedLists []struct {
			Name, Type string
			ItemsCount int
		}
	}
	if err := json.Unmarshal([]byte(preview), &list); err != nil || list.Total != 1 || len(list.SharedLists) != 1 || list.SharedLists[0].Name != "group/public" || list.SharedLists[0].Type != "asList" || list.SharedLists[0].ItemsCount != 2 {
		t.Fatalf("unexpected preview: %s", preview)
	}
	call(h.UpdateSharedList, "PATCH", updated, 200, "")
	stored := call(h.GetSharedListByName, "GET", "", 200, "")
	var detail struct {
		Name   string
		Config struct {
			Type  string
			Items []string
		}
	}
	if err := json.Unmarshal([]byte(stored), &detail); err != nil || detail.Name != "group/public" || detail.Config.Type != "ipList" || len(detail.Config.Items) != 1 || detail.Config.Items[0] != "192.0.2.0/24" {
		t.Fatalf("unexpected updated list: %s", stored)
	}
	call(h.DeleteSharedList, "DELETE", "{}", 400, "E000")
	call(h.DeleteSharedList, "DELETE", `{"name":"group/public"}`, 204, "")
	call(h.GetSharedListByName, "GET", "", 404, "A245")
	call(h.DeleteSharedList, "DELETE", `{"name":"group/public"}`, 404, "A245")
}
