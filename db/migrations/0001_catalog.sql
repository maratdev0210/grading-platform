CREATE SCHEMA IF NOT EXISTS catalog;

-- Published task content is append-only. Opening or closing submissions is
-- tracked separately so changing availability never changes the test package.
CREATE TABLE catalog.task_versions (
    task_id TEXT NOT NULL CHECK (length(btrim(task_id)) > 0),
    version INTEGER NOT NULL CHECK (version > 0),
    title TEXT NOT NULL CHECK (length(btrim(title)) > 0),
    statement TEXT NOT NULL CHECK (length(btrim(statement)) > 0),
    language TEXT NOT NULL,
    compare_mode TEXT NOT NULL,
    wall_time_ms INTEGER NOT NULL CHECK (wall_time_ms > 0),
    memory_mib INTEGER NOT NULL CHECK (memory_mib > 0),
    output_bytes INTEGER NOT NULL CHECK (output_bytes > 0),
    source_sha256 BYTEA NOT NULL CHECK (octet_length(source_sha256) = 32),
    published_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (task_id, version)
);

CREATE TABLE catalog.task_acceptance (
    task_id TEXT NOT NULL,
    version INTEGER NOT NULL,
    accepting_submissions BOOLEAN NOT NULL,
    PRIMARY KEY (task_id, version),
    FOREIGN KEY (task_id, version)
        REFERENCES catalog.task_versions (task_id, version)
        ON DELETE RESTRICT
);

CREATE TABLE catalog.task_tests (
    task_id TEXT NOT NULL,
    version INTEGER NOT NULL,
    test_index INTEGER NOT NULL CHECK (test_index >= 0),
    test_id TEXT NOT NULL CHECK (length(btrim(test_id)) > 0),
    input TEXT NOT NULL,
    expected_output TEXT NOT NULL,
    required BOOLEAN NOT NULL,
    visible BOOLEAN NOT NULL,
    PRIMARY KEY (task_id, version, test_index),
    UNIQUE (task_id, version, test_id),
    FOREIGN KEY (task_id, version)
        REFERENCES catalog.task_versions (task_id, version)
        ON DELETE RESTRICT
);

CREATE FUNCTION catalog.reject_published_mutation() RETURNS TRIGGER
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'published task content is immutable';
END;
$$;

CREATE TRIGGER task_versions_immutable
BEFORE UPDATE OR DELETE ON catalog.task_versions
FOR EACH ROW EXECUTE FUNCTION catalog.reject_published_mutation();

CREATE TRIGGER task_tests_immutable
BEFORE UPDATE OR DELETE ON catalog.task_tests
FOR EACH ROW EXECUTE FUNCTION catalog.reject_published_mutation();
