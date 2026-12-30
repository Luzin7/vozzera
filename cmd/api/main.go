package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/Luzin7/vozzera-backend/internal/auth"
	"github.com/Luzin7/vozzera-backend/internal/chat"
	"github.com/Luzin7/vozzera-backend/internal/dm"
	"github.com/Luzin7/vozzera-backend/internal/infra/keyvalue"
	"github.com/Luzin7/vozzera-backend/internal/infra/mail"
	"github.com/Luzin7/vozzera-backend/internal/infra/mailjet"
	"github.com/Luzin7/vozzera-backend/internal/infra/r2"
	"github.com/Luzin7/vozzera-backend/internal/presence"
	"github.com/Luzin7/vozzera-backend/internal/push"
	"github.com/Luzin7/vozzera-backend/internal/room"
	"github.com/Luzin7/vozzera-backend/internal/shared/config"
	shareddb "github.com/Luzin7/vozzera-backend/internal/shared/db"
	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
	"github.com/Luzin7/vozzera-backend/internal/shared/profile"
	"github.com/Luzin7/vozzera-backend/internal/shared/realtime"
	"github.com/Luzin7/vozzera-backend/internal/swagger"
	"github.com/Luzin7/vozzera-backend/internal/tracking"
	"github.com/Luzin7/vozzera-backend/internal/transport/ws"
	"github.com/Luzin7/vozzera-backend/internal/upload"
	"github.com/Luzin7/vozzera-backend/internal/voice"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

var buildSHA string

const (
	renderGitCommitEnv = "RENDER_GIT_COMMIT"
	unknownBuildSHA    = "unknown"
)

func resolveBuildSHA() string {
	if buildSHA != "" {
		return buildSHA
	}
	if envSHA := os.Getenv(renderGitCommitEnv); envSHA != "" {
		return envSHA
	}
	return unknownBuildSHA
}

func main() {
	cfg := config.Load()
	if err := validateBootConfig(cfg); err != nil {
		log.Fatalf("Configuração inválida: %v", err)
	}

	rootCtx, stop := context.WithCancel(context.Background())
	defer stop()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	var mailer auth.MailSender
	var mailHealth *mail.Health
	var mailDispatcher *mail.MailDispatcher
	m, err := mailjet.NewMailer(mailjet.Config{
		APIKey:      cfg.MailjetConfig.APIKey,
		APISecret:   cfg.MailjetConfig.APISecret,
		FromAddress: cfg.MailjetConfig.FromAddress,
		FromName:    cfg.MailjetConfig.FromName,
	})
	if err != nil {
		if cfg.IsProduction() {
			log.Fatalf("Configuração de email inválida: %v", err)
		}
		log.Printf("email.disabled level=error err=%q", err)
		mailer = mailjet.NewNoopMailer()
	} else {
		mailHealth = mail.NewHealth()
		mailDispatcher = mail.NewMailDispatcher(m, mailHealth)
		mailer = mailDispatcher
	}

	initCtx, initCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer initCancel()

	pool, err := shareddb.Connect(initCtx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("Erro ao conectar no banco: %v", err)
	}
	defer func() {
		log.Println("Encerrando pool de conexões com o banco...")
		pool.Close()
	}()

	kvClient, err := keyvalue.NewClient(cfg.KeyValueURL)
	if err != nil {
		log.Fatalf("Configuração do Key Value inválida: %v", err)
	}
	defer kvClient.Close()
	kvStartedDown := !logKeyValueStartup(initCtx, kvClient, cfg.KeyValuePrefix)

	instanceID := uuid.New()
	voiceState := voice.NewKVVoiceRoomState(kvClient, cfg.KeyValueKeyPrefix())
	trackingSvc := tracking.NewService(tracking.NewPgRepository(pool), tracking.NewKVActiveStateStore(kvClient, cfg.KeyValueKeyPrefix()))
	voiceTracker := &voiceTrackingAdapter{svc: trackingSvc}

	authQueries := auth.New(pool)
	chatQueries := chat.New(pool)
	dmQueries := dm.New(pool)
	dmAccess := dm.NewAccess(dmQueries)
	dmTransactor := dm.NewPgTransactor(pool)
	pushQueries := push.New(pool)
	roomQueries := room.New(pool)

	var pushDispatcher *push.Dispatcher
	var chatPushNotifier chat.PushNotifier
	var voicePushNotifier voice.PushNotifier
	if cfg.PushConfig.Enabled() {
		pushClient := push.NewWebPushClient(push.WebPushClientConfig{
			PublicKey:  cfg.PushConfig.PublicKey,
			PrivateKey: cfg.PushConfig.PrivateKey,
			Subject:    cfg.PushConfig.Subject,
		})
		pushDispatcher = push.NewDispatcher(push.DispatcherDeps{
			Repo:   pushQueries,
			Sender: push.NewSender(pushQueries, pushClient),
			Rooms:  pushRoomReader{queries: roomQueries},
			Voice:  pushVoiceReader{state: voiceState},
		})
		chatPushNotifier = chatPushAdapter{dispatcher: pushDispatcher}
		voicePushNotifier = voicePushAdapter{dispatcher: pushDispatcher}
		log.Printf("push.enabled")
	} else {
		log.Printf("push.disabled")
	}

	hub := realtime.NewHub()

	presenceStats := &presenceStats{Queries: authQueries}
	usersTotalStore := keyvalue.NewUsersTotalStore(kvClient, cfg.KeyValueKeyPrefix(), cfg.UsersTotalCacheTTL)
	presenceSvc := presence.NewService(hub, presenceStats, presence.WithTotalCache(usersTotalStore))
	if err := presenceSvc.LoadTotal(context.Background()); err != nil {
		log.Fatalf("erro ao carregar total de usuários: %v", err)
	}

	releaseAwaySvc := voice.NewReleaseAwayService(voiceState, hub, voiceTracker)
	hub.SetPresence(presenceSvc)
	hub.AddConnectionClosedHook(voice.NewReleaseAwayOnCloseHook(releaseAwaySvc, instanceID))
	go hub.Run()

	sender := chat.NewSendMessageService(chatQueries, hub, chat.WithPushNotifier(chatPushNotifier))
	dmSender := dm.NewSendMessageService(dmQueries, hub, dm.WithTransactor(dmTransactor))
	profileNotifier := auth.NewProfileBroadcaster(authQueries, hub)
	avatarHandler := auth.NewAvatarHandler(nil, nil, nil, nil, profileNotifier)
	var imageHandler http.Handler = upload.NewHandler(nil, nil, 0, 0)
	var imageSigner chat.AttachmentSigner
	var imageCleaner *upload.Cleaner
	var attachmentCleaner chat.AttachmentCleaner
	var dmAttachmentCleaner dm.AttachmentCleaner
	var imageReadHandler http.Handler = upload.NewReadHandler(nil, nil, nil, 0)
	var imageCancelHandler http.Handler = upload.NewCancelHandler(nil, nil)
	if cfg.UploadConfig.Bucket != "" {
		images := r2.NewClient(r2.Config{AccountID: cfg.UploadConfig.AccountID, AccessKeyID: cfg.UploadConfig.AccessKeyID, SecretAccessKey: cfg.UploadConfig.SecretAccessKey, Bucket: cfg.UploadConfig.Bucket})
		avatarHandler = auth.NewAvatarHandler(auth.NewAvatarService(auth.NewPgAvatarRepository(pool), images), images, authQueries, keyvalue.NewUploadRateLimiter(kvClient, cfg.KeyValueKeyPrefix()), profileNotifier)
		service := upload.NewUploadService(upload.NewPgOwnerTransactor(pool), upload.NewStorageWriter(images), cfg.UploadConfig.QuotaBytes)
		handler := upload.NewHandler(service, images, cfg.UploadConfig.MaxBytes, cfg.UploadConfig.ViewTTL)
		handler.ConfigureRateLimiter(keyvalue.NewUploadRateLimiter(kvClient, cfg.KeyValueKeyPrefix()))
		imageHandler = handler
		imageSigner = images
		imageCleaner = upload.NewCleaner(pool, images)
		attachmentCleaner = imageCleaner
		dmAttachmentCleaner = imageCleaner
		readHandler := upload.NewReadHandler(upload.New(pool), room.NewAccess(roomQueries), images, cfg.UploadConfig.ViewTTL)
		readHandler.ConfigureDMs(upload.New(pool), dmAccess)
		imageReadHandler = readHandler
		imageCancelHandler = upload.NewCancelHandler(pool, upload.NewStorageWriter(images))
		sender.ConfigureAttachments(chat.NewPgTransactor(pool), images, cfg.UploadConfig.ViewTTL)
		dmSender.ConfigureAttachments(dmTransactor, images, cfg.UploadConfig.ViewTTL)
	}
	wsRouter := ws.NewRouter()

	revocationBus := keyvalue.NewRevocationBus(kvClient, cfg.KeyValueKeyPrefix())
	revoker := realtime.NewBroadcastRevoker(hub, revocationBus)

	sessionAuth := auth.NewSessionAuthenticator(authQueries, cfg.SessionTouchWindow, cfg.SessionTTL)

	wsHandler, err := ws.NewHandler(ws.HandlerDeps{
		Registerer: hub,
		Router:     wsRouter,
		SnapshotProviders: []ws.SnapshotProvider{
			presenceSvc,
		},
		AllowedOrigins:   cfg.CORSOrigins,
		MaxConnectionAge: cfg.WSMaxConnectionAge,
		SessionRevalidation: realtime.SessionRevalidation{
			Revalidator: sessionRevalidator{authenticator: sessionAuth},
			Revoker:     revoker,
			TouchWindow: cfg.SessionTouchWindow,
			Interval:    cfg.SessionRevalidateInterval,
		},
	})
	if err != nil {
		log.Fatalf("Configuração do websocket inválida: %v", err)
	}
	var bgWg sync.WaitGroup
	bgWg.Add(7)
	if imageCleaner != nil {
		bgWg.Add(1)
		go func() { defer bgWg.Done(); imageCleaner.Run(rootCtx) }()
	}
	go func() {
		defer bgWg.Done()
		usersTotalStore.Subscribe(rootCtx, presenceSvc)
	}()
	go func() {
		defer bgWg.Done()
		presenceSvc.RunTotalRefresh(rootCtx, cfg.UsersTotalCacheTTL)
	}()
	go func() {
		defer bgWg.Done()
		revocationBus.Subscribe(rootCtx, realtime.NewSessionRevocationReceiver(hub, sessionLiveness{queries: authQueries}))
	}()
	hydrator := voice.NewHydratePresenceService(voice.NewLiveKitRoomLister(cfg.LiveKitURL, cfg.LiveKitAPIKey, cfg.LiveKitAPISecret), voiceState, hub, voiceTracker)
	sweepAwaySvc := voice.NewSweepAwayService(voiceState, hub, voiceTracker)
	go func() {
		defer bgWg.Done()
		voice.NewInstanceHeartbeat(voice.InstanceHeartbeatDeps{
			State:       voiceState,
			InstanceID:  instanceID,
			Hydrator:    hydrator,
			Publisher:   hub,
			StartedDown: kvStartedDown,
		}).Run(rootCtx)
	}()
	go func() {
		defer bgWg.Done()
		voice.NewAwaySweeper(sweepAwaySvc).Run(rootCtx)
	}()
	go func() {
		defer bgWg.Done()
		cleanupExpiredSessions(rootCtx, authQueries)
	}()
	go func() {
		defer bgWg.Done()
		cleanupExpiredPasswordResetTokens(rootCtx, authQueries)
	}()

	mux := http.NewServeMux()

	registerHealthHandlers(mux, mailHealth)

	authMw := newAuthMiddleware(sessionAuth)

	issuer := voice.NewTokenIssuer(cfg.LiveKitAPIKey, cfg.LiveKitAPISecret)

	rateLimiter := httpx.NewRateLimiter(map[string]httpx.RateLimitRule{
		"/api/attachments/":    {Limit: 120, Window: time.Minute},
		"/api/login":           {Limit: 10, Window: time.Minute},
		"/api/register":        {Limit: 5, Window: time.Minute},
		"/api/logout":          {Limit: 30, Window: time.Minute},
		"/api/forgot-password": {Limit: 5, Window: time.Minute},
		"/api/reset-password":  {Limit: 10, Window: time.Minute},
		"/api/voice/token":     {Limit: 30, Window: time.Minute},
		"/api/rooms":           {Limit: 120, Window: time.Minute},
		"/api/rooms/":          {Limit: 120, Window: time.Minute},
		"/api/dms":             {Limit: 120, Window: time.Minute},
		"/api/dms/":            {Limit: 120, Window: time.Minute},
		"/api/voice/webhook":   {Limit: 120, Window: time.Minute},
		"/api/presence":        {Limit: 60, Window: time.Minute},
		"/api/push/":           {Limit: 30, Window: time.Minute},
		"/api/me":              {Limit: 60, Window: time.Minute},
		"/api/activity/":       {Limit: 30, Window: time.Minute},
		"/api/users/":          {Limit: 600, Window: time.Minute, SharedAcrossPaths: true},
	}, cfg.ClientIPHeader)
	logClientIPSource(cfg.ClientIPHeader)

	mux.Handle("POST /api/me/avatar", authMw(http.HandlerFunc(avatarHandler.Upload)))
	mux.Handle("DELETE /api/me/avatar", authMw(http.HandlerFunc(avatarHandler.Remove)))
	mux.HandleFunc("GET /api/users/{id}/avatar", avatarHandler.Read)
	mux.Handle("GET /api/users/{id}/profile", authMw(auth.NewProfileReadHandler(authQueries)))
	mux.Handle("POST /api/uploads", authMw(imageHandler))
	mux.Handle("DELETE /api/uploads/{id}", authMw(imageCancelHandler))
	mux.Handle("GET /api/attachments/{id}/url", authMw(imageReadHandler))

	auth.RegisterHandlers(mux, auth.AuthDeps{
		ProfileNotifier:  profileNotifier,
		Repo:             authQueries,
		Transactor:       auth.NewPgTransactor(pool),
		InviteCode:       cfg.InviteCode,
		SessionTTL:       cfg.SessionTTL,
		PasswordResetTTL: cfg.PasswordResetTTL,
		AppURL:           cfg.AppURL,
		Mailer:           mailer,
		Revoker:          revoker,
		UserObserver:     presenceSvc,
		AuthMW:           authMw,
	})

	chat.RegisterHandlers(mux, chat.ChatDeps{
		AttachmentSigner:  imageSigner,
		AttachmentCleaner: attachmentCleaner,
		AttachmentTTL:     cfg.UploadConfig.ViewTTL,
		Repo:              chatQueries,
		RoomAccess:        room.NewAccess(roomQueries),
		Publisher:         hub,
		Transactor:        chat.NewPgTransactor(pool),
		AuthMW:            authMw,
	})

	dm.RegisterHandlers(mux, dm.Deps{
		Repo:              dmQueries,
		Publisher:         hub,
		Transactor:        dmTransactor,
		AuthMW:            authMw,
		AttachmentSigner:  imageSigner,
		AttachmentTTL:     cfg.UploadConfig.ViewTTL,
		AttachmentCleaner: dmAttachmentCleaner,
	})

	room.RegisterHandlers(mux, room.RoomDeps{
		Repo:      roomQueries,
		Publisher: hub,
		Revoker:   hub,
		AuthMW:    authMw,
	})

	chat.RegisterChatHandlers(wsRouter, chat.ChatHandlerDeps{
		Sender:     sender,
		Registerer: hub,
		Publisher:  hub,
		Authorizer: room.NewRoomAuthorizer(roomQueries),
		RoomSnapshots: []chat.RoomSnapshotProvider{
			voice.NewRoomSnapshotProvider(voiceState),
		},
	})

	dm.RegisterWSHandlers(wsRouter, dm.WSDeps{
		Repo:      dmQueries,
		Sender:    dmSender,
		Publisher: hub,
	})

	recentLeaves := voice.NewRecentLeaves()
	enterAwaySvc := voice.NewEnterAwayService(voiceState, room.NewRoomAuthorizer(roomQueries), hub, voiceTracker)
	leaveAwaySvc := voice.NewLeaveAwayService(voiceState, hub, voiceTracker)
	leaveVoiceSvc := voice.NewLeaveVoiceService(voiceState, hub, recentLeaves, voiceTracker)
	voice.RegisterAwayHandlers(wsRouter, voice.AwayHandlerDeps{
		Enter:      enterAwaySvc,
		Leave:      leaveAwaySvc,
		LeaveVoice: leaveVoiceSvc,
		InstanceID: instanceID,
	})

	voice.RegisterHandlers(mux, voice.VoiceDeps{
		Access:     room.NewAccess(roomQueries),
		Issuer:     issuer,
		LiveKitURL: cfg.LiveKitURL,
		AuthMW:     authMw,
		ApiKey:     cfg.LiveKitAPIKey,
		ApiSecret:  cfg.LiveKitAPISecret,
		State:      voiceState,
		Publisher:  hub,
		Leaves:     recentLeaves,
		Tracker:    voiceTracker,
		Notifier:   voicePushNotifier,
	})
	push.RegisterHandlers(mux, push.HandlerDeps{
		Repo:      pushQueries,
		AuthMW:    authMw,
		Enabled:   cfg.PushConfig.Enabled(),
		PublicKey: cfg.PushConfig.PublicKey,
	})
	tracking.RegisterHandlers(mux, tracking.HandlerDeps{
		Service: trackingSvc,
		AuthMW:  authMw,
	})
	swagger.RegisterHandlers(mux, swagger.HandlerConfig{
		Enabled:  cfg.SwaggerEnabled,
		User:     cfg.SwaggerBasicUser,
		Password: cfg.SwaggerBasicPassword,
	})

	presence.RegisterHandlers(mux, presence.HandlerDeps{
		Service: presenceSvc,
		AuthMW:  authMw,
	})

	finalHandler := httpx.Logger(httpx.EdgeMiddleware(mux, cfg.CORSOrigins, rateLimiter))

	mux.Handle("GET /api/ws", authMw(http.HandlerFunc(wsHandler.ServeHTTP)))

	server := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           finalHandler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		log.Printf("Servidor rodando na porta :%s", cfg.Port)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	select {
	case sig := <-sigCh:
		log.Printf("Sinal de encerramento recebido: %s. Iniciando graceful shutdown...", sig)
	case err := <-serverErr:
		log.Fatalf("Erro fatal ao iniciar servidor HTTP: %v", err)
	}

	stop()

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer shutdownCancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("Erro durante HTTP Server Shutdown: %v", err)
	}

	if mailDispatcher != nil {
		mailDispatcher.Close(shutdownCtx)
	}
	if pushDispatcher != nil {
		pushDispatcher.Close(shutdownCtx)
	}

	if err := hub.Shutdown(shutdownCtx); err != nil {
		log.Printf("Erro durante drenagem do Hub de WebSockets: %v", err)
	}

	if err := hub.WaitConnectionClosedHooks(shutdownCtx); err != nil {
		log.Printf("Erro aguardando liberação de ausentes no encerramento: %v", err)
	}

	if !waitGroupWithTimeout(&bgWg, backgroundShutdownTimeout) {
		log.Printf("Tarefas em segundo plano não encerraram em %s; finalizando mesmo assim.", backgroundShutdownTimeout)
		return
	}
	log.Println("Processo finalizado com sucesso.")
}

func validateBootConfig(cfg *config.Config) error {
	if err := cfg.ValidateEnvironment(); err != nil {
		return err
	}
	if err := cfg.ValidateKeyValue(); err != nil {
		return err
	}
	if err := cfg.ValidateSessionRevalidateInterval(); err != nil {
		return err
	}
	if err := cfg.ValidateSessionTTL(); err != nil {
		return err
	}
	if err := cfg.ValidateDurations(); err != nil {
		return err
	}
	if err := cfg.ValidateSwagger(); err != nil {
		return err
	}
	if err := cfg.UploadConfig.Validate(); err != nil {
		return err
	}
	if err := cfg.PushConfig.Validate(); err != nil {
		return err
	}
	if !cfg.IsProduction() {
		return nil
	}
	return cfg.ValidateMail()
}

func cleanupExpiredSessions(ctx context.Context, queries *auth.Queries) {
	ticker := time.NewTicker(time.Hour * 24)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := queries.CleanupExpiredSessions(context.Background()); err != nil {
				log.Printf("erro ao limpar sessões expiradas: %v", err)
			}
		}
	}
}

func cleanupExpiredPasswordResetTokens(ctx context.Context, queries *auth.Queries) {
	ticker := time.NewTicker(time.Hour * 24)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := queries.CleanupExpiredPasswordResetTokens(context.Background()); err != nil {
				log.Printf("erro ao limpar tokens de recuperação expirados: %v", err)
			}
		}
	}
}

type presenceStats struct {
	*auth.Queries
}

func (s *presenceStats) ListUsers(ctx context.Context) ([]realtime.UserPresence, error) {
	rows, err := s.Queries.ListUsers(ctx)
	if err != nil {
		return nil, err
	}

	users := make([]realtime.UserPresence, len(rows))
	for i, r := range rows {
		users[i] = realtime.UserPresence{UserID: r.ID, Username: r.Username, DisplayName: r.DisplayName, AvatarURL: profile.AvatarURL(r.ID, r.AvatarKey, r.AvatarVersion), StatusText: r.StatusText}
	}
	return users, nil
}

type sessionLiveness struct {
	queries *auth.Queries
}

func (l sessionLiveness) ActiveSessionIDs(ctx context.Context, ids []uuid.UUID) ([]uuid.UUID, error) {
	return l.queries.ListActiveSessionIDs(ctx, ids)
}

type sessionRevalidator struct {
	authenticator *auth.SessionAuthenticator
}

func newAuthMiddleware(sessionAuth *auth.SessionAuthenticator) func(http.Handler) http.Handler {
	return httpx.Auth(func(ctx context.Context, raw string) (httpx.UserClaims, error) {
		session, err := sessionAuth.AuthenticateSession(ctx, raw)
		if err != nil {
			return httpx.UserClaims{}, err
		}

		return httpx.UserClaims{
			UserID:    session.UserID,
			Username:  session.Username,
			Role:      session.Role,
			SessionID: session.ID,
			ExpiresAt: session.ExpiresAt,
			Refreshed: session.Refreshed,
		}, nil
	}, httpx.WithSessionRefresher(func(w http.ResponseWriter, claims httpx.UserClaims) {
		auth.SetSessionCookie(w, claims.SessionID, claims.ExpiresAt)
	}))
}

func (r sessionRevalidator) RevalidateSession(ctx context.Context, sessionID uuid.UUID) (time.Time, error) {
	claims, err := r.authenticator.AuthenticateSession(ctx, sessionID.String())
	if err == nil {
		return claims.ExpiresAt, nil
	}
	if auth.IsSessionInvalid(err) {
		return time.Time{}, realtime.ErrSessionInvalid(err)
	}
	return time.Time{}, err
}

func logClientIPSource(header string) {
	if header == "" {
		log.Printf("Rate limit identifica o cliente pelo endereço da conexão (CLIENT_IP_HEADER vazio)")
		return
	}
	log.Printf("Rate limit identifica o cliente pelo header %s", header)
}

func logKeyValueStartup(ctx context.Context, client *redis.Client, prefix string) bool {
	version, err := keyvalue.ServerVersion(ctx, client)
	if err != nil {
		log.Printf("kv.unreachable_at_startup level=error err=%q", err)
		return false
	}

	log.Printf("kv.connected server_version=%s prefix=%s pool_size=%d", version, prefix, client.Options().PoolSize)
	return true
}

type pushRoomReader struct {
	queries *room.Queries
}

func (r pushRoomReader) GetRoomInfo(ctx context.Context, roomID uuid.UUID) (push.RoomInfo, error) {
	row, err := r.queries.GetRoomByID(ctx, roomID)
	if err != nil {
		return push.RoomInfo{}, err
	}
	return push.RoomInfo{
		Name:      row.Name,
		StaffOnly: row.StaffOnly,
		HasVoice:  row.HasVoice,
	}, nil
}

type pushVoiceReader struct {
	state voice.VoiceRoomState
}

func (r pushVoiceReader) ActiveUserIDs(ctx context.Context, roomID uuid.UUID) ([]uuid.UUID, error) {
	snap, err := r.state.Snapshot(ctx, roomID)
	if err != nil {
		return nil, err
	}
	seen := make(map[uuid.UUID]struct{}, len(snap.Participants))
	ids := make([]uuid.UUID, 0, len(snap.Participants))
	for _, p := range snap.Participants {
		id, parseErr := uuid.Parse(p.UserID)
		if parseErr != nil {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids, nil
}

type chatPushAdapter struct {
	dispatcher *push.Dispatcher
}

func (a chatPushAdapter) NotifyMessage(event chat.MessagePushEvent) {
	body := event.Username + ": " + event.Content
	if event.Content == "" {
		body = event.Username + " enviou um anexo"
	}
	a.dispatcher.Enqueue(push.Job{
		Kind:     push.KindChat,
		RoomID:   event.RoomID,
		SenderID: event.SenderID,
		Body:     body,
	})
}

type voicePushAdapter struct {
	dispatcher *push.Dispatcher
}

func (a voicePushAdapter) NotifyVoiceJoin(event voice.VoiceJoinPushEvent) {
	a.dispatcher.Enqueue(push.Job{
		Kind:     push.KindVoice,
		RoomID:   event.RoomID,
		SenderID: event.UserID,
		Body:     event.Username + " entrou na chamada",
	})
}
