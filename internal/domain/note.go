package domain

import (
	"context"
	"time"
)

type Note struct {
	ID      string
	UserID  string
	Title   string
	Content string
	Tags    []*NoteTag
	// Embedding is required by Create and Update. Reads leave it nil
	// because nothing needs a stored vector back.
	Embedding *NoteEmbedding
	CreatedAt time.Time
	UpdatedAt time.Time
}

// NoteEmbedding is a note's title and content embedded by Model.
type NoteEmbedding struct {
	Vector []float32
	Model  string
}

type NoteFilter struct {
	UserID string
	Search string
	Limit  int
	Offset int
}

// NoteSearch asks for a user's notes closest to a query embedding.
type NoteSearch struct {
	UserID    string
	Embedding []float32
	Model     string // only notes embedded by this model are compared
	Limit     int
}

// NoteMatch is a search result. Score is the cosine similarity to the query,
// at most 1; higher is closer.
type NoteMatch struct {
	Note  *Note
	Score float32
}

type NoteRepository interface {
	Create(ctx context.Context, note *Note) (*Note, error)
	GetByID(ctx context.Context, id string) (*Note, error)
	List(ctx context.Context, filter NoteFilter) ([]*Note, int, error)
	Update(ctx context.Context, note *Note) (*Note, error)
	Delete(ctx context.Context, id string) error
	// Search returns the closest matches first.
	Search(ctx context.Context, search NoteSearch) ([]*NoteMatch, error)
	// ListForReindex returns up to limit notes whose embedding was not made
	// by model, with only ID, Title, Content and UpdatedAt set.
	ListForReindex(ctx context.Context, model string, limit int) ([]*Note, error)
	// SetEmbedding replaces a note's embedding unless the note changed after
	// updatedAt, and reports whether it did.
	SetEmbedding(ctx context.Context, id string, updatedAt time.Time, embedding *NoteEmbedding) (bool, error)
}
