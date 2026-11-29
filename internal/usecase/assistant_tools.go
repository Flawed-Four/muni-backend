package usecase

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Flawed-Four/muni-backend/internal/domain"
)

const (
	toolSearchNotes = "search_notes"
	toolListNotes   = "list_notes"
	toolGetNote     = "get_note"
	toolCreateNote  = "create_note"
	toolAddTag      = "add_tag"

	toolProposeUpdateNote = "propose_update_note"
	toolProposeDeleteNote = "propose_delete_note"
	toolProposeRemoveTag  = "propose_remove_tag"
)

// proposedStatus tells the model that a proposal changed nothing.
const proposedStatus = "proposed only: nothing has changed; the app asks the user to confirm it"

const (
	// Search and list results carry a preview; get_note carries the content
	// up to fullNoteRunes. Both keep a step's input, and so its cost, bounded.
	previewRunes  = 300
	fullNoteRunes = 20000

	defaultSearchResults = 5
	maxSearchResults     = 10
	defaultListResults   = 10
	maxListResults       = 20

	// maxTitleRunes is the size of notes.title and note_tags.title, the same
	// limit as the REST API's.
	maxTitleRunes = 255
)

var assistantTools = []domain.LLMTool{
	{
		Name: toolSearchNotes,
		Description: "Finds the user's notes closest in meaning to a query, best match first. " +
			"Use it when the user describes notes by their topic or content. Content is a preview.",
		Parameters: objectSchema(map[string]any{
			"query": stringSchema("What the notes are about, in the user's words."),
			"limit": integerSchema(fmt.Sprintf("Maximum number of notes, 1-%d. Default %d.", maxSearchResults, defaultSearchResults)),
		}, "query"),
	},
	{
		Name: toolListNotes,
		Description: "Lists the user's notes, most recently updated first, with the total count. " +
			"Use it for recent notes, all notes, or notes containing an exact word. Content is a preview.",
		Parameters: objectSchema(map[string]any{
			"keyword": stringSchema("Only notes whose title or content contains this text, ignoring case. Omit to list all notes."),
			"limit":   integerSchema(fmt.Sprintf("Maximum number of notes, 1-%d. Default %d.", maxListResults, defaultListResults)),
			"offset":  integerSchema("Number of notes to skip, for the next page. Default 0."),
		}),
	},
	{
		Name:        toolGetNote,
		Description: "Returns one of the user's notes with its full content and its tags.",
		Parameters: objectSchema(map[string]any{
			"note_id": stringSchema("The note's id, as returned by another tool."),
		}, "note_id"),
	},
	{
		Name: toolCreateNote,
		Description: "Creates a note for the user and returns it. Call it once per note. " +
			"The note is saved at once.",
		Parameters: objectSchema(map[string]any{
			"title":   stringSchema(fmt.Sprintf("The title, at most %d characters.", maxTitleRunes)),
			"content": stringSchema("The content, from what the user said."),
		}, "title", "content"),
	},
	{
		Name:        toolAddTag,
		Description: "Adds a tag to one of the user's notes. The tag is saved at once.",
		Parameters: objectSchema(map[string]any{
			"note_id": stringSchema("The note's id, as returned by another tool."),
			"tag":     stringSchema(fmt.Sprintf("The tag, at most %d characters.", maxTitleRunes)),
		}, "note_id", "tag"),
	},
	{
		Name: toolProposeUpdateNote,
		Description: "Proposes a change to one of the user's notes. Nothing is saved: the app shows the proposal and the user confirms it. " +
			"Give new_title, and either append_text or new_content. A later proposal for the same note builds on this one and replaces it.",
		Parameters: objectSchema(map[string]any{
			"note_id":     stringSchema("The note's id, as returned by another tool."),
			"new_title":   stringSchema(fmt.Sprintf("The new title, at most %d characters. Omit to keep the title.", maxTitleRunes)),
			"append_text": stringSchema("Text to add at the end of the content, on a new line. Use it to add to a note."),
			"new_content": stringSchema("The whole new content, replacing the old one. Use it only to rewrite or remove parts of the content."),
		}, "note_id"),
	},
	{
		Name: toolProposeDeleteNote,
		Description: "Proposes deleting one of the user's notes, with its tags. Nothing is deleted: the app shows the proposal and the user confirms it. " +
			"Call it once per note.",
		Parameters: objectSchema(map[string]any{
			"note_id": stringSchema("The note's id, as returned by another tool."),
		}, "note_id"),
	},
	{
		Name: toolProposeRemoveTag,
		Description: "Proposes removing a tag from one of the user's notes. Nothing is removed: the app shows the proposal and the user confirms it. " +
			"Take the tag's id from the tags of the note, as returned by another tool.",
		Parameters: objectSchema(map[string]any{
			"tag_id": stringSchema("The tag's id, from a note's tags."),
		}, "tag_id"),
	},
}

func objectSchema(properties map[string]any, required ...string) map[string]any {
	schema := map[string]any{"type": "object", "properties": properties}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func stringSchema(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func integerSchema(description string) map[string]any {
	return map[string]any{"type": "integer", "description": description}
}

// toolError is a failure the model can recover from, such as an unknown note
// or a bad argument. It goes back to the model as the call's result.
type toolError struct{ msg string }

func (e *toolError) Error() string { return e.msg }

func toolErrorf(format string, args ...any) error {
	return &toolError{msg: fmt.Sprintf(format, args...)}
}

// call runs the function calls of one model step, in order.
func (r *assistantRun) call(ctx context.Context, calls []domain.LLMFunctionCall) ([]domain.LLMFunctionResult, error) {
	results := make([]domain.LLMFunctionResult, len(calls))
	for i, c := range calls {
		out, err := r.dispatch(ctx, c.Name, toolArgs(c.Args))
		var te *toolError
		switch {
		case errors.As(err, &te):
			results[i] = domain.LLMFunctionResult{CallID: c.ID, Name: c.Name, Result: map[string]string{"error": te.msg}, IsError: true}
		case err != nil:
			return nil, err
		default:
			results[i] = domain.LLMFunctionResult{CallID: c.ID, Name: c.Name, Result: out}
		}
	}
	return results, nil
}

func (r *assistantRun) dispatch(ctx context.Context, name string, args toolArgs) (any, error) {
	switch name {
	case toolSearchNotes:
		return r.searchNotes(ctx, args)
	case toolListNotes:
		return r.listNotes(ctx, args)
	case toolGetNote:
		return r.getNote(ctx, args)
	case toolCreateNote:
		return r.createNote(ctx, args)
	case toolAddTag:
		return r.addTag(ctx, args)
	case toolProposeUpdateNote:
		return r.proposeUpdateNote(ctx, args)
	case toolProposeDeleteNote:
		return r.proposeDeleteNote(ctx, args)
	case toolProposeRemoveTag:
		return r.proposeRemoveTag(ctx, args)
	}
	return nil, toolErrorf("unknown tool %q", name)
}

func (r *assistantRun) searchNotes(ctx context.Context, args toolArgs) (any, error) {
	query, err := args.requiredString("query")
	if err != nil {
		return nil, err
	}
	limit, err := args.optionalInt("limit", defaultSearchResults, 1, maxSearchResults)
	if err != nil {
		return nil, err
	}

	matches, err := r.notes.Search(ctx, r.userID, query, limit)
	if err != nil {
		return nil, err
	}
	out := make([]toolNote, len(matches))
	for i, m := range matches {
		out[i] = r.toolNote(r.remember(m.Note), previewRunes)
		out[i].Score = &m.Score
	}
	return map[string]any{"notes": out}, nil
}

func (r *assistantRun) listNotes(ctx context.Context, args toolArgs) (any, error) {
	keyword, _, err := args.optionalString("keyword")
	if err != nil {
		return nil, err
	}
	limit, err := args.optionalInt("limit", defaultListResults, 1, maxListResults)
	if err != nil {
		return nil, err
	}
	offset, err := args.optionalInt("offset", 0, 0, math.MaxInt32)
	if err != nil {
		return nil, err
	}

	notes, total, err := r.notes.List(ctx, r.userID, domain.NoteFilter{Search: keyword, Limit: limit, Offset: offset})
	if err != nil {
		return nil, err
	}
	out := make([]toolNote, len(notes))
	for i, n := range notes {
		out[i] = r.toolNote(r.remember(n), previewRunes)
	}
	return map[string]any{"notes": out, "total": total}, nil
}

func (r *assistantRun) getNote(ctx context.Context, args toolArgs) (any, error) {
	note, err := r.ownNote(ctx, args)
	if err != nil {
		return nil, err
	}
	return r.toolNote(note, fullNoteRunes), nil
}

// ownNote reads the user's note named by the note_id argument.
func (r *assistantRun) ownNote(ctx context.Context, args toolArgs) (*domain.Note, error) {
	id, err := args.requiredString("note_id")
	if err != nil {
		return nil, err
	}
	note, err := r.notes.GetByID(ctx, r.userID, id)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, toolErrorf("the user has no note with id %q", id)
	}
	if err != nil {
		return nil, err
	}
	return r.remember(note), nil
}

func (r *assistantRun) createNote(ctx context.Context, args toolArgs) (any, error) {
	title, err := args.title("title")
	if err != nil {
		return nil, err
	}
	content, err := args.requiredString("content")
	if err != nil {
		return nil, err
	}
	// A model that repeats a call must not get a second copy of the note.
	for _, a := range r.actions {
		if a.Type == domain.AssistantNoteCreated && a.Note.Title == title && a.Note.Content == content {
			return map[string]any{"status": "already created by this command, not created again", "note": r.toolNote(a.Note, fullNoteRunes)}, nil
		}
	}
	if err := r.write(); err != nil {
		return nil, err
	}

	note, err := r.notes.Create(ctx, r.userID, title, content)
	if err != nil {
		return nil, err
	}
	note = r.remember(note)
	r.actions = append(r.actions, domain.AssistantAction{Type: domain.AssistantNoteCreated, Note: note})
	return r.toolNote(note, fullNoteRunes), nil
}

func (r *assistantRun) addTag(ctx context.Context, args toolArgs) (any, error) {
	id, err := args.requiredString("note_id")
	if err != nil {
		return nil, err
	}
	title, err := args.title("tag")
	if err != nil {
		return nil, err
	}
	if err := r.write(); err != nil {
		return nil, err
	}

	tag, err := r.tags.Create(ctx, r.userID, id, title)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return nil, toolErrorf("the user has no note with id %q", id)
	case errors.Is(err, domain.ErrDuplicateTag):
		return nil, toolErrorf("the note already has the tag %q", title)
	case err != nil:
		return nil, err
	}

	note, ok := r.seen[tag.NoteID]
	if ok {
		note.Tags = append(note.Tags, tag)
	} else {
		// Read after the insert, so the note already carries the tag.
		if note, err = r.notes.GetByID(ctx, r.userID, tag.NoteID); err != nil {
			return nil, err
		}
		note = r.remember(note)
	}
	r.actions = append(r.actions, domain.AssistantAction{Type: domain.AssistantTagAdded, Note: note, Tag: tag})
	return map[string]any{"note_id": tag.NoteID, "tag": toolTag{ID: tag.ID, Title: tag.Title}}, nil
}

func (r *assistantRun) proposeUpdateNote(ctx context.Context, args toolArgs) (any, error) {
	newTitle, hasTitle, err := args.optionalString("new_title")
	if err != nil {
		return nil, err
	}
	appendText, hasAppend, err := args.optionalString("append_text")
	if err != nil {
		return nil, err
	}
	newContent, hasContent, err := args.optionalString("new_content")
	if err != nil {
		return nil, err
	}
	switch {
	case hasAppend && hasContent:
		return nil, toolErrorf("give append_text or new_content, not both")
	case !hasTitle && !hasAppend && !hasContent:
		return nil, toolErrorf("give new_title, append_text or new_content")
	case hasTitle && newTitle == "":
		return nil, toolErrorf("new_title must not be empty")
	case hasTitle && utf8.RuneCountInString(newTitle) > maxTitleRunes:
		return nil, toolErrorf("new_title must be at most %d characters", maxTitleRunes)
	case hasAppend && appendText == "":
		return nil, toolErrorf("append_text must not be empty")
	case hasContent && newContent == "":
		return nil, toolErrorf("new_content must not be empty; propose_delete_note deletes a note")
	}
	note, err := r.ownNote(ctx, args)
	if err != nil {
		return nil, err
	}

	// An earlier update proposal for the note is the base, so two appends add up.
	title, content := note.Title, note.Content
	if i := r.proposalFor(domain.AssistantProposal{Note: note}); i >= 0 && r.proposals[i].Type == domain.AssistantProposeUpdateNote {
		title, content = r.proposals[i].NewTitle, r.proposals[i].NewContent
	}
	if hasTitle {
		title = newTitle
	}
	switch {
	case hasContent:
		content = newContent
	case hasAppend && strings.TrimSpace(content) == "":
		content = appendText
	case hasAppend:
		content = strings.TrimRight(content, "\n") + "\n" + appendText
	}
	if title == note.Title && content == note.Content {
		return nil, toolErrorf("the proposal would not change the note")
	}

	if err := r.propose(domain.AssistantProposal{
		Type: domain.AssistantProposeUpdateNote, Note: note, NewTitle: title, NewContent: content,
	}); err != nil {
		return nil, err
	}
	truncated, cut := truncateRunes(content, fullNoteRunes)
	return map[string]any{
		"status":            proposedStatus,
		"note_id":           note.ID,
		"new_title":         title,
		"new_content":       truncated,
		"content_truncated": cut,
	}, nil
}

func (r *assistantRun) proposeDeleteNote(ctx context.Context, args toolArgs) (any, error) {
	note, err := r.ownNote(ctx, args)
	if err != nil {
		return nil, err
	}
	if err := r.propose(domain.AssistantProposal{Type: domain.AssistantProposeDeleteNote, Note: note}); err != nil {
		return nil, err
	}
	return map[string]any{"status": proposedStatus, "note_id": note.ID, "title": note.Title}, nil
}

func (r *assistantRun) proposeRemoveTag(ctx context.Context, args toolArgs) (any, error) {
	id, err := args.requiredString("tag_id")
	if err != nil {
		return nil, err
	}
	tag, err := r.tags.GetByID(ctx, r.userID, id)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, toolErrorf("the user has no tag with id %q", id)
	}
	if err != nil {
		return nil, err
	}
	note, ok := r.seen[tag.NoteID]
	if !ok {
		if note, err = r.notes.GetByID(ctx, r.userID, tag.NoteID); err != nil {
			return nil, err
		}
		note = r.remember(note)
	}

	if err := r.propose(domain.AssistantProposal{Type: domain.AssistantProposeRemoveTag, Note: note, Tag: tag}); err != nil {
		return nil, err
	}
	return map[string]any{"status": proposedStatus, "note_id": note.ID, "tag": toolTag{ID: tag.ID, Title: tag.Title}}, nil
}

// proposalFor returns the index of the proposal that p would replace, or -1:
// the update or deletion of the same note, or the removal of the same tag.
func (r *assistantRun) proposalFor(p domain.AssistantProposal) int {
	for i, old := range r.proposals {
		switch {
		case p.Tag == nil && old.Tag == nil && old.Note.ID == p.Note.ID,
			p.Tag != nil && old.Tag != nil && old.Tag.ID == p.Tag.ID:
			return i
		}
	}
	return -1
}

// propose keeps one proposal per note and one per tag: a later one replaces
// the earlier and costs nothing more.
func (r *assistantRun) propose(p domain.AssistantProposal) error {
	if i := r.proposalFor(p); i >= 0 {
		r.proposals[i] = p
		return nil
	}
	if err := r.write(); err != nil {
		return err
	}
	r.proposals = append(r.proposals, p)
	return nil
}

// write takes one change or proposal out of the command's budget of
// maxWrites, which bounds what a command, or a note's content read as
// instructions, can do.
func (r *assistantRun) write() error {
	if len(r.actions)+len(r.proposals) >= r.maxWrites {
		return toolErrorf("this command may make at most %d changes and proposals; tell the user which were not made", r.maxWrites)
	}
	return nil
}

// toolNote is a note as the model sees it. Times are in the user's time zone,
// like the current time in the system prompt.
type toolNote struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Content   string    `json:"content"`
	Truncated bool      `json:"content_truncated,omitempty"`
	Tags      []toolTag `json:"tags"`
	CreatedAt string    `json:"created_at"`
	UpdatedAt string    `json:"updated_at"`
	Score     *float32  `json:"score,omitempty"` // similarity to the query, at most 1
}

type toolTag struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

func (r *assistantRun) toolNote(n *domain.Note, maxRunes int) toolNote {
	content, truncated := truncateRunes(n.Content, maxRunes)
	tags := make([]toolTag, len(n.Tags))
	for i, t := range n.Tags {
		tags[i] = toolTag{ID: t.ID, Title: t.Title}
	}
	return toolNote{
		ID:        n.ID,
		Title:     n.Title,
		Content:   content,
		Truncated: truncated,
		Tags:      tags,
		CreatedAt: n.CreatedAt.In(r.loc).Format(time.RFC3339),
		UpdatedAt: n.UpdatedAt.In(r.loc).Format(time.RFC3339),
	}
}

// truncateRunes cuts s after n runes and reports whether it did.
func truncateRunes(s string, n int) (string, bool) {
	i := 0
	for pos := range s {
		if i == n {
			return s[:pos], true
		}
		i++
	}
	return s, false
}

// toolArgs are the arguments of a function call as the model sent them. They
// follow the tool's schema only loosely, so every value is checked again.
type toolArgs map[string]any

func (a toolArgs) requiredString(name string) (string, error) {
	s, _, err := a.optionalString(name)
	if err != nil {
		return "", err
	}
	if s == "" {
		return "", toolErrorf("%s is required", name)
	}
	return s, nil
}

// title is a required title of a note or a tag.
func (a toolArgs) title(name string) (string, error) {
	s, err := a.requiredString(name)
	if err != nil {
		return "", err
	}
	if utf8.RuneCountInString(s) > maxTitleRunes {
		return "", toolErrorf("%s must be at most %d characters", name, maxTitleRunes)
	}
	return s, nil
}

// optionalString returns the value without surrounding space and whether it
// was given.
func (a toolArgs) optionalString(name string) (string, bool, error) {
	v, ok := a[name]
	if !ok || v == nil {
		return "", false, nil
	}
	s, ok := v.(string)
	if !ok {
		return "", false, toolErrorf("%s must be a string", name)
	}
	return strings.TrimSpace(s), true, nil
}

// optionalInt returns def when the argument is missing and clamps it to
// [lo, hi], so a model asking for too many results gets the most allowed.
func (a toolArgs) optionalInt(name string, def, lo, hi int) (int, error) {
	v, ok := a[name]
	if !ok || v == nil {
		return def, nil
	}
	var f float64
	switch n := v.(type) {
	case float64:
		f = n
	case int:
		f = float64(n)
	case int64:
		f = float64(n)
	default:
		return 0, toolErrorf("%s must be an integer", name)
	}
	if f != math.Trunc(f) {
		return 0, toolErrorf("%s must be an integer", name)
	}
	return int(math.Max(float64(lo), math.Min(float64(hi), f))), nil
}
