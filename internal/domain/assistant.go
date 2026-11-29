package domain

import "time"

// AssistantCommand is one instruction a user gave about their own notes, in
// their own words.
type AssistantCommand struct {
	UserID string
	// ConversationID continues an earlier conversation of the same user;
	// empty starts a new one.
	ConversationID string
	// Text is a typed command; Audio a spoken one. Exactly one is set.
	Text  string
	Audio *LLMAudio
	// Location is the user's time zone, so that "yesterday" means their
	// yesterday. nil means UTC.
	Location *time.Location
}

// AssistantResult is the outcome of one command.
type AssistantResult struct {
	// ConversationID continues this conversation in the next command. It is
	// empty when the conversation could not be saved.
	ConversationID string
	// Reply is the assistant's message to the user, in the user's language.
	Reply string
	// Heard is what the assistant understood of a spoken command, word for
	// word; empty for a typed one.
	Heard string
	// Shown are the notes the reply is about, with their tags: the matches of a
	// lookup, or the candidates when the assistant asks which note was meant.
	Shown []*Note
	// Actions are the changes the command made, in order. They are already
	// saved.
	Actions []AssistantAction
	// Proposals are changes the assistant only proposes: at most one update or
	// deletion per note and one removal per tag.
	// Nothing of them is saved: the app asks the user to confirm each one and
	// then calls the REST endpoint for it.
	Proposals []AssistantProposal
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

type AssistantProposalType string

const (
	AssistantProposeUpdateNote AssistantProposalType = "update_note"
	AssistantProposeDeleteNote AssistantProposalType = "delete_note"
	AssistantProposeRemoveTag  AssistantProposalType = "remove_tag"
)

// AssistantProposal is a change to an existing note or tag that the user has
// to confirm.
type AssistantProposal struct {
	Type AssistantProposalType
	// Note is the note as it is now; for AssistantProposeRemoveTag, the note
	// the tag is on.
	Note *Note
	// Tag is the tag to remove; nil for other types.
	Tag *NoteTag
	// NewTitle and NewContent are the whole note after an update; empty for
	// other types.
	NewTitle   string
	NewContent string
}
