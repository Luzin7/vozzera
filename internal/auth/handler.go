package auth

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
)

type RegisterRequest struct {
	Username   string `json:"username"`
	Password   string `json:"password"`
	Email      string `json:"email"`
	InviteCode string `json:"invite_code"`
	Timezone   string `json:"timezone"`
}

type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type RequestPasswordResetRequest struct {
	Email string `json:"email"`
}

type ResetPasswordRequest struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

type UpdateEmailRequest struct {
	Email string `json:"email"`
}

type UpdateProfileRequest struct {
	DisplayName *string `json:"display_name"`
	Bio         *string `json:"bio"`
	StatusText  *string `json:"status_text"`
}

func (r UpdateProfileRequest) HasFields() bool {
	return r.DisplayName != nil || r.Bio != nil || r.StatusText != nil
}

type AuthDeps struct {
	Repo             Repository
	Transactor       Transactor
	InviteCode       string
	SessionTTL       time.Duration
	PasswordResetTTL time.Duration
	AppURL           string
	Mailer           MailSender
	Revoker          SessionRevoker
	ProfileNotifier  ProfileNotifier
	UserObserver     UserObserver
	AuthMW           func(http.Handler) http.Handler
}

type Handler struct {
	register             *RegisterService
	login                *LoginService
	me                   *MeService
	logout               *LogoutService
	profileNotifier      ProfileNotifier
	updateProfile        *UpdateProfileService
	updateEmail          *UpdateEmailService
	requestPasswordReset *RequestPasswordResetService
	resetPassword        *ResetPasswordService
}

func RegisterHandlers(mux *http.ServeMux, deps AuthDeps) {
	h := &Handler{
		profileNotifier:      deps.ProfileNotifier,
		register:             NewRegisterService(deps.Repo, deps.InviteCode, deps.UserObserver),
		login:                NewLoginService(deps.Repo, deps.SessionTTL),
		me:                   NewMeService(deps.Repo),
		logout:               NewLogoutService(deps.Repo, deps.Revoker),
		updateProfile:        NewUpdateProfileService(deps.Repo),
		updateEmail:          NewUpdateEmailService(deps.Repo),
		requestPasswordReset: NewRequestPasswordResetService(deps.Repo, deps.Mailer, deps.AppURL, deps.PasswordResetTTL),
		resetPassword:        NewResetPasswordService(deps.Transactor, deps.Revoker),
	}

	mux.HandleFunc("POST /api/register", h.handleRegister)
	mux.HandleFunc("POST /api/login", h.handleLogin)
	mux.Handle("POST /api/logout", deps.AuthMW(http.HandlerFunc(h.handleLogout)))
	mux.Handle("GET /api/me", deps.AuthMW(http.HandlerFunc(h.handleMe)))
	mux.Handle("PATCH /api/me", deps.AuthMW(http.HandlerFunc(h.handleUpdateMe)))
	mux.HandleFunc("POST /api/forgot-password", h.handleRequestPasswordReset)
	mux.HandleFunc("POST /api/reset-password", h.handleResetPassword)
}

func (h *Handler) handleRegister(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)

	var req RegisterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Payload inválido", http.StatusBadRequest)
		return
	}

	out, err := h.register.Execute(r.Context(), RegisterInput{
		Username:   req.Username,
		Password:   req.Password,
		Email:      req.Email,
		InviteCode: req.InviteCode,
		Timezone:   req.Timezone,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	httpx.WriteJSON(w, http.StatusCreated, RegisterPresenter(out))
}

func (h *Handler) handleLogin(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)

	var req LoginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Payload inválido", http.StatusBadRequest)
		return
	}

	out, err := h.login.Execute(r.Context(), LoginInput{
		Username: req.Username,
		Password: req.Password,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	setSessionCookie(w, out.SessionID, out.ExpiresAt)

	httpx.WriteJSON(w, http.StatusOK, LoginPresenter(out))
}

func (h *Handler) handleMe(w http.ResponseWriter, r *http.Request) {
	claims, ok := httpx.UserFromContext(r.Context())
	if !ok {
		http.Error(w, "Não autenticado", http.StatusUnauthorized)
		return
	}

	out, err := h.me.Execute(r.Context(), MeInput{UserID: claims.UserID})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, MePresenter(out))
}

func (h *Handler) handleUpdateMe(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)

	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Payload inválido", http.StatusBadRequest)
		return
	}
	var req UpdateEmailRequest
	var profileReq UpdateProfileRequest
	if json.Unmarshal(body, &req) != nil || json.Unmarshal(body, &profileReq) != nil {
		http.Error(w, "Payload inválido", http.StatusBadRequest)
		return
	}

	claims, ok := httpx.UserFromContext(r.Context())
	if !ok {
		http.Error(w, "Não autenticado", http.StatusUnauthorized)
		return
	}

	if profileReq.HasFields() {
		if req.Email != "" {
			http.Error(w, "Payload inválido", http.StatusBadRequest)
			return
		}
		profile, err := h.updateProfile.Execute(r.Context(), UpdateProfileInput{UserID: claims.UserID, DisplayName: profileReq.DisplayName, Bio: profileReq.Bio, StatusText: profileReq.StatusText})
		if err != nil {
			httpx.WriteError(w, err)
			return
		}
		if profile.Changed {
			notifyProfile(r.Context(), h.profileNotifier, claims.UserID)
		}
		httpx.WriteJSON(w, http.StatusOK, profile)
		return
	}

	out, err := h.updateEmail.Execute(r.Context(), UpdateEmailInput{
		UserID: claims.UserID,
		Email:  req.Email,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, UpdateEmailPresenter(out))
}

func (h *Handler) handleLogout(w http.ResponseWriter, r *http.Request) {
	claims, ok := httpx.UserFromContext(r.Context())
	if !ok {
		http.Error(w, "Não autenticado", http.StatusUnauthorized)
		return
	}

	if err := h.logout.Execute(r.Context(), LogoutInput{SessionID: claims.SessionID}); err != nil {
		httpx.WriteError(w, err)
		return
	}

	clearSessionCookies(w)

	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) handleRequestPasswordReset(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)

	var req RequestPasswordResetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Payload inválido", http.StatusBadRequest)
		return
	}

	if _, err := h.requestPasswordReset.Execute(r.Context(), RequestPasswordResetInput{
		Email: req.Email,
	}); err != nil {
		httpx.WriteError(w, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, RequestPasswordResetPresenter(RequestPasswordResetOutput{}))
}

func (h *Handler) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)

	var req ResetPasswordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Payload inválido", http.StatusBadRequest)
		return
	}

	if _, err := h.resetPassword.Execute(r.Context(), ResetPasswordInput{
		Token:    req.Token,
		Password: req.Password,
	}); err != nil {
		httpx.WriteError(w, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, ResetPasswordPresenter(ResetPasswordOutput{}))
}
