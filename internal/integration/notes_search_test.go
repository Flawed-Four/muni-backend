package integration

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Flawed-Four/muni-backend/internal/delivery/http/dto"
)

func createNote(t *testing.T, token, title, content string) dto.NoteResponse {
	t.Helper()
	rec := do(t, http.MethodPost, "/api/v1/notes", dto.CreateNoteRequest{Title: title, Content: content}, token)
	wantStatus(t, rec, http.StatusCreated)
	return data[dto.NoteResponse](t, rec)
}

func searchPath(params map[string]string) string {
	v := url.Values{}
	for k, val := range params {
		v.Set(k, val)
	}
	return "/api/v1/notes/search?" + v.Encode()
}

func search(t *testing.T, token, q string) []dto.NoteSearchItem {
	t.Helper()
	rec := do(t, http.MethodGet, searchPath(map[string]string{"q": q}), nil, token)
	wantStatus(t, rec, http.StatusOK)
	return data[dto.NoteSearchResponse](t, rec).Items
}

func itemIDs(items []dto.NoteSearchItem) []string {
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	return ids
}

func TestNotesSearch_RanksByMeaning(t *testing.T) {
	resetDB(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")

	recipe := createNote(t, token, "Rendang", "Masak daging sapi dengan santan, cabai dan rempah selama tiga jam.")
	createNote(t, token, "Sprint planning", "Rapat tim hari Senin jam 10 untuk membahas backlog dan target sprint.")
	createNote(t, token, "Motor", "Ganti oli setiap 3.000 km dan cek tekanan ban.")
	rec := do(t, http.MethodPost, "/api/v1/tags", dto.CreateNoteTagRequest{NoteID: recipe.ID, Title: "resep"}, token)
	wantStatus(t, rec, http.StatusCreated)

	items := search(t, token, "resep masakan daging")
	if len(items) != 3 {
		t.Fatalf("got %d results, want all 3 notes", len(items))
	}
	if items[0].ID != recipe.ID {
		t.Fatalf("first result is %q, want the recipe", items[0].Title)
	}
	for i := range items {
		if items[i].Score > 1.0001 || (i > 0 && items[i].Score > items[i-1].Score) {
			t.Fatalf("scores are not descending and at most 1: %v", items)
		}
	}
	if len(items[0].Tags) != 1 || items[0].Tags[0].Title != "resep" {
		t.Fatalf("recipe tags = %+v, want [resep]", items[0].Tags)
	}
	if items[1].Tags == nil {
		t.Fatal("tags of a note without tags is null, want []")
	}

	rec = do(t, http.MethodGet, searchPath(map[string]string{"q": "resep masakan daging", "limit": "1"}), nil, token)
	wantStatus(t, rec, http.StatusOK)
	if got := itemIDs(data[dto.NoteSearchResponse](t, rec).Items); len(got) != 1 || got[0] != recipe.ID {
		t.Fatalf("limit=1 returned %v, want only the recipe", got)
	}
}

func TestNotesSearch_OnlyOwnNotes(t *testing.T) {
	resetDB(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	register(t, "Bob", "bob@example.com", "s3cretpass")
	alice := login(t, "alice@example.com", "s3cretpass")
	bob := login(t, "bob@example.com", "s3cretpass")

	// No notes yet: an empty list, not null.
	rec := do(t, http.MethodGet, searchPath(map[string]string{"q": "rendang"}), nil, bob)
	wantStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("body = %s, want an empty items list", rec.Body.String())
	}

	createNote(t, alice, "Rendang", "Masak daging sapi dengan santan dan rempah.")
	own := createNote(t, bob, "Rapat", "Rapat tim membahas target sprint.")

	if got := itemIDs(search(t, bob, "resep rendang daging")); len(got) != 1 || got[0] != own.ID {
		t.Fatalf("Bob's search returned %v, want only his own note %s", got, own.ID)
	}
}

func TestNotesSearch_FollowsUpdatesAndDeletes(t *testing.T) {
	resetDB(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")

	note := createNote(t, token, "Rendang", "Masak daging sapi dengan santan dan rempah.")
	createNote(t, token, "Motor", "Ganti oli setiap 3.000 km dan cek tekanan ban.")

	rec := do(t, http.MethodPut, "/api/v1/notes/"+note.ID,
		dto.UpdateNoteRequest{Title: "Kucing", Content: "Beri makan kucing dua kali sehari dan bersihkan pasirnya."}, token)
	wantStatus(t, rec, http.StatusOK)
	if items := search(t, token, "merawat hewan peliharaan"); items[0].ID != note.ID || items[0].Title != "Kucing" {
		t.Fatalf("first result after the update is %q, want the updated note", items[0].Title)
	}

	rec = do(t, http.MethodDelete, "/api/v1/notes/"+note.ID, nil, token)
	wantStatus(t, rec, http.StatusNoContent)
	for _, id := range itemIDs(search(t, token, "merawat hewan peliharaan")) {
		if id == note.ID {
			t.Fatal("a deleted note is still returned")
		}
	}
}

// Vectors of another model are not comparable, so those notes are left out
// until the reindex command embeds them again.
func TestNotesSearch_SkipsOtherModels(t *testing.T) {
	resetDB(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")
	old := createNote(t, token, "Rendang", "Masak daging sapi dengan santan dan rempah.")
	current := createNote(t, token, "Soto", "Kuah kaldu ayam dengan kunyit dan serai.")

	if _, err := testPool.Exec(context.Background(),
		"UPDATE notes SET embedding_model = 'old-model' WHERE id = $1", old.ID); err != nil {
		t.Fatalf("mark note as embedded by an old model: %v", err)
	}

	if got := itemIDs(search(t, token, "resep masakan")); len(got) != 1 || got[0] != current.ID {
		t.Fatalf("search returned %v, want only the note of the current model %s", got, current.ID)
	}
}

func TestNotesSearch_Validation(t *testing.T) {
	resetDB(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")

	rec := do(t, http.MethodGet, searchPath(map[string]string{"q": "rendang"}), nil, "")
	wantStatus(t, rec, http.StatusUnauthorized)

	cases := map[string]map[string]string{
		"no q":               {},
		"blank q":            {"q": "   "},
		"q too long":         {"q": strings.Repeat("a", 1001)},
		"limit zero":         {"q": "rendang", "limit": "0"},
		"limit too large":    {"q": "rendang", "limit": "51"},
		"limit not a number": {"q": "rendang", "limit": "ten"},
	}
	for name, params := range cases {
		t.Run(name, func(t *testing.T) {
			rec := do(t, http.MethodGet, searchPath(params), nil, token)
			wantStatus(t, rec, http.StatusBadRequest)
		})
	}

	// The longest allowed query and limit are accepted.
	rec = do(t, http.MethodGet, searchPath(map[string]string{"q": strings.Repeat("a", 1000), "limit": "50"}), nil, token)
	wantStatus(t, rec, http.StatusOK)
}
