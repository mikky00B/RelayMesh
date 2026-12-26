package sqlite

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestAuthChallengesAndUserWorkspaces(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "auth.db"), "auth-test")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Create challenge and enforce max attempts lockout
	if _, err := store.CreateAuthChallenge(ctx, "Alice@Example.com", "hash-ok", "magic-1", 10*time.Minute); err != nil {
		t.Fatalf("CreateAuthChallenge: %v", err)
	}
	for i := 0; i < 3; i++ {
		ok, err := store.VerifyOTPChallenge(ctx, "alice@example.com", "hash-wrong", 3)
		if err != nil || ok {
			t.Fatalf("attempt %d: expected false/nil, got %v/%v", i, ok, err)
		}
	}
	// Even the right code fails once maxAttempts (3) is reached
	ok, err := store.VerifyOTPChallenge(ctx, "alice@example.com", "hash-ok", 3)
	if err != nil || ok {
		t.Fatalf("expected lockout after 3 wrong attempts, got %v/%v", ok, err)
	}

	// Fresh challenge -> valid OTP succeeds once and cannot be replayed
	if _, err := store.CreateAuthChallenge(ctx, "alice@example.com", "hash-2", "magic-2", 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.VerifyOTPChallenge(ctx, "alice@example.com", "hash-2", 5); err != nil || !ok {
		t.Fatalf("expected valid OTP to succeed, got %v/%v", ok, err)
	}
	if ok, err := store.VerifyOTPChallenge(ctx, "alice@example.com", "hash-2", 5); err != nil || ok {
		t.Fatalf("expected replayed OTP to fail, got %v/%v", ok, err)
	}
	// Magic link from the same consumed challenge is also invalidated
	if _, ok, err := store.VerifyMagicChallenge(ctx, "magic-2"); err != nil || ok {
		t.Fatalf("expected consumed challenge magic token to fail, got %v/%v", ok, err)
	}

	// Fresh challenge -> magic link works once
	if _, err := store.CreateAuthChallenge(ctx, "bob@example.com", "hash-3", "magic-3", 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	email, ok, err := store.VerifyMagicChallenge(ctx, "magic-3")
	if err != nil || !ok || email != "bob@example.com" {
		t.Fatalf("expected magic link verification for bob, got email=%q ok=%v err=%v", email, ok, err)
	}
	if _, ok, err := store.VerifyMagicChallenge(ctx, "magic-3"); err != nil || ok {
		t.Fatalf("expected replayed magic link to fail, got %v/%v", ok, err)
	}

	// User upsert + auto-provisioned personal workspace
	alice, wsAlice, err := store.UpsertUserAndEnsureWorkspace(ctx, "alice@example.com", "admin@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if alice.Role != "member" || wsAlice.Name != "Personal" || wsAlice.OwnerUserID != alice.UserID {
		t.Fatalf("unexpected alice user/ws: %+v %+v", alice, wsAlice)
	}
	// Re-upserting keeps the same personal workspace
	alice2, wsAlice2, err := store.UpsertUserAndEnsureWorkspace(ctx, "ALICE@example.com", "admin@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if alice2.UserID != alice.UserID || wsAlice2.WorkspaceID != wsAlice.WorkspaceID {
		t.Fatalf("expected idempotent user & workspace, got %+v %+v", alice2, wsAlice2)
	}

	// Admin promotion
	admin, _, err := store.UpsertUserAndEnsureWorkspace(ctx, "admin@example.com", "admin@example.com")
	if err != nil || admin.Role != "admin" {
		t.Fatalf("expected admin role, got %+v err=%v", admin, err)
	}

	// Additional workspace creation & ownership queries
	wsProj, err := store.CreateUserWorkspace(ctx, alice.UserID, "Billing Service")
	if err != nil {
		t.Fatal(err)
	}
	list, err := store.ListUserWorkspaces(ctx, alice.UserID)
	if err != nil || len(list) != 2 {
		t.Fatalf("expected 2 workspaces for alice, got %d err=%v", len(list), err)
	}
	owned, err := store.IsWorkspaceOwnedBy(ctx, wsProj.WorkspaceID, alice.UserID)
	if err != nil || !owned {
		t.Fatalf("expected workspace to be owned by alice, got %v err=%v", owned, err)
	}
	ownerEmail, err := store.WorkspaceOwnerEmail(ctx, wsProj.WorkspaceID)
	if err != nil || ownerEmail != "alice@example.com" {
		t.Fatalf("expected owner email alice@example.com, got %q err=%v", ownerEmail, err)
	}
	allWS, err := store.ListWorkspaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, w := range allWS {
		if w == wsProj.WorkspaceID {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected ListWorkspaces to include %q, got %+v", wsProj.WorkspaceID, allWS)
	}
}
