package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"driver_server_settings/internal/config"
	"driver_server_settings/internal/domain"
)

type HandlerFunc[Request any, Response any] func(ctx context.Context, request Request) (Response, error)

func Bind[Request any, Response any](cfg *config.Config, handler HandlerFunc[Request, Response]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, cfg.HTTP.MaxBodyBytes))
		decoder.DisallowUnknownFields()

		var request Request
		err := decoder.Decode(&request)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), cfg.HTTP.RequestTimeout)
		defer cancel()
		ctx = withRequestHeaders(ctx, r.Header)

		requestID := RequestID(ctx)
		w.Header().Set("X-Request-ID", requestID)

		response, err := handler(ctx, request)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
				writeError(w, http.StatusGatewayTimeout, "request timeout")
				return
			}

			writeHandlerError(w, err)
			return
		}

		ctxErr := ctx.Err()
		if ctxErr != nil {
			writeError(w, http.StatusGatewayTimeout, "request timeout")
			return
		}

		writeJSON(w, http.StatusOK, response)
	}
}

type contextKey string

const requestIDKey contextKey = "request-id"

func withRequestHeaders(ctx context.Context, header http.Header) context.Context {
	requestID := header.Get("X-Request-ID")
	if requestID == "" {
		requestID = uuid.NewString()
	}

	return context.WithValue(ctx, requestIDKey, requestID)
}

func RequestID(ctx context.Context) string {
	requestID, _ := ctx.Value(requestIDKey).(string)
	return requestID
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeHandlerError(w http.ResponseWriter, err error) {
	if errors.Is(err, domain.ErrInvalidSettings) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeError(w, http.StatusInternalServerError, err.Error())
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
