package configprofiles

import (
	"net/http/httptest"
	"strings"
	"testing"

	"gowave/internal/database"
	"gowave/internal/testdb"
)

func TestHostBulkActionsPreserveOtherHosts(t *testing.T) {
	db := testdb.Open(t)
	h := NewHandler(NewService(db))
	for _, id := range []string{"target", "other"} {
		if err := db.Create(&database.Host{UUID: id, Remark: id, Address: id + ".test", Port: 443}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, action := range []string{"update", "disable", "enable", "delete"} {
		r := httptest.NewRequest("POST", "/"+action, strings.NewReader(`{"uuids":["target"],"tags":["edge"],"port":8443,"internalSquadsMode":"ALL","excludeFromSubscriptionTypes":["STASH"]}`))
		w := httptest.NewRecorder()
		h.BulkHostsAction(w, r)
		if w.Code != 204 {
			t.Fatalf("%s: %d %s", action, w.Code, w.Body)
		}
		var rows []database.Host
		if err := db.Where("uuid IN ?", []string{"target", "other"}).Order("uuid").Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		if len(rows) == 0 || rows[0].UUID != "other" || rows[0].Port != 443 || rows[0].IsDisabled {
			t.Fatal("unselected host changed")
		}
		if action == "delete" {
			if len(rows) != 1 {
				t.Fatal("target not deleted")
			}
		} else if len(rows) != 2 || rows[1].Port != 8443 || strings.Join(rows[1].Tags, ",") != "edge" || rows[1].IsDisabled != (action == "disable") {
			t.Fatalf("unexpected hosts after %s: %+v", action, rows)
		}
	}
}
