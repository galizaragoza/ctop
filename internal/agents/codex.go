package agents

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Codex reads the Codex CLI/desktop data directory (~/.codex by default).
//
// Layout it relies on:
//
//	sessions/YYYY/MM/DD/rollout-<time>-<thread>.jsonl  one per thread
//	session_index.jsonl                                thread titles
//
// Rate limits and the plan are taken from the token_count events Codex
// records after every model response.
type Codex struct {
	dir  string
	logs fileSet[codexLog]

	// Cached parse of session_index.jsonl, refreshed when its mtime changes.
	indexMod time.Time
	titles   map[string]string
}

// NewCodex returns a provider for the Codex data directory dir. An empty dir
// selects $CODEX_HOME, falling back to ~/.codex.
func NewCodex(dir string) *Codex {
	if dir == "" {
		dir = os.Getenv("CODEX_HOME")
	}
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".codex")
	}
	return &Codex{dir: dir}
}

// codexLog is the parsing state of one rollout file.
type codexLog struct {
	thread
	model string // model of the current turn
	// hasUsageRecords is set once a token_usage_record is seen. Rollouts
	// from older versions lack them; usage then comes from token_count.
	hasUsageRecords bool

	limits   *codexRateLimits // most recent report in this file
	limitsAt time.Time
}

type codexRecord struct {
	Timestamp time.Time       `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

// codexUsage is OpenAI-style usage, where input_tokens includes the cached
// and cache-written tokens.
type codexUsage struct {
	Input      int64 `json:"input_tokens"`
	Cached     int64 `json:"cached_input_tokens"`
	CacheWrite int64 `json:"cache_write_input_tokens"`
	Output     int64 `json:"output_tokens"`
	Reasoning  int64 `json:"reasoning_output_tokens"`
}

func (u codexUsage) usage() Usage {
	return Usage{
		Input:      max(0, u.Input-u.Cached-u.CacheWrite),
		Output:     u.Output,
		CacheRead:  u.Cached,
		CacheWrite: u.CacheWrite,
		Reasoning:  u.Reasoning,
	}
}

type codexRateLimits struct {
	Primary   *codexLimit `json:"primary"`
	Secondary *codexLimit `json:"secondary"`
	PlanType  string      `json:"plan_type"`
}

type codexLimit struct {
	UsedPercent   float64 `json:"used_percent"`
	WindowMinutes int     `json:"window_minutes"`
	ResetsAt      int64   `json:"resets_at"` // Unix seconds
}

// Snapshot implements [Provider].
func (c *Codex) Snapshot(now time.Time) Snapshot {
	snap := Snapshot{ID: "codex", Name: "Codex"}
	detect(&snap, "codex", c.dir)
	if !snap.Installed {
		return snap
	}

	isRollout := func(path string) bool { return strings.HasSuffix(path, ".jsonl") }
	err := c.logs.sync(filepath.Join(c.dir, "sessions"), now.Add(-Lookback), isRollout, newCodexLog, (*codexLog).handle)
	if err != nil {
		snap.Error = err.Error()
	}

	c.loadTitles()
	var latest *codexLog // log holding the most recent rate-limit report
	for l := range c.logs.states() {
		l.title = c.titles[l.session]
		if l.limits != nil && (latest == nil || l.limitsAt.After(latest.limitsAt)) {
			latest = l
		}
	}
	summarize(&snap, now, func(yield func(*thread) bool) {
		for l := range c.logs.states() {
			if !yield(&l.thread) {
				return
			}
		}
	})

	if latest != nil {
		snap.Plan, snap.LimitsAt = latest.limits.PlanType, latest.limitsAt
		for _, l := range []*codexLimit{latest.limits.Primary, latest.limits.Secondary} {
			if l == nil {
				continue
			}
			limit := Limit{
				Name:        codexWindowName(l.WindowMinutes),
				UsedPercent: l.UsedPercent,
				Window:      time.Duration(l.WindowMinutes) * time.Minute,
			}
			if l.ResetsAt > 0 {
				limit.ResetsAt = time.Unix(l.ResetsAt, 0)
			}
			snap.Limits = append(snap.Limits, limit)
		}
	}
	return snap
}

// codexWindowName names a rate-limit window by its length.
func codexWindowName(minutes int) string {
	switch {
	case minutes == 300:
		return "session 5h"
	case minutes == 7*24*60:
		return "weekly"
	case minutes >= 28*24*60:
		return "monthly"
	case minutes >= 24*60:
		return fmt.Sprintf("%dd window", minutes/(24*60))
	case minutes >= 60:
		return fmt.Sprintf("%dh window", minutes/60)
	default:
		return fmt.Sprintf("%dm window", minutes)
	}
}

func newCodexLog(path string) codexLog {
	// Until session_meta is read, the file name stands in for the thread ID.
	return codexLog{thread: thread{
		session: strings.TrimSuffix(filepath.Base(path), ".jsonl"),
		agent:   mainAgent,
	}}
}

// handle accounts for one rollout line.
func (l *codexLog) handle(line []byte) {
	// Conversation items are the bulk of a rollout; only tool calls matter.
	if bytes.Contains(line, []byte(`"type":"response_item"`)) && !bytes.Contains(line, []byte(`_call"`)) {
		return
	}
	var rec codexRecord
	if json.Unmarshal(line, &rec) != nil {
		return
	}

	switch rec.Type {
	case "session_meta":
		var meta struct {
			ID           string          `json:"id"`
			CWD          string          `json:"cwd"`
			CLIVersion   string          `json:"cli_version"`
			ThreadSource string          `json:"thread_source"`
			Source       json.RawMessage `json:"source"`
			AgentRole    string          `json:"agent_role"`
			AgentName    string          `json:"agent_nickname"`
		}
		if json.Unmarshal(rec.Payload, &meta) != nil {
			return
		}
		if meta.ID != "" {
			l.session = meta.ID
		}
		l.dir, l.version = meta.CWD, meta.CLIVersion
		// A thread spawned by another agent is marked either by a non-user
		// thread_source or, in older rollouts, by a {"subagent": ...} source.
		spawned := meta.ThreadSource != "" && meta.ThreadSource != "user"
		if spawned || meta.AgentRole != "" || bytes.Contains(meta.Source, []byte(`"subagent"`)) {
			l.sub = true
			l.agent = firstNonEmpty(meta.AgentRole, meta.AgentName, meta.ThreadSource, "subagent")
		}

	case "turn_context":
		var turn struct {
			Model string `json:"model"`
		}
		if json.Unmarshal(rec.Payload, &turn) == nil && turn.Model != "" {
			l.model = turn.Model
		}

	case "token_usage_record":
		var p struct {
			Usage codexUsage `json:"usage"`
		}
		if json.Unmarshal(rec.Payload, &p) != nil {
			return
		}
		l.hasUsageRecords = true
		l.events = append(l.events, event{at: rec.Timestamp, model: l.model, usage: p.Usage.usage()})

	case "event_msg":
		var p struct {
			Type string `json:"type"`
			Info *struct {
				Last codexUsage `json:"last_token_usage"`
			} `json:"info"`
			RateLimits *codexRateLimits `json:"rate_limits"`
		}
		if json.Unmarshal(rec.Payload, &p) != nil || p.Type != "token_count" {
			return
		}
		if p.RateLimits != nil {
			l.limits, l.limitsAt = p.RateLimits, rec.Timestamp
		}
		if p.Info != nil && !l.hasUsageRecords {
			l.events = append(l.events, event{at: rec.Timestamp, model: l.model, usage: p.Info.Last.usage()})
		}

	case "response_item":
		var item struct {
			Type string `json:"type"`
			Name string `json:"name"`
		}
		if json.Unmarshal(rec.Payload, &item) != nil || !strings.HasSuffix(item.Type, "_call") {
			return
		}
		// Function and custom tool calls are named; built-in ones such as
		// local_shell_call or web_search_call are identified by their type.
		name := firstNonEmpty(item.Name, strings.TrimSuffix(item.Type, "_call"))
		l.events = append(l.events, event{at: rec.Timestamp, tool: name})
	}
}

// loadTitles refreshes the thread-title index if it changed.
func (c *Codex) loadTitles() {
	path := filepath.Join(c.dir, "session_index.jsonl")
	info, err := os.Stat(path)
	if err != nil || info.ModTime().Equal(c.indexMod) {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	c.indexMod = info.ModTime()
	c.titles = make(map[string]string)
	for line := range bytes.Lines(b) {
		var entry struct {
			ID   string `json:"id"`
			Name string `json:"thread_name"`
		}
		if json.Unmarshal(line, &entry) == nil && entry.ID != "" {
			c.titles[entry.ID] = entry.Name // later entries are renames
		}
	}
}
