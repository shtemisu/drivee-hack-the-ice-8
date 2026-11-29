package domain

import "testing"

func TestDriverSettingsAllows(t *testing.T) {
	order := Order{
		ID:             1,
		FromZone:       "1",
		ToZone:         "2",
		TripDistanceM:  5000,
		PassengerPrice: 300,
	}

	t.Run("defaults allow everything", func(t *testing.T) {
		if !(DriverSettings{}).Allows(order) {
			t.Fatal("default settings must allow")
		}
	})

	t.Run("min price", func(t *testing.T) {
		if (DriverSettings{MinPrice: 400}).Allows(order) {
			t.Fatal("min_price must filter")
		}
	})

	t.Run("max distance", func(t *testing.T) {
		if (DriverSettings{MaxOrderDistanceM: 3000}).Allows(order) {
			t.Fatal("max distance must filter")
		}
	})

	t.Run("ignore from zone", func(t *testing.T) {
		if (DriverSettings{IgnoreZones: []string{"1"}}).Allows(order) {
			t.Fatal("ignore from zone must filter")
		}
	})

	t.Run("ignore to zone", func(t *testing.T) {
		if (DriverSettings{IgnoreZones: []string{"2"}}).Allows(order) {
			t.Fatal("ignore to zone must filter")
		}
	})
}

func TestDriverSettingsPriority(t *testing.T) {
	order := Order{FromZone: "1", ToZone: "2"}

	if got := (DriverSettings{}).Priority(order); got != 0 {
		t.Fatalf("default priority: got %d", got)
	}
	if got := (DriverSettings{PriorityZones: []string{"2"}}).Priority(order); got != 1 {
		t.Fatalf("priority zone: got %d", got)
	}
}
