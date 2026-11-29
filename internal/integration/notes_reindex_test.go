package integration

import (
	"context"
	"testing"
	"time"

	"github.com/Flawed-Four/muni-backend/internal/di"
	"github.com/Flawed-Four/muni-backend/internal/domain"
	"github.com/Flawed-Four/muni-backend/internal/repository/postgres"
	"github.com/Flawed-Four/muni-backend/internal/usecase"
)

func newReindexer(t *testing.T) *usecase.NoteUsecase {
	t.Helper()
	notes, cleanup, err := di.InitializeReindexer(testCfg)
	if err != nil {
		t.Fatalf("InitializeReindexer: %v", err)
	}
	t.Cleanup(cleanup)
	return notes
}

func TestNotesReindex(t *testing.T) {
	resetDB(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")
	old1 := createNote(t, token, "Rendang", "Masak daging sapi dengan santan dan rempah.")
	old2 := createNote(t, token, "Motor", "Ganti oli setiap 3.000 km dan cek tekanan ban.")
	current := createNote(t, token, "Soto", "Kuah kaldu ayam dengan kunyit dan serai.")
	currentBefore, _, _ := storedEmbedding(t, current.ID)

	// Pretend two notes were embedded by an older model.
	if _, err := testPool.Exec(context.Background(), `UPDATE notes
		SET embedding_model = 'old-model', embedding = array_fill(0.1::real, ARRAY[768])::vector
		WHERE id = ANY($1)`, []string{old1.ID, old2.ID}); err != nil {
		t.Fatalf("mark notes as embedded by an old model: %v", err)
	}
	oldVector, _, _ := storedEmbedding(t, old1.ID)
	if got := itemIDs(search(t, token, "resep rendang daging")); len(got) != 1 {
		t.Fatalf("search returned %v before the reindex, want only the current note", got)
	}

	notes := newReindexer(t)
	// A batch of 1 makes Reindex loop over several batches.
	written, err := notes.Reindex(context.Background(), 1)
	if err != nil {
		t.Fatalf("Reindex: %v", err)
	}
	if written != 2 {
		t.Fatalf("Reindex wrote %d notes, want 2", written)
	}
	for _, id := range []string{old1.ID, old2.ID} {
		vector, dims, model := storedEmbedding(t, id)
		if model != testCfg.Gemini.EmbeddingModel || dims != domain.EmbeddingDimensions || vector == oldVector {
			t.Fatalf("note %s after the reindex: model %q, %d dimensions, vector changed: %t",
				id, model, dims, vector != oldVector)
		}
	}
	if after, _, _ := storedEmbedding(t, current.ID); after != currentBefore {
		t.Fatal("Reindex rewrote a note that already had the current model")
	}
	if items := search(t, token, "resep rendang daging"); len(items) != 3 || items[0].ID != old1.ID {
		t.Fatalf("search after the reindex returned %v, want all 3 notes with the recipe first", itemIDs(items))
	}

	// Nothing is left, so a second run writes nothing.
	if written, err := notes.Reindex(context.Background(), 50); err != nil || written != 0 {
		t.Fatalf("second Reindex = %d, %v; want 0, nil", written, err)
	}
	if _, err := notes.Reindex(context.Background(), 0); err == nil {
		t.Fatal("Reindex accepted a batch size of 0")
	}
}

// A note updated after the reindex read it keeps the embedding of its update.
func TestNoteRepositorySetEmbeddingSkipsChangedNote(t *testing.T) {
	resetDB(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")
	note := createNote(t, token, "Rendang", "Masak daging sapi.")
	before, _, _ := storedEmbedding(t, note.ID)

	repo := postgres.NewNoteRepository(testPool)
	listed, err := repo.ListForReindex(context.Background(), "other-model", 10)
	if err != nil || len(listed) != 1 || listed[0].ID != note.ID || listed[0].Title != "Rendang" {
		t.Fatalf("ListForReindex = %v, %v; want the one note", listed, err)
	}
	emb := &domain.NoteEmbedding{Vector: make([]float32, domain.EmbeddingDimensions), Model: "other-model"}
	emb.Vector[0] = 1

	// The note changed after it was listed.
	ok, err := repo.SetEmbedding(context.Background(), note.ID, listed[0].UpdatedAt.Add(-time.Second), emb)
	if err != nil || ok {
		t.Fatalf("SetEmbedding with a stale updated_at = %t, %v; want false, nil", ok, err)
	}
	if after, _, model := storedEmbedding(t, note.ID); after != before || model != testCfg.Gemini.EmbeddingModel {
		t.Fatal("SetEmbedding overwrote a note that changed after it was read")
	}

	ok, err = repo.SetEmbedding(context.Background(), note.ID, listed[0].UpdatedAt, emb)
	if err != nil || !ok {
		t.Fatalf("SetEmbedding with the listed updated_at = %t, %v; want true, nil", ok, err)
	}
	if _, _, model := storedEmbedding(t, note.ID); model != "other-model" {
		t.Fatalf("embedding model = %q after SetEmbedding, want other-model", model)
	}
}
