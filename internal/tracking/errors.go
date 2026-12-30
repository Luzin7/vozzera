package tracking

import (
	"errors"
	"net/http"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
)

var (
	ErrInvalidParticipantID  = errors.New("identidade de participante não é UUID válido")
	ErrMissingRoomSID        = errors.New("livekit_room_sid ausente")
	ErrMissingParticipantSID = errors.New("livekit_participant_sid ausente")
)

func ErrInvalidTimezone() error {
	return httpx.Errorf(http.StatusBadRequest, "Fuso horário inválido")
}

func ErrInvalidPlatform() error {
	return httpx.Errorf(http.StatusBadRequest, "Plataforma inválida")
}

func ErrUpdateTimezone(err error) error {
	return httpx.Wrapf(http.StatusInternalServerError, "Erro ao atualizar fuso horário", err)
}

func ErrRecordActivity(err error) error {
	return httpx.Wrapf(http.StatusInternalServerError, "Erro ao registrar atividade", err)
}
