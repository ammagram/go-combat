-- +goose Up
ALTER TABLE
    job_attempts
ADD
    CONSTRAINT chk_job_attempts_attempt_positive CHECK (attempt > 0),
ADD
    CONSTRAINT chk_job_attempts_status CHECK (
        status IN ('running', 'succeeded', 'failed')
    ),
ADD
    CONSTRAINT chk_job_attempts_finished CHECK (
        (
            status = 'running'
            AND finished_at IS NULL
        )
        OR (
            status <> 'running'
            AND finished_at IS NOT NULL
            AND finished_at >= started_at
        )
    ),
ADD
    CONSTRAINT chk_job_attempts_error CHECK (
        (
            status = 'failed'
            AND error IS NOT NULL
            AND error <> ''
        )
        OR (
            status <> 'failed'
            AND error IS NULL
        )
    );

-- +goose Down
ALTER TABLE
    job_attempts DROP CONSTRAINT IF EXISTS chk_job_attempts_error,
    DROP CONSTRAINT IF EXISTS chk_job_attempts_finished,
    DROP CONSTRAINT IF EXISTS chk_job_attempts_status,
    DROP CONSTRAINT IF EXISTS chk_job_attempts_attempt_positive;