package sync

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/mikky00B/RelayMesh/internal/core"
)

type e2ePayload struct {
	E2E   string `json:"__e2e"`
	Nonce string `json:"nonce"`
	CT    string `json:"ct"`
}

// ParseE2EKey decodes a base64-encoded 32-byte AES-256-GCM key.
// An empty string disables E2E encryption (returns nil, nil).
func ParseE2EKey(b64 string) ([]byte, error) {
	if b64 == "" {
		return nil, nil
	}
	key, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, fmt.Errorf("decode E2E key: %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("E2E key must be 32 bytes (AES-256), got %d", len(key))
	}
	return key, nil
}

// EncryptEnvelope wraps env.Payload with AES-256-GCM when key is non-empty.
func EncryptEnvelope(env core.EventEnvelope, key []byte) (core.EventEnvelope, error) {
	if len(key) == 0 {
		return env, nil
	}
	if len(key) != 32 {
		return env, errors.New("E2E key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return env, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return env, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return env, err
	}
	ct := gcm.Seal(nil, nonce, env.Payload, nil)
	wrapped, err := json.Marshal(e2ePayload{
		E2E:   "aes256gcm",
		Nonce: base64.StdEncoding.EncodeToString(nonce),
		CT:    base64.StdEncoding.EncodeToString(ct),
	})
	if err != nil {
		return env, err
	}
	env.Payload = wrapped
	return env, nil
}

// DecryptEnvelope unwraps AES-256-GCM payloads if present. Plaintext payloads pass through.
func DecryptEnvelope(env core.EventEnvelope, key []byte) (core.EventEnvelope, error) {
	var probe e2ePayload
	if err := json.Unmarshal(env.Payload, &probe); err != nil || probe.E2E != "aes256gcm" {
		return env, nil
	}
	if len(key) != 32 {
		return env, errors.New("encrypted payload received but no 32-byte E2E key configured")
	}
	nonce, err := base64.StdEncoding.DecodeString(probe.Nonce)
	if err != nil {
		return env, fmt.Errorf("decode nonce: %w", err)
	}
	ct, err := base64.StdEncoding.DecodeString(probe.CT)
	if err != nil {
		return env, fmt.Errorf("decode ciphertext: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return env, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return env, err
	}
	pt, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return env, fmt.Errorf("decrypt E2E payload: %w", err)
	}
	env.Payload = json.RawMessage(pt)
	return env, nil
}
