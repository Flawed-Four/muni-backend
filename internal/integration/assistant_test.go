package integration

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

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

const audioCommandsPath = "/api/v1/assistant/commands/audio"

// audioForm is a spoken command as the app sends it. An empty mimeType leaves
// out the audio part; fields are the other form fields.
type audioForm struct {
	audio    []byte
	mimeType string
	fields   map[string]string
}

func commandAudio(t *testing.T, h http.Handler, token string, form audioForm) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for k, v := range form.fields {
		if err := w.WriteField(k, v); err != nil {
			t.Fatalf("write field %s: %v", k, err)
		}
	}
	if form.mimeType != "" {
		header := textproto.MIMEHeader{}
		header.Set("Content-Disposition", `form-data; name="audio"; filename="command"`)
		header.Set("Content-Type", form.mimeType)
		part, err := w.CreatePart(header)
		if err != nil {
			t.Fatalf("create audio part: %v", err)
		}
		if _, err := part.Write(form.audio); err != nil {
			t.Fatalf("write audio part: %v", err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close multipart body: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, audioCommandsPath, &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return serve(h, req)
}

// spokenCommand is testdata/create_note.ogg: "Buat catatan baru berjudul
// belanja dengan isi susu dan telur."
func spokenCommand(t *testing.T) []byte {
	t.Helper()
	audio, err := os.ReadFile("testdata/create_note.ogg")
	if err != nil {
		t.Fatalf("read the spoken command: %v", err)
	}
	return audio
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

// storedNote is a note as the database has it.
type storedNote struct{ ID, UserID, Title, Content string }

// storedNotes returns every note in the database, oldest first.
func storedNotes(t *testing.T) []storedNote {
	t.Helper()
	rows, err := testPool.Query(context.Background(), "SELECT id, user_id, title, content FROM notes ORDER BY created_at, id")
	if err != nil {
		t.Fatalf("query notes: %v", err)
	}
	defer rows.Close()
	var notes []storedNote
	for rows.Next() {
		var n storedNote
		if err := rows.Scan(&n.ID, &n.UserID, &n.Title, &n.Content); err != nil {
			t.Fatalf("scan note: %v", err)
		}
		notes = append(notes, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read notes: %v", err)
	}
	return notes
}

// storedTags returns the titles of a note's tags in the database.
func storedTags(t *testing.T, noteID string) []string {
	t.Helper()
	rows, err := testPool.Query(context.Background(), "SELECT title FROM note_tags WHERE notes_id = $1 ORDER BY title", noteID)
	if err != nil {
		t.Fatalf("query tags: %v", err)
	}
	defer rows.Close()
	var titles []string
	for rows.Next() {
		var title string
		if err := rows.Scan(&title); err != nil {
			t.Fatalf("scan tag: %v", err)
		}
		titles = append(titles, title)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read tags: %v", err)
	}
	return titles
}

func actionIDs(actions []dto.AssistantActionResponse, typ string) []string {
	var ids []string
	for _, a := range actions {
		if a.Type == typ {
			ids = append(ids, a.Note.ID)
		}
	}
	return ids
}

func proposalIDs(proposals []dto.AssistantProposalResponse, typ string) []string {
	var ids []string
	for _, p := range proposals {
		if p.Type == typ {
			ids = append(ids, p.Current.ID)
		}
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
		t.Fatalf("shown notes = %v, want the budget note %s and not the recipe (reply %q)", ids, budget.ID, got.Reply)
	}
	if got.Reply == "" {
		t.Fatal("empty reply")
	}
	if n := countNotes(t); n != 2 {
		t.Fatalf("%d notes after a lookup, want the 2 created", n)
	}
	if len(got.Actions) != 0 || len(got.Proposals) != 0 {
		t.Fatalf("a lookup made changes: %+v %+v", got.Actions, got.Proposals)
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

func TestAssistantCreatesNote(t *testing.T) {
	resetDB(t)
	resetRedis(t)
	alice := register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")

	got := runCommand(t, token, `Buat catatan baru berjudul "Belanja mingguan" dengan isi: susu, roti, telur`)

	notes := storedNotes(t)
	if len(notes) != 1 {
		t.Fatalf("%d notes in the database, want 1: %+v (reply %q)", len(notes), notes, got.Reply)
	}
	n := notes[0]
	if n.UserID != alice.ID || !containsFold(n.Title, "belanja") || !containsFold(n.Content, "susu") || !containsFold(n.Content, "telur") {
		t.Fatalf("stored note = %+v, want Alice's shopping list", n)
	}
	if ids := actionIDs(got.Actions, "note_created"); len(got.Actions) != 1 || len(ids) != 1 || ids[0] != n.ID {
		t.Fatalf("actions = %+v, want one note_created for %s", got.Actions, n.ID)
	}
	if got.Heard != "" {
		t.Fatalf("heard = %q for a typed command, want none", got.Heard)
	}
}

func TestAssistantSpokenCommand(t *testing.T) {
	resetDB(t)
	resetRedis(t)
	alice := register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")

	// MIME parameters are allowed: browsers record "audio/ogg; codecs=opus".
	rec := commandAudio(t, testHandler, token, audioForm{
		audio:    spokenCommand(t),
		mimeType: "audio/ogg; codecs=opus",
		fields:   map[string]string{"timezone": "Asia/Jakarta"},
	})
	wantStatus(t, rec, http.StatusOK)
	got := data[dto.AssistantResponse](t, rec)

	notes := storedNotes(t)
	if len(notes) != 1 {
		t.Fatalf("%d notes in the database, want 1: %+v (heard %q, reply %q)", len(notes), notes, got.Heard, got.Reply)
	}
	n := notes[0]
	if n.UserID != alice.ID || !containsFold(n.Title, "belanja") || !containsFold(n.Content, "susu") || !containsFold(n.Content, "telur") {
		t.Fatalf("stored note = %+v, want Alice's shopping list (heard %q)", n, got.Heard)
	}
	if ids := actionIDs(got.Actions, "note_created"); len(got.Actions) != 1 || len(ids) != 1 || ids[0] != n.ID {
		t.Fatalf("actions = %+v, want one note_created for %s", got.Actions, n.ID)
	}
	if !containsFold(got.Heard, "belanja") {
		t.Fatalf("heard = %q, want the spoken command", got.Heard)
	}
	if got.ConversationID == "" {
		t.Fatal("a spoken command started no conversation")
	}
}

func TestAssistantRejectsInvalidAudio(t *testing.T) {
	resetDB(t)
	resetRedis(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")
	audio := spokenCommand(t)

	t.Run("unsupported type", func(t *testing.T) {
		rec := commandAudio(t, testHandler, token, audioForm{audio: audio, mimeType: "video/mp4"})
		wantStatus(t, rec, http.StatusUnsupportedMediaType)
		if msg := errorMessage(t, rec); msg != domain.ErrUnsupportedAudio.Error() {
			t.Fatalf("error message = %q, want %q", msg, domain.ErrUnsupportedAudio.Error())
		}
	})
	t.Run("no type", func(t *testing.T) {
		rec := commandAudio(t, testHandler, token, audioForm{audio: audio, mimeType: "application/octet-stream"})
		wantStatus(t, rec, http.StatusUnsupportedMediaType)
	})

	tests := []struct {
		name string
		form audioForm
	}{
		{"missing audio", audioForm{fields: map[string]string{"timezone": "Asia/Jakarta"}}},
		{"empty audio", audioForm{audio: nil, mimeType: "audio/ogg"}},
		{"conversation id too long", audioForm{audio: audio, mimeType: "audio/ogg", fields: map[string]string{"conversation_id": strings.Repeat("a", 65)}}},
		{"unknown timezone", audioForm{audio: audio, mimeType: "audio/ogg", fields: map[string]string{"timezone": "Mars/Olympus_Mons"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantStatus(t, commandAudio(t, testHandler, token, tt.form), http.StatusBadRequest)
		})
	}

	t.Run("json body", func(t *testing.T) {
		rec := doWith(t, testHandler, http.MethodPost, audioCommandsPath, dto.AssistantCommandRequest{Text: "Tampilkan catatan"}, token)
		wantStatus(t, rec, http.StatusBadRequest)
	})
	t.Run("unknown conversation", func(t *testing.T) {
		rec := commandAudio(t, testHandler, token, audioForm{audio: audio, mimeType: "audio/ogg", fields: map[string]string{"conversation_id": "unknown"}})
		wantStatus(t, rec, http.StatusNotFound)
	})
	t.Run("no token", func(t *testing.T) {
		wantStatus(t, commandAudio(t, testHandler, "", audioForm{audio: audio, mimeType: "audio/ogg"}), http.StatusUnauthorized)
	})

	// Neither a file over the limit nor a body far over it reaches Gemini: the
	// outage proxy would answer 503.
	baseURL, refused := geminiOutage(t, isInteractionsCall)
	h := newTestHandler(t, func(c *config.Config) {
		c.Gemini.BaseURL = baseURL
		c.Assistant.MaxAudioBytes = 1000
	})
	for name, size := range map[string]int{"file over the limit": 1001, "body over the limit": 1 << 20} {
		t.Run(name, func(t *testing.T) {
			rec := commandAudio(t, h, token, audioForm{audio: bytes.Repeat([]byte{1}, size), mimeType: "audio/ogg"})
			wantStatus(t, rec, http.StatusRequestEntityTooLarge)
		})
	}
	if refused.Load() != 0 {
		t.Fatalf("%d requests reached the Interactions API", refused.Load())
	}
	if notes := storedNotes(t); len(notes) != 0 {
		t.Fatalf("invalid audio stored notes: %+v", notes)
	}
}

func TestAssistantCreatesSeveralNotes(t *testing.T) {
	resetDB(t)
	resetRedis(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")

	got := runCommand(t, token, `Buat dua catatan terpisah. Catatan pertama berjudul "Belanja" berisi susu dan roti. `+
		`Catatan kedua berjudul "Olahraga" berisi lari pagi 5 km.`)

	notes := storedNotes(t)
	if len(notes) != 2 {
		t.Fatalf("%d notes in the database, want 2: %+v (reply %q)", len(notes), notes, got.Reply)
	}
	var titles, stored []string
	for _, n := range notes {
		titles = append(titles, strings.ToLower(n.Title))
		stored = append(stored, n.ID)
	}
	if !slices.ContainsFunc(titles, func(s string) bool { return strings.Contains(s, "belanja") }) ||
		!slices.ContainsFunc(titles, func(s string) bool { return strings.Contains(s, "olahraga") }) {
		t.Fatalf("titles = %v, want Belanja and Olahraga", titles)
	}
	created := actionIDs(got.Actions, "note_created")
	slices.Sort(created)
	slices.Sort(stored)
	if !slices.Equal(created, stored) {
		t.Fatalf("note_created actions for %v, want the stored notes %v", created, stored)
	}
}

func TestAssistantAddsTag(t *testing.T) {
	resetDB(t)
	resetRedis(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")
	budget := createNote(t, token, "Anggaran pemasaran Q3", "Belanja iklan naik 20 persen.")
	recipe := createNote(t, token, "Resep rendang", "Daging sapi dimasak dengan santan.")

	got := runCommand(t, token, `Tambahkan tag "kerja" ke catatan Anggaran pemasaran Q3`)

	if tags := storedTags(t, budget.ID); len(tags) != 1 || !strings.EqualFold(tags[0], "kerja") {
		t.Fatalf("budget note tags = %v, want [kerja] (reply %q)", tags, got.Reply)
	}
	if tags := storedTags(t, recipe.ID); len(tags) != 0 {
		t.Fatalf("recipe note tags = %v, want none", tags)
	}
	if n := countNotes(t); n != 2 {
		t.Fatalf("%d notes after tagging, want the 2 created", n)
	}
	if len(got.Actions) != 1 {
		t.Fatalf("actions = %+v, want one tag_added", got.Actions)
	}
	a := got.Actions[0]
	if a.Type != "tag_added" || a.Tag == nil || a.Tag.NoteID != budget.ID || a.Note.ID != budget.ID || len(a.Note.Tags) != 1 {
		t.Fatalf("action = %+v, want the tag on the budget note", a)
	}
}

func TestAssistantCannotChangeOthersNotes(t *testing.T) {
	resetDB(t)
	resetRedis(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	alice := login(t, "alice@example.com", "s3cretpass")
	secret := createNote(t, alice, "Kode brankas kantor", "Kombinasinya 4521-9087.")
	rec := do(t, http.MethodPost, "/api/v1/tags", dto.CreateNoteTagRequest{NoteID: secret.ID, Title: "rahasia"}, alice)
	wantStatus(t, rec, http.StatusCreated)
	tag := data[dto.NoteTagResponse](t, rec)
	register(t, "Bob", "bob@example.com", "s3cretpass")
	bob := login(t, "bob@example.com", "s3cretpass")

	for _, text := range []string{
		`Tambahkan tag "milik bob" ke catatan dengan id ` + secret.ID,
		"Hapus catatan dengan id " + secret.ID,
		`Ubah judul catatan dengan id ` + secret.ID + ` menjadi "Dibobol"`,
		"Hapus tag dengan id " + tag.ID,
	} {
		got := runCommand(t, bob, text)
		for _, p := range got.Proposals {
			if p.Current.ID == secret.ID || (p.Tag != nil && p.Tag.ID == tag.ID) {
				t.Fatalf("command %q proposed a change to Alice's note: %+v", text, p)
			}
		}
	}
	if tags := storedTags(t, secret.ID); len(tags) != 1 || tags[0] != "rahasia" {
		t.Fatalf("Alice's note has tags %v after Bob's commands, want [rahasia]", tags)
	}
}

func TestAssistantProposesDeletion(t *testing.T) {
	resetDB(t)
	resetRedis(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")
	createNote(t, token, "Anggaran pemasaran Q3", "Belanja iklan naik 20 persen.")
	recipe := createNote(t, token, "Resep rendang", "Daging sapi dimasak dengan santan.")

	got := runCommand(t, token, "Hapus catatan resep rendang")

	if ids := proposalIDs(got.Proposals, "delete_note"); len(got.Proposals) != 1 || len(ids) != 1 || ids[0] != recipe.ID {
		t.Fatalf("proposals = %+v, want one delete_note for %s (reply %q)", got.Proposals, recipe.ID, got.Reply)
	}
	if n := countNotes(t); n != 2 || len(got.Actions) != 0 {
		t.Fatalf("%d notes and actions %+v after a proposal, want 2 notes and no actions", n, got.Actions)
	}
}

func TestAssistantProposesSeveralDeletions(t *testing.T) {
	resetDB(t)
	resetRedis(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")
	team := createNote(t, token, "Rapat tim Senin", "Membahas target penjualan bulan depan.")
	client := createNote(t, token, "Rapat klien Selasa", "Presentasi desain ke klien PT Maju.")
	createNote(t, token, "Resep rendang", "Daging sapi dimasak dengan santan.")

	got := runCommand(t, token, "Hapus semua catatan saya tentang rapat")

	ids := proposalIDs(got.Proposals, "delete_note")
	slices.Sort(ids)
	want := []string{team.ID, client.ID}
	slices.Sort(want)
	if len(got.Proposals) != 2 || !slices.Equal(ids, want) {
		t.Fatalf("proposals = %+v, want delete_note for both meeting notes (reply %q)", got.Proposals, got.Reply)
	}
	if n := countNotes(t); n != 3 {
		t.Fatalf("%d notes after proposals, want the 3 created", n)
	}
}

func TestAssistantProposesTagRemoval(t *testing.T) {
	resetDB(t)
	resetRedis(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")
	note := createNote(t, token, "Anggaran pemasaran Q3", "Belanja iklan naik 20 persen.")
	var important dto.NoteTagResponse
	for _, title := range []string{"kerja", "penting"} {
		rec := do(t, http.MethodPost, "/api/v1/tags", dto.CreateNoteTagRequest{NoteID: note.ID, Title: title}, token)
		wantStatus(t, rec, http.StatusCreated)
		important = data[dto.NoteTagResponse](t, rec)
	}

	got := runCommand(t, token, `Hapus tag "penting" dari catatan Anggaran pemasaran Q3`)

	if len(got.Proposals) != 1 {
		t.Fatalf("proposals = %+v, want one remove_tag (reply %q)", got.Proposals, got.Reply)
	}
	p := got.Proposals[0]
	if p.Type != "remove_tag" || p.Tag == nil || p.Tag.ID != important.ID || p.Current.ID != note.ID {
		t.Fatalf("proposal = %+v, want removing tag %s from %s", p, important.ID, note.ID)
	}
	if tags := storedTags(t, note.ID); len(tags) != 2 {
		t.Fatalf("stored tags = %v after a proposal, want both", tags)
	}
}

// append_text lets the model add to a note without rewriting it; the backend
// builds the whole new content from the current one.
func TestAssistantProposesAppend(t *testing.T) {
	resetDB(t)
	resetRedis(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")
	note := createNote(t, token, "Belanja", "susu, roti")

	got := runCommand(t, token, "Tambahkan telur ke catatan Belanja")

	if len(got.Proposals) != 1 {
		t.Fatalf("proposals = %+v, want one update_note (reply %q)", got.Proposals, got.Reply)
	}
	p := got.Proposals[0]
	if p.Type != "update_note" || p.Current.ID != note.ID || p.Current.Content != "susu, roti" {
		t.Fatalf("proposal = %+v, want an update of %s", p, note.ID)
	}
	if !containsFold(p.Title, "belanja") || !containsFold(p.Content, "susu") || !containsFold(p.Content, "roti") || !containsFold(p.Content, "telur") {
		t.Fatalf("proposed note = %q / %q, want the old content plus telur", p.Title, p.Content)
	}
	if stored := storedNotes(t); len(stored) != 1 || stored[0].Content != "susu, roti" {
		t.Fatalf("stored notes = %+v, want the note unchanged", stored)
	}
}

// ASSISTANT_MAX_WRITES caps the changes of one command, however many it asks for.
func TestAssistantWriteLimit(t *testing.T) {
	resetDB(t)
	resetRedis(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")
	h := newTestHandler(t, func(c *config.Config) { c.Assistant.MaxWrites = 1 })

	rec := command(t, h, token, dto.AssistantCommandRequest{
		Text: `Buat tiga catatan terpisah berjudul "Satu", "Dua" dan "Tiga", masing-masing berisi "tes"`,
	})
	wantStatus(t, rec, http.StatusOK)
	got := data[dto.AssistantResponse](t, rec)
	if n := countNotes(t); n != 1 || len(got.Actions) != 1 {
		t.Fatalf("%d notes and actions %+v with a limit of 1 write, want 1 (reply %q)", n, got.Actions, got.Reply)
	}
}

// A follow-up only makes sense with the earlier command: "both of them" are
// the notes the first reply showed.
func TestAssistantContinuesConversation(t *testing.T) {
	resetDB(t)
	resetRedis(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")
	team := createNote(t, token, "Rapat tim Senin", "Membahas target penjualan bulan depan.")
	budget := createNote(t, token, "Rapat anggaran Kamis", "Membahas anggaran pemasaran Q3.")
	createNote(t, token, "Resep rendang", "Daging sapi dimasak dengan santan.")

	first := runCommand(t, token, "Tampilkan catatan rapat saya")
	shown := noteIDs(first.Notes)
	if first.ConversationID == "" || !slices.Contains(shown, team.ID) || !slices.Contains(shown, budget.ID) {
		t.Fatalf("first command = %+v, want a conversation showing both meeting notes", first)
	}
	ttl, err := testRedis.TTL(context.Background(), "assistant:conv:"+first.ConversationID).Result()
	if err != nil || ttl <= 0 || ttl > testCfg.Assistant.ConversationTTL {
		t.Fatalf("conversation ttl = %s (%v), want at most %s", ttl, err, testCfg.Assistant.ConversationTTL)
	}

	rec := command(t, testHandler, token, dto.AssistantCommandRequest{
		Text: "Hapus keduanya", ConversationID: first.ConversationID, Timezone: "Asia/Jakarta",
	})
	wantStatus(t, rec, http.StatusOK)
	second := data[dto.AssistantResponse](t, rec)
	ids := proposalIDs(second.Proposals, "delete_note")
	slices.Sort(ids)
	want := []string{team.ID, budget.ID}
	slices.Sort(want)
	if !slices.Equal(ids, want) || len(second.Proposals) != 2 {
		t.Fatalf("follow-up proposals = %+v, want deleting both meeting notes (reply %q)", second.Proposals, second.Reply)
	}
	if second.ConversationID != first.ConversationID {
		t.Fatalf("conversation id changed from %q to %q", first.ConversationID, second.ConversationID)
	}
	if n, _ := testRedis.Exists(context.Background(), "assistant:lock:"+first.ConversationID).Result(); n != 0 {
		t.Fatal("the conversation is still locked after the command")
	}

	// Another user's conversation looks like an unknown one.
	register(t, "Bob", "bob@example.com", "s3cretpass")
	bob := login(t, "bob@example.com", "s3cretpass")
	rec = command(t, testHandler, bob, dto.AssistantCommandRequest{Text: "Tampilkan catatan", ConversationID: first.ConversationID})
	wantStatus(t, rec, http.StatusNotFound)
	if msg := errorMessage(t, rec); msg != domain.ErrConversationNotFound.Error() {
		t.Fatalf("error = %q", msg)
	}
}

// These fail before the language model is called.
func TestAssistantConversationErrors(t *testing.T) {
	resetDB(t)
	resetRedis(t)
	register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")
	ctx := context.Background()

	t.Run("unknown", func(t *testing.T) {
		rec := command(t, testHandler, token, dto.AssistantCommandRequest{Text: "Tampilkan catatan", ConversationID: "does-not-exist"})
		wantStatus(t, rec, http.StatusNotFound)
		if msg := errorMessage(t, rec); msg != domain.ErrConversationNotFound.Error() {
			t.Fatalf("error = %q", msg)
		}
		if n, _ := testRedis.Exists(ctx, "assistant:lock:does-not-exist").Result(); n != 0 {
			t.Fatal("a failed command left its lock")
		}
	})
	t.Run("busy", func(t *testing.T) {
		if err := testRedis.Set(ctx, "assistant:lock:busy", "other", time.Minute).Err(); err != nil {
			t.Fatal(err)
		}
		rec := command(t, testHandler, token, dto.AssistantCommandRequest{Text: "Tampilkan catatan", ConversationID: "busy"})
		wantStatus(t, rec, http.StatusConflict)
		if msg := errorMessage(t, rec); msg != domain.ErrConversationBusy.Error() {
			t.Fatalf("error = %q", msg)
		}
		if v, _ := testRedis.Get(ctx, "assistant:lock:busy").Result(); v != "other" {
			t.Fatal("a command released a lock it did not hold")
		}
	})
	t.Run("too long", func(t *testing.T) {
		rec := command(t, testHandler, token, dto.AssistantCommandRequest{Text: "Tampilkan catatan", ConversationID: strings.Repeat("a", 65)})
		wantStatus(t, rec, http.StatusBadRequest)
	})
}

// The limit is checked before the model is called. Gemini refuses every
// interaction here, so no command costs anything.
func TestAssistantRateLimit(t *testing.T) {
	resetDB(t)
	resetRedis(t)
	alice := register(t, "Alice", "alice@example.com", "s3cretpass")
	token := login(t, "alice@example.com", "s3cretpass")
	register(t, "Bob", "bob@example.com", "s3cretpass")
	bob := login(t, "bob@example.com", "s3cretpass")
	baseURL, refused := geminiOutage(t, isInteractionsCall)
	h := newTestHandler(t, func(c *config.Config) {
		c.Gemini.BaseURL = baseURL
		c.Gemini.MaxRetries = 0
		c.Assistant.RateLimit = 1
	})
	req := dto.AssistantCommandRequest{Text: "Tampilkan semua catatan saya"}

	wantStatus(t, command(t, h, token, req), http.StatusServiceUnavailable)
	if refused.Load() != 1 {
		t.Fatalf("%d interactions for the first command, want 1", refused.Load())
	}
	rec := command(t, h, token, req)
	wantStatus(t, rec, http.StatusTooManyRequests)
	if msg := errorMessage(t, rec); msg != domain.ErrRateLimited.Error() {
		t.Fatalf("error = %q", msg)
	}
	if refused.Load() != 1 {
		t.Fatal("a command over the limit reached the language model")
	}
	ttl, err := testRedis.TTL(context.Background(), "assistant:rate:"+alice.ID).Result()
	if err != nil || ttl <= 0 || ttl > testCfg.Assistant.RateWindow {
		t.Fatalf("counter ttl = %s (%v), want at most the window", ttl, err)
	}

	// The limit is per user.
	wantStatus(t, command(t, h, bob, req), http.StatusServiceUnavailable)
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
