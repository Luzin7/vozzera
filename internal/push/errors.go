package push

import (
	"net/http"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
)

var (
	ErrInvalidEndpoint     = httpx.Errorf(http.StatusBadRequest, "Endpoint de push inválido")
	ErrInvalidSubscription = httpx.Errorf(http.StatusBadRequest, "Assinatura de push inválida")
	ErrInvalidPayload      = httpx.Errorf(http.StatusBadRequest, "Payload inválido")
	ErrPushDisabled        = httpx.Errorf(http.StatusServiceUnavailable, "Notificações push desabilitadas")
)

func ErrSaveSubscription(err error) error {
	return httpx.Wrapf(http.StatusInternalServerError, "Erro ao salvar assinatura de push", err)
}

func ErrDeleteSubscription(err error) error {
	return httpx.Wrapf(http.StatusInternalServerError, "Erro ao remover assinatura de push", err)
}
