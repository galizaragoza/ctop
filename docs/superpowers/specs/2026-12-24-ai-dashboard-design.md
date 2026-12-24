# AI-only dashboard

Approved in chat on 2026-12-24.

**Intent.** With the system column hidden, answer at a glance: "will I hit my
limit, and what is eating it?" Today that view is the side column stretched
to full width.

**Goals**

- At 120+ columns with the system column hidden, each installed tool gets a
  dashboard: status, limits, headline numbers, activity graph, then two
  columns (token mix and agents; models and tools), then sessions.
- New metrics: cache hit rate, reasoning share of output, tokens per call,
  tools per call, tokens per hour, session count, and limit pace (projected
  time to full).
- `tab` switches the window of the headline numbers and breakdowns.
- Under 120 columns the agent view stays single-column and gains the headline
  numbers.
- The least important sections drop first when height is short.
- The footer label of `a` becomes "agent procs".

**Non-goals.** Estimated cost, merging tools into one total, new
dependencies, changes to the combined system + AI view.

**Rules**

- Pace assumes the average rate since the window opened continues. It is shown
  only when the window length is known, the window is still open, and at least
  5% of it has elapsed (earlier projections are noise).
- A ratio with no denominator is shown as "–", not 0.

**Approaches**

1. Extend the existing panels, reusing current widgets. *Picked*: least code.
2. A separate screen with its own key: duplicates layout and rendering.
3. One merged Claude + Codex total: blurs separate quotas.
