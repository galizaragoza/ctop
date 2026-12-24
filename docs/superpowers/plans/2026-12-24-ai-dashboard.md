# AI-only dashboard Implementation Plan

**Goal:** Turn the full-width agent view into a dashboard with derived metrics and clearer visuals.

**Architecture:** `internal/agents` gains limit window lengths and pace projection. A new
`internal/ui/dashboard.go` composes the wide layout from existing widgets plus a stacked bar,
share bars and a stretched activity graph. The combined system + AI view is untouched.

**Tech Stack:** Go, Bubble Tea v2, Lip Gloss v2; no new dependencies.

**Spec:** `docs/superpowers/specs/2026-12-24-ai-dashboard-design.md`

## Review Focus

- Limits reported long ago: pace uses the report time, not now.
- Selected window without activity: ratios show "–", no division by zero.
- Two busy tools on a short terminal: output still fills the screen exactly.
- Wide characters and long MCP tool names stay aligned.
- Just after midnight: tokens per hour is not extrapolated from minutes.

### Task 1: Limit pace (`internal/agents`)

- [x] Tests `TestLimitPace`, `TestLimitWindows`
- [x] `Limit.Window time.Duration`; `func (l Limit) Pace(at time.Time) (Pace, bool)` with
  `Pace{AtReset float64; FullAt time.Time}`; `func (w Window) Start(now time.Time) time.Time`
- [x] Claude and Codex fill `Limit.Window`

### Task 2: Dashboard (`internal/ui/dashboard.go`)

- [x] Tests `TestDashboard`, `TestCombinedViewUnchanged`, `TestStackedBar`, `TestStretch`,
  `TestHeadlineEmptyWindow`, extra `TestRenderFillsScreen` variants
- [x] `dashboardLines(i, w, h int) []string`, used by `agentColumn` from 120 columns
- [x] Headline numbers and pace in the single-column view when the system column is not drawn

### Task 3: Footer label and README
