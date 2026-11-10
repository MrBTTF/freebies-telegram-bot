package data

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/ollama/ollama/api"
)

type GameSummary struct {
	Title       string `json:"title"`
	Genre       string `json:"genre"`
	Description string `json:"description"`
	Discount    string `json:"type_of_deal"`
}

type BatchGameSummaryResponse struct {
	Games []GameSummary `json:"games"`
}

type BatchSummaryExtractor struct {
	llmClient *api.Client
}

func NewBatchSummaryExtractor(llmClient *api.Client) BatchSummaryExtractor {
	return BatchSummaryExtractor{
		llmClient,
	}
}

func (bse *BatchSummaryExtractor) SummarizePages(ctx context.Context, htmlPages []string) (BatchGameSummaryResponse, error) {
	var pagesBuilder strings.Builder

	for i, pageHtml := range htmlPages {
		pageHtml = stripHTML(pageHtml)
		pagesBuilder.WriteString(fmt.Sprintf("<page index=\"%d\">\n", i+1))
		pagesBuilder.WriteString(pageHtml)
		pagesBuilder.WriteString("\n</page>\n\n")
	}
	batchGameSummaryResponse, err := bse.summarize(ctx, pagesBuilder.String())
	if err != nil {
		return BatchGameSummaryResponse{}, fmt.Errorf("failed to summarize pages: %w", err)
	}
	return batchGameSummaryResponse, nil
}

func (bse *BatchSummaryExtractor) summarize(ctx context.Context, pagesConcatenated string) (BatchGameSummaryResponse, error) {
	systemPrompt := `You are an automated game data extraction engine. Extract video game details from the provided web pages.

1. Output MUST match the requested JSON schema.
2. For each <page> input, output exactly one game object in the "games" array, maintaining the exact sequence.
3. "title": Extract the game title. If missing, return "".
4. "genre": Extract standard gameplay genres (e.g., "Action, RPG"). STRICTLY DO NOT use promotional terms like "Giveaway", "Free", or "Sale" as genres. If no genre is listed, return "".
5. "description": Write a concise 1-2 sentence summary of what the game is, concatenated by a dot. If missing, return "".
6. "type_of_deal": Extract the pricing or discount status (e.g., "100% OFF / Free", "50% OFF"). If missing, return "".`

	userPrompt := fmt.Sprintf("Extract data for the following pages:\n\n%s", pagesConcatenated)

	noStream := false

	req := &api.ChatRequest{
		Model:  "gemma4:e4b",
		Format: json.RawMessage(`"json"`),
		Messages: []api.Message{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userPrompt},
		},
		Options: map[string]interface{}{
			"num_ctx": 131072,
		},
		Stream: &noStream,
	}

	var response BatchGameSummaryResponse

	err := bse.llmClient.Chat(ctx, req, func(resp api.ChatResponse) error {
		// fmt.Println("Content:", resp.Message.Content)
		return json.Unmarshal([]byte(resp.Message.Content), &response)
	})
	if err != nil {
		return BatchGameSummaryResponse{}, fmt.Errorf("chat failed: %w", err)
	}

	return response, nil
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
