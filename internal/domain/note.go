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

type NoteRepository interface {
	Create(ctx context.Context, note *Note) (*Note, error)
	GetByID(ctx context.Context, id string) (*Note, error)
	List(ctx context.Context, filter NoteFilter) ([]*Note, int, error)
	Update(ctx context.Context, note *Note) (*Note, error)
	Delete(ctx context.Context, id string) error
}
