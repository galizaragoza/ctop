package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/x02/ctop/internal/agents"
)

// screen renders m at w×h without styling.
func screen(m Model, w, h int) string {
	m.width, m.height = w, h
	return ansi.Strip(m.render())
}

func TestDashboard(t *testing.T) {
	m := fixture()
	m.hidden = 0b001
	m.agents[0].Limits[0].Window = 5 * time.Hour
	m.agents[0].Windows[m.window].Tools[0].Name = "mcp__server__update_plan"

	out := screen(m, 170, 50)
	for _, want := range []string{
		"cache hit", "96%", // 28M of 29.3M prompt tokens
		"tools/call", "1.2", // 320 / 270
		"token mix", "cache read", "models", "tools", "mcp·update_plan",
		"-12h", "now", "peak 1.00k",
		"at reset", "project", "usage by window",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("dashboard lacks %q", want)
		}
	}
	if t.Failed() {
		t.Log("\n" + out)
	}

	// Short terminals keep the limits and headline and lose the sessions.
	out = screen(m, 120, 20)
	if !strings.Contains(out, "session 5h") || !strings.Contains(out, "cache hit") || strings.Contains(out, "recent sessions") {
		t.Errorf("wrong sections kept on a short terminal:\n%s", out)
	}
	// A narrow agent view stays single-column but shows the headline.
	out = screen(m, 80, 40)
	if !strings.Contains(out, "cache hit") || strings.Contains(out, "token mix") {
		t.Errorf("unexpected narrow view:\n%s", out)
	}
}

func TestCombinedViewUnchanged(t *testing.T) {
	out := screen(fixture(), 170, 50)
	for _, s := range []string{"cache hit", "at reset", "token mix"} {
		if strings.Contains(out, s) {
			t.Errorf("combined view shows %q", s)
		}
	}
}

// TestPaceUsesReportTime checks that an old report is not diluted by the
// time that has passed since.
func TestPaceUsesReportTime(t *testing.T) {
	now := time.Now()
	l := agents.Limit{UsedPercent: 50, ResetsAt: now.Add(2 * time.Hour), Window: 5 * time.Hour}
	// 50% after 1h of the window: full 1h after the report, so long since.
	if got := ansi.Strip(paceText(l, now.Add(-2*time.Hour), now)); got != "likely full by now" {
		t.Errorf("stale pace = %q", got)
	}
	if got := ansi.Strip(paceText(l, now, now)); got != "≈83% at reset" {
		t.Errorf("fresh pace = %q", got)
	}
	l.UsedPercent = 75
	if got := ansi.Strip(paceText(l, now, now)); got != "full in 1h 0m" {
		t.Errorf("fast pace = %q", got)
	}
}

func TestHeadlineEmptyWindow(t *testing.T) {
	out := ansi.Strip(strings.Join(headlineLines(&agents.WindowStats{}, agents.Window5h, 118, time.Now()), "\n"))
	if strings.Contains(out, "NaN") || strings.Contains(out, "Inf") || !strings.Contains(out, "–") {
		t.Errorf("empty headline = %q", out)
	}
}

func TestPerHourAfterMidnight(t *testing.T) {
	now := time.Date(2026, 1, 2, 0, 1, 0, 0, time.Local)
	if got := perHour(6000, agents.WindowToday, now); got != 6000 {
		t.Errorf("perHour = %d, want no extrapolation", got)
	}
	if got := perHour(5000, agents.Window5h, now); got != 1000 {
		t.Errorf("perHour = %d", got)
	}
}

func TestStackedBar(t *testing.T) {
	for _, vals := range [][]int64{{1_000_000, 1, 1, 1}, {1, 1, 1, 1}, {0, 5, 0, 0}, {0, 0, 0, 0}, {997, 1, 1, 1}} {
		cells := splitCells(vals, 20)
		var sum, total int64
		for i, c := range cells {
			sum += int64(c)
			total += vals[i]
			if (vals[i] > 0) != (c > 0) {
				t.Errorf("%v: part %d has %d cells", vals, i, c)
			}
		}
		if total > 0 && sum != 20 {
			t.Errorf("%v: %d cells", vals, sum)
		}
	}
}

func TestStretch(t *testing.T) {
	if got := stretch([]float64{1, 2, 3}, 6); !slices.Equal(got, []float64{1, 1, 2, 2, 3, 3}) {
		t.Errorf("stretch = %v", got)
	}
	if got := axis(60); lipgloss.Width(got) != 60 || !strings.HasSuffix(got, "now") {
		t.Errorf("axis = %q", got)
	}
}

func TestPercent(t *testing.T) {
	for want, in := range map[string][2]int64{"–": {0, 0}, "0%": {0, 9}, "<1%": {1, 1000}, "50%": {1, 2}, "100%": {3, 3}} {
		if got := percent(in[0], in[1]); got != want {
			t.Errorf("percent(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestLimitsNote(t *testing.T) {
	const note = "logged out"
	s := fixture().agents[0]
	s.LimitsNote = note
	for _, limits := range [][]agents.Limit{s.Limits, nil} {
		s.Limits = limits
		out := ansi.Strip(strings.Join(limitLines(&s, 68, time.Now(), false), "\n"))
		if !strings.Contains(out, note) || strings.Contains(out, "not reported yet") {
			t.Errorf("limits = %q", out)
		}
	}
}
