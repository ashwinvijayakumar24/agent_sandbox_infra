-- In-run sandbox reuse (docs/PLAN.md section 2.5, benchmark arm 3). Off unless a
-- run sets reuse_max > 0: then a sandbox may serve up to reuse_max tasks of
-- that one run, with a sandboxd Reset between tasks.
ALTER TABLE runs ADD COLUMN IF NOT EXISTS reuse_max int NOT NULL DEFAULT 0;
ALTER TABLE sandboxes ADD COLUMN IF NOT EXISTS reserved_run text;
ALTER TABLE sandboxes ADD COLUMN IF NOT EXISTS uses int NOT NULL DEFAULT 0;
ALTER TABLE sandboxes DROP CONSTRAINT IF EXISTS sandboxes_state_check;
ALTER TABLE sandboxes ADD CONSTRAINT sandboxes_state_check
    CHECK (state IN ('creating','warm','claimed','resetting','draining','dead'));
CREATE INDEX IF NOT EXISTS sandboxes_reserved ON sandboxes (reserved_run) WHERE state = 'warm' AND reserved_run IS NOT NULL;
