package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/mikky00B/RelayMesh/internal/core"
)

//go:embed schema.sql
var schemaSQL string

// Store implements the RelayMesh event-sourced Blackboard backed by pure-Go SQLite (WAL mode).
type Store struct {
	db          *sql.DB
	clock       *core.Clock
	hookMu      sync.RWMutex
	afterAppend func(context.Context, core.EventEnvelope)
}

// SetAfterAppendHook registers a callback invoked strictly after a transaction commits.
func (s *Store) SetAfterAppendHook(fn func(context.Context, core.EventEnvelope)) {
	s.hookMu.Lock()
	defer s.hookMu.Unlock()
	s.afterAppend = fn
}

func (s *Store) fireAfterAppend(ctx context.Context, envs ...core.EventEnvelope) {
	if s == nil {
		return
	}
	s.hookMu.RLock()
	fn := s.afterAppend
	s.hookMu.RUnlock()
	if fn == nil {
		return
	}
	for _, e := range envs {
		if e.EventID != "" {
			fn(ctx, e)
		}
	}
}

// Open initializes (or opens) the SQLite WAL database at dbPath and applies migrations.
func Open(dbPath, nodeID string) (*Store, error) {
	if dbPath == "" {
		return nil, errors.New("db path cannot be empty")
	}
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// SQLite allows a single concurrent writer cleanly without SQLITE_BUSY thrashing.
	db.SetMaxOpenConns(1)

	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA foreign_keys=ON;",
		"PRAGMA busy_timeout=5000;",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("exec pragma %q: %w", p, err)
		}
	}

	if _, err := db.Exec(schemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	if err := ensureTaskWakeColumns(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate tasks_view wake columns: %w", err)
	}
	if err := ensureOAuthTokenColumns(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate oauth_tokens columns: %w", err)
	}
	if err := ensureWorkspaceAgentColumns(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate workspace_agents columns: %w", err)
	}
	if err := ensureUserDeviceColumns(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate user_devices columns: %w", err)
	}
	if err := ensureMessageColumns(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate messages_view columns: %w", err)
	}

	return &Store{
		db:    db,
		clock: core.NewClock(nodeID),
	}, nil
}

func ensureOAuthTokenColumns(db *sql.DB) error {
	return ensureTableColumns(db, "oauth_tokens", map[string]string{
		"workspace_id": `ALTER TABLE oauth_tokens ADD COLUMN workspace_id TEXT NOT NULL DEFAULT ''`,
	})
}

func ensureWorkspaceAgentColumns(db *sql.DB) error {
	return ensureTableColumns(db, "workspace_agents", map[string]string{
		"command":     `ALTER TABLE workspace_agents ADD COLUMN command TEXT NOT NULL DEFAULT ''`,
		"webhook_url": `ALTER TABLE workspace_agents ADD COLUMN webhook_url TEXT NOT NULL DEFAULT ''`,
		"is_manager":  `ALTER TABLE workspace_agents ADD COLUMN is_manager INTEGER NOT NULL DEFAULT 0`,
	})
}

func ensureMessageColumns(db *sql.DB) error {
	return ensureTableColumns(db, "messages_view", map[string]string{
		"lane": `ALTER TABLE messages_view ADD COLUMN lane TEXT NOT NULL DEFAULT ''`,
	})
}

func ensureUserDeviceColumns(db *sql.DB) error {
	return ensureTableColumns(db, "user_devices", map[string]string{
		"last_used_at": `ALTER TABLE user_devices ADD COLUMN last_used_at TEXT NOT NULL DEFAULT ''`,
	})
}

func ensureTableColumns(db *sql.DB, table string, migrations map[string]string) error {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	existing := make(map[string]bool)
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		existing[name] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for col, stmt := range migrations {
		if existing[col] {
			continue
		}
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

func ensureTaskWakeColumns(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(tasks_view)`)
	if err != nil {
		return err
	}
	existing := make(map[string]bool)
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		existing[name] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	migrations := []struct {
		name string
		stmt string
	}{
		{"wake_status", `ALTER TABLE tasks_view ADD COLUMN wake_status TEXT NOT NULL DEFAULT ''`},
		{"wake_run_ref", `ALTER TABLE tasks_view ADD COLUMN wake_run_ref TEXT NOT NULL DEFAULT ''`},
		{"wake_duration_ms", `ALTER TABLE tasks_view ADD COLUMN wake_duration_ms INTEGER NOT NULL DEFAULT 0`},
		{"wake_summary", `ALTER TABLE tasks_view ADD COLUMN wake_summary TEXT NOT NULL DEFAULT ''`},
	}
	for _, m := range migrations {
		if existing[m.name] {
			continue
		}
		if _, err := db.Exec(m.stmt); err != nil {
			return err
		}
	}
	return nil
}

// Close closes the underlying SQLite database handle.
func (s *Store) Close() error {
	return s.db.Close()
}

// Append writes an immutable EventEnvelope inside a BEGIN IMMEDIATE transaction,
// enforcing per-workspace idempotency and monotonic seq allocation.
func (s *Store) Append(ctx context.Context, env core.EventEnvelope) (core.EventEnvelope, error) {
	out, err := s.AppendMirror(ctx, env)
	if err != nil {
		return core.EventEnvelope{}, err
	}
	s.fireAfterAppend(ctx, out)
	return out, nil
}

// AppendMirror writes an inbound replicated EventEnvelope without firing the afterAppend hook.
func (s *Store) AppendMirror(ctx context.Context, env core.EventEnvelope) (core.EventEnvelope, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return core.EventEnvelope{}, err
	}
	defer func() { _ = tx.Rollback() }()

	out, err := s.appendTx(ctx, tx, env)
	if err != nil {
		return core.EventEnvelope{}, err
	}
	if err := tx.Commit(); err != nil {
		return core.EventEnvelope{}, err
	}
	return out, nil
}

func (s *Store) appendTx(ctx context.Context, tx *sql.Tx, env core.EventEnvelope) (core.EventEnvelope, error) {
	if env.WorkspaceID == "" {
		env.WorkspaceID = "default"
	}
	if env.IdempotencyKey == "" {
		env.IdempotencyKey = core.NewEventID()
	}

	// Idempotency check: return existing event if already persisted.
	existing, found, err := getEventByIdempotencyTx(ctx, tx, env.WorkspaceID, env.IdempotencyKey)
	if err != nil {
		return core.EventEnvelope{}, err
	}
	if found {
		return existing, nil
	}

	var maxSeq int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM events WHERE workspace_id = ?`, env.WorkspaceID).Scan(&maxSeq); err != nil {
		return core.EventEnvelope{}, err
	}

	if env.EventID == "" {
		env.EventID = core.NewEventID()
	}
	env.Seq = maxSeq + 1
	if env.TraceID == "" {
		env.TraceID = env.EventID
	}
	if env.TS == "" {
		env.TS = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if env.HLC == "" {
		env.HLC = s.clock.Next()
	} else {
		_ = s.clock.Observe(env.HLC)
	}
	if env.SchemaVersion == 0 {
		env.SchemaVersion = 1
	}
	if env.Taint.Sources == nil {
		env.Taint.Sources = []string{}
	}
	if len(env.Payload) == 0 {
		env.Payload = json.RawMessage(`{}`)
	}

	sourcesJSON, err := json.Marshal(env.Taint.Sources)
	if err != nil {
		return core.EventEnvelope{}, err
	}
	taintedInt := boolToInt(env.Taint.Tainted)

	_, err = tx.ExecContext(ctx, `
		INSERT INTO events (
			event_id, seq, workspace_id, thread_id, task_id, trace_id,
			causation_id, correlation_id, ts, hlc,
			actor_kind, actor_id, actor_adapter, trust_tier,
			tainted, taint_sources, idempotency_key, schema_version, type, payload
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		env.EventID, env.Seq, env.WorkspaceID, nullStr(env.ThreadID), nullStr(env.TaskID), env.TraceID,
		nullStr(env.CausationID), nullStr(env.CorrelationID), env.TS, env.HLC,
		string(env.Actor.Kind), env.Actor.ID, nullStr(env.Actor.Adapter), string(env.Actor.TrustTier),
		taintedInt, string(sourcesJSON), env.IdempotencyKey, env.SchemaVersion, env.Type, string(env.Payload),
	)
	if err != nil {
		return core.EventEnvelope{}, fmt.Errorf("insert event: %w", err)
	}

	for _, src := range env.Taint.Sources {
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO taint_lineage (derived_event_id, source_event_id) VALUES (?, ?)`,
			env.EventID, src,
		); err != nil {
			return core.EventEnvelope{}, fmt.Errorf("insert taint_lineage: %w", err)
		}
	}

	if err := applyProjectionTx(ctx, tx, env); err != nil {
		return core.EventEnvelope{}, fmt.Errorf("apply projection for %s: %w", env.Type, err)
	}
	return env, nil
}

func applyProjectionTx(ctx context.Context, tx *sql.Tx, env core.EventEnvelope) error {
	switch env.Type {
	case core.EventTaskCreated:
		var p core.TaskCreatedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		depsJSON, _ := json.Marshal(p.Contract.DependsOn)
		contractJSON, _ := json.Marshal(p.Contract)
		sourcesJSON, _ := json.Marshal(env.Taint.Sources)
		_, err := tx.ExecContext(ctx, `
			INSERT INTO tasks_view (
				task_id, workspace_id, title, state, assigned_agent,
				depends_on_json, contract_json, hop_count, turn_count, cost_usd,
				tainted, taint_sources, branch, updated_seq
			) VALUES (?, ?, ?, ?, ?, ?, ?, 0, 0, 0.0, ?, ?, ?, ?)`,
			p.TaskID, env.WorkspaceID, p.Title, core.TaskStateQueued, nullStr(p.Contract.PreferredAgent),
			string(depsJSON), string(contractJSON), boolToInt(env.Taint.Tainted), string(sourcesJSON),
			nullStr(p.Contract.Branch), env.Seq,
		)
		return err

	case core.EventTaskAssigned:
		var p core.TaskAssignedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		var contractRaw string
		_ = tx.QueryRowContext(ctx, `SELECT contract_json FROM tasks_view WHERE task_id = ? AND workspace_id = ?`, p.TaskID, env.WorkspaceID).Scan(&contractRaw)
		if contractRaw != "" && p.AgentID != "" {
			var contract core.HandoffContract
			if json.Unmarshal([]byte(contractRaw), &contract) == nil {
				contract.PreferredAgent = p.AgentID
				if updatedJSON, err := json.Marshal(contract); err == nil {
					contractRaw = string(updatedJSON)
				}
			}
		}
		if p.Requeue {
			if contractRaw != "" {
				_, err := tx.ExecContext(ctx, `
					UPDATE tasks_view
					SET state = ?,
					    assigned_agent = ?,
					    contract_json = ?,
					    wake_status = '',
					    wake_run_ref = '',
					    wake_duration_ms = 0,
					    wake_summary = '',
					    updated_seq = ?
					WHERE task_id = ? AND workspace_id = ?`,
					core.TaskStateQueued, nullStr(p.AgentID), contractRaw, env.Seq, p.TaskID, env.WorkspaceID,
				)
				return err
			}
			_, err := tx.ExecContext(ctx, `
				UPDATE tasks_view
				SET state = ?,
				    assigned_agent = ?,
				    wake_status = '',
				    wake_run_ref = '',
				    wake_duration_ms = 0,
				    wake_summary = '',
				    updated_seq = ?
				WHERE task_id = ? AND workspace_id = ?`,
				core.TaskStateQueued, nullStr(p.AgentID), env.Seq, p.TaskID, env.WorkspaceID,
			)
			return err
		}
		if contractRaw != "" {
			_, err := tx.ExecContext(ctx, `
				UPDATE tasks_view SET assigned_agent = ?, contract_json = ?, updated_seq = ? WHERE task_id = ? AND workspace_id = ?`,
				nullStr(p.AgentID), contractRaw, env.Seq, p.TaskID, env.WorkspaceID,
			)
			return err
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE tasks_view SET assigned_agent = ?, updated_seq = ? WHERE task_id = ? AND workspace_id = ?`,
			nullStr(p.AgentID), env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventTaskCancelled:
		var p core.TaskCancelledPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE tasks_view
			SET state = ?,
			    wake_summary = CASE WHEN ? != '' THEN ? ELSE wake_summary END,
			    updated_seq = ?
			WHERE task_id = ? AND workspace_id = ?`,
			core.TaskStateCancelled, p.Reason, p.Reason, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventTaskStarted:
		var p core.TaskStartedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE tasks_view
			SET state = ?, assigned_agent = ?, turn_count = turn_count + 1, updated_seq = ?
			WHERE task_id = ? AND workspace_id = ?`,
			core.TaskStateRunning, p.AgentID, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventTaskHandoffRequested:
		var p core.TaskHandoffRequestedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		if err := mergeTaskTaintTx(ctx, tx, env.WorkspaceID, p.TaskID, env.Taint); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE tasks_view
			SET state = ?, assigned_agent = ?, hop_count = ?, updated_seq = ?
			WHERE task_id = ? AND workspace_id = ?`,
			core.TaskStateQueued, p.ToAgent, p.HopCount, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventLeaseAcquired:
		var p core.LeaseAcquiredPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO leases_view (lease_id, workspace_id, resource_uri, holder_id, task_id, fencing_token, expires_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(resource_uri) DO UPDATE SET
				lease_id = excluded.lease_id,
				holder_id = excluded.holder_id,
				task_id = excluded.task_id,
				fencing_token = excluded.fencing_token,
				expires_at = excluded.expires_at`,
			p.LeaseID, env.WorkspaceID, p.ResourceURI, p.HolderID, p.TaskID, p.FencingToken, p.ExpiresAt,
		)
		return err

	case core.EventLeaseReleased, core.EventLeaseExpired:
		var p core.LeaseReleasedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		if p.LeaseID != "" {
			_, err := tx.ExecContext(ctx, `DELETE FROM leases_view WHERE lease_id = ? AND workspace_id = ?`, p.LeaseID, env.WorkspaceID)
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM leases_view WHERE resource_uri = ? AND workspace_id = ?`, p.ResourceURI, env.WorkspaceID)
		return err

	case core.EventArtifactCreated:
		var p core.ArtifactCreatedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		sourcesJSON, _ := json.Marshal(env.Taint.Sources)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO artifacts_view (
				artifact_id, workspace_id, kind, title, latest_version, mime_type, tainted, taint_sources, updated_seq
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.ArtifactID, env.WorkspaceID, p.Kind, p.Title, p.Version, p.MimeType,
			boolToInt(env.Taint.Tainted), string(sourcesJSON), env.Seq,
		); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO artifact_versions (
				artifact_id, version, base_version, patch_format, content_or_patch, sha256, author_id, tainted, taint_sources, created_seq
			) VALUES (?, ?, NULL, 'replace', ?, ?, ?, ?, ?, ?)`,
			p.ArtifactID, p.Version, p.Content, p.SHA256, env.Actor.ID,
			boolToInt(env.Taint.Tainted), string(sourcesJSON), env.Seq,
		)
		return err

	case core.EventArtifactPatched:
		var p core.ArtifactPatchedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		sourcesJSON, _ := json.Marshal(env.Taint.Sources)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO artifact_versions (
				artifact_id, version, base_version, patch_format, content_or_patch, sha256, author_id, tainted, taint_sources, created_seq
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.ArtifactID, p.NewVersion, p.BaseVersion, p.PatchFormat, p.Patch, p.SHA256, env.Actor.ID,
			boolToInt(env.Taint.Tainted), string(sourcesJSON), env.Seq,
		); err != nil {
			return err
		}
		// Merge taint upward onto artifacts_view (taint is sticky).
		existing, err := loadArtifactTaintTx(ctx, tx, env.WorkspaceID, p.ArtifactID)
		if err != nil {
			return err
		}
		merged := core.PropagateTaint(env.Actor.TrustTier, []core.Taint{existing, env.Taint}, "")
		mergedJSON, _ := json.Marshal(merged.Sources)
		_, err = tx.ExecContext(ctx, `
			UPDATE artifacts_view
			SET latest_version = ?, tainted = ?, taint_sources = ?, updated_seq = ?
			WHERE artifact_id = ? AND workspace_id = ?`,
			p.NewVersion, boolToInt(merged.Tainted), string(mergedJSON), env.Seq, p.ArtifactID, env.WorkspaceID,
		)
		return err

	case core.EventTaskCompleted:
		var p core.TaskCompletedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE tasks_view SET state = ?, updated_seq = ? WHERE task_id = ? AND workspace_id = ?`,
			core.TaskStateCompleted, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventTaskFailed:
		var p core.TaskFailedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		if p.Retryable {
			_, err := tx.ExecContext(ctx, `
				UPDATE tasks_view
				SET state = ?,
				    wake_status = '',
				    wake_run_ref = '',
				    wake_duration_ms = 0,
				    wake_summary = '',
				    updated_seq = ?
				WHERE task_id = ? AND workspace_id = ?`,
				core.TaskStateQueued, env.Seq, p.TaskID, env.WorkspaceID,
			)
			return err
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE tasks_view SET state = ?, updated_seq = ? WHERE task_id = ? AND workspace_id = ?`,
			core.TaskStateFailed, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventWakeupDispatched:
		var p core.WakeupDispatchedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE tasks_view
			SET wake_status = 'dispatched', updated_seq = ?
			WHERE task_id = ? AND workspace_id = ?`,
			env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventWakeupAcked:
		var p core.WakeupAckedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		if env.TaskID == "" {
			return nil
		}
		wakeStatus := "running"
		if !p.Accepted {
			wakeStatus = "fallback"
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE tasks_view
			SET wake_status = ?,
			    wake_run_ref = CASE WHEN ? != '' THEN ? ELSE wake_run_ref END,
			    state = CASE WHEN ? AND state = ? THEN ? ELSE state END,
			    updated_seq = ?
			WHERE task_id = ? AND workspace_id = ?`,
			wakeStatus, p.RunRef, p.RunRef, p.Accepted, core.TaskStateQueued, core.TaskStateRunning,
			env.Seq, env.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventWakeupFallbackToHuman:
		var p core.WakeupFallbackPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE tasks_view
			SET wake_status = 'fallback', wake_summary = ?, updated_seq = ?
			WHERE task_id = ? AND workspace_id = ?`,
			p.Reason, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventWakeupCompleted:
		var p core.WakeupCompletedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE tasks_view
			SET wake_status = 'completed', wake_run_ref = ?, wake_duration_ms = ?, wake_summary = ?, updated_seq = ?
			WHERE task_id = ? AND workspace_id = ?`,
			p.RunRef, p.DurationMs, p.OutputSummary, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventWakeupFailed:
		var p core.WakeupFailedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		wakeStatus := "failed"
		if p.Reason == "timeout" {
			wakeStatus = "timed_out"
		}
		summary := p.OutputSummary
		if summary == "" {
			summary = p.Reason
		} else if p.Reason != "" && !strings.Contains(summary, p.Reason) {
			summary = p.Reason + ": " + summary
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE tasks_view
			SET wake_status = ?, wake_run_ref = ?, wake_duration_ms = ?, wake_summary = ?, updated_seq = ?
			WHERE task_id = ? AND workspace_id = ?`,
			wakeStatus, p.RunRef, p.DurationMs, summary, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventVerificationStarted:
		var p core.VerificationStartedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE tasks_view SET state = ?, updated_seq = ? WHERE task_id = ? AND workspace_id = ?`,
			core.TaskStateVerifying, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventVerificationPassed:
		var p core.VerificationPassedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE tasks_view SET state = ?, updated_seq = ? WHERE task_id = ? AND workspace_id = ?`,
			core.TaskStateCompleted, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventVerificationFailed:
		var p core.VerificationFailedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		nextState := core.TaskStateFailed
		if p.RetryEligible {
			nextState = core.TaskStateQueued
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE tasks_view SET state = ?, updated_seq = ? WHERE task_id = ? AND workspace_id = ?`,
			nextState, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventTaskSpendRecorded:
		var p core.TaskSpendPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE tasks_view SET cost_usd = ?, updated_seq = ? WHERE task_id = ? AND workspace_id = ?`,
			p.TotalCostUSD, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventGateTriggered:
		var p core.GateTriggeredPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO gates_view (gate_id, workspace_id, task_id, reason, severity, status, context_summary, created_seq)
			VALUES (?, ?, ?, ?, ?, 'open', ?, ?)`,
			p.GateID, env.WorkspaceID, p.TaskID, p.Reason, p.Severity, p.ContextSummary, env.Seq,
		); err != nil {
			return err
		}
		if p.TaskID != "" {
			_, err := tx.ExecContext(ctx, `
				UPDATE tasks_view SET state = ?, updated_seq = ? WHERE task_id = ? AND workspace_id = ?`,
				core.TaskStateInputRequired, env.Seq, p.TaskID, env.WorkspaceID,
			)
			return err
		}
		return nil

	case core.EventGateResolved:
		var p core.GateResolvedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		resJSON, _ := json.Marshal(p)
		if _, err := tx.ExecContext(ctx, `
			UPDATE gates_view SET status = 'resolved', resolution_json = ?, resolved_seq = ?
			WHERE gate_id = ? AND workspace_id = ?`,
			string(resJSON), env.Seq, p.GateID, env.WorkspaceID,
		); err != nil {
			return err
		}
		if p.TaskID != "" {
			nextState := core.TaskStateQueued
			switch p.Decision {
			case "abort":
				nextState = core.TaskStateCancelled
			case "reject":
				nextState = core.TaskStateFailed
			case "approve", "edit_and_resume":
				nextState = core.TaskStateQueued
			}
			_, err := tx.ExecContext(ctx, `
				UPDATE tasks_view SET state = ?, updated_seq = ? WHERE task_id = ? AND workspace_id = ?`,
				nextState, env.Seq, p.TaskID, env.WorkspaceID,
			)
			return err
		}
		return nil

	case core.EventDecisionPinned:
		var p core.DecisionPinnedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO decisions_view (decision_id, workspace_id, scope, statement, rationale, supersedes_id, created_seq)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(decision_id) DO UPDATE SET
				scope = excluded.scope,
				statement = excluded.statement,
				rationale = excluded.rationale,
				supersedes_id = excluded.supersedes_id,
				created_seq = excluded.created_seq`,
			p.DecisionID, env.WorkspaceID, p.Scope, p.Statement, nullStr(p.Rationale), nullStr(p.SupersedesID), env.Seq,
		)
		return err

	case core.EventDecisionUnpinned:
		var p core.DecisionUnpinnedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM decisions_view WHERE decision_id = ? AND workspace_id = ?`, p.DecisionID, env.WorkspaceID)
		return err

	case core.EventMessagePosted:
		var p core.MessagePostedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		mentionsJSON, _ := json.Marshal(p.Mentions)
		refsJSON, _ := json.Marshal(p.ArtifactRefs)
		_, err := tx.ExecContext(ctx, `
			INSERT INTO messages_view (message_id, workspace_id, thread_id, task_id, author_id, body, lane, mentions_json, artifact_refs_json, tainted, created_seq)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.MessageID, env.WorkspaceID, p.ThreadID, nullStr(p.TaskID), env.Actor.ID, p.Body, p.Lane,
			string(mentionsJSON), string(refsJSON), boolToInt(env.Taint.Tainted), env.Seq,
		)
		return err
	}
	return nil
}

// CreateTaskParams holds inputs for CreateTask.
type CreateTaskParams struct {
	WorkspaceID    string
	TaskID         string
	Title          string
	Contract       core.HandoffContract
	Actor          core.Actor
	IdempotencyKey string
}

// CreateTask emits task.created and initializes tasks_view.
func (s *Store) CreateTask(ctx context.Context, p CreateTaskParams) (core.EventEnvelope, string, error) {
	if p.WorkspaceID == "" {
		p.WorkspaceID = "default"
	}
	if p.TaskID == "" {
		p.TaskID = core.NewID("task")
	}
	if p.Contract.Budget.MaxHops <= 0 {
		p.Contract.Budget.MaxHops = core.DefaultMaxHops
	}
	if p.Contract.Budget.MaxTurns <= 0 {
		p.Contract.Budget.MaxTurns = core.DefaultMaxTurns
	}
	if p.Actor.TrustTier == "" {
		p.Actor.TrustTier = core.TrustT1Sandboxed
	}
	if p.Actor.Kind == "" {
		p.Actor.Kind = core.ActorAgent
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return core.EventEnvelope{}, "", err
	}
	defer func() { _ = tx.Rollback() }()

	// Propagate taint from any referenced input artifacts.
	upstream := make([]core.Taint, 0, len(p.Contract.Inputs))
	for _, ref := range p.Contract.Inputs {
		t, err := loadArtifactTaintTx(ctx, tx, p.WorkspaceID, ref.ArtifactID)
		if err == nil {
			upstream = append(upstream, t)
		}
	}
	eventID := core.NewEventID()
	taint := core.PropagateTaint(p.Actor.TrustTier, upstream, eventID)

	payload, _ := json.Marshal(core.TaskCreatedPayload{
		TaskID:   p.TaskID,
		Title:    p.Title,
		Contract: p.Contract,
	})
	env, err := s.appendTx(ctx, tx, core.EventEnvelope{
		EventID:        eventID,
		WorkspaceID:    p.WorkspaceID,
		TaskID:         p.TaskID,
		Actor:          p.Actor,
		Taint:          taint,
		IdempotencyKey: p.IdempotencyKey,
		Type:           core.EventTaskCreated,
		Payload:        payload,
	})
	if err != nil {
		return core.EventEnvelope{}, "", err
	}
	if err := tx.Commit(); err != nil {
		return core.EventEnvelope{}, "", err
	}
	s.fireAfterAppend(ctx, env)
	return env, p.TaskID, nil
}

// ClaimTask atomically claims a queued task, acquires a lease on task://<taskID>, and emits task.started.
func (s *Store) ClaimTask(ctx context.Context, workspaceID, taskID, agentID string, tier core.TrustTier, ttlMs int64, worktreePath, idempotencyKey string) (core.LeaseAcquiredPayload, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	if ttlMs <= 0 {
		ttlMs = 120_000
	}
	if tier == "" {
		tier = core.TrustT1Sandboxed
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return core.LeaseAcquiredPayload{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if err := reapExpiredLeasesTx(ctx, tx, workspaceID); err != nil {
		return core.LeaseAcquiredPayload{}, err
	}

	var state string
	if err := tx.QueryRowContext(ctx, `SELECT state FROM tasks_view WHERE task_id = ? AND workspace_id = ?`, taskID, workspaceID).Scan(&state); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return core.LeaseAcquiredPayload{}, fmt.Errorf("task %q not found", taskID)
		}
		return core.LeaseAcquiredPayload{}, err
	}
	if state != core.TaskStateQueued && state != core.TaskStateLeased {
		return core.LeaseAcquiredPayload{}, fmt.Errorf("task %q cannot be claimed from state %q", taskID, state)
	}

	lease, err := acquireLeaseTx(ctx, tx, s.clock, workspaceID, "task://"+taskID, agentID, taskID, tier, ttlMs, idempotencyKey)
	if err != nil {
		return core.LeaseAcquiredPayload{}, err
	}

	startPayload, _ := json.Marshal(core.TaskStartedPayload{
		TaskID:       taskID,
		AgentID:      agentID,
		WorktreePath: worktreePath,
		Attempt:      1,
	})
	startIdem := ""
	if idempotencyKey != "" {
		startIdem = idempotencyKey + ":start"
	}
	startEnv, err := s.appendTx(ctx, tx, core.EventEnvelope{
		WorkspaceID:    workspaceID,
		TaskID:         taskID,
		Actor:          core.Actor{Kind: core.ActorAgent, ID: agentID, TrustTier: tier},
		IdempotencyKey: startIdem,
		Type:           core.EventTaskStarted,
		Payload:        startPayload,
	})
	if err != nil {
		return core.LeaseAcquiredPayload{}, err
	}

	if err := tx.Commit(); err != nil {
		return core.LeaseAcquiredPayload{}, err
	}
	s.fireAfterAppend(ctx, startEnv)
	return lease, nil
}

// AcquireLease acquires a TTL-based advisory lease with a monotonic fencing token.
func (s *Store) AcquireLease(ctx context.Context, workspaceID, resourceURI, holderID, taskID string, tier core.TrustTier, ttlMs int64, idempotencyKey string) (core.LeaseAcquiredPayload, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	if ttlMs <= 0 {
		ttlMs = 120_000
	}
	if tier == "" {
		tier = core.TrustT1Sandboxed
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return core.LeaseAcquiredPayload{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if err := reapExpiredLeasesTx(ctx, tx, workspaceID); err != nil {
		return core.LeaseAcquiredPayload{}, err
	}
	lease, err := acquireLeaseTx(ctx, tx, s.clock, workspaceID, resourceURI, holderID, taskID, tier, ttlMs, idempotencyKey)
	if err != nil {
		return core.LeaseAcquiredPayload{}, err
	}
	if err := tx.Commit(); err != nil {
		return core.LeaseAcquiredPayload{}, err
	}
	return lease, nil
}

func acquireLeaseTx(ctx context.Context, tx *sql.Tx, clock *core.Clock, workspaceID, resourceURI, holderID, taskID string, tier core.TrustTier, ttlMs int64, idempotencyKey string) (core.LeaseAcquiredPayload, error) {
	var curHolder, curExpires string
	var curToken int64
	err := tx.QueryRowContext(ctx, `
		SELECT holder_id, fencing_token, expires_at FROM leases_view
		WHERE workspace_id = ? AND resource_uri = ?`, workspaceID, resourceURI,
	).Scan(&curHolder, &curToken, &curExpires)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return core.LeaseAcquiredPayload{}, err
	}
	if err == nil && curHolder != holderID {
		return core.LeaseAcquiredPayload{}, fmt.Errorf("resource %q is currently leased by %q until %s (fence %d)", resourceURI, curHolder, curExpires, curToken)
	}

	// Monotonic fencing token strictly increases per resource URI across expirations.
	var lastToken int64
	err = tx.QueryRowContext(ctx, `SELECT last_token FROM lease_fences WHERE workspace_id = ? AND resource_uri = ?`, workspaceID, resourceURI).Scan(&lastToken)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return core.LeaseAcquiredPayload{}, err
	}
	nextToken := lastToken + 1
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO lease_fences (workspace_id, resource_uri, last_token) VALUES (?, ?, ?)
		ON CONFLICT(workspace_id, resource_uri) DO UPDATE SET last_token = excluded.last_token`,
		workspaceID, resourceURI, nextToken,
	); err != nil {
		return core.LeaseAcquiredPayload{}, err
	}

	lease := core.LeaseAcquiredPayload{
		LeaseID:      core.NewID("lease"),
		ResourceURI:  resourceURI,
		HolderID:     holderID,
		TaskID:       taskID,
		FencingToken: nextToken,
		TTLMs:        ttlMs,
		ExpiresAt:    time.Now().UTC().Add(time.Duration(ttlMs) * time.Millisecond).Format(time.RFC3339Nano),
	}
	payload, _ := json.Marshal(lease)
	env := core.EventEnvelope{
		EventID:        core.NewEventID(),
		WorkspaceID:    workspaceID,
		TaskID:         taskID,
		HLC:            clock.Next(),
		TS:             time.Now().UTC().Format(time.RFC3339Nano),
		Actor:          core.Actor{Kind: core.ActorAgent, ID: holderID, TrustTier: tier},
		IdempotencyKey: idempotencyKey,
		Type:           core.EventLeaseAcquired,
		Payload:        payload,
	}
	if _, err := (&Store{clock: clock}).appendTx(ctx, tx, env); err != nil {
		return core.LeaseAcquiredPayload{}, err
	}
	return lease, nil
}

// ReleaseLease releases an active lease owned by holderID.
func (s *Store) ReleaseLease(ctx context.Context, workspaceID, resourceURI, holderID, reason, idempotencyKey string) error {
	if workspaceID == "" {
		workspaceID = "default"
	}
	if reason == "" {
		reason = "done"
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var leaseID, curHolder, taskID string
	err = tx.QueryRowContext(ctx, `
		SELECT lease_id, holder_id, task_id FROM leases_view
		WHERE workspace_id = ? AND resource_uri = ?`, workspaceID, resourceURI,
	).Scan(&leaseID, &curHolder, &taskID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("no active lease for %q", resourceURI)
		}
		return err
	}
	if curHolder != holderID {
		return fmt.Errorf("lease on %q is owned by %q, not %q", resourceURI, curHolder, holderID)
	}

	payload, _ := json.Marshal(core.LeaseReleasedPayload{
		LeaseID:     leaseID,
		ResourceURI: resourceURI,
		HolderID:    holderID,
		Reason:      reason,
	})
	relEnv, err := s.appendTx(ctx, tx, core.EventEnvelope{
		WorkspaceID:    workspaceID,
		TaskID:         taskID,
		Actor:          core.Actor{Kind: core.ActorAgent, ID: holderID, TrustTier: core.TrustT1Sandboxed},
		IdempotencyKey: idempotencyKey,
		Type:           core.EventLeaseReleased,
		Payload:        payload,
	})
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.fireAfterAppend(ctx, relEnv)
	return nil
}

// PatchArtifactParams holds inputs for creating or patching a versioned artifact.
type PatchArtifactParams struct {
	WorkspaceID    string
	TaskID         string
	ArtifactID     string
	Kind           string
	Title          string
	MimeType       string
	BaseVersion    int
	PatchFormat    string
	Content        string
	Actor          core.Actor
	IdempotencyKey string
}

// ArtifactResult is returned by PatchArtifact and ReadArtifact.
type ArtifactResult struct {
	ArtifactID   string   `json:"artifact_id"`
	Kind         string   `json:"kind"`
	Title        string   `json:"title"`
	Version      int      `json:"version"`
	MimeType     string   `json:"mime_type"`
	PatchFormat  string   `json:"patch_format"`
	Content      string   `json:"content"`
	SHA256       string   `json:"sha256"`
	Tainted      bool     `json:"tainted"`
	TaintSources []string `json:"taint_sources"`
}

// PatchArtifact creates v1 (artifact.created) if artifact does not exist,
// or appends vN+1 (artifact.patched) with optimistic concurrency checking base_version.
func (s *Store) PatchArtifact(ctx context.Context, p PatchArtifactParams) (ArtifactResult, error) {
	if p.WorkspaceID == "" {
		p.WorkspaceID = "default"
	}
	if p.ArtifactID == "" {
		p.ArtifactID = core.NewID("art")
	}
	if p.Kind == "" {
		p.Kind = "doc"
	}
	if p.Title == "" {
		p.Title = p.ArtifactID
	}
	if p.MimeType == "" {
		p.MimeType = "text/markdown"
	}
	if p.PatchFormat == "" {
		p.PatchFormat = "replace"
	}
	if p.Actor.Kind == "" {
		p.Actor.Kind = core.ActorAgent
	}
	if p.Actor.TrustTier == "" {
		p.Actor.TrustTier = core.TrustT1Sandboxed
	}

	hash := sha256Hex(p.Content)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ArtifactResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var latestVer int
	var kind, title, mime string
	err = tx.QueryRowContext(ctx, `
		SELECT latest_version, kind, title, mime_type FROM artifacts_view
		WHERE artifact_id = ? AND workspace_id = ?`, p.ArtifactID, p.WorkspaceID,
	).Scan(&latestVer, &kind, &title, &mime)

	eventID := core.NewEventID()
	if errors.Is(err, sql.ErrNoRows) {
		taint := core.PropagateTaint(p.Actor.TrustTier, nil, eventID)
		payload, _ := json.Marshal(core.ArtifactCreatedPayload{
			ArtifactID: p.ArtifactID,
			Kind:       p.Kind,
			Title:      p.Title,
			Version:    1,
			MimeType:   p.MimeType,
			Content:    p.Content,
			SHA256:     hash,
		})
		createdEnv, err := s.appendTx(ctx, tx, core.EventEnvelope{
			EventID:        eventID,
			WorkspaceID:    p.WorkspaceID,
			TaskID:         p.TaskID,
			Actor:          p.Actor,
			Taint:          taint,
			IdempotencyKey: p.IdempotencyKey,
			Type:           core.EventArtifactCreated,
			Payload:        payload,
		})
		if err != nil {
			return ArtifactResult{}, err
		}
		if p.TaskID != "" && taint.Tainted {
			if err := mergeTaskTaintTx(ctx, tx, p.WorkspaceID, p.TaskID, taint); err != nil {
				return ArtifactResult{}, err
			}
		}
		if err := tx.Commit(); err != nil {
			return ArtifactResult{}, err
		}
		s.fireAfterAppend(ctx, createdEnv)
		return ArtifactResult{
			ArtifactID:   p.ArtifactID,
			Kind:         p.Kind,
			Title:        p.Title,
			Version:      1,
			MimeType:     p.MimeType,
			PatchFormat:  "replace",
			Content:      p.Content,
			SHA256:       hash,
			Tainted:      taint.Tainted,
			TaintSources: taint.Sources,
		}, nil
	}
	if err != nil {
		return ArtifactResult{}, err
	}

	if p.BaseVersion != latestVer {
		return ArtifactResult{}, fmt.Errorf("version conflict on %q: expected base_version=%d, got %d", p.ArtifactID, latestVer, p.BaseVersion)
	}

	prevTaint, err := loadArtifactTaintTx(ctx, tx, p.WorkspaceID, p.ArtifactID)
	if err != nil {
		return ArtifactResult{}, err
	}
	taint := core.PropagateTaint(p.Actor.TrustTier, []core.Taint{prevTaint}, eventID)
	newVer := latestVer + 1
	payload, _ := json.Marshal(core.ArtifactPatchedPayload{
		ArtifactID:  p.ArtifactID,
		BaseVersion: p.BaseVersion,
		NewVersion:  newVer,
		PatchFormat: p.PatchFormat,
		Patch:       p.Content,
		SHA256:      hash,
	})
	patchedEnv, err := s.appendTx(ctx, tx, core.EventEnvelope{
		EventID:        eventID,
		WorkspaceID:    p.WorkspaceID,
		TaskID:         p.TaskID,
		Actor:          p.Actor,
		Taint:          taint,
		IdempotencyKey: p.IdempotencyKey,
		Type:           core.EventArtifactPatched,
		Payload:        payload,
	})
	if err != nil {
		return ArtifactResult{}, err
	}
	if p.TaskID != "" && taint.Tainted {
		if err := mergeTaskTaintTx(ctx, tx, p.WorkspaceID, p.TaskID, taint); err != nil {
			return ArtifactResult{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return ArtifactResult{}, err
	}
	s.fireAfterAppend(ctx, patchedEnv)
	return ArtifactResult{
		ArtifactID:   p.ArtifactID,
		Kind:         kind,
		Title:        title,
		Version:      newVer,
		MimeType:     mime,
		PatchFormat:  p.PatchFormat,
		Content:      p.Content,
		SHA256:       hash,
		Tainted:      taint.Tainted,
		TaintSources: taint.Sources,
	}, nil
}

// ReadArtifact returns the specified version (or latest when version == 0).
func (s *Store) ReadArtifact(ctx context.Context, workspaceID, artifactID string, version int) (ArtifactResult, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	var res ArtifactResult
	var latestVer int
	err := s.db.QueryRowContext(ctx, `
		SELECT artifact_id, kind, title, latest_version, mime_type
		FROM artifacts_view WHERE artifact_id = ? AND workspace_id = ?`,
		artifactID, workspaceID,
	).Scan(&res.ArtifactID, &res.Kind, &res.Title, &latestVer, &res.MimeType)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ArtifactResult{}, fmt.Errorf("artifact %q not found", artifactID)
		}
		return ArtifactResult{}, err
	}
	if version <= 0 {
		version = latestVer
	}
	var taintedInt int
	var sourcesJSON string
	err = s.db.QueryRowContext(ctx, `
		SELECT version, patch_format, content_or_patch, sha256, tainted, taint_sources
		FROM artifact_versions WHERE artifact_id = ? AND version = ?`,
		artifactID, version,
	).Scan(&res.Version, &res.PatchFormat, &res.Content, &res.SHA256, &taintedInt, &sourcesJSON)
	if err != nil {
		return ArtifactResult{}, fmt.Errorf("artifact %q version %d not found", artifactID, version)
	}
	res.Tainted = taintedInt == 1
	_ = json.Unmarshal([]byte(sourcesJSON), &res.TaintSources)
	return res, nil
}

// HandoffParams holds inputs for RequestHandoff.
type HandoffParams struct {
	WorkspaceID     string
	TaskID          string
	FromAgent       string
	ToAgent         string
	ActorTier       core.TrustTier
	TargetTrustTier core.TrustTier
	Reason          string
	ArtifactRefs    []core.ArtifactRef
	IdempotencyKey  string
}

// HandoffResult reports whether the handoff proceeded or paused at a Human Gate.
type HandoffResult struct {
	Allowed    bool   `json:"allowed"`
	GateID     string `json:"gate_id,omitempty"`
	GateReason string `json:"gate_reason,omitempty"`
	Summary    string `json:"summary,omitempty"`
	HopCount   int    `json:"hop_count"`
}

// RequestHandoff evaluates circuit breakers (hop limit, turn limit, ping-pong deadlock)
// and taint boundaries before delegating a task.
func (s *Store) RequestHandoff(ctx context.Context, p HandoffParams) (HandoffResult, error) {
	if p.WorkspaceID == "" {
		p.WorkspaceID = "default"
	}
	if p.ActorTier == "" {
		p.ActorTier = core.TrustT1Sandboxed
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return HandoffResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var hopCount, turnCount, taskTaintedInt int
	var contractJSON, taskSourcesJSON string
	err = tx.QueryRowContext(ctx, `
		SELECT hop_count, turn_count, contract_json, tainted, taint_sources
		FROM tasks_view WHERE task_id = ? AND workspace_id = ?`,
		p.TaskID, p.WorkspaceID,
	).Scan(&hopCount, &turnCount, &contractJSON, &taskTaintedInt, &taskSourcesJSON)
	if err != nil {
		return HandoffResult{}, fmt.Errorf("task %q not found: %w", p.TaskID, err)
	}

	var contract core.HandoffContract
	_ = json.Unmarshal([]byte(contractJSON), &contract)
	var taskSources []string
	_ = json.Unmarshal([]byte(taskSourcesJSON), &taskSources)

	upstream := []core.Taint{{Tainted: taskTaintedInt == 1, Sources: taskSources}}
	for _, ref := range p.ArtifactRefs {
		if t, err := loadArtifactTaintTx(ctx, tx, p.WorkspaceID, ref.ArtifactID); err == nil {
			upstream = append(upstream, t)
		}
	}

	eventID := core.NewEventID()
	effectiveTaint := core.PropagateTaint(p.ActorTier, upstream, eventID)
	nextHop := hopCount + 1

	// Count existing bounces between this unordered agent pair on this task.
	pairBounces, err := countPairBouncesTx(ctx, tx, p.WorkspaceID, p.TaskID, p.FromAgent, p.ToAgent)
	if err != nil {
		return HandoffResult{}, err
	}

	decision := core.EvaluateHandoff(nextHop, contract.Budget.MaxHops, turnCount, contract.Budget.MaxTurns, pairBounces+1)
	if blocked, reason := core.CheckTaintBoundary(p.TargetTrustTier, effectiveTaint); blocked && decision.Allowed {
		decision = core.HandoffDecision{
			Allowed:    false,
			GateReason: reason,
			Summary:    fmt.Sprintf("handoff to %s (%s) consumes tainted context from %v", p.ToAgent, p.TargetTrustTier, effectiveTaint.Sources),
		}
	}

	if !decision.Allowed {
		gateID := core.NewID("gate")
		gatePayload, _ := json.Marshal(core.GateTriggeredPayload{
			GateID:         gateID,
			TaskID:         p.TaskID,
			Reason:         decision.GateReason,
			Severity:       "warning",
			ContextSummary: decision.Summary,
			Options:        []string{"approve", "reject", "edit_and_resume", "abort"},
			BlockingAction: fmt.Sprintf("handoff %s -> %s", p.FromAgent, p.ToAgent),
		})
		gateEnv, err := s.appendTx(ctx, tx, core.EventEnvelope{
			EventID:        eventID,
			WorkspaceID:    p.WorkspaceID,
			TaskID:         p.TaskID,
			Actor:          core.Actor{Kind: core.ActorSystem, ID: "system:policy", TrustTier: core.TrustT1Sandboxed},
			Taint:          effectiveTaint,
			IdempotencyKey: p.IdempotencyKey,
			Type:           core.EventGateTriggered,
			Payload:        gatePayload,
		})
		if err != nil {
			return HandoffResult{}, err
		}
		if err := tx.Commit(); err != nil {
			return HandoffResult{}, err
		}
		s.fireAfterAppend(ctx, gateEnv)
		return HandoffResult{
			Allowed:    false,
			GateID:     gateID,
			GateReason: decision.GateReason,
			Summary:    decision.Summary,
			HopCount:   hopCount,
		}, nil
	}

	handoffPayload, _ := json.Marshal(core.TaskHandoffRequestedPayload{
		TaskID:          p.TaskID,
		FromAgent:       p.FromAgent,
		ToAgent:         p.ToAgent,
		TargetTrustTier: p.TargetTrustTier,
		Reason:          p.Reason,
		ArtifactRefs:    p.ArtifactRefs,
		HopCount:        nextHop,
	})
	hoEnv, err := s.appendTx(ctx, tx, core.EventEnvelope{
		EventID:        eventID,
		WorkspaceID:    p.WorkspaceID,
		TaskID:         p.TaskID,
		Actor:          core.Actor{Kind: core.ActorAgent, ID: p.FromAgent, TrustTier: p.ActorTier},
		Taint:          effectiveTaint,
		IdempotencyKey: p.IdempotencyKey,
		Type:           core.EventTaskHandoffRequested,
		Payload:        handoffPayload,
	})
	if err != nil {
		return HandoffResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return HandoffResult{}, err
	}
	s.fireAfterAppend(ctx, hoEnv)
	return HandoffResult{
		Allowed:  true,
		HopCount: nextHop,
	}, nil
}

// EscalateGateParams holds inputs for EscalateGate.
type EscalateGateParams struct {
	WorkspaceID    string
	TaskID         string
	AgentID        string
	Reason         string
	Severity       string
	Summary        string
	Options        []string
	IdempotencyKey string
}

// EscalateGate emits gate.triggered and pauses the task in input_required.
func (s *Store) EscalateGate(ctx context.Context, p EscalateGateParams) (string, error) {
	if p.WorkspaceID == "" {
		p.WorkspaceID = "default"
	}
	if p.Reason == "" {
		p.Reason = core.GateReasonAgentRequested
	}
	if p.Severity == "" {
		p.Severity = "warning"
	}
	if len(p.Options) == 0 {
		p.Options = []string{"approve", "reject", "edit_and_resume"}
	}
	gateID := core.NewID("gate")
	payload, _ := json.Marshal(core.GateTriggeredPayload{
		GateID:         gateID,
		TaskID:         p.TaskID,
		Reason:         p.Reason,
		Severity:       p.Severity,
		ContextSummary: p.Summary,
		Options:        p.Options,
	})
	_, err := s.Append(ctx, core.EventEnvelope{
		WorkspaceID:    p.WorkspaceID,
		TaskID:         p.TaskID,
		Actor:          core.Actor{Kind: core.ActorAgent, ID: p.AgentID, TrustTier: core.TrustT1Sandboxed},
		IdempotencyKey: p.IdempotencyKey,
		Type:           core.EventGateTriggered,
		Payload:        payload,
	})
	return gateID, err
}

// ThreadPostParams holds inputs for PostThread.
type ThreadPostParams struct {
	WorkspaceID    string
	ThreadID       string
	TaskID         string
	AuthorID       string
	TrustTier      core.TrustTier
	Body           string
	Lane           string
	Mentions       []string
	ArtifactRefs   []core.ArtifactRef
	PinDecision    bool
	DecisionScope  string
	Rationale      string
	IdempotencyKey string
}

// PostThread appends message.posted (and optionally decision.pinned).
func (s *Store) PostThread(ctx context.Context, p ThreadPostParams) (string, error) {
	if p.WorkspaceID == "" {
		p.WorkspaceID = "default"
	}
	if p.ThreadID == "" {
		p.ThreadID = "thread_general"
	}
	if p.TrustTier == "" {
		p.TrustTier = core.TrustT1Sandboxed
	}
	msgID := core.NewID("msg")
	eventID := core.NewEventID()
	taint := core.PropagateTaint(p.TrustTier, nil, eventID)

	payload, _ := json.Marshal(core.MessagePostedPayload{
		MessageID:    msgID,
		ThreadID:     p.ThreadID,
		TaskID:       p.TaskID,
		Body:         p.Body,
		Lane:         strings.TrimSpace(p.Lane),
		Mentions:     p.Mentions,
		ArtifactRefs: p.ArtifactRefs,
	})
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	msgEnv, err := s.appendTx(ctx, tx, core.EventEnvelope{
		EventID:        eventID,
		WorkspaceID:    p.WorkspaceID,
		ThreadID:       p.ThreadID,
		TaskID:         p.TaskID,
		Actor:          core.Actor{Kind: core.ActorAgent, ID: p.AuthorID, TrustTier: p.TrustTier},
		Taint:          taint,
		IdempotencyKey: p.IdempotencyKey,
		Type:           core.EventMessagePosted,
		Payload:        payload,
	})
	if err != nil {
		return "", err
	}

	if p.PinDecision {
		scope := p.DecisionScope
		if scope == "" {
			if p.TaskID != "" {
				scope = "task"
			} else {
				scope = "workspace"
			}
		}
		decIdem := ""
		if p.IdempotencyKey != "" {
			decIdem = p.IdempotencyKey + ":decision"
		}
		dp, _ := json.Marshal(core.DecisionPinnedPayload{
			DecisionID: core.NewID("dec"),
			Scope:      scope,
			Statement:  p.Body,
			Rationale:  p.Rationale,
		})
		decEnv, err := s.appendTx(ctx, tx, core.EventEnvelope{
			WorkspaceID:    p.WorkspaceID,
			ThreadID:       p.ThreadID,
			TaskID:         p.TaskID,
			Actor:          core.Actor{Kind: core.ActorAgent, ID: p.AuthorID, TrustTier: p.TrustTier},
			Taint:          taint,
			IdempotencyKey: decIdem,
			Type:           core.EventDecisionPinned,
			Payload:        dp,
		})
		if err != nil {
			return "", err
		}
		if err := tx.Commit(); err != nil {
			return "", err
		}
		s.fireAfterAppend(ctx, msgEnv, decEnv)
		return msgID, nil
	}

	if err := tx.Commit(); err != nil {
		return "", err
	}
	s.fireAfterAppend(ctx, msgEnv)
	return msgID, nil
}

// BuildBrief compiles a compact Scoped Brief from the agent's unread cursor delta.
func (s *Store) BuildBrief(ctx context.Context, workspaceID, agentID, taskID string, advanceCursor bool) (string, int64, int64, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	if agentID == "" {
		agentID = "unknown"
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	if err := reapExpiredLeasesTx(ctx, tx, workspaceID); err != nil {
		return "", 0, 0, err
	}

	var lastSeq int64
	err = tx.QueryRowContext(ctx, `SELECT last_seen_seq FROM agent_cursors WHERE workspace_id = ? AND agent_id = ?`, workspaceID, agentID).Scan(&lastSeq)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", 0, 0, err
	}

	unread, err := loadUnreadEventsTx(ctx, tx, workspaceID, taskID, lastSeq, 100)
	if err != nil {
		return "", 0, 0, err
	}

	cursorTo := lastSeq
	for _, e := range unread {
		if e.Seq > cursorTo {
			cursorTo = e.Seq
		}
	}

	var task *core.TaskSummary
	if taskID != "" {
		if ts, err := loadTaskSummaryTx(ctx, tx, workspaceID, taskID); err == nil {
			task = ts
		}
	}

	decisions, _ := loadDecisionsTx(ctx, tx, workspaceID, 10)
	artifacts, _ := loadArtifactsTx(ctx, tx, workspaceID, 20)
	leases, _ := loadActiveLeasesTx(ctx, tx, workspaceID)
	gates, _ := loadOpenGatesTx(ctx, tx, workspaceID)

	brief := core.CompileBrief(core.BriefInput{
		WorkspaceID:     workspaceID,
		AgentID:         agentID,
		CursorFromSeq:   lastSeq,
		CursorToSeq:     cursorTo,
		Task:            task,
		PinnedDecisions: decisions,
		Artifacts:       artifacts,
		ActiveLeases:    leases,
		OpenGates:       gates,
		UnreadEvents:    unread,
	})

	if advanceCursor && cursorTo > lastSeq {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO agent_cursors (workspace_id, agent_id, last_seen_seq, updated_at)
			VALUES (?, ?, ?, ?)
			ON CONFLICT(workspace_id, agent_id) DO UPDATE SET
				last_seen_seq = excluded.last_seen_seq,
				updated_at = excluded.updated_at`,
			workspaceID, agentID, cursorTo, time.Now().UTC().Format(time.RFC3339Nano),
		); err != nil {
			return "", 0, 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return "", 0, 0, err
	}
	return brief, lastSeq, cursorTo, nil
}

// WorkspaceStats summarizes current blackboard state for healthz and relayd status.
type WorkspaceStats struct {
	WorkspaceID   string         `json:"workspace_id"`
	EventCount    int64          `json:"event_count"`
	ArtifactCount int64          `json:"artifact_count"`
	ActiveLeases  int64          `json:"active_leases"`
	OpenGates     int64          `json:"open_gates"`
	TasksByState  map[string]int `json:"tasks_by_state"`
}

// WorkspaceStats returns live aggregate counts for workspaceID.
func (s *Store) WorkspaceStats(ctx context.Context, workspaceID string) (WorkspaceStats, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	stats := WorkspaceStats{
		WorkspaceID:  workspaceID,
		TasksByState: map[string]int{},
	}
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE workspace_id = ?`, workspaceID).Scan(&stats.EventCount)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM artifacts_view WHERE workspace_id = ?`, workspaceID).Scan(&stats.ArtifactCount)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM leases_view WHERE workspace_id = ?`, workspaceID).Scan(&stats.ActiveLeases)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM gates_view WHERE workspace_id = ? AND status = 'open'`, workspaceID).Scan(&stats.OpenGates)

	rows, err := s.db.QueryContext(ctx, `SELECT state, COUNT(*) FROM tasks_view WHERE workspace_id = ? GROUP BY state`, workspaceID)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var state string
			var cnt int
			if err := rows.Scan(&state, &cnt); err == nil {
				stats.TasksByState[state] = cnt
			}
		}
	}
	return stats, nil
}

// --- helpers ---

func reapExpiredLeasesTx(ctx context.Context, tx *sql.Tx, workspaceID string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := tx.ExecContext(ctx, `DELETE FROM leases_view WHERE workspace_id = ? AND expires_at <= ?`, workspaceID, now)
	return err
}

func getEventByIdempotencyTx(ctx context.Context, tx *sql.Tx, workspaceID, key string) (core.EventEnvelope, bool, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT event_id, seq, workspace_id, COALESCE(thread_id,''), COALESCE(task_id,''), trace_id,
		       COALESCE(causation_id,''), COALESCE(correlation_id,''), ts, hlc,
		       actor_kind, actor_id, COALESCE(actor_adapter,''), trust_tier,
		       tainted, taint_sources, idempotency_key, schema_version, type, payload
		FROM events WHERE workspace_id = ? AND idempotency_key = ?`,
		workspaceID, key,
	)
	env, err := scanEvent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return core.EventEnvelope{}, false, nil
	}
	if err != nil {
		return core.EventEnvelope{}, false, err
	}
	return env, true, nil
}

func loadUnreadEventsTx(ctx context.Context, tx *sql.Tx, workspaceID, taskID string, afterSeq int64, limit int) ([]core.EventEnvelope, error) {
	var rows *sql.Rows
	var err error
	if taskID != "" {
		rows, err = tx.QueryContext(ctx, `
			SELECT event_id, seq, workspace_id, COALESCE(thread_id,''), COALESCE(task_id,''), trace_id,
			       COALESCE(causation_id,''), COALESCE(correlation_id,''), ts, hlc,
			       actor_kind, actor_id, COALESCE(actor_adapter,''), trust_tier,
			       tainted, taint_sources, idempotency_key, schema_version, type, payload
			FROM events
			WHERE workspace_id = ? AND seq > ? AND (task_id = ? OR task_id IS NULL)
			ORDER BY seq ASC LIMIT ?`, workspaceID, afterSeq, taskID, limit)
	} else {
		rows, err = tx.QueryContext(ctx, `
			SELECT event_id, seq, workspace_id, COALESCE(thread_id,''), COALESCE(task_id,''), trace_id,
			       COALESCE(causation_id,''), COALESCE(correlation_id,''), ts, hlc,
			       actor_kind, actor_id, COALESCE(actor_adapter,''), trust_tier,
			       tainted, taint_sources, idempotency_key, schema_version, type, payload
			FROM events
			WHERE workspace_id = ? AND seq > ?
			ORDER BY seq ASC LIMIT ?`, workspaceID, afterSeq, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]core.EventEnvelope, 0)
	for rows.Next() {
		env, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, env)
	}
	return out, rows.Err()
}

type scannable interface {
	Scan(dest ...any) error
}

func scanEvent(r scannable) (core.EventEnvelope, error) {
	var env core.EventEnvelope
	var actorKind, trustTier, sourcesJSON, payloadStr string
	var taintedInt int
	err := r.Scan(
		&env.EventID, &env.Seq, &env.WorkspaceID, &env.ThreadID, &env.TaskID, &env.TraceID,
		&env.CausationID, &env.CorrelationID, &env.TS, &env.HLC,
		&actorKind, &env.Actor.ID, &env.Actor.Adapter, &trustTier,
		&taintedInt, &sourcesJSON, &env.IdempotencyKey, &env.SchemaVersion, &env.Type, &payloadStr,
	)
	if err != nil {
		return core.EventEnvelope{}, err
	}
	env.Actor.Kind = core.ActorKind(actorKind)
	env.Actor.TrustTier = core.TrustTier(trustTier)
	env.Taint.Tainted = taintedInt == 1
	_ = json.Unmarshal([]byte(sourcesJSON), &env.Taint.Sources)
	env.Payload = json.RawMessage(payloadStr)
	return env, nil
}

func loadArtifactTaintTx(ctx context.Context, tx *sql.Tx, workspaceID, artifactID string) (core.Taint, error) {
	var taintedInt int
	var sourcesJSON string
	err := tx.QueryRowContext(ctx, `
		SELECT tainted, taint_sources FROM artifacts_view WHERE artifact_id = ? AND workspace_id = ?`,
		artifactID, workspaceID,
	).Scan(&taintedInt, &sourcesJSON)
	if err != nil {
		return core.Taint{}, err
	}
	var sources []string
	_ = json.Unmarshal([]byte(sourcesJSON), &sources)
	return core.Taint{Tainted: taintedInt == 1, Sources: sources}, nil
}

func mergeTaskTaintTx(ctx context.Context, tx *sql.Tx, workspaceID, taskID string, incoming core.Taint) error {
	if !incoming.Tainted {
		return nil
	}
	var existingInt int
	var existingJSON string
	if err := tx.QueryRowContext(ctx, `SELECT tainted, taint_sources FROM tasks_view WHERE task_id = ? AND workspace_id = ?`, taskID, workspaceID).Scan(&existingInt, &existingJSON); err != nil {
		return nil
	}
	var existingSources []string
	_ = json.Unmarshal([]byte(existingJSON), &existingSources)
	merged := core.PropagateTaint(core.TrustT1Sandboxed, []core.Taint{{Tainted: existingInt == 1, Sources: existingSources}, incoming}, "")
	mergedJSON, _ := json.Marshal(merged.Sources)
	_, err := tx.ExecContext(ctx, `UPDATE tasks_view SET tainted = ?, taint_sources = ? WHERE task_id = ? AND workspace_id = ?`,
		boolToInt(merged.Tainted), string(mergedJSON), taskID, workspaceID)
	return err
}

func countPairBouncesTx(ctx context.Context, tx *sql.Tx, workspaceID, taskID, a, b string) (int, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT payload FROM events WHERE workspace_id = ? AND task_id = ? AND type = ?`,
		workspaceID, taskID, core.EventTaskHandoffRequested,
	)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			continue
		}
		var p core.TaskHandoffRequestedPayload
		if json.Unmarshal([]byte(raw), &p) == nil {
			if (p.FromAgent == a && p.ToAgent == b) || (p.FromAgent == b && p.ToAgent == a) {
				count++
			}
		}
	}
	return count, rows.Err()
}

func loadTaskSummaryTx(ctx context.Context, tx *sql.Tx, workspaceID, taskID string) (*core.TaskSummary, error) {
	var ts core.TaskSummary
	var assigned sql.NullString
	var depsJSON, contractJSON string
	var taintedInt int
	err := tx.QueryRowContext(ctx, `
		SELECT task_id, title, state, assigned_agent, depends_on_json, hop_count, turn_count, cost_usd, tainted, COALESCE(branch,''),
		       COALESCE(wake_status,''), COALESCE(wake_run_ref,''), COALESCE(wake_duration_ms,0), COALESCE(wake_summary,''), contract_json
		FROM tasks_view WHERE task_id = ? AND workspace_id = ?`,
		taskID, workspaceID,
	).Scan(&ts.TaskID, &ts.Title, &ts.State, &assigned, &depsJSON, &ts.HopCount, &ts.TurnCount, &ts.CostUSD, &taintedInt, &ts.Branch,
		&ts.WakeStatus, &ts.WakeRunRef, &ts.WakeDurationMs, &ts.WakeSummary, &contractJSON)
	if err != nil {
		return nil, err
	}
	ts.AssignedAgent = assigned.String
	ts.Tainted = taintedInt == 1
	_ = json.Unmarshal([]byte(depsJSON), &ts.DependsOn)
	_ = json.Unmarshal([]byte(contractJSON), &ts.Contract)
	return &ts, nil
}

func loadDecisionsTx(ctx context.Context, tx *sql.Tx, workspaceID string, limit int) ([]core.DecisionSummary, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT decision_id, scope, statement FROM decisions_view
		WHERE workspace_id = ? ORDER BY created_seq DESC LIMIT ?`, workspaceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]core.DecisionSummary, 0)
	for rows.Next() {
		var d core.DecisionSummary
		if err := rows.Scan(&d.DecisionID, &d.Scope, &d.Statement); err == nil {
			out = append(out, d)
		}
	}
	return out, rows.Err()
}

func loadArtifactsTx(ctx context.Context, tx *sql.Tx, workspaceID string, limit int) ([]core.ArtifactSummary, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT artifact_id, kind, title, latest_version, tainted FROM artifacts_view
		WHERE workspace_id = ? ORDER BY updated_seq DESC LIMIT ?`, workspaceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]core.ArtifactSummary, 0)
	for rows.Next() {
		var a core.ArtifactSummary
		var t int
		if err := rows.Scan(&a.ArtifactID, &a.Kind, &a.Title, &a.LatestVersion, &t); err == nil {
			a.Tainted = t == 1
			out = append(out, a)
		}
	}
	return out, rows.Err()
}

func loadActiveLeasesTx(ctx context.Context, tx *sql.Tx, workspaceID string) ([]core.LeaseSummary, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT resource_uri, holder_id, task_id, fencing_token, expires_at FROM leases_view
		WHERE workspace_id = ? ORDER BY resource_uri ASC`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]core.LeaseSummary, 0)
	for rows.Next() {
		var l core.LeaseSummary
		if err := rows.Scan(&l.ResourceURI, &l.HolderID, &l.TaskID, &l.FencingToken, &l.ExpiresAt); err == nil {
			out = append(out, l)
		}
	}
	return out, rows.Err()
}

func loadOpenGatesTx(ctx context.Context, tx *sql.Tx, workspaceID string) ([]core.GateSummary, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT gate_id, task_id, reason, severity, context_summary FROM gates_view
		WHERE workspace_id = ? AND status = 'open' ORDER BY created_seq DESC`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]core.GateSummary, 0)
	for rows.Next() {
		var g core.GateSummary
		if err := rows.Scan(&g.GateID, &g.TaskID, &g.Reason, &g.Severity, &g.Summary); err == nil {
			out = append(out, g)
		}
	}
	return out, rows.Err()
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nullStr(s string) sql.NullString {
	if strings.TrimSpace(s) == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

// GetTask loads a single TaskSummary from tasks_view.
func (s *Store) GetTask(ctx context.Context, workspaceID, taskID string) (*core.TaskSummary, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	return loadTaskSummaryTx(ctx, tx, workspaceID, taskID)
}

// ListRunnableTasks returns queued tasks whose depends_on task IDs are all completed.
func (s *Store) ListRunnableTasks(ctx context.Context, workspaceID string) ([]core.TaskSummary, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT task_id, title, state, assigned_agent, hop_count, turn_count, tainted, contract_json, depends_on_json
		FROM tasks_view WHERE workspace_id = ? AND state = ? ORDER BY updated_seq ASC`,
		workspaceID, core.TaskStateQueued,
	)
	if err != nil {
		return nil, err
	}
	type candidate struct {
		summary core.TaskSummary
		deps    []string
	}
	candidates := make([]candidate, 0)
	for rows.Next() {
		var c candidate
		var assigned sql.NullString
		var contractJSON, depsJSON string
		var taintedInt int
		if err := rows.Scan(&c.summary.TaskID, &c.summary.Title, &c.summary.State, &assigned, &c.summary.HopCount, &c.summary.TurnCount, &taintedInt, &contractJSON, &depsJSON); err != nil {
			rows.Close()
			return nil, err
		}
		c.summary.AssignedAgent = assigned.String
		c.summary.Tainted = taintedInt == 1
		_ = json.Unmarshal([]byte(contractJSON), &c.summary.Contract)
		_ = json.Unmarshal([]byte(depsJSON), &c.deps)
		if len(c.deps) == 0 && len(c.summary.Contract.DependsOn) > 0 {
			c.deps = c.summary.Contract.DependsOn
		}
		c.summary.DependsOn = c.deps
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	runnable := make([]core.TaskSummary, 0, len(candidates))
	for _, c := range candidates {
		ready := true
		for _, depID := range c.deps {
			var depState string
			err := s.db.QueryRowContext(ctx, `SELECT state FROM tasks_view WHERE workspace_id = ? AND task_id = ?`, workspaceID, depID).Scan(&depState)
			if err != nil || depState != core.TaskStateCompleted {
				ready = false
				break
			}
		}
		if ready {
			runnable = append(runnable, c.summary)
		}
	}
	return runnable, nil
}

// WorkspaceDigest summarizes current board activity for manager reviews and standups.
type WorkspaceDigest struct {
	WorkspaceID     string             `json:"workspace_id"`
	GeneratedAt     string             `json:"generated_at"`
	Managers        []string           `json:"managers"`
	CompletedCount  int                `json:"completed_count"`
	FailedCount     int                `json:"failed_count"`
	QueuedCount     int                `json:"queued_count"`
	RunningCount    int                `json:"running_count"`
	OpenGateCount   int                `json:"open_gate_count"`
	RecentCompleted []core.TaskSummary `json:"recent_completed"`
	StuckTasks      []core.TaskSummary `json:"stuck_tasks"`
	PinnedDecisions []DecisionSummary  `json:"pinned_decisions"`
	Markdown        string             `json:"markdown"`
}

// BuildDigest generates a concise manager standup digest from materialized workspace state.
func (s *Store) BuildDigest(ctx context.Context, workspaceID string) (WorkspaceDigest, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	tasks, err := s.ListTasks(ctx, workspaceID)
	if err != nil {
		return WorkspaceDigest{}, err
	}
	agents, _ := s.ListWorkspaceAgents(ctx, workspaceID)
	gates, _ := s.ListGates(ctx, workspaceID, "open")
	decisions, _ := s.ListDecisions(ctx, workspaceID)

	d := WorkspaceDigest{
		WorkspaceID:     workspaceID,
		GeneratedAt:     time.Now().UTC().Format(time.RFC3339),
		Managers:        make([]string, 0),
		OpenGateCount:   len(gates),
		RecentCompleted: make([]core.TaskSummary, 0),
		StuckTasks:      make([]core.TaskSummary, 0),
		PinnedDecisions: decisions,
	}
	for _, a := range agents {
		if a.IsManager {
			d.Managers = append(d.Managers, a.AgentID)
		}
	}
	for _, t := range tasks {
		switch t.State {
		case core.TaskStateCompleted:
			d.CompletedCount++
			if len(d.RecentCompleted) < 5 {
				d.RecentCompleted = append(d.RecentCompleted, t)
			}
		case core.TaskStateFailed:
			d.FailedCount++
			d.StuckTasks = append(d.StuckTasks, t)
		case core.TaskStateRunning, core.TaskStateLeased:
			d.RunningCount++
			if t.WakeStatus == "timed_out" || t.WakeStatus == "failed" {
				d.StuckTasks = append(d.StuckTasks, t)
			}
		case core.TaskStateQueued, core.TaskStateInputRequired:
			d.QueuedCount++
			if t.WakeStatus == "failed" || t.WakeStatus == "timed_out" || t.State == core.TaskStateInputRequired {
				d.StuckTasks = append(d.StuckTasks, t)
			}
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Standup Digest — %s\n", workspaceID)
	fmt.Fprintf(&b, "Generated: %s\n", d.GeneratedAt)
	if len(d.Managers) > 0 {
		fmt.Fprintf(&b, "Managers: %s\n", strings.Join(d.Managers, ", "))
	}
	fmt.Fprintf(&b, "\n## Snapshot\n- Completed: %d\n- Running: %d\n- Queued: %d\n- Failed: %d\n- Open gates: %d\n",
		d.CompletedCount, d.RunningCount, d.QueuedCount, d.FailedCount, d.OpenGateCount)
	if len(d.StuckTasks) > 0 {
		b.WriteString("\n## Needs Attention\n")
		for _, t := range d.StuckTasks {
			fmt.Fprintf(&b, "- [%s] %s (`%s`)\n", t.State, t.Title, t.TaskID)
		}
	}
	if len(d.RecentCompleted) > 0 {
		b.WriteString("\n## Recently Completed\n")
		for _, t := range d.RecentCompleted {
			fmt.Fprintf(&b, "- %s (`%s`)\n", t.Title, t.TaskID)
		}
	}
	if len(d.PinnedDecisions) > 0 {
		b.WriteString("\n## Active Decisions\n")
		for _, dec := range d.PinnedDecisions {
			fmt.Fprintf(&b, "- [%s] %s\n", dec.Scope, dec.Statement)
		}
	}
	d.Markdown = b.String()
	return d, nil
}

// DecisionSummary represents a pinned durable decision in decisions_view.
type DecisionSummary struct {
	DecisionID   string `json:"decision_id"`
	Scope        string `json:"scope"`
	Statement    string `json:"statement"`
	Rationale    string `json:"rationale,omitempty"`
	SupersedesID string `json:"supersedes_id,omitempty"`
	Seq          int64  `json:"seq"`
	TS           string `json:"ts,omitempty"`
}

// ListDecisions returns all active pinned decisions for workspaceID ordered newest first.
func (s *Store) ListDecisions(ctx context.Context, workspaceID string) ([]DecisionSummary, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT d.decision_id, d.scope, d.statement, COALESCE(d.rationale, ''), COALESCE(d.supersedes_id, ''), d.created_seq, COALESCE(e.ts, '')
		FROM decisions_view d
		LEFT JOIN events e ON e.workspace_id = d.workspace_id AND e.seq = d.created_seq
		WHERE d.workspace_id = ?
		ORDER BY d.created_seq DESC`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]DecisionSummary, 0)
	for rows.Next() {
		var d DecisionSummary
		if err := rows.Scan(&d.DecisionID, &d.Scope, &d.Statement, &d.Rationale, &d.SupersedesID, &d.Seq, &d.TS); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// PinDecision appends a decision.pinned event and returns the created DecisionSummary.
func (s *Store) PinDecision(ctx context.Context, workspaceID, scope, statement, rationale, supersedesID, actorID string) (DecisionSummary, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	statement = strings.TrimSpace(statement)
	if statement == "" {
		return DecisionSummary{}, errors.New("statement is required")
	}
	scope = strings.TrimSpace(scope)
	if scope == "" {
		scope = "workspace"
	}
	actorID = strings.TrimSpace(actorID)
	if actorID == "" {
		actorID = "human:ui"
	}
	id := core.NewID("dec")
	payload, _ := json.Marshal(core.DecisionPinnedPayload{
		DecisionID:   id,
		Scope:        scope,
		Statement:    statement,
		Rationale:    strings.TrimSpace(rationale),
		SupersedesID: strings.TrimSpace(supersedesID),
	})
	env, err := s.Append(ctx, core.EventEnvelope{
		WorkspaceID: workspaceID,
		Actor:       core.Actor{Kind: core.ActorHuman, ID: actorID, TrustTier: core.TrustT1Sandboxed},
		Type:        core.EventDecisionPinned,
		Payload:     payload,
	})
	if err != nil {
		return DecisionSummary{}, err
	}
	return DecisionSummary{
		DecisionID:   id,
		Scope:        scope,
		Statement:    statement,
		Rationale:    strings.TrimSpace(rationale),
		SupersedesID: strings.TrimSpace(supersedesID),
		Seq:          env.Seq,
		TS:           env.TS,
	}, nil
}

// UnpinDecision verifies decisionID exists in workspaceID and appends decision.unpinned.
func (s *Store) UnpinDecision(ctx context.Context, workspaceID, decisionID, actorID string) error {
	if workspaceID == "" {
		workspaceID = "default"
	}
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT 1 FROM decisions_view WHERE workspace_id = ? AND decision_id = ?`, workspaceID, decisionID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("decision %q not found", decisionID)
		}
		return err
	}
	actorID = strings.TrimSpace(actorID)
	if actorID == "" {
		actorID = "human:ui"
	}
	payload, _ := json.Marshal(core.DecisionUnpinnedPayload{DecisionID: decisionID})
	_, err := s.Append(ctx, core.EventEnvelope{
		WorkspaceID: workspaceID,
		Actor:       core.Actor{Kind: core.ActorHuman, ID: actorID, TrustTier: core.TrustT1Sandboxed},
		Type:        core.EventDecisionUnpinned,
		Payload:     payload,
	})
	return err
}

// TaskMessage represents a thread coordination message stored in messages_view.
type TaskMessage struct {
	MessageID    string             `json:"message_id"`
	WorkspaceID  string             `json:"workspace_id"`
	ThreadID     string             `json:"thread_id"`
	TaskID       string             `json:"task_id,omitempty"`
	AuthorID     string             `json:"author_id"`
	Body         string             `json:"body"`
	Lane         string             `json:"lane,omitempty"`
	Mentions     []string           `json:"mentions,omitempty"`
	ArtifactRefs []core.ArtifactRef `json:"artifact_refs,omitempty"`
	Tainted      bool               `json:"tainted"`
	Seq          int64              `json:"seq"`
	TS           string             `json:"ts,omitempty"`
}

// ListTaskMessages returns messages for taskID in workspaceID from messages_view ordered by seq ASC.
func (s *Store) ListTaskMessages(ctx context.Context, workspaceID, taskID string) ([]TaskMessage, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, errors.New("task_id cannot be empty")
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT m.message_id, m.workspace_id, m.thread_id, COALESCE(m.task_id, ''),
		       m.author_id, m.body, COALESCE(m.lane, ''), m.mentions_json, m.artifact_refs_json,
		       m.tainted, m.created_seq, COALESCE(e.ts, '')
		FROM messages_view m
		LEFT JOIN events e ON e.workspace_id = m.workspace_id AND e.seq = m.created_seq
		WHERE m.workspace_id = ? AND (m.task_id = ? OR m.thread_id = ?)
		ORDER BY m.created_seq ASC`,
		workspaceID, taskID, taskID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]TaskMessage, 0)
	for rows.Next() {
		var m TaskMessage
		var mentionsJSON, refsJSON string
		var taintedInt int
		if err := rows.Scan(
			&m.MessageID, &m.WorkspaceID, &m.ThreadID, &m.TaskID,
			&m.AuthorID, &m.Body, &m.Lane, &mentionsJSON, &refsJSON,
			&taintedInt, &m.Seq, &m.TS,
		); err != nil {
			return nil, err
		}
		m.Tainted = taintedInt == 1
		_ = json.Unmarshal([]byte(mentionsJSON), &m.Mentions)
		_ = json.Unmarshal([]byte(refsJSON), &m.ArtifactRefs)
		out = append(out, m)
	}
	return out, rows.Err()
}

// CompleteTask emits task.completed, validates task existence, releases any active
// task://<taskID> lease, and moves the task to completed.
func (s *Store) CompleteTask(ctx context.Context, workspaceID, taskID, agentID, summary string, outputs []core.ArtifactRef, idem string) error {
	_, _, err := s.CompleteTaskWithResult(ctx, workspaceID, taskID, agentID, summary, outputs, idem)
	return err
}

// CompleteTaskWithResult emits task.completed, releases any active task://<taskID> lease,
// and returns the persisted EventEnvelope along with newly unblocked dependent task IDs.
func (s *Store) CompleteTaskWithResult(ctx context.Context, workspaceID, taskID, actorID, summary string, outputs []core.ArtifactRef, idem string) (core.EventEnvelope, []string, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	if _, err := s.GetTask(ctx, workspaceID, taskID); err != nil {
		return core.EventEnvelope{}, nil, fmt.Errorf("task %q not found", taskID)
	}
	if strings.TrimSpace(actorID) == "" {
		actorID = "human:ui"
	}
	actorKind := core.ActorAgent
	if strings.HasPrefix(actorID, "human:") || strings.Contains(actorID, "@") {
		actorKind = core.ActorHuman
	}
	payload, _ := json.Marshal(core.TaskCompletedPayload{
		TaskID:          taskID,
		AgentID:         actorID,
		Summary:         summary,
		OutputArtifacts: outputs,
	})
	env, err := s.Append(ctx, core.EventEnvelope{
		WorkspaceID:    workspaceID,
		TaskID:         taskID,
		Actor:          core.Actor{Kind: actorKind, ID: actorID, TrustTier: core.TrustT1Sandboxed},
		IdempotencyKey: idem,
		Type:           core.EventTaskCompleted,
		Payload:        payload,
	})
	if err != nil {
		return core.EventEnvelope{}, nil, err
	}
	s.releaseTaskLeaseBestEffort(ctx, workspaceID, taskID, "completed")

	runnable, _ := s.ListRunnableTasks(ctx, workspaceID)
	unblocked := make([]string, 0)
	for _, t := range runnable {
		for _, dep := range t.DependsOn {
			if dep == taskID {
				unblocked = append(unblocked, t.TaskID)
				break
			}
		}
	}
	return env, unblocked, nil
}

// RequeueTask transitions a failed, blocked, or timed-out task back to queued,
// clears stale wake error fields, releases any active task://<taskID> lease,
// and appends a retryable task.failed event so the supervisor picks it back up cleanly.
func (s *Store) RequeueTask(ctx context.Context, workspaceID, taskID, actorID, reason string) (core.EventEnvelope, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	task, err := s.GetTask(ctx, workspaceID, taskID)
	if err != nil {
		return core.EventEnvelope{}, fmt.Errorf("task %q not found", taskID)
	}
	canRetry := task.State == core.TaskStateFailed ||
		task.State == core.TaskStateInputRequired ||
		task.State == "blocked" ||
		task.WakeStatus == "failed" ||
		task.WakeStatus == "timed_out" ||
		task.WakeStatus == "fallback"
	if !canRetry {
		return core.EventEnvelope{}, fmt.Errorf("task %q cannot be retried from state %q", taskID, task.State)
	}
	actorID = strings.TrimSpace(actorID)
	if actorID == "" {
		actorID = "human:ui"
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "manual retry"
	}
	actorKind := core.ActorHuman
	if strings.HasPrefix(actorID, "agent:") {
		actorKind = core.ActorAgent
	}

	s.releaseTaskLeaseBestEffort(ctx, workspaceID, taskID, "requeued")

	payload, _ := json.Marshal(core.TaskFailedPayload{
		TaskID:    taskID,
		AgentID:   actorID,
		ErrorCode: "requeue",
		Message:   reason,
		Retryable: true,
	})
	env, err := s.Append(ctx, core.EventEnvelope{
		WorkspaceID: workspaceID,
		TaskID:      taskID,
		Actor:       core.Actor{Kind: actorKind, ID: actorID, TrustTier: core.TrustT1Sandboxed},
		Type:        core.EventTaskFailed,
		Payload:     payload,
	})
	if err != nil {
		return core.EventEnvelope{}, err
	}
	return env, nil
}

// ReassignTask assigns a non-terminal task to newAgentID, validating that the seat exists when
// the workspace has configured seats, and requeues the task so the supervisor dispatches it.
func (s *Store) ReassignTask(ctx context.Context, workspaceID, taskID, newAgentID, actorID, reason string) (core.EventEnvelope, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	newAgentID = strings.ToLower(strings.TrimSpace(newAgentID))
	if newAgentID == "" {
		return core.EventEnvelope{}, errors.New("agent_id is required")
	}
	task, err := s.GetTask(ctx, workspaceID, taskID)
	if err != nil {
		return core.EventEnvelope{}, fmt.Errorf("task %q not found", taskID)
	}
	if task.State == core.TaskStateCompleted || task.State == core.TaskStateCancelled {
		return core.EventEnvelope{}, fmt.Errorf("task %q cannot be reassigned from state %q", taskID, task.State)
	}
	if err := s.ValidateSeatExists(ctx, workspaceID, newAgentID); err != nil {
		return core.EventEnvelope{}, err
	}
	actorID = strings.TrimSpace(actorID)
	if actorID == "" {
		actorID = "human:ui"
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = fmt.Sprintf("reassigned to %s", newAgentID)
	}
	s.releaseTaskLeaseBestEffort(ctx, workspaceID, taskID, "reassigned")

	payload, _ := json.Marshal(core.TaskAssignedPayload{
		TaskID:        taskID,
		AgentID:       newAgentID,
		PreviousAgent: task.AssignedAgent,
		Reason:        reason,
		Requeue:       true,
	})
	return s.Append(ctx, core.EventEnvelope{
		WorkspaceID: workspaceID,
		TaskID:      taskID,
		Actor:       core.Actor{Kind: core.ActorHuman, ID: actorID, TrustTier: core.TrustT1Sandboxed},
		Type:        core.EventTaskAssigned,
		Payload:     payload,
	})
}

// CancelTask cancels a non-terminal task and releases any active task lease.
func (s *Store) CancelTask(ctx context.Context, workspaceID, taskID, actorID, reason string) (core.EventEnvelope, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	task, err := s.GetTask(ctx, workspaceID, taskID)
	if err != nil {
		return core.EventEnvelope{}, fmt.Errorf("task %q not found", taskID)
	}
	if task.State == core.TaskStateCompleted || task.State == core.TaskStateCancelled {
		return core.EventEnvelope{}, fmt.Errorf("task %q is already %s", taskID, task.State)
	}
	actorID = strings.TrimSpace(actorID)
	if actorID == "" {
		actorID = "human:ui"
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "cancelled from Mission Control"
	}
	payload, _ := json.Marshal(core.TaskCancelledPayload{
		TaskID: taskID,
		Reason: reason,
	})
	env, err := s.Append(ctx, core.EventEnvelope{
		WorkspaceID: workspaceID,
		TaskID:      taskID,
		Actor:       core.Actor{Kind: core.ActorHuman, ID: actorID, TrustTier: core.TrustT1Sandboxed},
		Type:        core.EventTaskCancelled,
		Payload:     payload,
	})
	if err != nil {
		return core.EventEnvelope{}, err
	}
	s.releaseTaskLeaseBestEffort(ctx, workspaceID, taskID, "cancelled")
	return env, nil
}

// NudgeTask resets wake status and requeues a non-terminal task so the supervisor re-dispatches its seat.
func (s *Store) NudgeTask(ctx context.Context, workspaceID, taskID, actorID, reason string) (core.EventEnvelope, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	task, err := s.GetTask(ctx, workspaceID, taskID)
	if err != nil {
		return core.EventEnvelope{}, fmt.Errorf("task %q not found", taskID)
	}
	if task.State == core.TaskStateCompleted || task.State == core.TaskStateCancelled {
		return core.EventEnvelope{}, fmt.Errorf("task %q cannot be nudged from state %q", taskID, task.State)
	}
	target := task.AssignedAgent
	if target == "" {
		target = task.Contract.PreferredAgent
	}
	actorID = strings.TrimSpace(actorID)
	if actorID == "" {
		actorID = "human:ui"
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "manual nudge"
	}
	s.releaseTaskLeaseBestEffort(ctx, workspaceID, taskID, "nudged")

	payload, _ := json.Marshal(core.TaskAssignedPayload{
		TaskID:        taskID,
		AgentID:       target,
		PreviousAgent: task.AssignedAgent,
		Reason:        reason,
		Requeue:       true,
	})
	return s.Append(ctx, core.EventEnvelope{
		WorkspaceID: workspaceID,
		TaskID:      taskID,
		Actor:       core.Actor{Kind: core.ActorHuman, ID: actorID, TrustTier: core.TrustT1Sandboxed},
		Type:        core.EventTaskAssigned,
		Payload:     payload,
	})
}

// FailTask emits task.failed (or requeues if retryable), validates task existence,
// and releases any active task://<taskID> lease.
func (s *Store) FailTask(ctx context.Context, workspaceID, taskID, agentID, code, msg string, retryable bool, idem string) error {
	if workspaceID == "" {
		workspaceID = "default"
	}
	if _, err := s.GetTask(ctx, workspaceID, taskID); err != nil {
		return fmt.Errorf("task %q not found", taskID)
	}
	payload, _ := json.Marshal(core.TaskFailedPayload{
		TaskID:    taskID,
		AgentID:   agentID,
		ErrorCode: code,
		Message:   msg,
		Retryable: retryable,
	})
	_, err := s.Append(ctx, core.EventEnvelope{
		WorkspaceID:    workspaceID,
		TaskID:         taskID,
		Actor:          core.Actor{Kind: core.ActorAgent, ID: agentID, TrustTier: core.TrustT1Sandboxed},
		IdempotencyKey: idem,
		Type:           core.EventTaskFailed,
		Payload:        payload,
	})
	if err != nil {
		return err
	}
	s.releaseTaskLeaseBestEffort(ctx, workspaceID, taskID, "failed")
	return nil
}

func (s *Store) releaseTaskLeaseBestEffort(ctx context.Context, workspaceID, taskID, reason string) {
	var leaseID, holderID string
	resourceURI := "task://" + taskID
	err := s.db.QueryRowContext(ctx, `
		SELECT lease_id, holder_id FROM leases_view WHERE workspace_id = ? AND resource_uri = ?`,
		workspaceID, resourceURI,
	).Scan(&leaseID, &holderID)
	if err != nil {
		return
	}
	payload, _ := json.Marshal(core.LeaseReleasedPayload{
		LeaseID:     leaseID,
		ResourceURI: resourceURI,
		HolderID:    holderID,
		Reason:      reason,
	})
	_, _ = s.Append(ctx, core.EventEnvelope{
		WorkspaceID: workspaceID,
		TaskID:      taskID,
		Actor:       core.Actor{Kind: core.ActorSystem, ID: "system:supervisor", TrustTier: core.TrustT1Sandboxed},
		Type:        core.EventLeaseReleased,
		Payload:     payload,
	})
}

// ReapExpiredLeases emits lease.expired for all expired leases and requeues any
// running task whose task:// lease expired so the supervisor can recover it.
func (s *Store) ReapExpiredLeases(ctx context.Context, workspaceID string) (int, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	rows, err := tx.QueryContext(ctx, `
		SELECT lease_id, resource_uri, holder_id, task_id
		FROM leases_view WHERE workspace_id = ? AND expires_at <= ?`, workspaceID, now)
	if err != nil {
		return 0, err
	}
	type expiredRow struct {
		leaseID, resourceURI, holderID, taskID string
	}
	var expired []expiredRow
	for rows.Next() {
		var r expiredRow
		if err := rows.Scan(&r.leaseID, &r.resourceURI, &r.holderID, &r.taskID); err != nil {
			rows.Close()
			return 0, err
		}
		expired = append(expired, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	for _, r := range expired {
		payload, _ := json.Marshal(core.LeaseReleasedPayload{
			LeaseID:     r.leaseID,
			ResourceURI: r.resourceURI,
			HolderID:    r.holderID,
			Reason:      "expired",
		})
		if _, err := s.appendTx(ctx, tx, core.EventEnvelope{
			WorkspaceID: workspaceID,
			TaskID:      r.taskID,
			Actor:       core.Actor{Kind: core.ActorSystem, ID: "system:lease-reaper", TrustTier: core.TrustT1Sandboxed},
			Type:        core.EventLeaseExpired,
			Payload:     payload,
		}); err != nil {
			return 0, err
		}
		if strings.HasPrefix(r.resourceURI, "task://") && r.taskID != "" {
			if _, err := tx.ExecContext(ctx, `
				UPDATE tasks_view SET state = ? WHERE workspace_id = ? AND task_id = ? AND state IN (?, ?)`,
				core.TaskStateQueued, workspaceID, r.taskID, core.TaskStateRunning, core.TaskStateLeased,
			); err != nil {
				return 0, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(expired), nil
}

// ListGates returns Human Gates filtered by status ("" returns all).
func (s *Store) ListGates(ctx context.Context, workspaceID, status string) ([]core.GateSummary, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	var rows *sql.Rows
	var err error
	if status != "" {
		rows, err = s.db.QueryContext(ctx, `
			SELECT gate_id, task_id, reason, severity, status, context_summary FROM gates_view
			WHERE workspace_id = ? AND status = ? ORDER BY created_seq DESC`, workspaceID, status)
	} else {
		rows, err = s.db.QueryContext(ctx, `
			SELECT gate_id, task_id, reason, severity, status, context_summary FROM gates_view
			WHERE workspace_id = ? ORDER BY created_seq DESC`, workspaceID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]core.GateSummary, 0)
	for rows.Next() {
		var g core.GateSummary
		if err := rows.Scan(&g.GateID, &g.TaskID, &g.Reason, &g.Severity, &g.Status, &g.Summary); err == nil {
			out = append(out, g)
		}
	}
	return out, rows.Err()
}

// ResolveGate resolves an open Human Gate and updates its linked task state.
func (s *Store) ResolveGate(ctx context.Context, workspaceID, gateID, resolvedBy, decision, overrideInstructions, idem string) error {
	if workspaceID == "" {
		workspaceID = "default"
	}
	switch decision {
	case "approve", "reject", "edit_and_resume", "abort":
	default:
		return fmt.Errorf("invalid gate decision %q (expected approve|reject|edit_and_resume|abort)", decision)
	}
	if resolvedBy == "" {
		resolvedBy = "human"
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var taskID, status string
	if err := tx.QueryRowContext(ctx, `
		SELECT task_id, status FROM gates_view WHERE gate_id = ? AND workspace_id = ?`, gateID, workspaceID,
	).Scan(&taskID, &status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("gate %q not found", gateID)
		}
		return err
	}
	if status != "open" {
		return fmt.Errorf("gate %q is already %q", gateID, status)
	}

	payload, _ := json.Marshal(core.GateResolvedPayload{
		GateID:               gateID,
		TaskID:               taskID,
		ResolvedBy:           resolvedBy,
		Decision:             decision,
		OverrideInstructions: overrideInstructions,
	})
	gateEnv, err := s.appendTx(ctx, tx, core.EventEnvelope{
		WorkspaceID:    workspaceID,
		TaskID:         taskID,
		Actor:          core.Actor{Kind: core.ActorHuman, ID: resolvedBy, TrustTier: core.TrustT2Privileged},
		IdempotencyKey: idem,
		Type:           core.EventGateResolved,
		Payload:        payload,
	})
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.fireAfterAppend(ctx, gateEnv)
	return nil
}

// RecordWakeupDispatched appends wakeup.dispatched.
func (s *Store) RecordWakeupDispatched(ctx context.Context, workspaceID string, p core.WakeupDispatchedPayload) error {
	if workspaceID == "" {
		workspaceID = "default"
	}
	raw, _ := json.Marshal(p)
	_, err := s.Append(ctx, core.EventEnvelope{
		WorkspaceID: workspaceID,
		TaskID:      p.TaskID,
		Actor:       core.Actor{Kind: core.ActorSystem, ID: "system:supervisor", TrustTier: core.TrustT1Sandboxed},
		Type:        core.EventWakeupDispatched,
		Payload:     raw,
	})
	return err
}

// RecordWakeupAcked appends wakeup.acked.
func (s *Store) RecordWakeupAcked(ctx context.Context, workspaceID, taskID string, p core.WakeupAckedPayload) error {
	if workspaceID == "" {
		workspaceID = "default"
	}
	raw, _ := json.Marshal(p)
	_, err := s.Append(ctx, core.EventEnvelope{
		WorkspaceID: workspaceID,
		TaskID:      taskID,
		Actor:       core.Actor{Kind: core.ActorSystem, ID: "system:supervisor", TrustTier: core.TrustT1Sandboxed},
		Type:        core.EventWakeupAcked,
		Payload:     raw,
	})
	return err
}

// RecordWakeupFallback appends wakeup.fallback_to_human.
func (s *Store) RecordWakeupFallback(ctx context.Context, workspaceID string, p core.WakeupFallbackPayload) error {
	if workspaceID == "" {
		workspaceID = "default"
	}
	raw, _ := json.Marshal(p)
	_, err := s.Append(ctx, core.EventEnvelope{
		WorkspaceID: workspaceID,
		TaskID:      p.TaskID,
		Actor:       core.Actor{Kind: core.ActorSystem, ID: "system:supervisor", TrustTier: core.TrustT1Sandboxed},
		Type:        core.EventWakeupFallbackToHuman,
		Payload:     raw,
	})
	return err
}

// RecordWakeupCompleted appends wakeup.completed.
func (s *Store) RecordWakeupCompleted(ctx context.Context, workspaceID string, p core.WakeupCompletedPayload) error {
	if workspaceID == "" {
		workspaceID = "default"
	}
	raw, _ := json.Marshal(p)
	_, err := s.Append(ctx, core.EventEnvelope{
		WorkspaceID: workspaceID,
		TaskID:      p.TaskID,
		Actor:       core.Actor{Kind: core.ActorSystem, ID: "system:supervisor", TrustTier: core.TrustT1Sandboxed},
		Type:        core.EventWakeupCompleted,
		Payload:     raw,
	})
	return err
}

// RecordWakeupFailed appends wakeup.failed.
func (s *Store) RecordWakeupFailed(ctx context.Context, workspaceID string, p core.WakeupFailedPayload) error {
	if workspaceID == "" {
		workspaceID = "default"
	}
	raw, _ := json.Marshal(p)
	_, err := s.Append(ctx, core.EventEnvelope{
		WorkspaceID: workspaceID,
		TaskID:      p.TaskID,
		Actor:       core.Actor{Kind: core.ActorSystem, ID: "system:supervisor", TrustTier: core.TrustT1Sandboxed},
		Type:        core.EventWakeupFailed,
		Payload:     raw,
	})
	return err
}

// MaxSeq returns the latest event sequence number for workspaceID (0 if empty).
func (s *Store) MaxSeq(ctx context.Context, workspaceID string) int64 {
	if workspaceID == "" {
		workspaceID = "default"
	}
	var maxSeq int64
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM events WHERE workspace_id = ?`, workspaceID).Scan(&maxSeq)
	return maxSeq
}

// HasAgentActivitySince reports whether agentID (or any non-system actor) posted
// a message or saved an artifact for taskID after sinceSeq.
func (s *Store) HasAgentActivitySince(ctx context.Context, workspaceID, taskID, agentID string, sinceSeq int64) (bool, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	var count int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(1) FROM events
		WHERE workspace_id = ? AND task_id = ? AND seq > ?
		  AND actor_id = ?
		  AND type IN (?, ?, ?)`,
		workspaceID, taskID, sinceSeq, agentID,
		core.EventMessagePosted, core.EventArtifactCreated, core.EventArtifactPatched,
	).Scan(&count)
	return count > 0, err
}

// ListEventsSince returns events for workspaceID with seq > afterSeq ordered ascending.
func (s *Store) ListEventsSince(ctx context.Context, workspaceID string, afterSeq int64, limit int) ([]core.EventEnvelope, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	if limit <= 0 {
		limit = 200
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	return loadUnreadEventsTx(ctx, tx, workspaceID, "", afterSeq, limit)
}

// GetSyncCursor returns durable push/pull sequence watermarks for peerID in workspaceID.
func (s *Store) GetSyncCursor(ctx context.Context, peerID, workspaceID string) (pushedSeq, pulledSeq int64, err error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	err = s.db.QueryRowContext(ctx, `
		SELECT last_pushed_seq, last_pulled_seq FROM sync_cursors
		WHERE peer_id = ? AND workspace_id = ?`, peerID, workspaceID,
	).Scan(&pushedSeq, &pulledSeq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, nil
	}
	return pushedSeq, pulledSeq, err
}

// SetSyncCursor updates durable push/pull sequence watermarks for peerID in workspaceID.
func (s *Store) SetSyncCursor(ctx context.Context, peerID, workspaceID string, pushedSeq, pulledSeq int64) error {
	if workspaceID == "" {
		workspaceID = "default"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO sync_cursors (peer_id, workspace_id, last_pushed_seq, last_pulled_seq, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(peer_id, workspace_id) DO UPDATE SET
			last_pushed_seq = excluded.last_pushed_seq,
			last_pulled_seq = excluded.last_pulled_seq,
			updated_at = excluded.updated_at`,
		peerID, workspaceID, pushedSeq, pulledSeq, time.Now().UTC().Format(time.RFC3339Nano),
	)
	return err
}

// TaintEdge represents one directed lineage edge in taint_lineage.
type TaintEdge struct {
	DerivedEventID string `json:"derived_event_id"`
	SourceEventID  string `json:"source_event_id"`
}

// RecordTaskSpend records USD cost for a task and triggers a budget_exceeded Human Gate
// if contract.Budget.MaxCostUSD is set and exceeded.
func (s *Store) RecordTaskSpend(ctx context.Context, workspaceID, taskID, agentID string, deltaUSD float64) (blocked bool, gateID string, err error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, "", err
	}
	defer func() { _ = tx.Rollback() }()

	var curCost float64
	var contractJSON string
	if err := tx.QueryRowContext(ctx, `
		SELECT cost_usd, contract_json FROM tasks_view WHERE task_id = ? AND workspace_id = ?`,
		taskID, workspaceID,
	).Scan(&curCost, &contractJSON); err != nil {
		return false, "", err
	}
	var contract core.HandoffContract
	_ = json.Unmarshal([]byte(contractJSON), &contract)
	newTotal := curCost + deltaUSD

	sp, _ := json.Marshal(core.TaskSpendPayload{
		TaskID: taskID, AgentID: agentID, CostUSD: deltaUSD, TotalCostUSD: newTotal,
	})
	if _, err := s.appendTx(ctx, tx, core.EventEnvelope{
		WorkspaceID: workspaceID,
		TaskID:      taskID,
		Actor:       core.Actor{Kind: core.ActorSystem, ID: "system:meter", TrustTier: core.TrustT1Sandboxed},
		Type:        core.EventTaskSpendRecorded,
		Payload:     sp,
	}); err != nil {
		return false, "", err
	}

	if contract.Budget.MaxCostUSD > 0 && newTotal > contract.Budget.MaxCostUSD {
		gateID = core.NewID("gate")
		gp, _ := json.Marshal(core.GateTriggeredPayload{
			GateID:         gateID,
			TaskID:         taskID,
			Reason:         core.GateReasonBudgetExceeded,
			Severity:       "critical",
			ContextSummary: fmt.Sprintf("task spend $%.4f exceeded max_cost_usd $%.4f", newTotal, contract.Budget.MaxCostUSD),
			Options:        []string{"approve", "reject", "abort"},
		})
		gateEnv, err := s.appendTx(ctx, tx, core.EventEnvelope{
			WorkspaceID: workspaceID,
			TaskID:      taskID,
			Actor:       core.Actor{Kind: core.ActorSystem, ID: "system:policy", TrustTier: core.TrustT1Sandboxed},
			Type:        core.EventGateTriggered,
			Payload:     gp,
		})
		if err != nil {
			return false, "", err
		}
		if err := tx.Commit(); err != nil {
			return false, "", err
		}
		s.fireAfterAppend(ctx, gateEnv)
		return true, gateID, nil
	}
	if err := tx.Commit(); err != nil {
		return false, "", err
	}
	return blocked, gateID, nil
}

// ForkTask creates blind parallel debate branches (mode="debate") or a replay branch (mode="replay").
func (s *Store) ForkTask(ctx context.Context, workspaceID, sourceTaskID, mode string, agents []string, fromSeq int64, actor core.Actor) ([]string, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	if mode != "debate" && mode != "replay" {
		return nil, fmt.Errorf("invalid fork mode %q (expected debate|replay)", mode)
	}
	if actor.Kind == "" {
		actor.Kind = core.ActorHuman
	}
	if actor.ID == "" {
		actor.ID = "human"
	}
	if actor.TrustTier == "" {
		actor.TrustTier = core.TrustT1Sandboxed
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	src, err := loadTaskSummaryTx(ctx, tx, workspaceID, sourceTaskID)
	if err != nil {
		return nil, fmt.Errorf("source task %q not found: %w", sourceTaskID, err)
	}
	if mode == "debate" && len(agents) == 0 {
		agents = []string{"codex", "zcode", "muse"}
	}
	if mode == "replay" && len(agents) == 0 {
		agents = []string{src.Contract.PreferredAgent}
	}

	var srcTainted int
	var srcSourcesJSON string
	_ = tx.QueryRowContext(ctx, `SELECT tainted, taint_sources FROM tasks_view WHERE task_id = ? AND workspace_id = ?`, sourceTaskID, workspaceID).Scan(&srcTainted, &srcSourcesJSON)
	var srcSources []string
	_ = json.Unmarshal([]byte(srcSourcesJSON), &srcSources)
	inheritedTaint := core.Taint{Tainted: srcTainted == 1, Sources: srcSources}

	forkedIDs := make([]string, 0, len(agents))
	emitted := make([]core.EventEnvelope, 0, len(agents)+1)
	for _, agent := range agents {
		childID := core.NewID(mode)
		childContract := src.Contract
		childContract.PreferredAgent = agent
		if mode == "debate" {
			childContract.Branch = fmt.Sprintf("debate/%s-%s", sourceTaskID, agent)
			childContract.Constraints = append(append([]string{}, childContract.Constraints...), "blind_debate: do not read sibling branch outputs")
		} else {
			childContract.Branch = fmt.Sprintf("replay/%s-seq%d", sourceTaskID, fromSeq)
		}
		title := fmt.Sprintf("[%s] %s (%s)", mode, src.Title, agent)
		if agent == "" {
			title = fmt.Sprintf("[%s] %s", mode, src.Title)
		}
		cp, _ := json.Marshal(core.TaskCreatedPayload{
			TaskID:   childID,
			Title:    title,
			Contract: childContract,
		})
		childEnv, err := s.appendTx(ctx, tx, core.EventEnvelope{
			WorkspaceID: workspaceID,
			TaskID:      childID,
			Actor:       actor,
			Taint:       inheritedTaint,
			Type:        core.EventTaskCreated,
			Payload:     cp,
		})
		if err != nil {
			return nil, err
		}
		emitted = append(emitted, childEnv)
		forkedIDs = append(forkedIDs, childID)
	}

	fp, _ := json.Marshal(core.TaskForkedPayload{
		SourceTaskID:  sourceTaskID,
		ForkedTaskIDs: forkedIDs,
		Mode:          mode,
		FromSeq:       fromSeq,
		Agents:        agents,
	})
	forkEnv, err := s.appendTx(ctx, tx, core.EventEnvelope{
		WorkspaceID: workspaceID,
		TaskID:      sourceTaskID,
		Actor:       actor,
		Taint:       inheritedTaint,
		Type:        core.EventTaskForked,
		Payload:     fp,
	})
	if err != nil {
		return nil, err
	}
	emitted = append(emitted, forkEnv)
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.fireAfterAppend(ctx, emitted...)
	return forkedIDs, nil
}

// ListTasks returns all tasks in workspaceID ordered by update sequence descending.
func (s *Store) ListTasks(ctx context.Context, workspaceID string) ([]core.TaskSummary, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT task_id, title, state, assigned_agent, depends_on_json, hop_count, turn_count, cost_usd, tainted, COALESCE(branch,''),
		       COALESCE(wake_status,''), COALESCE(wake_run_ref,''), COALESCE(wake_duration_ms,0), COALESCE(wake_summary,''), contract_json
		FROM tasks_view WHERE workspace_id = ? ORDER BY updated_seq DESC`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]core.TaskSummary, 0)
	for rows.Next() {
		var ts core.TaskSummary
		var assigned sql.NullString
		var depsJSON, contractJSON string
		var taintedInt int
		if err := rows.Scan(&ts.TaskID, &ts.Title, &ts.State, &assigned, &depsJSON, &ts.HopCount, &ts.TurnCount, &ts.CostUSD, &taintedInt, &ts.Branch,
			&ts.WakeStatus, &ts.WakeRunRef, &ts.WakeDurationMs, &ts.WakeSummary, &contractJSON); err != nil {
			return nil, err
		}
		ts.AssignedAgent = assigned.String
		ts.Tainted = taintedInt == 1
		_ = json.Unmarshal([]byte(depsJSON), &ts.DependsOn)
		_ = json.Unmarshal([]byte(contractJSON), &ts.Contract)
		out = append(out, ts)
	}
	return out, rows.Err()
}

// ListArtifacts returns artifact headers for workspaceID.
func (s *Store) ListArtifacts(ctx context.Context, workspaceID string) ([]core.ArtifactSummary, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	return loadArtifactsTx(ctx, tx, workspaceID, 100)
}

// ListArtifactVersions returns all versions of artifactID ordered ascending.
func (s *Store) ListArtifactVersions(ctx context.Context, workspaceID, artifactID string) ([]ArtifactResult, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	var kind, title, mime string
	if err := s.db.QueryRowContext(ctx, `SELECT kind, title, mime_type FROM artifacts_view WHERE workspace_id = ? AND artifact_id = ?`, workspaceID, artifactID).Scan(&kind, &title, &mime); err != nil {
		return nil, fmt.Errorf("artifact %q not found", artifactID)
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT version, patch_format, content_or_patch, sha256, tainted, taint_sources
		FROM artifact_versions WHERE artifact_id = ? ORDER BY version ASC`, artifactID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ArtifactResult, 0)
	for rows.Next() {
		r := ArtifactResult{ArtifactID: artifactID, Kind: kind, Title: title, MimeType: mime}
		var taintedInt int
		var sourcesJSON string
		if err := rows.Scan(&r.Version, &r.PatchFormat, &r.Content, &r.SHA256, &taintedInt, &sourcesJSON); err != nil {
			return nil, err
		}
		r.Tainted = taintedInt == 1
		_ = json.Unmarshal([]byte(sourcesJSON), &r.TaintSources)
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListActiveLeases returns non-expired active leases in workspaceID.
func (s *Store) ListActiveLeases(ctx context.Context, workspaceID string) ([]core.LeaseSummary, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	_ = reapExpiredLeasesTx(ctx, tx, workspaceID)
	return loadActiveLeasesTx(ctx, tx, workspaceID)
}

// ListTaintLineage returns directed taint propagation edges.
func (s *Store) ListTaintLineage(ctx context.Context, workspaceID string) ([]TaintEdge, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT tl.derived_event_id, tl.source_event_id
		FROM taint_lineage tl
		JOIN events e ON e.event_id = tl.derived_event_id
		WHERE e.workspace_id = ?`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TaintEdge, 0)
	for rows.Next() {
		var edge TaintEdge
		if err := rows.Scan(&edge.DerivedEventID, &edge.SourceEventID); err == nil {
			out = append(out, edge)
		}
	}
	return out, rows.Err()
}

// ListWorkspaces returns sorted distinct workspace IDs recorded in events or
// user_workspaces, always including "default".
func (s *Store) ListWorkspaces(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT workspace_id FROM (
			SELECT workspace_id FROM events
			UNION
			SELECT workspace_id FROM user_workspaces
		) ORDER BY workspace_id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{"default": true}
	out := []string{"default"}
	for rows.Next() {
		var ws string
		if err := rows.Scan(&ws); err == nil && ws != "" && !seen[ws] {
			seen[ws] = true
			out = append(out, ws)
		}
	}
	return out, rows.Err()
}
