package security

import (
	"crypto/rand"
	"strings"
	"testing"
	"time"
)

func TestMintAndVerifyTaskToken(t *testing.T) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}

	tok, err := MintTaskToken(secret, "ws_alpha", "task_123", "worker-1", 5*time.Minute)
	if err != nil {
		t.Fatalf("MintTaskToken: %v", err)
	}
	if !strings.HasPrefix(tok, TaskTokenPrefix) {
		t.Fatalf("expected prefix %q, got %q", TaskTokenPrefix, tok)
	}

	claims, err := VerifyTaskToken(secret, tok)
	if err != nil {
		t.Fatalf("VerifyTaskToken: %v", err)
	}
	if claims.WorkspaceID != "ws_alpha" || claims.TaskID != "task_123" || claims.AgentID != "worker-1" {
		t.Fatalf("unexpected claims: %+v", claims)
	}

	// Tampered signature must fail (flip an interior signature character to avoid base64url trailing unused bits).
	idx := len(tok) - 5
	replacement := "A"
	if tok[idx] == 'A' {
		replacement = "B"
	}
	if _, err := VerifyTaskToken(secret, tok[:idx]+replacement+tok[idx+1:]); err == nil {
		t.Fatal("expected tampered token to be rejected")
	}

	// Wrong secret must fail.
	other := make([]byte, 32)
	if _, err := rand.Read(other); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyTaskToken(other, tok); err == nil {
		t.Fatal("expected wrong secret to be rejected")
	}

	// Malformed tokens must fail.
	for _, bad := range []string{"", "tok_123", "rmtt_onlyone", "rmtt_a.b.c", "rmtt_!!!.!!!"} {
		if _, err := VerifyTaskToken(secret, bad); err == nil {
			t.Fatalf("expected malformed token %q to be rejected", bad)
		}
	}

	// Expired token must fail.
	expired, err := MintTaskToken(secret, "ws_alpha", "task_exp", "worker-1", 1*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)
	if _, err := VerifyTaskToken(secret, expired); err == nil {
		t.Fatal("expected expired token to be rejected")
	}
}
