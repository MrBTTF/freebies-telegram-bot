package worker

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/freebies-telegram-bot/internal/data"
	"github.com/freebies-telegram-bot/internal/db"
	"github.com/stretchr/testify/assert"
)

func TestRetries(t *testing.T) {
	mockStorage := NewMockEnricherStorage()
	mockPagesContentExtractor := data.NewHtmlPageFetcher(&http.Client{})

	mockSummaryExtractor := NewMockBatchPageSummarizer()
	postEnricher := NewPostEnricher(0, &mockStorage, &mockPagesContentExtractor, &mockSummaryExtractor)

	ctx := t.Context()
	postEnricher.Do(ctx)

}

type PostEnricherMockStorage struct {
	postAttempt          int
	storePostStateFailed bool
}

func NewMockEnricherStorage() PostEnricherMockStorage {
	return PostEnricherMockStorage{}
}

func (mock *PostEnricherMockStorage) GetPostsByState(ctx context.Context, state db.State) ([]db.Post, error) {
	return []db.Post{
		{
			Id:          0,
			FetchId:     0,
			Link:        "test-link",
			Title:       "test-title",
			Description: "",
			State:       state,
			StateReason: "",
			Attempt:     mock.postAttempt,
			PostedAt:    time.Time{},
			CreatedAt:   time.Time{},
		},
	}, nil
}

func (mock *PostEnricherMockStorage) StorePostState(ctx context.Context, postId int64, state db.State) error {
	return assert.AnError
}

func (mock *PostEnricherMockStorage) FailPost(ctx context.Context, post_id int64, newState db.State, reason string, maxAttempts int) error {
	return nil
}

func (mock *PostEnricherMockStorage) UpdatePostDescription(ctx context.Context, post_id int64, description string) error {
	return nil
}

type MockBatchPageSummarizer struct {
}

func NewMockBatchPageSummarizer() MockBatchPageSummarizer {
	return MockBatchPageSummarizer{}
}

func (mock *MockBatchPageSummarizer) SummarizePages(ctx context.Context, hmtlPages []string) (data.BatchGameSummaryResponse, error) {
	return data.BatchGameSummaryResponse{
		Games: []data.GameSummary{
			{
				Title:       "test-title",
				Genre:       "test-genre",
				Description: "test-description",
				Discount:    "tset-discount",
			},
		},
	}, nil
}
