package search

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

type GoogleProvider struct {
	APIKey string
	CX     string // Search Engine ID
	Client *http.Client
}

type googleResponse struct {
	Items []struct {
		Title   string `json:"title"`
		Link    string `json:"link"`
		Snippet string `json:"snippet"`
	} `json:"items"`
}

func NewGoogleProvider(apiKey, cx string) *GoogleProvider {
	return &GoogleProvider{
		APIKey: apiKey,
		CX:     cx,
		Client: &http.Client{Timeout: 10 * time.Second},
	}
}

func (p *GoogleProvider) Name() string {
	return "Google"
}

func (p *GoogleProvider) Search(ctx context.Context, query string) ([]SearchResult, error) {
	if p.APIKey == "" || p.CX == "" {
		return nil, fmt.Errorf("Google API key or CX is not set")
	}

	searchURL := fmt.Sprintf("https://www.googleapis.com/customsearch/v1?key=%s&cx=%s&q=%s",
		p.APIKey, p.CX, url.QueryEscape(query))

	req, err := http.NewRequestWithContext(ctx, "GET", searchURL, nil)
	if err != nil {
		return nil, err
	}

	resp, err := p.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Google API error: status %d", resp.StatusCode)
	}

	var data googleResponse
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}

	results := make([]SearchResult, len(data.Items))
	for i, r := range data.Items {
		results[i] = SearchResult{
			Title:   r.Title,
			URL:     r.Link,
			Snippet: r.Snippet,
		}
	}

	return results, nil
}
