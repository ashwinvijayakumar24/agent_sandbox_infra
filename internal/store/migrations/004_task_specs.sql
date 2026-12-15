-- Content-addressed task specs. A replay task carries its whole recorded
-- episode (about 42 KB), and a 50,000-task run cycles through only 2,000
-- episodes, so storing the spec inline wrote each episode 25 times: about
-- 2 GB in one submit transaction, 76 s on PACE before any task could start.
-- New tasks store a reference to one shared copy; readers use
-- coalesce(t.spec, ts.body), so tasks written before this migration (inline
-- spec, no reference) still work.
CREATE TABLE IF NOT EXISTS task_specs (
    hash text PRIMARY KEY,   -- hex SHA-256 of the spec bytes as submitted
    body jsonb NOT NULL
);
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS spec_ref text REFERENCES task_specs(hash);
ALTER TABLE tasks ALTER COLUMN spec DROP NOT NULL;
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'tasks_spec_present'
                   AND conrelid = 'tasks'::regclass) THEN
        ALTER TABLE tasks ADD CONSTRAINT tasks_spec_present CHECK (spec IS NOT NULL OR spec_ref IS NOT NULL);
    END IF;
END $$;
