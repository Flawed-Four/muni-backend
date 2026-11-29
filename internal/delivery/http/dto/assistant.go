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
}

func NewAssistantResponse(r *domain.AssistantResult) AssistantResponse {
	notes := make([]NoteResponse, len(r.Shown))
	for i, n := range r.Shown {
		notes[i] = NewNoteResponse(n)
	}
	return AssistantResponse{Reply: r.Reply, Notes: notes}
}

type AssistantEnvelope struct {
	Data AssistantResponse `json:"data"`
}
