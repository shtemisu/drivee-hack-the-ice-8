package httpapi

import (
	"encoding/csv"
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
	logPath        string
	resetLog       func() error
}

// SetLogReset позволяет очистить log.csv перед новым прогоном смены.
func (c *Controller) SetLogReset(reset func() error) {
	c.resetLog = reset
}

// New создаёт HTTP-контроллер. simulationsDir — каталог с JSON,
// которые выгружает analysis/scripts/06_export_simulation.py.
// Пустой каталог отключает /api/shifts. logPath — тот же log.csv,
// который пишет recorder; пустой путь отключает /api/log.
func New(replay *usecase.Replay, simulationsDir string, logPath ...string) *Controller {
	path := ""
	if len(logPath) > 0 {
		path = logPath[0]
	}
	return &Controller{replay: replay, simulationsDir: simulationsDir, logPath: path}
}

func (c *Controller) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", c.health)
	mux.HandleFunc("POST /api/replay", c.replayShift)
	mux.HandleFunc("GET /api/shifts", c.listShifts)
	mux.HandleFunc("GET /api/shifts/{shiftID}/simulation", c.shiftSimulation)
	mux.HandleFunc("GET /api/log", c.logEntries)
	mux.HandleFunc("POST /api/log/reset", c.resetLogEntries)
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

type logEntry struct {
	TS      string `json:"ts"`
	Speaker string `json:"speaker"`
	OrderID int    `json:"orderId"`
	Action  string `json:"action"`
	Bid     int    `json:"bid"`
	Text    string `json:"text"`
	RealTS  string `json:"realTs"`
}

type logResponse struct {
	Entries []logEntry `json:"entries"`
}

// logEntries отдаёт хвост log.csv для панели логов на фронте.
// Файл читается без блокировки recorder: недописанная последняя строка
// просто пропускается, следующий poll её доберёт.
func (c *Controller) logEntries(w http.ResponseWriter, r *http.Request) {
	entries := make([]logEntry, 0)
	if c.logPath != "" {
		file, err := os.Open(c.logPath)
		if err == nil {
			defer file.Close()
			reader := csv.NewReader(file)
			reader.FieldsPerRecord = -1
			rows, readErr := reader.ReadAll()
			if readErr != nil && len(rows) == 0 {
				writeError(w, http.StatusInternalServerError, "read log: "+readErr.Error())
				return
			}
			for _, row := range rows {
				if len(row) < 7 {
					continue
				}
				// Пропускаем заголовок и недописанные строки.
				orderID, _ := strconv.Atoi(row[2])
				bid, _ := strconv.Atoi(row[4])
				if row[0] == "ts" && row[1] == "speaker" {
					continue
				}
				entries = append(entries, logEntry{
					TS:      row[0],
					Speaker: row[1],
					OrderID: orderID,
					Action:  row[3],
					Bid:     bid,
					Text:    row[5],
					RealTS:  row[6],
				})
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			writeError(w, http.StatusInternalServerError, "open log: "+err.Error())
			return
		}
	}

	limit := 500
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value > 0 {
			limit = value
		}
	}
	if limit > 5000 {
		limit = 5000
	}
	if len(entries) > limit {
		entries = entries[len(entries)-limit:]
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, logResponse{Entries: entries})
}

func (c *Controller) resetLogEntries(w http.ResponseWriter, r *http.Request) {
	if c.resetLog == nil {
		writeError(w, http.StatusNotFound, "log reset is not configured")
		return
	}
	if err := c.resetLog(); err != nil {
		writeError(w, http.StatusInternalServerError, "reset log: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
