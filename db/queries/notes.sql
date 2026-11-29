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

-- name: SearchNotes :many
-- Exact cosine distance over one user's notes; there is no vector index.
-- Only vectors made by the same model are comparable.
SELECT id, user_id, title, content, created_at, updated_at,
       (embedding <=> sqlc.arg(embedding))::float4 AS distance
FROM notes
WHERE user_id = sqlc.arg(user_id) AND embedding_model = sqlc.arg(model)
ORDER BY embedding <=> sqlc.arg(embedding)
LIMIT sqlc.arg(row_limit)::bigint;

-- name: ListNotesToReindex :many
-- Notes embedded by another model. Each one written drops out of the next
-- call, so no offset is needed.
SELECT id, title, content, updated_at
FROM notes
WHERE embedding_model <> sqlc.arg(model)
ORDER BY id
LIMIT sqlc.arg(row_limit)::bigint;

-- name: SetNoteEmbedding :execrows
-- Writes nothing if the note changed after it was read; that update has
-- embedded it already.
UPDATE notes
SET embedding = sqlc.arg(embedding), embedding_model = sqlc.arg(embedding_model)
WHERE id = sqlc.arg(id) AND updated_at = sqlc.arg(updated_at);
