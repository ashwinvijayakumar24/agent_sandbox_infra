-- SandboxService sessions (docs/PLAN.md section 2.3). A session holds one claimed
-- sandbox; it expires when idle longer than its TTL, and the reaper then
-- drains the sandbox, so a crashed caller or API server cannot leak it.
CREATE TABLE IF NOT EXISTS sessions (
    id          text PRIMARY KEY,
    tenant      text NOT NULL,
    pool        text NOT NULL,
    sandbox_id  text NOT NULL,
    endpoint    text NOT NULL,
    ttl_s       double precision NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    expires_at  timestamptz NOT NULL,
    closed_at   timestamptz
);
CREATE INDEX IF NOT EXISTS sessions_open ON sessions (expires_at) WHERE closed_at IS NULL;
ALTER TABLE sandboxes ADD COLUMN IF NOT EXISTS session_id text;
-- Reuse outside runs (RunOnce reuse keys): a reserved sandbox stays reserved
-- until this time, extended on each use.
ALTER TABLE sandboxes ADD COLUMN IF NOT EXISTS reserved_until timestamptz;
