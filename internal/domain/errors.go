package domain

import "errors"

var (
	ErrNotFound           = errors.New("resource not found")
	ErrEmailTaken         = errors.New("email already registered")
	ErrInvalidCredentials = errors.New("invalid email or password")
	ErrInvalidToken       = errors.New("invalid or expired token")
	ErrPasswordTooLong    = errors.New("password is too long (max 72 bytes)")
	ErrDuplicateTag       = errors.New("tag already exists for this note")
	ErrForbidden          = errors.New("forbidden")
	// ErrEmbeddingUnavailable means the embedding provider failed or could not be reached.
	ErrEmbeddingUnavailable = errors.New("embedding service unavailable")
	// ErrLanguageModelUnavailable means the language model provider failed or could not be reached.
	ErrLanguageModelUnavailable = errors.New("language model service unavailable")
	// ErrUnsupportedAudio means the audio's MIME type is missing, malformed or not accepted by the language model.
	ErrUnsupportedAudio = errors.New("unsupported audio format")
)
