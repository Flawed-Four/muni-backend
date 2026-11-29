package domain

import "time"

// AssistantCommand is one instruction a user gave about their own notes, in
// their own words.
type AssistantCommand struct {
	UserID string
	Text   string
	// Location is the user's time zone, so that "yesterday" means their
	// yesterday. nil means UTC.
	Location *time.Location
}

// AssistantResult is the outcome of one command.
type AssistantResult struct {
	// Reply is the assistant's message to the user, in the user's language.
	Reply string
	// Shown are the notes the reply is about, with their tags: the matches of a
	// lookup, or the candidates when the assistant asks which note was meant.
	Shown []*Note
	// Actions are the changes the command made, in order. They are already
	// saved.
	Actions []AssistantAction
}

type AssistantActionType string

const (
	AssistantNoteCreated AssistantActionType = "note_created"
	AssistantTagAdded    AssistantActionType = "tag_added"
)

// AssistantAction is one change a command made.
type AssistantAction struct {
	Type AssistantActionType
	// Note is the note created, or the note the tag was added to, as it is at
	// the end of the command.
	Note *Note
	// Tag is the tag added; nil for AssistantNoteCreated.
	Tag *NoteTag
}
