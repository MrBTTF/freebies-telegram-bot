package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/alexflint/go-arg"
	"github.com/freebies-telegram-bot/internal/data"
	"github.com/freebies-telegram-bot/internal/fetchers"
	"github.com/freebies-telegram-bot/pkg/utils"
	"github.com/ollama/ollama/api"
)

type SinceDateTime struct {
	time.Time
}

func (sdt *SinceDateTime) UnmarshalText(text []byte) error {
	input := string(text)

	// Define allowed formats from most specific to least specific
	layouts := []string{
		time.RFC3339, // "2006-01-02T15:04:05Z07:00"
		"2006-01-02", // "2006-01-02" (date-only)
	}

	var err error
	for _, layout := range layouts {
		var parsed time.Time
		parsed, err = time.Parse(layout, input)
		if err == nil {
			sdt.Time = parsed
			return nil // Success! Exit early
		}
	}

	// If all layouts fail, return a helpful consolidated error
	return fmt.Errorf("invalid time format %q: must match YYYY-MM-DD or RFC3339", input)
}

var args struct {
	Source string        `arg:"positional"`
	Since  SinceDateTime `arg:"-s,--since"`
}

type InspectStorage struct {
}

func (is *InspectStorage) StoreFetch(ctx context.Context) (int64, error) {
	return 0, nil
}

func (is *InspectStorage) StoreBody(ctx context.Context, fetchId int64, body string) error {
	return nil
}

func (is *InspectStorage) StoreFetchError(ctx context.Context, fetchId int64, errorStr string) error {
	return nil
}

func (is *InspectStorage) DeleteFetch(ctx context.Context, id int64) error {
	return nil
}

func (is *InspectStorage) DeleteFetchesOlderThan(ctx context.Context, deadline time.Time) (int64, error) {
	return 0, nil
}

func (is *InspectStorage) StorePost(ctx context.Context, fetch_id int64, link string, title, description string, postedAt time.Time) error {
	return nil
}

func main() {
	arg.MustParse(&args)

	ctx := context.Background()

	if args.Source == "" {
		args.Source = fetchers.FREE_GAME_FINDINGS_URL
	}

	redditHtmlExtractor := data.NewRedditBrowserPageFetcher(http.DefaultClient)
	htmlExtractor := data.NewBrowserPageFetcher(http.DefaultClient)

	llmClient, err := api.ClientFromEnvironment()
	if err != nil {
		log.Fatalf("%s", err.Error())
	}

	storage := &InspectStorage{}

	fetcher := fetchers.NewFreeGameFindingsFetcher(args.Source, &redditHtmlExtractor, storage)
	summaryExtractor := data.NewBatchSummaryExtractor(llmClient)

	fetch, err := fetcher.Fetch(context.Background(), args.Since.Time)
	if err != nil {
		log.Fatalf("%s", err.Error())
	}

	links := filterLinks(fetch.Links)

	var urls []string
	for _, link := range links {
		fmt.Printf("Title:%s\n", link.Title)
		fmt.Printf("Time:%s\n", link.Date)
		fmt.Printf("Link:%s\n", link.Link)
		urls = append(urls, link.Link)
	}

	htmlPages, err := utils.GetContentFromUrls(ctx, &htmlExtractor, urls)
	if err != nil {
		log.Fatalf("%s", err.Error())
	}

	fmt.Println("Running summarizer")

	resp, err := summaryExtractor.SummarizePages(context.Background(), htmlPages)
	if err != nil {
		log.Fatalf("%s", err.Error())
	}
	for _, game := range resp.Games {
		summary := fmt.Sprintf("Title: %s\n%s\nGenre: %s\nDescription: %s\n", game.Title, game.Discount, game.Genre, game.Description)
		fmt.Printf("Summary:\n%+v\n", summary)
	}
}

func filterLinks(links []fetchers.Link) []fetchers.Link {
	filteredLinks := []fetchers.Link{}
	for _, link := range links {
		if fetchers.IsLinkAllowed(link.Link) {
			filteredLinks = append(filteredLinks, link)
		}
	}
	return filteredLinks
}
