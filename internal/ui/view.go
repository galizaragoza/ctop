package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// Terminal size thresholds.
const (
	minWidth  = 70
	minHeight = 20
	wideWidth = 120 // from here on, system and agent panels sit side by side
)

// layout holds the panel geometry for the current terminal size.
type layout struct {
	wide   bool
	sys    bool // the system column is drawn
	agents bool // the agent column is drawn
	choice bool // narrow layout with both columns enabled: v picks one
	bodyH  int  // everything above the footer
	sysW   int  // width of the system column
	agentW int  // width of the agent column
	cpuH   int
	midH   int // memory and network row
	procH  int
}

func (m Model) layout() layout {
	l := layout{wide: m.width >= wideWidth, bodyH: m.height - 1, sysW: m.width, agentW: m.width}
	l.sys = !m.hidden.has(0)
	// Until the providers are known the agent column shows a placeholder.
	l.agents = len(m.agents) == 0 || len(m.shownAgents()) > 0
	switch {
	case !l.sys || !l.agents:
		// A lone column takes the full width.
	case l.wide:
		l.agentW = min(max(m.width*45/100, 56), 92)
		l.sysW = m.width - l.agentW
	default:
		l.choice = true
		l.sys, l.agents = !m.showAgents, m.showAgents
	}
	l.cpuH = min(max(l.bodyH/4, 6), 11)
	l.midH = min(max((l.bodyH-l.cpuH)*2/5, 7), 11)
	l.procH = l.bodyH - l.cpuH - l.midH
	return l
}

// procVisible is the number of process rows that fit in the table.
func (l layout) procVisible() int { return max(l.procH-3, 0) } // borders and header

// View implements [tea.Model].
func (m Model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.WindowTitle = "ctop"
	return v
}

// render draws the whole screen: exactly m.height lines of m.width cells.
func (m Model) render() string {
	switch {
	case m.width == 0:
		return "" // size not known yet
	case m.width < minWidth || m.height < minHeight:
		return fmt.Sprintf("terminal too small: %dx%d, need at least %dx%d", m.width, m.height, minWidth, minHeight)
	}

	l := m.layout()
	var body string
	switch {
	case l.sys && l.agents:
		body = lipgloss.JoinHorizontal(lipgloss.Top, m.systemColumn(l), m.agentColumn(l.agentW, l.bodyH))
	case l.agents:
		body = m.agentColumn(l.agentW, l.bodyH)
	case l.sys:
		body = m.systemColumn(l)
	default:
		hint := fmt.Sprintf(" all panels hidden · press %s to show one", m.panelKeys())
		body = box("ctop", "", m.width, l.bodyH, colSys, []string{styleDim.Render(hint)})
	}
	return body + "\n" + m.footer(l)
}

func (m Model) systemColumn(l layout) string {
	memW := l.sysW / 2
	return lipgloss.JoinVertical(lipgloss.Left,
		m.cpuBox(l.sysW, l.cpuH),
		lipgloss.JoinHorizontal(lipgloss.Top, m.memBox(memW, l.midH), m.netBox(l.sysW-memW, l.midH)),
		m.procBox(l.sysW, l.procH),
	)
}

// panelKeys names the keys that toggle panels, such as "1-3".
func (m Model) panelKeys() string {
	if n := m.numPanels(); n > 1 {
		return fmt.Sprintf("1-%d", n)
	}
	return "1"
}

func (m Model) footer(l layout) string {
	key := func(k, desc string) string { return styleBold.Render(k) + styleDim.Render(" "+desc) }
	keys := []string{
		key("q", "quit"),
		key("p", "pause"),
		key("s", "sort:"+m.sort.String()),
		key("a", "agent procs"),
		key("tab", "win:"+m.window.String()),
		key("↑↓", "scroll"),
		key("+/-", m.opts.Interval.String()),
	}
	keys = slices.Insert(keys, 1, key(m.panelKeys(), "panels"))
	if l.choice {
		keys = slices.Insert(keys, 1, key("v", "view"))
	}

	status := time.Now().Format("15:04:05")
	if m.paused {
		status = lipgloss.NewStyle().Foreground(colTx).Bold(true).Render("PAUSED") + " " + status
	}
	status = styleDim.Render(status) + " "
	left := " " + strings.Join(keys, styleDim.Render("  "))
	return fit(left, m.width-lipgloss.Width(status)) + status
}
