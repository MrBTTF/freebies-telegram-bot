package fetchers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/ollama/ollama/api"
)

const (
	PIKABU_URL             = "https://pikabu.ru/tag/%D0%A5%D0%B0%D0%BB%D1%8F%D0%B2%D0%B0/hot?cl=steam"
	EPIC_GAMES_URL         = "https://beebom.com/epic-games-free-games-list/"
	FREE_GAME_FINDINGS_URL = "https://reddit.com/r/FreeGameFindings/new/"

	REDDIT_TIMESTAMP_LAYOUT = "2006-01-02T15:04:05.999999-0700"
)

type Fetch struct {
	Id    int64
	Links []Link
}

type Link struct {
	Link        string
	Title       string
	Description string
	Date        time.Time
}

type FetchStorage interface {
	StoreFetch(ctx context.Context) (int64, error)
	StoreBody(ctx context.Context, fetchId int64, body string) error
	StoreError(ctx context.Context, fetchId int64, errorStr string) error
	DeleteFetch(ctx context.Context, id int64) error
	DeleteFetchesOlderThan(ctx context.Context, deadline time.Time) (int64, error)
	StorePost(ctx context.Context, fetch_id int64, link, title, description string, postedAt time.Time) error
}

type FreeGameFindingsFetcher struct {
	url        string
	httpClient *http.Client
	storage    FetchStorage
}

func NewFreeGameFindingsFetcher(url string, httpClient *http.Client, storage FetchStorage) FreeGameFindingsFetcher {
	return FreeGameFindingsFetcher{
		url,
		httpClient,
		storage,
	}
}

func (f FreeGameFindingsFetcher) Fetch(ctx context.Context, sinceTime time.Time) (Fetch, error) {
	fetchId, err := f.storage.StoreFetch(ctx)
	if err != nil {
		return Fetch{}, fmt.Errorf("Error storing a fetch: %w", err)
	}

	req, err := http.NewRequest("GET", f.url, nil)
	if err != nil {
		if err := f.storage.StoreError(ctx, fetchId, err.Error()); err != nil {
			return Fetch{}, fmt.Errorf("Error storing error for fetch '%d': %w", fetchId, err)
		}
		return Fetch{}, fmt.Errorf("Error making request: %w", err)
	}

	// Emulate a standard Chrome browser request
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Cache-Control", "max-age=0")
	req.Header.Set("Sec-Ch-Ua", `"Not_A Brand";v="8", "Chromium";v="120", "Google Chrome";v="120"`)
	req.Header.Set("Sec-Ch-Ua-Mobile", "?0")
	req.Header.Set("Sec-Ch-Ua-Platform", `"Windows"`)
	req.Header.Set("Sec-Fetch-Dest", "document")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Sec-Fetch-Site", "none")
	req.Header.Set("Sec-Fetch-User", "?1")
	req.Header.Set("Upgrade-Insecure-Requests", "1")

	res, err := f.httpClient.Do(req)
	if err != nil {
		if err := f.storage.StoreError(ctx, fetchId, err.Error()); err != nil {
			return Fetch{}, fmt.Errorf("Error storing error for fetch '%d': %w", fetchId, err)
		}
		return Fetch{}, fmt.Errorf("Error making request to Free Game Findings: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return Fetch{}, fmt.Errorf("status code error: %d %s", res.StatusCode, res.Status)
	}

	body, err := io.ReadAll(res.Body)
	if err != nil {
		return Fetch{}, fmt.Errorf("Error reading body: %w", err)
	}

	err = f.storage.StoreBody(ctx, fetchId, string(body))
	if err != nil {
		if err := f.storage.StoreError(ctx, fetchId, err.Error()); err != nil {
			return Fetch{}, fmt.Errorf("Error storing error for fetch '%d': %w", fetchId, err)
		}
		return Fetch{}, fmt.Errorf("Error storing body for fetch '%d': %w", fetchId, err)
	}

	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		if err := f.storage.StoreError(ctx, fetchId, err.Error()); err != nil {
			return Fetch{}, fmt.Errorf("Error storing error for fetch '%d': %w", fetchId, err)
		}
		return Fetch{}, fmt.Errorf("Error reading response body from Free Game Findings: %w", err)
	}

	links := []Link{}
	doc.
		Find("shreddit-feed article shreddit-post").
		EachWithBreak(func(i int, post *goquery.Selection) bool {
			datetime, _ := post.Attr("created-timestamp")

			date, err := time.Parse(REDDIT_TIMESTAMP_LAYOUT, datetime)
			if err != nil {
				log.Println(err)
				return false
			}
			if !date.UTC().After(sinceTime) {
				return false
			}
			// fmt.Println("Game:")
			// fmt.Println(date)

			title, _ := post.Attr("post-title")
			href, _ := post.Attr("content-href")

			if !isLinkAllowed(href) {
				return true
			}

			description := ""
			// _, description, err := summarizeGamePage(ctx, href)
			// if err != nil {
			// 	log.Println(err)
			// }

			link := Link{href, title, description, date}
			links = append(links, link)

			err = f.storage.StorePost(ctx, fetchId, link.Link, link.Title, link.Description, link.Date)
			if err != nil {
				log.Println(err)
			}

			return true
		})

	if len(links) == 0 {
		err := f.storage.DeleteFetch(ctx, fetchId)
		if err != nil {
			log.Println(fmt.Errorf("Error deleting fetch id '%d': %w", fetchId, err))
		}
	}
	return Fetch{fetchId, links}, nil
}

func summarizeGamePage(ctx context.Context, url string) (string, string, error) {
	if strings.HasPrefix(url, "/r/") {
		return "", "", nil // TODO: properly handle invalid links in fetchers module
	}

	client := http.Client{
		Timeout: 30 * time.Second,
	}
	res, err := client.Get(url)
	if err != nil {
		return "", "", fmt.Errorf("scraping failed: %w", err)
	}

	body, err := io.ReadAll(res.Body)
	if err != nil {
		return "", "", fmt.Errorf("Error reading body: %w", err)
	}

	article := string(body)
	article = stripHTML(article)

	llmClient, err := api.ClientFromEnvironment()
	if err != nil {
		return "", "", err
	}

	systemPrompt := `You are a precise data extraction assistant. Your task is to extract video game details from store web pages.

STRICT FIELD RULES:
- "title": Name of the video game. Return "" if not found.
- "genre": The gameplay genre or tags (e.g., "Action RPG", "FPS", "Strategy"). DO NOT use promo terms like "Giveaway", "Freebie", or "Discount" as genres. Return "" if no genre/tag is explicitly listed.
- "description": A concise summary of what the game is about (1-2 short sentences concatenated by a dot). Return "" if not found.
- "type_of_deal": The deal offer status (e.g., "100% OFF / Free", "75% OFF", "Free to Play", "Key Giveaway"). Return "" if not found.

GENERAL RULES:
- Extract ONLY facts directly stated in the text.
- If a field is missing, ambiguous, or not found, set its value to "" (an empty string).`

	userPrompt := fmt.Sprintf("Extract the game details from this web page text:\n\n%s", article)

	noStream := false

	req := &api.ChatRequest{
		Model:  "glm4",
		Format: json.RawMessage(`"json"`),
		Messages: []api.Message{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userPrompt},
		},
		Stream: &noStream,
	}

	var summary struct {
		Title       string `json:"title"`
		Genre       string `json:"genre"`
		Description string `json:"description"`
		Discount    string `json:"type_of_deal"`
	}

	err = llmClient.Chat(ctx, req, func(resp api.ChatResponse) error {
		fmt.Println(resp.Message.Content)
		return json.Unmarshal([]byte(resp.Message.Content), &summary)
	})
	if err != nil {
		return "", "", fmt.Errorf("chat failed: %w", err)
	}

	description := fmt.Sprintf("%s\nGenre: %s\nDescription: %s\n", summary.Discount, summary.Genre, summary.Description)

	return summary.Title, description, nil
}

func stripHTML(rawHTML string) string {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(rawHTML))
	if err != nil {
		return rawHTML
	}

	// Remove script, style, and metadata tags that leak JSON keys
	doc.Find("script, style, noscript, svg, header, footer, nav").Each(func(i int, s *goquery.Selection) {
		s.Remove()
	})

	return doc.Text() // Returns pure visible text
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

type EpicGamesFetcher struct {
	httpClient *http.Client
}

func (f EpicGamesFetcher) Fetch(sinceTime time.Time) ([]string, error) {
	res, err := f.httpClient.Get(EPIC_GAMES_URL)
	if err != nil {
		return []string{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		log.Fatalf("status code error: %d %s", res.StatusCode, res.Status)
	}

	doc, err := goquery.NewDocumentFromReader(res.Body)
	if err != nil {
		return []string{}, err
	}

	links := []string{}
	doc.Find("figure.wp-block-table").Children().Find("tbody").Children().Each(func(i int, tr *goquery.Selection) {
		td_games := tr.Children().First()
		// td_dates := td_games.Next().Text()
		// start := strings.Split(td_dates, "-")[0]
		// game_start := time.

		hrefs := td_games.Find("a").Map(func(i int, link *goquery.Selection) string {
			result, _ := link.Attr("href")
			return result
		})
		links = append(links, hrefs...)
	})
	return links[:5], nil
}

type PikabuFetcher struct {
	httpClient *http.Client
}

func (pf PikabuFetcher) Fetch(sinceTime time.Time) ([]string, error) {
	res, err := pf.httpClient.Get(PIKABU_URL)
	if err != nil {
		return []string{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		log.Fatalf("status code error: %d %s", res.StatusCode, res.Status)
	}

	doc, err := goquery.NewDocumentFromReader(res.Body)
	if err != nil {
		return []string{}, err
	}

	links := []string{}
	doc.Find("article").Each(func(i int, s *goquery.Selection) {
		datetime, exists := s.Find(".caption.story__datetime.hint").Attr("datetime")
		if !exists {
			log.Println("attribute datetime not found")
			return
		}

		date, err := time.Parse(time.RFC3339, datetime)
		if err != nil {
			log.Println(err)
			return
		}
		if !date.After(sinceTime) {
			return
		}

		title := s.Find(".story__title")
		link, exists := title.Find("a").Attr("href")
		log.Println(link)
		if !exists {
			log.Println("attribute href not found")
			return
		}

		// TODO: pagination
		links = append(links, link)
	})

	sort.Sort(sort.Reverse(sort.StringSlice(links)))
	return links, nil
}
