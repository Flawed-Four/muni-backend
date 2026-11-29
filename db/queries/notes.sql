-- GetNotes and CountNotes build their filters at runtime, so they are
-- hand-written in internal/infrastructure/database/sqlc/notes.go.

-- name: CreateNote :one
INSERT INTO notes (user_id, title, content, embedding, embedding_model, updated_at)
VALUES (sqlc.arg(user_id), sqlc.arg(title), sqlc.arg(content), sqlc.arg(embedding), sqlc.arg(embedding_model), sqlc.arg(updated_at))
RETURNING *;

-- name: GetNoteByID :one
SELECT * FROM notes
WHERE id = $1;

-- name: UpdateNote :one
UPDATE notes
SET title = sqlc.arg(title), content = sqlc.arg(content),
    embedding = sqlc.arg(embedding), embedding_model = sqlc.arg(embedding_model),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: DeleteNote :exec
DELETE FROM notes
WHERE id = $1;
