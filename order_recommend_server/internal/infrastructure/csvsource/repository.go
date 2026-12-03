package csvsource

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"personal-ai-assistant/internal/domain"
)

const (
	timeLayout       = "2006-01-02 15:04:05"
	fallbackSpeedKmh = 25.0
)

// Repository загружает смену из CSV кейса.
type Repository struct {
	dataDir         string
	notificationTTL time.Duration

	// Кэш смен: первая загрузка сканирует CSV (несколько секунд),
	// повторный session.start с той же сменой должен быть мгновенным.
	mu    sync.Mutex
	cache map[int]domain.Shift
}

func New(dataDir string, notificationTTL time.Duration) *Repository {
	if notificationTTL <= 0 {
		notificationTTL = 10 * time.Second
	}
	return &Repository{
		dataDir:         dataDir,
		notificationTTL: notificationTTL,
		cache:           make(map[int]domain.Shift),
	}
}

func (r *Repository) LoadShift(ctx context.Context, shiftID int) (domain.Shift, error) {
	r.mu.Lock()
	cached, ok := r.cache[shiftID]
	r.mu.Unlock()
	if ok {
		return cached, nil
	}

	driverID, shiftStart, shiftEnd, err := r.loadShiftMeta(ctx, shiftID)
	if err != nil {
		return domain.Shift{}, err
	}

	feed, wantedFeed, err := r.loadFeed(ctx, shiftID, driverID, shiftEnd)
	if err != nil {
		return domain.Shift{}, err
	}

	notifications, wantedNotifications, err := r.loadNotifications(ctx, shiftID, driverID)
	if err != nil {
		return domain.Shift{}, err
	}

	wanted := make(map[int]struct{}, len(wantedFeed)+len(wantedNotifications))
	for id := range wantedFeed {
		wanted[id] = struct{}{}
	}
	for id := range wantedNotifications {
		wanted[id] = struct{}{}
	}

	orders, err := r.loadOrders(ctx, wanted)
	if err != nil {
		return domain.Shift{}, err
	}

	shift := domain.Shift{
		ID:            shiftID,
		DriverID:      driverID,
		Start:         shiftStart,
		End:           shiftEnd,
		Orders:        orders,
		Feed:          feed,
		Notifications: notifications,
	}

	r.mu.Lock()
	if r.cache == nil {
		r.cache = make(map[int]domain.Shift)
	}
	r.cache[shiftID] = shift
	r.mu.Unlock()

	return shift, nil
}

func (r *Repository) loadShiftMeta(ctx context.Context, shiftID int) (int, time.Time, time.Time, error) {
	path := filepath.Join(r.dataDir, "shifts.csv")
	file, reader, err := openCSV(path)
	if err != nil {
		return 0, time.Time{}, time.Time{}, err
	}
	defer file.Close()

	header, err := reader.Read()
	if err != nil {
		return 0, time.Time{}, time.Time{}, fmt.Errorf("read header %s: %w", path, err)
	}
	idx, err := requireColumns(path, header, "shift_id", "driver_id", "shift_start", "shift_end")
	if err != nil {
		return 0, time.Time{}, time.Time{}, err
	}

	for line := 2; ; line++ {
		if err := ctx.Err(); err != nil {
			return 0, time.Time{}, time.Time{}, err
		}
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, time.Time{}, time.Time{}, fmt.Errorf("%s:%d: %w", path, line, err)
		}

		id, err := atoi(row[idx["shift_id"]])
		if err != nil {
			return 0, time.Time{}, time.Time{}, fmt.Errorf("%s:%d: shift_id: %w", path, line, err)
		}
		if id != shiftID {
			continue
		}

		driverID, err := atoi(row[idx["driver_id"]])
		if err != nil {
			return 0, time.Time{}, time.Time{}, fmt.Errorf("%s:%d: driver_id: %w", path, line, err)
		}
		start, err := parseTime(row[idx["shift_start"]])
		if err != nil {
			return 0, time.Time{}, time.Time{}, fmt.Errorf("%s:%d: shift_start: %w", path, line, err)
		}
		end, err := parseTime(row[idx["shift_end"]])
		if err != nil {
			return 0, time.Time{}, time.Time{}, fmt.Errorf("%s:%d: shift_end: %w", path, line, err)
		}
		return driverID, start, end, nil
	}

	return 0, time.Time{}, time.Time{}, fmt.Errorf("shift %d not found in %s", shiftID, path)
}

type feedRow struct {
	ts         time.Time
	driverZone string
	radiusM    int
	orderIDs   []string
	pickups    []string
}

func (r *Repository) loadFeed(
	ctx context.Context,
	shiftID, driverID int,
	shiftEnd time.Time,
) ([]domain.FeedSnapshot, map[int]struct{}, error) {
	path := filepath.Join(r.dataDir, "feed_snapshots.csv")
	file, reader, err := openCSV(path)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()

	header, err := reader.Read()
	if err != nil {
		return nil, nil, fmt.Errorf("read header %s: %w", path, err)
	}
	idx, err := requireColumns(path, header,
		"shift_id", "driver_id", "ts", "driver_zone", "radius_m", "order_ids", "pickup_m")
	if err != nil {
		return nil, nil, err
	}

	var rows []feedRow
	for line := 2; ; line++ {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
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

		ts, err := parseTime(row[idx["ts"]])
		if err != nil {
			return nil, nil, fmt.Errorf("%s:%d: ts: %w", path, line, err)
		}
		radius, err := atoiOptional(row[idx["radius_m"]])
		if err != nil {
			return nil, nil, fmt.Errorf("%s:%d: radius_m: %w", path, line, err)
		}

		rows = append(rows, feedRow{
			ts:         ts,
			driverZone: normalizeZone(row[idx["driver_zone"]]),
			radiusM:    radius,
			orderIDs:   splitList(row[idx["order_ids"]]),
			pickups:    splitList(row[idx["pickup_m"]]),
		})
	}

	sort.SliceStable(rows, func(i, j int) bool {
		return rows[i].ts.Before(rows[j].ts)
	})

	wanted := make(map[int]struct{})
	feed := make([]domain.FeedSnapshot, 0, len(rows))

	for i, row := range rows {
		availableUntil := shiftEnd
		if i+1 < len(rows) {
			availableUntil = rows[i+1].ts
		}

		offers := make([]domain.Offer, 0, len(row.orderIDs))
		seen := make(map[int]struct{})
		for j, rawID := range row.orderIDs {
			rawID = strings.TrimSpace(rawID)
			if rawID == "" {
				continue
			}
			orderID, err := strconv.Atoi(rawID)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: order_id %q: %w", path, rawID, err)
			}
			if _, exists := seen[orderID]; exists {
				continue
			}
			seen[orderID] = struct{}{}
			wanted[orderID] = struct{}{}

			var pickupM *int
			if j < len(row.pickups) {
				rawPickup := strings.TrimSpace(row.pickups[j])
				if rawPickup != "" {
					value, err := strconv.Atoi(rawPickup)
					if err != nil {
						return nil, nil, fmt.Errorf("%s: pickup_m %q: %w", path, rawPickup, err)
					}
					pickupM = &value
				}
			}

			offers = append(offers, domain.Offer{OrderID: orderID, PickupM: pickupM})
		}

		feed = append(feed, domain.FeedSnapshot{
			ShiftID:        shiftID,
			DriverID:       driverID,
			TS:             row.ts,
			AvailableUntil: availableUntil,
			DriverZone:     row.driverZone,
			RadiusM:        row.radiusM,
			Offers:         offers,
		})
	}

	return feed, wanted, nil
}

func (r *Repository) loadNotifications(
	ctx context.Context,
	shiftID, driverID int,
) ([]domain.Notification, map[int]struct{}, error) {
	path := filepath.Join(r.dataDir, "smart_notifications.csv")
	file, reader, err := openCSV(path)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()

	header, err := reader.Read()
	if err != nil {
		return nil, nil, fmt.Errorf("read header %s: %w", path, err)
	}
	idx, err := requireColumns(path, header,
		"shift_id", "driver_id", "order_id", "sent_ts", "driver_zone", "price", "pickup_m", "wave")
	if err != nil {
		return nil, nil, err
	}

	notifications := make([]domain.Notification, 0)
	wanted := make(map[int]struct{})

	for line := 2; ; line++ {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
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

		orderID, err := atoi(row[idx["order_id"]])
		if err != nil {
			return nil, nil, fmt.Errorf("%s:%d: order_id: %w", path, line, err)
		}
		sentTS, err := parseTime(row[idx["sent_ts"]])
		if err != nil {
			return nil, nil, fmt.Errorf("%s:%d: sent_ts: %w", path, line, err)
		}
		price, err := atoiOptional(row[idx["price"]])
		if err != nil {
			return nil, nil, fmt.Errorf("%s:%d: price: %w", path, line, err)
		}
		pickupM, err := atoiOptional(row[idx["pickup_m"]])
		if err != nil {
			return nil, nil, fmt.Errorf("%s:%d: pickup_m: %w", path, line, err)
		}
		wave, err := atoiOptional(row[idx["wave"]])
		if err != nil {
			return nil, nil, fmt.Errorf("%s:%d: wave: %w", path, line, err)
		}

		wanted[orderID] = struct{}{}
		notifications = append(notifications, domain.Notification{
			ShiftID:    shiftID,
			DriverID:   driverID,
			OrderID:    orderID,
			SentTS:     sentTS,
			ExpiresAt:  sentTS.Add(r.notificationTTL),
			DriverZone: normalizeZone(row[idx["driver_zone"]]),
			Price:      price,
			PickupM:    pickupM,
			Wave:       wave,
		})
	}

	sort.SliceStable(notifications, func(i, j int) bool {
		return notifications[i].SentTS.Before(notifications[j].SentTS)
	})

	return notifications, wanted, nil
}

func (r *Repository) loadOrders(ctx context.Context, wanted map[int]struct{}) (map[int]domain.Order, error) {
	path := filepath.Join(r.dataDir, "orders.csv")
	file, reader, err := openCSV(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("read header %s: %w", path, err)
	}
	idx, err := requireColumns(path, header,
		"order_id", "from_zone", "to_zone", "trip_distance_m",
		"trip_duration_s", "passenger_price", "recommended_price")
	if err != nil {
		return nil, err
	}

	orders := make(map[int]domain.Order, len(wanted))

	for line := 2; ; line++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}

		orderID, err := atoi(row[idx["order_id"]])
		if err != nil {
			return nil, fmt.Errorf("%s:%d: order_id: %w", path, line, err)
		}
		if _, ok := wanted[orderID]; !ok {
			continue
		}

		distance, err := atoiOptional(row[idx["trip_distance_m"]])
		if err != nil {
			return nil, fmt.Errorf("%s:%d: trip_distance_m: %w", path, line, err)
		}
		rawDuration := strings.TrimSpace(row[idx["trip_duration_s"]])
		duration, err := atoiOptional(rawDuration)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: trip_duration_s: %w", path, line, err)
		}
		// Пустая длительность оценивается по расстоянию, как в backtest.
		if rawDuration == "" && distance > 0 {
			speedMPS := fallbackSpeedKmh / 3.6
			duration = int(math.Round(float64(distance) / speedMPS))
		}
		passengerPrice, err := atoiOptional(row[idx["passenger_price"]])
		if err != nil {
			return nil, fmt.Errorf("%s:%d: passenger_price: %w", path, line, err)
		}
		recommendedPrice, err := atoiOptional(row[idx["recommended_price"]])
		if err != nil {
			return nil, fmt.Errorf("%s:%d: recommended_price: %w", path, line, err)
		}

		orders[orderID] = domain.Order{
			ID:               orderID,
			FromZone:         normalizeZone(row[idx["from_zone"]]),
			ToZone:           normalizeZone(row[idx["to_zone"]]),
			TripDistanceM:    distance,
			TripDurationS:    duration,
			PassengerPrice:   passengerPrice,
			RecommendedPrice: recommendedPrice,
		}
	}

	return orders, nil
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

func splitList(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return strings.Split(value, ";")
}

func atoi(value string) (int, error) {
	return strconv.Atoi(strings.TrimSpace(value))
}

func atoiOptional(value string) (int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, nil
	}
	return strconv.Atoi(value)
}

func parseTime(value string) (time.Time, error) {
	return time.Parse(timeLayout, strings.TrimSpace(value))
}

func normalizeZone(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "other"
	}
	return value
}
