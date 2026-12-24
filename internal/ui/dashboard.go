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

// minSection is the least number of rows worth giving a section: its
// caption, a header or bar, and one row of data.
const minSection = 3

// dashboardLines renders provider i for a wide panel of w×h cells. Unlike
// [Model.agentLines] it composes for the height it is given: sections that
// do not fit are left out, least important first, and spare rows go to the
// activity graph.
func (m Model) dashboardLines(i, w, h int) []string {
	s := &m.agents[i]
	now := time.Now()
	ws := &s.Windows[m.window]

	lines := []string{m.agentStatus(i)}
	if s.Error != "" {
		lines = append(lines, heatStyle(100).Render(" "+s.Error))
	}
	lines = append(lines, limitLines(s, w, now, true)...)
	if s.Windows[agents.Window7d].Calls == 0 {
		return append(lines, "", styleDim.Render(" no sessions in the last 7 days"))
	}
	lines = append(lines, headlineLines(ws, m.window, w, now)...)

	// The graph takes a caption and an axis on top of its own rows.
	const graphFrame, graphMin, graphWanted = 2, 1, 3
	rest := h - len(lines)
	if rest < graphFrame+graphMin {
		return lines
	}
	graphH := graphMin
	rest -= graphFrame + graphMin

	leftW := (w - 3) / 2
	left, right := m.breakdowns(s, ws, leftW, w-3-leftW)
	usage := append([]string{section("usage by window", leftW)}, m.usageLines(s, leftW)...)
	sessions := sessionTable(s, w, now)

	// take grants up to n rows, or nothing if that is too few to be useful.
	take := func(n, least int) int {
		n = min(n, rest)
		if n < least {
			return 0
		}
		rest -= n
		return n
	}
	colH := take(max(sectionsHeight(left), sectionsHeight(right)), minSection)
	sessionH := take(len(sessions), minSection)
	graphH += take(graphWanted-graphMin, 0)
	if need := sectionsHeight(left) + len(usage) - colH; colH > 0 && need <= rest {
		left = append(left, usage)
		colH += take(max(need, 0), 0)
	}
	graphH += take(max(h/5, graphWanted)-graphWanted, 0)

	lines = append(lines, activityLines(s, w, graphH)...)
	lines = append(lines, columns(fitSections(left, colH), fitSections(right, colH), leftW, w-3-leftW, colH)...)
	return append(lines, sessions[:sessionH]...)
}

// breakdowns returns the sections of the dashboard's left and right column
// for one window, most important first.
func (m Model) breakdowns(s *agents.Snapshot, ws *agents.WindowStats, leftW, rightW int) (left, right [][]string) {
	scope := " · " + m.window.String()
	if ws.Calls == 0 && ws.ToolCalls == 0 {
		return [][]string{{section("breakdown"+scope, leftW), styleDim.Render(" no activity in this window"), ""}}, nil
	}
	accent := agentColor(s.ID)
	capped := func(caption string, w int, rows []string, limit int) []string {
		return append([]string{section(caption+scope, w)}, rows[:min(len(rows), limit)]...)
	}
	left = append(left, append([]string{section("token mix"+scope, leftW)}, tokenMix(ws.Usage, leftW)...))
	left = append(left, capped("agents", leftW, agentBars(ws, leftW, accent), 7))
	if len(ws.Models) > 0 {
		right = append(right, capped("models", rightW, modelBars(ws, rightW, accent), 5))
	}
	if len(ws.Tools) > 0 {
		right = append(right, capped("tools", rightW, toolBars(ws, rightW, accent), 9))
	}
	return left, right
}

func sectionsHeight(sections [][]string) int {
	n := 0
	for _, s := range sections {
		n += len(s)
	}
	return n
}

// fitSections flattens sections into at most h lines, shortening the last
// one that fits rather than leaving a caption without content.
func fitSections(sections [][]string, h int) []string {
	var lines []string
	for _, s := range sections {
		room := h - len(lines)
		if room < min(len(s), minSection) {
			break
		}
		lines = append(lines, s[:min(len(s), room)]...)
	}
	return lines
}

// columns sets two blocks side by side in h rows, separated by a rule.
func columns(left, right []string, leftW, rightW, h int) []string {
	at := func(lines []string, i int) string {
		if i < len(lines) {
			return lines[i]
		}
		return ""
	}
	rows := make([]string, h)
	for i := range rows {
		rows[i] = fit(at(left, i), leftW) + styleDim.Render(" │ ") + fit(at(right, i), rightW)
	}
	return rows
}

// headlineLines renders the key figures of one window as a row of tiles,
// dropping the rightmost ones if they do not all fit.
func headlineLines(ws *agents.WindowStats, win agents.Window, w int, now time.Time) []string {
	u := ws.Usage
	per := func(n int64) string {
		if ws.Calls == 0 {
			return "–"
		}
		return humanCount(n / int64(ws.Calls))
	}
	toolsPerCall := "–"
	if ws.Calls > 0 {
		toolsPerCall = fmt.Sprintf("%.1f", float64(ws.ToolCalls)/float64(ws.Calls))
	}
	tiles := [][2]string{
		{"tokens", humanCount(u.Total())},
		{"cache hit", percent(u.CacheRead, u.Prompt())},
		{"new tok/h", humanCount(perHour(u.Fresh(), win, now))},
		{"tok/call", per(u.Total())},
		{"tools/call", toolsPerCall},
		{"reasoning", percent(u.Reasoning, u.Output)},
		{"calls", humanCount(int64(ws.Calls))},
		{"sessions", fmt.Sprint(ws.Sessions)},
	}
	const minTileW = 11
	tiles = tiles[:min(len(tiles), max(w/minTileW, 1))]
	tileW := w / len(tiles)
	var values, labels strings.Builder
	for _, t := range tiles {
		values.WriteString(styleBold.Render(fit(" "+t[1], tileW)))
		labels.WriteString(styleDim.Render(fit(" "+t[0], tileW)))
	}
	return []string{section("headline · "+win.String(), w), values.String(), labels.String()}
}

// percent formats part as a percentage of total.
func percent(part, total int64) string {
	if total <= 0 {
		return "–"
	}
	pct := 100 * float64(part) / float64(total)
	if part > 0 && pct < 0.5 {
		return "<1%"
	}
	return fmt.Sprintf("%.0f%%", pct)
}

// perHour averages n over the hours elapsed in a window. The first hour
// counts as a full one, so that a few minutes are not extrapolated.
func perHour(n int64, win agents.Window, now time.Time) int64 {
	return int64(float64(n) / max(now.Sub(win.Start(now)).Hours(), 1))
}

// activityLines renders the activity graph over the full width, h rows
// tall, with a caption and a time axis.
func activityLines(s *agents.Snapshot, w, h int) []string {
	activity := make([]float64, len(s.Activity))
	var peak int64
	for i, v := range s.Activity {
		activity[i] = float64(v)
		peak = max(peak, v)
	}
	caption := fmt.Sprintf("activity · new tokens per %s · peak %s", humanDuration(agents.ActivityBucket), humanCount(peak))
	lines := []string{section(caption, w)}
	accent := lipgloss.NewStyle().Foreground(agentColor(s.ID))
	for _, row := range graph(stretch(activity, w), w, h, float64(peak)) {
		lines = append(lines, accent.Render(row))
	}
	return append(lines, styleDim.Render(axis(w)))
}

// stretch resamples vals to exactly w values by repeating or skipping some.
func stretch(vals []float64, w int) []float64 {
	if len(vals) == 0 || w <= 0 {
		return nil
	}
	out := make([]float64, w)
	for i := range out {
		out[i] = vals[i*len(vals)/w]
	}
	return out
}

// axis labels the time span of the activity graph across w cells.
func axis(w int) string {
	const ticks = 4
	span := agents.ActivityBuckets * agents.ActivityBucket
	var b strings.Builder
	for i := range ticks {
		label := fmt.Sprintf("-%.0fh", (span * time.Duration(ticks-i) / ticks).Hours())
		b.WriteString(fit(label, w*(i+1)/ticks-w*i/ticks))
	}
	return b.String()[:w-len("now")] + "now"
}

// tokenMix renders the composition of u as a stacked bar with a legend.
func tokenMix(u agents.Usage, w int) []string {
	parts := []struct {
		name string
		n    int64
		col  color.Color
	}{
		{"cache read", u.CacheRead, colOK},
		{"cache write", u.CacheWrite, colTx},
		{"input", u.Input, colSys},
		{"output", u.Output, colOutput},
	}
	vals := make([]int64, len(parts))
	for i, p := range parts {
		vals[i] = p.n
	}
	bar := " "
	legend := make([]string, 2)
	for i, cells := range splitCells(vals, w-2) {
		p := parts[i]
		style := lipgloss.NewStyle().Foreground(p.col)
		bar += style.Render(strings.Repeat("■", cells))
		legend[i/2] += fit(style.Render(" ■ ")+styleText.Render(fit(p.name, 12)+right(humanCount(p.n), 6))+
			styleDim.Render(right(percent(p.n, u.Total()), 5)), w/2)
	}
	return append([]string{bar}, legend...)
}

// splitCells divides w cells in proportion to vals. Every non-zero value
// gets at least one cell, at the expense of the largest.
func splitCells(vals []int64, w int) []int {
	cells := make([]int, len(vals))
	var total int64
	for _, v := range vals {
		total += v
	}
	if total <= 0 {
		return cells
	}
	left, largest := w, 0
	for i, v := range vals {
		if v > 0 {
			cells[i] = max(int(float64(v)/float64(total)*float64(w)), 1)
		}
		left -= cells[i]
		if v > vals[largest] {
			largest = i
		}
	}
	cells[largest] = max(cells[largest]+left, 0)
	return cells
}

// shareBar renders part of total as a w-cell bar followed by a percentage.
func shareBar(part, total int64, w int, col color.Color) string {
	const pctW = 5
	barW := max(w-pctW, 0)
	filled := splitCells([]int64{part, max(total-part, 0)}, barW)[0]
	return lipgloss.NewStyle().Foreground(col).Render(strings.Repeat("■", filled)) +
		styleDim.Render(strings.Repeat("■", barW-filled)) +
		styleText.Render(right(percent(part, total), pctW))
}

// agentBars renders the main thread and subagents with their token share.
func agentBars(ws *agents.WindowStats, w int, col color.Color) []string {
	const nameW, numW = 20, 7
	rows := []string{styleDim.Render(fit(" agent", nameW) + right("share of tokens", w-nameW-3*numW) +
		right("runs", numW) + right("calls", numW) + right("tokens", numW))}
	for _, a := range ws.Agents {
		name := " ↳ " + a.Name
		if a.Name == "main" {
			name = " main thread"
		}
		rows = append(rows, styleText.Render(fit(name, nameW-1)+" ")+
			shareBar(a.Usage.Total(), ws.Usage.Total(), w-nameW-3*numW, col)+
			styleText.Render(right(fmt.Sprint(a.Runs), numW)+
				right(humanCount(int64(a.Calls)), numW)+
				right(humanCount(a.Usage.Total()), numW)))
	}
	return rows
}

// modelBars renders the models with their token share.
func modelBars(ws *agents.WindowStats, w int, col color.Color) []string {
	const nameW, numW = 20, 7
	rows := []string{styleDim.Render(fit(" model", nameW) + right("share of tokens", w-nameW-3*numW) +
		right("calls", numW) + right("output", numW) + right("tokens", numW))}
	for _, mdl := range ws.Models {
		rows = append(rows, styleText.Render(fit(" "+shortModel(mdl.Name), nameW-1)+" ")+
			shareBar(mdl.Usage.Total(), ws.Usage.Total(), w-nameW-3*numW, col)+
			styleText.Render(right(humanCount(int64(mdl.Calls)), numW)+
				right(humanCount(mdl.Usage.Output), numW)+
				right(humanCount(mdl.Usage.Total()), numW)))
	}
	return rows
}

// toolBars renders the tools with their share of all tool calls.
func toolBars(ws *agents.WindowStats, w int, col color.Color) []string {
	const nameW, numW = 20, 7
	rows := []string{styleDim.Render(fit(" tool", nameW) + right("share of tool calls", w-nameW-numW) + right("calls", numW))}
	for _, t := range ws.Tools {
		rows = append(rows, styleText.Render(fit(" "+shortTool(t.Name), nameW-1)+" ")+
			shareBar(int64(t.ToolCalls), int64(ws.ToolCalls), w-nameW-numW, col)+
			styleText.Render(right(humanCount(int64(t.ToolCalls)), numW)))
	}
	return rows
}

// shortModel drops the vendor prefix, which the panel title already implies.
func shortModel(name string) string { return strings.TrimPrefix(name, "claude-") }

// shortTool abbreviates MCP tools, named mcp__<server>__<tool>, whose server
// part would otherwise crowd out the name.
func shortTool(name string) string {
	if parts := strings.SplitN(name, "__", 3); len(parts) == 3 && parts[0] == "mcp" {
		return "mcp·" + parts[2]
	}
	return name
}

// sessionTable renders the recent sessions with project, model and calls,
// including the section caption.
func sessionTable(s *agents.Snapshot, w int, now time.Time) []string {
	const dirW, modelW, numW, ageW = 20, 18, 8, 13
	titleW := w - 3 - dirW - modelW - 2*numW - ageW
	lines := []string{
		section("recent sessions · 7d", w),
		styleDim.Render("   " + fit("title", titleW) + fit("project", dirW) + fit("model", modelW) +
			right("calls", numW) + right("tokens", numW) + right("active", ageW)),
	}
	for i := range s.Sessions {
		sess := &s.Sessions[i]
		dir := ""
		if sess.Dir != "" {
			dir = filepath.Base(sess.Dir)
		}
		age := now.Sub(sess.Last)
		dot, style := styleDim.Render(" ○ "), styleText
		if age < activeWithin {
			dot, style = lipgloss.NewStyle().Foreground(colOK).Render(" ● "), styleBold
		}
		lines = append(lines, dot+style.Render(fit(sessionTitle(sess), titleW-1)+" ")+
			styleDim.Render(fit(dir, dirW-1)+" "+fit(shortModel(sess.Model), modelW))+
			styleText.Render(right(humanCount(int64(sess.Calls)), numW)+right(humanCount(sess.Usage.Total()), numW))+
			styleDim.Render(right(humanDuration(age)+" ago", ageW)))
	}
	return slices.Clip(lines)
}
