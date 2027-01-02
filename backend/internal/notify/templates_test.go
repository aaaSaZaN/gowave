package notify

import (
	"strings"
	"testing"
	"time"
)

func TestNodeNotificationDetails(t *testing.T) {
	n := &Notifier{}
	data := map[string]any{"name": "edge", "address": "edge.test", "port": 443, "lastStatusMessage": "timeout", "lastStatusChange": "2026-03-04T05:06:00Z", "notifyPercent": 85}
	for name, want := range map[string]string{
		"created": "#nodeCreated", "modified": "#nodeModified", "enabled": "#nodeEnabled", "disabled": "#nodeDisabled", "deleted": "#nodeDeleted",
		"connection_lost": "timeout", "connection_restored": "04.03.2026 05:06", "traffic_notify": "85 %",
	} {
		text, _ := n.render(Event{Name: "node." + name, Data: data})
		if !strings.Contains(text, want) || !strings.Contains(text, "edge.test") {
			t.Errorf("%s: %s", name, text)
		}
	}
}

func TestBillingReminders(t *testing.T) {
	n := &Notifier{}
	due := time.Now().UTC().Add(-75 * time.Hour)
	data := map[string]any{"nodeName": "edge", "providerName": "provider", "loginUrl": "https://example.org/login", "nextBillingAt": due.Format(time.RFC3339)}
	for _, suffix := range []string{"in_7_days", "in_48hrs", "in_24hrs", "due_today", "overdue_24hrs", "overdue_48hrs", "overdue_7_days"} {
		text, _ := n.render(Event{Name: "crm.infra_billing_node_payment_" + suffix, Data: data})
		for _, want := range []string{"edge", "provider", "https://example.org/login", due.Format("02.01.2006")} {
			if !strings.Contains(text, want) {
				t.Errorf("%s missing %s: %s", suffix, want, text)
			}
		}
		if strings.HasPrefix(suffix, "overdue") && !strings.Contains(text, "3 day(s)") {
			t.Errorf("overdue duration missing: %s", text)
		}
	}
}
