package di

import (
	"net/http"

	"github.com/Flawed-Four/muni-backend/internal/config"
	"github.com/Flawed-Four/muni-backend/internal/delivery/http/handler"
	"github.com/Flawed-Four/muni-backend/internal/usecase"
)

// App is the root of the dependency graph assembled by Wire.
type App struct {
	Server *http.Server
}

// ProvideAssistantOptions exposes the assistant's limits to the usecase layer.
func ProvideAssistantOptions(cfg *config.Config) usecase.AssistantOptions {
	return usecase.AssistantOptions{
		MaxSteps:        cfg.Assistant.MaxSteps,
		MaxWrites:       cfg.Assistant.MaxWrites,
		Timeout:         cfg.Assistant.Timeout,
		ConversationTTL: cfg.Assistant.ConversationTTL,
		RateLimit:       cfg.Assistant.RateLimit,
		RateWindow:      cfg.Assistant.RateWindow,
	}
}

// ProvideMaxAudioBytes exposes the size limit of a spoken command to the delivery layer.
func ProvideMaxAudioBytes(cfg *config.Config) handler.MaxAudioBytes {
	return handler.MaxAudioBytes(cfg.Assistant.MaxAudioBytes)
}

// ProvideSessionTTL exposes the configured session lifetime to the usecase layer.
func ProvideSessionTTL(cfg *config.Config) usecase.SessionTTL {
	return usecase.SessionTTL(cfg.Session.TTL)
}
