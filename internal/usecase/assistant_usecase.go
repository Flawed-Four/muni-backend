package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/Flawed-Four/muni-backend/internal/domain"
)

const (
	// maxShownNotes caps the notes a reply can show.
	maxShownNotes = 20
	// maxConversationTTL is how long Gemini keeps an interaction on the free
	// tier; a conversation must not outlive the interaction it continues.
	maxConversationTTL = 24 * time.Hour
	// lockSlack keeps a conversation locked a little past the command's
	// timeout, in case releasing the lock fails.
	lockSlack = 5 * time.Second
)

// AssistantOptions bounds every command; config.AssistantConfig documents them.
type AssistantOptions struct {
	MaxSteps        int
	MaxWrites       int
	Timeout         time.Duration
	ConversationTTL time.Duration
	RateLimit       int
	RateWindow      time.Duration
}

// AssistantUsecase carries out commands about notes given in natural language.
// The language model chooses the tools. Every tool acts for the command's user,
// whatever the model passes, and goes through NoteUsecase and its ownership
// checks.
type AssistantUsecase struct {
	llm   domain.LanguageModel
	kv    domain.KeyValueStore
	notes *NoteUsecase
	tags  *NoteTagUsecase
	opts  AssistantOptions
}

func NewAssistantUsecase(llm domain.LanguageModel, kv domain.KeyValueStore, notes *NoteUsecase, tags *NoteTagUsecase, opts AssistantOptions) (*AssistantUsecase, error) {
	switch {
	// One step to call tools and one to answer with their results.
	case opts.MaxSteps < 2:
		return nil, fmt.Errorf("assistant max steps must be at least 2, got %d", opts.MaxSteps)
	case opts.MaxWrites < 1:
		return nil, fmt.Errorf("assistant max writes must be at least 1, got %d", opts.MaxWrites)
	case opts.Timeout <= 0:
		return nil, fmt.Errorf("assistant timeout must be positive, got %s", opts.Timeout)
	case opts.ConversationTTL <= 0 || opts.ConversationTTL > maxConversationTTL:
		return nil, fmt.Errorf("assistant conversation ttl must be in (0, %s], got %s", maxConversationTTL, opts.ConversationTTL)
	case opts.RateLimit < 1:
		return nil, fmt.Errorf("assistant rate limit must be at least 1, got %d", opts.RateLimit)
	case opts.RateWindow <= 0:
		return nil, fmt.Errorf("assistant rate window must be positive, got %s", opts.RateWindow)
	}
	return &AssistantUsecase{llm: llm, kv: kv, notes: notes, tags: tags, opts: opts}, nil
}

// Run carries out one command. Each model step is one Generate call, and the
// tools it asks for run before the next step. The last step may not call
// tools, so the model always ends with a reply. A tool failure the model can
// recover from (an unknown note, a bad argument, the write limit) goes back to
// the model; any other error ends the command, and the changes it made before
// stay saved.
//
// A command with a ConversationID continues that conversation, so the model
// sees the earlier commands and answers; only one command of a conversation
// runs at a time.
func (u *AssistantUsecase) Run(ctx context.Context, cmd domain.AssistantCommand) (*domain.AssistantResult, error) {
	if (cmd.Text == "") == (cmd.Audio == nil) {
		return nil, errors.New("assistant command needs either text or audio")
	}
	ctx, cancel := context.WithTimeout(ctx, u.opts.Timeout)
	defer cancel()

	conversationID, previousID := cmd.ConversationID, ""
	if conversationID == "" {
		id, err := newConversationID()
		if err != nil {
			return nil, err
		}
		conversationID = id
	} else {
		prev, release, err := u.openConversation(ctx, cmd.UserID, conversationID)
		defer release()
		if err != nil {
			return nil, err
		}
		previousID = prev
	}
	// Counted only for commands that reach the model, which is what costs.
	if err := u.allow(ctx, cmd.UserID); err != nil {
		return nil, err
	}

	loc := cmd.Location
	if loc == nil {
		loc = time.UTC
	}
	run := &assistantRun{
		notes:     u.notes,
		tags:      u.tags,
		userID:    cmd.UserID,
		loc:       loc,
		maxWrites: u.opts.MaxWrites,
		seen:      map[string]*domain.Note{},
	}

	system := assistantSystemPrompt(time.Now().In(loc))
	schema := assistantReplySchema
	input := domain.LLMPart{Text: cmd.Text}
	if cmd.Audio != nil {
		schema, input = assistantSpokenReplySchema, domain.LLMPart{Audio: cmd.Audio}
	}
	req := domain.LLMRequest{PreviousID: previousID, Input: []domain.LLMPart{input}}
	for step := 1; ; step++ {
		// System, Tools and ResponseSchema are not inherited from the previous step.
		req.System = system
		req.Tools = assistantTools
		req.ResponseSchema = schema
		last := step == u.opts.MaxSteps
		if last {
			req.ToolChoice = domain.ToolChoiceNone
		}

		resp, err := u.llm.Generate(ctx, req)
		if err != nil {
			return nil, err
		}
		if len(resp.FunctionCalls) == 0 || last {
			result, err := run.finish(ctx, resp.Text)
			if err != nil {
				return nil, err
			}
			// An interaction that still waits for function results cannot take
			// the next command.
			if len(resp.FunctionCalls) == 0 && u.saveConversation(ctx, cmd.UserID, conversationID, resp.ID) {
				result.ConversationID = conversationID
			}
			return result, nil
		}

		results, err := run.call(ctx, resp.FunctionCalls)
		if err != nil {
			return nil, err
		}
		req = domain.LLMRequest{PreviousID: resp.ID, FunctionResults: results}
	}
}

// allow counts the command against the user's fixed-window limit of
// RateLimit commands per RateWindow.
func (u *AssistantUsecase) allow(ctx context.Context, userID string) error {
	n, err := u.kv.Incr(ctx, "assistant:rate:"+userID, u.opts.RateWindow)
	if err != nil {
		return err
	}
	if n > int64(u.opts.RateLimit) {
		return domain.ErrRateLimited
	}
	return nil
}

// assistantRun is the state of one command.
type assistantRun struct {
	notes     *NoteUsecase
	tags      *NoteTagUsecase
	userID    string
	loc       *time.Location
	maxWrites int
	// seen holds one *Note per id for every note a tool read or wrote, so the
	// notes of the reply need no second read and every action shows a note as
	// it is at the end of the command.
	seen      map[string]*domain.Note
	actions   []domain.AssistantAction
	proposals []domain.AssistantProposal
}

// remember keeps note as the command's copy of that note and returns it. A
// note read again is copied into the pointer already handed out.
func (r *assistantRun) remember(note *domain.Note) *domain.Note {
	if old, ok := r.seen[note.ID]; ok {
		*old = *note
		return old
	}
	r.seen[note.ID] = note
	return note
}

// finish turns the model's last answer into the result. The answer should
// follow assistantReplySchema; one that does not parse is passed on as text.
func (r *assistantRun) finish(ctx context.Context, text string) (*domain.AssistantResult, error) {
	var reply struct {
		Reply        string   `json:"reply"`
		Heard        string   `json:"heard"`
		ShownNoteIDs []string `json:"shown_note_ids"`
	}
	if err := json.Unmarshal([]byte(text), &reply); err != nil {
		// Deliberately swallowed: the model's text is still the best reply.
		slog.WarnContext(ctx, "assistant reply does not match its schema", slog.String("err", err.Error()))
		reply.Reply = text
	}

	shown, err := r.shownNotes(ctx, reply.ShownNoteIDs)
	if err != nil {
		return nil, err
	}
	return &domain.AssistantResult{
		Reply:     strings.TrimSpace(reply.Reply),
		Heard:     strings.TrimSpace(reply.Heard),
		Shown:     shown,
		Actions:   r.actions,
		Proposals: r.proposals,
	}, nil
}

// shownNotes returns the user's notes with the given IDs, in order and without
// duplicates. IDs the user has no note for are skipped: the model made them up
// or copied them from the command.
func (r *assistantRun) shownNotes(ctx context.Context, ids []string) ([]*domain.Note, error) {
	shown := make([]*domain.Note, 0, min(len(ids), maxShownNotes))
	added := make(map[string]bool, len(ids))
	for _, id := range ids {
		if len(shown) == maxShownNotes {
			break
		}
		if added[id] {
			continue
		}
		added[id] = true

		note, ok := r.seen[id]
		if !ok {
			n, err := r.notes.GetByID(ctx, r.userID, id)
			if errors.Is(err, domain.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			note = r.remember(n)
		}
		shown = append(shown, note)
	}
	return shown, nil
}
