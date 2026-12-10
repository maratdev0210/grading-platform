CREATE SCHEMA IF NOT EXISTS submissions;

CREATE TABLE submissions.users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username TEXT NOT NULL UNIQUE CHECK (length(btrim(username)) > 0),
    password_hash TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE submissions.sessions (
    token_hash BYTEA PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    user_id UUID NOT NULL REFERENCES submissions.users (id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    CHECK (expires_at > created_at)
);

CREATE INDEX sessions_by_user ON submissions.sessions (user_id);

-- The task reference is verified through the catalog API. There is no
-- cross-schema foreign key between independently owned services.
CREATE TABLE submissions.submissions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id UUID NOT NULL REFERENCES submissions.users (id) ON DELETE RESTRICT,
    task_id TEXT NOT NULL,
    task_version INTEGER NOT NULL CHECK (task_version > 0),
    language TEXT NOT NULL CHECK (language = 'python'),
    source TEXT NOT NULL CHECK (octet_length(source) BETWEEN 1 AND 65536),
    idempotency_key TEXT NOT NULL CHECK (length(idempotency_key) BETWEEN 1 AND 200),
    request_hash BYTEA NOT NULL CHECK (octet_length(request_hash) = 32),
    status TEXT NOT NULL DEFAULT 'queued'
        CHECK (status IN ('queued', 'running', 'completed', 'technical_error')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_id, idempotency_key)
);

CREATE INDEX submissions_by_owner ON submissions.submissions (owner_id, created_at DESC);

CREATE TABLE submissions.evaluation_runs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    submission_id UUID NOT NULL REFERENCES submissions.submissions (id) ON DELETE RESTRICT,
    attempt INTEGER NOT NULL DEFAULT 1 CHECK (attempt > 0),
    status TEXT NOT NULL DEFAULT 'queued'
        CHECK (status IN ('queued', 'running', 'completed', 'technical_error')),
    verdict TEXT CHECK (verdict IN
        ('accepted', 'wrong_answer', 'runtime_error', 'time_limit',
         'memory_limit', 'output_limit', 'technical_error')),
    score BOOLEAN,
    language_profile TEXT NOT NULL,
    image_digest TEXT,
    test_package_sha256 BYTEA CHECK
        (test_package_sha256 IS NULL OR octet_length(test_package_sha256) = 32),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    UNIQUE (submission_id, attempt)
);

CREATE INDEX runs_by_submission ON submissions.evaluation_runs (submission_id, created_at);

CREATE TABLE submissions.test_results (
    run_id UUID NOT NULL REFERENCES submissions.evaluation_runs (id) ON DELETE RESTRICT,
    test_index INTEGER NOT NULL CHECK (test_index >= 0),
    test_id TEXT NOT NULL,
    outcome TEXT NOT NULL CHECK (outcome IN
        ('passed', 'wrong_answer', 'runtime_error', 'time_limit',
         'memory_limit', 'output_limit', 'not_run')),
    duration_ms INTEGER CHECK (duration_ms IS NULL OR duration_ms >= 0),
    memory_peak_kib BIGINT CHECK (memory_peak_kib IS NULL OR memory_peak_kib >= 0),
    PRIMARY KEY (run_id, test_index)
);

CREATE TABLE submissions.outbox_events (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id UUID NOT NULL REFERENCES submissions.evaluation_runs (id) ON DELETE RESTRICT,
    event_type TEXT NOT NULL DEFAULT 'evaluate_submission',
    payload JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at TIMESTAMPTZ,
    publish_attempts INTEGER NOT NULL DEFAULT 0 CHECK (publish_attempts >= 0),
    UNIQUE (run_id, event_type)
);

CREATE INDEX pending_outbox_events ON submissions.outbox_events (created_at)
    WHERE published_at IS NULL;
