package usecase

import (
	"context"
	"time"

	"github.com/Flawed-Four/muni-backend/internal/domain"
)

type NoteUsecase struct {
	notes    domain.NoteRepository
	tags     domain.NoteTagRepository
	embedder domain.Embedder
}

func NewNoteUsecase(notes domain.NoteRepository, tags domain.NoteTagRepository, embedder domain.Embedder) *NoteUsecase {
	return &NoteUsecase{
		notes:    notes,
		tags:     tags,
		embedder: embedder,
	}
}

// Create embeds the note before inserting it, so a failed embedding
// (domain.ErrEmbeddingUnavailable) writes nothing.
func (u *NoteUsecase) Create(ctx context.Context, userID, title, content string) (*domain.Note, error) {
	embedding, err := u.embed(ctx, title, content)
	if err != nil {
		return nil, err
	}
	note, err := u.notes.Create(ctx, &domain.Note{
		UserID:    userID,
		Title:     title,
		Content:   content,
		Embedding: embedding,
		UpdatedAt: time.Now(),
	})
	if err != nil {
		return nil, err
	}
	note.Tags = []*domain.NoteTag{}
	return note, nil
}

func (u *NoteUsecase) GetByID(ctx context.Context, userID, id string) (*domain.Note, error) {
	note, err := u.notes.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if note.UserID != userID {
		return nil, domain.ErrNotFound
	}

	noteTags, err := u.tags.ListByNoteID(ctx, id)
	if err != nil {
		return nil, err
	}
	if noteTags == nil {
		noteTags = []*domain.NoteTag{}
	}
	note.Tags = noteTags

	return note, nil
}

func (u *NoteUsecase) List(ctx context.Context, userID string, filter domain.NoteFilter) ([]*domain.Note, int, error) {
	filter.UserID = userID
	notes, total, err := u.notes.List(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	if err := u.attachTags(ctx, notes); err != nil {
		return nil, 0, err
	}
	return notes, total, nil
}

// Search returns the user's notes closest in meaning to query, best first,
// with their tags. Notes embedded by another model are left out until they
// are reindexed.
func (u *NoteUsecase) Search(ctx context.Context, userID, query string, limit int) ([]*domain.NoteMatch, error) {
	vector, err := u.embedder.EmbedQuery(ctx, query)
	if err != nil {
		return nil, err
	}
	matches, err := u.notes.Search(ctx, domain.NoteSearch{
		UserID:    userID,
		Embedding: vector,
		Model:     u.embedder.Model(),
		Limit:     limit,
	})
	if err != nil {
		return nil, err
	}

	notes := make([]*domain.Note, len(matches))
	for i, m := range matches {
		notes[i] = m.Note
	}
	if err := u.attachTags(ctx, notes); err != nil {
		return nil, err
	}
	return matches, nil
}

// attachTags sets Tags on every note, to an empty slice when it has none.
func (u *NoteUsecase) attachTags(ctx context.Context, notes []*domain.Note) error {
	if len(notes) == 0 {
		return nil
	}
	noteIDs := make([]string, len(notes))
	for i, n := range notes {
		noteIDs[i] = n.ID
	}

	tagsMap, err := u.tags.ListByNoteIDs(ctx, noteIDs)
	if err != nil {
		return err
	}
	for _, n := range notes {
		if tags, ok := tagsMap[n.ID]; ok {
			n.Tags = tags
		} else {
			n.Tags = []*domain.NoteTag{}
		}
	}
	return nil
}

// Update checks ownership before embedding, so another user's note costs no
// embedding call, and re-embeds on every update.
func (u *NoteUsecase) Update(ctx context.Context, userID, id, title, content string) (*domain.Note, error) {
	note, err := u.notes.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if note.UserID != userID {
		return nil, domain.ErrNotFound
	}

	embedding, err := u.embed(ctx, title, content)
	if err != nil {
		return nil, err
	}
	note.Title = title
	note.Content = content
	note.Embedding = embedding
	note.UpdatedAt = time.Now()

	updatedNote, err := u.notes.Update(ctx, note)
	if err != nil {
		return nil, err
	}

	tags, err := u.tags.ListByNoteID(ctx, id)
	if err != nil {
		return nil, err
	}
	if tags == nil {
		tags = []*domain.NoteTag{}
	}
	updatedNote.Tags = tags

	return updatedNote, nil
}

func (u *NoteUsecase) Delete(ctx context.Context, userID, id string) error {
	note, err := u.notes.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if note.UserID != userID {
		return domain.ErrNotFound
	}

	return u.notes.Delete(ctx, id)
}

func (u *NoteUsecase) ListTags(ctx context.Context, userID, noteID string) ([]*domain.NoteTag, error) {
	note, err := u.notes.GetByID(ctx, noteID)
	if err != nil {
		return nil, err
	}
	if note.UserID != userID {
		return nil, domain.ErrNotFound
	}

	return u.tags.ListByNoteID(ctx, noteID)
}

func (u *NoteUsecase) embed(ctx context.Context, title, content string) (*domain.NoteEmbedding, error) {
	vectors, err := u.embedder.EmbedDocuments(ctx, []domain.EmbeddingDocument{{Title: title, Text: content}})
	if err != nil {
		return nil, err
	}
	return &domain.NoteEmbedding{Vector: vectors[0], Model: u.embedder.Model()}, nil
}
