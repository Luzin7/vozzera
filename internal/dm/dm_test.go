package dm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
	"github.com/Luzin7/vozzera-backend/internal/shared/realtime"
	"github.com/Luzin7/vozzera-backend/internal/transport/ws"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type fakePublisher struct {
	published []realtime.Envelope
}

func (f *fakePublisher) Publish(_ context.Context, topic realtime.Topic, env realtime.Envelope) error {
	env.Topic = topic
	f.published = append(f.published, env)
	return nil
}

type fakeTransactor struct {
	repo Repository
}

func (f fakeTransactor) WithinTx(_ context.Context, _ TxLimits, fn func(Repository) error) error {
	return fn(f.repo)
}

type fakeDMRepo struct {
	userExistsFn        func(context.Context, uuid.UUID) (bool, error)
	getOrCreateFn       func(context.Context, GetOrCreateConversationParams) (DmConversation, error)
	getForParticipantFn func(context.Context, GetConversationForParticipantParams) (DmConversation, error)
	getSummaryFn        func(context.Context, GetConversationSummaryForUserParams) (GetConversationSummaryForUserRow, error)
	listConversationsFn func(context.Context, uuid.UUID) ([]ListConversationsForUserRow, error)
	createMsgFn         func(context.Context, CreateDMMessageParams) (CreateDMMessageRow, error)
	touchFn             func(context.Context, TouchConversationLastMessageParams) error
	getReplyTargetFn    func(context.Context, GetDMReplyTargetParams) (GetDMReplyTargetRow, error)
	getMessagesFn       func(context.Context, GetDMMessagesParams) ([]GetDMMessagesRow, error)
	getMessagesBeforeFn func(context.Context, GetDMMessagesBeforeParams) ([]GetDMMessagesBeforeRow, error)
	updateMsgFn         func(context.Context, UpdateDMMessageParams) (UpdateDMMessageRow, error)
	deleteMsgFn         func(context.Context, DeleteDMMessageParams) (DeleteDMMessageRow, error)
	lockMsgFn           func(context.Context, LockDMMessageParams) (uuid.UUID, error)
	getReactionStateFn  func(context.Context, GetDMReactionStateParams) (GetDMReactionStateRow, error)
	addReactionFn       func(context.Context, AddDMReactionParams) (int64, error)
	removeReactionFn    func(context.Context, RemoveDMReactionParams) (int64, error)
	getReactionsFn      func(context.Context, []uuid.UUID) ([]GetDMReactionsByMessageIDsRow, error)
	getAuthorProfileFn  func(context.Context, uuid.UUID) (GetDMAuthorProfileRow, error)
}

func (f *fakeDMRepo) UserExists(ctx context.Context, id uuid.UUID) (bool, error) {
	if f.userExistsFn != nil {
		return f.userExistsFn(ctx, id)
	}
	return true, nil
}
func (f *fakeDMRepo) GetOrCreateConversation(ctx context.Context, arg GetOrCreateConversationParams) (DmConversation, error) {
	if f.getOrCreateFn != nil {
		return f.getOrCreateFn(ctx, arg)
	}
	return DmConversation{ID: uuid.New(), UserAID: arg.UserAID, UserBID: arg.UserBID}, nil
}
func (f *fakeDMRepo) GetConversationForParticipant(ctx context.Context, arg GetConversationForParticipantParams) (DmConversation, error) {
	if f.getForParticipantFn != nil {
		return f.getForParticipantFn(ctx, arg)
	}
	return DmConversation{}, pgx.ErrNoRows
}
func (f *fakeDMRepo) GetConversationSummaryForUser(ctx context.Context, arg GetConversationSummaryForUserParams) (GetConversationSummaryForUserRow, error) {
	if f.getSummaryFn != nil {
		return f.getSummaryFn(ctx, arg)
	}
	return GetConversationSummaryForUserRow{ID: arg.ID}, nil
}
func (f *fakeDMRepo) ListConversationsForUser(ctx context.Context, userID uuid.UUID) ([]ListConversationsForUserRow, error) {
	if f.listConversationsFn != nil {
		return f.listConversationsFn(ctx, userID)
	}
	return nil, nil
}
func (f *fakeDMRepo) CreateDMMessage(ctx context.Context, arg CreateDMMessageParams) (CreateDMMessageRow, error) {
	if f.createMsgFn != nil {
		return f.createMsgFn(ctx, arg)
	}
	return CreateDMMessageRow{ID: uuid.New(), DmConversationID: arg.DmConversationID, UserID: arg.UserID, Content: arg.Content, CreatedAt: time.Now().UTC()}, nil
}
func (f *fakeDMRepo) TouchConversationLastMessage(ctx context.Context, arg TouchConversationLastMessageParams) error {
	if f.touchFn != nil {
		return f.touchFn(ctx, arg)
	}
	return nil
}
func (f *fakeDMRepo) GetDMReplyTarget(ctx context.Context, arg GetDMReplyTargetParams) (GetDMReplyTargetRow, error) {
	if f.getReplyTargetFn != nil {
		return f.getReplyTargetFn(ctx, arg)
	}
	return GetDMReplyTargetRow{}, pgx.ErrNoRows
}
func (f *fakeDMRepo) GetDMMessages(ctx context.Context, arg GetDMMessagesParams) ([]GetDMMessagesRow, error) {
	if f.getMessagesFn != nil {
		return f.getMessagesFn(ctx, arg)
	}
	return nil, nil
}
func (f *fakeDMRepo) GetDMMessagesBefore(ctx context.Context, arg GetDMMessagesBeforeParams) ([]GetDMMessagesBeforeRow, error) {
	if f.getMessagesBeforeFn != nil {
		return f.getMessagesBeforeFn(ctx, arg)
	}
	return nil, nil
}
func (f *fakeDMRepo) UpdateDMMessage(ctx context.Context, arg UpdateDMMessageParams) (UpdateDMMessageRow, error) {
	if f.updateMsgFn != nil {
		return f.updateMsgFn(ctx, arg)
	}
	return UpdateDMMessageRow{}, pgx.ErrNoRows
}
func (f *fakeDMRepo) DeleteDMMessage(ctx context.Context, arg DeleteDMMessageParams) (DeleteDMMessageRow, error) {
	if f.deleteMsgFn != nil {
		return f.deleteMsgFn(ctx, arg)
	}
	return DeleteDMMessageRow{}, pgx.ErrNoRows
}
func (f *fakeDMRepo) LockDMMessage(ctx context.Context, arg LockDMMessageParams) (uuid.UUID, error) {
	if f.lockMsgFn != nil {
		return f.lockMsgFn(ctx, arg)
	}
	return arg.MessageID, nil
}
func (f *fakeDMRepo) GetDMReactionState(ctx context.Context, arg GetDMReactionStateParams) (GetDMReactionStateRow, error) {
	if f.getReactionStateFn != nil {
		return f.getReactionStateFn(ctx, arg)
	}
	return GetDMReactionStateRow{}, nil
}
func (f *fakeDMRepo) AddDMReaction(ctx context.Context, arg AddDMReactionParams) (int64, error) {
	if f.addReactionFn != nil {
		return f.addReactionFn(ctx, arg)
	}
	return 1, nil
}
func (f *fakeDMRepo) RemoveDMReaction(ctx context.Context, arg RemoveDMReactionParams) (int64, error) {
	if f.removeReactionFn != nil {
		return f.removeReactionFn(ctx, arg)
	}
	return 1, nil
}
func (f *fakeDMRepo) GetDMReactionsByMessageIDs(ctx context.Context, ids []uuid.UUID) ([]GetDMReactionsByMessageIDsRow, error) {
	if f.getReactionsFn != nil {
		return f.getReactionsFn(ctx, ids)
	}
	return nil, nil
}
func (f *fakeDMRepo) GetDMAuthorProfile(ctx context.Context, id uuid.UUID) (GetDMAuthorProfileRow, error) {
	if f.getAuthorProfileFn != nil {
		return f.getAuthorProfileFn(ctx, id)
	}
	return GetDMAuthorProfileRow{}, nil
}

func authMWFor(claims httpx.UserClaims) func(http.Handler) http.Handler {
	return httpx.Auth(func(context.Context, string) (httpx.UserClaims, error) { return claims, nil })
}

func serveAuth(mux *http.ServeMux, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.AddCookie(&http.Cookie{Name: httpx.SessionCookieName, Value: "tok"})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestCanonicalPair_OrdersDeterministically(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	u1, v1 := CanonicalPair(a, b)
	u2, v2 := CanonicalPair(b, a)
	if u1 != u2 || v1 != v2 {
		t.Fatalf("CanonicalPair not symmetric: (%s,%s) vs (%s,%s)", u1, v1, u2, v2)
	}
	if bytes.Compare(u1[:], v1[:]) >= 0 {
		t.Fatalf("expected user_a < user_b, got %s >= %s", u1, v1)
	}
}

func TestOpenConversation_RejectsSelfDM(t *testing.T) {
	me := uuid.New()
	mux := http.NewServeMux()
	RegisterHandlers(mux, Deps{
		Repo:       &fakeDMRepo{},
		Publisher:  &fakePublisher{},
		Transactor: fakeTransactor{repo: &fakeDMRepo{}},
		AuthMW:     authMWFor(httpx.UserClaims{UserID: me, Role: httpx.RoleUser}),
	})

	rec := serveAuth(mux, http.MethodPost, "/api/dms", `{"peer_user_id":"`+me.String()+`"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestIDOR_Returns404ForOutsiderAndAdminMod(t *testing.T) {
	convID := uuid.New()
	msgID := uuid.New()
	repo := &fakeDMRepo{}

	for _, role := range []string{httpx.RoleUser, httpx.RoleMod, httpx.RoleAdmin} {
		outsider := httpx.UserClaims{UserID: uuid.New(), Role: role}
		mux := http.NewServeMux()
		RegisterHandlers(mux, Deps{
			Repo:       repo,
			Publisher:  &fakePublisher{},
			Transactor: fakeTransactor{repo: repo},
			AuthMW:     authMWFor(outsider),
		})
		cases := []struct {
			method, path, body string
		}{
			{http.MethodGet, "/api/dms/" + convID.String() + "/messages", ""},
			{http.MethodPatch, "/api/dms/" + convID.String() + "/messages/" + msgID.String(), `{"content":"x"}`},
			{http.MethodDelete, "/api/dms/" + convID.String() + "/messages/" + msgID.String(), ""},
			{http.MethodPost, "/api/dms/" + convID.String() + "/messages/" + msgID.String() + "/reactions", `{"emoji":"👍"}`},
			{http.MethodDelete, "/api/dms/" + convID.String() + "/messages/" + msgID.String() + "/reactions", `{"emoji":"👍"}`},
		}
		for _, tc := range cases {
			rec := serveAuth(mux, tc.method, tc.path, tc.body)
			if rec.Code != http.StatusNotFound {
				t.Errorf("role=%s %s %s status=%d, want 404", role, tc.method, tc.path, rec.Code)
			}
		}
	}
}

func TestSendDM_RejectsCrossConversationReply(t *testing.T) {
	a, b := CanonicalPair(uuid.New(), uuid.New())
	convID := uuid.New()
	replyID := uuid.New()
	repo := &fakeDMRepo{
		getForParticipantFn: func(_ context.Context, arg GetConversationForParticipantParams) (DmConversation, error) {
			return DmConversation{ID: convID, UserAID: a, UserBID: b}, nil
		},
		getReplyTargetFn: func(context.Context, GetDMReplyTargetParams) (GetDMReplyTargetRow, error) {
			return GetDMReplyTargetRow{}, pgx.ErrNoRows
		},
	}
	svc := NewSendMessageService(repo, &fakePublisher{})
	_, err := svc.Execute(context.Background(), SendMessageInput{
		ConversationID:   convID,
		UserID:           a,
		Username:         "alice",
		Content:          "oi",
		ReplyToMessageID: &replyID,
	})
	if !errors.Is(err, ErrInvalidReplyTarget) {
		t.Fatalf("err = %v, want ErrInvalidReplyTarget", err)
	}
}

func TestEditAndDelete_AuthorOnlyEvenForParticipant(t *testing.T) {
	a, b := CanonicalPair(uuid.New(), uuid.New())
	convID := uuid.New()
	msgID := uuid.New()
	repo := &fakeDMRepo{
		getForParticipantFn: func(context.Context, GetConversationForParticipantParams) (DmConversation, error) {
			return DmConversation{ID: convID, UserAID: a, UserBID: b}, nil
		},
	}
	mux := http.NewServeMux()
	RegisterHandlers(mux, Deps{
		Repo:       repo,
		Publisher:  &fakePublisher{},
		Transactor: fakeTransactor{repo: repo},
		AuthMW:     authMWFor(httpx.UserClaims{UserID: b, Role: httpx.RoleAdmin}),
	})

	if rec := serveAuth(mux, http.MethodPatch, "/api/dms/"+convID.String()+"/messages/"+msgID.String(), `{"content":"hack"}`); rec.Code != http.StatusForbidden {
		t.Errorf("peer patch status=%d, want 403", rec.Code)
	}
	if rec := serveAuth(mux, http.MethodDelete, "/api/dms/"+convID.String()+"/messages/"+msgID.String(), ""); rec.Code != http.StatusForbidden {
		t.Errorf("peer delete status=%d, want 403", rec.Code)
	}
}

func TestReactions_LimitsAndEvents(t *testing.T) {
	a, b := CanonicalPair(uuid.New(), uuid.New())
	convID := uuid.New()
	msgID := uuid.New()
	pub := &fakePublisher{}
	repo := &fakeDMRepo{
		getForParticipantFn: func(context.Context, GetConversationForParticipantParams) (DmConversation, error) {
			return DmConversation{ID: convID, UserAID: a, UserBID: b}, nil
		},
		getReactionStateFn: func(context.Context, GetDMReactionStateParams) (GetDMReactionStateRow, error) {
			return GetDMReactionStateRow{DistinctEmojiCount: 20, EmojiExists: false}, nil
		},
	}
	addSvc := NewAddReactionService(repo, pub, fakeTransactor{repo: repo})
	_, err := addSvc.Execute(context.Background(), ReactionInput{ConversationID: convID, MessageID: msgID, UserID: a, Emoji: "🔥"})
	if !errors.Is(err, ErrTooManyReactions) {
		t.Fatalf("err = %v, want ErrTooManyReactions", err)
	}

	repo.getReactionStateFn = func(context.Context, GetDMReactionStateParams) (GetDMReactionStateRow, error) {
		return GetDMReactionStateRow{DistinctEmojiCount: 1, EmojiExists: true}, nil
	}
	_, err = addSvc.Execute(context.Background(), ReactionInput{ConversationID: convID, MessageID: msgID, UserID: a, Username: "alice", Emoji: "🔥"})
	if err != nil {
		t.Fatalf("add reaction err = %v", err)
	}
	if len(pub.published) != 2 || pub.published[0].Topic != realtime.UserTopic(a) || pub.published[1].Topic != realtime.UserTopic(b) {
		t.Fatalf("published = %+v, want both user topics", pub.published)
	}

	remSvc := NewRemoveReactionService(repo, pub)
	_, err = remSvc.Execute(context.Background(), ReactionInput{ConversationID: convID, MessageID: msgID, UserID: a, Username: "alice", Emoji: "🔥"})
	if err != nil {
		t.Fatalf("remove reaction err = %v", err)
	}
	if len(pub.published) != 4 || pub.published[2].Type != EventDMReactionRemoved {
		t.Fatalf("published after remove = %+v", pub.published)
	}
}

func TestWSHandlers_MessageToBothTypingToPeerOnly(t *testing.T) {
	a, b := CanonicalPair(uuid.New(), uuid.New())
	convID := uuid.New()
	pub := &fakePublisher{}
	repo := &fakeDMRepo{
		getForParticipantFn: func(_ context.Context, arg GetConversationForParticipantParams) (DmConversation, error) {
			if arg.UserID != a && arg.UserID != b {
				return DmConversation{}, pgx.ErrNoRows
			}
			return DmConversation{ID: convID, UserAID: a, UserBID: b}, nil
		},
	}
	router := ws.NewRouter()
	RegisterWSHandlers(router, WSDeps{
		Repo:      repo,
		Sender:    NewSendMessageService(repo, pub),
		Publisher: pub,
	})
	clientA := realtime.NewClient(nil, nil, a, "alice", uuid.New(), router)

	msgData, _ := json.Marshal(map[string]any{"conversation_id": convID, "content": "oi bob"})
	if err := router.HandleMessage(clientA, realtime.Envelope{Type: CmdDMMessage, Data: msgData}); err != nil {
		t.Fatalf("dm.message err: %v", err)
	}
	if len(pub.published) != 2 || pub.published[0].Topic != realtime.UserTopic(a) || pub.published[1].Topic != realtime.UserTopic(b) {
		t.Fatalf("dm.message topics = %+v, want both participants", pub.published)
	}

	pub.published = nil
	typingData, _ := json.Marshal(map[string]any{"conversation_id": convID})
	if err := router.HandleMessage(clientA, realtime.Envelope{Type: CmdDMTypingStart, Data: typingData}); err != nil {
		t.Fatalf("dm.typing.start err: %v", err)
	}
	if len(pub.published) != 1 || pub.published[0].Topic != realtime.UserTopic(b) || pub.published[0].Type != EventDMTypingStart {
		t.Fatalf("typing published = %+v, want peer only", pub.published)
	}
}

func TestGetMessages_NextBeforeCursor(t *testing.T) {
	a, b := CanonicalPair(uuid.New(), uuid.New())
	convID := uuid.New()
	now := time.Now().UTC().Truncate(time.Millisecond)
	repo := &fakeDMRepo{
		getForParticipantFn: func(context.Context, GetConversationForParticipantParams) (DmConversation, error) {
			return DmConversation{ID: convID, UserAID: a, UserBID: b}, nil
		},
		getMessagesFn: func(context.Context, GetDMMessagesParams) ([]GetDMMessagesRow, error) {
			return []GetDMMessagesRow{
				{ID: uuid.New(), CreatedAt: now, Content: "newer"},
				{ID: uuid.New(), CreatedAt: now.Add(-time.Second), Content: "older"},
			}, nil
		},
	}
	mux := http.NewServeMux()
	RegisterHandlers(mux, Deps{
		Repo:       repo,
		Publisher:  &fakePublisher{},
		Transactor: fakeTransactor{repo: repo},
		AuthMW:     authMWFor(httpx.UserClaims{UserID: a, Role: httpx.RoleUser}),
	})

	rec := serveAuth(mux, http.MethodGet, "/api/dms/"+convID.String()+"/messages?limit=1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Header().Get(nextBeforeHeader) == "" {
		t.Fatalf("expected X-Next-Before header")
	}
}

type countingTransactor struct {
	repo  Repository
	calls int
}

func (c *countingTransactor) WithinTx(_ context.Context, _ TxLimits, fn func(Repository) error) error {
	c.calls++
	return fn(c.repo)
}

type fakeDMCleaner struct {
	called bool
	err    error
}

func (c *fakeDMCleaner) DeleteForDMMessage(ctx context.Context, _ uuid.UUID) error {
	c.called = true
	c.err = ctx.Err()
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		return errors.New("expected bounded cleanup deadline")
	}
	return nil
}

func TestSendMessage_UsesTransactorWithoutAttachmentsAndRuneLimit(t *testing.T) {
	a, b := CanonicalPair(uuid.New(), uuid.New())
	convID := uuid.New()
	repo := &fakeDMRepo{
		getForParticipantFn: func(context.Context, GetConversationForParticipantParams) (DmConversation, error) {
			return DmConversation{ID: convID, UserAID: a, UserBID: b}, nil
		},
	}
	tx := &countingTransactor{repo: repo}
	svc := NewSendMessageService(repo, &fakePublisher{}, WithTransactor(tx))

	if _, err := svc.Execute(context.Background(), SendMessageInput{
		ConversationID: convID,
		UserID:         a,
		Username:       "alice",
		Content:        strings.Repeat("á", 4000),
	}); err != nil {
		t.Fatalf("4000-rune message rejected: %v", err)
	}
	if tx.calls != 1 {
		t.Errorf("tx.calls = %d, want 1", tx.calls)
	}
}

func TestHandler_UnauthenticatedInvalidIDReturns401(t *testing.T) {
	noAuth := func(next http.Handler) http.Handler { return next }
	mux := http.NewServeMux()
	RegisterHandlers(mux, Deps{
		Repo:       &fakeDMRepo{},
		Publisher:  &fakePublisher{},
		Transactor: fakeTransactor{repo: &fakeDMRepo{}},
		AuthMW:     noAuth,
	})
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/dms/not-a-uuid/messages"},
		{http.MethodPatch, "/api/dms/not-a-uuid/messages/also-bad"},
		{http.MethodDelete, "/api/dms/not-a-uuid/messages/also-bad"},
		{http.MethodPost, "/api/dms/not-a-uuid/messages/also-bad/reactions"},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`)))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s status = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}
}

func TestDeleteMessage_CleanerUsesDetachedBoundedContext(t *testing.T) {
	a, b := CanonicalPair(uuid.New(), uuid.New())
	convID := uuid.New()
	msgID := uuid.New()
	repo := &fakeDMRepo{
		getForParticipantFn: func(context.Context, GetConversationForParticipantParams) (DmConversation, error) {
			return DmConversation{ID: convID, UserAID: a, UserBID: b}, nil
		},
		deleteMsgFn: func(context.Context, DeleteDMMessageParams) (DeleteDMMessageRow, error) {
			return DeleteDMMessageRow{ID: msgID, DmConversationID: convID, UserID: a}, nil
		},
	}
	cleaner := &fakeDMCleaner{}
	svc := NewDeleteMessageService(repo, &fakePublisher{})
	svc.ConfigureCleaner(cleaner)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := svc.Execute(ctx, DeleteMessageInput{ConversationID: convID, ContentID: msgID, UserID: a}); err != nil {
		t.Fatalf("Execute err: %v", err)
	}
	if !cleaner.called || cleaner.err != nil {
		t.Errorf("cleaner called=%v ctxErr=%v, want true and nil", cleaner.called, cleaner.err)
	}
}

func TestWSTyping_BoundedContextAndLogsUnexpectedError(t *testing.T) {
	var buf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(origOut)

	var sawDeadline bool
	repo := &fakeDMRepo{
		getForParticipantFn: func(ctx context.Context, _ GetConversationForParticipantParams) (DmConversation, error) {
			_, sawDeadline = ctx.Deadline()
			return DmConversation{}, errors.New("db unavailable")
		},
	}
	router := ws.NewRouter()
	RegisterWSHandlers(router, WSDeps{Repo: repo, Sender: NewSendMessageService(repo, &fakePublisher{}), Publisher: &fakePublisher{}})
	client := realtime.NewClient(nil, nil, uuid.New(), "alice", uuid.New(), router)
	data, _ := json.Marshal(map[string]any{"conversation_id": uuid.New()})

	if err := router.HandleMessage(client, realtime.Envelope{Type: CmdDMTypingStart, Data: data}); err != nil {
		t.Fatalf("HandleMessage err: %v", err)
	}
	if !sawDeadline {
		t.Errorf("typing auth context missing deadline")
	}
	if !strings.Contains(buf.String(), "dm.typing_auth_failed") {
		t.Errorf("expected dm.typing_auth_failed log, got: %s", buf.String())
	}
}
