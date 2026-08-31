package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	cloudflarebp "github.com/DaRealFreak/cloudflare-bp-go"
	"github.com/alexflint/go-arg"
	"github.com/freebies-telegram-bot/internal/fetchers"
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

func (is *InspectStorage) StoreError(ctx context.Context, fetchId int64, errorStr string) error {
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

	if args.Source == "" {
		args.Source = fetchers.FREE_GAME_FINDINGS_URL
	}

	httpClient := &http.Client{}
	httpClient.Transport = cloudflarebp.AddCloudFlareByPass(httpClient.Transport)

	storage := &InspectStorage{}

	fetcher := fetchers.NewFreeGameFindingsFetcher(args.Source, httpClient, storage)

	fetch, err := fetcher.Fetch(context.Background(), args.Since.Time)
	if err != nil {
		log.Fatalf("%s", err.Error())
	}

	links := filterLinks(fetch.Links)

	for _, link := range links {
		fmt.Printf("Title:%s\n", link.Title)
		fmt.Printf("Time:%s\n", link.Date)
		fmt.Printf("Link:%s\n", link.Link)
		fmt.Printf("Description:\n%s\n", link.Description)
	}
}

func filterLinks(links []fetchers.Link) []fetchers.Link {
	filteredLinks := []fetchers.Link{}
	for _, link := range links {
		if isLinkAllowed(link.Link) {
			filteredLinks = append(filteredLinks, link)
		}
	}
	return filteredLinks
}

var rules = map[string]func(link string) bool{
	"skip_amazon": func(link string) bool {
		return !strings.Contains(link, "amazon.com")
	},
	"skip_reddit": func(link string) bool {
		return !strings.HasPrefix(link, "/r/")
	},
	"skip_x_com": func(link string) bool {
		return !strings.HasPrefix(link, "https://x.com")
	},
}

func isLinkAllowed(link string) bool {
	for name, isAllowed := range rules {
		if !isAllowed(link) {
			fmt.Printf("Link %s is filtered by rule %s\n", link, name)
			return false
		}
	}
	return true
}
