package usecase

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Flawed-Four/muni-backend/internal/domain"
)

// SessionTTL is how long a session stays valid after login.
type SessionTTL time.Duration

// ClientInfo describes the client a session is created for.
type ClientInfo struct {
	UserAgent string
	IP        string
}

// Session is the result of a successful login.
type Session struct {
	Token     string
	ExpiresAt time.Time
}

// RegistrationOptions bounds email verification at sign-up;
// config.RegistrationConfig documents them.
type RegistrationOptions struct {
	OTPTTL         time.Duration
	MaxAttempts    int
	ResendCooldown time.Duration
	MaxSends       int
	SendWindow     time.Duration
}

type AuthUsecase struct {
	users    domain.UserRepository
	sessions domain.SessionRepository
	hasher   domain.PasswordHasher
	tokens   domain.TokenService
	kv       domain.KeyValueStore
	mail     domain.EmailSender
	ttl      time.Duration
	reg      RegistrationOptions
}

func NewAuthUsecase(
	users domain.UserRepository,
	sessions domain.SessionRepository,
	hasher domain.PasswordHasher,
	tokens domain.TokenService,
	kv domain.KeyValueStore,
	mail domain.EmailSender,
	ttl SessionTTL,
	reg RegistrationOptions,
) (*AuthUsecase, error) {
	switch {
	case reg.OTPTTL <= 0:
		return nil, fmt.Errorf("registration otp ttl must be positive, got %s", reg.OTPTTL)
	case reg.MaxAttempts < 1:
		return nil, fmt.Errorf("registration otp max attempts must be at least 1, got %d", reg.MaxAttempts)
	// A cooldown as long as the code would leave no time to use a resent one.
	case reg.ResendCooldown <= 0 || reg.ResendCooldown >= reg.OTPTTL:
		return nil, fmt.Errorf("registration otp resend cooldown must be in (0, %s), got %s", reg.OTPTTL, reg.ResendCooldown)
	case reg.MaxSends < 1:
		return nil, fmt.Errorf("registration otp max sends must be at least 1, got %d", reg.MaxSends)
	case reg.SendWindow <= 0:
		return nil, fmt.Errorf("registration otp send window must be positive, got %s", reg.SendWindow)
	}
	return &AuthUsecase{
		users:    users,
		sessions: sessions,
		hasher:   hasher,
		tokens:   tokens,
		kv:       kv,
		mail:     mail,
		ttl:      time.Duration(ttl),
		reg:      reg,
	}, nil
}

// Login creates a server-side session for valid credentials. Unknown email and
// wrong password both yield ErrInvalidCredentials to avoid user enumeration.
func (u *AuthUsecase) Login(ctx context.Context, email, password string, client ClientInfo) (*Session, error) {
	user, err := u.users.GetByEmail(ctx, normalizeEmail(email))
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, domain.ErrInvalidCredentials
		}
		return nil, err
	}

	if err := u.hasher.Compare(user.PasswordHash, password); err != nil {
		return nil, domain.ErrInvalidCredentials
	}
	return u.startSession(ctx, user.ID, client)
}

// startSession creates a server-side session for userID and returns its token.
func (u *AuthUsecase) startSession(ctx context.Context, userID string, client ClientInfo) (*Session, error) {
	token, hash, err := u.tokens.New()
	if err != nil {
		return nil, fmt.Errorf("generate token: %w", err)
	}

	created, err := u.sessions.Create(ctx, &domain.Session{
		UserID:    userID,
		TokenHash: hash,
		UserAgent: client.UserAgent,
		IPAddress: client.IP,
		ExpiresAt: time.Now().Add(u.ttl),
	})
	if err != nil {
		return nil, err
	}
	return &Session{Token: token, ExpiresAt: created.ExpiresAt}, nil
}

// Authenticate resolves a token to its user ID, or ErrInvalidToken if the
// session is unknown, revoked or expired.
func (u *AuthUsecase) Authenticate(ctx context.Context, token string) (string, error) {
	s, err := u.sessions.Touch(ctx, u.tokens.Hash(token))
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return "", domain.ErrInvalidToken
		}
		return "", err
	}
	return s.UserID, nil
}

// Logout revokes the session behind token.
func (u *AuthUsecase) Logout(ctx context.Context, token string) error {
	return u.sessions.Revoke(ctx, u.tokens.Hash(token))
}

// LogoutAll revokes every session of the user.
func (u *AuthUsecase) LogoutAll(ctx context.Context, userID string) error {
	return u.sessions.RevokeAllForUser(ctx, userID)
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}
