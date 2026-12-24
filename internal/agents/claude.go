package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// Claude reads Claude Code's data directory (~/.claude by default).
//
// Layout it relies on:
//
//	projects/<project>/<session>.jsonl                       main conversation
//	projects/<project>/<session>/subagents/agent-<id>.jsonl  one per subagent
//	projects/<project>/<session>/subagents/agent-<id>.meta.json
//	.claude.json                                             plan and cached rate limits
type Claude struct {
	dir  string
	logs fileSet[claudeLog]

	// Cached parse of .claude.json, refreshed when its mtime changes.
	cfgMod   time.Time
	plan     string
	limits   []Limit
	limitsAt time.Time

	// Limit refresh, see [Claude.RefreshLimits].
	refresh    time.Duration // 0: never
	refreshRun func(context.Context) error
	refreshed  time.Time // last attempt
	refreshing atomic.Bool
	loggedOut  atomic.Bool // the last attempt found no login
}

// NewClaude returns a provider for the Claude Code data directory dir. An
// empty dir selects $CLAUDE_CONFIG_DIR, falling back to ~/.claude.
func NewClaude(dir string) *Claude {
	if dir == "" {
		dir = os.Getenv("CLAUDE_CONFIG_DIR")
	}
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".claude")
	}
	c := &Claude{dir: dir}
	c.refreshRun = c.runUsage
	return c
}

// Bounds for [Claude.RefreshLimits].
const (
	minLimitRefresh     = time.Minute
	limitRefreshTimeout = time.Minute
)

// RefreshLimits makes the provider renew rate limits older than every; zero
// turns it off. Claude Code itself only rewrites the limits cached in
// .claude.json when its usage screen is opened, so without this they can be
// days old. The renewal runs Claude Code's own /usage command headlessly,
// which contacts the provider but makes no model call and uses no tokens.
func (c *Claude) RefreshLimits(every time.Duration) {
	if every > 0 {
		every = max(every, minLimitRefresh)
	}
	c.refresh = every
}

// refreshLimits starts a background renewal if the limits are due for one.
// The result is picked up by loadConfig once .claude.json has been rewritten.
func (c *Claude) refreshLimits(now time.Time) {
	retry := c.refresh
	if c.loggedOut.Load() {
		retry = min(retry, minLimitRefresh) // notice a new login promptly
	}
	if c.refresh <= 0 || now.Sub(c.limitsAt) < c.refresh || now.Sub(c.refreshed) < retry {
		return
	}
	if !c.refreshing.CompareAndSwap(false, true) {
		return
	}
	c.refreshed = now
	go func() {
		defer c.refreshing.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), limitRefreshTimeout)
		defer cancel()
		// Any failure leaves the old limits in place, with their age on
		// display. Only a missing login is reported, as it will not resolve
		// itself the way being offline does.
		c.loggedOut.Store(errors.Is(c.refreshRun(ctx), errLoggedOut))
	}()
}

// errLoggedOut is returned by [Claude.runUsage] if Claude Code has no login.
var errLoggedOut = errors.New("claude is not logged in")

// loggedOut interprets the output of `claude auth status`. Anything but a
// clear "no", such as an error from a version without the command, is false.
func loggedOut(status []byte) bool {
	var s struct {
		LoggedIn *bool `json:"loggedIn"`
	}
	return json.Unmarshal(status, &s) == nil && s.LoggedIn != nil && !*s.LoggedIn
}

// runUsage runs `claude -p /usage` without leaving a session log behind.
// That succeeds without fetching any limits when logged out, so the login is
// checked first.
func (c *Claude) runUsage(ctx context.Context) error {
	bin, err := exec.LookPath("claude")
	if err != nil {
		return err
	}
	command := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = os.TempDir() // keep project settings and CLAUDE.md files out of it
		cmd.WaitDelay = time.Second
		// Point it at a data directory chosen with -claude-dir. The default one
		// must stay implicit, as naming it would move .claude.json inside it.
		if home, _ := os.UserHomeDir(); c.dir != filepath.Join(home, ".claude") {
			cmd.Env = append(os.Environ(), "CLAUDE_CONFIG_DIR="+c.dir)
		}
		return cmd
	}
	// The exit status is non-zero when logged out; the output decides.
	if status, _ := command("auth", "status").Output(); loggedOut(status) {
		return errLoggedOut
	}
	return command("-p", "/usage", "--no-session-persistence").Run()
}

// claudeLog is the parsing state of one session log.
type claudeLog struct {
	thread
	// byMessage maps an API message ID to its event. Claude Code writes one
	// record per content block, each repeating the message's usage, so usage
	// must be counted once per message rather than once per record.
	byMessage map[string]int
}

// claudeRecord is the subset of a session log line that is decoded.
type claudeRecord struct {
	Type        string    `json:"type"`
	Timestamp   time.Time `json:"timestamp"`
	CWD         string    `json:"cwd"`
	Version     string    `json:"version"`
	IsAPIError  bool      `json:"isApiErrorMessage"`
	AITitle     string    `json:"aiTitle"`
	CustomTitle string    `json:"customTitle"`
	Message     struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage struct {
			Input      int64 `json:"input_tokens"`
			Output     int64 `json:"output_tokens"`
			CacheRead  int64 `json:"cache_read_input_tokens"`
			CacheWrite int64 `json:"cache_creation_input_tokens"`
			Details    struct {
				Thinking int64 `json:"thinking_tokens"`
			} `json:"output_tokens_details"`
		} `json:"usage"`
		Content []struct {
			Type string `json:"type"`
			Name string `json:"name"`
		} `json:"content"`
	} `json:"message"`
}

// Record types worth decoding. Most of a log's bytes are user messages and
// tool results, which are rejected by a substring test before any JSON work.
var claudeMarkers = [][]byte{
	[]byte(`"type":"assistant"`),
	[]byte(`"type":"ai-title"`),
	[]byte(`"type":"custom-title"`),
}

// Snapshot implements [Provider].
func (c *Claude) Snapshot(now time.Time) Snapshot {
	snap := Snapshot{ID: "claude", Name: "Claude Code"}
	detect(&snap, "claude", c.dir)
	if !snap.Installed {
		return snap
	}

	isLog := func(path string) bool { return strings.HasSuffix(path, ".jsonl") }
	err := c.logs.sync(filepath.Join(c.dir, "projects"), now.Add(-Lookback), isLog, newClaudeLog, (*claudeLog).handle)
	if err != nil {
		snap.Error = err.Error()
	}
	summarize(&snap, now, func(yield func(*thread) bool) {
		for l := range c.logs.states() {
			if !yield(&l.thread) {
				return
			}
		}
	})

	c.loadConfig()
	c.refreshLimits(now)
	snap.Plan, snap.Limits, snap.LimitsAt = c.plan, c.limits, c.limitsAt
	if c.loggedOut.Load() {
		snap.LimitsNote = "claude CLI is logged out · run `claude auth login`"
	}
	return snap
}

// newClaudeLog derives a log's identity from its path.
func newClaudeLog(path string) claudeLog {
	l := claudeLog{byMessage: make(map[string]int)}
	dir, file := filepath.Split(path)
	dir = filepath.Clean(dir)
	if filepath.Base(dir) != "subagents" {
		l.session, l.agent = strings.TrimSuffix(file, ".jsonl"), mainAgent
		return l
	}

	l.session = filepath.Base(filepath.Dir(dir))
	l.agent, l.sub = "subagent", true
	var meta struct {
		AgentType string `json:"agentType"`
	}
	if b, err := os.ReadFile(strings.TrimSuffix(path, ".jsonl") + ".meta.json"); err == nil {
		if json.Unmarshal(b, &meta) == nil && meta.AgentType != "" {
			l.agent = meta.AgentType
		}
	}
	return l
}

// handle accounts for one log line.
func (l *claudeLog) handle(line []byte) {
	relevant := false
	for _, m := range claudeMarkers {
		if bytes.Contains(line, m) {
			relevant = true
			break
		}
	}
	if !relevant {
		return
	}
	var rec claudeRecord
	if json.Unmarshal(line, &rec) != nil {
		return
	}

	switch rec.Type {
	case "ai-title":
		if l.title == "" { // a custom title, once set, wins
			l.title = rec.AITitle
		}
	case "custom-title":
		l.title = rec.CustomTitle
	case "assistant":
		msg := &rec.Message
		// Synthetic records are client-generated notices (API errors, rate
		// limit messages) and carry no real usage.
		if rec.IsAPIError || msg.Model == "" || msg.Model == "<synthetic>" {
			return
		}
		l.dir, l.version = rec.CWD, rec.Version

		usage := Usage{
			Input:      msg.Usage.Input,
			Output:     msg.Usage.Output,
			CacheRead:  msg.Usage.CacheRead,
			CacheWrite: msg.Usage.CacheWrite,
			Reasoning:  msg.Usage.Details.Thinking,
		}
		if i, ok := l.byMessage[msg.ID]; ok && msg.ID != "" {
			// A later block of a known message: its usage supersedes the
			// earlier one, which may predate the end of the stream.
			l.events[i].usage = usage
		} else {
			l.byMessage[msg.ID] = len(l.events)
			l.events = append(l.events, event{at: rec.Timestamp, model: msg.Model, usage: usage})
		}
		for _, block := range msg.Content {
			if block.Type == "tool_use" {
				l.events = append(l.events, event{at: rec.Timestamp, tool: block.Name})
			}
		}
	}
}

// claudeBucket is one rate-limit bucket of the legacy utilization format.
type claudeBucket struct {
	Utilization float64   `json:"utilization"`
	ResetsAt    time.Time `json:"resets_at"`
}

// claudeConfig is the subset of .claude.json that is decoded. The
// utilization block is what Claude Code itself last fetched for /usage.
type claudeConfig struct {
	Account struct {
		OrganizationType string `json:"organizationType"`
	} `json:"oauthAccount"`
	Cached struct {
		FetchedAtMs int64 `json:"fetchedAtMs"`
		Utilization struct {
			FiveHour *claudeBucket `json:"five_hour"`
			SevenDay *claudeBucket `json:"seven_day"`
			Opus     *claudeBucket `json:"seven_day_opus"`
			Sonnet   *claudeBucket `json:"seven_day_sonnet"`
			Limits   []struct {
				Kind     string    `json:"kind"`
				Percent  float64   `json:"percent"`
				ResetsAt time.Time `json:"resets_at"`
			} `json:"limits"`
		} `json:"utilization"`
	} `json:"cachedUsageUtilization"`
}

// claudeLimitNames gives display names to known limit kinds.
var claudeLimitNames = map[string]string{
	"session":       "session 5h",
	"weekly_all":    "weekly",
	"weekly_opus":   "weekly opus",
	"weekly_sonnet": "weekly sonnet",
}

// claudeLimitWindow returns the length of a limit kind's window, 0 if unknown.
func claudeLimitWindow(kind string) time.Duration {
	switch {
	case kind == "session":
		return 5 * time.Hour
	case strings.HasPrefix(kind, "weekly"):
		return 7 * 24 * time.Hour
	default:
		return 0
	}
}

// loadConfig refreshes the plan and rate limits if .claude.json changed.
func (c *Claude) loadConfig() {
	// The live file sits inside a custom config dir but next to the default
	// one, and a stale copy may exist at the other location. The live one is
	// rewritten constantly, so the most recently modified candidate wins.
	var path string
	var mod time.Time
	for _, p := range []string{
		filepath.Join(c.dir, ".claude.json"),
		filepath.Join(filepath.Dir(c.dir), ".claude.json"),
	} {
		if info, err := os.Stat(p); err == nil && info.ModTime().After(mod) {
			path, mod = p, info.ModTime()
		}
	}
	if path == "" || mod.Equal(c.cfgMod) {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var cfg claudeConfig
	if json.Unmarshal(b, &cfg) != nil {
		return // caught mid-write; retry on the next refresh
	}
	c.cfgMod = mod
	c.apply(&cfg)
}

func (c *Claude) apply(cfg *claudeConfig) {
	c.plan = strings.ReplaceAll(strings.TrimPrefix(cfg.Account.OrganizationType, "claude_"), "_", " ")
	c.limits, c.limitsAt = nil, time.Time{}
	if ms := cfg.Cached.FetchedAtMs; ms > 0 {
		c.limitsAt = time.UnixMilli(ms)
	}

	u := &cfg.Cached.Utilization
	for _, l := range u.Limits {
		name, ok := claudeLimitNames[l.Kind]
		if !ok {
			name = strings.ReplaceAll(l.Kind, "_", " ")
		}
		c.limits = append(c.limits, Limit{Name: name, UsedPercent: l.Percent, ResetsAt: l.ResetsAt, Window: claudeLimitWindow(l.Kind)})
	}
	if len(c.limits) > 0 {
		return
	}
	// Older clients only cache the per-bucket form.
	for _, b := range []struct {
		kind   string
		bucket *claudeBucket
	}{
		{"session", u.FiveHour},
		{"weekly_all", u.SevenDay},
		{"weekly_opus", u.Opus},
		{"weekly_sonnet", u.Sonnet},
	} {
		if b.bucket != nil {
			c.limits = append(c.limits, Limit{
				Name:        claudeLimitNames[b.kind],
				UsedPercent: b.bucket.Utilization,
				ResetsAt:    b.bucket.ResetsAt,
				Window:      claudeLimitWindow(b.kind),
			})
		}
	}
}
