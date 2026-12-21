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
	"time"

	_ "modernc.org/sqlite"

	"github.com/mikky00B/RelayMesh/internal/core"
)

//go:embed schema.sql
var schemaSQL string

// Store implements the RelayMesh event-sourced Blackboard backed by pure-Go SQLite (WAL mode).
type Store struct {
	db    *sql.DB
	clock *core.Clock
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

	return &Store{
		db:    db,
		clock: core.NewClock(nodeID),
	}, nil
}

// Close closes the underlying SQLite database handle.
func (s *Store) Close() error {
	return s.db.Close()
}

// Append writes an immutable EventEnvelope inside a BEGIN IMMEDIATE transaction,
// enforcing per-workspace idempotency and monotonic seq allocation.
func (s *Store) Append(ctx context.Context, env core.EventEnvelope) (core.EventEnvelope, error) {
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

	case core.EventDecisionPinned:
		var p core.DecisionPinnedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO decisions_view (decision_id, workspace_id, scope, statement, rationale, supersedes_id, created_seq)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			p.DecisionID, env.WorkspaceID, p.Scope, p.Statement, nullStr(p.Rationale), nullStr(p.SupersedesID), env.Seq,
		)
		return err

	case core.EventMessagePosted:
		var p core.MessagePostedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		mentionsJSON, _ := json.Marshal(p.Mentions)
		refsJSON, _ := json.Marshal(p.ArtifactRefs)
		_, err := tx.ExecContext(ctx, `
			INSERT INTO messages_view (message_id, workspace_id, thread_id, task_id, author_id, body, mentions_json, artifact_refs_json, tainted, created_seq)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.MessageID, env.WorkspaceID, p.ThreadID, nullStr(p.TaskID), env.Actor.ID, p.Body,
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
	if _, err := s.appendTx(ctx, tx, core.EventEnvelope{
		WorkspaceID:    workspaceID,
		TaskID:         taskID,
		Actor:          core.Actor{Kind: core.ActorAgent, ID: agentID, TrustTier: tier},
		IdempotencyKey: startIdem,
		Type:           core.EventTaskStarted,
		Payload:        startPayload,
	}); err != nil {
		return core.LeaseAcquiredPayload{}, err
	}

	if err := tx.Commit(); err != nil {
		return core.LeaseAcquiredPayload{}, err
	}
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
	if _, err := s.appendTx(ctx, tx, core.EventEnvelope{
		WorkspaceID:    workspaceID,
		TaskID:         taskID,
		Actor:          core.Actor{Kind: core.ActorAgent, ID: holderID, TrustTier: core.TrustT1Sandboxed},
		IdempotencyKey: idempotencyKey,
		Type:           core.EventLeaseReleased,
		Payload:        payload,
	}); err != nil {
		return err
	}
	return tx.Commit()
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
		if _, err := s.appendTx(ctx, tx, core.EventEnvelope{
			EventID:        eventID,
			WorkspaceID:    p.WorkspaceID,
			TaskID:         p.TaskID,
			Actor:          p.Actor,
			Taint:          taint,
			IdempotencyKey: p.IdempotencyKey,
			Type:           core.EventArtifactCreated,
			Payload:        payload,
		}); err != nil {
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
	if _, err := s.appendTx(ctx, tx, core.EventEnvelope{
		EventID:        eventID,
		WorkspaceID:    p.WorkspaceID,
		TaskID:         p.TaskID,
		Actor:          p.Actor,
		Taint:          taint,
		IdempotencyKey: p.IdempotencyKey,
		Type:           core.EventArtifactPatched,
		Payload:        payload,
	}); err != nil {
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
		if _, err := s.appendTx(ctx, tx, core.EventEnvelope{
			EventID:        eventID,
			WorkspaceID:    p.WorkspaceID,
			TaskID:         p.TaskID,
			Actor:          core.Actor{Kind: core.ActorSystem, ID: "system:policy", TrustTier: core.TrustT1Sandboxed},
			Taint:          effectiveTaint,
			IdempotencyKey: p.IdempotencyKey,
			Type:           core.EventGateTriggered,
			Payload:        gatePayload,
		}); err != nil {
			return HandoffResult{}, err
		}
		if err := tx.Commit(); err != nil {
			return HandoffResult{}, err
		}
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
	if _, err := s.appendTx(ctx, tx, core.EventEnvelope{
		EventID:        eventID,
		WorkspaceID:    p.WorkspaceID,
		TaskID:         p.TaskID,
		Actor:          core.Actor{Kind: core.ActorAgent, ID: p.FromAgent, TrustTier: p.ActorTier},
		Taint:          effectiveTaint,
		IdempotencyKey: p.IdempotencyKey,
		Type:           core.EventTaskHandoffRequested,
		Payload:        handoffPayload,
	}); err != nil {
		return HandoffResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return HandoffResult{}, err
	}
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
		Mentions:     p.Mentions,
		ArtifactRefs: p.ArtifactRefs,
	})
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := s.appendTx(ctx, tx, core.EventEnvelope{
		EventID:        eventID,
		WorkspaceID:    p.WorkspaceID,
		ThreadID:       p.ThreadID,
		TaskID:         p.TaskID,
		Actor:          core.Actor{Kind: core.ActorAgent, ID: p.AuthorID, TrustTier: p.TrustTier},
		Taint:          taint,
		IdempotencyKey: p.IdempotencyKey,
		Type:           core.EventMessagePosted,
		Payload:        payload,
	}); err != nil {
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
		if _, err := s.appendTx(ctx, tx, core.EventEnvelope{
			WorkspaceID:    p.WorkspaceID,
			ThreadID:       p.ThreadID,
			TaskID:         p.TaskID,
			Actor:          core.Actor{Kind: core.ActorAgent, ID: p.AuthorID, TrustTier: p.TrustTier},
			Taint:          taint,
			IdempotencyKey: decIdem,
			Type:           core.EventDecisionPinned,
			Payload:        dp,
		}); err != nil {
			return "", err
		}
	}

	if err := tx.Commit(); err != nil {
		return "", err
	}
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
	var contractJSON string
	var taintedInt int
	err := tx.QueryRowContext(ctx, `
		SELECT task_id, title, state, assigned_agent, hop_count, turn_count, tainted, contract_json
		FROM tasks_view WHERE task_id = ? AND workspace_id = ?`,
		taskID, workspaceID,
	).Scan(&ts.TaskID, &ts.Title, &ts.State, &assigned, &ts.HopCount, &ts.TurnCount, &taintedInt, &contractJSON)
	if err != nil {
		return nil, err
	}
	ts.AssignedAgent = assigned.String
	ts.Tainted = taintedInt == 1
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
