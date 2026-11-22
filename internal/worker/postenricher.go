package worker

import (
	"context"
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
	GetPostsByState(ctx context.Context, state db.State) ([]db.Post, error)
	StorePostState(ctx context.Context, postId int64, state db.State) error
	FailPost(ctx context.Context, post_id int64, newState db.State, reason string, maxAttempts int) error

	UpdatePostDescription(ctx context.Context, post_id int64, description string) error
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

	ctx, cancelCtx := context.WithTimeout(context.WithoutCancel(ctx), ShutDownTimeout)

	posts, err := pe.storage.GetPostsByState(ctx, db.PostReadyState)
	if err != nil {
		log.Println(err)
		cancelCtx()
		return
	}

	if len(posts) == 0 {
		log.Println("No posts in READY state")
		cancelCtx()
		return
	}

	log.Printf("Fetched %d posts for ENRICHING\n", len(posts))

	var urls []string
	for _, p := range posts {
		err = pe.storage.StorePostState(ctx, p.Id, db.PostEnrichingState)
		if err != nil {
			log.Println(err)
			err := pe.storage.FailPost(ctx, p.Id, db.PostReadyState, err.Error(), MaxPostRetries)
			if err != nil {
				log.Println(err)
				cancelCtx()
				return
			}
			continue
		}
		urls = append(urls, p.Link)
	}

	if len(urls) == 0 {
		log.Println("Urls to summarize")
		cancelCtx()
		return
	}

	htmlPages, err := utils.GetContentFromUrls(pe.httpClient, urls)
	if err != nil {
		log.Println(err)
		cancelCtx()
		return
	}

	summaryBatch, err := pe.summarizer.SummarizePages(ctx, htmlPages)
	if err != nil {
		// Suppressing errors from LLM
		// err = pe.storage.StorePostState(ctx, fetch.Id, db.FetchReadyForDeliveryState)
		// if err != nil {
		// 	enrichmentErrors = append(enrichmentErrors, err)
		// 	log.Println(err)
		// 	return
		// }
		log.Println(err)
		cancelCtx()
		return
	}

	var wg sync.WaitGroup
	for i, p := range posts {
		wg.Go(func() {
			if err := pe.processPost(ctx, p, summaryBatch.Games[i]); err != nil {
				err := pe.storage.FailPost(ctx, p.Id, db.PostReadyState, err.Error(), MaxPostRetries)
				if err != nil {
					log.Println(err)
					return
				}
			}
		})
	}
	wg.Wait()
	log.Printf("Enriched %d posts\n", len(posts))
	cancelCtx()
}

func (pe PostEnricher) processPost(ctx context.Context, post db.Post, gameSummary data.GameSummary) error {
	err := pe.storage.UpdatePostDescription(ctx, post.Id, buildDescription(gameSummary))
	if err != nil {
		log.Println(err)
		return err
	}
	err = pe.storage.StorePostState(ctx, post.Id, db.PostReadyForDeliveryState)
	if err != nil {
		log.Println(err)
		return err
	}
	return nil
}

func buildDescription(gameSummary data.GameSummary) string {
	return fmt.Sprintf("%s\n\n%s\n\nGenre: %s\n\nDescription: %s\n", gameSummary.Title, gameSummary.Discount, gameSummary.Genre, gameSummary.Description)
}
