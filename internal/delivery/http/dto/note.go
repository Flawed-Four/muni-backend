package dto

import (
	"time"

	"github.com/Flawed-Four/muni-backend/internal/domain"
)

type CreateNoteRequest struct {
	Title   string `json:"title" binding:"required,min=1,max=255" example:"My Meeting Notes"`
	Content string `json:"content" binding:"required" example:"Discussed the new roadmap..."`
}

type UpdateNoteRequest struct {
	Title   string `json:"title" binding:"required,min=1,max=255" example:"Updated Meeting Notes"`
	Content string `json:"content" binding:"required" example:"Discussed the new roadmap and timeline..."`
}

type NoteResponse struct {
	ID        string            `json:"id"`
	UserID    string            `json:"user_id"`
	Title     string            `json:"title"`
	Content   string            `json:"content"`
	Tags      []NoteTagResponse `json:"tags"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
}

func NewNoteResponse(n *domain.Note) NoteResponse {
	tagResponses := make([]NoteTagResponse, 0, len(n.Tags))
	for _, t := range n.Tags {
		tagResponses = append(tagResponses, NewNoteTagResponse(t))
	}
	return NoteResponse{
		ID:        n.ID,
		UserID:    n.UserID,
		Title:     n.Title,
		Content:   n.Content,
		Tags:      tagResponses,
		CreatedAt: n.CreatedAt,
		UpdatedAt: n.UpdatedAt,
	}
}

type NoteListResponse struct {
	Items      []NoteResponse `json:"items"`
	Total      int            `json:"total"`
	Page       int            `json:"page"`
	Limit      int            `json:"limit"`
	TotalPages int            `json:"total_pages"`
}

type NoteEnvelope struct {
	Data NoteResponse `json:"data"`
}

type NoteListEnvelope struct {
	Data NoteListResponse `json:"data"`
}

// DefaultSearchLimit is the number of results when limit is not given.
const DefaultSearchLimit = 10

type SearchNotesQuery struct {
	Q string `form:"q" binding:"required,max=1000"`
	// A pointer, so an explicit limit=0 is rejected instead of meaning "not given".
	Limit *int `form:"limit" binding:"omitempty,min=1,max=50"`
}

type NoteSearchItem struct {
	NoteResponse
	// Score is the cosine similarity to the query, at most 1; higher is closer.
	Score float32 `json:"score" example:"0.73"`
}

type NoteSearchResponse struct {
	Items []NoteSearchItem `json:"items"`
}

type NoteSearchEnvelope struct {
	Data NoteSearchResponse `json:"data"`
}
