package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/Flawed-Four/muni-backend/internal/config"
	"github.com/Flawed-Four/muni-backend/internal/delivery/http/dto"
	"github.com/Flawed-Four/muni-backend/internal/di"
	"github.com/Flawed-Four/muni-backend/internal/domain"
)

// resetRegistration clears everything a sign-up touches: users, Redis and the inbox.
func resetRegistration(t *testing.T) {
	t.Helper()
	resetDB(t)
	resetRedis(t)
	resetMail(t)
}

// redisKeys lists the keys matching pattern, sorted.
func redisKeys(t *testing.T, pattern string) []string {
	t.Helper()
	keys, err := testRedis.Keys(context.Background(), pattern).Result()
	if err != nil {
		t.Fatalf("KEYS %s: %v", pattern, err)
	}
	slices.Sort(keys)
	return keys
}

func countUsers(t *testing.T) int {
	t.Helper()
	var n int
	if err := testPool.QueryRow(context.Background(), "SELECT count(*) FROM users").Scan(&n); err != nil {
		t.Fatalf("count users: %v", err)
	}
	return n
}

// otherCode returns a valid-looking code that is not code.
func otherCode(t *testing.T, code string) string {
	t.Helper()
	n, err := strconv.Atoi(code)
	if err != nil {
		t.Fatalf("code %q is not a number", code)
	}
	return fmt.Sprintf("%06d", (n+1)%1_000_000)
}

func verify(t *testing.T, verificationID, code string) *httptest.ResponseRecorder {
	t.Helper()
	return do(t, http.MethodPost, "/api/v1/auth/register/verify",
		dto.VerifyRegistrationRequest{VerificationID: verificationID, Code: code}, "")
}

func TestRegisterMailsCodeAndCreatesNoUser(t *testing.T) {
	resetRegistration(t)

	reg, code := startRegistration(t, "Harun Phisher", "Harun@Example.com", "s3cretpass")
	if reg.Email != "harun@example.com" || len(reg.VerificationID) != 22 {
		t.Fatalf("registration = %+v", reg)
	}
	if d := time.Until(reg.ExpiresAt); d <= 0 || d > testCfg.Registration.OTPTTL {
		t.Fatalf("expires_at = %v, want within (0, %v] from now", reg.ExpiresAt, testCfg.Registration.OTPTTL)
	}
	if d := time.Until(reg.ResendAvailableAt); d <= 0 || d > testCfg.Registration.ResendCooldown {
		t.Fatalf("resend_available_at = %v, want within (0, %v] from now", reg.ResendAvailableAt, testCfg.Registration.ResendCooldown)
	}
	if n := countUsers(t); n != 0 {
		t.Fatalf("%d users before verification, want 0", n)
	}

	messages := inbox(t)
	if len(messages) != 1 {
		t.Fatalf("inbox has %d messages, want 1", len(messages))
	}
	msg := latestMailTo(t, "harun@example.com")
	if msg.From.Address != "noreply@muni.test" || msg.Subject != "Your Muni verification code" {
		t.Fatalf("From = %+v, Subject = %q", msg.From, msg.Subject)
	}
	if !strings.Contains(msg.HTML, code) {
		t.Fatalf("HTML lacks the code %s: %q", code, msg.HTML)
	}
	// The name is the sender's own text; mail to someone else's address must not carry it.
	for part, body := range map[string]string{"subject": msg.Subject, "text": msg.Text, "html": msg.HTML} {
		if strings.Contains(body, "Phisher") {
			t.Fatalf("%s contains the name given at sign-up: %q", part, body)
		}
	}
	if strings.Contains(msg.Subject, code) {
		t.Fatalf("subject contains the code: %q", msg.Subject)
	}

	key := "otp:register:pending:" + reg.VerificationID
	raw, err := testRedis.Get(context.Background(), key).Bytes()
	if err != nil {
		t.Fatalf("GET %s: %v", key, err)
	}
	if bytes.Contains(raw, []byte("s3cretpass")) || bytes.Contains(raw, []byte(code)) {
		t.Fatalf("pending registration holds the password or the code: %s", raw)
	}
	if ttl := ttlOf(t, key); ttl <= 0 || ttl > testCfg.Registration.OTPTTL {
		t.Fatalf("pending registration TTL = %v, want within (0, %v]", ttl, testCfg.Registration.OTPTTL)
	}
}

func TestVerifyRegistrationCreatesUserAndLogsIn(t *testing.T) {
	resetRegistration(t)
	reg, code := startRegistration(t, "Harun", "Harun@Example.com", "s3cretpass")

	body, _ := json.Marshal(dto.VerifyRegistrationRequest{VerificationID: reg.VerificationID, Code: code})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register/verify", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "muni-test/1.0")
	req.RemoteAddr = "203.0.113.7:4321"
	rec := serve(testHandler, req)
	wantStatus(t, rec, http.StatusCreated)

	auth := data[dto.AuthResponse](t, rec)
	if auth.User.ID == "" || auth.User.Email != "harun@example.com" || auth.User.Name != "Harun" || auth.User.Role != "user" {
		t.Fatalf("user = %+v", auth.User)
	}
	if auth.AccessToken == "" || auth.TokenType != "Bearer" {
		t.Fatalf("token = %+v", auth)
	}
	if d := time.Until(auth.ExpiresAt); d <= 0 || d > testCfg.Session.TTL {
		t.Fatalf("expires_at = %v, want within (0, %v] from now", auth.ExpiresAt, testCfg.Session.TTL)
	}

	me := do(t, http.MethodGet, "/api/v1/users/me", nil, auth.AccessToken)
	wantStatus(t, me, http.StatusOK)
	if got := data[dto.UserResponse](t, me); got.ID != auth.User.ID {
		t.Fatalf("me = %+v, want id %s", got, auth.User.ID)
	}

	var hash, ua, ip string
	err := testPool.QueryRow(context.Background(),
		"SELECT password_hash FROM users WHERE id = $1", auth.User.ID).Scan(&hash)
	if err != nil {
		t.Fatalf("query user: %v", err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte("s3cretpass")); err != nil {
		t.Fatalf("stored hash does not match the password: %v", err)
	}
	err = testPool.QueryRow(context.Background(),
		"SELECT user_agent, host(ip_address) FROM sessions WHERE user_id = $1", auth.User.ID).Scan(&ua, &ip)
	if err != nil {
		t.Fatalf("query session: %v", err)
	}
	if ua != "muni-test/1.0" || ip != "203.0.113.7" {
		t.Fatalf("user_agent=%q ip=%q", ua, ip)
	}

	// Only the per-address send counter outlives the registration.
	if keys := redisKeys(t, "otp:register:*"); !slices.Equal(keys, []string{"otp:register:sends:harun@example.com"}) {
		t.Fatalf("registration keys left = %v", keys)
	}
	wantStatus(t, verify(t, reg.VerificationID, code), http.StatusNotFound)
	login(t, "harun@example.com", "s3cretpass")
}

func TestVerifyRegistrationWrongCode(t *testing.T) {
	resetRegistration(t)
	reg, code := startRegistration(t, "Harun", "harun@example.com", "s3cretpass")

	rec := verify(t, reg.VerificationID, otherCode(t, code))
	wantStatus(t, rec, http.StatusBadRequest)
	if msg := errorMessage(t, rec); msg != domain.ErrInvalidVerificationCode.Error() {
		t.Fatalf("message = %q", msg)
	}
	if n := countUsers(t); n != 0 {
		t.Fatalf("%d users after a wrong code, want 0", n)
	}

	verifyRegistration(t, reg.VerificationID, code)
}

func TestVerifyRegistrationDropsAfterMaxAttempts(t *testing.T) {
	resetRegistration(t)
	reg, code := startRegistration(t, "Harun", "harun@example.com", "s3cretpass")
	wrong := otherCode(t, code)

	for i := 1; i < testCfg.Registration.MaxAttempts; i++ {
		wantStatus(t, verify(t, reg.VerificationID, wrong), http.StatusBadRequest)
	}
	wantStatus(t, verify(t, reg.VerificationID, wrong), http.StatusTooManyRequests)

	// The right code is too late: the registration is gone.
	wantStatus(t, verify(t, reg.VerificationID, code), http.StatusNotFound)
	if n := countUsers(t); n != 0 {
		t.Fatalf("%d users, want 0", n)
	}
	if keys := redisKeys(t, "otp:register:*"); !slices.Equal(keys, []string{"otp:register:sends:harun@example.com"}) {
		t.Fatalf("registration keys left = %v", keys)
	}
}

func TestVerifyRegistrationUnknownOrExpired(t *testing.T) {
	resetRegistration(t)

	t.Run("never issued", func(t *testing.T) {
		wantStatus(t, verify(t, "q3Yt0b8Rk2VbWl1cXz9aJw", "123456"), http.StatusNotFound)
	})
	t.Run("expired", func(t *testing.T) {
		reg, code := startRegistration(t, "Harun", "harun@example.com", "s3cretpass")
		if err := testRedis.Del(context.Background(), "otp:register:pending:"+reg.VerificationID).Err(); err != nil {
			t.Fatalf("expire registration: %v", err)
		}
		wantStatus(t, verify(t, reg.VerificationID, code), http.StatusNotFound)
		if n := countUsers(t); n != 0 {
			t.Fatalf("%d users, want 0", n)
		}
	})
}

func TestVerifyRegistrationValidation(t *testing.T) {
	resetRegistration(t)
	reg, _ := startRegistration(t, "Harun", "harun@example.com", "s3cretpass")

	cases := map[string]dto.VerifyRegistrationRequest{
		"missing id":       {Code: "123456"},
		"id over 64 chars": {VerificationID: strings.Repeat("a", 65), Code: "123456"},
		"missing code":     {VerificationID: reg.VerificationID},
		"short code":       {VerificationID: reg.VerificationID, Code: "12345"},
		"long code":        {VerificationID: reg.VerificationID, Code: "1234567"},
		"letters":          {VerificationID: reg.VerificationID, Code: "12345a"},
		"signed":           {VerificationID: reg.VerificationID, Code: "+12345"},
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			wantStatus(t, do(t, http.MethodPost, "/api/v1/auth/register/verify", body, ""), http.StatusBadRequest)
		})
	}

	// Malformed requests are not attempts.
	if n, err := testRedis.Exists(context.Background(), "otp:register:attempts:"+reg.VerificationID).Result(); err != nil || n != 0 {
		t.Fatalf("attempts key exists = %d (err %v), want 0", n, err)
	}
}

func TestRegisterEmailTakenSendsNoMail(t *testing.T) {
	resetRegistration(t)
	register(t, "Harun", "harun@example.com", "s3cretpass")
	resetMail(t)

	rec := do(t, http.MethodPost, "/api/v1/auth/register",
		dto.RegisterRequest{Name: "Other", Email: "HARUN@example.com", Password: "anotherpass"}, "")
	wantStatus(t, rec, http.StatusConflict)
	if n := len(inbox(t)); n != 0 {
		t.Fatalf("inbox has %d messages, want 0", n)
	}
	if keys := redisKeys(t, "otp:register:pending:*"); len(keys) != 0 {
		t.Fatalf("pending registrations = %v, want none", keys)
	}
}

// Whoever registers an address first does not hold it: the registration that
// is verified first wins, and the other one ends.
func TestFirstVerifiedRegistrationWins(t *testing.T) {
	resetRegistration(t)
	first, firstCode := startRegistration(t, "Squatter", "harun@example.com", "squatterpass")
	second, secondCode := startRegistration(t, "Harun", "harun@example.com", "s3cretpass")
	if first.VerificationID == second.VerificationID || firstCode == "" || secondCode == "" {
		t.Fatalf("registrations share an id: %+v %+v", first, second)
	}

	verifyRegistration(t, second.VerificationID, secondCode)
	wantStatus(t, verify(t, first.VerificationID, firstCode), http.StatusConflict)
	wantStatus(t, verify(t, first.VerificationID, firstCode), http.StatusNotFound)

	login(t, "harun@example.com", "s3cretpass")
	wantStatus(t, do(t, http.MethodPost, "/api/v1/auth/login",
		dto.LoginRequest{Email: "harun@example.com", Password: "squatterpass"}, ""), http.StatusUnauthorized)
}

func TestRegisterMailOutage(t *testing.T) {
	resetRegistration(t)
	h := newTestHandler(t, func(c *config.Config) {
		c.SMTP.Host = "127.0.0.1"
		c.SMTP.Port = closedPort(t)
	})

	logs := captureLogs(t)
	rec := doWith(t, h, http.MethodPost, "/api/v1/auth/register",
		dto.RegisterRequest{Name: "Harun", Email: "harun@example.com", Password: "s3cretpass"}, "")
	wantStatus(t, rec, http.StatusServiceUnavailable)
	if msg := errorMessage(t, rec); msg != domain.ErrEmailUnavailable.Error() {
		t.Fatalf("message = %q, want only the sentinel", msg)
	}
	if errText, _ := findLog(t, logs, "request")["err"].(string); !strings.Contains(errText, "send email") {
		t.Fatalf("request log err = %q, want the SMTP failure", errText)
	}

	// Nobody has the code, so nothing of the registration may remain.
	for _, pattern := range []string{"otp:register:pending:*", "otp:register:cooldown:*"} {
		if keys := redisKeys(t, pattern); len(keys) != 0 {
			t.Fatalf("keys left after a failed mail: %v", keys)
		}
	}
}

func TestVerificationEmailsPerAddressAreCapped(t *testing.T) {
	resetRegistration(t)
	h := newTestHandler(t, func(c *config.Config) { c.Registration.MaxSends = 2 })
	start := func(email string) *httptest.ResponseRecorder {
		return doWith(t, h, http.MethodPost, "/api/v1/auth/register",
			dto.RegisterRequest{Name: "Harun", Email: email, Password: "s3cretpass"}, "")
	}

	wantStatus(t, start("harun@example.com"), http.StatusAccepted)
	wantStatus(t, start("HARUN@example.com"), http.StatusAccepted)
	wantStatus(t, start("harun@example.com"), http.StatusTooManyRequests)
	if n := len(inbox(t)); n != 2 {
		t.Fatalf("inbox has %d messages, want 2", n)
	}

	// The cap belongs to the address, not to the client.
	wantStatus(t, start("other@example.com"), http.StatusAccepted)
}

func TestInvalidRegistrationOptionsStopBoot(t *testing.T) {
	cases := map[string]func(*config.RegistrationConfig){
		"zero otp ttl":              func(r *config.RegistrationConfig) { r.OTPTTL = 0 },
		"zero max attempts":         func(r *config.RegistrationConfig) { r.MaxAttempts = 0 },
		"zero resend cooldown":      func(r *config.RegistrationConfig) { r.ResendCooldown = 0 },
		"cooldown as long as a ttl": func(r *config.RegistrationConfig) { r.ResendCooldown = r.OTPTTL },
		"zero max sends":            func(r *config.RegistrationConfig) { r.MaxSends = 0 },
		"zero send window":          func(r *config.RegistrationConfig) { r.SendWindow = 0 },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := *testCfg
			change(&cfg.Registration)
			_, cleanup, err := di.InitializeApp(&cfg)
			if err == nil {
				cleanup()
				t.Fatal("InitializeApp accepted invalid registration options")
			}
			if !strings.Contains(err.Error(), "registration otp") {
				t.Fatalf("error = %q, want it to name the registration setting", err)
			}
		})
	}
}

func resend(t *testing.T, h http.Handler, verificationID string) *httptest.ResponseRecorder {
	t.Helper()
	return doWith(t, h, http.MethodPost, "/api/v1/auth/register/resend",
		dto.ResendRegistrationRequest{VerificationID: verificationID}, "")
}

// endCooldown stands in for waiting out the resend cooldown of a registration.
func endCooldown(t *testing.T, verificationID string) {
	t.Helper()
	if err := testRedis.Del(context.Background(), "otp:register:cooldown:"+verificationID).Err(); err != nil {
		t.Fatalf("end cooldown: %v", err)
	}
}

func TestResendRegistrationCode(t *testing.T) {
	resetRegistration(t)
	reg, oldCode := startRegistration(t, "Harun", "harun@example.com", "s3cretpass")

	rec := resend(t, testHandler, reg.VerificationID)
	wantStatus(t, rec, http.StatusTooManyRequests)
	if msg := errorMessage(t, rec); msg != domain.ErrResendTooSoon.Error() {
		t.Fatalf("message = %q", msg)
	}
	if n := len(inbox(t)); n != 1 {
		t.Fatalf("inbox has %d messages, want 1", n)
	}

	// Use up all but one attempt on the old code; the new code starts over.
	wrong := otherCode(t, oldCode)
	for i := 1; i < testCfg.Registration.MaxAttempts; i++ {
		wantStatus(t, verify(t, reg.VerificationID, wrong), http.StatusBadRequest)
	}

	endCooldown(t, reg.VerificationID)
	rec = resend(t, testHandler, reg.VerificationID)
	wantStatus(t, rec, http.StatusOK)
	again := data[dto.VerificationResponse](t, rec)
	if again.VerificationID != reg.VerificationID || again.Email != "harun@example.com" {
		t.Fatalf("resend = %+v, want the same registration", again)
	}
	if !again.ExpiresAt.After(reg.ExpiresAt) {
		t.Fatalf("expires_at = %v, want it after the first code's %v", again.ExpiresAt, reg.ExpiresAt)
	}
	if n := len(inbox(t)); n != 2 {
		t.Fatalf("inbox has %d messages, want 2", n)
	}
	newCode := mailedCode(t, "harun@example.com")
	if newCode != oldCode {
		wantStatus(t, verify(t, reg.VerificationID, oldCode), http.StatusBadRequest)
	}
	if wrong != newCode {
		wantStatus(t, verify(t, reg.VerificationID, wrong), http.StatusBadRequest)
	}
	verifyRegistration(t, reg.VerificationID, newCode)
}

func TestResendRegistrationCodeUnknownOrInvalid(t *testing.T) {
	resetRegistration(t)

	wantStatus(t, resend(t, testHandler, "q3Yt0b8Rk2VbWl1cXz9aJw"), http.StatusNotFound)
	wantStatus(t, resend(t, testHandler, ""), http.StatusBadRequest)
	wantStatus(t, resend(t, testHandler, strings.Repeat("a", 65)), http.StatusBadRequest)
	if n := len(inbox(t)); n != 0 {
		t.Fatalf("inbox has %d messages, want 0", n)
	}

	// A used registration cannot be resent.
	reg, code := startRegistration(t, "Harun", "harun@example.com", "s3cretpass")
	verifyRegistration(t, reg.VerificationID, code)
	endCooldown(t, reg.VerificationID)
	wantStatus(t, resend(t, testHandler, reg.VerificationID), http.StatusNotFound)
}

func TestResendCountsTowardTheAddressCap(t *testing.T) {
	resetRegistration(t)
	h := newTestHandler(t, func(c *config.Config) { c.Registration.MaxSends = 2 })

	rec := doWith(t, h, http.MethodPost, "/api/v1/auth/register",
		dto.RegisterRequest{Name: "Harun", Email: "harun@example.com", Password: "s3cretpass"}, "")
	wantStatus(t, rec, http.StatusAccepted)
	reg := data[dto.VerificationResponse](t, rec)

	endCooldown(t, reg.VerificationID)
	wantStatus(t, resend(t, h, reg.VerificationID), http.StatusOK)
	endCooldown(t, reg.VerificationID)
	rec = resend(t, h, reg.VerificationID)
	wantStatus(t, rec, http.StatusTooManyRequests)
	if msg := errorMessage(t, rec); msg != domain.ErrTooManyVerificationEmails.Error() {
		t.Fatalf("message = %q", msg)
	}
	if n := len(inbox(t)); n != 2 {
		t.Fatalf("inbox has %d messages, want 2", n)
	}
}

func TestResendMailOutage(t *testing.T) {
	resetRegistration(t)
	reg, _ := startRegistration(t, "Harun", "harun@example.com", "s3cretpass")
	down := newTestHandler(t, func(c *config.Config) {
		c.SMTP.Host = "127.0.0.1"
		c.SMTP.Port = closedPort(t)
	})

	endCooldown(t, reg.VerificationID)
	rec := resend(t, down, reg.VerificationID)
	wantStatus(t, rec, http.StatusServiceUnavailable)
	if msg := errorMessage(t, rec); msg != domain.ErrEmailUnavailable.Error() {
		t.Fatalf("message = %q", msg)
	}

	// No code went out, so the user can ask again at once, and that code works.
	wantStatus(t, resend(t, testHandler, reg.VerificationID), http.StatusOK)
	verifyRegistration(t, reg.VerificationID, mailedCode(t, "harun@example.com"))
}
