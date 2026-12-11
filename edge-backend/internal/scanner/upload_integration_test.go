package scanner

import (
	"context"
	"encoding/json"
	"fmt"
	"fscm-edge/internal/registry"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// Exercise the real registry client, SQLite outbox and coordinator together.
func TestUploadRecoveryThroughCenterHTTP(t *testing.T) {
	var configured atomic.Bool
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-FSCM-Edge-Node-ID") != "edge-test" || r.Header.Get("X-Namespace-ID") != "7" {
			t.Error("missing identity headers")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/edge/scanners/bindings/active":
			fmt.Fprint(w, `{"code":0,"data":{"items":[{"id":9,"user_id":12,"device_fingerprint":"serial-gun"}]}}`)
		case "/api/edge/scanners/work-sessions":
			fmt.Fprint(w, `{"code":0,"data":{"items":[]}}`)
		case "/api/edge/scanners/devices/sync":
			fmt.Fprint(w, `{"code":0,"data":null}`)
		case "/api/edge/scanners/events/batch":
			var body struct {
				Events []struct {
					ID      string `json:"event_id"`
					Binding uint   `json:"binding_id"`
					Session uint   `json:"work_session_id"`
				} `json:"events"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Events) != 1 {
				t.Error("invalid upload")
				w.WriteHeader(400)
				return
			}
			event := body.Events[0]
			if event.Binding != 9 || event.Session != 0 {
				t.Errorf("bad attribution: %+v", event)
			}
			attempts.Add(1)
			if !configured.Load() {
				fmt.Fprintf(w, `{"code":0,"data":{"accepted_event_ids":[%q],"items":[{"event_id":%q,"outcome":"default_operation_type_required"}]}}`, event.ID, event.ID)
				return
			}
			fmt.Fprintf(w, `{"code":0,"data":{"accepted_event_ids":[%q],"items":[{"event_id":%q,"outcome":"auto_started","record_id":81}]}}`, event.ID, event.ID)
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	path := t.TempDir() + "/edge.db"
	client := registry.New(registry.Config{CenterURL: server.URL, NodeID: "edge-test", NamespaceID: 7, APIToken: "test-token"})
	c, err := New(path, client)
	if err != nil {
		t.Fatal(err)
	}
	c.ApplyConfig(Config{Enabled: true})
	if err := c.UpdateDevices([]Device{{Fingerprint: "serial-gun", State: "online"}}); err != nil {
		t.Fatal(err)
	}
	c.sync(context.Background())
	input := Input{CaptureID: "capture-http", DeviceFingerprint: "serial-gun", Payload: "ORDER-123"}
	first, err := c.Input(context.Background(), input)
	if err != nil || first.Outcome != "queued" {
		t.Fatalf("%+v %v", first, err)
	}
	c.dispatch(context.Background())
	pending, _, _ := c.store.queueStatus()
	if pending != 1 {
		t.Fatalf("blocked event lost: pending=%d", pending)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	c, err = New(path, client)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	configured.Store(true)
	if err := c.RetryEvent(first.EventID); err != nil {
		t.Fatal(err)
	}
	c.dispatch(context.Background())
	result, found, err := c.CaptureResult(input.CaptureID)
	if err != nil || !found || result.Outcome != "uploaded" {
		t.Fatalf("%+v found=%v err=%v", result, found, err)
	}
	second, err := c.Input(context.Background(), input)
	if err != nil || second.EventID != first.EventID || second.Outcome != "uploaded" {
		t.Fatalf("retry: %+v %v", second, err)
	}
	if attempts.Load() != 2 {
		t.Fatalf("attempts=%d", attempts.Load())
	}
}
