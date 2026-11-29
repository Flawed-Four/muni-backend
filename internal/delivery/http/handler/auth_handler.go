package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Flawed-Four/muni-backend/internal/delivery/http/dto"
	"github.com/Flawed-Four/muni-backend/internal/delivery/http/middleware"
	"github.com/Flawed-Four/muni-backend/internal/delivery/http/response"
	"github.com/Flawed-Four/muni-backend/internal/usecase"
)

type AuthHandler struct {
	auth *usecase.AuthUsecase
}

func NewAuthHandler(auth *usecase.AuthUsecase) *AuthHandler {
	return &AuthHandler{auth: auth}
}

// Register godoc
//
//	@Summary		Start a sign-up and email a verification code
//	@Description	No user exists yet: the account is created by /auth/register/verify with the returned verification_id and the 6-digit code from the email. The registration expires at expires_at.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			body	body		dto.RegisterRequest	true	"Registration payload"
//	@Success		202		{object}	dto.VerificationEnvelope
//	@Failure		400		{object}	response.Error
//	@Failure		409		{object}	response.Error	"Email already registered"
//	@Failure		429		{object}	response.Error	"Too many verification emails to this address"
//	@Failure		503		{object}	response.Error	"The email could not be sent"
//	@Router			/auth/register [post]
func (h *AuthHandler) Register(c *gin.Context) {
	var req dto.RegisterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Abort(c, http.StatusBadRequest, err.Error())
		return
	}

	reg, err := h.auth.Register(c.Request.Context(), req.Name, req.Email, req.Password)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, http.StatusAccepted, newVerificationResponse(reg))
}

// VerifyRegistration godoc
//
//	@Summary		Verify a sign-up code, create the user and log in
//	@Description	The REGISTER_OTP_MAX_ATTEMPTS-th wrong code (5 by default) drops the registration with 429; register again then.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			body	body		dto.VerifyRegistrationRequest	true	"Verification payload"
//	@Success		201		{object}	dto.AuthEnvelope
//	@Failure		400		{object}	response.Error	"Invalid payload or wrong code"
//	@Failure		404		{object}	response.Error	"Unknown, expired or used verification_id"
//	@Failure		409		{object}	response.Error	"The email was verified by another registration"
//	@Failure		429		{object}	response.Error	"Too many wrong codes"
//	@Router			/auth/register/verify [post]
func (h *AuthHandler) VerifyRegistration(c *gin.Context) {
	var req dto.VerifyRegistrationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Abort(c, http.StatusBadRequest, err.Error())
		return
	}

	verified, err := h.auth.VerifyRegistration(c.Request.Context(), req.VerificationID, req.Code, usecase.ClientInfo{
		UserAgent: c.Request.UserAgent(),
		IP:        c.ClientIP(),
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, http.StatusCreated, dto.AuthResponse{
		User:        dto.NewUserResponse(verified.User),
		AccessToken: verified.Session.Token,
		TokenType:   "Bearer",
		ExpiresAt:   verified.Session.ExpiresAt,
	})
}

// ResendRegistrationCode godoc
//
//	@Summary		Email a new verification code
//	@Description	The earlier code stops working and the attempts start over. Wait until resend_available_at between codes.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			body	body		dto.ResendRegistrationRequest	true	"Resend payload"
//	@Success		200		{object}	dto.VerificationEnvelope
//	@Failure		400		{object}	response.Error
//	@Failure		404		{object}	response.Error	"Unknown, expired or used verification_id"
//	@Failure		429		{object}	response.Error	"Too soon after the last code, or too many verification emails to this address"
//	@Failure		503		{object}	response.Error	"The email could not be sent"
//	@Router			/auth/register/resend [post]
func (h *AuthHandler) ResendRegistrationCode(c *gin.Context) {
	var req dto.ResendRegistrationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Abort(c, http.StatusBadRequest, err.Error())
		return
	}

	reg, err := h.auth.ResendRegistrationCode(c.Request.Context(), req.VerificationID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, http.StatusOK, newVerificationResponse(reg))
}

func newVerificationResponse(reg *usecase.Registration) dto.VerificationResponse {
	return dto.VerificationResponse{
		VerificationID:    reg.ID,
		Email:             reg.Email,
		ExpiresAt:         reg.ExpiresAt,
		ResendAvailableAt: reg.ResendAvailableAt,
	}
}

// Login godoc
//
//	@Summary	Log in and obtain a session token
//	@Tags		auth
//	@Accept		json
//	@Produce	json
//	@Param		body	body		dto.LoginRequest	true	"Login payload"
//	@Success	200		{object}	dto.TokenEnvelope
//	@Failure	400		{object}	response.Error
//	@Failure	401		{object}	response.Error
//	@Router		/auth/login [post]
func (h *AuthHandler) Login(c *gin.Context) {
	var req dto.LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Abort(c, http.StatusBadRequest, err.Error())
		return
	}

	session, err := h.auth.Login(c.Request.Context(), req.Email, req.Password, usecase.ClientInfo{
		UserAgent: c.Request.UserAgent(),
		IP:        c.ClientIP(),
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, http.StatusOK, dto.TokenResponse{
		AccessToken: session.Token,
		TokenType:   "Bearer",
		ExpiresAt:   session.ExpiresAt,
	})
}

// Logout godoc
//
//	@Summary	Revoke the current session
//	@Tags		auth
//	@Security	BearerAuth
//	@Success	204
//	@Failure	401	{object}	response.Error
//	@Router		/auth/logout [post]
func (h *AuthHandler) Logout(c *gin.Context) {
	if err := h.auth.Logout(c.Request.Context(), middleware.Token(c)); err != nil {
		response.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// LogoutAll godoc
//
//	@Summary	Revoke all sessions of the authenticated user
//	@Tags		auth
//	@Security	BearerAuth
//	@Success	204
//	@Failure	401	{object}	response.Error
//	@Router		/auth/logout-all [post]
func (h *AuthHandler) LogoutAll(c *gin.Context) {
	if err := h.auth.LogoutAll(c.Request.Context(), middleware.UserID(c)); err != nil {
		response.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
