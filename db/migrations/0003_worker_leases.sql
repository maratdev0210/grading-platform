ALTER TABLE submissions.evaluation_runs
    ADD COLUMN lease_token UUID,
    ADD COLUMN lease_until TIMESTAMPTZ,
    ADD CONSTRAINT evaluation_run_lease_pair
        CHECK ((lease_token IS NULL) = (lease_until IS NULL));

CREATE INDEX expired_evaluation_run_leases
    ON submissions.evaluation_runs (lease_until)
    WHERE status = 'running';
