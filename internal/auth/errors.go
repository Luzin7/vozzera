package auth

import (
	"errors"
	"net/http"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
)

func ErrInvalidInviteCode() error {
	return httpx.Errorf(http.StatusForbidden, "Código de convite inválido")
}

func ErrInvalidSessionID() error {
	return httpx.Errorf(http.StatusUnauthorized, "ID de sessão inválido")
}

func ErrInvalidUsername() error {
	return httpx.Errorf(http.StatusBadRequest, "Username deve ter entre 3 e 50 caracteres")
}

func ErrUsernameTooLong() error {
	return httpx.Errorf(http.StatusBadRequest, "Username inválido")
}

func ErrInvalidPassword() error {
	return httpx.Errorf(http.StatusBadRequest, "Senha deve ter entre 8 e 72 caracteres")
}

func ErrPasswordTooLong() error {
	return httpx.Errorf(http.StatusBadRequest, "Senha inválida")
}

func ErrHashPassword(err error) error {
	return httpx.Wrapf(http.StatusInternalServerError, "Erro ao processar senha", err)
}

func ErrUsernameTaken(err error) error {
	return httpx.Wrapf(http.StatusConflict, "Username já está em uso", err)
}

func ErrCreateUser(err error) error {
	return httpx.Wrapf(http.StatusInternalServerError, "Erro ao criar usuário", err)
}

func ErrInvalidCredentials() error {
	return httpx.Errorf(http.StatusUnauthorized, "Credenciais inválidas")
}

func ErrCreateSession(err error) error {
	return httpx.Wrapf(http.StatusInternalServerError, "Erro ao criar sessão", err)
}

func ErrSessionExpired() error {
	return httpx.Errorf(http.StatusUnauthorized, "Sessão expirada")
}

type SessionInvalidError struct {
	Err error
}

func (e *SessionInvalidError) Error() string {
	return e.Err.Error()
}

func (e *SessionInvalidError) Unwrap() error {
	return e.Err
}

func (e *SessionInvalidError) IsSessionInvalid() bool {
	return true
}

func ErrSessionInvalid(cause error) error {
	return &SessionInvalidError{
		Err: httpx.Wrapf(http.StatusUnauthorized, "Sessão expirada", cause),
	}
}

func IsSessionInvalid(err error) bool {
	var target *SessionInvalidError
	return errors.As(err, &target)
}

func ErrTouchSession(err error) error {
	return httpx.Wrapf(http.StatusInternalServerError, "Erro ao atualizar sessão", err)
}

func ErrGetUser(err error) error {
	return httpx.Wrapf(http.StatusInternalServerError, "Erro ao buscar usuário", err)
}

func ErrUserNotFound() error {
	return httpx.Errorf(http.StatusUnauthorized, "Usuário não encontrado")
}

func ErrRevokeSession(err error) error {
	return httpx.Wrapf(http.StatusInternalServerError, "Erro ao revogar sessão", err)
}

func ErrInvalidEmail() error {
	return httpx.Errorf(http.StatusBadRequest, "Email inválido")
}

func ErrEmailTaken() error {
	return httpx.Errorf(http.StatusConflict, "Email já está em uso")
}

func ErrUpdateEmail(err error) error {
	return httpx.Wrapf(http.StatusInternalServerError, "Erro ao atualizar email", err)
}

func ErrInvalidResetToken() error {
	return httpx.Errorf(http.StatusBadRequest, "Token inválido ou expirado")
}

func ErrCreateResetToken(err error) error {
	return httpx.Wrapf(http.StatusInternalServerError, "Erro ao gerar token de recuperação", err)
}

func ErrResetPassword(err error) error {
	return httpx.Wrapf(http.StatusInternalServerError, "Erro ao redefinir senha", err)
}

func ErrInvalidTimezone() error {
	return httpx.Errorf(http.StatusBadRequest, "Fuso horário inválido")
}
