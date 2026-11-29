package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"

	"github.com/Flawed-Four/muni-backend/internal/domain"
	"github.com/Flawed-Four/muni-backend/internal/infrastructure/database/sqlc"
)

type NoteRepository struct {
	q *sqlc.Queries
}

func NewNoteRepository(pool *pgxpool.Pool) *NoteRepository {
	return &NoteRepository{
		q: sqlc.New(pool),
	}
}

func (r *NoteRepository) Create(ctx context.Context, note *domain.Note) (*domain.Note, error) {
	if note.Embedding == nil {
		return nil, errors.New("create note: no embedding")
	}
	row, err := r.q.CreateNote(ctx, sqlc.CreateNoteParams{
		UserID:         note.UserID,
		Title:          note.Title,
		Content:        note.Content,
		Embedding:      pgvector.NewVector(note.Embedding.Vector),
		EmbeddingModel: note.Embedding.Model,
		UpdatedAt:      updatedAt(note.UpdatedAt),
	})
	if err != nil {
		return nil, mapNoteErr(err, "create note")
	}
	return toDomainNote(&row), nil
}

func (r *NoteRepository) GetByID(ctx context.Context, id string) (*domain.Note, error) {
	row, err := r.q.GetNoteByID(ctx, id)
	if err != nil {
		return nil, mapNoteErr(err, "get note by id")
	}
	return toDomainNote(&row), nil
}

func (r *NoteRepository) List(ctx context.Context, filter domain.NoteFilter) ([]*domain.Note, int, error) {
	filterMap := map[string]interface{}{}
	if filter.UserID != "" {
		filterMap["user_id"] = filter.UserID
	}
	if filter.Search != "" {
		filterMap["search"] = filter.Search
	}
	if filter.Limit > 0 {
		filterMap["limit"] = filter.Limit
	}
	if filter.Offset >= 0 {
		filterMap["offset"] = filter.Offset
	}

	rows, err := r.q.GetNotes(ctx, filterMap)
	if err != nil {
		return nil, 0, mapNoteErr(err, "list notes")
	}

	total, err := r.q.CountNotes(ctx, filterMap)
	if err != nil {
		return nil, 0, mapNoteErr(err, "count notes")
	}

	notes := make([]*domain.Note, len(rows))
	for i := range rows {
		notes[i] = toDomainNote(&rows[i])
	}

	return notes, total, nil
}

func (r *NoteRepository) Update(ctx context.Context, note *domain.Note) (*domain.Note, error) {
	if note.Embedding == nil {
		return nil, errors.New("update note: no embedding")
	}
	row, err := r.q.UpdateNote(ctx, sqlc.UpdateNoteParams{
		ID:             note.ID,
		Title:          note.Title,
		Content:        note.Content,
		Embedding:      pgvector.NewVector(note.Embedding.Vector),
		EmbeddingModel: note.Embedding.Model,
		UpdatedAt:      updatedAt(note.UpdatedAt),
	})
	if err != nil {
		return nil, mapNoteErr(err, "update note")
	}
	return toDomainNote(&row), nil
}

func (r *NoteRepository) Delete(ctx context.Context, id string) error {
	if err := r.q.DeleteNote(ctx, id); err != nil {
		return mapNoteErr(err, "delete note")
	}
	return nil
}

func (r *NoteRepository) Search(ctx context.Context, search domain.NoteSearch) ([]*domain.NoteMatch, error) {
	rows, err := r.q.SearchNotes(ctx, sqlc.SearchNotesParams{
		Embedding: pgvector.NewVector(search.Embedding),
		UserID:    search.UserID,
		Model:     search.Model,
		RowLimit:  int64(search.Limit),
	})
	if err != nil {
		return nil, mapNoteErr(err, "search notes")
	}

	matches := make([]*domain.NoteMatch, len(rows))
	for i, row := range rows {
		matches[i] = &domain.NoteMatch{
			Note: &domain.Note{
				ID:        row.ID,
				UserID:    row.UserID,
				Title:     row.Title,
				Content:   row.Content,
				CreatedAt: row.CreatedAt.Time,
				UpdatedAt: row.UpdatedAt.Time,
			},
			// <=> is the cosine distance, 1 - cosine similarity.
			Score: 1 - row.Distance,
		}
	}
	return matches, nil
}

func (r *NoteRepository) ListForReindex(ctx context.Context, model string, limit int) ([]*domain.Note, error) {
	rows, err := r.q.ListNotesToReindex(ctx, sqlc.ListNotesToReindexParams{Model: model, RowLimit: int64(limit)})
	if err != nil {
		return nil, mapNoteErr(err, "list notes to reindex")
	}
	notes := make([]*domain.Note, len(rows))
	for i, row := range rows {
		notes[i] = &domain.Note{ID: row.ID, Title: row.Title, Content: row.Content, UpdatedAt: row.UpdatedAt.Time}
	}
	return notes, nil
}

func (r *NoteRepository) SetEmbedding(ctx context.Context, id string, updatedAt time.Time, embedding *domain.NoteEmbedding) (bool, error) {
	n, err := r.q.SetNoteEmbedding(ctx, sqlc.SetNoteEmbeddingParams{
		ID:             id,
		UpdatedAt:      pgtype.Timestamptz{Time: updatedAt, Valid: true},
		Embedding:      pgvector.NewVector(embedding.Vector),
		EmbeddingModel: embedding.Model,
	})
	if err != nil {
		return false, mapNoteErr(err, "set note embedding")
	}
	return n == 1, nil
}

func mapNoteErr(err error, op string) error {
	if pgCode(err) == pgerrcode.ForeignKeyViolation {
		return domain.ErrNotFound
	}
	return mapErr(err, op)
}

// updatedAt treats a zero time as now.
func updatedAt(t time.Time) pgtype.Timestamptz {
	if t.IsZero() {
		t = time.Now()
	}
	return pgtype.Timestamptz{Time: t, Valid: true}
}

// toDomainNote leaves Embedding nil; see domain.Note.
func toDomainNote(row *sqlc.Note) *domain.Note {
	return &domain.Note{
		ID:        row.ID,
		UserID:    row.UserID,
		Title:     row.Title,
		Content:   row.Content,
		CreatedAt: row.CreatedAt.Time,
		UpdatedAt: row.UpdatedAt.Time,
	}
}
