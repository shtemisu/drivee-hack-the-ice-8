package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"personal-ai-assistant/internal/engine"
	"personal-ai-assistant/internal/events"
	"personal-ai-assistant/internal/logger"
)

const timeLayout = "2006-01-02 15:04:05"

type exposure struct {
	orderID int
	pickupM int
}

type feedSnapshot struct {
	TS         time.Time
	DriverZone string
	Exposures  []exposure
}

type stats struct {
	Snapshots   int
	Exposures   int
	Recommended int
	Skipped     int
	Missing     int
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dataDir := flag.String("data-dir", "", "directory with case CSV files")
	engineDir := flag.String("engine-dir", "", "directory with engine artifacts")
	shiftID := flag.Int("shift", 0, "shift_id to replay")
	out := flag.String("out", "output/log.csv", "path to log.csv")
	limit := flag.Int("limit", 0, "max feed snapshots to replay, 0 = all")
	flag.Parse()

	if *shiftID <= 0 {
		return fmt.Errorf("--shift is required")
	}

	dataPath := resolvePath(*dataDir, "data", "../data")
	enginePath := resolvePath(*engineDir, "data/processed/engine", "../data/processed/engine")

	eng, err := engine.Load(enginePath)
	if err != nil {
		return fmt.Errorf("load engine: %w", err)
	}

	snaps, wanted, err := loadFeed(filepath.Join(dataPath, "feed_snapshots.csv"), *shiftID)
	if err != nil {
		return fmt.Errorf("load feed: %w", err)
	}
	if len(snaps) == 0 {
		return fmt.Errorf("shift %d has no feed snapshots", *shiftID)
	}
	if *limit > 0 && len(snaps) > *limit {
		snaps = snaps[:*limit]
	}

	orders, err := loadOrders(filepath.Join(dataPath, "orders.csv"), wanted)
	if err != nil {
		return fmt.Errorf("load orders: %w", err)
	}

	if dir := filepath.Dir(*out); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create output dir: %w", err)
		}
	}

	lg := logger.NewLogger(*out)
	if err := lg.CreateCSVFile(); err != nil {
		return fmt.Errorf("create log: %w", err)
	}

	st, err := replay(eng, orders, snaps, lg)
	if err != nil {
		return err
	}

	fmt.Printf(
		"shift=%d snapshots=%d exposures=%d recommended=%d skipped=%d missing_orders=%d\n",
		*shiftID, st.Snapshots, st.Exposures, st.Recommended, st.Skipped, st.Missing,
	)
	fmt.Printf("log: %s\n", *out)
	return nil
}

func replay(eng *engine.Engine, orders map[int]events.Order, snaps []feedSnapshot, lg *logger.Logger) (stats, error) {
	var st stats
	seen := make(map[int]struct{})

	for _, snap := range snaps {
		st.Snapshots++

		for _, ex := range snap.Exposures {
			st.Exposures++
			if _, ok := seen[ex.orderID]; ok {
				continue
			}
			seen[ex.orderID] = struct{}{}

			order, ok := orders[ex.orderID]
			if !ok {
				st.Missing++
				continue
			}

			if !eng.IsProfitable(order, ex.pickupM, snap.TS) {
				st.Skipped++
				continue
			}

			if err := lg.WriteInCSV(&logger.LogFormat{
				TS:      snap.TS,
				Speaker: logger.SpeakerAssistant,
				OrderID: uint(order.OrderID),
				Action:  logger.Recommend,
				BID:     0,
				Text:    phrase(order, ex.pickupM),
				RealTS:  time.Now(),
			}); err != nil {
				return st, fmt.Errorf("write log: %w", err)
			}
			st.Recommended++
		}
	}

	return st, nil
}

func phrase(order events.Order, pickupM int) string {
	if pickupM > 0 {
		return fmt.Sprintf("Бери: %.1f км, %d ₽", float64(pickupM)/1000, order.PassengerPrice)
	}
	return fmt.Sprintf("Бери: %d ₽", order.PassengerPrice)
}

func loadFeed(path string, shiftID int) ([]feedSnapshot, map[int]struct{}, error) {
	f, r, err := openCSV(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()

	header, err := r.Read()
	if err != nil {
		return nil, nil, fmt.Errorf("read header %s: %w", path, err)
	}
	idx, err := requireColumns(path, header,
		"shift_id", "ts", "driver_zone", "order_ids", "pickup_m")
	if err != nil {
		return nil, nil, err
	}

	var snaps []feedSnapshot
	wanted := make(map[int]struct{})

	for line := 2; ; line++ {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}

		id, err := atoi(row[idx["shift_id"]])
		if err != nil {
			return nil, nil, fmt.Errorf("%s:%d: shift_id: %w", path, line, err)
		}
		if id != shiftID {
			continue
		}

		ts, err := time.Parse(timeLayout, strings.TrimSpace(row[idx["ts"]]))
		if err != nil {
			return nil, nil, fmt.Errorf("%s:%d: ts: %w", path, line, err)
		}

		exposures, err := parseExposures(row[idx["order_ids"]], row[idx["pickup_m"]])
		if err != nil {
			return nil, nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}
		if len(exposures) == 0 {
			continue
		}

		for _, ex := range exposures {
			wanted[ex.orderID] = struct{}{}
		}

		snaps = append(snaps, feedSnapshot{
			TS:         ts,
			DriverZone: strings.TrimSpace(row[idx["driver_zone"]]),
			Exposures:  exposures,
		})
	}

	sort.SliceStable(snaps, func(i, j int) bool {
		return snaps[i].TS.Before(snaps[j].TS)
	})

	return snaps, wanted, nil
}

func parseExposures(idsRaw, pickupsRaw string) ([]exposure, error) {
	ids := splitList(idsRaw)
	pickups := splitList(pickupsRaw)

	out := make([]exposure, 0, len(ids))
	for i, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		orderID, err := strconv.Atoi(id)
		if err != nil {
			return nil, fmt.Errorf("order_id %q: %w", id, err)
		}

		pickupM := 0
		if i < len(pickups) {
			p := strings.TrimSpace(pickups[i])
			if p != "" {
				pickupM, err = strconv.Atoi(p)
				if err != nil {
					return nil, fmt.Errorf("pickup_m %q: %w", p, err)
				}
			}
		}

		out = append(out, exposure{orderID: orderID, pickupM: pickupM})
	}
	return out, nil
}

func loadOrders(path string, wanted map[int]struct{}) (map[int]events.Order, error) {
	f, r, err := openCSV(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	header, err := r.Read()
	if err != nil {
		return nil, fmt.Errorf("read header %s: %w", path, err)
	}
	idx, err := requireColumns(path, header,
		"order_id", "from_zone", "to_zone",
		"trip_duration_s", "passenger_price", "recommended_price")
	if err != nil {
		return nil, err
	}

	orders := make(map[int]events.Order, len(wanted))

	for line := 2; ; line++ {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}

		id, err := atoi(row[idx["order_id"]])
		if err != nil {
			return nil, fmt.Errorf("%s:%d: order_id: %w", path, line, err)
		}
		if _, ok := wanted[id]; !ok {
			continue
		}

		tripDuration, err := atoiOptional(row[idx["trip_duration_s"]])
		if err != nil {
			return nil, fmt.Errorf("%s:%d: trip_duration_s: %w", path, line, err)
		}
		passengerPrice, err := atoiOptional(row[idx["passenger_price"]])
		if err != nil {
			return nil, fmt.Errorf("%s:%d: passenger_price: %w", path, line, err)
		}
		recommendedPrice, err := atoiOptional(row[idx["recommended_price"]])
		if err != nil {
			return nil, fmt.Errorf("%s:%d: recommended_price: %w", path, line, err)
		}

		orders[id] = events.Order{
			OrderID:          id,
			FromZone:         strings.TrimSpace(row[idx["from_zone"]]),
			ToZone:           strings.TrimSpace(row[idx["to_zone"]]),
			TripDurationS:    tripDuration,
			PassengerPrice:   passengerPrice,
			RecommendedPrice: recommendedPrice,
		}
	}

	return orders, nil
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

func splitList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return strings.Split(s, ";")
}

func atoi(s string) (int, error) {
	return strconv.Atoi(strings.TrimSpace(s))
}

func atoiOptional(s string) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	return strconv.Atoi(s)
}

// resolvePath берёт явный флаг, иначе первый существующий путь из вариантов.
func resolvePath(flagValue string, candidates ...string) string {
	if flagValue != "" {
		return flagValue
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if len(candidates) > 0 {
		return candidates[0]
	}
	return ""
}
