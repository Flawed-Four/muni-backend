package llm

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"google.golang.org/genai"

	"github.com/Flawed-Four/muni-backend/internal/config"
	"github.com/Flawed-Four/muni-backend/internal/domain"
)

const (
	// batchEmbedContents takes at most 100 texts.
	maxEmbedBatch = 100
	// The model reads 8,192 tokens and silently drops the rest, so a longer
	// text is cut first only to keep the request small.
	maxEmbedRunes = 32_000
)

// GeminiEmbedder implements domain.Embedder and is safe for concurrent use.
//
// Gemini Embedding 2 ignores task_type and reads the task from the text, so
// queries and documents get the prefixes Google documents for search. Another
// model family may need another format.
type GeminiEmbedder struct {
	client  *genai.Client
	model   string
	retries *genai.HTTPRetryOptions
}

// NewGeminiEmbedder fails if the API key is rejected or the model does not exist.
func NewGeminiEmbedder(cfg *config.Config) (*GeminiEmbedder, func(), error) {
	c := cfg.Gemini

	switch {
	// Without a key the SDK would silently read one from the environment.
	case c.APIKey == "":
		return nil, nil, errors.New("gemini api key is not set")
	case c.EmbeddingModel == "":
		return nil, nil, errors.New("gemini embedding model is not set")
	// A zero timeout means "never time out" to http.Client.
	case c.EmbeddingTimeout <= 0:
		return nil, nil, fmt.Errorf("gemini embedding timeout must be positive, got %s", c.EmbeddingTimeout)
	case c.MaxRetries < 0:
		return nil, nil, fmt.Errorf("gemini max retries must not be negative, got %d", c.MaxRetries)
	}

	ctx, cancel := context.WithTimeout(context.Background(), c.EmbeddingTimeout)
	defer cancel()

	client, cleanup, err := newClient(ctx, c.APIKey, c.BaseURL, c.EmbeddingTimeout)
	if err != nil {
		return nil, nil, err
	}
	if _, err := client.Models.Get(ctx, c.EmbeddingModel, nil); err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("check gemini embedding model %q: %w", c.EmbeddingModel, err)
	}

	return &GeminiEmbedder{
		client: client,
		model:  c.EmbeddingModel,
		// Like retryConfig: retry 408, 429, 5xx and connection errors,
		// backing off from 0.5 s to 8 s.
		retries: &genai.HTTPRetryOptions{
			Attempts:     new(int32(c.MaxRetries + 1)),
			InitialDelay: new(0.5),
			MaxDelay:     new(8.0),
		},
	}, cleanup, nil
}

func (e *GeminiEmbedder) Model() string { return e.model }

func (e *GeminiEmbedder) EmbedDocuments(ctx context.Context, docs []domain.EmbeddingDocument) ([][]float32, error) {
	if len(docs) == 0 {
		return nil, errors.New("gemini embed: no documents")
	}
	if len(docs) > maxEmbedBatch {
		return nil, fmt.Errorf("gemini embed: %d documents, at most %d per call", len(docs), maxEmbedBatch)
	}

	texts := make([]string, len(docs))
	for i, d := range docs {
		if strings.TrimSpace(d.Text) == "" {
			return nil, fmt.Errorf("gemini embed: document %d has no text", i)
		}
		title := strings.TrimSpace(d.Title)
		if title == "" {
			title = "none"
		}
		texts[i] = "title: " + title + " | text: " + truncateRunes(d.Text, maxEmbedRunes)
	}
	return e.embed(ctx, texts)
}

func (e *GeminiEmbedder) EmbedQuery(ctx context.Context, query string) ([]float32, error) {
	if strings.TrimSpace(query) == "" {
		return nil, errors.New("gemini embed: empty query")
	}
	vectors, err := e.embed(ctx, []string{"task: search result | query: " + truncateRunes(query, maxEmbedRunes)})
	if err != nil {
		return nil, err
	}
	return vectors[0], nil
}

func (e *GeminiEmbedder) embed(ctx context.Context, texts []string) ([][]float32, error) {
	// One Content per text: a single Content with several parts would be
	// embedded as one aggregated vector.
	contents := make([]*genai.Content, len(texts))
	for i, t := range texts {
		contents[i] = genai.NewContentFromText(t, genai.RoleUser)
	}

	resp, err := e.client.Models.EmbedContent(ctx, e.model, contents, &genai.EmbedContentConfig{
		OutputDimensionality: new(int32(domain.EmbeddingDimensions)),
		HTTPOptions:          &genai.HTTPOptions{RetryOptions: e.retries},
	})
	if err != nil {
		return nil, fmt.Errorf("gemini embed: %w: %w", domain.ErrEmbeddingUnavailable, err)
	}
	if len(resp.Embeddings) != len(texts) {
		return nil, fmt.Errorf("gemini embed: got %d embeddings for %d texts", len(resp.Embeddings), len(texts))
	}

	vectors := make([][]float32, len(texts))
	for i, emb := range resp.Embeddings {
		if emb == nil || len(emb.Values) != domain.EmbeddingDimensions {
			return nil, fmt.Errorf("gemini embed: embedding %d does not have %d dimensions", i, domain.EmbeddingDimensions)
		}
		vectors[i] = emb.Values
	}
	return vectors, nil
}

func truncateRunes(s string, n int) string {
	i := 0
	for pos := range s {
		if i == n {
			return s[:pos]
		}
		i++
	}
	return s
}
