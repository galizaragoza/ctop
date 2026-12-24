// Package agents detects installed agentic AI coding tools (Claude Code and
// Codex) and derives usage statistics from the session logs and caches they
// keep on disk.
//
// Nothing here talks to the network or to the tools themselves: every figure
// comes from files under the tool's data directory. Session logs are tailed
// incrementally, so after the initial scan a refresh only parses the lines
// appended since the previous one.
package agents

import (
	"os"
	"os/exec"
	"sync"
	"time"
)

// Lookback bounds how far back usage is tracked. Session logs not modified
// within this period are never opened.
const Lookback = 7 * 24 * time.Hour

// Activity histogram geometry: [Snapshot.Activity] covers the most recent
// ActivityBuckets*ActivityBucket of wall-clock time.
const (
	ActivityBucket  = 15 * time.Minute
	ActivityBuckets = 96
)

// Usage counts tokens. Input excludes cached tokens for every provider, so
// the four main fields are disjoint and add up to the tokens processed.
type Usage struct {
	Input      int64
	Output     int64 // includes Reasoning
	CacheRead  int64
	CacheWrite int64
	Reasoning  int64 // thinking tokens, a subset of Output
}

// Total returns all tokens processed, cached or not.
func (u Usage) Total() int64 { return u.Input + u.Output + u.CacheRead + u.CacheWrite }

// Prompt returns the tokens sent to the model, cached or not.
func (u Usage) Prompt() int64 { return u.Input + u.CacheRead + u.CacheWrite }

// Fresh returns the tokens that were not served from the prompt cache. It is
// a better proxy for work done than Total, which cache reads dominate.
func (u Usage) Fresh() int64 { return u.Input + u.Output + u.CacheWrite }

func (u *Usage) add(o Usage) {
	u.Input += o.Input
	u.Output += o.Output
	u.CacheRead += o.CacheRead
	u.CacheWrite += o.CacheWrite
	u.Reasoning += o.Reasoning
}

// Window identifies one of the time ranges usage is aggregated over.
type Window int

const (
	Window5h    Window = iota // rolling five hours
	WindowToday               // since local midnight
	Window7d                  // rolling [Lookback]
	NumWindows
)

func (w Window) String() string {
	return [...]string{"5h", "today", "7d"}[w]
}

// Start returns the instant the window begins at.
func (w Window) Start(now time.Time) time.Time { return windowStarts(now)[w] }

// Limit is a provider-side rate limit as last reported by the provider.
type Limit struct {
	Name        string
	UsedPercent float64
	ResetsAt    time.Time     // zero if unknown
	Window      time.Duration // length of the limited period, 0 if unknown
}

// Pace projects a [Limit] forward at its average rate so far.
type Pace struct {
	AtReset float64   // percentage used by the time the window resets; may exceed 100
	FullAt  time.Time // when the limit is reached, zero if not before the reset
}

// Pace projects l as reported at the given time. It returns false if the
// window is unknown or closed, or too young for its rate to mean anything.
func (l Limit) Pace(at time.Time) (Pace, bool) {
	if l.Window <= 0 || l.ResetsAt.IsZero() || !at.Before(l.ResetsAt) {
		return Pace{}, false
	}
	elapsed := l.Window - l.ResetsAt.Sub(at)
	if elapsed < l.Window/20 {
		return Pace{}, false
	}
	p := Pace{AtReset: l.UsedPercent * float64(l.Window) / float64(elapsed)}
	if p.AtReset >= 100 {
		left := max(100-l.UsedPercent, 0) / l.UsedPercent * float64(elapsed)
		p.FullAt = at.Add(time.Duration(left))
	}
	return p, true
}

// Breakdown is one row of a per-model, per-agent or per-tool table. Which
// fields are meaningful depends on the table.
type Breakdown struct {
	Name      string
	Runs      int // agent table: distinct agent threads
	Calls     int // model API calls
	ToolCalls int
	Usage     Usage
}

// WindowStats aggregates usage over one [Window].
type WindowStats struct {
	Usage     Usage
	Calls     int // model API calls
	ToolCalls int
	Sessions  int
	Models    []Breakdown // by tokens, descending
	Agents    []Breakdown // main thread and subagents, by tokens, descending
	Tools     []Breakdown // by calls, descending
}

// Session summarises one conversation, including its subagents, over the
// lookback period.
type Session struct {
	ID        string
	Title     string
	Dir       string
	Model     string
	Last      time.Time // most recent activity
	Usage     Usage
	Calls     int
	Subagents int
}

// Snapshot is everything known about one provider at a point in time.
type Snapshot struct {
	ID        string // stable key, e.g. "claude"
	Name      string // display name
	Installed bool
	BinPath   string
	DataDir   string
	Version   string
	Plan      string
	ProcNames []string // process names belonging to this tool

	Limits   []Limit
	LimitsAt time.Time // when Limits were last refreshed by the tool
	// LimitsNote says why Limits cannot be renewed, if that is known.
	LimitsNote string `json:",omitempty"`

	Windows  [NumWindows]WindowStats
	Activity []int64   // fresh tokens per ActivityBucket, oldest first
	Sessions []Session // most recently active first
	Error    string    `json:",omitempty"`
}

// Provider collects the state of one AI tool. Implementations keep parsing
// state between calls and are not safe for concurrent use.
type Provider interface {
	Snapshot(now time.Time) Snapshot
}

// Collector gathers snapshots from a fixed set of providers.
type Collector struct {
	providers []Provider
}

// NewCollector returns a Collector over the given providers.
func NewCollector(providers ...Provider) *Collector {
	return &Collector{providers: providers}
}

// Collect snapshots every provider concurrently and returns the results in
// provider order. Calls must not overlap.
func (c *Collector) Collect(now time.Time) []Snapshot {
	out := make([]Snapshot, len(c.providers))
	var wg sync.WaitGroup
	for i, p := range c.providers {
		wg.Go(func() { out[i] = p.Snapshot(now) })
	}
	wg.Wait()
	return out
}

// detect fills the installation fields of snap: a tool counts as installed
// if its binary is on PATH or its data directory exists.
func detect(snap *Snapshot, binary, dataDir string) {
	snap.DataDir = dataDir
	snap.ProcNames = []string{binary}
	if path, err := exec.LookPath(binary); err == nil {
		snap.BinPath = path
	}
	info, err := os.Stat(dataDir)
	snap.Installed = snap.BinPath != "" || (err == nil && info.IsDir())
}

// firstNonEmpty returns the first non-empty string of vals.
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
