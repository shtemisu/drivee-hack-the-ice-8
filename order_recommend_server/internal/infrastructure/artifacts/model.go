package artifacts

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"personal-ai-assistant/internal/domain"
)

type idleKey struct {
	zone string
	dow  int
	slot int
	date string
}

// Model — реализация domain.PricingModel на основе выгруженных артефактов.
type Model struct {
	cfg        Config
	rateP40    map[group]float64
	rateP60    map[group]float64
	idle       map[group]float64
	idleByDate map[idleKey]float64
}

func Load(dir string) (*Model, error) {
	cfg, err := loadConfig(filepath.Join(dir, "rule_config.json"))
	if err != nil {
		return nil, err
	}

	p40, p60, err := loadRateThresholds(filepath.Join(dir, "zone_rate_thresholds.csv"))
	if err != nil {
		return nil, err
	}
	if len(p40) == 0 {
		return nil, errors.New("artifacts: zone_rate_thresholds.csv is empty")
	}

	idle, err := loadIdle(filepath.Join(dir, "zone_idle_bids_avg.csv"))
	if err != nil {
		return nil, err
	}

	idleByDate, err := loadIdleByDate(filepath.Join(dir, "zone_idle_bids.csv"))
	if err != nil {
		return nil, err
	}

	return &Model{
		cfg:        cfg,
		rateP40:    p40,
		rateP60:    p60,
		idle:       idle,
		idleByDate: idleByDate,
	}, nil
}

func (m *Model) PriceRatioThreshold() float64 {
	return m.cfg.PriceRatioThreshold
}

func (m *Model) NotificationTTL() time.Duration {
	if m.cfg.NotificationTTLS > 0 {
		return time.Duration(m.cfg.NotificationTTLS) * time.Second
	}
	return 10 * time.Second
}

func (m *Model) RateThreshold(fromZone string, dow, slot int) float64 {
	key := group{zone: fromZone, dow: dow, slot: slot}
	if m.cfg.RateThresholdMode == "PRICE_AND_RATE_GROUP_P60" {
		if value, ok := m.rateP60[key]; ok {
			return value
		}
		return m.cfg.RateP60Global
	}
	if value, ok := m.rateP40[key]; ok {
		return value
	}
	return m.cfg.RateP40Global
}

func (m *Model) IdleSeconds(toZone string, at time.Time) float64 {
	dow, slot := domain.DowSlot(at)

	// Сначала точное значение для даты: так работает backtest (LODO).
	date := at.Format("2006-01-02")
	if value, ok := m.idleByDate[idleKey{zone: toZone, dow: dow, slot: slot, date: date}]; ok {
		return value
	}
	// Затем медиана по датам — если даты нет в выгрузке.
	if value, ok := m.idle[group{zone: toZone, dow: dow, slot: slot}]; ok {
		return value
	}
	return 900 // запасной простой, если зоны нет в таблице
}

func (m *Model) PickupSeconds(pickupM int) float64 {
	value := m.cfg.Pickup.InterceptS + m.cfg.Pickup.SlopeSPerM*float64(pickupM)
	return clamp(value, m.cfg.Pickup.MinS, m.cfg.Pickup.MaxS)
}

func loadConfig(path string) (Config, error) {
	var cfg Config

	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse %s: %w", path, err)
	}

	switch {
	case cfg.PriceRatioThreshold <= 0:
		return cfg, fmt.Errorf("%s: price_ratio_threshold must be > 0", path)
	case cfg.RateP40Global <= 0:
		return cfg, fmt.Errorf("%s: rate_p40_global must be > 0", path)
	case cfg.Pickup.SlopeSPerM <= 0:
		return cfg, fmt.Errorf("%s: pickup_calibration.slope_s_per_m must be > 0", path)
	}

	if cfg.RateThresholdMode == "" {
		cfg.RateThresholdMode = "PRICE_AND_RATE_P40"
	}
	switch cfg.RateThresholdMode {
	case "PRICE_AND_RATE_P40":
	case "PRICE_AND_RATE_GROUP_P60":
		if cfg.RateP60Global <= 0 {
			return cfg, fmt.Errorf("%s: rate_p60_global must be > 0", path)
		}
	default:
		return cfg, fmt.Errorf("%s: unknown rate_threshold_mode %q", path, cfg.RateThresholdMode)
	}

	return cfg, nil
}

func loadRateThresholds(path string) (map[group]float64, map[group]float64, error) {
	f, reader, err := openCSV(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()

	header, err := reader.Read()
	if err != nil {
		return nil, nil, fmt.Errorf("read header %s: %w", path, err)
	}
	idx, err := requireColumns(path, header, "from_zone", "dow", "slot", "thr_p40", "thr_p60")
	if err != nil {
		return nil, nil, err
	}

	p40 := make(map[group]float64, 9000)
	p60 := make(map[group]float64, 9000)

	for line := 2; ; line++ {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}

		zone := strings.TrimSpace(row[idx["from_zone"]])
		dow, err := strconv.Atoi(strings.TrimSpace(row[idx["dow"]]))
		if err != nil {
			return nil, nil, fmt.Errorf("%s:%d: dow: %w", path, line, err)
		}
		slot, err := strconv.Atoi(strings.TrimSpace(row[idx["slot"]]))
		if err != nil {
			return nil, nil, fmt.Errorf("%s:%d: slot: %w", path, line, err)
		}
		value40, err := strconv.ParseFloat(strings.TrimSpace(row[idx["thr_p40"]]), 64)
		if err != nil {
			return nil, nil, fmt.Errorf("%s:%d: thr_p40: %w", path, line, err)
		}
		value60, err := strconv.ParseFloat(strings.TrimSpace(row[idx["thr_p60"]]), 64)
		if err != nil {
			return nil, nil, fmt.Errorf("%s:%d: thr_p60: %w", path, line, err)
		}

		key := group{zone: zone, dow: dow, slot: slot}
		if _, exists := p40[key]; exists {
			return nil, nil, fmt.Errorf("%s:%d: duplicate group %+v", path, line, key)
		}
		p40[key], p60[key] = value40, value60
	}

	return p40, p60, nil
}

func loadIdle(path string) (map[group]float64, error) {
	f, reader, err := openCSV(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("read header %s: %w", path, err)
	}
	idx, err := requireColumns(path, header, "zone", "dow", "slot", "idle_s")
	if err != nil {
		return nil, err
	}

	idle := make(map[group]float64, 25000)

	for line := 2; ; line++ {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}

		zone := strings.TrimSpace(row[idx["zone"]])
		dow, err := strconv.Atoi(strings.TrimSpace(row[idx["dow"]]))
		if err != nil {
			return nil, fmt.Errorf("%s:%d: dow: %w", path, line, err)
		}
		slot, err := strconv.Atoi(strings.TrimSpace(row[idx["slot"]]))
		if err != nil {
			return nil, fmt.Errorf("%s:%d: slot: %w", path, line, err)
		}
		value, err := strconv.ParseFloat(strings.TrimSpace(row[idx["idle_s"]]), 64)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: idle_s: %w", path, line, err)
		}

		key := group{zone: zone, dow: dow, slot: slot}
		if _, exists := idle[key]; exists {
			return nil, fmt.Errorf("%s:%d: duplicate group %+v", path, line, key)
		}
		idle[key] = value
	}

	return idle, nil
}

func loadIdleByDate(path string) (map[idleKey]float64, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return map[idleKey]float64{}, nil
	}

	f, reader, err := openCSV(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("read header %s: %w", path, err)
	}
	idx, err := requireColumns(path, header, "zone", "dow", "slot", "exclude_date", "idle_s")
	if err != nil {
		return nil, err
	}

	idle := make(map[idleKey]float64, 60000)

	for line := 2; ; line++ {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}

		zone := strings.TrimSpace(row[idx["zone"]])
		dow, err := strconv.Atoi(strings.TrimSpace(row[idx["dow"]]))
		if err != nil {
			return nil, fmt.Errorf("%s:%d: dow: %w", path, line, err)
		}
		slot, err := strconv.Atoi(strings.TrimSpace(row[idx["slot"]]))
		if err != nil {
			return nil, fmt.Errorf("%s:%d: slot: %w", path, line, err)
		}
		date := strings.TrimSpace(row[idx["exclude_date"]])
		value, err := strconv.ParseFloat(strings.TrimSpace(row[idx["idle_s"]]), 64)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: idle_s: %w", path, line, err)
		}

		key := idleKey{zone: zone, dow: dow, slot: slot, date: date}
		if _, exists := idle[key]; exists {
			return nil, fmt.Errorf("%s:%d: duplicate group %+v", path, line, key)
		}
		idle[key] = value
	}

	return idle, nil
}

func openCSV(path string) (*os.File, *csv.Reader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, fmt.Errorf("open %s: %w", path, err)
	}
	reader := csv.NewReader(f)
	reader.TrimLeadingSpace = true
	return f, reader, nil
}

func requireColumns(path string, header []string, names ...string) (map[string]int, error) {
	idx := make(map[string]int, len(header))
	for i, name := range header {
		idx[strings.TrimSpace(name)] = i
	}
	for _, name := range names {
		if _, ok := idx[name]; !ok {
			return nil, fmt.Errorf("%s: missing column %q", path, name)
		}
	}
	return idx, nil
}

func clamp(value, low, high float64) float64 {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}
