// Package jobs runs the background jobs of cmsy with the queue River. A job runs
// on one server at a time and can run again after an error or a stop, so each
// job is safe to repeat.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/media"
	"github.com/dusansimic/cmsy/server/internal/schema"
	"github.com/dusansimic/cmsy/server/internal/storage"
	"github.com/dusansimic/cmsy/server/internal/webhooks"
)

const (
	workers = 2
	// softStop is the time for running jobs at a stop. Then they are cancelled
	// and run again later.
	softStop     = 5 * time.Second
	filesTimeout = 30 * time.Minute
	dailyTimeout = time.Hour
)

// Deps are what the jobs work with.
type Deps struct {
	DB      *db.DB
	Storage *storage.Storage
	Media   *media.Library
	// Webhooks sends the webhooks.
	Webhooks *webhooks.Webhooks
}

// Jobs is the running client of the queue, and the dispatcher of the webhooks,
// which has its own queue in its tables.
type Jobs struct {
	client       *river.Client[pgx.Tx]
	closePool    func()
	stopWebhooks func(context.Context)
}

// Start starts the workers. Call Stop at the end.
func Start(ctx context.Context, deps Deps) (*Jobs, error) {
	list := river.NewWorkers()
	river.AddWorker(list, &assetFiles{deps: deps})
	river.AddWorker(list, &tenantFiles{deps: deps})
	river.AddWorker(list, &daily{deps: deps})

	client, closePool, err := deps.DB.NewJobClient(ctx, &river.Config{
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: workers},
		},
		Workers:         list,
		SoftStopTimeout: softStop,
		ErrorHandler:    logErrors{},
		Logger:          slog.Default(),
		PeriodicJobs: []*river.PeriodicJob{
			river.NewPeriodicJob(river.PeriodicInterval(24*time.Hour), func() (river.JobArgs, *river.InsertOpts) {
				// One time in each period, also with many starts.
				return dailyArgs{}, &river.InsertOpts{UniqueOpts: river.UniqueOpts{ByPeriod: 24 * time.Hour}}
			}, &river.PeriodicJobOpts{RunOnStart: true}),
		},
	})
	if err != nil {
		return nil, err
	}
	// The end of ctx must not cancel running jobs. Stop ends them.
	if err := client.Start(context.WithoutCancel(ctx)); err != nil {
		closePool()
		return nil, fmt.Errorf("start the jobs: %w", err)
	}
	j := &Jobs{client: client, closePool: closePool}
	if j.stopWebhooks, err = deps.Webhooks.Dispatch(ctx); err != nil {
		j.stopQueue(ctx)
		return nil, err
	}
	return j, nil
}

// Stop stops the workers and the webhooks before ctx ends.
func (j *Jobs) Stop(ctx context.Context) {
	// Both give their running work some seconds, at the same time.
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		j.stopWebhooks(ctx)
	}()
	defer func() { <-stopped }()
	j.stopQueue(ctx)
}

func (j *Jobs) stopQueue(ctx context.Context) {
	if err := j.client.Stop(ctx); err != nil {
		slog.WarnContext(ctx, "the jobs did not stop in time", "error", err)
		return
	}
	j.closePool()
}

type logErrors struct{}

func (logErrors) HandleError(ctx context.Context, job *rivertype.JobRow, err error) *river.ErrorHandlerResult {
	slog.ErrorContext(ctx, "a job failed, it runs again later", "job", job.Kind, "id", job.ID,
		"attempt", job.Attempt, "error", err)
	return nil
}

func (logErrors) HandlePanic(
	ctx context.Context, job *rivertype.JobRow, value any, trace string,
) *river.ErrorHandlerResult {
	slog.ErrorContext(ctx, "a job panicked, it runs again later", "job", job.Kind, "id", job.ID,
		"attempt", job.Attempt, "panic", value, "stack", trace)
	return nil
}

// assetFiles removes the files of a deleted asset.
type assetFiles struct {
	river.WorkerDefaults[media.AssetFilesArgs]
	deps Deps
}

func (*assetFiles) Timeout(*river.Job[media.AssetFilesArgs]) time.Duration { return filesTimeout }

func (w *assetFiles) Work(ctx context.Context, job *river.Job[media.AssetFilesArgs]) error {
	tenant, err := w.deps.DB.TenantByID(ctx, job.Args.TenantID)
	// The job of the deleted tenant removes all its files.
	if errors.Is(err, db.ErrTenantNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return w.deps.Media.RemoveDeletedAsset(ctx, tenant, job.Args.AssetID)
}

// tenantFiles removes the files of a deleted tenant.
type tenantFiles struct {
	river.WorkerDefaults[db.TenantFilesArgs]
	deps Deps
}

func (*tenantFiles) Timeout(*river.Job[db.TenantFilesArgs]) time.Duration { return filesTimeout }

func (w *tenantFiles) Work(ctx context.Context, job *river.Job[db.TenantFilesArgs]) error {
	return w.deps.Media.RemoveTenantFiles(ctx, job.Args.Key)
}

type dailyArgs struct{}

func (dailyArgs) Kind() string { return "cmsy.daily" }

// daily is the cleanup of each day.
type daily struct {
	river.WorkerDefaults[dailyArgs]
	deps Deps
}

func (*daily) Timeout(*river.Job[dailyArgs]) time.Duration { return dailyTimeout }

func (w *daily) Work(ctx context.Context, _ *river.Job[dailyArgs]) error {
	return cleanUp(ctx, w.deps, schema.NewEngine(w.deps.DB), time.Now())
}
