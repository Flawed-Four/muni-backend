package dto

import "github.com/Flawed-Four/muni-backend/internal/domain"

type AssistantCommandRequest struct {
	Text string `json:"text" binding:"required,max=2000" example:"Tampilkan catatan saya soal anggaran"`
	// ConversationID continues an earlier conversation, so that "the second one" means something. Omit to start a new one.
	ConversationID string `json:"conversation_id" binding:"omitempty,max=64" example:"3q2-7wAAAAAAAAAAAAAAAA"`
	// Timezone is an IANA time zone, so that "yesterday" means the user's yesterday. Empty means UTC.
	Timezone string `json:"timezone" binding:"omitempty,max=64" example:"Asia/Jakarta"`
}

type AssistantResponse struct {
	// ConversationID goes with the next command to continue this conversation. It expires after
	// ASSISTANT_CONVERSATION_TTL, and is empty when the conversation could not be saved.
	ConversationID string `json:"conversation_id" example:"3q2-7wAAAAAAAAAAAAAAAA"`
	// Reply is the assistant's message, in the language of the command.
	Reply string `json:"reply" example:"Ada satu catatan soal anggaran."`
	// Heard is what the assistant understood of a spoken command, word for word; absent for a typed one.
	Heard string `json:"heard,omitempty" example:"Tampilkan catatan saya soal anggaran"`
	// Notes are the notes the reply is about, for the app to display.
	Notes []NoteResponse `json:"notes"`
	// Actions are the changes the command made, in order. They are already saved.
	Actions []AssistantActionResponse `json:"actions"`
	// Proposals are changes nothing has made yet. Show each to the user and, once confirmed, send it: update_note
	// with PUT /notes/{current.id} and the title and content given here, delete_note with DELETE /notes/{current.id},
	// remove_tag with DELETE /tags/{tag.id}.
	Proposals []AssistantProposalResponse `json:"proposals"`
}

type AssistantActionResponse struct {
	Type string `json:"type" enums:"note_created,tag_added" example:"note_created"`
	// Note is the note created, or the note the tag was added to, as it is after the command.
	Note NoteResponse `json:"note"`
	// Tag is the tag added; only for tag_added.
	Tag *NoteTagResponse `json:"tag,omitempty"`
}

type AssistantProposalResponse struct {
	Type string `json:"type" enums:"update_note,delete_note,remove_tag" example:"update_note"`
	// Current is the note as it was when proposed (for remove_tag, the note the tag is on). If its updated_at no
	// longer matches, the note was edited since.
	Current NoteResponse `json:"current"`
	// Tag is the tag to remove; only for remove_tag.
	Tag *NoteTagResponse `json:"tag,omitempty"`
	// Title and Content are the whole note after an update_note, ready for PUT /notes/{id}; empty otherwise.
	Title   string `json:"title,omitempty" example:"Belanja"`
	Content string `json:"content,omitempty" example:"susu, roti\ntelur"`
}

func NewAssistantResponse(r *domain.AssistantResult) AssistantResponse {
	notes := make([]NoteResponse, len(r.Shown))
	for i, n := range r.Shown {
		notes[i] = NewNoteResponse(n)
	}
	actions := make([]AssistantActionResponse, len(r.Actions))
	for i, a := range r.Actions {
		actions[i] = AssistantActionResponse{Type: string(a.Type), Note: NewNoteResponse(a.Note)}
		if a.Tag != nil {
			tag := NewNoteTagResponse(a.Tag)
			actions[i].Tag = &tag
		}
	}
	proposals := make([]AssistantProposalResponse, len(r.Proposals))
	for i, p := range r.Proposals {
		proposals[i] = AssistantProposalResponse{
			Type:    string(p.Type),
			Current: NewNoteResponse(p.Note),
			Title:   p.NewTitle,
			Content: p.NewContent,
		}
		if p.Tag != nil {
			tag := NewNoteTagResponse(p.Tag)
			proposals[i].Tag = &tag
		}
	}
	return AssistantResponse{
		ConversationID: r.ConversationID,
		Reply:          r.Reply,
		Heard:          r.Heard,
		Notes:          notes,
		Actions:        actions,
		Proposals:      proposals,
	}
}

type AssistantEnvelope struct {
	Data AssistantResponse `json:"data"`
}
