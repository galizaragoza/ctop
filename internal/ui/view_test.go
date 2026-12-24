package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/x02/ctop/internal/agents"
	"github.com/x02/ctop/internal/sysmon"
)

// fixture returns a model populated with representative data.
func fixture() Model {
	now := time.Now()
	m := New(nil, nil, Options{Interval: 2 * time.Second, AgentInterval: 5 * time.Second})
	m.sys = sysmon.Snapshot{
		Time: now, Uptime: 30 * time.Hour, Load: [3]float64{0.5, 0.4, 0.3},
		CPU:   sysmon.CPU{Model: "Test CPU", Total: 42, Cores: []float64{10, 90, 55, 0}, Temp: 51},
		Mem:   sysmon.Memory{Total: 32 << 30, Used: 9 << 30, Cached: 12 << 30, SwapTotal: 8 << 30},
		Disks: []sysmon.Disk{{Mount: "/", Total: 500 << 30, Used: 300 << 30}},
		Net:   sysmon.Net{RxRate: 2048, TxRate: 512},
	}
	for i := range 60 {
		m.sys.Procs = append(m.sys.Procs, sysmon.Process{
			PID: 100 + i, User: "user", Name: "proc", Cmd: fmt.Sprintf("/usr/bin/proc --number %d 世界", i), CPU: float64(i % 7), RSS: uint64(i) << 20,
		})
		m.cpuHist = push(m.cpuHist, float64(i))
		m.rxHist = push(m.rxHist, float64(i*100))
		m.txHist = push(m.txHist, float64(i*10))
	}
	m.sys.Procs = append(m.sys.Procs, sysmon.Process{PID: 7, User: "user", Name: "claude", Cmd: "claude", CPU: 3, RSS: 300 << 20})

	stats := agents.WindowStats{
		Usage: agents.Usage{Input: 500, Output: 480_000, CacheRead: 28_000_000, CacheWrite: 1_300_000},
		Calls: 270, ToolCalls: 320, Sessions: 2,
		Agents: []agents.Breakdown{{Name: "main", Runs: 2, Calls: 90}, {Name: "reviewer", Runs: 3, Calls: 40}},
		Models: []agents.Breakdown{{Name: "claude-opus", Calls: 210}},
		Tools:  []agents.Breakdown{{Name: "Bash", ToolCalls: 200}, {Name: "Read", ToolCalls: 48}},
	}
	claude := agents.Snapshot{
		ID: "claude", Name: "Claude Code", Installed: true, Version: "2.1.0", Plan: "pro",
		ProcNames: []string{"claude"}, DataDir: "/home/user/.claude",
		Limits: []agents.Limit{
			{Name: "session 5h", UsedPercent: 62, ResetsAt: now.Add(time.Hour)},
			{Name: "weekly", UsedPercent: 90, ResetsAt: now.Add(-time.Hour)},
		},
		LimitsAt: now.Add(-3 * time.Minute),
		Windows:  [agents.NumWindows]agents.WindowStats{stats, stats, stats},
		Activity: make([]int64, agents.ActivityBuckets),
		Sessions: []agents.Session{{ID: "abcdef123456", Title: "A session with a 長い title", Last: now, Subagents: 2}},
	}
	claude.Activity[agents.ActivityBuckets-1] = 1000
	m.agents = []agents.Snapshot{
		claude,
		{ID: "codex", Name: "Codex", ProcNames: []string{"codex"}, DataDir: "/home/user/.codex"},
	}
	m.agentsReady = true
	return m
}

// TestRenderFillsScreen checks that every layout produces exactly
// width×height cells, which is what keeps the panels aligned.
func TestRenderFillsScreen(t *testing.T) {
	sizes := [][2]int{{minWidth, minHeight}, {80, 24}, {100, 30}, {119, 40}, {120, 30}, {170, 50}, {250, 70}}
	variants := map[string]func(*Model){
		"default":      func(*Model) {},
		"agents view":  func(m *Model) { m.showAgents = true },
		"scanning":     func(m *Model) { m.agentsReady, m.agents = false, nil },
		"none found":   func(m *Model) { m.agents = m.agents[1:] },
		"both present": func(m *Model) { m.agents[1] = m.agents[0]; m.agents[1].ID = "codex" },
		"no usage":     func(m *Model) { m.agents[0].Windows = [agents.NumWindows]agents.WindowStats{} },
		"empty":        func(m *Model) { *m = New(nil, nil, Options{}) },
	}
	variants["dashboard, both present"] = func(m *Model) { variants["both present"](m); m.hidden = 1 }
	variants["dashboard, no usage"] = func(m *Model) { variants["no usage"](m); m.hidden = 1 }
	variants["dashboard, quiet window"] = func(m *Model) {
		m.agents[0].Windows[m.window] = agents.WindowStats{}
		m.hidden = 1
	}
	// Every combination of the system, Claude and Codex panels.
	for hidden := panelSet(1); hidden < 1<<3; hidden++ {
		variants[fmt.Sprintf("hidden %03b", hidden)] = func(m *Model) { m.hidden = hidden }
		variants[fmt.Sprintf("hidden %03b, agents view", hidden)] = func(m *Model) { m.hidden, m.showAgents = hidden, true }
	}
	for name, mutate := range variants {
		for _, size := range sizes {
			m := fixture()
			mutate(&m)
			m.width, m.height = size[0], size[1]
			lines := strings.Split(m.render(), "\n")
			if len(lines) != m.height {
				t.Errorf("%s %dx%d: %d lines", name, m.width, m.height, len(lines))
			}
			for i, line := range lines {
				if w := lipgloss.Width(line); w != m.width {
					t.Errorf("%s %dx%d: line %d is %d cells wide", name, m.width, m.height, i, w)
					break
				}
			}
		}
	}
}

func TestProcRows(t *testing.T) {
	m := fixture()
	rows := m.procRows()
	for i := 1; i < len(rows); i++ {
		if rows[i].CPU > rows[i-1].CPU {
			t.Fatalf("row %d out of CPU order", i)
		}
	}

	m.agentsOnly = true
	rows = m.procRows()
	if len(rows) != 1 || rows[0].PID != 7 || rows[0].agent != 0 {
		t.Errorf("agents-only rows = %+v", rows)
	}
}

func TestKeys(t *testing.T) {
	m := fixture()
	m.width, m.height = 170, 50
	press := func(code rune, text string) {
		next, _ := m.Update(tea.KeyPressMsg{Code: code, Text: text})
		m = next.(Model)
	}

	press('s', "s")
	if m.sort != sortMem {
		t.Errorf("sort = %v after s", m.sort)
	}
	press(tea.KeyTab, "")
	if m.window != agents.Window7d {
		t.Errorf("window = %v after tab", m.window)
	}
	for range 500 {
		press(tea.KeyDown, "")
	}
	if limit := len(m.procRows()) - m.layout().procVisible(); m.scroll != limit {
		t.Errorf("scroll = %d, want it clamped to %d", m.scroll, limit)
	}
	for i, want := range []panelSet{0b001, 0b011, 0b111} {
		key := rune('1' + i)
		press(key, string(key))
		if m.hidden != want {
			t.Errorf("hidden = %03b after %c, want %03b", m.hidden, key, want)
		}
	}
	if out := m.render(); !strings.Contains(out, "all panels hidden") {
		t.Error("no hint with every panel hidden")
	}
	press('4', "4") // no such panel
	press('2', "2")
	if out := m.render(); m.hidden != 0b101 || !strings.Contains(out, "claude code") || strings.Contains(out, "codex") || strings.Contains(out, "COMMAND") {
		t.Errorf("hidden = %03b, want only the Claude panel drawn", m.hidden)
	}
	press('p', "p")
	if next, cmd := m.Update(sysTickMsg{}); !next.(Model).paused || cmd == nil {
		t.Error("pause did not hold the ticker")
	}
}

func TestHumanFormats(t *testing.T) {
	for in, want := range map[int64]string{999: "999", 1500: "1.50k", 12_345: "12.3k", 2_100_000: "2.10M", 208_000_000: "208M"} {
		if got := humanCount(in); got != want {
			t.Errorf("humanCount(%d) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[float64]string{512: "512B", 1536: "1.50K", 33.6e9: "31.3G"} {
		if got := humanBytes(in); got != want {
			t.Errorf("humanBytes(%v) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[time.Duration]string{45 * time.Second: "45s", 72 * time.Minute: "1h 12m", 80 * time.Hour: "3d 8h"} {
		if got := humanDuration(in); got != want {
			t.Errorf("humanDuration(%v) = %q, want %q", in, got, want)
		}
	}
}
