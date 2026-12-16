-- Schema for the control plane. Postgres holds all work; backends only
-- provide capacity. See docs/PLAN.md sections 2.2 and 2.4.

CREATE TABLE IF NOT EXISTS runs (
    id                text PRIMARY KEY,
    client_request_id text UNIQUE,
    tenant            text NOT NULL,
    kind              text NOT NULL CHECK (kind IN ('eval', 'rl', 'bench')),
    priority          int  NOT NULL DEFAULT 0,      -- higher runs first within a tenant
    pool              text NOT NULL,                -- sandbox pool the tasks run in
    spec              jsonb NOT NULL DEFAULT '{}',
    max_concurrent    int  NOT NULL DEFAULT 0,      -- 0 = no per-run cap
    infra_retries     int  NOT NULL DEFAULT 3,
    heartbeat_s       double precision NOT NULL DEFAULT 15,
    task_timeout_s    double precision NOT NULL DEFAULT 600,
    status            text NOT NULL DEFAULT 'RUNNING',
    next_seq          bigint NOT NULL DEFAULT 0,    -- streaming cursor allocator
    n_tasks           int  NOT NULL DEFAULT 0,
    created_at        timestamptz NOT NULL DEFAULT now(),
    finished_at       timestamptz
);

CREATE TABLE IF NOT EXISTS tenants (
    id             text PRIMARY KEY,
    weight         double precision NOT NULL DEFAULT 1,
    max_concurrent int NOT NULL DEFAULT 0          -- 0 = no tenant cap
);

CREATE TABLE IF NOT EXISTS tasks (
    id              text PRIMARY KEY,
    run_id          text NOT NULL REFERENCES runs(id),
    idx             int  NOT NULL,
    tenant          text NOT NULL,
    priority        int  NOT NULL,
    pool            text NOT NULL,
    spec            jsonb NOT NULL,
    state           text NOT NULL DEFAULT 'PENDING'
                    CHECK (state IN ('PENDING','ASSIGNED','RUNNING','SUCCEEDED','FAILED','ERRORED','TIMED_OUT','CANCELLED')),
    current_attempt int  NOT NULL DEFAULT 0,       -- the fencing token
    infra_failures  int  NOT NULL DEFAULT 0,
    created_at      timestamptz NOT NULL DEFAULT now(),
    queued_at       timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (run_id, idx)
);
CREATE INDEX IF NOT EXISTS tasks_pending ON tasks (tenant, priority DESC, queued_at) WHERE state = 'PENDING';
CREATE INDEX IF NOT EXISTS tasks_run_state ON tasks (run_id, state);

CREATE TABLE IF NOT EXISTS workers (
    id           text PRIMARY KEY,
    node         text NOT NULL,
    capacity     int  NOT NULL,
    heartbeat_at timestamptz NOT NULL DEFAULT now(),
    started_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS agents (           -- node agents / pool managers
    id           text PRIMARY KEY,
    backend      text NOT NULL,
    pool         text NOT NULL,
    node         text NOT NULL,
    heartbeat_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS sandboxes (
    id          text PRIMARY KEY,
    agent_id    text NOT NULL,
    backend     text NOT NULL,
    pool        text NOT NULL,
    node        text NOT NULL,
    state       text NOT NULL CHECK (state IN ('creating','warm','claimed','draining','dead')),
    endpoint    text NOT NULL DEFAULT '',
    task_id     text,
    attempt     int,
    created_at  timestamptz NOT NULL DEFAULT now(),
    ready_at    timestamptz,
    claimed_at  timestamptz,
    released_at timestamptz,
    create_s    double precision
);
CREATE INDEX IF NOT EXISTS sandboxes_warm ON sandboxes (pool, ready_at) WHERE state = 'warm';
CREATE INDEX IF NOT EXISTS sandboxes_agent ON sandboxes (agent_id, state);

CREATE TABLE IF NOT EXISTS attempts (
    task_id          text NOT NULL REFERENCES tasks(id),
    attempt          int  NOT NULL,
    worker_id        text NOT NULL,
    sandbox_id       text NOT NULL,
    state            text NOT NULL CHECK (state IN ('ASSIGNED','RUNNING','COMMITTED','LOST','INFRA_FAILED','SUPERSEDED')),
    lease_expires_at timestamptz NOT NULL,
    failure          text,
    assigned_at      timestamptz NOT NULL DEFAULT now(),
    started_at       timestamptz,
    finished_at      timestamptz,
    timings          jsonb,
    PRIMARY KEY (task_id, attempt)
);
CREATE INDEX IF NOT EXISTS attempts_worker ON attempts (worker_id) WHERE state IN ('ASSIGNED', 'RUNNING');
CREATE INDEX IF NOT EXISTS attempts_lease ON attempts (lease_expires_at) WHERE state IN ('ASSIGNED', 'RUNNING');

CREATE TABLE IF NOT EXISTS results (
    task_id    text PRIMARY KEY REFERENCES tasks(id),   -- one result per task, ever
    run_id     text NOT NULL,
    seq        bigint NOT NULL,
    attempt    int  NOT NULL,
    state      text NOT NULL,
    score      double precision,
    output     jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (run_id, seq)
);

-- Every commit rejected by the fencing check is recorded, so none is lost silently.
CREATE TABLE IF NOT EXISTS rejected_commits (
    task_id    text NOT NULL,
    attempt    int  NOT NULL,
    reason     text NOT NULL,
    at         timestamptz NOT NULL DEFAULT now()
);
