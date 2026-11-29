package usecase

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"time"

	"github.com/Flawed-Four/muni-backend/internal/domain"
)

// maxVerificationIDLen bounds a verification id from a client; ours have 22
// characters.
const maxVerificationIDLen = 64

// otpSpace is the number of distinct codes: six decimal digits.
var otpSpace = big.NewInt(1_000_000)

// Registration is a sign-up waiting for the code mailed to Email. ID goes to
// the client and the code to the mailbox, and verifying needs both, so whoever
// registers someone else's address cannot finish.
type Registration struct {
	ID                string
	Email             string
	ExpiresAt         time.Time
	ResendAvailableAt time.Time
}

// VerifiedRegistration is the user a verified registration created, already
// logged in.
type VerifiedRegistration struct {
	User    *domain.User
	Session *Session
}

// pendingRegistration is what the store keeps of a sign-up until its code is
// entered. The password is already hashed and the code is kept only as a hash.
type pendingRegistration struct {
	Name         string `json:"name"`
	Email        string `json:"email"`
	PasswordHash string `json:"password_hash"`
	CodeHash     []byte `json:"code_hash"`
}

// The fixed segment after "otp:register:" keeps an id from a client from
// naming another kind of key.
func registrationKey(id string) string         { return "otp:register:pending:" + id }
func registrationAttemptsKey(id string) string { return "otp:register:attempts:" + id }
func registrationCooldownKey(id string) string { return "otp:register:cooldown:" + id }
func registrationSendsKey(email string) string { return "otp:register:sends:" + email }

// Register starts a sign-up: it mails a code to email and keeps the
// registration until VerifyRegistration gets that code. No user exists until
// then, so nobody can claim an address whose mail they cannot read. An address
// that already has a user is ErrEmailTaken. A mail that cannot be sent leaves
// nothing behind.
func (u *AuthUsecase) Register(ctx context.Context, name, email, password string) (*Registration, error) {
	email = normalizeEmail(email)

	_, err := u.users.GetByEmail(ctx, email)
	if err == nil {
		return nil, domain.ErrEmailTaken
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return nil, err
	}

	hash, err := u.hasher.Hash(password)
	if err != nil {
		if errors.Is(err, domain.ErrPasswordTooLong) {
			return nil, err
		}
		return nil, fmt.Errorf("hash password: %w", err)
	}

	id, err := randomID()
	if err != nil {
		return nil, fmt.Errorf("verification id: %w", err)
	}
	// The first code starts the cooldown like a resent one does.
	if _, err := u.kv.SetNX(ctx, registrationCooldownKey(id), []byte{1}, u.reg.ResendCooldown); err != nil {
		return nil, err
	}

	reg, err := u.sendCode(ctx, id, &pendingRegistration{Name: name, Email: email, PasswordHash: hash})
	if err != nil {
		// Nobody has the code of a registration whose mail was not sent.
		u.forget(ctx, registrationKey(id), registrationCooldownKey(id))
		return nil, err
	}
	return reg, nil
}

// VerifyRegistration creates the user of registration id if code is its
// current code, and logs the user in. A wrong code is
// ErrInvalidVerificationCode, and the MaxAttempts-th one drops the
// registration with ErrTooManyAttempts. An unknown, expired, used or dropped
// id is ErrVerificationNotFound. ErrEmailTaken means another registration of
// the same address was verified first.
func (u *AuthUsecase) VerifyRegistration(ctx context.Context, id, code string, client ClientInfo) (*VerifiedRegistration, error) {
	pending, err := u.loadRegistration(ctx, id)
	if err != nil {
		return nil, err
	}

	// Counted before the code is compared, so concurrent guesses are counted too.
	attempts, err := u.kv.Incr(ctx, registrationAttemptsKey(id), u.reg.OTPTTL)
	if err != nil {
		return nil, err
	}
	if attempts > int64(u.reg.MaxAttempts) {
		u.dropRegistration(ctx, id)
		return nil, domain.ErrTooManyAttempts
	}
	if subtle.ConstantTimeCompare(hashOTP(code), pending.CodeHash) != 1 {
		if attempts == int64(u.reg.MaxAttempts) {
			u.dropRegistration(ctx, id)
			return nil, domain.ErrTooManyAttempts
		}
		return nil, domain.ErrInvalidVerificationCode
	}

	// The registration is dropped only once the user exists, so a database
	// error does not use up the code. Two requests with the same code end with
	// one user: the second gets ErrEmailTaken from the unique email.
	user, err := u.users.Create(ctx, &domain.User{
		Role:         domain.RoleUser,
		Name:         pending.Name,
		Email:        pending.Email,
		PasswordHash: pending.PasswordHash,
	})
	if errors.Is(err, domain.ErrEmailTaken) {
		// Another registration of the address won; this one can never succeed.
		u.dropRegistration(ctx, id)
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	u.dropRegistration(ctx, id)

	session, err := u.startSession(ctx, user.ID, client)
	if err != nil {
		return nil, err
	}
	return &VerifiedRegistration{User: user, Session: session}, nil
}

// ResendRegistrationCode mails registration id a new code. The earlier code
// stops working, and the new one gets the full number of attempts. Codes of
// one registration are at least ResendCooldown apart (ErrResendTooSoon), and
// they count toward the address's MaxSends like the first one. The
// registration expires OTPTTL after the new code.
func (u *AuthUsecase) ResendRegistrationCode(ctx context.Context, id string) (*Registration, error) {
	pending, err := u.loadRegistration(ctx, id)
	if err != nil {
		return nil, err
	}

	free, err := u.kv.SetNX(ctx, registrationCooldownKey(id), []byte{1}, u.reg.ResendCooldown)
	if err != nil {
		return nil, err
	}
	if !free {
		return nil, domain.ErrResendTooSoon
	}

	reg, err := u.sendCode(ctx, id, pending)
	if err != nil {
		// No code went out, so the user may ask again at once.
		u.forget(ctx, registrationCooldownKey(id))
		return nil, err
	}
	// Attempts belong to a code. Every code costs a mail, so MaxSends still
	// bounds the guesses an address can get per SendWindow.
	u.forget(ctx, registrationAttemptsKey(id))
	return reg, nil
}

// loadRegistration returns the pending registration id, or
// ErrVerificationNotFound.
func (u *AuthUsecase) loadRegistration(ctx context.Context, id string) (*pendingRegistration, error) {
	if id == "" || len(id) > maxVerificationIDLen {
		return nil, domain.ErrVerificationNotFound
	}
	raw, err := u.kv.Get(ctx, registrationKey(id))
	if errors.Is(err, domain.ErrNotFound) {
		return nil, domain.ErrVerificationNotFound
	}
	if err != nil {
		return nil, err
	}
	var pending pendingRegistration
	if err := json.Unmarshal(raw, &pending); err != nil {
		return nil, fmt.Errorf("decode pending registration: %w", err)
	}
	return &pending, nil
}

// sendCode gives registration id a new code, stores it with the registration
// and mails it. Any earlier code stops working. One address is sent at most
// MaxSends codes per SendWindow, whichever registrations ask for them.
func (u *AuthUsecase) sendCode(ctx context.Context, id string, pending *pendingRegistration) (*Registration, error) {
	sends, err := u.kv.Incr(ctx, registrationSendsKey(pending.Email), u.reg.SendWindow)
	if err != nil {
		return nil, err
	}
	if sends > int64(u.reg.MaxSends) {
		return nil, domain.ErrTooManyVerificationEmails
	}

	code, err := newOTP()
	if err != nil {
		return nil, err
	}
	pending.CodeHash = hashOTP(code)
	raw, err := json.Marshal(pending)
	if err != nil {
		return nil, fmt.Errorf("encode pending registration: %w", err)
	}

	now := time.Now()
	// Stored before it is mailed, so the code works as soon as it arrives.
	if err := u.kv.Set(ctx, registrationKey(id), raw, u.reg.OTPTTL); err != nil {
		return nil, err
	}
	if err := u.mail.Send(ctx, verificationEmail(pending.Email, code, u.reg.OTPTTL)); err != nil {
		return nil, err
	}
	return &Registration{
		ID:                id,
		Email:             pending.Email,
		ExpiresAt:         now.Add(u.reg.OTPTTL),
		ResendAvailableAt: now.Add(u.reg.ResendCooldown),
	}, nil
}

// dropRegistration ends registration id, whose code then no longer works.
func (u *AuthUsecase) dropRegistration(ctx context.Context, id string) {
	u.forget(ctx, registrationKey(id), registrationAttemptsKey(id), registrationCooldownKey(id))
}

// forget deletes keys that expire on their own anyway. A failure is logged and
// swallowed: the request it belongs to has already succeeded or failed for
// another reason.
func (u *AuthUsecase) forget(ctx context.Context, keys ...string) {
	// The request's context may be done; the keys still have to go.
	ctx = context.WithoutCancel(ctx)
	for _, key := range keys {
		if err := u.kv.Delete(ctx, key); err != nil {
			slog.WarnContext(ctx, "delete registration key", slog.String("err", err.Error()))
		}
	}
}

// newOTP returns a uniformly random code of six decimal digits.
func newOTP() (string, error) {
	n, err := rand.Int(rand.Reader, otpSpace)
	if err != nil {
		return "", fmt.Errorf("verification code: %w", err)
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// hashOTP keeps the code itself out of the store. Six digits are quick to try
// against a hash, so MaxAttempts is what actually protects a code.
func hashOTP(code string) []byte {
	sum := sha256.Sum256([]byte(code))
	return sum[:]
}
