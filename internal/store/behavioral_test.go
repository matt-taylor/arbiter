package store

import (
	"errors"
	"testing"
)

func TestStore_MissingHost(t *testing.T) {
	s := setupTestDB(t)

	found, err := s.GetByHost("pickem.example")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if found != nil {
		t.Fatal("missing host must not invent a row")
	}

	listed, err := s.List()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(listed) != 0 {
		t.Fatalf("expected no rows, got %d", len(listed))
	}
}

func TestStore_ExplicitMode(t *testing.T) {
	s := setupTestDB(t)

	for _, mode := range []string{"shadow", "enforce", "disabled"} {
		created, err := s.Create(&HostPolicy{
			Host:               mode + ".example",
			KillswitchRequired: true,
			BehavioralMode:     mode,
		})
		if err != nil {
			t.Fatalf("create %s: %v", mode, err)
		}
		if created.BehavioralMode != mode {
			t.Fatalf("mode %s read back as %q", mode, created.BehavioralMode)
		}
	}
}

func TestStore_MissingModeReadsShadow(t *testing.T) {
	s := setupTestDB(t)

	created, err := s.Create(&HostPolicy{
		Host:               "unset.example",
		KillswitchRequired: false,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.BehavioralMode != "shadow" {
		t.Fatalf("missing mode read as %q", created.BehavioralMode)
	}
	if created.Capacity != nil || created.LeakNum != nil || created.LeakDen != nil || created.DistinctPathRetentionS != nil || created.CooldownS != nil || created.YellowPairWindowS != nil || created.YellowQuietS != nil {
		t.Fatalf("missing overrides were filled: %+v", created)
	}
}

func TestStore_CapacityOverrideLeavesOtherDefaultsUnset(t *testing.T) {
	s := setupTestDB(t)
	capacity := 12
	cooldown := [4]int{30, 60, 120, 300}

	created, err := s.Create(&HostPolicy{
		Host:           "override.example",
		BehavioralMode: "enforce",
		Capacity:       &capacity,
		CooldownS:      &cooldown,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.Capacity == nil || *created.Capacity != 12 {
		t.Fatalf("capacity = %v", created.Capacity)
	}
	if created.CooldownS == nil || *created.CooldownS != cooldown {
		t.Fatalf("cooldown = %v", created.CooldownS)
	}
	if created.LeakNum != nil || created.LeakDen != nil || created.DistinctPathRetentionS != nil || created.YellowPairWindowS != nil || created.YellowQuietS != nil {
		t.Fatal("unset overrides were replaced with evaluator defaults")
	}
	if created.BehavioralMode != "enforce" {
		t.Fatalf("mode = %q", created.BehavioralMode)
	}
}

func TestStore_RejectsUnknownMode(t *testing.T) {
	s := setupTestDB(t)

	_, err := s.Create(&HostPolicy{
		Host:           "bad.example",
		BehavioralMode: "block",
	})
	if !errors.Is(err, ErrUnknownBehavioralMode) {
		t.Fatalf("expected unknown mode error, got %v", err)
	}
	found, err := s.GetByHost("bad.example")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if found != nil {
		t.Fatal("rejected mode must not write a row")
	}
}

func TestStore_RejectsNonPositiveOverride(t *testing.T) {
	s := setupTestDB(t)
	zero := 0
	_, err := s.Create(&HostPolicy{
		Host:     "zero.example",
		Capacity: &zero,
	})
	if !errors.Is(err, ErrInvalidBehavioralOverride) {
		t.Fatalf("expected invalid override, got %v", err)
	}

	badCooldown := [4]int{30, 0, 120, 300}
	_, err = s.Create(&HostPolicy{
		Host:      "cooldown.example",
		CooldownS: &badCooldown,
	})
	if !errors.Is(err, ErrInvalidBehavioralOverride) {
		t.Fatalf("expected invalid cooldown, got %v", err)
	}
}
