package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Flawed-Four/muni-backend/internal/config"
	"github.com/Flawed-Four/muni-backend/internal/delivery/http/dto"
	"github.com/Flawed-Four/muni-backend/internal/domain"
	"github.com/Flawed-Four/muni-backend/internal/repository/postgres"
)

// storedEmbedding reads a note's embedding as pgvector text, its size and its model.
func storedEmbedding(t *testing.T, noteID string) (vector string, dims int, model string) {
	t.Helper()
	err := testPool.QueryRow(context.Background(),
		"SELECT embedding::text, vector_dims(embedding), embedding_model FROM notes WHERE id = $1", noteID).
		Scan(&vector, &dims, &model)
	if err != nil {
		t.Fatalf("read embedding of note %s: %v", noteID, err)
	}
	return vector, dims, model
}

func countNotes(t *testing.T) int {
	t.Helper()
	var n int
	if err := testPool.QueryRow(context.Background(), "SELECT count(*) FROM notes").Scan(&n); err != nil {
		t.Fatalf("count notes: %v", err)
	}
	return n
}

func doWith(t *testing.T, h http.Handler, method, path string, body any, token string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(body); err != nil {
		t.Fatalf("encode body: %v", err)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	return serve(h, req)
}

// geminiOutage forwards every request to the real Gemini API except those
// refuse matches, which it answers with 503, standing in for a Gemini outage. It
// returns the proxy's URL for GEMINI_BASE_URL and the number of requests refused.
func geminiOutage(t *testing.T, refuse func(*http.Request) bool) (string, *atomic.Int32) {
	t.Helper()
	gemini, err := url.Parse("https://generativelanguage.googleapis.com")
	if err != nil {
		t.Fatal(err)
	}
	proxy := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(gemini) }}

	var refused atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if refuse(r) {
			refused.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":503,"message":"The model is overloaded.","status":"UNAVAILABLE"}}`))
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &refused
}

// isEmbedCall matches the embedding requests of llm.GeminiEmbedder.
func isEmbedCall(r *http.Request) bool {
	return strings.HasSuffix(r.URL.Path, ":batchEmbedContents") || strings.HasSuffix(r.URL.Path, ":embedContent")
}

func TestNotesStoreEmbedding(t *testing.T) {
	resetDB(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")

	rec := do(t, http.MethodPost, "/api/v1/notes",
		dto.CreateNoteRequest{Title: "Rendang", Content: "Masak daging sapi dengan santan dan rempah."}, token)
	wantStatus(t, rec, http.StatusCreated)
	note := data[dto.NoteResponse](t, rec)

	created, dims, model := storedEmbedding(t, note.ID)
	if dims != domain.EmbeddingDimensions || model != testCfg.Gemini.EmbeddingModel {
		t.Fatalf("stored embedding has %d dimensions from %q, want %d from %q",
			dims, model, domain.EmbeddingDimensions, testCfg.Gemini.EmbeddingModel)
	}

	// An update embeds the new text.
	rec = do(t, http.MethodPut, "/api/v1/notes/"+note.ID,
		dto.UpdateNoteRequest{Title: "Servis motor", Content: "Ganti oli setiap 3.000 km."}, token)
	wantStatus(t, rec, http.StatusOK)
	if updated, _, _ := storedEmbedding(t, note.ID); updated == created {
		t.Fatal("embedding did not change when the note was updated")
	}

	// Content of only spaces passes validation and must still be embeddable.
	rec = do(t, http.MethodPost, "/api/v1/notes", dto.CreateNoteRequest{Title: "Judul saja", Content: "   "}, token)
	wantStatus(t, rec, http.StatusCreated)
}

func TestNotesFailWhenEmbeddingIsUnavailable(t *testing.T) {
	resetDB(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")
	rec := do(t, http.MethodPost, "/api/v1/notes", dto.CreateNoteRequest{Title: "Before", Content: "Original text."}, token)
	wantStatus(t, rec, http.StatusCreated)
	note := data[dto.NoteResponse](t, rec)

	baseURL, refused := geminiOutage(t, isEmbedCall)
	h := newTestHandler(t, func(c *config.Config) { c.Gemini.BaseURL = baseURL })
	attempts := int32(testCfg.Gemini.MaxRetries + 1)

	t.Run("create", func(t *testing.T) {
		refused.Store(0)
		logs := captureLogs(t)

		rec := doWith(t, h, http.MethodPost, "/api/v1/notes", dto.CreateNoteRequest{Title: "New", Content: "Text."}, token)
		wantStatus(t, rec, http.StatusServiceUnavailable)
		if msg := errorMessage(t, rec); msg != domain.ErrEmbeddingUnavailable.Error() {
			t.Fatalf("error message = %q, want only %q", msg, domain.ErrEmbeddingUnavailable.Error())
		}
		if n := countNotes(t); n != 1 {
			t.Fatalf("%d notes stored, want only the one created before the outage", n)
		}
		if got := refused.Load(); got != attempts {
			t.Fatalf("embedding was tried %d times, want %d (GEMINI_MAX_RETRIES + 1)", got, attempts)
		}
		// The client sees only the sentinel; the log line has Gemini's error.
		line := findLog(t, logs, "request")
		if line["level"] != "ERROR" || !strings.Contains(line["err"].(string), "gemini embed: ") {
			t.Fatalf("request log line = %v, want an ERROR with the gemini embed error", line)
		}
	})

	t.Run("update", func(t *testing.T) {
		before, _, _ := storedEmbedding(t, note.ID)

		rec := doWith(t, h, http.MethodPut, "/api/v1/notes/"+note.ID,
			dto.UpdateNoteRequest{Title: "After", Content: "Changed text."}, token)
		wantStatus(t, rec, http.StatusServiceUnavailable)

		rec = do(t, http.MethodGet, "/api/v1/notes/"+note.ID, nil, token)
		wantStatus(t, rec, http.StatusOK)
		if got := data[dto.NoteResponse](t, rec); got.Title != "Before" || got.Content != "Original text." {
			t.Fatalf("note after a failed update = %q / %q, want it unchanged", got.Title, got.Content)
		}
		if after, _, _ := storedEmbedding(t, note.ID); after != before {
			t.Fatal("embedding changed although the update failed")
		}
	})

	t.Run("search", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, searchPath(map[string]string{"q": "text"}), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := serve(h, req)
		wantStatus(t, rec, http.StatusServiceUnavailable)
		if msg := errorMessage(t, rec); msg != domain.ErrEmbeddingUnavailable.Error() {
			t.Fatalf("error message = %q, want only %q", msg, domain.ErrEmbeddingUnavailable.Error())
		}
	})
}

func TestNoteRepositoryRequiresEmbedding(t *testing.T) {
	resetDB(t)
	user := register(t, "Alice", "alice@example.com", "s3cretpass")
	notes := postgres.NewNoteRepository(testPool)

	if _, err := notes.Create(context.Background(), &domain.Note{UserID: user.ID, Title: "t", Content: "c"}); err == nil {
		t.Fatal("Create accepted a note without an embedding")
	}
	if _, err := notes.Update(context.Background(), &domain.Note{ID: user.ID, Title: "t", Content: "c"}); err == nil {
		t.Fatal("Update accepted a note without an embedding")
	}
	if n := countNotes(t); n != 0 {
		t.Fatalf("%d notes stored, want 0", n)
	}
}
