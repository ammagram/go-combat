package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"jobflow/internal/model"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Postgres error codes, see https://www.postgresql.org/docs/current/errcodes-appendix.html
const (
	pgUniqueViolation           = "23505"
	pgInvalidTextRepresentation = "22P02"
)

const jobsPrimaryKey = "jobs_pkey"

const selectJob = `
SELECT j.id, j.type, j.payload, j.status, j.created_at, COALESCE(a.error, '')
FROM jobs j
LEFT JOIN LATERAL (
    SELECT error
    FROM job_attempts
    WHERE job_id = j.id
    ORDER BY attempt DESC
    LIMIT 1
) a ON true`

type PostgresJobRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresJobRepository(pool *pgxpool.Pool) *PostgresJobRepository {
	return &PostgresJobRepository{pool: pool}
}

func (r *PostgresJobRepository) Add(ctx context.Context, job model.JobModel) error {
	const query = `
INSERT INTO jobs (id, type, payload, status, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $5)`

	createdAt := job.CreatedAt.Truncate(time.Microsecond)

	_, err := r.pool.Exec(ctx, query, job.ID, job.Type, job.Payload, job.Status.String(), createdAt)
	if err != nil {
		if isPgError(err, pgUniqueViolation) && pgConstraint(err) == jobsPrimaryKey {
			return fmt.Errorf("job %q: %w", job.ID, ErrAlreadyExists)
		}
		return fmt.Errorf("add job %q: %w", job.ID, err)
	}

	return nil
}

func (r *PostgresJobRepository) Get(ctx context.Context, id string) (model.JobModel, error) {
	job, err := scanJob(r.pool.QueryRow(ctx, selectJob+` WHERE j.id = $1`, id))
	if err != nil {
		return model.JobModel{}, fmt.Errorf("get job %q: %w", id, translateNotFound(err))
	}

	return job, nil
}

func (r *PostgresJobRepository) Delete(ctx context.Context, id string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM jobs WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete job %q: %w", id, translateNotFound(err))
	}

	if tag.RowsAffected() == 0 {
		return fmt.Errorf("delete job %q: %w", id, ErrNotFound)
	}

	return nil
}

func (r *PostgresJobRepository) List(ctx context.Context) ([]model.JobModel, error) {
	return r.queryJobs(ctx, selectJob+` ORDER BY j.created_at, j.id`)
}

func (r *PostgresJobRepository) FindByType(ctx context.Context, jobType string) ([]model.JobModel, error) {
	return r.queryJobs(ctx, selectJob+` WHERE j.type = $1 ORDER BY j.created_at, j.id`, jobType)
}

func (r *PostgresJobRepository) queryJobs(ctx context.Context, query string, args ...any) ([]model.JobModel, error) {
	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query jobs: %w", err)
	}

	jobs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.JobModel, error) {
		return scanJob(row)
	})
	if err != nil {
		return nil, fmt.Errorf("scan jobs: %w", err)
	}

	return jobs, nil
}

func scanJob(row pgx.Row) (model.JobModel, error) {
	var (
		job    model.JobModel
		status string
	)

	err := row.Scan(&job.ID, &job.Type, &job.Payload, &status, &job.CreatedAt, &job.Err)
	if err != nil {
		return model.JobModel{}, err
	}

	job.Status, err = model.ParseJobStatus(status)
	if err != nil {
		return model.JobModel{}, err
	}

	return job, nil
}

func translateNotFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) || isPgError(err, pgInvalidTextRepresentation) {
		return ErrNotFound
	}
	return err
}

func isPgError(err error, code string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code
}

func pgConstraint(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.ConstraintName
	}
	return ""
}
