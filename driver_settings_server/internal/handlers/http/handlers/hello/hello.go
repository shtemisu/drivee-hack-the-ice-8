package hello

import (
	"context"
)

type helloRequest struct {
	Name string `json:"name"`
}

type helloResponse struct {
	Message string `json:"message"`
}

func (h *Handler) Hello(ctx context.Context, request helloRequest) (helloResponse, error) {
	message, err := h.helloService.Hello(ctx, request.Name)
	if err != nil {
		return helloResponse{}, err
	}

	return helloResponse{Message: message}, nil
}
