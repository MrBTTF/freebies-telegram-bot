package worker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/freebies-telegram-bot/internal/db"
	"github.com/freebies-telegram-bot/internal/metrics"
	"github.com/go-co-op/gocron/v2"
)

type PostDeliveryStorage interface {
	ReadSubscribers(ctx context.Context) ([]db.Subscriber, error)

	StoreDeliveredPost(ctx context.Context, postId, receiver int64) error
	GetDeliveredPost(ctx context.Context, postId, receiver int64) (db.DeliveredPost, error)
	UpdateLastPost(ctx context.Context, chatId int64, sinceTime time.Time) error

	GetPostsByFetchId(ctx context.Context, fetchId int64) ([]db.Post, error)
	GetFetchByState(ctx context.Context, state db.State) (db.Fetch, error)
	StoreState(ctx context.Context, fetchId int64, state db.State) error
	StoreError(ctx context.Context, fetchId int64, errorStr string) error
}

type PostDeliveryMessageSender interface {
	SendMsg(destId int64, message string) error
}

type PostDelivery struct {
	deliveryInterval time.Duration
	messageSender    PostDeliveryMessageSender
	storage          PostDeliveryStorage
	linksFetcher     LinksFetcher
}

func NewPostDelivery(deliveryInterval time.Duration, messageSender PostDeliveryMessageSender, storage PostDeliveryStorage, linksFetcher LinksFetcher) PostDelivery {
	return PostDelivery{deliveryInterval, messageSender, storage, linksFetcher}
}

func (pd PostDelivery) GetName() string {
	return "PostDelivery"
}

func (pd PostDelivery) GetJobDefinition() gocron.JobDefinition {
	return gocron.DurationJob(pd.deliveryInterval)
}

func (pd PostDelivery) Do(ctx context.Context) {
	if err := ctx.Err(); err != nil {
		return
	}

	subscribers, err := pd.storage.ReadSubscribers(ctx)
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

	fetch, err := pd.storage.GetFetchByState(ctx, db.FetchReadyForDeliveryState)
	if errors.Is(err, sql.ErrNoRows) {
		log.Println("No fetches in READY_FOR_DELIVERY state")
		return
	} else if err != nil {
		log.Println(err)
		return
	}

	ctx, cancelCtx := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)

	var deliveryErrors []error
	defer func() {
		if len(deliveryErrors) > 0 {
			err = pd.storage.StoreError(ctx, fetch.Id, errors.Join(deliveryErrors...).Error())
			if err != nil {
				log.Println(err)
				return
			}
		}
		cancelCtx()
	}()

	err = pd.storage.StoreState(ctx, fetch.Id, db.FetchDeliveringState)
	if err != nil && !errors.Is(err, context.Canceled) {
		deliveryErrors = append(deliveryErrors, err)
		log.Println(err)
		return
	}

	posts, err := pd.storage.GetPostsByFetchId(ctx, fetch.Id)
	if err != nil && !errors.Is(err, context.Canceled) {
		deliveryErrors = append(deliveryErrors, err)
		log.Println(err)
		return
	}

	if len(posts) == 0 {
		err = pd.storage.StoreState(ctx, fetch.Id, db.FetchProcessedState)
		if err != nil && !errors.Is(err, context.Canceled) {
			deliveryErrors = append(deliveryErrors, err)
			log.Println(err)
			return
		}
		return
	}

	var wg sync.WaitGroup
	for _, s := range subscribers {
		wg.Go(func() {

			posts = getPostsAfter(posts, s.LastPost)
			if err != nil && !errors.Is(err, context.Canceled) {
				deliveryErrors = append(deliveryErrors, err)
				log.Println(err)
				return
			}
			posts = pd.filterDeliveredPosts(ctx, s.ChatID, posts)

			if len(posts) == 0 {
				return
			}

			pd.messageSender.SendMsg(s.ChatID, "Just found some new freebies for you 😉")
			pd.sendLinks(s.ChatID, posts)
			err = pd.storage.UpdateLastPost(ctx, s.ChatID, now)
			if err != nil && !errors.Is(err, context.Canceled) {
				deliveryErrors = append(deliveryErrors, err)
				log.Println(err)
				return
			}

		})
	}
	wg.Wait()

	err = pd.storage.StoreState(ctx, fetch.Id, db.FetchProcessedState)
	if err != nil {
		deliveryErrors = append(deliveryErrors, err)
		log.Println(err)
		return
	}
}

func (pd PostDelivery) sendLinks(chatId int64, posts []db.Post) {
	var postSent int
	for _, post := range posts {
		err := pd.messageSender.SendMsg(chatId, post.Link+"\n"+post.Title+"\n"+post.Description)
		if err != nil {
			log.Println(err)
			continue
		}
		postSent += 1
	}
	log.Printf("%d posts send to subscriber: %d", postSent, chatId)
	metrics.FreebieDeliveries.Add(float64(postSent))
}

func getPostsAfter(posts []db.Post, date time.Time) []db.Post {
	result := make([]db.Post, 0, len(posts))
	for _, post := range posts {
		if post.PostedAt.After(date) {
			result = append(result, post)
		}
	}

	return result
}

func (pd PostDelivery) filterDeliveredPosts(ctx context.Context, chatId int64, posts []db.Post) []db.Post {
	filteredPosts := []db.Post{}
	for _, post := range posts {
		delivered, err := pd.checkIfPostDelivered(ctx, chatId, post)
		if err != nil {
			log.Printf("Failed to check post for delivery for chatId '%d', link '%s': %s", chatId, post.Link, err.Error())
		}
		if delivered {
			continue
		}

		filteredPosts = append(filteredPosts, post)
	}
	return filteredPosts
}

func (pd PostDelivery) checkIfPostDelivered(ctx context.Context, chatId int64, post db.Post) (bool, error) {
	deliveredPost, err := pd.storage.GetDeliveredPost(ctx, post.Id, chatId)
	if err == nil {
		log.Printf("Skipping post, already delivered for post id '%d', chat id '%d', link '%s' on delivery date %s", post.Id, chatId, post.Link, deliveredPost.DeliveryDate.String())
		return true, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("Failed to get post delivered post for fetch id '%d', chatId '%d': %w", post.FetchId, chatId, err)
	}

	err = pd.storage.StoreDeliveredPost(ctx, post.Id, chatId)
	if err != nil {
		return false, fmt.Errorf("Failed to store delivered post for fetch id '%d', chatId '%d': %w", post.FetchId, chatId, err)
	}

	return false, nil
}
