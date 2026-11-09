package worker

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/freebies-telegram-bot/internal/db"
	"github.com/go-co-op/gocron/v2"
)

type PostEnricherStorage interface {
	GetPostsByFetchId(ctx context.Context, fetchId int64) ([]db.Post, error)
	GetFetchByState(ctx context.Context, state db.State) (db.Fetch, error)

	UpdatePostDescription(ctx context.Context, post_id int64, description string) error
	StoreState(ctx context.Context, fetchId int64, state db.State) error
	StoreError(ctx context.Context, fetchId int64, errorStr string) error
}

type PostEnricher struct {
	deliveryInterval time.Duration
	storage          PostEnricherStorage
}

func NewPostEnricher(deliveryInterval time.Duration, storage PostEnricherStorage) PostEnricher {
	return PostEnricher{deliveryInterval, storage}
}

func (pe PostEnricher) GetName() string {
	return "PostEnricher"
}

func (pe PostEnricher) GetJobDefinition() gocron.JobDefinition {
	return gocron.DurationJob(pe.deliveryInterval)
}

func (pe PostEnricher) Do(ctx context.Context) {
	if err := ctx.Err(); err != nil {
		return
	}

	fetch, err := pe.storage.GetFetchByState(ctx, db.FetchReadyState)
	if errors.Is(err, sql.ErrNoRows) {
		log.Println("No fetches in READY state")
		return
	} else if err != nil {
		log.Println(err)
		return
	}

	ctx, cancelCtx := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)

	var enrichmentErrors []error
	defer func() {
		if len(enrichmentErrors) > 0 {
			err = pe.storage.StoreError(ctx, fetch.Id, errors.Join(enrichmentErrors...).Error())
			if err != nil {
				log.Println(err)
				return
			}
		}
		cancelCtx()
	}()

	err = pe.storage.StoreState(ctx, fetch.Id, db.FetchEnrichingState)
	if err != nil {
		enrichmentErrors = append(enrichmentErrors, err)
		log.Println(err)
		return
	}

	posts, err := pe.storage.GetPostsByFetchId(ctx, fetch.Id)
	if err != nil {
		enrichmentErrors = append(enrichmentErrors, err)
		log.Println(err)
		return
	}

	if len(posts) == 0 {
		err = pe.storage.StoreState(ctx, fetch.Id, db.FetchReadyForDeliveryState)
		if err != nil {
			enrichmentErrors = append(enrichmentErrors, err)
			log.Println(err)
			return
		}
		return
	}

	var wg sync.WaitGroup
	for _, p := range posts {
		wg.Go(func() {
			err = pe.storage.UpdatePostDescription(ctx, p.Id, "test-description")
			if err != nil {
				enrichmentErrors = append(enrichmentErrors, err)
				log.Println(err)
				return
			}

		})
	}
	wg.Wait()

	err = pe.storage.StoreState(ctx, fetch.Id, db.FetchReadyForDeliveryState)
	if err != nil {
		enrichmentErrors = append(enrichmentErrors, err)
		log.Println(err)
		return
	}
}
