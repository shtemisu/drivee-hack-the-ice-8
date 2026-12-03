package settings

import (
	"context"
	"testing"

	"personal-ai-assistant/internal/domain"
)

func TestMemoryStoresAndCopiesSettings(t *testing.T) {
	store := NewMemory()
	ctx := context.Background()

	initial, err := store.Get(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if initial.MinPrice != 0 || len(initial.IgnoreZones) != 0 {
		t.Fatalf("empty settings: %+v", initial)
	}

	zones := []string{"other"}
	if err := store.Update(ctx, 10, domain.DriverSettings{
		MinPrice:    300,
		IgnoreZones: zones,
	}); err != nil {
		t.Fatal(err)
	}

	// Меняем срез после сохранения: хранилище не должно измениться.
	zones[0] = "5"

	got, err := store.Get(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if got.MinPrice != 300 || len(got.IgnoreZones) != 1 || got.IgnoreZones[0] != "other" {
		t.Fatalf("settings: %+v", got)
	}

	// И возвращённый срез тоже не должен менять хранилище.
	got.IgnoreZones[0] = "7"
	again, err := store.Get(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if again.IgnoreZones[0] != "other" {
		t.Fatalf("stored zones changed: %+v", again.IgnoreZones)
	}
}
