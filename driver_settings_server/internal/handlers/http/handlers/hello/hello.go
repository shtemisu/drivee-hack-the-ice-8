package hello

import (
	"context"

	"driver_server_settings/internal/infrastructure/server"
)

type helloRequest struct {
	Name string `json:"name"`
}

type helloResponse struct {
	Message   string `json:"message"`
	RequestID string `json:"requestId,omitempty"`
}

func (h *Handler) Hello(ctx context.Context, request helloRequest) (helloResponse, error) {
	message, err := h.helloService.Hello(ctx, request.Name)
	if err != nil {
		return helloResponse{}, err
	}

	response := helloResponse{
		Message:   message,
		RequestID: server.RequestID(ctx),
	}
	return response, nil
}
