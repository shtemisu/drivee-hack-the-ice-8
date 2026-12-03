package demand

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const demandCSV = `zone,slot_start,orders,rides,cancelled_no_driver,avg_passenger_price,drivers_in_feed,drivers_with_bids
1,2025-12-01 10:00:00,1,1,0,200,10,2
2,2025-12-01 10:00:00,5,4,1,350,20,5
1,2025-12-01 18:00:00,10,9,1,400,30,8
2,2025-12-01 18:00:00,3,3,0,300,10,2
`

const distancesCSV = `zone_a,zone_b,distance_km
1,2,5.0
`

func TestBestZone(t *testing.T) {
	advisor := loadTestAdvisor(t)

	advice, ok := advisor.BestZone("1", time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local))
	if !ok {
		t.Fatal("expected advice")
	}
	if advice.Zone != "2" || advice.Orders != 5 || advice.CurrentOrders != 1 {
		t.Fatalf("advice: %+v", advice)
	}
	if advice.DistanceKm != 5 || advice.EtaMinutes != 12 {
		t.Fatalf("distance/eta: %+v", advice)
	}
}

func TestBestTime(t *testing.T) {
	advisor := loadTestAdvisor(t)

	advice, ok := advisor.BestTime("1", time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local))
	if !ok {
		t.Fatal("expected advice")
	}
	if advice.Hour != 18 || advice.Orders != 10 || advice.CurrentOrders != 1 {
		t.Fatalf("advice: %+v", advice)
	}
}

func TestNoBetterZone(t *testing.T) {
	advisor := loadTestAdvisor(t)

	if _, ok := advisor.BestZone("1", time.Date(2025, 12, 1, 18, 7, 0, 0, time.Local)); ok {
		t.Fatal("zone 1 already has the most orders")
	}
}

func loadTestAdvisor(t *testing.T) *Advisor {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "zone_demand.csv", demandCSV)
	writeFile(t, dir, "zone_distances.csv", distancesCSV)
	advisor, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return advisor
}

func writeFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
