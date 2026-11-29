package engine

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
)

type Engine struct {
	cfg     Config
	rateP40 map[Group]float64
	rateP60 map[Group]float64
	idle    map[Group]float64
}

func Load(dir string) (*Engine, error) {
	cfg, err := loadConfig(filepath.Join(dir, "rule_config.json"))
	if err != nil {
		return nil, err
	}

	p40, p60, err := loadRateThresholds(filepath.Join(dir, "zone_rate_thresholds.csv"))
	if err != nil {
		return nil, err
	}
	if len(p40) == 0 {
		return nil, errors.New("engine: zone_rate_thresholds.csv is empty")
	}

	idle, err := loadIdle(filepath.Join(dir, "zone_idle_bids_avg.csv"))
	if err != nil {
		return nil, err
	}

	return &Engine{
		cfg:     cfg,
		rateP40: p40,
		rateP60: p60,
		idle:    idle,
	}, nil
}

func loadConfig(path string) (Config, error) {
	var cfg Config

	b, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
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

	return cfg, nil
}

func loadRateThresholds(path string) (map[Group]float64, map[Group]float64, error) {
	f, r, err := openCSV(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()

	header, err := r.Read()
	if err != nil {
		return nil, nil, fmt.Errorf("read header %s: %w", path, err)
	}
	idx, err := requireColumns(path, header, "from_zone", "dow", "slot", "thr_p40", "thr_p60")
	if err != nil {
		return nil, nil, err
	}

	p40 := make(map[Group]float64, 9000)
	p60 := make(map[Group]float64, 9000)

	for line := 2; ; line++ {
		row, err := r.Read()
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
		v40, err := strconv.ParseFloat(strings.TrimSpace(row[idx["thr_p40"]]), 64)
		if err != nil {
			return nil, nil, fmt.Errorf("%s:%d: thr_p40: %w", path, line, err)
		}
		v60, err := strconv.ParseFloat(strings.TrimSpace(row[idx["thr_p60"]]), 64)
		if err != nil {
			return nil, nil, fmt.Errorf("%s:%d: thr_p60: %w", path, line, err)
		}

		g := Group{Zone: zone, Dow: dow, Slot: slot}
		if _, exists := p40[g]; exists {
			return nil, nil, fmt.Errorf("%s:%d: duplicate group %+v", path, line, g)
		}
		p40[g], p60[g] = v40, v60
	}

	return p40, p60, nil
}

func loadIdle(path string) (map[Group]float64, error) {
	f, r, err := openCSV(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	header, err := r.Read()
	if err != nil {
		return nil, fmt.Errorf("read header %s: %w", path, err)
	}
	idx, err := requireColumns(path, header, "zone", "dow", "slot", "idle_s")
	if err != nil {
		return nil, err
	}

	idle := make(map[Group]float64, 25000)

	for line := 2; ; line++ {
		row, err := r.Read()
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

		g := Group{Zone: zone, Dow: dow, Slot: slot}
		if _, exists := idle[g]; exists {
			return nil, fmt.Errorf("%s:%d: duplicate group %+v", path, line, g)
		}
		idle[g] = value
	}

	return idle, nil
}

func openCSV(path string) (*os.File, *csv.Reader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, fmt.Errorf("open %s: %w", path, err)
	}
	r := csv.NewReader(f)
	r.TrimLeadingSpace = true
	return f, r, nil
}

func requireColumns(path string, header []string, names ...string) (map[string]int, error) {
	idx := make(map[string]int, len(header))
	for i, h := range header {
		idx[strings.TrimSpace(h)] = i
	}
	for _, name := range names {
		if _, ok := idx[name]; !ok {
			return nil, fmt.Errorf("%s: missing column %q", path, name)
		}
	}
	return idx, nil
}

func (e *Engine) Threshold(fromZone string, dow, slot int) float64 {
	g := Group{Zone: fromZone, Dow: dow, Slot: slot}
	if e.cfg.RateThresholdMode == "PRICE_AND_RATE_GROUP_P60" {
		if v, ok := e.rateP60[g]; ok {
			return v
		}
		return e.cfg.RateP60Global
	}
	if v, ok := e.rateP40[g]; ok {
		return v
	}
	return e.cfg.RateP40Global
}

func (e *Engine) IdleSeconds(toZone string, dow, slot int) float64 {
	if v, ok := e.idle[Group{Zone: toZone, Dow: dow, Slot: slot}]; ok {
		return v
	}
	return 900 // запасной простой, если зоны нет в таблице
}

func (e *Engine) PickupSeconds(pickupM int) float64 {
	v := e.cfg.Pickup.InterceptS + e.cfg.Pickup.SlopeSPerM*float64(pickupM)
	return clamp(v, e.cfg.Pickup.MinS, e.cfg.Pickup.MaxS)
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
