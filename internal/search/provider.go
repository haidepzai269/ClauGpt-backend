package search

import (
	"context"
)

// SearchResult đại diện cho một kết quả tìm kiếm
type SearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
	Score   float64 `json:"score"`
}

// SearchProvider là interface cho các dịch vụ tìm kiếm
type SearchProvider interface {
	Search(ctx context.Context, query string) ([]SearchResult, error)
	Name() string
}

// FallbackSearcher quản lý việc tìm kiếm với cơ chế fallback
type FallbackSearcher struct {
	providers []SearchProvider
}

func NewFallbackSearcher(providers ...SearchProvider) *FallbackSearcher {
	return &FallbackSearcher{providers: providers}
}

func (fs *FallbackSearcher) Search(ctx context.Context, query string) ([]SearchResult, string, error) {
	var lastErr error
	for _, p := range fs.providers {
		results, err := p.Search(ctx, query)
		if err == nil && len(results) > 0 {
			return results, p.Name(), nil
		}
		lastErr = err
	}
	return nil, "", lastErr
}
