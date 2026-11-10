package worker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/freebies-telegram-bot/internal/data"
	"github.com/freebies-telegram-bot/internal/db"
	"github.com/freebies-telegram-bot/pkg/utils"
	"github.com/go-co-op/gocron/v2"
)

type PostEnricherStorage interface {
	GetPostsByFetchId(ctx context.Context, fetchId int64) ([]db.Post, error)
	GetFetchByState(ctx context.Context, state db.State) (db.Fetch, error)

	UpdatePostDescription(ctx context.Context, post_id int64, description string) error
	StoreState(ctx context.Context, fetchId int64, state db.State) error
	StoreError(ctx context.Context, fetchId int64, errorStr string) error
}

type BatchPageSummarizer interface {
	SummarizePages(ctx context.Context, hmtlPages []string) (data.BatchGameSummaryResponse, error)
}

type PostEnricher struct {
	deliveryInterval time.Duration
	storage          PostEnricherStorage
	httpClient       *http.Client
	summarizer       BatchPageSummarizer
}

func NewPostEnricher(deliveryInterval time.Duration, storage PostEnricherStorage, httpClient *http.Client, summarizer BatchPageSummarizer) PostEnricher {
	return PostEnricher{deliveryInterval, storage, httpClient, summarizer}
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
		log.Printf("Waiting for READY posts to be fetched for fetch id '%d'\n", fetch.Id)
		return
	}

	log.Printf("Fetched %d posts for ENRICHING\n", len(posts))

	var urls []string
	for _, p := range posts {
		urls = append(urls, p.Link)
	}

	htmlPages, err := utils.GetContentFromUrls(pe.httpClient, urls)
	if err != nil {
		enrichmentErrors = append(enrichmentErrors, err)
		log.Println(err)
		return
	}
	summaryBatch, err := pe.summarizer.SummarizePages(ctx, htmlPages)
	if err != nil {
		// Suppressing errors from LLM
		enrichmentErrors = append(enrichmentErrors, err)
		// err = pe.storage.StoreState(ctx, fetch.Id, db.FetchReadyForDeliveryState)
		// if err != nil {
		// 	enrichmentErrors = append(enrichmentErrors, err)
		// 	log.Println(err)
		// 	return
		// }
		log.Println(err)
		return
	}

	var wg sync.WaitGroup
	for i, p := range posts {
		wg.Go(func() {
			err = pe.storage.UpdatePostDescription(ctx, p.Id, buildDescription(summaryBatch.Games[i]))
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

func buildDescription(gameSummary data.GameSummary) string {
	return fmt.Sprintf("%s\n\n%s\n\nGenre: %s\n\nDescription: %s\n", gameSummary.Title, gameSummary.Discount, gameSummary.Genre, gameSummary.Description)
}
