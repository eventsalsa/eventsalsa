package http

import (
	"encoding/json"
	"errors"
	stdhttp "net/http"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/cqrs/command"
)

func decodeJSON(w stdhttp.ResponseWriter, r *stdhttp.Request, dst any) bool {
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		stdhttp.Error(w, err.Error(), stdhttp.StatusBadRequest)
		return false
	}
	return true
}

func writeJSON(w stdhttp.ResponseWriter, status int, payload any) {
	body, err := json.Marshal(payload)
	if err != nil {
		stdhttp.Error(w, err.Error(), stdhttp.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, writeErr := w.Write(body); writeErr != nil {
		stdhttp.Error(w, writeErr.Error(), stdhttp.StatusInternalServerError)
	}
}

func writeCommandResponse(w stdhttp.ResponseWriter, err error, okStatus int) {
	if err == nil {
		w.WriteHeader(okStatus)
		return
	}
	if command.IsRejected(err) {
		stdhttp.Error(w, err.Error(), stdhttp.StatusUnprocessableEntity)
		return
	}
	stdhttp.Error(w, err.Error(), stdhttp.StatusInternalServerError)
}

func writeQueryError(w stdhttp.ResponseWriter, err error) {
	status := stdhttp.StatusInternalServerError
	if errors.Is(err, pgx.ErrNoRows) {
		status = stdhttp.StatusNotFound
	}
	stdhttp.Error(w, err.Error(), status)
}
