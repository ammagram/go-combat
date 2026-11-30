package repository

import (
	"context"
	"fmt"

	"jobflow/internal/model"

	"github.com/jackc/pgx/v5"
)

const (
	attemptRunning   = "running"
	attemptSucceeded = "succeeded"
	attemptFailed    = "failed"
)

func (r *PostgresJobRepository) StartJob(ctx context.Context, id string) (model.JobModel, error) {
	var started model.JobModel

	err := r.inTx(ctx, func(tx pgx.Tx) error {
		job, err := lockJob(ctx, tx, id)
		if err != nil {
			return err
		}

		if err := job.Start(); err != nil {
			return err
		}

		if err := updateStatus(ctx, tx, job); err != nil {
			return err
		}

		const insertAttempt = `
			INSERT INTO job_attempts (job_id, attempt, status)
			SELECT $1, COALESCE(MAX(attempt), 0) + 1, $2
			FROM job_attempts
			WHERE job_id = $1
		`

		if _, err := tx.Exec(ctx, insertAttempt, id, attemptRunning); err != nil {
			return fmt.Errorf("insert attempt: %w", err)
		}

		started = job
		return nil
	})
	if err != nil {
		return model.JobModel{}, fmt.Errorf("start job %q: %w", id, err)
	}

	return started, nil
}

func (r *PostgresJobRepository) FinishJob(ctx context.Context, id string, workErr error) (model.JobModel, error) {
	var finished model.JobModel

	err := r.inTx(ctx, func(tx pgx.Tx) error {
		job, err := lockJob(ctx, tx, id)
		if err != nil {
			return err
		}

		var (
			attemptStatus = attemptSucceeded
			attemptErr    *string
		)

		if workErr != nil {
			err = job.Fail(workErr)
			attemptStatus = attemptFailed
			attemptErr = &job.Err
		} else {
			err = job.Complete()
		}
		if err != nil {
			return err
		}

		if err := updateStatus(ctx, tx, job); err != nil {
			return err
		}

		const closeAttempt = `
			UPDATE job_attempts
			SET status = $2, error = $3, finished_at = now()
			WHERE job_id = $1 AND status = 'running'
		`

		tag, err := tx.Exec(ctx, closeAttempt, id, attemptStatus, attemptErr)
		if err != nil {
			return fmt.Errorf("close attempt: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("close attempt: %d running attempts: %w", tag.RowsAffected(), ErrNotFound)
		}

		finished = job
		return nil
	})
	if err != nil {
		return model.JobModel{}, fmt.Errorf("finish job %q: %w", id, err)
	}

	return finished, nil
}

func (r *PostgresJobRepository) inTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	if err := fn(tx); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	return nil
}

func lockJob(ctx context.Context, tx pgx.Tx, id string) (model.JobModel, error) {
	const query = `
		SELECT id, type, payload, status, created_at, ''
		FROM jobs
		WHERE id = $1
		FOR UPDATE
	`

	job, err := scanJob(tx.QueryRow(ctx, query, id))
	if err != nil {
		return model.JobModel{}, fmt.Errorf("lock job: %w", translateNotFound(err))
	}

	return job, nil
}

func updateStatus(ctx context.Context, tx pgx.Tx, job model.JobModel) error {
	const query = `UPDATE jobs SET status = $2, updated_at = now() WHERE id = $1`

	if _, err := tx.Exec(ctx, query, job.ID, job.Status.String()); err != nil {
		return fmt.Errorf("update status: %w", err)
	}

	return nil
}
