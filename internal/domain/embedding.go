package domain

import "context"

// EmbeddingDimensions is the size of every embedding. Stored vectors have
// this size, so changing it needs a migration and re-embedding all data.
const EmbeddingDimensions = 768

// EmbeddingDocument is a text stored for retrieval.
type EmbeddingDocument struct {
	Title string // optional
	Text  string // may be blank, e.g. a note with only a title
}

// Embedder turns text into vectors for semantic search. Documents and queries
// are embedded differently, so a search text must go through EmbedQuery.
//
// Vectors of different models are not comparable: store Model() with every
// vector and compare only vectors of the same model.
type Embedder interface {
	Model() string
	// EmbedDocuments returns one vector per document, in order.
	EmbedDocuments(ctx context.Context, docs []EmbeddingDocument) ([][]float32, error)
	EmbedQuery(ctx context.Context, query string) ([]float32, error)
}
