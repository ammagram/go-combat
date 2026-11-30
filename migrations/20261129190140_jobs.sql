-- +goose Up
CREATE TABLE jobs (
    id uuid PRIMARY KEY,
    type text NOT NULL,
    payload bytea NOT NULL,
    status text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chk_jobs_type_length CHECK (
        char_length(trim(type)) >= 2
        AND char_length(type) <= 50
    ),
    CONSTRAINT chk_jobs_payload_size CHECK (
        octet_length(payload) BETWEEN 1
        AND 65536
    ),
    CONSTRAINT chk_jobs_status CHECK (
        status IN ('created', 'waiting', 'running', 'done')
    )
);

-- +goose Down
DROP TABLE IF EXISTS jobs;