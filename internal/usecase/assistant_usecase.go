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

// maxShownNotes caps the notes a reply can show.
const maxShownNotes = 20

// AssistantOptions bounds every command; config.AssistantConfig documents them.
type AssistantOptions struct {
	MaxSteps int
	Timeout  time.Duration
}

// AssistantUsecase carries out commands about notes given in natural language.
// The language model chooses the tools. Every tool acts for the command's user,
// whatever the model passes, and goes through NoteUsecase and its ownership
// checks.
type AssistantUsecase struct {
	llm   domain.LanguageModel
	notes *NoteUsecase
	opts  AssistantOptions
}

func NewAssistantUsecase(llm domain.LanguageModel, notes *NoteUsecase, opts AssistantOptions) (*AssistantUsecase, error) {
	switch {
	// One step to call tools and one to answer with their results.
	case opts.MaxSteps < 2:
		return nil, fmt.Errorf("assistant max steps must be at least 2, got %d", opts.MaxSteps)
	case opts.Timeout <= 0:
		return nil, fmt.Errorf("assistant timeout must be positive, got %s", opts.Timeout)
	}
	return &AssistantUsecase{llm: llm, notes: notes, opts: opts}, nil
}

// Run carries out one command. Each model step is one Generate call, and the
// tools it asks for run before the next step. The last step may not call
// tools, so the model always ends with a reply. A tool failure the model can
// recover from (an unknown note, a bad argument) goes back to the model; any
// other error ends the command.
func (u *AssistantUsecase) Run(ctx context.Context, cmd domain.AssistantCommand) (*domain.AssistantResult, error) {
	ctx, cancel := context.WithTimeout(ctx, u.opts.Timeout)
	defer cancel()

	loc := cmd.Location
	if loc == nil {
		loc = time.UTC
	}
	run := &assistantRun{notes: u.notes, userID: cmd.UserID, loc: loc, seen: map[string]*domain.Note{}}

	system := assistantSystemPrompt(time.Now().In(loc))
	req := domain.LLMRequest{Input: []domain.LLMPart{{Text: cmd.Text}}}
	for step := 1; ; step++ {
		// System, Tools and ResponseSchema are not inherited from the previous step.
		req.System = system
		req.Tools = assistantTools
		req.ResponseSchema = assistantReplySchema
		last := step == u.opts.MaxSteps
		if last {
			req.ToolChoice = domain.ToolChoiceNone
		}

		resp, err := u.llm.Generate(ctx, req)
		if err != nil {
			return nil, err
		}
		if len(resp.FunctionCalls) == 0 || last {
			return run.finish(ctx, resp.Text)
		}

		results, err := run.call(ctx, resp.FunctionCalls)
		if err != nil {
			return nil, err
		}
		req = domain.LLMRequest{PreviousID: resp.ID, FunctionResults: results}
	}
}

// assistantRun is the state of one command.
type assistantRun struct {
	notes  *NoteUsecase
	userID string
	loc    *time.Location
	// seen holds every note a tool returned, so the notes of the reply need no
	// second read.
	seen map[string]*domain.Note
}

// finish turns the model's last answer into the result. The answer should
// follow assistantReplySchema; one that does not parse is passed on as text.
func (r *assistantRun) finish(ctx context.Context, text string) (*domain.AssistantResult, error) {
	var reply struct {
		Reply        string   `json:"reply"`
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
	return &domain.AssistantResult{Reply: strings.TrimSpace(reply.Reply), Shown: shown}, nil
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
			note = n
		}
		shown = append(shown, note)
	}
	return shown, nil
}
