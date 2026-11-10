package utils

import (
	"fmt"
	"io"
	"net/http"
)

func GetContentFromUrls(httpClient *http.Client, urls []string) ([]string, error) {
	var htmlPages []string
	for _, url := range urls {
		res, err := httpClient.Get(url)
		if err != nil {
			return nil, fmt.Errorf("failed to page for url '%s': %w", url, err)
		}

		body, err := io.ReadAll(res.Body)
		if err != nil {
			return nil, fmt.Errorf("failed read body for url '%s': %w", url, err)
		}
		htmlPages = append(htmlPages, string(body))
	}
	return htmlPages, nil
}
