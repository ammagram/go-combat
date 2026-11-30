-- +goose Up
CREATE INDEX idx_jobs_status ON jobs (status);

CREATE INDEX idx_jobs_created_at_id ON jobs (created_at, id);

CREATE INDEX idx_jobs_type_created_at_id ON jobs (type, created_at, id);

CREATE UNIQUE INDEX uq_job_attempts_one_running ON job_attempts (job_id)
WHERE
    status = 'running';

-- +goose Down
DROP INDEX IF EXISTS uq_job_attempts_one_running;

DROP INDEX IF EXISTS idx_jobs_type_created_at_id;

DROP INDEX IF EXISTS idx_jobs_created_at_id;

DROP INDEX IF EXISTS idx_jobs_status;