package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"fscm-edge/internal/printing"
	"fscm-edge/internal/registry"
	"github.com/gin-gonic/gin"
)

func TestCenterCustomLabelMatchesDirectAndRedeliveryDoesNotPrintAgain(t *testing.T) {
	service, available := newDirectPrintTestService(t)
	tpl := service.Templates()[0]
	tpl.LabelQRPrefix = "QR:"
	if err := service.SaveTemplate(tpl); err != nil {
		t.Fatal(err)
	}
	available.Set([]string{"Zebra"})
	center := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(gin.H{"data": gin.H{"lease_token": "test", "job": gin.H{
			"id": 42, "template_code": tpl.ID, "printer_name": "Zebra", "copies": 2, "job_type": "custom_label",
			"payload_snapshot": gin.H{"type": "custom_label", "label_content": "A12", "text": "A12", "qr_payload": "A12", "template_version": templateVersion(tpl)},
		}}})
	}))
	defer center.Close()
	reg := registry.New(registry.Config{CenterURL: center.URL, NodeID: "edge"})
	claim := func() {
		if ok, err := claimRemotePrintJob(context.Background(), reg, service, available); err != nil || !ok {
			t.Fatalf("claim: %v %v", ok, err)
		}
	}
	claim()
	job, ok := service.Lookup("center-job-42")
	if !ok || job.Kind != "custom_label" || job.Text != "A12" || job.QRCodeContent != "QR:A12" || job.Copies != 2 || job.Source != "center" {
		t.Fatalf("unexpected job: %+v", job)
	}
	if _, _, err := service.SetStatus(job.ID, "completed"); err != nil {
		t.Fatal(err)
	}
	claim()
	if jobs := service.Jobs(); len(jobs) != 1 || jobs[0].Status != "completed" {
		t.Fatalf("redelivery: %+v", jobs)
	}
}

func TestPrinterInventoryTracksDisconnectAndRecovery(t *testing.T) {
	a := &printerAvailability{}
	for _, ready := range []bool{false, true, false, true} {
		if ready {
			a.Set([]string{"Zebra"})
		} else {
			a.Set(nil)
		}
		printers := printInventory(nil, "Zebra", a)["printers"].([]map[string]interface{})
		if (len(printers) > 0) != ready || a.CanPrint() != ready {
			t.Fatalf("ready=%v, printers=%v", ready, printers)
		}
	}
}

func TestWebLabelRetryAndExclusiveDispatch(t *testing.T) {
	s, a := newDirectPrintTestService(t)
	for _, content := range []string{"one", "one", "two"} {
		b, _ := json.Marshal(gin.H{"template_id": "sku_60x40", "text": content, "prefix": "P", "copies": 1})
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/edge/web/label-jobs", bytes.NewReader(b))
		c.Request.Header.Set("Idempotency-Key", "replayed")
		createManualTextJob(c, s, a)
		if (content == "one" && w.Code != 202) || (content == "two" && w.Code != 409) {
			t.Fatalf("status %d %s", w.Code, w.Body)
		}
	}
	jobs := s.Jobs()
	if len(jobs) != 1 || jobs[0].QRCodeContent != "Pone" {
		t.Fatal(jobs)
	}
	results := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func() { _, _, err := s.SetStatus(jobs[0].ID, "printing"); results <- err }()
	}
	owners := 0
	for i := 0; i < 8; i++ {
		if err := <-results; err == nil {
			owners++
		} else if !errors.Is(err, printing.ErrAlreadyPrinting) {
			t.Fatal(err)
		}
	}
	if owners != 1 {
		t.Fatalf("got %d workers", owners)
	}
}

func TestOnlyPreDispatchLocalFailuresCanBeRetried(t *testing.T) {
	s, _ := newDirectPrintTestService(t)
	for _, tc := range []struct {
		remote, started bool
		final, expected string
	}{
		{false, false, "failed", "queued"},
		{false, true, "failed", "failed"},
		{false, true, "completed", "completed"},
		{false, true, "interrupted", "interrupted"},
		{false, true, "printing", "printing"},
		{true, false, "failed", "failed"},
	} {
		req := printing.Request{Kind: "manual_text", Text: tc.final, Copies: 1}
		var job printing.Job
		var err error
		if tc.remote {
			job, _, err = s.CreateRemote(req, 37, "test")
		} else {
			job, _, err = s.Create(req)
		}
		if err != nil {
			t.Fatal(err)
		}
		if tc.started {
			if _, _, err := s.SetStatus(job.ID, "printing"); err != nil {
				t.Fatal(err)
			}
		}
		if tc.final != "printing" {
			if _, _, err := s.SetStatusWithError(job.ID, tc.final, "test"); err != nil {
				t.Fatal(err)
			}
		}
		retried, ok, err := s.SetStatus(job.ID, "queued")
		if !ok || err != nil || retried.Status != tc.expected {
			t.Fatalf("%+v => %+v, %v", tc, retried, err)
		}
		if retried.Status == "queued" && (retried.FinishedAt != nil || retried.Error != "") {
			t.Fatalf("stale failure: %+v", retried)
		}
	}
}

func TestDirectAuthUnavailableConsumesBodyAndNeverQueues(t *testing.T) {
	s, a := newDirectPrintTestService(t)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	body := bytes.NewBufferString(`{"type":"custom_label","idempotency_key":"unaccepted"}`)
	c.Request = httptest.NewRequest(http.MethodPost, "/edge/print-jobs/direct", body)
	c.Request.Header.Set("Authorization", "Bearer test")
	createDirectPrintJob(c, s, a, func(context.Context, string) error { return errors.New("offline") })
	if w.Code != 503 || body.Len() != 0 || !bytes.Contains(w.Body.Bytes(), []byte("DIRECT_PRINT_AUTH_UNAVAILABLE")) || len(s.Jobs()) != 0 {
		t.Fatalf("unexpected rejection: %d %s, unread=%d", w.Code, w.Body, body.Len())
	}
}
