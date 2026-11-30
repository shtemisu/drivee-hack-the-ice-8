package domain

import (
	"errors"
	"fmt"
	"slices"
)

var ErrInvalidSettings = errors.New("invalid driver settings")

type DriverSettings struct {
	MinPrice             *int32
	DesiredIncomePerHour *int32
	MaxOrderDistanceKm   *float64
	MaxPickupDistanceKm  *float64
	PriorityZoneIDs      []int64
	IgnoredZoneIDs       []int64
}

func NewDriverSettings(
	minPrice *int32,
	desiredIncomePerHour *int32,
	maxOrderDistanceKm *float64,
	maxPickupDistanceKm *float64,
	priorityZoneIDs []int64,
	ignoredZoneIDs []int64,
) (DriverSettings, error) {
	settings := DriverSettings{
		MinPrice:             minPrice,
		DesiredIncomePerHour: desiredIncomePerHour,
		MaxOrderDistanceKm:   maxOrderDistanceKm,
		MaxPickupDistanceKm:  maxPickupDistanceKm,
		PriorityZoneIDs:      slices.Clone(priorityZoneIDs),
		IgnoredZoneIDs:       slices.Clone(ignoredZoneIDs),
	}

	err := settings.validate()
	if err != nil {
		return DriverSettings{}, err
	}

	return settings, nil
}

func (s *DriverSettings) validate() error {
	if s.MinPrice != nil && *s.MinPrice < 0 {
		return fmt.Errorf("%w: min_price must be non-negative", ErrInvalidSettings)
	}
	if s.DesiredIncomePerHour != nil && *s.DesiredIncomePerHour < 0 {
		return fmt.Errorf("%w: desired_income_per_hour must be non-negative", ErrInvalidSettings)
	}
	if s.MaxOrderDistanceKm != nil && *s.MaxOrderDistanceKm < 0 {
		return fmt.Errorf("%w: max_order_distance_km must be non-negative", ErrInvalidSettings)
	}
	if s.MaxPickupDistanceKm != nil && *s.MaxPickupDistanceKm < 0 {
		return fmt.Errorf("%w: max_pickup_distance_km must be non-negative", ErrInvalidSettings)
	}

	for _, zoneID := range s.PriorityZoneIDs {
		if zoneID <= 0 {
			return fmt.Errorf("%w: priority zone id must be positive", ErrInvalidSettings)
		}
	}
	for _, zoneID := range s.IgnoredZoneIDs {
		if zoneID <= 0 {
			return fmt.Errorf("%w: ignored zone id must be positive", ErrInvalidSettings)
		}
	}

	return nil
}
