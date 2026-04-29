package search

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

type SerperProvider struct {
	APIKey string
	Client *http.Client
}

type serperRequest struct {
	Q string `json:"q"`
}

type serperResponse struct {
	Organic []struct {
		Title   string `json:"title"`
		Link    string `json:"link"`
		Snippet string `json:"snippet"`
	} `json:"organic"`
}

func NewSerperProvider(apiKey string) *SerperProvider {
	return &SerperProvider{
		APIKey: apiKey,
		Client: &http.Client{Timeout: 10 * time.Second},
	}
}

func (p *SerperProvider) Name() string {
	return "Serper"
}

func (p *SerperProvider) Search(ctx context.Context, query string) ([]SearchResult, error) {
	if p.APIKey == "" || p.APIKey == "your_serper_key_here" {
		return nil, fmt.Errorf("Serper API key is not set")
	}

	reqBody, _ := json.Marshal(serperRequest{Q: query})

	req, err := http.NewRequestWithContext(ctx, "POST", "https://google.serper.dev/search", bytes.NewBuffer(reqBody))
	if err != nil {
		return nil, err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-KEY", p.APIKey)

	resp, err := p.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Serper API error: status %d", resp.StatusCode)
	}

	var data serperResponse
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}

	results := make([]SearchResult, len(data.Organic))
	for i, r := range data.Organic {
		results[i] = SearchResult{
			Title:   r.Title,
			URL:     r.Link,
			Snippet: r.Snippet,
		}
	}

	return results, nil
}
