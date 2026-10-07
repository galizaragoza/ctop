package agents

import (
	"cmp"
	"iter"
	"slices"
	"time"
)

// mainAgent is the agent name of a session's top-level thread.
const mainAgent = "main"

// maxSessions caps [Snapshot.Sessions].
const maxSessions = 12

// event is one entry of a session log that matters for accounting: either a
// model API call carrying token usage, or (when tool is set) a tool call.
type event struct {
	at    time.Time
	model string
	tool  string
	usage Usage
}

// thread is the provider-independent content of one log file: the events of
// a session's main conversation or of one of its subagents.
type thread struct {
	session string // ID of the owning session
	agent   string // mainAgent, or the subagent's type
	sub     bool
	title   string
	dir     string // working directory
	version string // version of the tool that wrote the log
	events  []event
}

// tables accumulates the breakdowns of one window while summarising.
type tables struct {
	models, agents, tools map[string]*Breakdown
	sessions              map[string]struct{}
}

func lookup(m map[string]*Breakdown, name string) *Breakdown {
	b := m[name]
	if b == nil {
		b = &Breakdown{Name: name}
		m[name] = b
	}
	return b
}

// sorted flattens m in descending order of key, ties broken by name so the
// display does not jitter between refreshes.
func sorted(m map[string]*Breakdown, key func(*Breakdown) int64) []Breakdown {
	out := make([]Breakdown, 0, len(m))
	for _, b := range m {
		out = append(out, *b)
	}
	slices.SortFunc(out, func(a, b Breakdown) int {
		return cmp.Or(cmp.Compare(key(&b), key(&a)), cmp.Compare(a.Name, b.Name))
	})
	return out
}

// windowStarts returns the instant each [Window] begins at.
func windowStarts(now time.Time) [NumWindows]time.Time {
	y, m, d := now.Date()
	return [NumWindows]time.Time{
		Window5h:    now.Add(-5 * time.Hour),
		WindowToday: time.Date(y, m, d, 0, 0, 0, 0, now.Location()),
		Window7d:    now.Add(-Lookback),
	}
}

// summarize aggregates threads into the usage fields of snap.
func summarize(snap *Snapshot, now time.Time, threads iter.Seq[*thread]) {
	starts := windowStarts(now)
	var tabs [NumWindows]tables
	for w := range tabs {
		tabs[w] = tables{
			models:   make(map[string]*Breakdown),
			agents:   make(map[string]*Breakdown),
			tools:    make(map[string]*Breakdown),
			sessions: make(map[string]struct{}),
		}
	}
	snap.Activity = make([]int64, ActivityBuckets)
	sessions := make(map[string]*Session)
	var newest time.Time // latest activity of any thread, to pick the version

	for t := range threads {
		var touched [NumWindows]bool
		var total Session // this thread's contribution to its session
		for i := range t.events {
			ev := &t.events[i]
			for w, start := range starts {
				if ev.at.Before(start) {
					continue
				}
				touched[w] = true
				ws, tab := &snap.Windows[w], &tabs[w]
				agent := lookup(tab.agents, t.agent)
				if ev.tool != "" {
					ws.ToolCalls++
					agent.ToolCalls++
					lookup(tab.tools, ev.tool).ToolCalls++
					continue
				}
				ws.Calls++
				ws.Usage.add(ev.usage)
				agent.Calls++
				agent.Usage.add(ev.usage)
				model := lookup(tab.models, ev.model)
				model.Calls++
				model.Usage.add(ev.usage)
			}
			if ev.tool != "" || ev.at.Before(starts[Window7d]) {
				continue
			}
			total.Calls++
			total.Usage.add(ev.usage)
			if ev.at.After(total.Last) {
				total.Last, total.Model = ev.at, ev.model
			}
			if age := now.Sub(ev.at); age >= 0 && age < ActivityBuckets*ActivityBucket {
				snap.Activity[ActivityBuckets-1-int(age/ActivityBucket)] += ev.usage.Fresh()
			}
		}

		for w, hit := range touched {
			if hit {
				lookup(tabs[w].agents, t.agent).Runs++
				tabs[w].sessions[t.session] = struct{}{}
			}
		}
		if total.Calls == 0 {
			continue
		}
		s := sessions[t.session]
		if s == nil {
			s = &Session{ID: t.session}
			sessions[t.session] = s
		}
		s.Calls += total.Calls
		s.Usage.add(total.Usage)
		if t.sub {
			s.Subagents++
		} else {
			s.Title, s.Dir = t.title, t.dir
		}
		if total.Last.After(s.Last) {
			s.Last = total.Last
			if !t.sub || s.Model == "" {
				s.Model = total.Model
			}
		}
		if total.Last.After(newest) && t.version != "" {
			newest, snap.Version = total.Last, t.version
		}
	}

	byTokens := func(b *Breakdown) int64 { return b.Usage.Total() }
	byToolCalls := func(b *Breakdown) int64 { return int64(b.ToolCalls) }
	for w := range tabs {
		ws := &snap.Windows[w]
		ws.Sessions = len(tabs[w].sessions)
		ws.Models = sorted(tabs[w].models, byTokens)
		ws.Agents = sorted(tabs[w].agents, byTokens)
		ws.Tools = sorted(tabs[w].tools, byToolCalls)
	}

	snap.Sessions = make([]Session, 0, len(sessions))
	for _, s := range sessions {
		snap.Sessions = append(snap.Sessions, *s)
	}
	slices.SortFunc(snap.Sessions, func(a, b Session) int {
		return cmp.Or(b.Last.Compare(a.Last), cmp.Compare(a.ID, b.ID))
	})
	snap.Sessions = snap.Sessions[:min(len(snap.Sessions), maxSessions)]
}
