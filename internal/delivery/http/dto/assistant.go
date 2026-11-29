package dto

import "github.com/Flawed-Four/muni-backend/internal/domain"

type AssistantCommandRequest struct {
	Text string `json:"text" binding:"required,max=2000" example:"Tampilkan catatan saya soal anggaran"`
	// Timezone is an IANA time zone, so that "yesterday" means the user's yesterday. Empty means UTC.
	Timezone string `json:"timezone" binding:"omitempty,max=64" example:"Asia/Jakarta"`
}

type AssistantResponse struct {
	// Reply is the assistant's message, in the language of the command.
	Reply string `json:"reply" example:"Ada satu catatan soal anggaran."`
	// Notes are the notes the reply is about, for the app to display.
	Notes []NoteResponse `json:"notes"`
	// Actions are the changes the command made, in order. They are already saved.
	Actions []AssistantActionResponse `json:"actions"`
}

type AssistantActionResponse struct {
	Type string `json:"type" enums:"note_created,tag_added" example:"note_created"`
	// Note is the note created, or the note the tag was added to, as it is after the command.
	Note NoteResponse `json:"note"`
	// Tag is the tag added; only for tag_added.
	Tag *NoteTagResponse `json:"tag,omitempty"`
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
	return AssistantResponse{Reply: r.Reply, Notes: notes, Actions: actions}
}

type AssistantEnvelope struct {
	Data AssistantResponse `json:"data"`
}
