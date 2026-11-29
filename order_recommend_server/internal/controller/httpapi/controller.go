package httpapi

import (
	"encoding/json"
	"net/http"

	"personal-ai-assistant/internal/usecase"
)

// Controller — HTTP-адаптер. Он только переводит HTTP-запрос в вызов
// usecase и обратно. Бизнес-логики здесь нет.
type Controller struct {
	replay *usecase.Replay
}

func New(replay *usecase.Replay) *Controller {
	return &Controller{replay: replay}
}

func (c *Controller) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", c.health)
	mux.HandleFunc("POST /api/replay", c.replayShift)
	return mux
}

func (c *Controller) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type replayRequest struct {
	ShiftID int `json:"shiftId"`
	Limit   int `json:"limit"`
}

type replayResponse struct {
	Stats usecase.Stats `json:"stats"`
}

func (c *Controller) replayShift(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)

	var request replayRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if request.ShiftID <= 0 {
		writeError(w, http.StatusBadRequest, "shiftId is required")
		return
	}
	if request.Limit < 0 {
		writeError(w, http.StatusBadRequest, "limit must be >= 0")
		return
	}

	stats, err := c.replay.Run(r.Context(), request.ShiftID, request.Limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, replayResponse{Stats: stats})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
