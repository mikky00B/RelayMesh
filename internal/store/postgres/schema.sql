CREATE TABLE IF NOT EXISTS tenants (
  workspace_id TEXT PRIMARY KEY,
  name         TEXT NOT NULL,
  e2e_enabled  BOOLEAN NOT NULL DEFAULT FALSE,
  created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS events (
  event_id        TEXT PRIMARY KEY,
  seq             BIGINT NOT NULL,
  workspace_id    TEXT NOT NULL,
  thread_id       TEXT,
  task_id         TEXT,
  trace_id        TEXT NOT NULL,
  causation_id    TEXT,
  correlation_id  TEXT,
  ts              TIMESTAMPTZ NOT NULL,
  hlc             TEXT NOT NULL,
  actor_kind      TEXT NOT NULL,
  actor_id        TEXT NOT NULL,
  actor_adapter   TEXT,
  trust_tier      TEXT NOT NULL,
  tainted         BOOLEAN NOT NULL DEFAULT FALSE,
  taint_sources   JSONB NOT NULL DEFAULT '[]'::jsonb,
  idempotency_key TEXT NOT NULL,
  schema_version  INTEGER NOT NULL DEFAULT 1,
  type            TEXT NOT NULL,
  payload         JSONB NOT NULL DEFAULT '{}'::jsonb,
  UNIQUE (workspace_id, seq),
  UNIQUE (workspace_id, idempotency_key)
);

CREATE INDEX IF NOT EXISTS idx_events_task_seq ON events (workspace_id, task_id, seq);
CREATE INDEX IF NOT EXISTS idx_events_hlc ON events (workspace_id, hlc);

CREATE TABLE IF NOT EXISTS tasks_view (
  task_id          TEXT PRIMARY KEY,
  workspace_id     TEXT NOT NULL,
  title            TEXT NOT NULL,
  state            TEXT NOT NULL,
  assigned_agent   TEXT,
  depends_on_json  JSONB NOT NULL DEFAULT '[]'::jsonb,
  contract_json    JSONB NOT NULL DEFAULT '{}'::jsonb,
  hop_count        INTEGER NOT NULL DEFAULT 0,
  turn_count       INTEGER NOT NULL DEFAULT 0,
  cost_usd         DOUBLE PRECISION NOT NULL DEFAULT 0.0,
  tainted          BOOLEAN NOT NULL DEFAULT FALSE,
  taint_sources    JSONB NOT NULL DEFAULT '[]'::jsonb,
  branch           TEXT,
  wake_status      TEXT NOT NULL DEFAULT '',
  wake_run_ref     TEXT NOT NULL DEFAULT '',
  wake_agent       TEXT NOT NULL DEFAULT '',
  wake_started_at  TIMESTAMPTZ,
  wake_ended_at    TIMESTAMPTZ,
  wake_duration_ms BIGINT NOT NULL DEFAULT 0,
  wake_error       TEXT NOT NULL DEFAULT '',
  wake_summary     TEXT NOT NULL DEFAULT '',
  updated_seq      BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS artifacts_view (
  artifact_id    TEXT PRIMARY KEY,
  workspace_id   TEXT NOT NULL,
  kind           TEXT NOT NULL,
  title          TEXT NOT NULL,
  latest_version INTEGER NOT NULL,
  mime_type      TEXT NOT NULL,
  tainted        BOOLEAN NOT NULL DEFAULT FALSE,
  taint_sources  JSONB NOT NULL DEFAULT '[]'::jsonb,
  updated_seq    BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS artifact_versions (
  artifact_id      TEXT NOT NULL,
  version          INTEGER NOT NULL,
  base_version     INTEGER,
  patch_format     TEXT NOT NULL,
  content_or_patch TEXT NOT NULL,
  sha256           TEXT NOT NULL,
  author_id        TEXT NOT NULL,
  tainted          BOOLEAN NOT NULL DEFAULT FALSE,
  taint_sources    JSONB NOT NULL DEFAULT '[]'::jsonb,
  created_seq      BIGINT NOT NULL,
  PRIMARY KEY (artifact_id, version)
);

CREATE TABLE IF NOT EXISTS leases_view (
  lease_id      TEXT PRIMARY KEY,
  workspace_id  TEXT NOT NULL,
  resource_uri  TEXT NOT NULL UNIQUE,
  holder_id     TEXT NOT NULL,
  task_id       TEXT NOT NULL,
  fencing_token BIGINT NOT NULL,
  expires_at    TIMESTAMPTZ NOT NULL
);

CREATE TABLE IF NOT EXISTS lease_fences (
  workspace_id TEXT NOT NULL,
  resource_uri TEXT NOT NULL,
  last_token   BIGINT NOT NULL DEFAULT 0,
  PRIMARY KEY (workspace_id, resource_uri)
);

CREATE TABLE IF NOT EXISTS agent_cursors (
  workspace_id  TEXT NOT NULL,
  agent_id      TEXT NOT NULL,
  last_seen_seq BIGINT NOT NULL DEFAULT 0,
  updated_at    TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (workspace_id, agent_id)
);

CREATE TABLE IF NOT EXISTS gates_view (
  gate_id         TEXT PRIMARY KEY,
  workspace_id    TEXT NOT NULL,
  task_id         TEXT NOT NULL,
  reason          TEXT NOT NULL,
  severity        TEXT NOT NULL,
  status          TEXT NOT NULL,
  context_summary TEXT NOT NULL,
  resolution_json JSONB,
  created_seq     BIGINT NOT NULL,
  resolved_seq    BIGINT
);

CREATE TABLE IF NOT EXISTS decisions_view (
  decision_id   TEXT PRIMARY KEY,
  workspace_id  TEXT NOT NULL,
  scope         TEXT NOT NULL,
  statement     TEXT NOT NULL,
  rationale     TEXT,
  supersedes_id TEXT,
  created_seq   BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS messages_view (
  message_id         TEXT PRIMARY KEY,
  workspace_id       TEXT NOT NULL,
  thread_id          TEXT NOT NULL,
  task_id            TEXT,
  author_id          TEXT NOT NULL,
  body               TEXT NOT NULL,
  mentions_json      JSONB NOT NULL DEFAULT '[]'::jsonb,
  artifact_refs_json JSONB NOT NULL DEFAULT '[]'::jsonb,
  tainted            BOOLEAN NOT NULL DEFAULT FALSE,
  created_seq        BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS taint_lineage (
  derived_event_id TEXT NOT NULL,
  source_event_id  TEXT NOT NULL,
  PRIMARY KEY (derived_event_id, source_event_id)
);

CREATE TABLE IF NOT EXISTS sync_cursors (
  peer_id         TEXT NOT NULL,
  workspace_id    TEXT NOT NULL,
  last_pushed_seq BIGINT NOT NULL DEFAULT 0,
  last_pulled_seq BIGINT NOT NULL DEFAULT 0,
  updated_at      TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (peer_id, workspace_id)
);
