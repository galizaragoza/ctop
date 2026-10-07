// Package ui implements ctop's terminal interface as a Bubble Tea model.
//
// The model owns no I/O of its own: system and agent data are produced by
// commands that run off the UI goroutine and come back as messages. Each
// source reschedules itself only after its previous result has arrived, so
// a slow collection never piles up and the samplers are never called
// concurrently.
package ui

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/x02/ctop/internal/agents"
	"github.com/x02/ctop/internal/sysmon"
)

// historyLen is the number of samples kept for the graphs; it only needs to
// exceed the widest graph that can be drawn.
const historyLen = 512

// Refresh interval bounds for the system panels.
const (
	minInterval = 500 * time.Millisecond
	maxInterval = 10 * time.Second
)

// sortKey selects the process table ordering.
type sortKey int

const (
	sortCPU sortKey = iota
	sortMem
	sortPID
	numSortKeys
)

func (k sortKey) String() string { return [...]string{"cpu", "mem", "pid"}[k] }

// panelSet is a set of panels: bit 0 is the system column and bit i+1 the
// panel of provider i.
type panelSet uint16

// maxPanels is the number of panels that have a toggle key (1 to 9).
const maxPanels = 9

func (s panelSet) has(i int) bool { return s&(1<<i) != 0 }

// Messages.
type (
	sysTickMsg   struct{}
	agentTickMsg struct{}
	sysMsg       sysmon.Snapshot
	agentMsg     []agents.Snapshot
)

// Options configures a [Model].
type Options struct {
	Interval      time.Duration // system refresh period
	AgentInterval time.Duration // agent log refresh period
}

// Model is the application state.
type Model struct {
	sampler   *sysmon.Sampler
	collector *agents.Collector
	opts      Options

	width, height int

	sys     sysmon.Snapshot
	samples int // system snapshots received
	cpuHist []float64
	rxHist  []float64
	txHist  []float64

	agents      []agents.Snapshot
	agentsReady bool // first agent collection has completed

	paused     bool
	sort       sortKey
	scroll     int           // first visible row of the process table
	agentsOnly bool          // restrict the process table to AI agent processes
	window     agents.Window // window shown in the agent breakdown tables
	showAgents bool          // narrow layout: show the agent panels instead of the system ones
	hidden     panelSet      // panels toggled off
}

// New returns a model that samples sampler and collector.
func New(sampler *sysmon.Sampler, collector *agents.Collector, opts Options) Model {
	return Model{
		sampler:   sampler,
		collector: collector,
		opts:      opts,
		window:    agents.WindowToday,
	}
}

// Init implements [tea.Model].
func (m Model) Init() tea.Cmd {
	return tea.Batch(m.sample, m.collect)
}

func (m Model) sample() tea.Msg  { return sysMsg(m.sampler.Sample()) }
func (m Model) collect() tea.Msg { return agentMsg(m.collector.Collect(time.Now())) }

func tick(d time.Duration, msg tea.Msg) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return msg })
}

// Update implements [tea.Model].
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height

	case tea.KeyPressMsg:
		return m.handleKey(msg)

	case sysTickMsg:
		if m.paused {
			return m, tick(m.opts.Interval, sysTickMsg{})
		}
		return m, m.sample

	case sysMsg:
		m.sys = sysmon.Snapshot(msg)
		m.samples++
		delay := m.opts.Interval
		if m.samples == 1 {
			// Rates need two samples; fetch the second one promptly.
			delay = minInterval
		} else {
			m.cpuHist = push(m.cpuHist, m.sys.CPU.Total)
			m.rxHist = push(m.rxHist, m.sys.Net.RxRate)
			m.txHist = push(m.txHist, m.sys.Net.TxRate)
		}
		return m, tick(delay, sysTickMsg{})

	case agentTickMsg:
		if m.paused {
			return m, tick(m.opts.AgentInterval, agentTickMsg{})
		}
		return m, m.collect

	case agentMsg:
		m.agents, m.agentsReady = msg, true
		return m, tick(m.opts.AgentInterval, agentTickMsg{})
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q", "ctrl+c", "esc":
		return m, tea.Quit
	case "p", "space":
		m.paused = !m.paused
	case "s":
		m.sort = (m.sort + 1) % numSortKeys
		m.scroll = 0
	case "a":
		m.agentsOnly = !m.agentsOnly
		m.scroll = 0
	case "tab":
		m.window = (m.window + 1) % agents.NumWindows
	case "v":
		m.showAgents = !m.showAgents
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		if i := int(msg.String()[0] - '1'); i < m.numPanels() {
			m.hidden ^= 1 << i
		}
	case "up", "k":
		m.scroll = max(m.scroll-1, 0)
	case "down", "j":
		m.scroll++
	case "pgup":
		m.scroll = max(m.scroll-10, 0)
	case "pgdown":
		m.scroll += 10
	case "home", "g":
		m.scroll = 0
	case "+", "=":
		m.opts.Interval = min(m.opts.Interval+minInterval, maxInterval)
	case "-":
		m.opts.Interval = max(m.opts.Interval-minInterval, minInterval)
	}
	// Keep the scroll position within the (possibly re-filtered) table.
	m.scroll = min(m.scroll, max(len(m.procRows())-m.layout().procVisible(), 0))
	return m, nil
}

// numPanels is the number of panels that can be toggled: the system column
// plus one per provider.
func (m Model) numPanels() int { return min(1+len(m.agents), maxPanels) }

// shownAgents returns the indices in m.agents of the providers whose panel
// is not hidden.
func (m Model) shownAgents() []int {
	var shown []int
	for i := range m.agents {
		if !m.hidden.has(i + 1) {
			shown = append(shown, i)
		}
	}
	return shown
}

// push appends v to a bounded history, dropping the oldest sample when full.
func push(hist []float64, v float64) []float64 {
	if len(hist) == historyLen {
		copy(hist, hist[1:])
		hist = hist[:historyLen-1]
	}
	return append(hist, v)
}

// agentOf returns the index in m.agents of the AI tool that process p
// belongs to, or -1. A process matches by its kernel name or, for tools
// launched through an interpreter, by the base name of its first argument.
func (m Model) agentOf(p *sysmon.Process) int {
	argv0, _, _ := strings.Cut(p.Cmd, " ")
	argv0 = filepath.Base(argv0)
	for i := range m.agents {
		for _, name := range m.agents[i].ProcNames {
			if p.Name == name || argv0 == name {
				return i
			}
		}
	}
	return -1
}

// procRow is a process table row together with the agent it belongs to.
type procRow struct {
	*sysmon.Process
	agent int // index into Model.agents, or -1
}

// procRows returns the processes to list, filtered and sorted according to
// the current settings.
func (m Model) procRows() []procRow {
	rows := make([]procRow, 0, len(m.sys.Procs))
	for i := range m.sys.Procs {
		p := &m.sys.Procs[i]
		agent := m.agentOf(p)
		if m.agentsOnly && agent < 0 {
			continue
		}
		rows = append(rows, procRow{p, agent})
	}
	slices.SortFunc(rows, func(a, b procRow) int {
		var c int
		switch m.sort {
		case sortCPU:
			c = cmp.Or(cmp.Compare(b.CPU, a.CPU), cmp.Compare(b.RSS, a.RSS))
		case sortMem:
			c = cmp.Compare(b.RSS, a.RSS)
		}
		return cmp.Or(c, cmp.Compare(a.PID, b.PID))
	})
	return rows
}
