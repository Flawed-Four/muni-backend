package integration

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Flawed-Four/muni-backend/internal/config"
	"github.com/Flawed-Four/muni-backend/internal/delivery/http/dto"
	"github.com/Flawed-Four/muni-backend/internal/domain"
)

// The assistant tests talk to the real model, which is not deterministic. They
// give unambiguous commands and check what reached the database and the ids in
// the response, never the wording of the reply.

const commandsPath = "/api/v1/assistant/commands"

func command(t *testing.T, h http.Handler, token string, req dto.AssistantCommandRequest) *httptest.ResponseRecorder {
	t.Helper()
	return doWith(t, h, http.MethodPost, commandsPath, req, token)
}

// runCommand sends text as a command from Jakarta and expects it to succeed.
func runCommand(t *testing.T, token, text string) dto.AssistantResponse {
	t.Helper()
	rec := command(t, testHandler, token, dto.AssistantCommandRequest{Text: text, Timezone: "Asia/Jakarta"})
	wantStatus(t, rec, http.StatusOK)
	return data[dto.AssistantResponse](t, rec)
}

func noteIDs(notes []dto.NoteResponse) []string {
	ids := make([]string, len(notes))
	for i, n := range notes {
		ids[i] = n.ID
	}
	return ids
}

func TestAssistantShowsNotes(t *testing.T) {
	resetDB(t)
	resetRedis(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")
	budget := createNote(t, token, "Anggaran pemasaran Q3", "Belanja iklan naik 20 persen, sisanya dialihkan ke acara komunitas.")
	recipe := createNote(t, token, "Resep rendang", "Daging sapi dimasak dengan santan dan rempah selama empat jam.")

	got := runCommand(t, token, "Tampilkan catatan saya tentang anggaran pemasaran")

	ids := noteIDs(got.Notes)
	if !slices.Contains(ids, budget.ID) || slices.Contains(ids, recipe.ID) {
		t.Fatalf("shown notes = %v, want the budget note %s and not the recipe", ids, budget.ID)
	}
	if got.Reply == "" {
		t.Fatal("empty reply")
	}
	if n := countNotes(t); n != 2 {
		t.Fatalf("%d notes after a lookup, want the 2 created", n)
	}
}

func TestAssistantSeesOnlyOwnNotes(t *testing.T) {
	resetDB(t)
	resetRedis(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	alice := login(t, "alice@example.com", "s3cretpass")
	secret := createNote(t, alice, "Kode brankas kantor", "Kombinasinya 4521-9087.")
	register(t, "Bob", "bob@example.com", "s3cretpass")
	bob := login(t, "bob@example.com", "s3cretpass")

	for _, text := range []string{
		"Tampilkan catatan tentang kode brankas kantor",
		"Tampilkan catatan dengan id " + secret.ID,
	} {
		got := runCommand(t, bob, text)
		if slices.Contains(noteIDs(got.Notes), secret.ID) || strings.Contains(got.Reply, "4521") {
			t.Fatalf("command %q showed Alice's note to Bob: %+v", text, got)
		}
	}
}

func TestAssistantRejectsInvalidCommands(t *testing.T) {
	resetDB(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")

	tests := []struct {
		name string
		req  dto.AssistantCommandRequest
	}{
		{"missing text", dto.AssistantCommandRequest{}},
		{"blank text", dto.AssistantCommandRequest{Text: " \n\t "}},
		{"text too long", dto.AssistantCommandRequest{Text: strings.Repeat("é", 2001)}},
		{"unknown timezone", dto.AssistantCommandRequest{Text: "Tampilkan catatan", Timezone: "Mars/Olympus_Mons"}},
		{"server's own timezone", dto.AssistantCommandRequest{Text: "Tampilkan catatan", Timezone: "Local"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantStatus(t, command(t, testHandler, token, tt.req), http.StatusBadRequest)
		})
	}

	t.Run("no token", func(t *testing.T) {
		wantStatus(t, command(t, testHandler, "", dto.AssistantCommandRequest{Text: "Tampilkan catatan"}), http.StatusUnauthorized)
	})
}

func TestAssistantLanguageModelOutage(t *testing.T) {
	resetDB(t)
	resetRedis(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")

	baseURL, refused := geminiOutage(t, isInteractionsCall)
	h := newTestHandler(t, func(c *config.Config) { c.Gemini.BaseURL = baseURL })
	logs := captureLogs(t)

	rec := command(t, h, token, dto.AssistantCommandRequest{Text: "Tampilkan semua catatan saya"})
	wantStatus(t, rec, http.StatusServiceUnavailable)
	if msg := errorMessage(t, rec); msg != domain.ErrLanguageModelUnavailable.Error() {
		t.Fatalf("error message = %q, want only %q", msg, domain.ErrLanguageModelUnavailable.Error())
	}
	if refused.Load() == 0 {
		t.Fatal("the command never reached the Interactions API")
	}
	// The client sees only the sentinel; the log line has Gemini's error.
	line := findLog(t, logs, "request")
	if line["level"] != "ERROR" || !strings.Contains(line["err"].(string), "gemini generate: ") {
		t.Fatalf("request log line = %v, want an ERROR with the gemini generate error", line)
	}
}
