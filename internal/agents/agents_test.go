package agents

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// write creates path (and its parent directories) with the given lines.
func write(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func find(t *testing.T, rows []Breakdown, name string) Breakdown {
	t.Helper()
	for _, b := range rows {
		if b.Name == name {
			return b
		}
	}
	t.Fatalf("no row named %q in %+v", name, rows)
	return Breakdown{}
}

func TestFileSetTailsIncrementally(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "log.jsonl")
	long := strings.Repeat("x", 600<<10) // longer than the read buffer

	var set fileSet[[]string]
	sync := func() []string {
		t.Helper()
		err := set.sync(dir, time.Time{},
			func(string) bool { return true },
			func(string) []string { return nil },
			func(lines *[]string, line []byte) { *lines = append(*lines, string(line)) })
		if err != nil {
			t.Fatal(err)
		}
		for lines := range set.states() {
			return *lines
		}
		return nil
	}

	if err := os.WriteFile(path, []byte("one\n"+long+"\npart"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := sync(); len(got) != 2 || got[0] != "one" || got[1] != long {
		t.Fatalf("first sync: got %d lines, want the 2 complete ones", len(got))
	}

	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(f, "ial\nthree\n")
	f.Close()
	if got := sync(); len(got) != 4 || got[2] != "partial" || got[3] != "three" {
		t.Fatalf("second sync: got %q, want the completed line and the new one", got[2:])
	}

	os.Remove(path)
	if got := sync(); got != nil {
		t.Errorf("state kept for a removed file: %d lines", len(got))
	}
}

func TestClaudeSnapshot(t *testing.T) {
	now := time.Now()
	ts := now.Add(-time.Minute).UTC().Format(time.RFC3339)
	old := now.Add(-48 * time.Hour).UTC().Format(time.RFC3339)
	dir := filepath.Join(t.TempDir(), ".claude")

	assistant := func(at, id, model string, out int, block string) string {
		return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"cwd":"/work/app","version":"2.1.0",`+
			`"message":{"id":%q,"model":%q,"usage":{"input_tokens":10,"output_tokens":%d,`+
			`"cache_read_input_tokens":1000,"cache_creation_input_tokens":100,`+
			`"output_tokens_details":{"thinking_tokens":5}},"content":[%s]}}`, at, id, model, out, block)
	}
	const text = `{"type":"text"}`
	tool := func(name string) string { return fmt.Sprintf(`{"type":"tool_use","name":%q}`, name) }

	session := filepath.Join(dir, "projects", "-work-app", "sess-1")
	write(t, session+".jsonl",
		`{"type":"user","timestamp":"`+ts+`","message":{"content":"mentions \"type\":\"assistant\" in passing"}}`,
		`{"type":"ai-title","aiTitle":"Fix the parser"}`,
		// One API message split over two records: usage must count once,
		// taking the later figure, while both tool calls count.
		assistant(ts, "msg_1", "claude-opus", 20, tool("Bash")),
		assistant(ts, "msg_1", "claude-opus", 50, tool("Read")),
		assistant(old, "msg_0", "claude-opus", 7, text),
		`{"type":"assistant","timestamp":"`+ts+`","isApiErrorMessage":true,"message":{"id":"x","model":"<synthetic>","usage":{"output_tokens":999}}}`,
		`not json`,
	)
	write(t, filepath.Join(session, "subagents", "agent-a1.jsonl"),
		assistant(ts, "msg_2", "claude-sonnet", 30, tool("Grep")))
	write(t, filepath.Join(session, "subagents", "agent-a1.meta.json"), `{"agentType":"reviewer"}`)
	write(t, filepath.Join(filepath.Dir(dir), ".claude.json"), fmt.Sprintf(
		`{"oauthAccount":{"organizationType":"claude_pro"},"cachedUsageUtilization":{"fetchedAtMs":%d,`+
			`"utilization":{"limits":[{"kind":"session","percent":62,"resets_at":%q}]}}}`,
		now.UnixMilli(), now.Add(time.Hour).UTC().Format(time.RFC3339Nano)))

	snap := NewClaude(dir).Snapshot(now)
	if !snap.Installed || snap.Version != "2.1.0" || snap.Plan != "pro" {
		t.Errorf("installed=%v version=%q plan=%q", snap.Installed, snap.Version, snap.Plan)
	}
	if len(snap.Limits) != 1 || snap.Limits[0].Name != "session 5h" || snap.Limits[0].UsedPercent != 62 {
		t.Errorf("limits = %+v", snap.Limits)
	}

	today := snap.Windows[Window5h]
	wantUsage := Usage{Input: 20, Output: 80, CacheRead: 2000, CacheWrite: 200, Reasoning: 10}
	if today.Calls != 2 || today.ToolCalls != 3 || today.Sessions != 1 || today.Usage != wantUsage {
		t.Errorf("5h window = %+v", today)
	}
	if main := find(t, today.Agents, mainAgent); main.Runs != 1 || main.Calls != 1 || main.ToolCalls != 2 {
		t.Errorf("main agent = %+v", main)
	}
	if sub := find(t, today.Agents, "reviewer"); sub.Runs != 1 || sub.Calls != 1 || sub.Usage.Output != 30 {
		t.Errorf("subagent = %+v", sub)
	}
	if week := snap.Windows[Window7d]; week.Calls != 3 || find(t, week.Models, "claude-opus").Calls != 2 {
		t.Errorf("7d window = %+v", week)
	}

	if len(snap.Sessions) != 1 {
		t.Fatalf("sessions = %+v", snap.Sessions)
	}
	if s := snap.Sessions[0]; s.Title != "Fix the parser" || s.Dir != "/work/app" || s.Subagents != 1 || s.Calls != 3 {
		t.Errorf("session = %+v", s)
	}
	if got := snap.Activity[ActivityBuckets-1]; got != today.Usage.Fresh() {
		t.Errorf("latest activity bucket = %d, want %d", got, today.Usage.Fresh())
	}

	// A second snapshot must not double count already parsed lines.
	if again := NewClaude(dir); again.Snapshot(now).Windows[Window7d].Calls != 3 {
		t.Error("fresh provider disagrees")
	}
}

func TestCodexSnapshot(t *testing.T) {
	now := time.Now()
	ts := now.Add(-time.Minute).UTC().Format(time.RFC3339)
	dir := t.TempDir()
	reset := now.Add(2 * time.Hour).Unix()

	usage := `{"input_tokens":1000,"cached_input_tokens":800,"output_tokens":50,"reasoning_output_tokens":20}`
	tokenCount := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count",`+
		`"info":{"last_token_usage":%s},"rate_limits":{"plan_type":"plus",`+
		`"primary":{"used_percent":12.5,"window_minutes":300,"resets_at":%d},"secondary":null}}}`, ts, usage, reset)

	// Current format: usage comes from token_usage_record; the token_count
	// that follows repeats it and must not be counted again.
	write(t, filepath.Join(dir, "sessions", "2026", "01", "01", "rollout-new.jsonl"),
		fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":"thread-1","cwd":"/work","cli_version":"0.9.0","thread_source":"user"}}`, ts),
		fmt.Sprintf(`{"timestamp":%q,"type":"turn_context","payload":{"model":"gpt-x"}}`, ts),
		fmt.Sprintf(`{"timestamp":%q,"type":"response_item","payload":{"type":"message","content":"a function_call\" lookalike"}}`, ts),
		fmt.Sprintf(`{"timestamp":%q,"type":"response_item","payload":{"type":"function_call","name":"shell"}}`, ts),
		fmt.Sprintf(`{"timestamp":%q,"type":"token_usage_record","payload":{"usage":%s}}`, ts, usage),
		tokenCount,
	)
	// Legacy format, written by a spawned agent: usage only in token_count.
	write(t, filepath.Join(dir, "sessions", "2026", "01", "01", "rollout-old.jsonl"),
		fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":"thread-2","thread_source":"subagent","agent_role":"explorer"}}`, ts),
		tokenCount,
	)
	write(t, filepath.Join(dir, "session_index.jsonl"), `{"id":"thread-1","thread_name":"Explain things"}`)

	snap := NewCodex(dir).Snapshot(now)
	if snap.Version != "0.9.0" || snap.Plan != "plus" {
		t.Errorf("version=%q plan=%q", snap.Version, snap.Plan)
	}
	if len(snap.Limits) != 1 || snap.Limits[0].Name != "session 5h" || snap.Limits[0].UsedPercent != 12.5 ||
		snap.Limits[0].ResetsAt.Unix() != reset {
		t.Errorf("limits = %+v", snap.Limits)
	}

	w := snap.Windows[WindowToday]
	if now.Add(-time.Minute).Day() != now.Day() {
		w = snap.Windows[Window5h] // the fixture straddles midnight
	}
	// Cached tokens are split out of the OpenAI-style input count.
	wantUsage := Usage{Input: 400, Output: 100, CacheRead: 1600, Reasoning: 40}
	if w.Calls != 2 || w.ToolCalls != 1 || w.Usage != wantUsage {
		t.Errorf("window = %+v", w)
	}
	if find(t, w.Models, "gpt-x").Calls != 1 || find(t, w.Tools, "shell").ToolCalls != 1 {
		t.Errorf("models = %+v, tools = %+v", w.Models, w.Tools)
	}
	if sub := find(t, w.Agents, "explorer"); sub.Runs != 1 || sub.Calls != 1 {
		t.Errorf("subagent = %+v", sub)
	}
	for _, s := range snap.Sessions {
		if s.ID == "thread-1" && s.Title != "Explain things" {
			t.Errorf("session title = %q", s.Title)
		}
	}
}

func TestNotInstalled(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	missing := filepath.Join(t.TempDir(), "nope")
	for _, p := range []Provider{NewClaude(missing), NewCodex(missing)} {
		if snap := p.Snapshot(time.Now()); snap.Installed {
			t.Errorf("%s reported as installed", snap.Name)
		}
	}
}

func TestClaudeRefreshLimits(t *testing.T) {
	now := time.Now()
	ran := make(chan struct{}, 8)
	c := NewClaude(t.TempDir())
	c.refreshRun = func(context.Context) error { ran <- struct{}{}; return nil }
	// due reports whether a refresh attempt at the given time starts a run.
	due := func(at time.Time) bool {
		c.refreshLimits(at)
		select {
		case <-ran:
			for c.refreshing.Load() {
				time.Sleep(time.Millisecond)
			}
			return true
		case <-time.After(50 * time.Millisecond):
			return false
		}
	}

	c.limitsAt = now.Add(-24 * time.Hour)
	if due(now) {
		t.Error("refreshed while turned off")
	}
	c.RefreshLimits(time.Second)
	if c.refresh != minLimitRefresh {
		t.Errorf("period = %v, want it raised to %v", c.refresh, minLimitRefresh)
	}
	c.RefreshLimits(5 * time.Minute)
	if !due(now) {
		t.Error("stale limits were not refreshed")
	}
	if due(now.Add(time.Minute)) {
		t.Error("refreshed again within the period")
	}
	if !due(now.Add(6 * time.Minute)) {
		t.Error("no retry after a period without new limits")
	}
	c.limitsAt = now.Add(10 * time.Minute)
	if due(now.Add(12 * time.Minute)) {
		t.Error("refreshed limits that are still fresh")
	}
}
