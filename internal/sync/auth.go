package sync

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type deviceKeyFile struct {
	PublicKey  string `json:"public_key"`
	PrivateKey string `json:"private_key"`
}

// LoadOrCreateDeviceKey loads an Ed25519 keypair from path or creates a new one (0600).
func LoadOrCreateDeviceKey(path string) (ed25519.PublicKey, ed25519.PrivateKey, error) {
	if raw, err := os.ReadFile(path); err == nil {
		var f deviceKeyFile
		if err := json.Unmarshal(raw, &f); err != nil {
			return nil, nil, fmt.Errorf("parse device key: %w", err)
		}
		pubBytes, err := base64.StdEncoding.DecodeString(f.PublicKey)
		if err != nil || len(pubBytes) != ed25519.PublicKeySize {
			return nil, nil, errors.New("invalid ed25519 public key")
		}
		privBytes, err := base64.StdEncoding.DecodeString(f.PrivateKey)
		if err != nil || len(privBytes) != ed25519.PrivateKeySize {
			return nil, nil, errors.New("invalid ed25519 private key")
		}
		return ed25519.PublicKey(pubBytes), ed25519.PrivateKey(privBytes), nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, nil, err
	}
	blob, err := json.MarshalIndent(deviceKeyFile{
		PublicKey:  base64.StdEncoding.EncodeToString(pub),
		PrivateKey: base64.StdEncoding.EncodeToString(priv),
	}, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	if err := os.WriteFile(path, blob, 0o600); err != nil {
		return nil, nil, err
	}
	return pub, priv, nil
}

// SignHandshake creates an Ed25519-signed device auth token: "<deviceID>.<unixSec>.<base64urlSig>".
func SignHandshake(deviceID string, priv ed25519.PrivateKey, now time.Time) string {
	ts := strconv.FormatInt(now.UTC().Unix(), 10)
	msg := deviceID + "." + ts
	sig := ed25519.Sign(priv, []byte(msg))
	return msg + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// VerifyHandshake validates an Ed25519 handshake token and clock skew.
func VerifyHandshake(token string, lookupPub func(deviceID string) (ed25519.PublicKey, bool), maxSkew time.Duration) (string, error) {
	if maxSkew <= 0 {
		maxSkew = 5 * time.Minute
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", errors.New("malformed device handshake token")
	}
	deviceID, tsStr, sigStr := parts[0], parts[1], parts[2]
	unixSec, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return "", errors.New("invalid handshake timestamp")
	}
	diff := time.Since(time.Unix(unixSec, 0))
	if diff < 0 {
		diff = -diff
	}
	if diff > maxSkew {
		return "", errors.New("handshake token expired or clock skew exceeded")
	}

	pub, ok := lookupPub(deviceID)
	if !ok || len(pub) != ed25519.PublicKeySize {
		return "", fmt.Errorf("unknown device %q", deviceID)
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigStr)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return "", errors.New("invalid handshake signature encoding")
	}
	msg := deviceID + "." + tsStr
	if !ed25519.Verify(pub, []byte(msg), sig) {
		return "", errors.New("handshake signature verification failed")
	}
	return deviceID, nil
}
