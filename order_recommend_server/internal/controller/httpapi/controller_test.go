package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestListShifts(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "index.json", `[{"shiftId":40792}]`)

	rec := get(t, New(nil, dir).Handler(), "/api/shifts")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `[{"shiftId":40792}]` {
		t.Fatalf("body = %q", got)
	}
	if got := rec.Header().Get("Content-Type"); !strings.Contains(got, "application/json") {
		t.Fatalf("content-type = %q", got)
	}
}

func TestShiftSimulation(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "40792.json", `{"shiftId":40792}`)

	rec := get(t, New(nil, dir).Handler(), "/api/shifts/40792/simulation")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"shiftId":40792}` {
		t.Fatalf("body = %q", got)
	}
}

func TestShiftSimulationNotFound(t *testing.T) {
	rec := get(t, New(nil, t.TempDir()).Handler(), "/api/shifts/999/simulation")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body=%s", rec.Code, rec.Body.String())
	}
}

func TestShiftSimulationRejectsBadID(t *testing.T) {
	rec := get(t, New(nil, t.TempDir()).Handler(), "/api/shifts/abc/simulation")

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
}

func TestShiftSimulationRejectsBrokenJSON(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "40792.json", `{`)

	rec := get(t, New(nil, dir).Handler(), "/api/shifts/40792/simulation")

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500; body=%s", rec.Code, rec.Body.String())
	}
}

func TestListShiftsNotConfigured(t *testing.T) {
	rec := get(t, New(nil, "").Handler(), "/api/shifts")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body=%s", rec.Code, rec.Body.String())
	}
}

func TestLogEntries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "log.csv")
	writeFile(t, dir, "log.csv",
		"ts,speaker,order_id,action,bid,text,real_ts\n"+
			"2025-12-01 00:00:14,assistant,1644959,recommend,200,\"Бери: 1.0 км, 200 ₽\",2026-12-03 18:55:41.469\n")

	rec := get(t, New(nil, "", path).Handler(), "/api/log")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var response logResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(response.Entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(response.Entries))
	}
	entry := response.Entries[0]
	if entry.OrderID != 1644959 || entry.Action != "recommend" || entry.Bid != 200 {
		t.Fatalf("entry = %+v", entry)
	}
	if entry.Text != "Бери: 1.0 км, 200 ₽" {
		t.Fatalf("text = %q", entry.Text)
	}
}

func TestLogEntriesMissingFile(t *testing.T) {
	rec := get(t, New(nil, "", filepath.Join(t.TempDir(), "missing.csv")).Handler(), "/api/log")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"entries":[]}` {
		t.Fatalf("body = %q", got)
	}
}

func writeFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, handler http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}
