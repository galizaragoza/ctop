package agents

import (
	"encoding/json"
	"math"
	"testing"
	"time"
)

func TestLimitPace(t *testing.T) {
	at := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	limit := func(used float64, left time.Duration) Limit {
		return Limit{UsedPercent: used, ResetsAt: at.Add(left), Window: 5 * time.Hour}
	}
	for name, tc := range map[string]struct {
		limit   Limit
		ok      bool
		atReset float64
		fullIn  time.Duration // 0: not before the reset
	}{
		"fills before reset":  {limit(50, 3*time.Hour), true, 125, 2 * time.Hour},
		"lasts until reset":   {limit(40, time.Hour), true, 50, 0},
		"unused":              {limit(0, time.Hour), true, 0, 0},
		"too early":           {limit(5, 5*time.Hour-10*time.Minute), false, 0, 0},
		"already reset":       {limit(50, -time.Minute), false, 0, 0},
		"reset beyond window": {limit(50, 6*time.Hour), false, 0, 0},
		"unknown window":      {Limit{UsedPercent: 50, ResetsAt: at.Add(time.Hour)}, false, 0, 0},
		"unknown reset":       {Limit{UsedPercent: 50, Window: time.Hour}, false, 0, 0},
	} {
		p, ok := tc.limit.Pace(at)
		if ok != tc.ok || math.Abs(p.AtReset-tc.atReset) > 0.01 {
			t.Errorf("%s: Pace = %+v, %v", name, p, ok)
		}
		var want time.Time
		if tc.fullIn > 0 {
			want = at.Add(tc.fullIn)
		}
		if !p.FullAt.Equal(want) {
			t.Errorf("%s: FullAt = %v, want %v", name, p.FullAt, want)
		}
	}
}

func TestLimitWindows(t *testing.T) {
	const week = 7 * 24 * time.Hour
	for name, tc := range map[string]struct {
		json string
		want []time.Duration
	}{
		"current": {`{"cachedUsageUtilization":{"utilization":{"limits":[{"kind":"session"},{"kind":"weekly_all"},{"kind":"weekly_new"},{"kind":"other"}]}}}`,
			[]time.Duration{5 * time.Hour, week, week, 0}},
		"legacy": {`{"cachedUsageUtilization":{"utilization":{"five_hour":{},"seven_day":{}}}}`,
			[]time.Duration{5 * time.Hour, week}},
	} {
		var cfg claudeConfig
		if err := json.Unmarshal([]byte(tc.json), &cfg); err != nil {
			t.Fatal(err)
		}
		c := NewClaude(t.TempDir())
		c.apply(&cfg)
		if len(c.limits) != len(tc.want) {
			t.Fatalf("%s: limits = %+v", name, c.limits)
		}
		for i, want := range tc.want {
			if c.limits[i].Window != want {
				t.Errorf("%s: %s window = %v, want %v", name, c.limits[i].Name, c.limits[i].Window, want)
			}
		}
	}
}
