package simsource

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const testSimulation = `{
  "shiftId": 40792,
  "driverId": 250,
  "shiftStart": "2025-12-01T00:00:00",
  "shiftEnd": "2025-12-01T00:47:08",
  "orders": {
    "1644959": {
      "orderId": 1644959,
      "fromZone": "5",
      "toZone": "53",
      "tripDistanceM": 2481,
      "tripDurationS": 415,
      "passengerPrice": 200,
      "recommendedPrice": 200,
      "priceRatio": 1.0
    }
  },
  "events": [
    {
      "type": "feed",
      "ts": "2025-12-01T00:00:10",
      "offsetMs": 10000,
      "validUntilOffsetMs": 30000,
      "driverZone": "5",
      "radiusM": 15000,
      "offers": [{"orderId": 1644959, "pickupM": 500, "pickupEtaS": 200}]
    },
    {
      "type": "notification",
      "ts": "2025-12-01T00:00:05",
      "offsetMs": 5000,
      "expiresAtOffsetMs": 20000,
      "orderId": 1644959,
      "pickupM": 1200,
      "pickupEtaS": 300,
      "price": 250,
      "wave": 1,
      "driverZone": "5"
    }
  ]
}`

func TestLoadShift(t *testing.T) {
	dir := t.TempDir()
	writeSimulation(t, dir, "40792.json", testSimulation)

	shift, err := New(dir).LoadShift(context.Background(), 40792)
	if err != nil {
		t.Fatal(err)
	}

	if shift.ID != 40792 || shift.DriverID != 250 {
		t.Fatalf("shift: %+v", shift)
	}
	if shift.Start.Format("2006-01-02T15:04:05") != "2025-12-01T00:00:00" {
		t.Fatalf("start: %v", shift.Start)
	}
	if shift.End.Format("2006-01-02T15:04:05") != "2025-12-01T00:47:08" {
		t.Fatalf("end: %v", shift.End)
	}

	order, ok := shift.Orders[1644959]
	if !ok {
		t.Fatal("order 1644959 is missing")
	}
	if order.FromZone != "5" || order.ToZone != "53" || order.PassengerPrice != 200 {
		t.Fatalf("order: %+v", order)
	}

	if len(shift.Feed) != 1 {
		t.Fatalf("feed: %d", len(shift.Feed))
	}
	feed := shift.Feed[0]
	if !feed.AvailableUntil.Equal(shift.Start.Add(30 * time.Second)) {
		t.Fatalf("available until: %v", feed.AvailableUntil)
	}
	if len(feed.Offers) != 1 || feed.Offers[0].OrderID != 1644959 ||
		feed.Offers[0].PickupM == nil || *feed.Offers[0].PickupM != 500 {
		t.Fatalf("offers: %+v", feed.Offers)
	}

	if len(shift.Notifications) != 1 {
		t.Fatalf("notifications: %d", len(shift.Notifications))
	}
	n := shift.Notifications[0]
	if !n.ExpiresAt.Equal(shift.Start.Add(20*time.Second)) || n.Price != 250 || n.PickupM != 1200 {
		t.Fatalf("notification: %+v", n)
	}
}

func TestLoadShiftMissing(t *testing.T) {
	_, err := New(t.TempDir()).LoadShift(context.Background(), 1)
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestLoadShiftBrokenJSON(t *testing.T) {
	dir := t.TempDir()
	writeSimulation(t, dir, "1.json", "{")

	_, err := New(dir).LoadShift(context.Background(), 1)
	if err == nil {
		t.Fatal("expected error")
	}
}

func writeSimulation(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
