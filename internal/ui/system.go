package ui

import (
	"fmt"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
)

// cpuBox draws the utilisation history next to a per-core meter grid.
func (m Model) cpuBox(w, h int) string {
	iw, ih := w-2, h-2
	cpu := &m.sys.CPU

	// Cores fill the grid column by column, using at most half the width.
	const cellW = 15
	cols := min((len(cpu.Cores)+ih-1)/ih, max(iw/2/cellW, 1))
	graphW := iw - cols*cellW - 1
	rows := heatRows(graph(m.cpuHist, graphW, ih, 100))

	lines := make([]string, ih)
	for r := range lines {
		var b strings.Builder
		b.WriteString(rows[r])
		b.WriteByte(' ')
		for c := range cols {
			i := c*ih + r
			if i >= len(cpu.Cores) {
				break
			}
			pct := cpu.Cores[i]
			b.WriteString(styleDim.Render(fmt.Sprintf("C%-3d", i)) + meter(pct, 5) +
				heatStyle(pct).Render(fmt.Sprintf(" %3.0f%% ", pct)))
		}
		lines[r] = b.String()
	}

	info := fmt.Sprintf("load %.2f %.2f %.2f", m.sys.Load[0], m.sys.Load[1], m.sys.Load[2])
	if cpu.Temp > 0 {
		info += fmt.Sprintf(" · %.0f°C", cpu.Temp)
	}
	info += " · up " + humanDuration(m.sys.Uptime)
	if full := cpu.Model + " · " + info; cpu.Model != "" && lipgloss.Width(full) <= iw-16 {
		info = full
	}
	return box(fmt.Sprintf("cpu %.0f%%", cpu.Total), styleDim.Render(info), w, h, colSys, lines)
}

// meterRow lays out "label ■■■■■ text" across w cells.
func meterRow(label string, pct float64, text string, w int) string {
	const labelW, textW = 7, 12
	return styleText.Render(fit(label, labelW)) + meter(pct, w-labelW-textW-1) + " " +
		styleText.Render(right(text, textW))
}

// memBox draws memory, swap and filesystem usage.
func (m Model) memBox(w, h int) string {
	iw := w - 2
	mem := &m.sys.Mem
	pct := func(part, total uint64) float64 {
		if total == 0 {
			return 0
		}
		return 100 * float64(part) / float64(total)
	}
	ratio := func(part, total uint64) string {
		return humanBytes(float64(part)) + "/" + humanBytes(float64(total))
	}

	lines := []string{
		meterRow("used", pct(mem.Used, mem.Total), ratio(mem.Used, mem.Total), iw),
		meterRow("cache", pct(mem.Cached, mem.Total), humanBytes(float64(mem.Cached)), iw),
	}
	if mem.SwapTotal > 0 {
		lines = append(lines, meterRow("swap", pct(mem.SwapUsed, mem.SwapTotal), ratio(mem.SwapUsed, mem.SwapTotal), iw))
	}
	lines = append(lines, section("disks", iw))
	for _, d := range m.sys.Disks {
		lines = append(lines, meterRow(d.Mount, pct(d.Used, d.Total), ratio(d.Used, d.Total), iw))
	}

	info := fmt.Sprintf("%.0f%% of %s", pct(mem.Used, mem.Total), humanBytes(float64(mem.Total)))
	return box("mem", styleDim.Render(info), w, h, colSys, lines)
}

// netBox draws download and upload throughput histories, each scaled to its
// own visible peak.
func (m Model) netBox(w, h int) string {
	iw, ih := w-2, h-2
	net := &m.sys.Net

	half := func(arrow string, col lipgloss.Style, hist []float64, rate float64, total uint64, rows int) []string {
		visible := hist[max(len(hist)-iw, 0):]
		peak := 1024.0
		if len(visible) > 0 {
			peak = max(peak, slices.Max(visible))
		}
		head := col.Bold(true).Render(arrow + " " + humanBytes(rate) + "/s")
		detail := "  peak " + humanBytes(peak) + "/s  total " + humanBytes(float64(total))
		if lipgloss.Width(head)+len(detail) <= iw {
			head += styleDim.Render(detail)
		}
		out := []string{head}
		for _, row := range graph(hist, iw, rows-1, peak) {
			out = append(out, col.Render(row))
		}
		return out
	}

	down := ih / 2
	lines := half("▼", lipgloss.NewStyle().Foreground(colRx), m.rxHist, net.RxRate, net.RxTotal, ih-down)
	lines = append(lines, half("▲", lipgloss.NewStyle().Foreground(colTx), m.txHist, net.TxRate, net.TxTotal, down)...)
	return box("net", "", w, h, colSys, lines)
}

// procBox draws the process table. Processes belonging to an AI tool are
// marked and tinted with that tool's colour.
func (m Model) procBox(w, h int) string {
	iw := w - 2
	rows := m.procRows()
	visible := max(h-3, 0)
	first := min(m.scroll, max(len(rows)-visible, 0))

	const format = "%s%7s %-8s %6s %6s "
	cmdW := iw - lipgloss.Width(fmt.Sprintf(format, "  ", "", "", "", ""))
	lines := []string{styleDim.Render(fmt.Sprintf(format, "  ", "PID", "USER", "CPU%", "MEM") + "COMMAND")}
	for _, p := range rows[first:min(first+visible, len(rows))] {
		mark, style := "  ", styleText
		switch {
		case p.agent >= 0:
			mark, style = "◆ ", lipgloss.NewStyle().Foreground(agentColor(m.agents[p.agent].ID))
		case p.CPU < 0.05:
			style = styleDim
		}
		line := fmt.Sprintf(format, mark, fmt.Sprint(p.PID), fit(p.User, 8),
			fmt.Sprintf("%.1f", p.CPU), humanBytes(float64(p.RSS)))
		lines = append(lines, style.Render(line+fit(p.Cmd, cmdW)))
	}

	info := fmt.Sprintf("%d procs · by %s", len(rows), m.sort)
	if m.agentsOnly {
		info = "agent procs · " + info
	}
	return box("proc", styleDim.Render(info), w, h, colSys, lines)
}
