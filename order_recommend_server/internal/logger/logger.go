package logger

import (
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"
)

type SpeakerType string
type ActionType string
type DefaultCSVPath string

const (
	SpeakerDriver    SpeakerType = "driver"
	SpeakerAssistant SpeakerType = "assistant"

	Announce  ActionType = "announce"
	Recommend ActionType = "recommend"
	Info      ActionType = "info"
	Command   ActionType = "command"

	DefaultPath DefaultCSVPath = "output/log.csv"
)

const dateTimeMilli = "2006-01-02 15:04:05.000"

type Logger struct {
	mu   sync.Mutex
	path string
}

type LogFormat struct {
	TS      time.Time
	Speaker SpeakerType
	OrderID uint
	Action  ActionType
	BID     uint
	Text    string
	RealTS  time.Time
}

func NewLogger(path string) *Logger {
	if path == "" {
		path = "log.csv"
	}
	return &Logger{
		path: path,
	}
}

func (l *Logger) GetInfo(ctx context.Context /*тут должны быть данные которые надо будет записывать в log format*/) (*LogFormat, error) {
	return &LogFormat{}, nil
}

func (l *Logger) CreateCSVFile() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	file, err := os.Create(l.path)
	if err != nil {
		return fmt.Errorf("failed to create file: %w", err)
	}
	defer file.Close()

	writer := csv.NewWriter(file)
	headers := []string{"ts", "speaker", "order_id", "action", "bid", "text", "real_ts"}

	if err := writer.Write(headers); err != nil {
		return fmt.Errorf("failed to write headers: %w", err)
	}

	writer.Flush()
	return writer.Error()
}

func (l *Logger) WriteInCSV(log *LogFormat) error {
	if log == nil {
		return fmt.Errorf("log entry cannot be nil")
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	file, err := os.OpenFile(l.path, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("failed to open file: %w", err)
	}
	defer file.Close()

	writer := csv.NewWriter(file)

	record := []string{
		log.TS.Format(dateTimeMilli),
		string(log.Speaker),
		strconv.FormatUint(uint64(log.OrderID), 10),
		string(log.Action),
		strconv.FormatUint(uint64(log.BID), 10),
		log.Text,
		log.RealTS.Format(dateTimeMilli),
	}

	if err := writer.Write(record); err != nil {
		return fmt.Errorf("failed to write record: %w", err)
	}

	writer.Flush()
	return writer.Error()
}
