package ui

import (
	"fmt"
	"image/color"
	"math"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Palette.
var (
	colBorder = lipgloss.Color("#414868")
	colText   = lipgloss.Color("#c0caf5")
	colDim    = lipgloss.Color("#565f89")
	colSys    = lipgloss.Color("#7aa2f7")
	colRx     = lipgloss.Color("#7dcfff")
	colTx     = lipgloss.Color("#bb9af7")
	colOK     = lipgloss.Color("#9ece6a")
	colOutput = lipgloss.Color("#e0af68")
	colWarn   = lipgloss.Color("#e0af68")

	styleText = lipgloss.NewStyle().Foreground(colText)
	styleDim  = lipgloss.NewStyle().Foreground(colDim)
	styleBold = lipgloss.NewStyle().Foreground(colText).Bold(true)
)

// heat maps a percentage (0-100) to a green→yellow→red foreground style.
// The styles are built once; rendering picks one by index.
var heat = func() (styles [101]lipgloss.Style) {
	stops := [3][3]float64{{0x9e, 0xce, 0x6a}, {0xe0, 0xaf, 0x68}, {0xf7, 0x76, 0x8e}}
	for i := range styles {
		t := float64(i) / 50 // 0..2 across the two segments
		seg := min(int(t), 1)
		t -= float64(seg)
		var rgb [3]uint8
		for c := range rgb {
			rgb[c] = uint8(stops[seg][c] + t*(stops[seg+1][c]-stops[seg][c]))
		}
		styles[i] = lipgloss.NewStyle().Foreground(color.RGBA{rgb[0], rgb[1], rgb[2], 0xff})
	}
	return styles
}()

func heatStyle(pct float64) lipgloss.Style {
	if math.IsNaN(pct) {
		pct = 0
	}
	return heat[int(min(max(pct, 0), 100))]
}

// fit truncates or right-pads s to exactly w terminal cells.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if n := lipgloss.Width(s); n > w {
		return ansi.Truncate(s, w, "…")
	} else if n < w {
		return s + strings.Repeat(" ", w-n)
	}
	return s
}

// right right-aligns s in w terminal cells.
func right(s string, w int) string {
	if n := lipgloss.Width(s); n < w {
		return strings.Repeat(" ", w-n) + s
	}
	return s
}

// box draws a rounded w×h frame around lines, with title set into the top
// border on the left and info on the right. Lines are fitted to the frame;
// surplus lines are dropped and missing ones left blank.
func box(title, info string, w, h int, accent color.Color, lines []string) string {
	border := lipgloss.NewStyle().Foreground(colBorder)
	inner := w - 2

	head := " " + lipgloss.NewStyle().Foreground(accent).Bold(true).Render(title) + " "
	if info != "" && lipgloss.Width(head)+lipgloss.Width(info)+5 <= inner {
		fill := inner - 1 - lipgloss.Width(head) - lipgloss.Width(info) - 3
		head += border.Render(strings.Repeat("─", fill)) + " " + info + " " + border.Render("─")
	} else {
		head = fit(head, min(lipgloss.Width(head), inner-1))
		head += border.Render(strings.Repeat("─", inner-1-lipgloss.Width(head)))
	}

	var b strings.Builder
	b.WriteString(border.Render("╭─") + head + border.Render("╮"))
	side := border.Render("│")
	for i := range h - 2 {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		b.WriteString("\n" + side + fit(line, inner) + side)
	}
	b.WriteString("\n" + border.Render("╰"+strings.Repeat("─", inner)+"╯"))
	return b.String()
}

// section renders a dim rule with a caption, used to separate the parts of
// a panel.
func section(caption string, w int) string {
	s := "─ " + caption + " "
	return styleDim.Render(s + strings.Repeat("─", max(0, w-lipgloss.Width(s))))
}

// meter renders a w-cell horizontal bar filled to pct percent.
func meter(pct float64, w int) string {
	if w <= 0 {
		return ""
	}
	filled := int(math.Round(min(max(pct, 0), 100) / 100 * float64(w)))
	return heatStyle(pct).Render(strings.Repeat("■", filled)) +
		styleDim.Render(strings.Repeat("■", w-filled))
}

// graph plots the most recent w values as a column chart h rows tall, scaled
// so that top spans the full height. Rows are returned top first and
// unstyled, one cell per value, right-aligned so new samples enter from the
// right as in btop.
func graph(vals []float64, w, h int, top float64) []string {
	const blocks = " ▁▂▃▄▅▆▇█"
	if w <= 0 || h <= 0 {
		return nil
	}
	if len(vals) > w {
		vals = vals[len(vals)-w:]
	}
	if top <= 0 {
		top = 1
	}
	glyphs := []rune(blocks)
	rows := make([]string, h)
	var b strings.Builder
	for r := range h {
		b.Reset()
		b.WriteString(strings.Repeat(" ", w-len(vals)))
		floor := (h - 1 - r) * 8 // eighths of a cell below this row
		for _, v := range vals {
			level := int(math.Round(min(max(v/top, 0), 1) * float64(h*8)))
			if v > 0 && level == 0 {
				level = 1 // keep any activity visible
			}
			b.WriteRune(glyphs[min(max(level-floor, 0), 8)])
		}
		rows[r] = b.String()
	}
	return rows
}

// heatRows colours graph rows by height: green at the bottom, red on top.
func heatRows(rows []string) []string {
	for r := range rows {
		rows[r] = heatStyle(100 * float64(len(rows)-r) / float64(len(rows))).Render(rows[r])
	}
	return rows
}

// humanBytes formats a byte count with binary prefixes, e.g. "1.5G".
func humanBytes(n float64) string {
	const units = "BKMGTP"
	i := 0
	for n >= 1024 && i < len(units)-1 {
		n /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0fB", n)
	}
	return fmt.Sprintf("%.*f%c", decimals(n), n, units[i])
}

// humanCount formats a count with decimal suffixes, e.g. "12.3k".
func humanCount(n int64) string {
	switch v := float64(n); {
	case n < 1000:
		return fmt.Sprint(n)
	case n < 1e6:
		return fmt.Sprintf("%.*fk", decimals(v/1e3), v/1e3)
	case n < 1e9:
		return fmt.Sprintf("%.*fM", decimals(v/1e6), v/1e6)
	default:
		return fmt.Sprintf("%.*fB", decimals(v/1e9), v/1e9)
	}
}

// decimals picks a precision that keeps a scaled value to about three
// significant digits.
func decimals(v float64) int {
	switch {
	case v < 10:
		return 2
	case v < 100:
		return 1
	default:
		return 0
	}
}

// humanDuration formats d using its two most significant units, e.g.
// "3d 4h", "1h 12m", "45s".
func humanDuration(d time.Duration) string {
	d = d.Round(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%dd %dh", int(d.Hours())/24, int(d.Hours())%24)
	}
}
