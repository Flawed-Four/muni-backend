package integration

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Flawed-Four/muni-backend/internal/config"
	"github.com/Flawed-Four/muni-backend/internal/domain"
	"github.com/Flawed-Four/muni-backend/internal/infrastructure/llm"
)

func newEmbedder(t *testing.T) *llm.GeminiEmbedder {
	t.Helper()
	requireGeminiKey(t)
	e, cleanup, err := llm.NewGeminiEmbedder(testCfg)
	if err != nil {
		t.Fatalf("NewGeminiEmbedder: %v", err)
	}
	t.Cleanup(cleanup)
	return e
}

func cosine(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	return dot / math.Sqrt(na*nb)
}

func TestGeminiEmbedder_RejectsInvalidConfig(t *testing.T) {
	valid := config.GeminiConfig{
		APIKey:           "test-key",
		EmbeddingModel:   "gemini-embedding-2",
		EmbeddingTimeout: time.Second,
		MaxRetries:       1,
	}
	tests := []struct {
		name   string
		change func(*config.GeminiConfig)
		want   string
	}{
		{"no api key", func(c *config.GeminiConfig) { c.APIKey = "" }, "api key is not set"},
		{"no model", func(c *config.GeminiConfig) { c.EmbeddingModel = "" }, "embedding model is not set"},
		{"zero timeout", func(c *config.GeminiConfig) { c.EmbeddingTimeout = 0 }, "timeout must be positive"},
		{"negative retries", func(c *config.GeminiConfig) { c.MaxRetries = -1 }, "retries must not be negative"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := *testCfg
			cfg.Gemini = valid
			tt.change(&cfg.Gemini)

			_, _, err := llm.NewGeminiEmbedder(&cfg)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("NewGeminiEmbedder error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

// Tests our timeout against a server that never answers, not Gemini itself.
func TestGeminiEmbedder_TimeoutBoundsStalledServer(t *testing.T) {
	addr := stalledServer(t)

	const timeout = 300 * time.Millisecond
	cfg := *testCfg
	cfg.Gemini = config.GeminiConfig{
		APIKey:           "test-key",
		EmbeddingModel:   "gemini-embedding-2",
		EmbeddingTimeout: timeout,
		BaseURL:          "http://" + addr.String(),
	}

	start := time.Now()
	_, _, err := llm.NewGeminiEmbedder(&cfg)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("NewGeminiEmbedder succeeded against a server that never answers")
	}
	if elapsed > 10*timeout {
		t.Fatalf("NewGeminiEmbedder returned after %s, want it bounded by the %s timeout", elapsed, timeout)
	}
}

func TestGeminiEmbedder_InvalidAPIKey(t *testing.T) {
	requireGeminiKey(t)
	cfg := *testCfg
	cfg.Gemini.APIKey = "invalid-key"

	if _, _, err := llm.NewGeminiEmbedder(&cfg); err == nil {
		t.Fatal("NewGeminiEmbedder accepted an invalid API key")
	}
}

func TestGeminiEmbedder_UnknownModel(t *testing.T) {
	requireGeminiKey(t)
	cfg := *testCfg
	cfg.Gemini.EmbeddingModel = "gemini-embedding-does-not-exist"

	if _, _, err := llm.NewGeminiEmbedder(&cfg); err == nil {
		t.Fatal("NewGeminiEmbedder accepted an unknown model")
	}
}

func TestGeminiEmbedder_QueryIsClosestToMatchingDocument(t *testing.T) {
	e := newEmbedder(t)
	if e.Model() != testCfg.Gemini.EmbeddingModel {
		t.Fatalf("Model() = %q, want %q", e.Model(), testCfg.Gemini.EmbeddingModel)
	}

	docs := []domain.EmbeddingDocument{
		{Title: "Rendang", Text: "Masak daging sapi dengan santan, cabai dan rempah selama tiga jam."},
		{Title: "Sprint planning", Text: "Rapat tim hari Senin jam 10 untuk membahas backlog dan target sprint."},
		{Text: "Ganti oli motor setiap 3.000 km dan cek tekanan ban."}, // no title
	}
	vectors, err := e.EmbedDocuments(context.Background(), docs)
	if err != nil {
		t.Fatalf("EmbedDocuments: %v", err)
	}
	if len(vectors) != len(docs) {
		t.Fatalf("got %d vectors for %d documents", len(vectors), len(docs))
	}
	for i, v := range vectors {
		if len(v) != domain.EmbeddingDimensions {
			t.Fatalf("vector %d has %d dimensions, want %d", i, len(v), domain.EmbeddingDimensions)
		}
	}

	query, err := e.EmbedQuery(context.Background(), "resep masakan daging")
	if err != nil {
		t.Fatalf("EmbedQuery: %v", err)
	}
	if len(query) != domain.EmbeddingDimensions {
		t.Fatalf("query vector has %d dimensions, want %d", len(query), domain.EmbeddingDimensions)
	}

	best := 0
	for i := range vectors {
		if cosine(query, vectors[i]) > cosine(query, vectors[best]) {
			best = i
		}
	}
	if best != 0 {
		t.Fatalf("query is closest to document %d (%q), want the recipe", best, docs[best].Text)
	}
}

// A text far over the model's 8,192 tokens is cut, not rejected.
func TestGeminiEmbedder_LongDocument(t *testing.T) {
	e := newEmbedder(t)

	long := strings.Repeat("Catatan panjang tentang rencana proyek. ", 2_000) // ~80,000 runes
	vectors, err := e.EmbedDocuments(context.Background(), []domain.EmbeddingDocument{{Title: "Long", Text: long}})
	if err != nil {
		t.Fatalf("EmbedDocuments: %v", err)
	}
	if len(vectors[0]) != domain.EmbeddingDimensions {
		t.Fatalf("vector has %d dimensions, want %d", len(vectors[0]), domain.EmbeddingDimensions)
	}
}

func TestGeminiEmbedder_RejectsInvalidInput(t *testing.T) {
	e := newEmbedder(t)
	ctx := context.Background()

	tooMany := make([]domain.EmbeddingDocument, 101)
	for i := range tooMany {
		tooMany[i] = domain.EmbeddingDocument{Text: "x"}
	}
	calls := map[string]func() error{
		"no documents": func() error {
			_, err := e.EmbedDocuments(ctx, nil)
			return err
		},
		"document without text": func() error {
			_, err := e.EmbedDocuments(ctx, []domain.EmbeddingDocument{{Title: "t", Text: "  "}})
			return err
		},
		"too many documents": func() error {
			_, err := e.EmbedDocuments(ctx, tooMany)
			return err
		},
		"empty query": func() error {
			_, err := e.EmbedQuery(ctx, " ")
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			err := call()
			if err == nil {
				t.Fatal("invalid input was accepted")
			}
			// A caller bug, not an outage.
			if errors.Is(err, domain.ErrEmbeddingUnavailable) {
				t.Fatalf("error = %v, want it not to be ErrEmbeddingUnavailable", err)
			}
		})
	}
}

func TestGeminiEmbedder_FailedCallIsUnavailable(t *testing.T) {
	e := newEmbedder(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := e.EmbedQuery(ctx, "hello")
	if !errors.Is(err, domain.ErrEmbeddingUnavailable) || !strings.HasPrefix(err.Error(), "gemini embed: ") {
		t.Fatalf("error = %v, want gemini embed: followed by ErrEmbeddingUnavailable", err)
	}
}
