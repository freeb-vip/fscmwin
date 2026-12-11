package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestScannerDispatchChecksBusinessReceipt(t *testing.T) {
	for _, tc := range []struct {
		name, body           string
		status               int
		wantError, permanent bool
	}{
		{"saved", `{"code":0,"data":{"accepted_event_ids":["scan"],"items":[{"event_id":"scan","record_id":42}]}}`, 200, false, false},
		{"configuration", `{"code":0,"data":{"accepted_event_ids":["scan"],"items":[{"event_id":"scan","outcome":"default_operation_type_required"}]}}`, 200, true, false},
		{"missing receipt", `{"code":0,"data":{}}`, 200, true, false},
		{"unrecognized", `{"code":0,"data":{"accepted_event_ids":["scan"],"items":[{"event_id":"scan","outcome":"unrecognized"}]}}`, 200, true, true},
		{"unauthorized", `{}`, 401, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-FSCM-Edge-Node-ID") != "node" {
					t.Error("missing node header")
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			client := New(Config{CenterURL: server.URL, NodeID: "node"})
			permanent, err := client.DispatchScanner(context.Background(), "scanner.scan", json.RawMessage(`{"event_id":"scan"}`))
			if (err != nil) != tc.wantError || permanent != tc.permanent {
				t.Fatalf("permanent=%v err=%v", permanent, err)
			}
		})
	}
}
