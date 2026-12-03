// Package demand загружает zone_demand.csv и zone_distances.csv и
// отвечает на вопросы «где сейчас больше заказов» и «когда будет пик».
package demand

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"personal-ai-assistant/internal/usecase"
)

const (
	timeLayout   = "2006-01-02 15:04:05"
	citySpeedKmh = 25.0
)

type slotKey struct {
	zone string
	slot time.Time
}

type pair struct {
	from string
	to   string
}

type row struct {
	orders   int
	avgPrice float64
}

type Advisor struct {
	demand    map[slotKey]row
	distances map[pair]float64
}

func Load(dir string) (*Advisor, error) {
	demand, err := loadDemand(filepath.Join(dir, "zone_demand.csv"))
	if err != nil {
		return nil, err
	}
	distances, err := loadDistances(filepath.Join(dir, "zone_distances.csv"))
	if err != nil {
		return nil, err
	}
	return &Advisor{demand: demand, distances: distances}, nil
}

func (a *Advisor) BestZone(currentZone string, at time.Time) (usecase.ZoneAdvice, bool) {
	slot := floorSlot(at)

	current := a.row(currentZone, slot)
	bestZone := ""
	best := row{}
	for key, value := range a.demand {
		if !key.slot.Equal(slot) || key.zone == currentZone || value.orders <= 0 {
			continue
		}
		if value.orders > best.orders ||
			(value.orders == best.orders && value.avgPrice > best.avgPrice) {
			bestZone = key.zone
			best = value
		}
	}
	if bestZone == "" || best.orders <= current.orders {
		return usecase.ZoneAdvice{}, false
	}

	distance := a.distance(currentZone, bestZone)
	eta := 0
	if distance > 0 {
		eta = int(math.Ceil(distance / citySpeedKmh * 60))
	}

	return usecase.ZoneAdvice{
		Zone:          bestZone,
		Orders:        best.orders,
		AvgPrice:      best.avgPrice,
		CurrentOrders: current.orders,
		DistanceKm:    distance,
		EtaMinutes:    eta,
	}, true
}

func (a *Advisor) BestTime(zone string, at time.Time) (usecase.TimeAdvice, bool) {
	current := a.row(zone, floorSlot(at))
	day := at.Format("2006-01-02")

	best := row{}
	bestSlot := time.Time{}
	for key, value := range a.demand {
		if key.zone != zone || key.slot.Format("2006-01-02") != day {
			continue
		}
		if !key.slot.After(at) || value.orders <= 0 {
			continue
		}
		if value.orders > best.orders {
			best = value
			bestSlot = key.slot
		}
	}
	if bestSlot.IsZero() || best.orders <= current.orders {
		return usecase.TimeAdvice{}, false
	}

	return usecase.TimeAdvice{
		Hour:          bestSlot.Hour(),
		Minute:        bestSlot.Minute(),
		Orders:        best.orders,
		CurrentOrders: current.orders,
	}, true
}

func (a *Advisor) row(zone string, slot time.Time) row {
	if value, ok := a.demand[slotKey{zone: zone, slot: slot}]; ok {
		return value
	}
	return row{}
}

func (a *Advisor) distance(from, to string) float64 {
	if from == "" || to == "" || from == to {
		return 0
	}
	if value, ok := a.distances[pair{from: from, to: to}]; ok {
		return value
	}
	return 0
}

func floorSlot(at time.Time) time.Time {
	return time.Date(at.Year(), at.Month(), at.Day(), at.Hour(), at.Minute()/15*15, 0, 0, at.Location())
}

func loadDemand(path string) (map[slotKey]row, error) {
	file, reader, err := openCSV(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("read header %s: %w", path, err)
	}
	idx, err := requireColumns(path, header, "zone", "slot_start", "orders", "avg_passenger_price")
	if err != nil {
		return nil, err
	}

	result := make(map[slotKey]row, 60000)
	for line := 2; ; line++ {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}

		zone := normalizeZone(record[idx["zone"]])
		slot, err := time.ParseInLocation(timeLayout, strings.TrimSpace(record[idx["slot_start"]]), time.Local)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: slot_start: %w", path, line, err)
		}
		orders, err := parseIntOptional(record[idx["orders"]])
		if err != nil {
			return nil, fmt.Errorf("%s:%d: orders: %w", path, line, err)
		}
		avgPrice, err := parseFloatOptional(record[idx["avg_passenger_price"]])
		if err != nil {
			return nil, fmt.Errorf("%s:%d: avg_passenger_price: %w", path, line, err)
		}

		key := slotKey{zone: zone, slot: slot}
		existing := result[key]
		result[key] = row{
			orders:   existing.orders + orders,
			avgPrice: avgPrice,
		}
	}
	return result, nil
}

func loadDistances(path string) (map[pair]float64, error) {
	file, reader, err := openCSV(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("read header %s: %w", path, err)
	}
	idx, err := requireColumns(path, header, "zone_a", "zone_b", "distance_km")
	if err != nil {
		return nil, err
	}

	result := make(map[pair]float64, 4000)
	for line := 2; ; line++ {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}

		from := normalizeZone(record[idx["zone_a"]])
		to := normalizeZone(record[idx["zone_b"]])
		distance, err := parseFloatOptional(record[idx["distance_km"]])
		if err != nil {
			return nil, fmt.Errorf("%s:%d: distance_km: %w", path, line, err)
		}
		if distance < 0 {
			distance = 0
		}
		result[pair{from: from, to: to}] = distance
		result[pair{from: to, to: from}] = distance
	}
	return result, nil
}

func openCSV(path string) (*os.File, *csv.Reader, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, fmt.Errorf("open %s: %w", path, err)
	}
	reader := csv.NewReader(file)
	reader.TrimLeadingSpace = true
	return file, reader, nil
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

func normalizeZone(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "other"
	}
	return value
}

func parseIntOptional(value string) (int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, nil
	}
	return strconv.Atoi(value)
}

func parseFloatOptional(value string) (float64, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, nil
	}
	return strconv.ParseFloat(value, 64)
}
