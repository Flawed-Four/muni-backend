// Command reindex embeds again every note whose embedding was made by another
// model than GEMINI_EMBEDDING_MODEL. Until it runs, those notes are missing
// from search. Run it after the app is deployed with the new model, so no old
// instance writes vectors of the old one afterwards.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/Flawed-Four/muni-backend/internal/config"
	"github.com/Flawed-Four/muni-backend/internal/di"
	"github.com/Flawed-Four/muni-backend/internal/logging"
)

// batchSize notes go into one embedding call (Gemini takes at most 100).
const batchSize = 50

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	logger, err := logging.New(cfg, os.Stdout)
	if err != nil {
		return err
	}
	slog.SetDefault(logger)

	notes, cleanup, err := di.InitializeReindexer(cfg)
	if err != nil {
		return err
	}
	defer cleanup()

	// Interrupting is safe: every written note is already complete.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	written, err := notes.Reindex(ctx, batchSize)
	if err != nil {
		return err
	}
	slog.InfoContext(ctx, "reindex finished", slog.Int("written", written), slog.String("model", cfg.Gemini.EmbeddingModel))
	return nil
}
