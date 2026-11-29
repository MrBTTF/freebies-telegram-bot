package main

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/freebies-telegram-bot/internal/bot"
	"github.com/freebies-telegram-bot/internal/data"
	"github.com/freebies-telegram-bot/internal/db"
	"github.com/freebies-telegram-bot/internal/fetchers"
	"github.com/freebies-telegram-bot/internal/worker"
	"github.com/ollama/ollama/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

//go:embed reddit.html
var testRedditPage string

var conn *sql.DB
var storage *db.SqliteStorage

func TestMain(m *testing.M) {
	var err error
	conn, err = setupDB("../../tests/")
	if err != nil {
		log.Fatalf("test setup failed: %s", err.Error())
	}
	defer func() {
		conn.Close()
		os.Remove("../../tests/db.sqlite3")
		os.Remove("../../tests/db.sqlite3-journal")
	}()

	query, err := os.ReadFile("../../db/migrations/create_tables.sql")
	if err != nil {
		log.Fatalf("test setup failed: %s", err.Error())
	}
	_, err = conn.Exec(string(query))
	if err != nil {
		log.Fatalf("test setup failed: %s", err.Error())
	}
	_, err = conn.Exec(`INSERT INTO subscribers(chat_id,last_post) VALUES(356021914,'2026-10-23T15:15:00Z')`)
	if err != nil {
		log.Fatalf("test setup failed: %s", err.Error())
	}

	storage = db.NewStorage(conn)

	code := m.Run()

	err = conn.Close()
	if err != nil {
		log.Fatalf("test teardown failed: %s", err.Error())
	}
	err = os.Remove("../../tests/db.sqlite3")
	if err != nil {
		log.Fatalf("test teardown failed: %s", err.Error())
	}

	os.Exit(code)
}

func TestPostDelivery(t *testing.T) {
	testRedditPageModified := testRedditPage
	var testingLink string
	fetcherHttpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == testingLink {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, "pages-content")
			return
		}

		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, testRedditPageModified)
	}))
	defer fetcherHttpServer.Close()
	testingLink = fetcherHttpServer.URL + "/testing-link"
	testRedditPageModified = strings.ReplaceAll(testRedditPageModified, "https://testing-link", testingLink)

	pagesContentExtractor := data.NewBrowserPageFetcher(&http.Client{})

	llmResponse := struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}{
		Message: struct {
			Content string `json:"content"`
		}{
			Content: `{
					"games": [
							{
								"title": "The Spell Brigade",
								"genre": "Action, Co-op",
								"description": "Claim your The Spell Brigade Steam key and team up for magical mayhem against endless hordes of enemies. Team up with your wizard friends to slay hordes of dark creatures and create overpowered spell synergies.",
								"type_of_deal": "Requires 500 ARP to claim / Giveaway"
							},
							{
								"title": "Freestyle 2: Street Basketball",
								"genre": "Sports, Action, Casual",
								"description": "Freestyle 2 is a fast paced online arcade basketball game. Create your own unique player and compete in the online street league!",
								"type_of_deal": "Free to Play"
							}
					]
				}`,
		},
	}
	llmResponseBytes, err := json.Marshal(llmResponse)
	require.NoError(t, err)

	llmHttpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, string(llmResponseBytes))
	}))
	defer fetcherHttpServer.Close()

	mockClient := &http.Client{}
	htmlExtractor := data.NewBrowserPageFetcher(mockClient)

	llmUrl, err := url.Parse(llmHttpServer.URL)
	require.NoError(t, err)

	llmClient := api.NewClient(llmUrl, mockClient)

	linkFetcher := fetchers.NewFreeGameFindingsFetcher(fetcherHttpServer.URL, &htmlExtractor, storage)
	summaryExtractor := data.NewBatchSummaryExtractor(llmClient)

	tgBot, err := bot.NewBot(storage, linkFetcher)
	require.NoError(t, err)

	ctx := t.Context()

	scheduler, err := worker.NewScheduler()
	require.NoError(t, err)
	err = scheduler.Add(ctx, worker.NewPostWatcher(worker.WatchInterval{Min: 1000 * time.Millisecond, Max: 1001 * time.Millisecond}, storage, linkFetcher))
	require.NoError(t, err)
	err = scheduler.Add(ctx, worker.NewPostDelivery(1*time.Second, tgBot, storage, linkFetcher))
	require.NoError(t, err)
	err = scheduler.Add(ctx, worker.NewPostEnricher(1*time.Second, storage, &pagesContentExtractor, &summaryExtractor))
	require.NoError(t, err)
	scheduler.Start()

	testCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	for {
		row := conn.QueryRowContext(testCtx, `SELECT id, body, error FROM fetch_logs WHERE id = 1`)

		var fetchId int64
		var body, fetchError *string
		err := row.Scan(&fetchId, &body, &fetchError)
		if err == sql.ErrNoRows ||
			(err != nil && strings.Contains(err.Error(), "database is locked")) ||
			body == nil {
			continue
		}

		require.NoError(t, err)
		assert.Equal(t, testRedditPageModified, *body)
		assert.Empty(t, fetchError)

		posts, err := storage.GetPostsByState(testCtx, db.PostProcessedState)
		if errors.Is(err, sql.ErrNoRows) ||
			(err != nil && strings.Contains(err.Error(), "database is locked")) ||
			len(posts) != 2 {
			// fmt.Println("GetPostByLink: " + err.Error())
			continue
		}
		require.NoError(t, err)

		var testPostId int64
		for _, p := range posts {
			if p.Link == testingLink && strings.Contains(p.Description, "Claim your The Spell Brigade") {
				testPostId = p.Id
			}
		}

		if testPostId == 0 {
			continue
		}

		assert.Equal(t, posts[0].FetchId, fetchId)

		deliveredPost, err := storage.GetDeliveredPost(testCtx, testPostId, 356021914)
		if errors.Is(err, sql.ErrNoRows) ||
			(err != nil && strings.Contains(err.Error(), "database is locked")) {
			continue
		}
		require.NoError(t, err)
		assert.Equal(t, int64(356021914), deliveredPost.Receiver)

		time.Sleep(time.Second)

		break
	}
	scheduler.Stop(testCtx)
}

func TestRetries(t *testing.T) {
	fetcherHttpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, testRedditPage)
	}))
	defer fetcherHttpServer.Close()

	storageWrapper := PostEnricherStorageWrapper{storage}

	mockClient := &http.Client{}
	htmlExtractor := data.NewHtmlPageFetcher(mockClient)

	llmUrl, err := url.Parse("http://example.com")
	require.NoError(t, err)

	llmClient := api.NewClient(llmUrl, mockClient)

	linkFetcher := fetchers.NewFreeGameFindingsFetcher(fetcherHttpServer.URL, &htmlExtractor, storage)
	summaryExtractor := data.NewBatchSummaryExtractor(llmClient)

	tgBot, err := bot.NewBot(storage, linkFetcher)
	require.NoError(t, err)

	ctx := t.Context()

	postWatcher := worker.NewPostWatcher(worker.WatchInterval{Min: 1000 * time.Millisecond, Max: 1001 * time.Millisecond}, storage, linkFetcher)
	postEnricher := worker.NewPostEnricher(1*time.Second, &storageWrapper, &htmlExtractor, &summaryExtractor)
	postDelivery := worker.NewPostDelivery(1*time.Second, tgBot, &storageWrapper, linkFetcher)

	postWatcher.Do(ctx)

	postEnricher.Do(ctx)
	for range worker.MaxPostRetries {
		posts, err := storage.GetPostsByState(ctx, db.PostReadyState)
		require.NoError(t, err)
		assert.Equal(t, 2, len(posts))
		postEnricher.Do(ctx)
	}
	posts, err := storage.GetPostsByState(ctx, db.PostFailedState)
	require.NoError(t, err)
	assert.Equal(t, 2, len(posts))

	_, err = conn.Exec(`UPDATE posts SET state = 'READY_FOR_DELIVERY', attempt = 0`)
	require.NoError(t, err)

	postDelivery.Do(ctx)
	for range worker.MaxPostRetries {
		posts, err := storage.GetPostsByState(ctx, db.PostReadyForDeliveryState)
		require.NoError(t, err)
		assert.Equal(t, 2, len(posts))
		postDelivery.Do(ctx)
	}

	posts, err = storage.GetPostsByState(ctx, db.PostFailedState)
	require.NoError(t, err)
	assert.Equal(t, 2, len(posts))

}

func TestLogsCleaner(t *testing.T) {
	fetchLogsIds := []int64{}
	postsIds := []int64{}
	for i := 1; i <= 10; i += 1 {
		deadline := time.Now().Add(-time.Duration(30*24+i*24) * time.Hour)
		fetchId := insertValues(t, "fetch_logs(created_at) VALUES(?)", deadline)
		fetchLogsIds = append(fetchLogsIds, fetchId)
		postId := insertValues(t, "posts(created_at,fetch_id,link,posted_at) VALUES(?,0,?,'')", deadline, strconv.Itoa(i))
		postsIds = append(postsIds, postId)
		insertValues(t, "delivered_posts(delivery_date,post_id,receiver) VALUES(?,0,0)", deadline)
	}

	testCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	scheduler, err := worker.NewScheduler()
	require.NoError(t, err)
	err = scheduler.Add(testCtx, worker.NewLogsCleaner("*/1 * * * * *", storage))
	require.NoError(t, err)
	scheduler.Start()

	for {
		if rowsFound(testCtx, "SELECT id FROM fetch_logs WHERE id >= ?", fetchLogsIds[0]) {
			continue
		}
		if rowsFound(testCtx, "SELECT id FROM posts WHERE id >= ?", postsIds[0]) {
			continue
		}
		if rowsFound(testCtx, "SELECT post_id FROM delivered_posts WHERE post_id >= ?", postsIds[0]) {
			continue
		}
		break
	}

	err = scheduler.Stop(testCtx)
	require.NoError(t, err)

}

func insertValues(t *testing.T, tableRows string, values ...any) int64 {
	result, err := conn.Exec(`INSERT INTO `+tableRows, values...)
	require.NoError(t, err)
	id, err := result.LastInsertId()
	require.NoError(t, err)
	return id
}

func rowsFound(ctx context.Context, query string, oldestId int64) bool {
	row := conn.QueryRowContext(ctx, query, oldestId)
	var id *int64
	err := row.Scan(&id)
	if err != sql.ErrNoRows {
		return true
	}
	return false
}

type RoundTripFunc func(req *http.Request) *http.Response

func (f RoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req), nil
}

type PostEnricherStorageWrapper struct {
	*db.SqliteStorage
}

func (m *PostEnricherStorageWrapper) StorePostState(ctx context.Context, postId int64, state db.State) error {
	return assert.AnError
}
func (m *PostEnricherStorageWrapper) StoreDeliveredPost(ctx context.Context, postId int64, receiver int64) error {
	return nil
}
