package ui

import (
	"fmt"
	"image/color"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/x02/ctop/internal/agents"
)

// activeWithin is how recently a session must have made a model call to be
// shown as live.
const activeWithin = 5 * time.Minute

// agentColor returns the accent colour of a provider.
func agentColor(id string) color.Color {
	switch id {
	case "claude":
		return lipgloss.Color("#d97757")
	case "codex":
		return lipgloss.Color("#73daca")
	default:
		return colSys
	}
}

// agentColumn stacks one panel per provider that is not hidden. Tools that
// are not installed collapse to a single line; the others share the
// remaining height.
func (m Model) agentColumn(w, h int) string {
	if !m.agentsReady {
		return box("ai agents", "", w, h, colSys, []string{styleDim.Render(" scanning session logs…")})
	}
	iw := w - 2
	// With the system column out of the way there is room for more detail:
	// a dashboard if the terminal is wide, else the single column plus the
	// headline numbers and limit projections.
	solo := !m.layout().sys
	dash := solo && w >= wideWidth
	content := make([][]string, len(m.agents))
	shown := m.shownAgents()
	var installed []int
	for _, i := range shown {
		if m.agents[i].Installed {
			installed = append(installed, i)
			if dash {
				content[i] = m.dashboardLines(i, iw, h-2)
			} else {
				content[i] = m.agentLines(i, iw, h >= 50, solo)
			}
		}
	}
	if len(installed) == 0 {
		lines := []string{styleText.Render(" no agentic AI tools detected"), ""}
		for _, i := range shown {
			s := &m.agents[i]
			lines = append(lines, styleDim.Render(fmt.Sprintf(" %s: no `%s` on PATH, no %s", s.Name, s.ProcNames[0], s.DataDir)))
		}
		return box("ai agents", "", w, h, colSys, lines)
	}

	// Share the height by need: panels are served smallest first, each
	// taking what its content requires up to an equal share of what is
	// left, so a quiet tool cedes its spare rows to a busy one. The last
	// panel absorbs any remainder to keep the column full.
	const collapsedH = 3
	heights := make([]int, len(m.agents))
	for i := range heights {
		heights[i] = collapsedH
	}
	free := h - (len(shown)-len(installed))*collapsedH
	order := slices.Clone(installed)
	slices.SortStableFunc(order, func(a, b int) int { return len(content[a]) - len(content[b]) })
	for n, i := range order {
		heights[i] = free
		if left := len(order) - n; left > 1 {
			heights[i] = min(len(content[i])+2, free/left)
		}
		free -= heights[i]
	}

	boxes := make([]string, len(shown))
	for n, i := range shown {
		s := &m.agents[i]
		if s.Installed {
			if dash {
				// Recompose for the final height instead of clipping.
				content[i] = m.dashboardLines(i, iw, heights[i]-2)
			}
			boxes[n] = box(strings.ToLower(s.Name), agentInfo(s), w, heights[i], agentColor(s.ID), content[i])
		} else {
			boxes[n] = box(strings.ToLower(s.Name), "", w, heights[i], colDim, []string{styleDim.Render(" not detected")})
		}
	}
	return lipgloss.JoinVertical(lipgloss.Left, boxes...)
}

// agentLines renders everything known about provider i, w cells wide, most
// important sections first so that a box too short for all of it clips the
// least important ones. With solo set it includes the headline numbers and
// limit projections that the combined view has no room for.
func (m Model) agentLines(i, w int, tall, solo bool) []string {
	s := &m.agents[i]
	accent := lipgloss.NewStyle().Foreground(agentColor(s.ID))
	now := time.Now()

	lines := []string{m.agentStatus(i)}
	if s.Error != "" {
		lines = append(lines, heatStyle(100).Render(" "+s.Error))
	}
	lines = append(lines, limitLines(s, w, now, solo)...)
	if s.Windows[agents.Window7d].Calls == 0 {
		return append(lines, "", styleDim.Render(" no sessions in the last 7 days"))
	}
	if solo {
		lines = append(lines, headlineLines(&s.Windows[m.window], m.window, w, now)...)
	}
	lines = append(lines, section("usage", w))
	lines = append(lines, m.usageLines(s, w)...)

	// Activity sparkline, two rows high when there is height to spare.
	activity := make([]float64, len(s.Activity))
	for j, v := range s.Activity {
		activity[j] = float64(v)
	}
	sparkH := 1
	if tall {
		sparkH = 2
	}
	lines = append(lines, section(fmt.Sprintf("activity · new tokens per %s", humanDuration(agents.ActivityBucket)), w))
	for _, row := range graph(activity, w, sparkH, slices.Max(activity)) {
		lines = append(lines, accent.Render(row))
	}

	// Breakdown tables for the selected window, each capped to a few rows.
	ws := &s.Windows[m.window]
	table := func(caption string, rows []string, limit int) {
		if len(rows) > 0 {
			lines = append(lines, section(caption, w))
			lines = append(lines, rows[:min(len(rows), limit)]...)
		}
	}
	scope := " · " + m.window.String()
	table("agents"+scope, agentRows(ws, w), 7)
	table("models"+scope, modelRows(ws, w), 4)
	table("tools"+scope, toolRows(ws, w), 1)
	table("recent sessions · 7d", sessionRows(s, w, now), 6)
	return lines
}

// agentInfo is the version and plan shown in a provider's box border.
func agentInfo(s *agents.Snapshot) string {
	var parts []string
	if s.Version != "" {
		parts = append(parts, "v"+s.Version)
	}
	if s.Plan != "" {
		parts = append(parts, s.Plan+" plan")
	}
	return styleDim.Render(strings.Join(parts, " · "))
}

// agentStatus summarises the running processes of provider i.
func (m Model) agentStatus(i int) string {
	var count int
	var cpu float64
	var rss uint64
	for j := range m.sys.Procs {
		if p := &m.sys.Procs[j]; m.agentOf(p) == i {
			count++
			cpu += p.CPU
			rss += p.RSS
		}
	}
	if count == 0 {
		return styleDim.Render(" ○ not running")
	}
	return lipgloss.NewStyle().Foreground(colOK).Render(" ● ") +
		styleText.Render(fmt.Sprintf("%d running", count)) +
		styleDim.Render(fmt.Sprintf("  cpu %.1f%%  mem %s", cpu, humanBytes(float64(rss))))
}

// limitLines renders the provider's rate limits as meters, optionally with
// a projection of where each is heading.
func limitLines(s *agents.Snapshot, w int, now time.Time, pace bool) []string {
	var note []string
	if s.LimitsNote != "" {
		note = []string{lipgloss.NewStyle().Foreground(colWarn).Render(" ! " + s.LimitsNote)}
	}
	if len(s.Limits) == 0 {
		if note == nil {
			note = []string{styleDim.Render(" not reported yet")}
		}
		return append([]string{section("limits", w)}, note...)
	}
	caption := "limits"
	if !s.LimitsAt.IsZero() {
		caption += " · as of " + humanDuration(now.Sub(s.LimitsAt)) + " ago"
	}
	lines := []string{section(caption, w)}

	const nameW, pctW, resetW = 15, 5, 18
	paceW := 0
	if pace {
		paceW = 21
	}
	for _, l := range s.Limits {
		pct, reset := l.UsedPercent, ""
		switch {
		case l.ResetsAt.IsZero():
		case now.After(l.ResetsAt):
			// The window rolled over after the last report, so the reported
			// figure no longer applies.
			pct, reset = 0, "window reset"
		default:
			reset = "resets in " + humanDuration(l.ResetsAt.Sub(now))
		}
		lines = append(lines, styleText.Render(" "+fit(l.Name, nameW-1))+
			meter(pct, w-nameW-pctW-resetW-paceW)+
			heatStyle(pct).Render(right(fmt.Sprintf("%.0f%%", pct), pctW))+
			right(paceText(l, s.LimitsAt, now), paceW)+
			styleDim.Render(right(reset, resetW)))
	}
	return append(lines, note...)
}

// paceText describes where limit l, reported at the given time, is heading:
// when it fills up, or how much of it will be used when it resets.
func paceText(l agents.Limit, at, now time.Time) string {
	if !l.ResetsAt.IsZero() && !now.Before(l.ResetsAt) {
		return "" // the report describes a window that is over
	}
	p, ok := l.Pace(at)
	switch {
	case l.UsedPercent >= 100:
		return heatStyle(100).Render("full")
	case !ok:
		return ""
	case p.FullAt.IsZero():
		return styleDim.Render(fmt.Sprintf("≈%.0f%% at reset", p.AtReset))
	case !now.Before(p.FullAt):
		return heatStyle(100).Render("likely full by now")
	default:
		return heatStyle(100).Render("full in " + humanDuration(p.FullAt.Sub(now)))
	}
}

// usageLines renders the token usage of every window as a table. The window
// selected for the breakdown tables is highlighted.
func (m Model) usageLines(s *agents.Snapshot, w int) []string {
	type column struct {
		title string
		value func(*agents.WindowStats) int64
	}
	cols := []column{
		{"calls", func(ws *agents.WindowStats) int64 { return int64(ws.Calls) }},
		{"tools", func(ws *agents.WindowStats) int64 { return int64(ws.ToolCalls) }},
		{"input", func(ws *agents.WindowStats) int64 { return ws.Usage.Input }},
		{"output", func(ws *agents.WindowStats) int64 { return ws.Usage.Output }},
		{"cached", func(ws *agents.WindowStats) int64 { return ws.Usage.CacheRead + ws.Usage.CacheWrite }},
		{"total", func(ws *agents.WindowStats) int64 { return ws.Usage.Total() }},
	}
	const labelW, minColW, maxColW = 8, 8, 11
	if w < labelW+len(cols)*minColW {
		cols = slices.Delete(cols, 1, 2) // tool calls are the least essential
	}
	colW := min((w-labelW)/len(cols), maxColW)

	var head strings.Builder
	head.WriteString(fit(" window", labelW))
	for _, c := range cols {
		head.WriteString(right(c.title, colW))
	}
	lines := []string{styleDim.Render(head.String())}
	for win := range agents.NumWindows {
		ws := &s.Windows[win]
		var row strings.Builder
		row.WriteString(fit(" "+win.String(), labelW))
		for _, c := range cols {
			row.WriteString(right(humanCount(c.value(ws)), colW))
		}
		style := styleText
		if win == m.window {
			style = lipgloss.NewStyle().Foreground(agentColor(s.ID)).Bold(true)
		}
		lines = append(lines, style.Render(row.String()))
	}
	return lines
}

// agentRows renders the per-agent table: the main thread plus one row per
// subagent type, with each one's share of the window's tokens.
func agentRows(ws *agents.WindowStats, w int) []string {
	if len(ws.Agents) == 0 {
		return nil
	}
	const numW = 7
	nameW := w - 5*numW
	rows := []string{styleDim.Render(fit(" agent", nameW) + right("runs", numW) + right("calls", numW) +
		right("tools", numW) + right("tokens", numW) + right("share", numW))}
	total := max(ws.Usage.Total(), 1)
	for _, a := range ws.Agents {
		name := " ↳ " + a.Name
		if a.Name == "main" {
			name = " main thread"
		}
		rows = append(rows, styleText.Render(fit(name, nameW)+
			right(fmt.Sprint(a.Runs), numW)+
			right(humanCount(int64(a.Calls)), numW)+
			right(humanCount(int64(a.ToolCalls)), numW)+
			right(humanCount(a.Usage.Total()), numW)+
			right(fmt.Sprintf("%.0f%%", 100*float64(a.Usage.Total())/float64(total)), numW)))
	}
	return rows
}

// modelRows renders the per-model table.
func modelRows(ws *agents.WindowStats, w int) []string {
	if len(ws.Models) == 0 {
		return nil
	}
	const numW = 8
	nameW := w - 3*numW
	rows := []string{styleDim.Render(fit(" model", nameW) + right("calls", numW) + right("output", numW) + right("tokens", numW))}
	for _, mdl := range ws.Models {
		rows = append(rows, styleText.Render(fit(" "+mdl.Name, nameW)+
			right(humanCount(int64(mdl.Calls)), numW)+
			right(humanCount(mdl.Usage.Output), numW)+
			right(humanCount(mdl.Usage.Total()), numW)))
	}
	return rows
}

// toolRows renders the most used tools on a single line.
func toolRows(ws *agents.WindowStats, w int) []string {
	if len(ws.Tools) == 0 {
		return nil
	}
	line := ""
	for _, t := range ws.Tools {
		item := " " + styleText.Render(t.Name) + styleDim.Render(fmt.Sprintf(" %d ", t.ToolCalls))
		if lipgloss.Width(line)+lipgloss.Width(item) > w {
			break
		}
		line += item
	}
	return []string{line}
}

// sessionTitle names a session by its title, directory or ID, whichever is
// known first, and counts its subagents.
func sessionTitle(sess *agents.Session) string {
	title := sess.Title
	switch {
	case title != "":
	case sess.Dir != "":
		title = filepath.Base(sess.Dir)
	default:
		title = sess.ID[:min(len(sess.ID), 8)]
	}
	switch sess.Subagents {
	case 0:
	case 1:
		title += " (+1 subagent)"
	default:
		title += fmt.Sprintf(" (+%d subagents)", sess.Subagents)
	}
	return title
}

// sessionRows renders the most recently active sessions.
func sessionRows(s *agents.Snapshot, w int, now time.Time) []string {
	const tokW, ageW = 7, 13
	live := lipgloss.NewStyle().Foreground(colOK)
	rows := make([]string, 0, len(s.Sessions))
	for i := range s.Sessions {
		sess := &s.Sessions[i]
		title := sessionTitle(sess)
		age := now.Sub(sess.Last)
		dot := styleDim.Render(" ○ ")
		if age < activeWithin {
			dot = live.Render(" ● ")
		}
		rows = append(rows, dot+styleText.Render(fit(title, w-3-tokW-ageW))+
			styleText.Render(right(humanCount(sess.Usage.Total()), tokW))+
			styleDim.Render(right(humanDuration(age)+" ago", ageW)))
	}
	return rows
}
