package settings

import (
	"context"
	"sync"

	"personal-ai-assistant/internal/domain"
)

// Memory хранит настройки в памяти. Нужен, пока нет PostgreSQL:
// голосовые команды меняют настройки и они живут до перезапуска.
type Memory struct {
	mu     sync.RWMutex
	values map[int]domain.DriverSettings
}

func NewMemory() *Memory {
	return &Memory{values: make(map[int]domain.DriverSettings)}
}

func (m *Memory) Get(ctx context.Context, driverID int) (domain.DriverSettings, error) {
	if err := ctx.Err(); err != nil {
		return domain.DriverSettings{}, err
	}

	m.mu.RLock()
	defer m.mu.RUnlock()
	return clone(m.values[driverID]), nil
}

func (m *Memory) Update(ctx context.Context, driverID int, settings domain.DriverSettings) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.values[driverID] = clone(settings)
	return nil
}

// clone копирует срезы, чтобы вызывающий код не мог поменять состояние
// хранилища через возвращённую структуру.
func clone(s domain.DriverSettings) domain.DriverSettings {
	s.IgnoreZones = append([]string(nil), s.IgnoreZones...)
	s.PriorityZones = append([]string(nil), s.PriorityZones...)
	return s
}
