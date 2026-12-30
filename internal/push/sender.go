package push

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"

	"github.com/SherClockHolmes/webpush-go"
	"github.com/google/uuid"
)

const (
	KindChat  = "chat"
	KindVoice = "voice"

	maxBodyRunes          = 120
	maxConsecutiveFailure = 5
	pushTTLSeconds        = 86400
)

type Target struct {
	UserID              uuid.UUID
	RoomID              uuid.UUID
	Kind                string
	Endpoint            string
	P256dh              string
	Auth                string
	ConsecutiveFailures int32
}

type Notification struct {
	Title  string `json:"title"`
	Body   string `json:"body"`
	RoomID string `json:"room_id"`
	Tag    string `json:"tag"`
	URL    string `json:"url"`
	Kind   string `json:"kind"`
}

func TruncateBody(raw string) string {
	trimmed := strings.TrimSpace(raw)
	runes := []rune(trimmed)
	if len(runes) <= maxBodyRunes {
		return trimmed
	}
	return string(runes[:maxBodyRunes])
}

func BuildNotification(job Job) Notification {
	roomID := job.RoomID.String()
	tagPrefix := "room:"
	if job.Kind == KindVoice {
		tagPrefix = "voice:"
	}
	return Notification{
		Title:  job.Title,
		Body:   TruncateBody(job.Body),
		RoomID: roomID,
		Tag:    tagPrefix + roomID,
		URL:    "/?room=" + roomID,
		Kind:   job.Kind,
	}
}

type WebPushClient struct {
	httpClient *http.Client
	publicKey  string
	privateKey string
	subscriber string
}

type WebPushClientConfig struct {
	HTTPClient *http.Client
	PublicKey  string
	PrivateKey string
	Subject    string
}

func NewWebPushClient(cfg WebPushClientConfig) *WebPushClient {
	client := cfg.HTTPClient
	if client == nil {
		client = NewSafeHTTPClient(defaultHTTPTimeout, nil, nil)
	}
	// webpush-go prepends "mailto:" to non-https Subscriber: https://github.com/SherClockHolmes/webpush-go/blob/v1.4.0/vapid.go
	subscriber := strings.TrimPrefix(cfg.Subject, "mailto:")
	return &WebPushClient{
		httpClient: client,
		publicKey:  cfg.PublicKey,
		privateKey: cfg.PrivateKey,
		subscriber: subscriber,
	}
}

func (c *WebPushClient) Send(ctx context.Context, target Target, payload []byte) (int, error) {
	sub := &webpush.Subscription{
		Endpoint: target.Endpoint,
		Keys: webpush.Keys{
			P256dh: target.P256dh,
			Auth:   target.Auth,
		},
	}
	resp, err := webpush.SendNotificationWithContext(ctx, payload, sub, &webpush.Options{
		HTTPClient:      c.httpClient,
		Subscriber:      c.subscriber,
		TTL:             pushTTLSeconds,
		VAPIDPublicKey:  c.publicKey,
		VAPIDPrivateKey: c.privateKey,
	})
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}

type Sender struct {
	repo   Repository
	client PushClient
}

func NewSender(repo Repository, client PushClient) *Sender {
	return &Sender{repo: repo, client: client}
}

func (s *Sender) Deliver(ctx context.Context, target Target, payload []byte) {
	if ctx.Err() != nil {
		return
	}
	parsed, err := ValidateEndpoint(target.Endpoint)
	if err != nil {
		log.Printf("push.failed level=warn reason=invalid_endpoint kind=%s room_id=%s err=%q", target.Kind, target.RoomID, err)
		return
	}
	host := sanitizedHost(parsed)

	status, err := s.client.Send(ctx, target, payload)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		s.recordFailure(ctx, target, host, status, err)
		return
	}
	if status >= http.StatusOK && status < http.StatusMultipleChoices {
		s.resetFailureIfNeeded(ctx, target, host)
		return
	}
	if status == http.StatusNotFound || status == http.StatusGone {
		s.deleteGone(ctx, target, host, status)
		return
	}
	s.recordFailure(ctx, target, host, status, nil)
}

func (s *Sender) deleteGone(ctx context.Context, target Target, host string, status int) {
	if ctx.Err() != nil {
		return
	}
	log.Printf("push.gone status=%d kind=%s room_id=%s host=%s", status, target.Kind, target.RoomID, host)
	var err error
	if target.UserID != uuid.Nil {
		err = s.repo.DeletePushSubscriptionByOwner(ctx, DeletePushSubscriptionByOwnerParams{
			Endpoint: target.Endpoint,
			UserID:   target.UserID,
		})
	} else {
		err = s.repo.DeletePushSubscriptionByEndpoint(ctx, target.Endpoint)
	}
	if err != nil {
		log.Printf("push.gone.delete_failed level=error kind=%s room_id=%s host=%s err=%q", target.Kind, target.RoomID, host, err)
	}
}

func (s *Sender) recordFailure(ctx context.Context, target Target, host string, status int, sendErr error) {
	if ctx.Err() != nil {
		return
	}
	errText := sanitizedError(sendErr)
	failures, err := s.repo.RecordPushFailure(ctx, target.Endpoint)
	if err != nil {
		log.Printf("push.failed level=error status=%d kind=%s room_id=%s host=%s err=%q record_err=%q", status, target.Kind, target.RoomID, host, errText, err)
		return
	}
	pruned := false
	if failures >= maxConsecutiveFailure {
		rows, pruneErr := s.repo.PrunePushSubscription(ctx, target.Endpoint)
		if pruneErr != nil {
			log.Printf("push.failed.prune_error level=error kind=%s room_id=%s host=%s err=%q", target.Kind, target.RoomID, host, pruneErr)
		}
		pruned = rows > 0
	}
	log.Printf("push.failed level=warn status=%d failures=%d pruned=%t kind=%s room_id=%s host=%s err=%q", status, failures, pruned, target.Kind, target.RoomID, host, errText)
}

func (s *Sender) resetFailureIfNeeded(ctx context.Context, target Target, host string) {
	if target.ConsecutiveFailures <= 0 {
		return
	}
	if err := s.repo.ResetPushFailure(ctx, target.Endpoint); err != nil {
		log.Printf("push.reset_failure level=error kind=%s room_id=%s host=%s err=%q", target.Kind, target.RoomID, host, err)
	}
}

func sanitizedHost(u *url.URL) string {
	if u == nil {
		return ""
	}
	return u.Hostname()
}

func sanitizedError(err error) string {
	if err == nil {
		return ""
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		return urlErr.Err.Error()
	}
	return err.Error()
}
