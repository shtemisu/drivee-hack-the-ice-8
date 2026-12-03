// Package simsource загружает смену из JSON, который выгружает
// analysis/scripts/06_export_simulation.py. Для демо это быстрее,
// чем сканировать 3+ ГБ CSV на каждый session.start.
package simsource

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"personal-ai-assistant/internal/domain"
)

type Repository struct {
	dir string
}

func New(dir string) *Repository {
	return &Repository{dir: dir}
}

type simulation struct {
	ShiftID    int                  `json:"shiftId"`
	DriverID   int                  `json:"driverId"`
	ShiftStart string               `json:"shiftStart"`
	ShiftEnd   string               `json:"shiftEnd"`
	Orders     map[string]orderView `json:"orders"`
	Events     []event              `json:"events"`
}

type orderView struct {
	OrderID          int    `json:"orderId"`
	FromZone         string `json:"fromZone"`
	ToZone           string `json:"toZone"`
	TripDistanceM    int    `json:"tripDistanceM"`
	TripDurationS    int    `json:"tripDurationS"`
	PassengerPrice   int    `json:"passengerPrice"`
	RecommendedPrice int    `json:"recommendedPrice"`
}

type event struct {
	Type               string  `json:"type"`
	TS                 string  `json:"ts"`
	OffsetMs           int64   `json:"offsetMs"`
	ValidUntilOffsetMs int64   `json:"validUntilOffsetMs"`
	ExpiresAtOffsetMs  int64   `json:"expiresAtOffsetMs"`
	DriverZone         string  `json:"driverZone"`
	RadiusM            int     `json:"radiusM"`
	Offers             []offer `json:"offers"`
	OrderID            int     `json:"orderId"`
	PickupM            int     `json:"pickupM"`
	Price              int     `json:"price"`
	Wave               int     `json:"wave"`
}

type offer struct {
	OrderID int  `json:"orderId"`
	PickupM *int `json:"pickupM"`
}

func (r *Repository) LoadShift(ctx context.Context, shiftID int) (domain.Shift, error) {
	if err := ctx.Err(); err != nil {
		return domain.Shift{}, err
	}

	path := filepath.Join(r.dir, fmt.Sprintf("%d.json", shiftID))
	data, err := os.ReadFile(path)
	if err != nil {
		return domain.Shift{}, fmt.Errorf("read simulation %d: %w", shiftID, err)
	}

	var raw simulation
	if err := json.Unmarshal(data, &raw); err != nil {
		return domain.Shift{}, fmt.Errorf("parse simulation %d: %w", shiftID, err)
	}
	if raw.ShiftID != shiftID {
		return domain.Shift{}, fmt.Errorf("simulation %s: shiftId=%d, want %d", path, raw.ShiftID, shiftID)
	}

	start, err := parseTime(raw.ShiftStart)
	if err != nil {
		return domain.Shift{}, fmt.Errorf("simulation %d shiftStart: %w", shiftID, err)
	}
	end, err := parseTime(raw.ShiftEnd)
	if err != nil {
		return domain.Shift{}, fmt.Errorf("simulation %d shiftEnd: %w", shiftID, err)
	}

	orders := make(map[int]domain.Order, len(raw.Orders))
	for _, view := range raw.Orders {
		orders[view.OrderID] = domain.Order{
			ID:               view.OrderID,
			FromZone:         normalizeZone(view.FromZone),
			ToZone:           normalizeZone(view.ToZone),
			TripDistanceM:    view.TripDistanceM,
			TripDurationS:    view.TripDurationS,
			PassengerPrice:   view.PassengerPrice,
			RecommendedPrice: view.RecommendedPrice,
		}
	}

	feed := make([]domain.FeedSnapshot, 0, len(raw.Events))
	notifications := make([]domain.Notification, 0, len(raw.Events))

	for _, event := range raw.Events {
		if err := ctx.Err(); err != nil {
			return domain.Shift{}, err
		}

		ts, err := parseTime(event.TS)
		if err != nil {
			return domain.Shift{}, fmt.Errorf("simulation %d event %q: %w", shiftID, event.Type, err)
		}

		switch event.Type {
		case "feed":
			availableUntil := start.Add(time.Duration(event.ValidUntilOffsetMs) * time.Millisecond)
			if event.ValidUntilOffsetMs <= event.OffsetMs {
				availableUntil = ts
			}
			offers := make([]domain.Offer, 0, len(event.Offers))
			for _, item := range event.Offers {
				offers = append(offers, domain.Offer{
					OrderID: item.OrderID,
					PickupM: item.PickupM,
				})
			}
			feed = append(feed, domain.FeedSnapshot{
				ShiftID:        raw.ShiftID,
				DriverID:       raw.DriverID,
				TS:             ts,
				AvailableUntil: availableUntil,
				DriverZone:     normalizeZone(event.DriverZone),
				RadiusM:        event.RadiusM,
				Offers:         offers,
			})
		case "notification":
			expiresAt := start.Add(time.Duration(event.ExpiresAtOffsetMs) * time.Millisecond)
			if event.ExpiresAtOffsetMs <= event.OffsetMs {
				expiresAt = ts.Add(10 * time.Second)
			}
			notifications = append(notifications, domain.Notification{
				ShiftID:    raw.ShiftID,
				DriverID:   raw.DriverID,
				OrderID:    event.OrderID,
				SentTS:     ts,
				ExpiresAt:  expiresAt,
				DriverZone: normalizeZone(event.DriverZone),
				Price:      event.Price,
				PickupM:    event.PickupM,
				Wave:       event.Wave,
			})
		}
	}

	sort.SliceStable(feed, func(i, j int) bool {
		return feed[i].TS.Before(feed[j].TS)
	})
	sort.SliceStable(notifications, func(i, j int) bool {
		return notifications[i].SentTS.Before(notifications[j].SentTS)
	})

	return domain.Shift{
		ID:            raw.ShiftID,
		DriverID:      raw.DriverID,
		Start:         start,
		End:           end,
		Orders:        orders,
		Feed:          feed,
		Notifications: notifications,
	}, nil
}

func parseTime(value string) (time.Time, error) {
	if parsed, err := time.ParseInLocation("2006-01-02T15:04:05", value, time.Local); err == nil {
		return parsed, nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("unsupported time %q", value)
	}
	return parsed, nil
}

func normalizeZone(value string) string {
	if value == "" {
		return "other"
	}
	return value
}
