package worker

import (
	"context"
	"log"
	"time"

	"github.com/freebies-telegram-bot/internal/db"
	"github.com/freebies-telegram-bot/internal/fetchers"
	"github.com/freebies-telegram-bot/internal/metrics"
	"github.com/go-co-op/gocron/v2"
)

type LinksFetcher interface {
	Fetch(context.Context, time.Time) (fetchers.Fetch, error)
}

type PostWatcherStorage interface {
	ReadSubscribers(ctx context.Context) ([]db.Subscriber, error)
}

type WatchInterval struct {
	Min time.Duration
	Max time.Duration
}

type PostWatcher struct {
	watchInterval WatchInterval
	storage       PostWatcherStorage
	linksFetcher  LinksFetcher
}

func NewPostWatcher(watchInterval WatchInterval, storage PostWatcherStorage, linksFetcher LinksFetcher) PostWatcher {
	return PostWatcher{watchInterval, storage, linksFetcher}
}

func (pw PostWatcher) GetName() string {
	return "PostWatcher"
}

func (pw PostWatcher) GetJobDefinition() gocron.JobDefinition {
	return gocron.DurationRandomJob(pw.watchInterval.Min, pw.watchInterval.Max)
}

func (pw PostWatcher) Do(ctx context.Context) {
	if err := ctx.Err(); err != nil {
		return
	}

	subscribers, err := pw.storage.ReadSubscribers(ctx)
	if err != nil {
		log.Println(err)
		return
	}
	metrics.CurrentSubscribers.Set(float64(len(subscribers)))

	now := time.Now().UTC()

	earlierstLastPost := now
	for _, s := range subscribers {
		if earlierstLastPost.After(s.LastPost) {
			earlierstLastPost = s.LastPost
		}
	}

	ctx, cancelCtx := context.WithTimeout(context.WithoutCancel(ctx), ShutDownTimeout)
	defer cancelCtx()

	_, err = pw.fetchLinks(ctx, earlierstLastPost)
	if err != nil {
		log.Println(err)
		return
	}
}

func (pw PostWatcher) fetchLinks(ctx context.Context, sinceTime time.Time) (fetchers.Fetch, error) {
	fetch, err := pw.linksFetcher.Fetch(ctx, sinceTime)
	if err != nil {
		return fetchers.Fetch{}, err
	}
	metrics.LinksRequests.Add(1)
	if len(fetch.Links) != 0 {
		log.Printf("Fetched %d posts in total for %s", len(fetch.Links), sinceTime.String())
		metrics.FetchedRequests.Add(float64(len(fetch.Links)))
	}
	return fetch, nil
}
