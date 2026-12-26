package http

import (
	"encoding/json"
	"errors"
	"log"
	stdhttp "net/http"

	orderingpublic "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public"
	"eventsalsa.dev/cqrs/command"
)

func decodeJSON(w stdhttp.ResponseWriter, r *stdhttp.Request, dst any) bool {
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		stdhttp.Error(w, "invalid request body", stdhttp.StatusBadRequest)
		return false
	}
	return true
}

func writeJSON(w stdhttp.ResponseWriter, status int, payload any) {
	body, err := json.Marshal(payload)
	if err != nil {
		stdhttp.Error(w, "internal server error", stdhttp.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, writeErr := w.Write(body); writeErr != nil {
		log.Printf("http delivery write response: %v", writeErr)
	}
}

func writeCommandResponse(w stdhttp.ResponseWriter, err error, okStatus int) {
	if err == nil {
		w.WriteHeader(okStatus)
		return
	}
	if command.IsRejected(err) {
		stdhttp.Error(w, "command rejected", stdhttp.StatusUnprocessableEntity)
		return
	}
	stdhttp.Error(w, "internal server error", stdhttp.StatusInternalServerError)
}

func writeQueryError(w stdhttp.ResponseWriter, err error) {
	if errors.Is(err, orderingpublic.ErrOrderNotFound) {
		stdhttp.Error(w, "order not found", stdhttp.StatusNotFound)
		return
	}
	stdhttp.Error(w, "internal server error", stdhttp.StatusInternalServerError)
}
