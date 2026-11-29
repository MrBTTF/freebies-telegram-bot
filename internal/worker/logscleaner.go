package worker

import (
	"context"
	"log"
	"time"

	"github.com/go-co-op/gocron/v2"
)

var FetchRetention = 30 * 24

type LogsStorage interface {
	DeleteFetchesOlderThan(ctx context.Context, deadline time.Time) (int64, error)
	DeletePostsOlderThan(ctx context.Context, deadline time.Time) (int64, error)
	DeleteDeliveredPostsOlderThan(ctx context.Context, deadline time.Time) (int64, error)
	Vacuum(ctx context.Context) error
}

type LogsCleaner struct {
	cronSchedule string
	db           LogsStorage
}

func NewLogsCleaner(cronSchedule string, db LogsStorage) LogsCleaner {
	return LogsCleaner{cronSchedule, db}
}

func (lc LogsCleaner) GetName() string {
	return "LogsCleaner"
}

func (lc LogsCleaner) GetJobDefinition() gocron.JobDefinition {
	return gocron.CronJob(lc.cronSchedule, true)
}

func (lc LogsCleaner) Do(ctx context.Context) {
	deadline := time.Now().Add(-time.Duration(FetchRetention) * time.Hour)
	log.Printf("[LogsCleaner] cleaning fetch logs older than %s\n", deadline)
	fetchLogsCleaned, err := lc.db.DeleteFetchesOlderThan(ctx, deadline)
	if err != nil {
		log.Printf("failed clean fetches: %s", err.Error())
	}
	log.Printf("[LogsCleaner] cleaned %d fetch logs\n", fetchLogsCleaned)

	log.Printf("[LogsCleaner] cleaning posts older than %s\n", deadline)
	postsCleaned, err := lc.db.DeletePostsOlderThan(ctx, deadline)
	if err != nil {
		log.Printf("failed clean posts: %s", err.Error())
	}
	log.Printf("[LogsCleaner] cleaned %d posts logs\n", postsCleaned)

	log.Printf("[LogsCleaner] cleaning posts older than %s\n", deadline)
	deliveredPostsCleaned, err := lc.db.DeleteDeliveredPostsOlderThan(ctx, deadline)
	if err != nil {
		log.Printf("failed clean delivered posts: %s", err.Error())
	}
	err = lc.db.Vacuum(ctx)
	if err != nil {
		log.Printf("failed to vacuum DB: %s", err.Error())
	}
	log.Printf("[LogsCleaner] cleaned %d delivered posts logs\n", deliveredPostsCleaned)

}
