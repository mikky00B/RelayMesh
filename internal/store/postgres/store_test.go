package postgres

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/mikky00B/RelayMesh/internal/core"
)

func TestEmbeddedSchemaContainsRequiredTables(t *testing.T) {
	required := []string{
		"CREATE TABLE IF NOT EXISTS tenants",
		"CREATE TABLE IF NOT EXISTS events",
		"CREATE TABLE IF NOT EXISTS tasks_view",
		"CREATE TABLE IF NOT EXISTS artifacts_view",
		"CREATE TABLE IF NOT EXISTS artifact_versions",
		"CREATE TABLE IF NOT EXISTS leases_view",
		"CREATE TABLE IF NOT EXISTS agent_cursors",
		"CREATE TABLE IF NOT EXISTS gates_view",
		"CREATE TABLE IF NOT EXISTS decisions_view",
		"CREATE TABLE IF NOT EXISTS messages_view",
		"CREATE TABLE IF NOT EXISTS taint_lineage",
		"CREATE TABLE IF NOT EXISTS sync_cursors",
	}
	for _, table := range required {
		if !strings.Contains(schemaSQL, table) {
			t.Fatalf("missing table definition in postgres schema: %s", table)
		}
	}
}

func TestPostgresIntegrationOptional(t *testing.T) {
	dsn := os.Getenv("RELAYMESH_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("RELAYMESH_TEST_POSTGRES_URL not set")
	}
	ctx := context.Background()
	s, err := Open(ctx, dsn, "pg-test")
	if err != nil {
		t.Fatalf("open postgres: %v", err)
	}
	defer s.Close()

	env := core.EventEnvelope{
		WorkspaceID:    "pg_test_ws",
		Actor:          core.Actor{Kind: core.ActorAgent, ID: "codex", TrustTier: core.TrustT1Sandboxed},
		IdempotencyKey: "pg-idem-1",
		Type:           core.EventMessagePosted,
		Payload:        []byte(`{"message_id":"m1","thread_id":"t1","body":"hello pg"}`),
	}
	first, err := s.Append(ctx, env)
	if err != nil {
		t.Fatalf("append 1: %v", err)
	}
	second, err := s.Append(ctx, env)
	if err != nil {
		t.Fatalf("append 2: %v", err)
	}
	if first.EventID != second.EventID || first.Seq != second.Seq {
		t.Fatalf("expected idempotent replay, got %+v vs %+v", first, second)
	}
}
