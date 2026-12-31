-- Prep draft generations remember how many Claude-written prep drafts an
-- athlete received in a local day, so the provider is called at most that many
-- times (spec 051, part 3). The row holds no request text, no target, and no
-- draft; it exists for the limit and for operational counts. Drafts the
-- service's own engine writes are never recorded here.
CREATE TABLE IF NOT EXISTS prep_draft_generations (
    id              UUID PRIMARY KEY,
    user_id         UUID NOT NULL REFERENCES auth.users(id) ON DELETE CASCADE,
    local_date      DATE NOT NULL,
    status          TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'succeeded', 'failed')),
    model           TEXT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at    TIMESTAMPTZ
);

-- The daily count reads one athlete, one local date, by status.
CREATE INDEX IF NOT EXISTS ix_prep_draft_generations_user_date
    ON prep_draft_generations(user_id, local_date, status);

-- The Go API is the sole application-data path: RLS on, the Data API roles
-- revoked, and the runtime role given DML through its policy (migration 044).
SELECT gym_pulse_private.secure_table('public.prep_draft_generations');
