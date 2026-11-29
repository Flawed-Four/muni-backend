package response

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Flawed-Four/muni-backend/internal/domain"
)

type Success struct {
	Data any `json:"data"`
}

type ErrorBody struct {
	Message string `json:"message"`
}

type Error struct {
	Error ErrorBody `json:"error"`
}

func OK(c *gin.Context, status int, data any) {
	c.JSON(status, Success{Data: data})
}

func Abort(c *gin.Context, status int, message string) {
	c.AbortWithStatusJSON(status, Error{Error: ErrorBody{Message: message}})
}

// Fail maps a domain error to an HTTP status. Unknown errors become a 500
// without leaking internals; the error itself is attached to the context
// so middleware.RequestLogger writes it in the request's log line.
func Fail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, domain.ErrPasswordTooLong), errors.Is(err, domain.ErrInvalidVerificationCode):
		Abort(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, domain.ErrUnsupportedAudio):
		// The wrapped detail names the adapter; the client only needs the sentinel.
		Abort(c, http.StatusUnsupportedMediaType, domain.ErrUnsupportedAudio.Error())
	case errors.Is(err, domain.ErrNotFound), errors.Is(err, domain.ErrConversationNotFound),
		errors.Is(err, domain.ErrVerificationNotFound):
		Abort(c, http.StatusNotFound, err.Error())
	case errors.Is(err, domain.ErrEmailTaken), errors.Is(err, domain.ErrDuplicateTag), errors.Is(err, domain.ErrConversationBusy):
		Abort(c, http.StatusConflict, err.Error())
	case errors.Is(err, domain.ErrInvalidCredentials), errors.Is(err, domain.ErrInvalidToken):
		Abort(c, http.StatusUnauthorized, err.Error())
	case errors.Is(err, domain.ErrForbidden):
		Abort(c, http.StatusForbidden, err.Error())
	case errors.Is(err, domain.ErrRateLimited), errors.Is(err, domain.ErrTooManyAttempts),
		errors.Is(err, domain.ErrResendTooSoon), errors.Is(err, domain.ErrTooManyVerificationEmails):
		Abort(c, http.StatusTooManyRequests, err.Error())
	case errors.Is(err, domain.ErrEmbeddingUnavailable):
		// The provider's error goes to the log only.
		_ = c.Error(err)
		Abort(c, http.StatusServiceUnavailable, domain.ErrEmbeddingUnavailable.Error())
	case errors.Is(err, domain.ErrLanguageModelUnavailable):
		_ = c.Error(err)
		Abort(c, http.StatusServiceUnavailable, domain.ErrLanguageModelUnavailable.Error())
	case errors.Is(err, domain.ErrEmailUnavailable):
		_ = c.Error(err)
		Abort(c, http.StatusServiceUnavailable, domain.ErrEmailUnavailable.Error())
	default:
		_ = c.Error(err)
		Abort(c, http.StatusInternalServerError, "internal server error")
	}
}
