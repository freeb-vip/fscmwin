package catalog

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPrintLeaseRequiresBoundDeviceAndRejectsReplay(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	m := NewManager(Config{NamespaceID: 7, NodeID: "node-7"}, store)
	public, private, _ := ed25519.GenerateKey(rand.Reader)
	m.SetTicketPublicKey(base64.RawURLEncoding.EncodeToString(public))
	device, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(&device.PublicKey)
	now := time.Now()
	claims := map[string]any{"iss": "fscm-edge-print", "sub": "5", "namespace_id": 7, "node_id": "node-7", "device_id": "device-7", "device_public_key": base64.RawURLEncoding.EncodeToString(der), "offline_scopes": []string{"edge.print"}, "iat": now.Unix(), "nbf": now.Add(-time.Minute).Unix(), "exp": now.Add(time.Hour).Unix()}
	sign := func() string {
		body, _ := json.Marshal(claims)
		unsigned := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"EdDSA"}`)) + "." + base64.RawURLEncoding.EncodeToString(body)
		return unsigned + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(private, []byte(unsigned)))
	}
	req := httptest.NewRequest("POST", "/edge/print-jobs/direct", nil)
	body := []byte(`{"copies":1}`)
	hash := sha256.Sum256(body)
	hashText := base64.RawURLEncoding.EncodeToString(hash[:])
	timestamp := strconv.FormatInt(now.UnixMilli(), 10)
	nonce := "unique-device-nonce-123"
	canonical := strings.Join([]string{"POST", req.URL.Path, hashText, nonce, timestamp}, "\n")
	digest := sha256.Sum256([]byte(canonical))
	proof, _ := ecdsa.SignASN1(rand.Reader, device, digest[:])
	req.Header.Set("X-FSCM-Offline-Lease", sign())
	req.Header.Set("X-FSCM-Device-ID", "device-7")
	req.Header.Set("X-FSCM-Device-Key-Alg", "ES256")
	req.Header.Set("X-FSCM-Device-Timestamp", timestamp)
	req.Header.Set("X-FSCM-Device-Nonce", nonce)
	req.Header.Set("X-FSCM-Device-Body-SHA256", hashText)
	req.Header.Set("X-FSCM-Device-Signature", base64.RawURLEncoding.EncodeToString(proof))
	if err = m.AuthorizePrintLease(req, []byte(`{"copies":2}`)); err == nil {
		t.Fatal("tampered body accepted")
	}
	claims["node_id"] = "other"
	req.Header.Set("X-FSCM-Offline-Lease", sign())
	if err = m.AuthorizePrintLease(req, body); err == nil {
		t.Fatal("wrong node accepted")
	}
	claims["node_id"] = "node-7"
	claims["exp"] = now.Add(-time.Minute).Unix()
	req.Header.Set("X-FSCM-Offline-Lease", sign())
	if err = m.AuthorizePrintLease(req, body); err == nil {
		t.Fatal("expired lease accepted")
	}
	claims["exp"] = now.Add(time.Hour).Unix()
	req.Header.Set("X-FSCM-Offline-Lease", sign())
	if err = m.AuthorizePrintLease(req, body); err != nil {
		t.Fatal(err)
	}
	if err = m.AuthorizePrintLease(req, body); err == nil {
		t.Fatal("replayed proof accepted")
	}
	restarted := NewManager(Config{NamespaceID: 7, NodeID: "node-7"}, store)
	if !restarted.TicketKeyReady() {
		t.Fatal("trusted key lost on restart")
	}
	if err = restarted.AuthorizePrintLease(req, body); err == nil {
		t.Fatal("replay accepted after restart")
	}
}
