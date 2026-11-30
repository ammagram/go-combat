package repository

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"jobflow/internal/database"
	"jobflow/internal/model"
	"jobflow/internal/service"

	"github.com/jackc/pgx/v5/pgxpool"
)

var _ service.JobRepository = (*PostgresJobRepository)(nil)

const (
	pgJobID1 = "11111111-1111-1111-1111-111111111111"
	pgJobID2 = "22222222-2222-2222-2222-222222222222"
	pgJobID3 = "33333333-3333-3333-3333-333333333333"
)

func newPostgresRepo(t *testing.T) (*PostgresJobRepository, *pgxpool.Pool) {
	t.Helper()

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}

	ctx := context.Background()

	pool, err := database.NewPool(ctx, dsn)
	if err != nil {
		t.Fatalf("NewPool() error: %v", err)
	}
	t.Cleanup(pool.Close)

	if _, err := pool.Exec(ctx, `TRUNCATE jobs CASCADE`); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	return NewPostgresJobRepository(pool), pool
}

func newWaitingJob(t *testing.T, id, jobType string, createdAt time.Time) model.JobModel {
	t.Helper()

	job := model.NewJob(id, jobType, []byte("payload"))
	job.CreatedAt = createdAt

	if err := job.Enqueue(); err != nil {
		t.Fatalf("Enqueue() error: %v", err)
	}

	return job
}

func mustAdd(t *testing.T, repo *PostgresJobRepository, jobs ...model.JobModel) {
	t.Helper()

	for _, job := range jobs {
		if err := repo.Add(context.Background(), job); err != nil {
			t.Fatalf("Add(%q) error: %v", job.ID, err)
		}
	}
}

func countAttempts(t *testing.T, pool *pgxpool.Pool, jobID string) int {
	t.Helper()

	var n int
	err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM job_attempts WHERE job_id = $1`, jobID).Scan(&n)
	if err != nil {
		t.Fatalf("count attempts: %v", err)
	}

	return n
}

func TestPostgresRepository_AddGet(t *testing.T) {
	// Arrange
	repo, _ := newPostgresRepo(t)
	want := newWaitingJob(t, pgJobID1, "email", time.Now())

	// Act
	mustAdd(t, repo, want)
	got, err := repo.Get(context.Background(), want.ID)

	// Assert
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}
	if got.ID != want.ID || got.Type != want.Type || got.Status != want.Status || string(got.Payload) != string(want.Payload) {
		t.Errorf("Get() = %+v, want %+v", got, want)
	}
	if !got.CreatedAt.Equal(want.CreatedAt.Truncate(time.Microsecond)) {
		t.Errorf("CreatedAt = %v, want %v", got.CreatedAt, want.CreatedAt)
	}
}

func TestPostgresRepository_AddDuplicate(t *testing.T) {
	// Arrange
	repo, _ := newPostgresRepo(t)
	job := newWaitingJob(t, pgJobID1, "email", time.Now())
	mustAdd(t, repo, job)

	// Act
	err := repo.Add(context.Background(), job)

	// Assert
	if !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("Add() error = %v, want %v", err, ErrAlreadyExists)
	}
}

func TestPostgresRepository_GetNotFound(t *testing.T) {
	repo, _ := newPostgresRepo(t)

	tests := []struct {
		name string
		id   string
	}{
		{name: "missing uuid", id: pgJobID1},
		{name: "not a uuid", id: "job-1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			_, err := repo.Get(context.Background(), tt.id)

			// Assert
			if !errors.Is(err, ErrNotFound) {
				t.Fatalf("Get() error = %v, want %v", err, ErrNotFound)
			}
		})
	}
}

func TestPostgresRepository_Delete(t *testing.T) {
	// Arrange
	repo, _ := newPostgresRepo(t)
	mustAdd(t, repo, newWaitingJob(t, pgJobID1, "email", time.Now()))

	// Act
	errExisting := repo.Delete(context.Background(), pgJobID1)
	errMissing := repo.Delete(context.Background(), pgJobID1)

	// Assert
	if errExisting != nil {
		t.Fatalf("Delete(existing) error: %v", errExisting)
	}
	if !errors.Is(errMissing, ErrNotFound) {
		t.Fatalf("Delete(missing) error = %v, want %v", errMissing, ErrNotFound)
	}
}

func TestPostgresRepository_ListAndFindByType(t *testing.T) {
	// Arrange
	repo, _ := newPostgresRepo(t)
	base := time.Now()
	mustAdd(t, repo,
		newWaitingJob(t, pgJobID3, "email", base),
		newWaitingJob(t, pgJobID1, "sms", base.Add(time.Second)),
		newWaitingJob(t, pgJobID2, "email", base), // same time as pgJobID3: ordered by id
	)

	// Act
	all, errList := repo.List(context.Background())
	emails, errFind := repo.FindByType(context.Background(), "email")

	// Assert
	if errList != nil || errFind != nil {
		t.Fatalf("List() error = %v, FindByType() error = %v", errList, errFind)
	}
	assertIDs(t, "List()", all, pgJobID2, pgJobID3, pgJobID1)
	assertIDs(t, "FindByType()", emails, pgJobID2, pgJobID3)
}

func assertIDs(t *testing.T, name string, jobs []model.JobModel, want ...string) {
	t.Helper()

	if len(jobs) != len(want) {
		t.Fatalf("%s returned %d jobs, want %d", name, len(jobs), len(want))
	}
	for i, job := range jobs {
		if job.ID != want[i] {
			t.Errorf("%s[%d].ID = %s, want %s", name, i, job.ID, want[i])
		}
	}
}

func TestPostgresRepository_StartAndFinish(t *testing.T) {
	workErr := errors.New("boom")

	tests := []struct {
		name    string
		workErr error
		wantErr string
	}{
		{name: "success", workErr: nil, wantErr: ""},
		{name: "failure", workErr: workErr, wantErr: workErr.Error()},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			repo, pool := newPostgresRepo(t)
			ctx := context.Background()
			mustAdd(t, repo, newWaitingJob(t, pgJobID1, "email", time.Now()))

			// Act
			started, errStart := repo.StartJob(ctx, pgJobID1)
			finished, errFinish := repo.FinishJob(ctx, pgJobID1, tt.workErr)
			stored, errGet := repo.Get(ctx, pgJobID1)

			// Assert
			if errStart != nil || errFinish != nil || errGet != nil {
				t.Fatalf("StartJob() = %v, FinishJob() = %v, Get() = %v", errStart, errFinish, errGet)
			}
			if started.Status != model.Running {
				t.Errorf("started.Status = %v, want %v", started.Status, model.Running)
			}
			if finished.Status != model.Done || stored.Status != model.Done {
				t.Errorf("status after finish = %v / stored %v, want %v", finished.Status, stored.Status, model.Done)
			}
			if stored.Err != tt.wantErr {
				t.Errorf("stored.Err = %q, want %q", stored.Err, tt.wantErr)
			}
			if n := countAttempts(t, pool, pgJobID1); n != 1 {
				t.Errorf("attempts = %d, want 1", n)
			}
		})
	}
}

func TestPostgresRepository_StartJobInvalidTransition(t *testing.T) {
	// Arrange
	repo, pool := newPostgresRepo(t)
	ctx := context.Background()
	mustAdd(t, repo, newWaitingJob(t, pgJobID1, "email", time.Now()))
	if _, err := repo.StartJob(ctx, pgJobID1); err != nil {
		t.Fatalf("first StartJob() error: %v", err)
	}

	// Act
	_, err := repo.StartJob(ctx, pgJobID1)

	// Assert
	if !errors.Is(err, model.ErrInvalidTransition) {
		t.Fatalf("second StartJob() error = %v, want %v", err, model.ErrInvalidTransition)
	}
	if n := countAttempts(t, pool, pgJobID1); n != 1 {
		t.Errorf("attempts = %d, want 1 (failed transaction must roll back)", n)
	}
}

func TestPostgresRepository_StartJobNotFound(t *testing.T) {
	// Arrange
	repo, _ := newPostgresRepo(t)

	// Act
	_, err := repo.StartJob(context.Background(), pgJobID1)

	// Assert
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("StartJob() error = %v, want %v", err, ErrNotFound)
	}
}

func TestPostgresRepository_ConcurrentStart(t *testing.T) {
	const workers = 10

	// Arrange
	repo, pool := newPostgresRepo(t)
	mustAdd(t, repo, newWaitingJob(t, pgJobID1, "email", time.Now()))

	var (
		wg    sync.WaitGroup
		start = make(chan struct{})
		errs  = make(chan error, workers)
	)

	// Act
	for range workers {
		wg.Go(func() {
			<-start
			_, err := repo.StartJob(context.Background(), pgJobID1)
			errs <- err
		})
	}
	close(start)
	wg.Wait()
	close(errs)

	// Assert
	var succeeded, invalid int
	for err := range errs {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, model.ErrInvalidTransition):
			invalid++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}

	if succeeded != 1 || invalid != workers-1 {
		t.Errorf("succeeded = %d, invalid = %d, want 1 and %d", succeeded, invalid, workers-1)
	}
	if n := countAttempts(t, pool, pgJobID1); n != 1 {
		t.Errorf("attempts = %d, want 1", n)
	}
}
