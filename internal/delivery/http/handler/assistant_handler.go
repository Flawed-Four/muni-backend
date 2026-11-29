package handler

import (
	"errors"
	"fmt"
	"io"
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

// MaxAudioBytes caps the audio file of a spoken command (ASSISTANT_MAX_AUDIO_BYTES).
type MaxAudioBytes int64

// multipartSlack is room for the form's other fields and boundaries around
// the audio file.
const multipartSlack = 64 << 10

type AssistantHandler struct {
	assistant *usecase.AssistantUsecase
	maxAudio  int64
}

func NewAssistantHandler(assistant *usecase.AssistantUsecase, maxAudio MaxAudioBytes) (*AssistantHandler, error) {
	if maxAudio <= 0 {
		return nil, fmt.Errorf("assistant max audio bytes must be positive, got %d", maxAudio)
	}
	return &AssistantHandler{assistant: assistant, maxAudio: int64(maxAudio)}, nil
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
	h.run(c, domain.AssistantCommand{ConversationID: req.ConversationID, Text: text}, req.Timezone)
}

// CommandAudio godoc
//
//	@Summary		Carry out a spoken command about notes
//	@Description	Like POST /assistant/commands, with the command recorded as audio (at most ASSISTANT_MAX_AUDIO_BYTES; wav, mp3, aiff, aac, ogg, flac, m4a, opus or webm, named by the file part's Content-Type). The response adds "heard", what the assistant understood, so the app can show it.
//	@Tags			assistant
//	@Accept			mpfd
//	@Produce		json
//	@Security		BearerAuth
//	@Param			audio			formData	file	true	"The spoken command"
//	@Param			conversation_id	formData	string	false	"Continues an earlier conversation"
//	@Param			timezone		formData	string	false	"IANA time zone, e.g. Asia/Jakarta; empty means UTC"
//	@Success		200				{object}	dto.AssistantEnvelope
//	@Failure		400				{object}	response.Error
//	@Failure		401				{object}	response.Error
//	@Failure		404				{object}	response.Error	"Unknown, expired or another user's conversation"
//	@Failure		409				{object}	response.Error	"Another command of the conversation is still running"
//	@Failure		413				{object}	response.Error	"Audio larger than ASSISTANT_MAX_AUDIO_BYTES"
//	@Failure		415				{object}	response.Error	"Missing or unsupported audio type"
//	@Failure		429				{object}	response.Error	"More than ASSISTANT_RATE_LIMIT commands in ASSISTANT_RATE_WINDOW"
//	@Failure		503				{object}	response.Error	"Gemini unavailable. Changes the command made before the failure stay saved."
//	@Router			/assistant/commands/audio [post]
func (h *AssistantHandler) CommandAudio(c *gin.Context) {
	tooLarge := fmt.Sprintf("audio must be at most %d bytes", h.maxAudio)
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, h.maxAudio+multipartSlack)
	// Everything stays in memory: the body is bounded, and hosts such as
	// Vercel have little disk.
	if err := c.Request.ParseMultipartForm(h.maxAudio + multipartSlack); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			response.Abort(c, http.StatusRequestEntityTooLarge, tooLarge)
			return
		}
		response.Abort(c, http.StatusBadRequest, "body must be multipart/form-data with an audio file")
		return
	}
	file, header, err := c.Request.FormFile("audio")
	if err != nil {
		response.Abort(c, http.StatusBadRequest, "audio is required")
		return
	}
	defer file.Close()
	if header.Size > h.maxAudio {
		response.Abort(c, http.StatusRequestEntityTooLarge, tooLarge)
		return
	}
	data, err := io.ReadAll(file)
	if err != nil {
		response.Fail(c, fmt.Errorf("read audio: %w", err))
		return
	}
	if len(data) == 0 {
		response.Abort(c, http.StatusBadRequest, "audio must not be empty")
		return
	}
	conversationID := c.Request.FormValue("conversation_id")
	if len(conversationID) > 64 {
		response.Abort(c, http.StatusBadRequest, "conversation_id must be at most 64 characters")
		return
	}

	// The adapter checks the type and answers 415 for one it does not accept.
	audio := &domain.LLMAudio{Data: data, MIMEType: header.Header.Get("Content-Type")}
	h.run(c, domain.AssistantCommand{ConversationID: conversationID, Audio: audio}, c.Request.FormValue("timezone"))
}

// run carries out a command of either kind for the caller.
func (h *AssistantHandler) run(c *gin.Context, cmd domain.AssistantCommand, tz string) {
	loc, err := timezone(tz)
	if err != nil {
		response.Abort(c, http.StatusBadRequest, err.Error())
		return
	}
	cmd.UserID = middleware.UserID(c)
	cmd.ConversationID = strings.TrimSpace(cmd.ConversationID)
	cmd.Location = loc

	result, err := h.assistant.Run(c.Request.Context(), cmd)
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
