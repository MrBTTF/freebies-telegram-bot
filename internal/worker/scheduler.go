package worker

import (
	"context"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/go-faster/errors"
)

const (
	ShutDownTimeout = 30 * time.Second
	MaxPostRetries  = 5
)

type Worker interface {
	GetName() string
	GetJobDefinition() gocron.JobDefinition
	Do(ctx context.Context)
}

type Scheduler struct {
	scheduler gocron.Scheduler
	workers   []Worker
}

type Config struct {
}

func NewScheduler() (Scheduler, error) {
	s, err := gocron.NewScheduler()
	if err != nil {
		return Scheduler{}, errors.Wrap(err, "failed to create scheduler")
	}
	return Scheduler{s, []Worker{}}, nil
}

func (s *Scheduler) Add(ctx context.Context, worker Worker) error {
	wrapDo := func(parentCtx context.Context) {
		if err := parentCtx.Err(); err != nil {
			return
		}

		ctx, cancelCtx := context.WithCancel(context.WithoutCancel(parentCtx))
		defer cancelCtx()

		stopWatch := make(chan struct{})
		defer close(stopWatch)

		go func() {
			select {
			case <-parentCtx.Done():
				timer := time.AfterFunc(ShutDownTimeout, cancelCtx)
				defer timer.Stop()
				<-stopWatch
			case <-stopWatch:
			}
		}()

		worker.Do(ctx)
	}

	s.workers = append(s.workers, worker)
	_, err := s.scheduler.NewJob(
		worker.GetJobDefinition(),
		gocron.NewTask(wrapDo),
		gocron.WithName(worker.GetName()),
		gocron.WithContext(ctx),
	)
	if err != nil {
		return errors.Wrapf(err, "failed to add worker: %s", worker.GetName())
	}
	return nil
}

func (s *Scheduler) Start() {
	s.scheduler.Start()
}

func (s *Scheduler) Stop(ctx context.Context) error {
	err := s.scheduler.ShutdownWithContext(ctx)
	if err != nil {
		return errors.Wrap(err, "failed to shutdown cron scheduler")
	}
	return nil
}
