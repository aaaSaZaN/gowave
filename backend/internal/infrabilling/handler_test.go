package infrabilling

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"gowave/internal/database"
	"gowave/internal/testdb"
)

type billingResponse struct {
	UUID, Name, LoginURL string
	Total                int
	Providers            []struct{ Name string }
	BillingHistory       struct {
		TotalAmount float64
		TotalBills  int
	}
	Records []struct {
		UUID     string
		Amount   float64
		Provider struct{ Name string }
	}
	BillingNodes []struct {
		UUID, Name, NextBillingAt string
		Node                      *struct{ UUID string }
		Details                   *struct{ NodeUUID, CountryCode string }
	}
	AvailableBillingNodes []struct{ UUID string }
	Stats                 struct {
		UpcomingNodesCount               int
		CurrentMonthPayments, TotalSpent float64
	}
}

func request(t *testing.T, handler http.HandlerFunc, method, path, body string, status int) billingResponse {
	t.Helper()
	router := chi.NewRouter()
	router.Method(method, "/{resource}", handler)
	router.Method(method, "/{resource}/{uuid}", handler)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(method, "/"+path, strings.NewReader(body)))
	if w.Code != status {
		t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, status, w.Body.String())
	}
	var result struct {
		Response billingResponse
		Message  string
	}
	if status == 204 {
		if w.Body.Len() != 0 {
			t.Fatal("unexpected response body")
		}
	} else if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if status >= 400 && result.Message == "" {
		t.Fatal("missing error message")
	}
	return result.Response
}

func TestProviderHistoryAndMonthlyTotals(t *testing.T) {
	h := NewHandler(testdb.Open(t))
	p := request(t, h.CreateProvider, "POST", "providers", `{"name":" Beta ","loginUrl":"https://example.org"}`, 201)
	if p.UUID == "" || p.Name != "Beta" || p.BillingNodes == nil {
		t.Fatalf("new provider: %+v", p)
	}
	other := request(t, h.CreateProvider, "POST", "providers", `{"name":"Alpha"}`, 201)
	updated := request(t, h.UpdateProvider, "PATCH", "providers", fmt.Sprintf(`{"uuid":%q,"name":" Gamma "}`, p.UUID), 200)
	if updated.Name != "Gamma" || updated.LoginURL != "https://example.org" {
		t.Fatalf("partial update: %+v", updated)
	}
	list := request(t, h.GetProviders, "GET", "providers", "", 200)
	if list.Total != 2 || len(list.Providers) != 2 || list.Providers[0].Name != "Alpha" || list.Providers[1].Name != "Gamma" {
		t.Fatalf("providers: %+v", list)
	}

	now := time.Now().UTC()
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	add := func(id string, amount float64, at time.Time) billingResponse {
		t.Helper()
		return request(t, h.CreateHistory, "POST", "history", fmt.Sprintf(`{"providerUuid":%q,"amount":%v,"billedAt":%q}`, id, amount, at.Format(time.RFC3339)), 201)
	}
	add(p.UUID, 5, start.Add(-time.Second))
	add(other.UUID, 3, start.AddDate(0, 1, 0))
	history := add(p.UUID, 2.126, start)
	if history.Total != 3 || len(history.Records) != 3 || history.Records[0].Amount != 3 || history.Records[1].Provider.Name != "Gamma" || history.Records[2].Amount != 5 {
		t.Fatalf("history: %+v", history)
	}
	summary := request(t, h.GetProvider, "GET", "providers/"+p.UUID, "", 200).BillingHistory
	if summary.TotalAmount != 7.13 || summary.TotalBills != 2 {
		t.Fatalf("provider totals: %+v", summary)
	}
	stats := request(t, h.GetNodes, "GET", "nodes", "", 200).Stats
	if stats.CurrentMonthPayments != 2.13 || stats.TotalSpent != 10.13 {
		t.Fatalf("stats: %+v", stats)
	}
	request(t, h.DeleteHistory, "DELETE", "history/"+history.Records[1].UUID, "", 204)
	request(t, h.DeleteProvider, "DELETE", "providers/"+other.UUID, "", 204)
	remaining := request(t, h.GetHistory, "GET", "history", "", 200)
	if len(remaining.Records) != 1 || remaining.Records[0].Amount != 5 {
		t.Fatalf("remaining history: %+v", remaining)
	}
	request(t, h.GetProvider, "GET", "providers/"+other.UUID, "", 404)
}

func TestBillingNodeAssignmentAndBulkReschedule(t *testing.T) {
	db := testdb.Open(t)
	h := NewHandler(db)
	node := database.Node{UUID: "node-1", Name: "Amsterdam", Address: "example.org", CountryCode: "NL"}
	if err := db.Create(&node).Error; err != nil {
		t.Fatal(err)
	}
	p := request(t, h.CreateProvider, "POST", "providers", `{"name":"Cloud"}`, 201)
	due := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)
	linked := request(t, h.CreateNode, "POST", "nodes", fmt.Sprintf(`{"providerUuid":%q,"nodeUuid":%q,"nextBillingAt":%q}`, p.UUID, node.UUID, due), 201)
	if len(linked.BillingNodes) != 1 || len(linked.AvailableBillingNodes) != 0 || linked.Stats.UpcomingNodesCount != 1 {
		t.Fatalf("assignment: %+v", linked)
	}
	first := linked.BillingNodes[0]
	if first.Name != node.Name || first.Node == nil || first.Node.UUID != node.UUID {
		t.Fatalf("linked node: %+v", first)
	}
	provider := request(t, h.GetProvider, "GET", "providers/"+p.UUID, "", 200)
	if len(provider.BillingNodes) != 1 || provider.BillingNodes[0].Details == nil || provider.BillingNodes[0].Details.CountryCode != "NL" {
		t.Fatalf("node details: %+v", provider)
	}
	both := request(t, h.CreateNode, "POST", "nodes", fmt.Sprintf(`{"providerUuid":%q,"name":" Extra ","nextBillingAt":%q}`, p.UUID, due), 201)
	if len(both.BillingNodes) != 2 || both.Stats.UpcomingNodesCount != 2 {
		t.Fatalf("second assignment: %+v", both)
	}
	second := both.BillingNodes[1]
	if second.UUID == first.UUID {
		second = both.BillingNodes[0]
	}
	if second.Name != "Extra" || second.Node != nil {
		t.Fatalf("unlinked node: %+v", second)
	}
	later := time.Now().UTC().AddDate(0, 0, 10).Format(time.RFC3339)
	updated := request(t, h.UpdateNode, "PATCH", "nodes", fmt.Sprintf(`{"uuids":[%q,%q],"nextBillingAt":%q}`, first.UUID, second.UUID, later), 200)
	if updated.Stats.UpcomingNodesCount != 0 || len(updated.BillingNodes) != 2 {
		t.Fatalf("rescheduled: %+v", updated)
	}
	for _, n := range updated.BillingNodes {
		if n.NextBillingAt != later {
			t.Errorf("billing date = %s, want %s", n.NextBillingAt, later)
		}
	}
	request(t, h.DeleteNode, "DELETE", "nodes/"+first.UUID, "", 204)
	after := request(t, h.GetNodes, "GET", "nodes", "", 200)
	if len(after.AvailableBillingNodes) != 1 || after.AvailableBillingNodes[0].UUID != node.UUID || len(after.BillingNodes) != 1 || after.BillingNodes[0].UUID != second.UUID {
		t.Fatalf("after unlink: %+v", after)
	}
}

func TestInvalidBillingRequests(t *testing.T) {
	h := NewHandler(testdb.Open(t))
	for _, handler := range []http.HandlerFunc{h.CreateProvider, h.CreateHistory, h.CreateNode} {
		request(t, handler, "POST", "create", "{", 400)
	}
	for _, handler := range []http.HandlerFunc{h.UpdateProvider, h.UpdateNode} {
		request(t, handler, "PATCH", "update", "{", 400)
		request(t, handler, "PATCH", "update", `{"uuid":"missing","name":"Updated"}`, 404)
	}
	request(t, h.UpdateNode, "PATCH", "nodes", "{}", 400)
}
