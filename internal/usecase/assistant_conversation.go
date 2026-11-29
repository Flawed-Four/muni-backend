package usecase

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/Flawed-Four/muni-backend/internal/domain"
)

// maxConversationIDLen bounds a conversation id from a client; ours have 22
// characters.
const maxConversationIDLen = 64

// conversationState is what the store keeps of a conversation: whose it is,
// and the last interaction, which the language model continues from.
type conversationState struct {
	UserID        string `json:"user_id"`
	InteractionID string `json:"interaction_id"`
}

func conversationKey(id string) string  { return "assistant:conv:" + id }
func conversationLock(id string) string { return "assistant:lock:" + id }

func newConversationID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("conversation id: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// openConversation locks the user's conversation id and returns the
// interaction it continues from. The lock comes first, so two commands cannot
// both continue from the same interaction. The caller calls release when it
// is done, also when this fails.
func (u *AssistantUsecase) openConversation(ctx context.Context, userID, id string) (previousID string, release func(), err error) {
	release = func() {}
	if len(id) > maxConversationIDLen {
		return "", release, domain.ErrConversationNotFound
	}
	locked, err := u.kv.SetNX(ctx, conversationLock(id), []byte(userID), u.opts.Timeout+lockSlack)
	if err != nil {
		return "", release, err
	}
	if !locked {
		return "", release, domain.ErrConversationBusy
	}
	release = func() {
		// The command's context may be done; the lock still has to go.
		if err := u.kv.Delete(context.WithoutCancel(ctx), conversationLock(id)); err != nil {
			// Deliberately swallowed: the lock expires on its own.
			slog.WarnContext(ctx, "release assistant conversation lock", slog.String("err", err.Error()))
		}
	}

	raw, err := u.kv.Get(ctx, conversationKey(id))
	if errors.Is(err, domain.ErrNotFound) {
		return "", release, domain.ErrConversationNotFound
	}
	if err != nil {
		return "", release, err
	}
	var state conversationState
	if err := json.Unmarshal(raw, &state); err != nil {
		return "", release, fmt.Errorf("decode assistant conversation: %w", err)
	}
	// Another user's conversation looks the same as an unknown one.
	if state.UserID != userID {
		return "", release, domain.ErrConversationNotFound
	}
	return state.InteractionID, release, nil
}

// saveConversation stores the interaction the next command continues from and
// reports whether it did. A failure is swallowed: the command's changes are
// already made, and failing it would make the user repeat them.
func (u *AssistantUsecase) saveConversation(ctx context.Context, userID, id, interactionID string) bool {
	raw, err := json.Marshal(conversationState{UserID: userID, InteractionID: interactionID})
	if err == nil {
		err = u.kv.Set(context.WithoutCancel(ctx), conversationKey(id), raw, u.opts.ConversationTTL)
	}
	if err != nil {
		slog.WarnContext(ctx, "save assistant conversation", slog.String("err", err.Error()))
		return false
	}
	return true
}
