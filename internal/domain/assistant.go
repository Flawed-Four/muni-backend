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
}
