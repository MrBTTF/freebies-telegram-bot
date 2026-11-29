package data

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	cloudflarebp "github.com/DaRealFreak/cloudflare-bp-go"
	"github.com/chromedp/chromedp"
)

const RedditScrolls = 2
const RedditPostSelector = `shreddit-post`

type headerRoundTripper struct {
	base    http.RoundTripper
	headers map[string]string
}

func (rt *headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	base := rt.base
	if base == nil {
		base = http.DefaultTransport
	}

	cloned := req.Clone(req.Context())
	for k, v := range rt.headers {
		if cloned.Header.Get(k) == "" { // preserve per-request overrides if already set
			cloned.Header.Set(k, v)
		}
	}

	return base.RoundTrip(cloned)
}

type HtmlPageFetcher struct {
	httpClient *http.Client
}

func NewHtmlPageFetcher(httpClient *http.Client) HtmlPageFetcher {
	httpClient.Transport = cloudflarebp.AddCloudFlareByPass(httpClient.Transport)
	// Emulate a standard Chrome browser request
	httpClient.Transport = &headerRoundTripper{
		base: httpClient.Transport,
		headers: map[string]string{
			"User-Agent":                "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
			"Accept":                    "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8",
			"Accept-Language":           "en-US,en;q=0.9",
			"Cache-Control":             "max-age=0",
			"Sec-Ch-Ua":                 `"Not_A Brand";v="8", "Chromium";v="120", "Google Chrome";v="120"`,
			"Sec-Ch-Ua-Mobile":          "?0",
			"Sec-Ch-Ua-Platform":        `"Windows"`,
			"Sec-Fetch-Dest":            "document",
			"Sec-Fetch-Mode":            "navigate",
			"Sec-Fetch-Site":            "none",
			"Sec-Fetch-User":            "?1",
			"Upgrade-Insecure-Requests": "1",
		},
	}

	return HtmlPageFetcher{httpClient}
}

func (hpf *HtmlPageFetcher) GetHtml(ctx context.Context, url string) (string, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return "", fmt.Errorf("Error making request: %w", err)
	}
	res, err := hpf.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("Error making request to Free Game Findings: %w", err)
	}
	defer res.Body.Close()

	if res.StatusCode != 200 {
		return "", fmt.Errorf("status code error: %d %s", res.StatusCode, res.Status)
	}

	body, err := io.ReadAll(res.Body)
	if err != nil {
		return "", fmt.Errorf("error reading body: %w", err)
	}

	return string(body), nil
}

type BrowserPageFetcher struct {
	httpClient *http.Client
}

func NewBrowserPageFetcher(httpClient *http.Client) BrowserPageFetcher {
	return BrowserPageFetcher{httpClient}
}

func (bpf *BrowserPageFetcher) GetHtml(ctx context.Context, url string) (string, error) {
	return getHtml(ctx, url, false)
}

type RedditBrowserPageFetcher struct {
	httpClient *http.Client
}

func NewRedditBrowserPageFetcher(httpClient *http.Client) RedditBrowserPageFetcher {
	return RedditBrowserPageFetcher{httpClient}
}

func (bpf *RedditBrowserPageFetcher) GetHtml(ctx context.Context, url string) (string, error) {
	return getHtml(ctx, url, true)
}

func getHtml(ctx context.Context, url string, reddit bool) (string, error) {
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		// chromedp.Flag("headless", false),
		// chromedp.Flag("disable-gpu", false),
		// chromedp.WindowSize(1280, 900),
		chromedp.UserAgent("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"),
	)

	allocCtx, cancelAlloc := chromedp.NewExecAllocator(ctx, opts...)
	defer cancelAlloc()

	ctx, cancelCtx := chromedp.NewContext(allocCtx)
	defer cancelCtx()

	ctx, cancelTimeout := context.WithTimeout(ctx, 45*time.Second)
	defer cancelTimeout()

	steps := []chromedp.Action[chromedp.Void]{
		chromedp.Navigate(url),
	}

	if reddit {
		steps = append(steps, chromedp.WaitReady(RedditPostSelector))
	}

	if err := chromedp.Do(ctx,
		steps...,
	); err != nil {
		return "", fmt.Errorf("failed to navigate url '%s': %w", url, err)
	}

	_, err := chromedp.Run(ctx, chromedp.Poll[bool](
		`document.body !== null`,
		chromedp.WithPollingInterval(250*time.Millisecond),
		chromedp.WithPollingTimeout(10*time.Second),
	))
	if err != nil {
		return "", fmt.Errorf("document.body never became available for url '%s': %w", url, err)
	}

	if reddit {
		countExpr := fmt.Sprintf(`document.querySelectorAll('%s').length`, RedditPostSelector)

		for i := range RedditScrolls {
			beforeCount, err := chromedp.Run(ctx, chromedp.Evaluate[int](countExpr))
			if err != nil {
				return "", fmt.Errorf("failed to count posts on scroll %d for url '%s': %w", i, url, err)
			}

			if err := chromedp.Do(ctx,
				chromedp.Evaluate[chromedp.Void](`window.scrollTo(0, document.body.scrollHeight)`),
			); err != nil {
				return "", fmt.Errorf("failed to scroll on iteration %d for url '%s': %w", i, url, err)
			}

			pollExpr := fmt.Sprintf(`document.querySelectorAll('%s').length > %d`, RedditPostSelector, beforeCount)
			_, _ = chromedp.Run(ctx, chromedp.Poll[any](pollExpr,
				chromedp.WithPollingInterval(500*time.Millisecond),
				chromedp.WithPollingTimeout(8*time.Second),
			))
		}
	}

	fullHTML, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.documentElement.outerHTML`))
	if err != nil {
		return "", fmt.Errorf("failed to capture html for url '%s': %w", url, err)
	}
	return fullHTML, nil
}
