package utils

import (
	"context"
	"fmt"
)

type HtmlExtractor interface {
	GetHtml(ctx context.Context, url string) (string, error)
}

func GetContentFromUrls(ctx context.Context, htmlExtractor HtmlExtractor, urls []string) ([]string, error) {
	var htmlPages []string
	for _, url := range urls {
		body, err := htmlExtractor.GetHtml(ctx, url)
		if err != nil {
			return nil, fmt.Errorf("failed get html for url '%s': %w", url, err)
		}
		htmlPages = append(htmlPages, string(body))
	}
	return htmlPages, nil
}
