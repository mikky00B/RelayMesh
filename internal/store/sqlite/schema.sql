CREATE TABLE IF NOT EXISTS events (
  event_id        TEXT PRIMARY KEY,
  seq             INTEGER NOT NULL,
  workspace_id    TEXT NOT NULL,
  thread_id       TEXT,
  task_id         TEXT,
  trace_id        TEXT NOT NULL,
  causation_id    TEXT,
  correlation_id  TEXT,
  ts              TEXT NOT NULL,
  hlc             TEXT NOT NULL,
  actor_kind      TEXT NOT NULL,
  actor_id        TEXT NOT NULL,
  actor_adapter   TEXT,
  trust_tier      TEXT NOT NULL,
  tainted         INTEGER NOT NULL DEFAULT 0,
  taint_sources   TEXT NOT NULL DEFAULT '[]',
  idempotency_key TEXT NOT NULL,
  schema_version  INTEGER NOT NULL DEFAULT 1,
  type            TEXT NOT NULL,
  payload         TEXT NOT NULL,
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
  depends_on_json  TEXT NOT NULL DEFAULT '[]',
  contract_json    TEXT NOT NULL,
  hop_count        INTEGER NOT NULL DEFAULT 0,
  turn_count       INTEGER NOT NULL DEFAULT 0,
  cost_usd         REAL NOT NULL DEFAULT 0.0,
  tainted          INTEGER NOT NULL DEFAULT 0,
  taint_sources    TEXT NOT NULL DEFAULT '[]',
  branch           TEXT,
  wake_status      TEXT NOT NULL DEFAULT '',
  wake_run_ref     TEXT NOT NULL DEFAULT '',
  wake_duration_ms INTEGER NOT NULL DEFAULT 0,
  wake_summary     TEXT NOT NULL DEFAULT '',
  updated_seq      INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS artifacts_view (
  artifact_id    TEXT PRIMARY KEY,
  workspace_id   TEXT NOT NULL,
  kind           TEXT NOT NULL,
  title          TEXT NOT NULL,
  latest_version INTEGER NOT NULL,
  mime_type      TEXT NOT NULL,
  tainted        INTEGER NOT NULL DEFAULT 0,
  taint_sources  TEXT NOT NULL DEFAULT '[]',
  updated_seq    INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS artifact_versions (
  artifact_id      TEXT NOT NULL,
  version          INTEGER NOT NULL,
  base_version     INTEGER,
  patch_format     TEXT NOT NULL,
  content_or_patch TEXT NOT NULL,
  sha256           TEXT NOT NULL,
  author_id        TEXT NOT NULL,
  tainted          INTEGER NOT NULL DEFAULT 0,
  taint_sources    TEXT NOT NULL DEFAULT '[]',
  created_seq      INTEGER NOT NULL,
  PRIMARY KEY (artifact_id, version)
);

CREATE TABLE IF NOT EXISTS leases_view (
  lease_id      TEXT PRIMARY KEY,
  workspace_id  TEXT NOT NULL,
  resource_uri  TEXT NOT NULL UNIQUE,
  holder_id     TEXT NOT NULL,
  task_id       TEXT NOT NULL,
  fencing_token INTEGER NOT NULL,
  expires_at    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS lease_fences (
  workspace_id  TEXT NOT NULL,
  resource_uri  TEXT NOT NULL,
  last_token    INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (workspace_id, resource_uri)
);

CREATE TABLE IF NOT EXISTS agent_cursors (
  workspace_id  TEXT NOT NULL,
  agent_id      TEXT NOT NULL,
  last_seen_seq INTEGER NOT NULL DEFAULT 0,
  updated_at    TEXT NOT NULL,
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
  resolution_json TEXT,
  created_seq     INTEGER NOT NULL,
  resolved_seq    INTEGER
);

CREATE TABLE IF NOT EXISTS decisions_view (
  decision_id   TEXT PRIMARY KEY,
  workspace_id  TEXT NOT NULL,
  scope         TEXT NOT NULL,
  statement     TEXT NOT NULL,
  rationale     TEXT,
  supersedes_id TEXT,
  created_seq   INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS messages_view (
  message_id         TEXT PRIMARY KEY,
  workspace_id       TEXT NOT NULL,
  thread_id          TEXT NOT NULL,
  task_id            TEXT,
  author_id          TEXT NOT NULL,
  body               TEXT NOT NULL,
  lane               TEXT NOT NULL DEFAULT '',
  mentions_json      TEXT NOT NULL DEFAULT '[]',
  artifact_refs_json TEXT NOT NULL DEFAULT '[]',
  tainted            INTEGER NOT NULL DEFAULT 0,
  created_seq        INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS taint_lineage (
  derived_event_id TEXT NOT NULL,
  source_event_id  TEXT NOT NULL,
  PRIMARY KEY (derived_event_id, source_event_id)
);

CREATE TABLE IF NOT EXISTS sync_cursors (
  peer_id         TEXT NOT NULL,
  workspace_id    TEXT NOT NULL,
  last_pushed_seq INTEGER NOT NULL DEFAULT 0,
  last_pulled_seq INTEGER NOT NULL DEFAULT 0,
  updated_at      TEXT NOT NULL,
  PRIMARY KEY (peer_id, workspace_id)
);

CREATE TABLE IF NOT EXISTS users (
  user_id       TEXT PRIMARY KEY,
  email         TEXT NOT NULL UNIQUE,
  display_name  TEXT NOT NULL DEFAULT '',
  role          TEXT NOT NULL DEFAULT 'member',
  created_at    TEXT NOT NULL,
  last_login_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS user_workspaces (
  workspace_id  TEXT PRIMARY KEY,
  owner_user_id TEXT NOT NULL,
  name          TEXT NOT NULL,
  created_at    TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_user_workspaces_owner ON user_workspaces (owner_user_id);

CREATE TABLE IF NOT EXISTS auth_challenges (
  challenge_id     TEXT PRIMARY KEY,
  email            TEXT NOT NULL,
  otp_hash         TEXT NOT NULL,
  magic_token_hash TEXT NOT NULL UNIQUE,
  expires_at       TEXT NOT NULL,
  attempts         INTEGER NOT NULL DEFAULT 0,
  consumed_at      TEXT,
  created_at       TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_auth_challenges_email ON auth_challenges (email, created_at);

CREATE TABLE IF NOT EXISTS workspace_agents (
  workspace_id      TEXT NOT NULL,
  agent_id          TEXT NOT NULL,
  display_name      TEXT NOT NULL,
  driver            TEXT NOT NULL,
  wake_mode         TEXT NOT NULL,
  trust_tier        TEXT NOT NULL,
  role_prompt       TEXT NOT NULL DEFAULT '',
  capabilities_json TEXT NOT NULL DEFAULT '[]',
  command           TEXT NOT NULL DEFAULT '',
  webhook_url       TEXT NOT NULL DEFAULT '',
  is_manager        INTEGER NOT NULL DEFAULT 0,
  created_at        TEXT NOT NULL,
  PRIMARY KEY (workspace_id, agent_id)
);

CREATE TABLE IF NOT EXISTS user_devices (
  device_id     TEXT PRIMARY KEY,
  owner_user_id TEXT NOT NULL,
  pubkey_b64    TEXT NOT NULL,
  label         TEXT NOT NULL DEFAULT '',
  created_at    TEXT NOT NULL,
  last_used_at  TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_user_devices_owner ON user_devices (owner_user_id);

CREATE TABLE IF NOT EXISTS workspace_tokens (
  token_id      TEXT PRIMARY KEY,
  workspace_id  TEXT NOT NULL,
  owner_user_id TEXT NOT NULL,
  name          TEXT NOT NULL,
  token_prefix  TEXT NOT NULL,
  token_hash    TEXT NOT NULL UNIQUE,
  created_at    TEXT NOT NULL,
  last_used_at  TEXT
);

CREATE INDEX IF NOT EXISTS idx_workspace_tokens_ws ON workspace_tokens (workspace_id);

CREATE TABLE IF NOT EXISTS oauth_clients (
  client_id          TEXT PRIMARY KEY,
  client_name        TEXT NOT NULL DEFAULT '',
  redirect_uris_json TEXT NOT NULL,
  created_at         TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS oauth_tokens (
  token_hash   TEXT PRIMARY KEY,
  token_kind   TEXT NOT NULL,
  client_id    TEXT NOT NULL,
  user_id      TEXT NOT NULL,
  workspace_id TEXT NOT NULL DEFAULT '',
  resource     TEXT NOT NULL,
  scopes_json  TEXT NOT NULL,
  expires_at   TEXT NOT NULL,
  created_at   TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_oauth_tokens_client ON oauth_tokens (client_id);

CREATE TABLE IF NOT EXISTS queued_briefs (
  brief_id       TEXT PRIMARY KEY,
  workspace_id   TEXT NOT NULL,
  task_id        TEXT NOT NULL,
  agent_id       TEXT NOT NULL,
  prompt_stub    TEXT NOT NULL,
  brief_markdown TEXT NOT NULL DEFAULT '',
  created_at     TEXT NOT NULL,
  acked          INTEGER NOT NULL DEFAULT 0,
  acked_at       TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_queued_briefs_agent ON queued_briefs (agent_id, acked);

CREATE TABLE IF NOT EXISTS workspace_members (
  workspace_id TEXT NOT NULL,
  user_id      TEXT NOT NULL,
  email        TEXT NOT NULL,
  role         TEXT NOT NULL,
  invited_by   TEXT NOT NULL DEFAULT '',
  created_at   TEXT NOT NULL,
  PRIMARY KEY (workspace_id, user_id)
);

CREATE INDEX IF NOT EXISTS idx_workspace_members_user ON workspace_members (user_id);

CREATE TABLE IF NOT EXISTS workspace_invites (
  invite_id    TEXT PRIMARY KEY,
  workspace_id TEXT NOT NULL,
  email        TEXT NOT NULL,
  role         TEXT NOT NULL,
  invited_by   TEXT NOT NULL,
  created_at   TEXT NOT NULL,
  accepted_at  TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_workspace_invites_email ON workspace_invites (email);

CREATE TABLE IF NOT EXISTS workspace_audit_log (
  audit_id     TEXT PRIMARY KEY,
  workspace_id TEXT NOT NULL,
  actor_id     TEXT NOT NULL,
  actor_email  TEXT NOT NULL DEFAULT '',
  action       TEXT NOT NULL,
  target       TEXT NOT NULL DEFAULT '',
  detail       TEXT NOT NULL DEFAULT '',
  created_at   TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_workspace_audit_ws ON workspace_audit_log (workspace_id, created_at);
