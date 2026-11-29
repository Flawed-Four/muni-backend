package dto

import (
	"time"

	"github.com/Flawed-Four/muni-backend/internal/domain"
)

type RegisterRequest struct {
	Name     string `json:"name" binding:"required,min=1,max=100" example:"Harun"`
	Email    string `json:"email" binding:"required,email,max=254" example:"harun@example.com"`
	Password string `json:"password" binding:"required,min=8,max=72" example:"s3cretpass"`
}

// VerificationResponse is a sign-up waiting for the code mailed to Email. The
// client keeps VerificationID; the code is only in the mail.
type VerificationResponse struct {
	VerificationID    string    `json:"verification_id" example:"q3Yt0b8Rk2VbWl1cXz9aJw"`
	Email             string    `json:"email" example:"harun@example.com"`
	ExpiresAt         time.Time `json:"expires_at"`
	ResendAvailableAt time.Time `json:"resend_available_at"`
}

type VerifyRegistrationRequest struct {
	VerificationID string `json:"verification_id" binding:"required,max=64" example:"q3Yt0b8Rk2VbWl1cXz9aJw"`
	Code           string `json:"code" binding:"required,len=6,number" example:"123456"`
}

type ResendRegistrationRequest struct {
	VerificationID string `json:"verification_id" binding:"required,max=64" example:"q3Yt0b8Rk2VbWl1cXz9aJw"`
}

// AuthResponse is a user and the session it is logged in with.
type AuthResponse struct {
	User        UserResponse `json:"user"`
	AccessToken string       `json:"access_token"`
	TokenType   string       `json:"token_type" example:"Bearer"`
	ExpiresAt   time.Time    `json:"expires_at"`
}

type LoginRequest struct {
	Email    string `json:"email" binding:"required,email" example:"harun@example.com"`
	Password string `json:"password" binding:"required" example:"s3cretpass"`
}

type TokenResponse struct {
	AccessToken string    `json:"access_token"`
	TokenType   string    `json:"token_type" example:"Bearer"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type UserResponse struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Role      string    `json:"role" example:"user"`
	CreatedAt time.Time `json:"created_at"`
}

func NewUserResponse(u *domain.User) UserResponse {
	return UserResponse{ID: u.ID, Name: u.Name, Email: u.Email, Role: string(u.Role), CreatedAt: u.CreatedAt}
}

// Envelope types below exist only so swag can document the response shape.

type UserEnvelope struct {
	Data UserResponse `json:"data"`
}

type TokenEnvelope struct {
	Data TokenResponse `json:"data"`
}

type VerificationEnvelope struct {
	Data VerificationResponse `json:"data"`
}

type AuthEnvelope struct {
	Data AuthResponse `json:"data"`
}

type HealthResponse struct {
	Status string `json:"status" example:"ok"`
}
