package catalog

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// AuthorizePrintLease verifies both the center grant and possession of the bound device key.
func (m *Manager) AuthorizePrintLease(request *http.Request, body []byte) error {
	return m.AuthorizeDeviceLease(request, body, "edge.print")
}

func (m *Manager) AuthorizeDeviceLease(request *http.Request, body []byte, requiredScope string) error {
	m.mu.Lock()
	key := append(ed25519.PublicKey(nil), m.ticketKey...)
	m.mu.Unlock()
	parts := strings.Split(request.Header.Get("X-FSCM-Offline-Lease"), ".")
	if len(parts) != 3 || len(key) != ed25519.PublicKeySize {
		return fmt.Errorf("离线打印授权不可用")
	}
	var header struct {
		Alg string `json:"alg"`
	}
	headerBytes, _ := base64.RawURLEncoding.DecodeString(parts[0])
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if json.Unmarshal(headerBytes, &header) != nil || header.Alg != "EdDSA" || err != nil || !ed25519.Verify(key, []byte(parts[0]+"."+parts[1]), sig) {
		return fmt.Errorf("离线打印授权签名无效")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return err
	}
	var claims struct {
		Issuer      string   `json:"iss"`
		Subject     string   `json:"sub"`
		NamespaceID uint     `json:"namespace_id"`
		NodeID      string   `json:"node_id"`
		DeviceID    string   `json:"device_id"`
		PublicKey   string   `json:"device_public_key"`
		Scopes      []string `json:"offline_scopes"`
		Expires     int64    `json:"exp"`
		NotBefore   int64    `json:"nbf"`
		Issued      int64    `json:"iat"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return fmt.Errorf("离线打印授权格式无效")
	}
	now := time.Now()
	hasScope := false
	for _, scope := range claims.Scopes {
		if scope == requiredScope {
			hasScope = true
		}
	}
	if claims.Issuer != "fscm-edge-print" || claims.Subject == "" || claims.NamespaceID != m.cfg.NamespaceID || claims.NodeID != m.cfg.NodeID || !hasScope || claims.Expires <= now.Unix() || claims.NotBefore > now.Unix() || claims.Expires-claims.Issued > 8*3600 {
		return fmt.Errorf("离线打印授权已过期或不适用于此节点")
	}
	if request.Header.Get("X-FSCM-Device-ID") != claims.DeviceID {
		return fmt.Errorf("打印设备身份不匹配")
	}
	timestamp, err := strconv.ParseInt(request.Header.Get("X-FSCM-Device-Timestamp"), 10, 64)
	if err != nil || timestamp < now.Add(-5*time.Minute).UnixMilli() || timestamp > now.Add(5*time.Minute).UnixMilli() {
		return fmt.Errorf("设备签名时间无效")
	}
	nonce := request.Header.Get("X-FSCM-Device-Nonce")
	if len(nonce) < 16 || len(nonce) > 120 {
		return fmt.Errorf("设备签名随机数无效")
	}
	hash := sha256.Sum256(body)
	hashText := base64.RawURLEncoding.EncodeToString(hash[:])
	if request.Header.Get("X-FSCM-Device-Body-SHA256") != hashText {
		return fmt.Errorf("打印内容签名不匹配")
	}
	canonical := strings.Join([]string{request.Method, request.URL.Path, hashText, nonce, strconv.FormatInt(timestamp, 10)}, "\n")
	digest := sha256.Sum256([]byte(canonical))
	keyBytes, err := base64.RawURLEncoding.DecodeString(claims.PublicKey)
	if err != nil {
		return err
	}
	deviceKey, err := x509.ParsePKIXPublicKey(keyBytes)
	if err != nil {
		return err
	}
	proof, err := base64.RawURLEncoding.DecodeString(request.Header.Get("X-FSCM-Device-Signature"))
	if err != nil {
		return err
	}
	valid := false
	switch public := deviceKey.(type) {
	case *ecdsa.PublicKey:
		valid = request.Header.Get("X-FSCM-Device-Key-Alg") == "ES256" && public.Curve.Params().BitSize == 256 && ecdsa.VerifyASN1(public, digest[:], proof)
	case *rsa.PublicKey:
		valid = request.Header.Get("X-FSCM-Device-Key-Alg") == "RS256" && public.N.BitLen() >= 2048 && rsa.VerifyPKCS1v15(public, crypto.SHA256, digest[:], proof) == nil
	}
	if !valid {
		return fmt.Errorf("打印设备签名无效")
	}
	return m.store.consumePrintNonce(m.cfg.NamespaceID, claims.DeviceID, nonce, now.UnixMilli())
}

func (s *Store) consumePrintNonce(ns uint, device, nonce string, now int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`CREATE TABLE IF NOT EXISTS edge_print_nonces(namespace_id INTEGER,device TEXT,nonce TEXT,accepted_at INTEGER,PRIMARY KEY(namespace_id,device,nonce))`); err != nil {
		return err
	}
	var latest int64
	if err = tx.QueryRow(`SELECT COALESCE(MAX(accepted_at),0) FROM edge_print_nonces WHERE namespace_id=?`, ns).Scan(&latest); err != nil {
		return err
	}
	if now < latest-300000 {
		return fmt.Errorf("节点时钟回退，请校准时间")
	}
	if _, err = tx.Exec(`DELETE FROM edge_print_nonces WHERE accepted_at < ?`, now-8*3600000); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO edge_print_nonces(namespace_id,device,nonce,accepted_at) VALUES(?,?,?,?)`, ns, device, nonce, now); err != nil {
		return fmt.Errorf("重复的打印设备签名")
	}
	return tx.Commit()
}
