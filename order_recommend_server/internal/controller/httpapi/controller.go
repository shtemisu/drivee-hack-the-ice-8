package httpapi

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"personal-ai-assistant/internal/usecase"
)

// Controller — HTTP-адаптер. Он только переводит HTTP-запрос в вызов
// usecase и обратно. Бизнес-логики здесь нет.
type Controller struct {
	replay         *usecase.Replay
	simulationsDir string
}

// New создаёт HTTP-контроллер. simulationsDir — каталог с JSON,
// которые выгружает analysis/scripts/06_export_simulation.py.
// Пустой каталог отключает /api/shifts.
func New(replay *usecase.Replay, simulationsDir string) *Controller {
	return &Controller{replay: replay, simulationsDir: simulationsDir}
}

func (c *Controller) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", c.health)
	mux.HandleFunc("POST /api/replay", c.replayShift)
	mux.HandleFunc("GET /api/shifts", c.listShifts)
	mux.HandleFunc("GET /api/shifts/{shiftID}/simulation", c.shiftSimulation)
	return mux
}

func (c *Controller) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// listShifts отдаёт index.json, который подготовил экспорт симуляций.
func (c *Controller) listShifts(w http.ResponseWriter, r *http.Request) {
	c.serveSimulationFile(w, "index.json")
}

// shiftSimulation отдаёт готовый ShiftSimulation JSON для смены.
func (c *Controller) shiftSimulation(w http.ResponseWriter, r *http.Request) {
	shiftID, err := strconv.Atoi(r.PathValue("shiftID"))
	if err != nil || shiftID <= 0 {
		writeError(w, http.StatusBadRequest, "shiftID must be a positive number")
		return
	}
	c.serveSimulationFile(w, strconv.Itoa(shiftID)+".json")
}

func (c *Controller) serveSimulationFile(w http.ResponseWriter, name string) {
	if c.simulationsDir == "" {
		writeError(w, http.StatusNotFound, "simulations are not configured")
		return
	}

	path := filepath.Join(c.simulationsDir, name)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		writeError(w, http.StatusNotFound, "simulation not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "read simulation: "+err.Error())
		return
	}
	if !json.Valid(data) {
		writeError(w, http.StatusInternalServerError, "simulation is not valid json")
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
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
