package llm

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"google.golang.org/genai"
)

// newClient returns a Gemini API client and a cleanup that closes its idle
// connections. timeout bounds each HTTP attempt, not a whole retry loop.
// An empty baseURL means Google's endpoint.
func newClient(ctx context.Context, apiKey, baseURL string, timeout time.Duration) (*genai.Client, func(), error) {
	httpClient := &http.Client{
		Transport: http.DefaultTransport.(*http.Transport).Clone(),
		Timeout:   timeout,
		// Don't follow redirects: they would send the API key to another host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	cleanup := httpClient.CloseIdleConnections

	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:      apiKey,
		Backend:     genai.BackendGeminiAPI,
		HTTPClient:  httpClient,
		HTTPOptions: genai.HTTPOptions{BaseURL: baseURL},
	})
	if err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("create gemini client: %w", err)
	}
	return client, cleanup, nil
}
