package dm

import (
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/messaging"
	"github.com/Luzin7/vozzera-backend/internal/shared/profile"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

type PeerResponse struct {
	UserID      uuid.UUID `json:"user_id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	AvatarURL   string    `json:"avatar_url"`
}

type LastMessageResponse struct {
	ID        uuid.UUID `json:"id"`
	UserID    uuid.UUID `json:"user_id"`
	Content   string    `json:"content"`
	CreatedAt string    `json:"created_at"`
}

type ConversationResponse struct {
	ID            uuid.UUID            `json:"id"`
	Peer          PeerResponse         `json:"peer"`
	LastMessage   *LastMessageResponse `json:"last_message"`
	LastMessageAt *string              `json:"last_message_at"`
	CreatedAt     string               `json:"created_at"`
}

func presentConversation(id uuid.UUID, lastMsgAt pgtype.Timestamptz, createdAt time.Time, peer PeerResponse, hasLast bool, lmID, lmUserID uuid.UUID, lmContent string, lmCreatedAt time.Time) ConversationResponse {
	resp := ConversationResponse{
		ID:        id,
		Peer:      peer,
		CreatedAt: createdAt.Format(time.RFC3339),
	}
	if lastMsgAt.Valid {
		ts := lastMsgAt.Time.Format(time.RFC3339)
		resp.LastMessageAt = &ts
	}
	if hasLast {
		resp.LastMessage = &LastMessageResponse{
			ID:        lmID,
			UserID:    lmUserID,
			Content:   lmContent,
			CreatedAt: lmCreatedAt.Format(time.RFC3339),
		}
	}
	return resp
}

func ConversationPresenter(row GetConversationSummaryForUserRow) ConversationResponse {
	peer := PeerResponse{
		UserID:      row.PeerUserID,
		Username:    row.PeerUsername,
		DisplayName: row.PeerDisplayName,
		AvatarURL:   profile.AvatarURL(row.PeerUserID, row.PeerAvatarKey, row.PeerAvatarVersion),
	}
	return presentConversation(row.ID, row.LastMessageAt, row.CreatedAt, peer, row.HasLastMessage, row.LastMessageID, row.LastMessageUserID, row.LastMessageContent, row.LastMessageCreatedAt)
}

func ConversationsPresenter(rows []ListConversationsForUserRow) []ConversationResponse {
	result := make([]ConversationResponse, 0, len(rows))
	for _, row := range rows {
		peer := PeerResponse{
			UserID:      row.PeerUserID,
			Username:    row.PeerUsername,
			DisplayName: row.PeerDisplayName,
			AvatarURL:   profile.AvatarURL(row.PeerUserID, row.PeerAvatarKey, row.PeerAvatarVersion),
		}
		result = append(result, presentConversation(row.ID, row.LastMessageAt, row.CreatedAt, peer, row.HasLastMessage, row.LastMessageID, row.LastMessageUserID, row.LastMessageContent, row.LastMessageCreatedAt))
	}
	return result
}

type ReactionResponse struct {
	Emoji   string      `json:"emoji"`
	Count   int32       `json:"count"`
	UserIDs []uuid.UUID `json:"user_ids"`
}

func ReactionPresenter(r ReactionSummary) ReactionResponse {
	ids := r.UserIDs
	if ids == nil {
		ids = []uuid.UUID{}
	}
	return ReactionResponse{Emoji: r.Emoji, Count: r.Count, UserIDs: ids}
}

func ReactionsPresenter(list []ReactionSummary) []ReactionResponse {
	result := make([]ReactionResponse, 0, len(list))
	for _, r := range list {
		result = append(result, ReactionPresenter(r))
	}
	return result
}

type MessageResponse struct {
	ID          uuid.UUID                     `json:"id"`
	Content     string                        `json:"content"`
	CreatedAt   string                        `json:"created_at"`
	UserID      uuid.UUID                     `json:"user_id"`
	Username    string                        `json:"username"`
	DisplayName string                        `json:"display_name"`
	AvatarURL   string                        `json:"avatar_url"`
	ReplyTo     *ReplyToPayload               `json:"reply_to"`
	Reactions   []ReactionResponse            `json:"reactions"`
	Attachments []messaging.AttachmentPayload `json:"attachments"`
}

func MessagesPresenter(messages []GetDMMessagesRow, reactions map[uuid.UUID][]ReactionSummary, attachments map[uuid.UUID][]messaging.AttachmentPayload) []MessageResponse {
	result := make([]MessageResponse, 0, len(messages))
	for _, m := range messages {
		atts := attachments[m.ID]
		if atts == nil {
			atts = []messaging.AttachmentPayload{}
		}
		var reply *ReplyToPayload
		if m.ReplyToID.Valid {
			reply = &ReplyToPayload{ID: m.ReplyToID.Bytes, Username: m.ReplyToUsername.String, Content: m.ReplyToContent.String}
		}
		result = append(result, MessageResponse{
			ID:          m.ID,
			Content:     m.Content,
			CreatedAt:   m.CreatedAt.Format(time.RFC3339),
			UserID:      m.UserID,
			Username:    m.Username,
			DisplayName: m.DisplayName,
			AvatarURL:   profile.AvatarURL(m.UserID, m.AvatarKey, m.AvatarVersion),
			ReplyTo:     reply,
			Reactions:   ReactionsPresenter(reactions[m.ID]),
			Attachments: atts,
		})
	}
	return result
}

type UpdateMessageResponse struct {
	ID             uuid.UUID `json:"id"`
	ConversationID uuid.UUID `json:"conversation_id"`
	Content        string    `json:"content"`
	UpdatedAt      string    `json:"updated_at"`
}

func UpdateMessagePresenter(msg UpdateDMMessageRow) UpdateMessageResponse {
	return UpdateMessageResponse{
		ID:             msg.ID,
		ConversationID: msg.DmConversationID,
		Content:        msg.Content,
		UpdatedAt:      msg.UpdatedAt.Time.Format(time.RFC3339),
	}
}

type DeleteMessageResponse struct {
	ID             uuid.UUID `json:"id"`
	ConversationID uuid.UUID `json:"conversation_id"`
	UserID         uuid.UUID `json:"user_id"`
	Content        string    `json:"content"`
	CreatedAt      string    `json:"created_at"`
}

func DeleteMessagePresenter(msg DeleteDMMessageRow) DeleteMessageResponse {
	return DeleteMessageResponse{
		ID:             msg.ID,
		ConversationID: msg.DmConversationID,
		UserID:         msg.UserID,
		Content:        msg.Content,
		CreatedAt:      msg.CreatedAt.Format(time.RFC3339),
	}
}
