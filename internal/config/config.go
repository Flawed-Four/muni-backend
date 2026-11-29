package config

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/joho/godotenv"
)

type Config struct {
	App          AppConfig
	Log          LogConfig
	DB           DBConfig
	Session      SessionConfig
	Registration RegistrationConfig
	SMTP         SMTPConfig
	Redis        RedisConfig
	Gemini       GeminiConfig
	Assistant    AssistantConfig
}

type AppConfig struct {
	Env  string `env:"APP_ENV" envDefault:"development"`
	Port int    `env:"APP_PORT" envDefault:"8080"`
	// PlatformPort is set by hosts such as Vercel. When set, it replaces Port.
	PlatformPort int `env:"PORT"`
	// TrustedProxies lists the proxy IPs/CIDRs whose X-Forwarded-For is believed.
	// Empty = trust no proxy, so the client IP is the TCP peer address.
	TrustedProxies []string `env:"TRUSTED_PROXIES"`
	// TrustedPlatform is a header that holds the client IP, e.g. CF-Connecting-IP.
	// It is believed from any peer, so only set it when the platform is the only way in.
	TrustedPlatform string `env:"TRUSTED_PLATFORM"`
}

// LogConfig is validated by logging.New.
type LogConfig struct {
	Level  string `env:"LOG_LEVEL" envDefault:"info"` // debug, info, warn or error
	Format string `env:"LOG_FORMAT"`                  // json or text; empty = json in production, text otherwise
}

type DBConfig struct {
	Host     string `env:"DB_HOST" envDefault:"localhost"`
	Port     int    `env:"DB_PORT" envDefault:"5432"`
	User     string `env:"DB_USER,required"`
	Password string `env:"DB_PASSWORD,required"`
	Name     string `env:"DB_NAME,required"`
	SSLMode  string `env:"DB_SSLMODE" envDefault:"disable"`
}

type SessionConfig struct {
	TTL time.Duration `env:"SESSION_TTL" envDefault:"24h"`
}

// RegistrationConfig bounds the one-time codes that verify the email of a new
// account. A registration waits in Redis until its code is entered, so OTPTTL
// is also how long it can be completed. usecase.NewAuthUsecase validates it.
type RegistrationConfig struct {
	// OTPTTL is how long a code, and the registration waiting for it, stays valid.
	OTPTTL time.Duration `env:"REGISTER_OTP_TTL" envDefault:"10m"`
	// MaxAttempts is the number of wrong codes after which the registration is dropped.
	MaxAttempts int `env:"REGISTER_OTP_MAX_ATTEMPTS" envDefault:"5"`
	// ResendCooldown is the wait between two codes of one registration.
	ResendCooldown time.Duration `env:"REGISTER_OTP_RESEND_COOLDOWN" envDefault:"60s"`
	// MaxSends caps the codes mailed to one address per SendWindow, whoever asks.
	MaxSends   int           `env:"REGISTER_OTP_MAX_SENDS" envDefault:"5"`
	SendWindow time.Duration `env:"REGISTER_OTP_SEND_WINDOW" envDefault:"1h"`
}

// SMTPConfig describes the outgoing mail relay. Nothing here is marked required
// because the app must still boot without email; email.NewSMTPSender validates it.
type SMTPConfig struct {
	Host        string        `env:"SMTP_HOST" envDefault:"localhost"`
	Port        int           `env:"SMTP_PORT" envDefault:"587"`
	Username    string        `env:"SMTP_USERNAME"`
	Password    string        `env:"SMTP_PASSWORD"`
	FromAddress string        `env:"SMTP_FROM_ADDRESS"`
	FromName    string        `env:"SMTP_FROM_NAME" envDefault:"Muni"`
	TLSMode     string        `env:"SMTP_TLS_MODE" envDefault:"starttls"` // starttls, tls or none
	Timeout     time.Duration `env:"SMTP_TIMEOUT" envDefault:"10s"`
}

// RedisConfig describes the Redis server behind domain.KeyValueStore.
type RedisConfig struct {
	Host     string        `env:"REDIS_HOST" envDefault:"localhost"`
	Port     int           `env:"REDIS_PORT" envDefault:"6379"`
	Username string        `env:"REDIS_USERNAME"`
	Password string        `env:"REDIS_PASSWORD"`
	DB       int           `env:"REDIS_DB" envDefault:"0"`
	TLS      bool          `env:"REDIS_TLS" envDefault:"false"`
	Timeout  time.Duration `env:"REDIS_TIMEOUT" envDefault:"3s"` // per dial, read and write
}

// GeminiConfig describes the Gemini API behind domain.LanguageModel and
// domain.Embedder. Nothing is required here; llm.NewGemini and
// llm.NewGeminiEmbedder validate what they use.
type GeminiConfig struct {
	APIKey        string        `env:"GEMINI_API_KEY"`
	Model         string        `env:"GEMINI_MODEL" envDefault:"gemini-3.5-flash-lite"`
	ThinkingLevel string        `env:"GEMINI_THINKING_LEVEL" envDefault:"low"`
	Timeout       time.Duration `env:"GEMINI_TIMEOUT" envDefault:"120s"` // per HTTP attempt
	MaxRetries    int           `env:"GEMINI_MAX_RETRIES" envDefault:"2"`
	BaseURL       string        `env:"GEMINI_BASE_URL"` // empty = Google's endpoint
	// EmbeddingModel's vectors are stored, so changing it means re-embedding.
	EmbeddingModel string `env:"GEMINI_EMBEDDING_MODEL" envDefault:"gemini-embedding-2"`
	// EmbeddingTimeout bounds each embedding attempt. It is shorter than
	// Timeout because embeddings are made inside requests.
	EmbeddingTimeout time.Duration `env:"GEMINI_EMBEDDING_TIMEOUT" envDefault:"10s"`
}

// AssistantConfig bounds the assistant that turns typed or spoken commands into
// note operations. Every command costs Gemini calls, so each limit also caps
// what one user can spend. usecase.NewAssistantUsecase validates it.
type AssistantConfig struct {
	// MaxSteps is the number of model steps per command; the last one may not call tools.
	MaxSteps int `env:"ASSISTANT_MAX_STEPS" envDefault:"8"`
	// MaxWrites caps the notes created, tags added and changes proposed per command.
	MaxWrites int `env:"ASSISTANT_MAX_WRITES" envDefault:"20"`
	// Timeout bounds a whole command, all model steps and tools included.
	Timeout time.Duration `env:"ASSISTANT_TIMEOUT" envDefault:"60s"`
	// ConversationTTL is how long a conversation can be continued after its last
	// command. Gemini keeps interactions for 1 day on the free tier, so it may
	// not exceed 24h.
	ConversationTTL time.Duration `env:"ASSISTANT_CONVERSATION_TTL" envDefault:"30m"`
	// RateLimit is the number of commands per user per RateWindow.
	RateLimit  int           `env:"ASSISTANT_RATE_LIMIT" envDefault:"60"`
	RateWindow time.Duration `env:"ASSISTANT_RATE_WINDOW" envDefault:"1h"`
	// MaxAudioBytes caps a spoken command. Vercel refuses request bodies over 4.5 MB.
	MaxAudioBytes int64 `env:"ASSISTANT_MAX_AUDIO_BYTES" envDefault:"4194304"`
}

// DSN returns the PostgreSQL connection string. Every part is escaped, so a
// password like "p@ss/w#rd" stays one password instead of breaking the URL.
func (c DBConfig) DSN() string {
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(c.User, c.Password),
		Host:     net.JoinHostPort(c.Host, strconv.Itoa(c.Port)),
		Path:     "/" + c.Name,
		RawQuery: url.Values{"sslmode": {c.SSLMode}}.Encode(),
	}
	return u.String()
}

// Load reads configuration from the environment, loading .env first if present.
func Load() (*Config, error) {
	_ = godotenv.Load()

	var cfg Config
	if err := env.Parse(&cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if cfg.App.PlatformPort != 0 {
		cfg.App.Port = cfg.App.PlatformPort
	}
	return &cfg, nil
}
