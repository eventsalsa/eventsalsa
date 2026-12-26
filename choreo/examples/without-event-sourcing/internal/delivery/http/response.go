package http

import (
	"encoding/json"
	"errors"
	"net/http"

	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/public"
)

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		http.Error(w, "encode error", http.StatusInternalServerError)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeDomainError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, public.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, public.ErrInvalidCommand):
		writeError(w, http.StatusBadRequest, "invalid request")
	case errors.Is(err, public.ErrConflict):
		writeError(w, http.StatusUnprocessableEntity, "request rejected")
	default:
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}
