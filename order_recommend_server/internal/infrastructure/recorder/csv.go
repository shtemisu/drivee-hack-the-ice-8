package recorder

import (
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"personal-ai-assistant/internal/domain"
	"personal-ai-assistant/internal/usecase"
)

const (
	dateTime      = "2006-01-02 15:04:05"
	dateTimeMilli = "2006-01-02 15:04:05.000"
)

type CSV struct {
	mu   sync.Mutex
	path string
}

func NewCSV(path string) (*CSV, error) {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create log dir: %w", err)
		}
	}

	file, err := os.Create(path)
	if err != nil {
		return nil, fmt.Errorf("create log file: %w", err)
	}
	defer file.Close()

	writer := csv.NewWriter(file)
	header := []string{"ts", "speaker", "order_id", "action", "bid", "text", "real_ts"}
	if err := writer.Write(header); err != nil {
		return nil, fmt.Errorf("write log header: %w", err)
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, fmt.Errorf("flush log header: %w", err)
	}

	return &CSV{path: path}, nil
}

// Reset очищает лог перед новым прогоном смены.
func (c *CSV) Reset() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	file, err := os.Create(c.path)
	if err != nil {
		return fmt.Errorf("reset log file: %w", err)
	}
	defer file.Close()

	writer := csv.NewWriter(file)
	if err := writer.Write([]string{"ts", "speaker", "order_id", "action", "bid", "text", "real_ts"}); err != nil {
		return fmt.Errorf("write log header: %w", err)
	}
	writer.Flush()
	return writer.Error()
}

func (c *CSV) Record(ctx context.Context, record usecase.Record) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	file, err := os.OpenFile(c.path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("open log file: %w", err)
	}
	defer file.Close()

	speaker := record.Speaker
	if speaker == "" {
		speaker = "assistant"
	}

	action := record.Action
	// В формате кейса у помощника есть только announce/recommend/info.
	// «Почти: ставь N» — это тоже рекомендация, поэтому bid пишем как recommend,
	// а проактивные подсказки (спрос, отдых) — как info.
	if action == domain.ActionBid {
		action = domain.ActionRecommend
	}
	if action == domain.ActionAdvice {
		action = domain.ActionInfo
	}

	// В формате кейса пустые значения — пустые ячейки, а не нули.
	orderID := ""
	if record.OrderID > 0 {
		orderID = strconv.Itoa(record.OrderID)
	}
	bid := ""
	// Ставка пишется, только если она прозвучала. У recommend в тексте
	// цена пассажира, а не ставка водителя, поэтому bid пустой.
	if record.Bid > 0 && (action == domain.ActionCommand || action == domain.ActionInfo) {
		bid = strconv.Itoa(record.Bid)
	}

	writer := csv.NewWriter(file)
	row := []string{
		record.TS.Format(dateTime),
		speaker,
		orderID,
		string(action),
		bid,
		record.Text,
		record.RealTS.Format(dateTimeMilli),
	}
	if err := writer.Write(row); err != nil {
		return fmt.Errorf("write log row: %w", err)
	}
	writer.Flush()
	return writer.Error()
}
