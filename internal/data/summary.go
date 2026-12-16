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
	GameDetected bool   `json:"game_detected"`
	Title        string `json:"title"`
	Genre        string `json:"genre"`
	Description  string `json:"description"`
	Discount     string `json:"type_of_deal"`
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
3. "game_detected": Set to 'true' only if the page describes or references at least one specific video game (with a recognizable title or concrete game details). Set to 'false' if the page contains only generic site/store/promo information, articles about gaming trends/hardware/industry news without a specific game, or unrelated content.
4. "title": Extract the specific game title. If "game_detected" is 'false' or the title is missing, return "". Do not use store slogans, category names, or generic terms (e.g., "Indie Games", "Weekend Deal") as titles.
5. "genre": Extract standard gameplay genres (e.g., "Action, RPG"). STRICTLY DO NOT use promotional terms (e.g., "Giveaway", "Free", "Sale") or platforms/tags as genres. If "game_detected" is 'false' or no genre is listed, return "".
6. "description": Write a concise 1–2 sentence summary of what the game is, joined with a single period per sentence. If "game_detected" is 'false' or game details are missing, return "". Do not summarize generic page text or promotional offers.
7. "type_of_deal": Extract the pricing or discount status (e.g., "100% OFF / Free", "50% OFF"). If "game_detected" is 'false' or no pricing/deal info is present, return "".`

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
