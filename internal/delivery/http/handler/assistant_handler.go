package handler

import (
	"errors"
	"net/http"
	"strings"
	"time"
	// Hosts such as Vercel may have no zoneinfo, which time.LoadLocation needs.
	_ "time/tzdata"

	"github.com/gin-gonic/gin"

	"github.com/Flawed-Four/muni-backend/internal/delivery/http/dto"
	"github.com/Flawed-Four/muni-backend/internal/delivery/http/middleware"
	"github.com/Flawed-Four/muni-backend/internal/delivery/http/response"
	"github.com/Flawed-Four/muni-backend/internal/domain"
	"github.com/Flawed-Four/muni-backend/internal/usecase"
)

type AssistantHandler struct {
	assistant *usecase.AssistantUsecase
}

func NewAssistantHandler(assistant *usecase.AssistantUsecase) *AssistantHandler {
	return &AssistantHandler{assistant: assistant}
}

// Command godoc
//
//	@Summary		Carry out a command about notes
//	@Description	The assistant reads the command in natural language, finds the caller's notes it is about, creates notes and adds tags when asked, and answers in the command's language. The changes in "actions" are already saved. Changes to and deletions of existing notes and removals of tags are only returned in "proposals": the app asks the user to confirm each and then calls PUT or DELETE /notes/{id} or DELETE /tags/{id}. At most ASSISTANT_MAX_WRITES actions and proposals per command. Send the returned conversation_id with the next command to continue the conversation; one command per conversation runs at a time. Each command takes several Gemini calls, so it can take a few seconds.
//	@Tags			assistant
//	@Accept			json
//	@Produce		json
//	@Security		BearerAuth
//	@Param			body	body		dto.AssistantCommandRequest	true	"Command"
//	@Success		200		{object}	dto.AssistantEnvelope
//	@Failure		400		{object}	response.Error
//	@Failure		401		{object}	response.Error
//	@Failure		404		{object}	response.Error	"Unknown, expired or another user's conversation"
//	@Failure		409		{object}	response.Error	"Another command of the conversation is still running"
//	@Failure		429		{object}	response.Error	"More than ASSISTANT_RATE_LIMIT commands in ASSISTANT_RATE_WINDOW"
//	@Failure		503		{object}	response.Error	"Gemini unavailable. Changes the command made before the failure stay saved."
//	@Router			/assistant/commands [post]
func (h *AssistantHandler) Command(c *gin.Context) {
	var req dto.AssistantCommandRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Abort(c, http.StatusBadRequest, err.Error())
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		response.Abort(c, http.StatusBadRequest, "text must not be blank")
		return
	}
	loc, err := timezone(req.Timezone)
	if err != nil {
		response.Abort(c, http.StatusBadRequest, err.Error())
		return
	}

	result, err := h.assistant.Run(c.Request.Context(), domain.AssistantCommand{
		UserID:         middleware.UserID(c),
		ConversationID: strings.TrimSpace(req.ConversationID),
		Text:           text,
		Location:       loc,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, http.StatusOK, dto.NewAssistantResponse(result))
}

var errInvalidTimezone = errors.New("timezone must be an IANA time zone such as Asia/Jakarta")

// timezone loads an IANA time zone; "" means UTC. "Local" is refused because
// it would be the server's zone.
func timezone(name string) (*time.Location, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return time.UTC, nil
	}
	if name == "Local" {
		return nil, errInvalidTimezone
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, errInvalidTimezone
	}
	return loc, nil
}
