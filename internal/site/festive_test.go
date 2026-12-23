package site

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestFestiveLookFollowsTheChoiceOrTheDate(t *testing.T) {
	for day, want := range map[string]string{
		"2026-10-16": "", "2026-10-17": "halloween", "2026-11-01": "halloween", "2026-11-02": "",
		"2026-12-01": "christmas", "2026-12-26": "christmas", "2026-12-27": "winter", "2026-12-30": "newyear",
		"2027-01-02": "newyear", "2027-01-03": "winter", "2027-02-10": "valentines", "2027-02-15": "winter",
		"2028-02-29": "winter", "2027-03-01": "", "2027-03-20": "spring", "2027-07-01": "",
	} {
		now, err := time.Parse(time.DateOnly, day)
		if err != nil {
			t.Fatal(err)
		}
		if got := (Settings{Festive: ByDate}).FestiveNow(now); got != want {
			t.Errorf("%s: %q, want %q", day, got, want)
		}
		if (Settings{}).FestiveNow(now) != "" || (Settings{Festive: "halloween"}).FestiveNow(now) != "halloween" {
			t.Error("the date changed a fixed choice on", day)
		}
	}
}

func TestFestiveLookIsOffUntilChosenAndKeepsTheRest(t *testing.T) {
	ctx := context.Background()
	s, store := service(t, "1.0.0")
	v := s.Settings()
	if v.Festive != "" {
		t.Fatal("a festive look starts on")
	}
	v.Festive = "carnival"
	if err := s.Save(ctx, "owner", v); !errors.Is(err, ErrSettings) {
		t.Fatal(err)
	}
	v.Festive, v.Preset, v.Accent, v.Name = "winter", "forest", "#3b82f6", "Ours"
	if err := s.Save(ctx, "owner", v); err != nil {
		t.Fatal(err)
	}
	v = reopen(t, store, "1.0.0").Settings()
	if v.Festive != "winter" || v.Preset != "forest" || v.Accent != "#3b82f6" || v.Name != "Ours" {
		t.Fatal(v)
	}
}
