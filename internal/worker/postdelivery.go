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
	GetPostsByState(ctx context.Context, state db.State) ([]db.Post, error)
	StorePostState(ctx context.Context, postId int64, state db.State) error
	FailPost(ctx context.Context, post_id int64, newState db.State, reason string, maxAttempts int) error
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
	ctx, cancelCtx := context.WithTimeout(context.WithoutCancel(ctx), ShutDownTimeout)

	posts, err := pd.storage.GetPostsByState(ctx, db.PostReadyForDeliveryState)
	if err != nil {
		log.Println(err)
		cancelCtx()
		return
	}

	if len(posts) == 0 {
		log.Println("No posts in READY_FOR_DELIVERY state")
		cancelCtx()
		return
	}

	log.Printf("Fetched %d posts for DELIVERY\n", len(posts))

	subscribers, err := pd.storage.ReadSubscribers(ctx)
	if err != nil {
		log.Println(err)
		cancelCtx()
		return
	}
	metrics.CurrentSubscribers.Set(float64(len(subscribers)))

	var wg sync.WaitGroup
	for _, s := range subscribers {
		wg.Go(func() {
			posts = getPostsAfter(posts, s.LastPost)
			if err != nil && !errors.Is(err, context.Canceled) {
				log.Println(err)
				return
			}
			posts = pd.filterDeliveredPosts(ctx, s.ChatID, posts)

			if len(posts) == 0 {
				return
			}

			pd.messageSender.SendMsg(s.ChatID, "Just found some new freebies for you 😉")
			allDelivered := pd.sendLinks(ctx, s.ChatID, posts)
			if !allDelivered {
				return
			}
			err = pd.storage.UpdateLastPost(ctx, s.ChatID, time.Now().UTC())
			if err != nil && !errors.Is(err, context.Canceled) {
				log.Println(err)
				return
			}

		})
	}
	wg.Wait()
	cancelCtx()
}

func (pd PostDelivery) sendLinks(ctx context.Context, chatId int64, posts []db.Post) bool {
	var postSent int
	for _, post := range posts {
		err := pd.storage.StorePostState(ctx, post.Id, db.PostDeliveringState)
		if err != nil {
			log.Println(err)
			err := pd.storage.FailPost(ctx, post.Id, db.PostReadyForDeliveryState, err.Error(), MaxPostRetries)
			if err != nil {
				log.Println(err)
				return len(posts) == postSent
			}
			continue
		}
		err = pd.messageSender.SendMsg(chatId, post.Description+"\n"+post.Link)
		if err != nil {
			log.Println(err)
			err := pd.storage.FailPost(ctx, post.Id, db.PostReadyForDeliveryState, err.Error(), MaxPostRetries)
			if err != nil {
				log.Println(err)
				return len(posts) == postSent
			}
			continue
		}
		err = pd.storage.StorePostState(ctx, post.Id, db.PostProcessedState)
		if err != nil {
			log.Println(err)
			err := pd.storage.FailPost(ctx, post.Id, db.PostReadyForDeliveryState, err.Error(), MaxPostRetries)
			if err != nil {
				log.Println(err)
				return len(posts) == postSent
			}
			continue
		}
		postSent += 1
	}
	log.Printf("%d posts send to subscriber: %d", postSent, chatId)
	metrics.FreebieDeliveries.Add(float64(postSent))
	return len(posts) == postSent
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
