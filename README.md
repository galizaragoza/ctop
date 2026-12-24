# ctop

A btop-style terminal resource monitor for Linux that also tracks agentic AI
coding tools. Next to the usual CPU, memory, disk, network and process panels,
ctop detects **Claude Code** and **Codex** and shows what they are doing to
your quota.

Written in Go with [Bubble Tea](https://charm.land/bubbletea) v2.

## Features

System panels

- CPU: utilisation history, per-core meters, load average, temperature, uptime
- Memory, swap and mounted filesystems
- Network download/upload rate history
- Process table, sortable by CPU, memory or PID; AI agent processes are
  marked `◆` and can be isolated with `a`

AI agent panels, one per detected tool

- Version, plan, and running processes with their combined CPU and memory
- Rate limits (session / weekly / monthly) with time until reset
- Token usage (input, output, cached), model calls and tool calls over the
  last 5 hours, today, and the last 7 days
- Activity sparkline: new tokens per 15 minutes over the last 24 hours
- Breakdown by agent (main thread and each subagent type: runs, calls, tool
  calls, tokens, share), by model, and by tool
- Recent sessions with title, subagent count, tokens and last activity

AI dashboard: hide the system column with `1` on a terminal of 120 columns or
more, and each tool's panel turns into a dashboard that adds

- Limit pace: when a limit will be full, or how much of it will be used at
  its reset, if the average rate since the window opened continues
- Headline numbers for the selected window: tokens, cache hit rate, new
  tokens per hour, tokens and tool calls per model call, reasoning share of
  output, calls and sessions
- A full-width activity graph with peak and time axis
- The token mix as a stacked bar, and share bars for agents, models and tools
- Project, model and calls of every recent session

Below 120 columns the agent view keeps its single column and gains the limit
pace and headline numbers.

## Usage

```sh
go build -o ctop .
./ctop
```

| Key         | Action                                              |
| ----------- | --------------------------------------------------- |
| `q`, `esc`  | quit                                                |
| `p`, space  | pause                                               |
| `s`         | cycle process sort: cpu → mem → pid                 |
| `a`         | show only AI agent processes                        |
| `tab`       | cycle the headline and breakdown window: 5h → today → 7d         |
| `↑` `↓`     | scroll the process table (also `j`/`k`, PgUp/PgDn)  |
| `+` `-`     | change the system refresh interval                  |
| `1`–`9`     | toggle a panel: `1` system, `2` Claude Code, `3` Codex |
| `v`         | below 120 columns: switch system / agent panels     |

Flags: `-interval`, `-agent-interval`, `-limit-refresh`, `-claude-dir`,
`-codex-dir`, and `-json` to print one agent usage snapshot and exit.

## Where the agent data comes from

ctop never calls a provider API itself and never reads credential files;
everything is derived from files the tools already write.

The one thing it runs is `claude -p /usage`: Claude Code only rewrites its
cached limits when its usage screen is opened, so ctop asks it to whenever
they are older than `-limit-refresh` (default 5m, at least 1m). That contacts
Anthropic through Claude Code but makes no model call, uses no tokens and
saves no session. `-limit-refresh 0` turns it off and keeps ctop fully
offline. This needs the `claude` command itself to be logged in, which ctop
checks first with `claude auth status`; the desktop app's login does not
count. If it is not, the limits section says so.

| Tool        | Detected by                          | Usage                                                        | Limits and plan                                                |
| ----------- | ------------------------------------ | ------------------------------------------------------------ | -------------------------------------------------------------- |
| Claude Code | `claude` on `PATH`, or `~/.claude`   | `projects/**/<session>.jsonl` and `subagents/agent-*.jsonl`  | `cachedUsageUtilization` and `oauthAccount` in `~/.claude.json` |
| Codex       | `codex` on `PATH`, or `~/.codex`     | `sessions/**/rollout-*.jsonl`                                | `rate_limits` of the latest `token_count` event                |

`$CLAUDE_CONFIG_DIR` and `$CODEX_HOME` are honoured.

Consequences worth knowing:

- Limits are as fresh as the tool's own last report, shown as "as of … ago".
  A limit whose window has since rolled over is shown as reset. Codex has no
  way to be asked, so its limits only move when Codex is used.
- The 5h usage window is a rolling five hours, not the provider's session
  window, so its tokens do not map one-to-one onto the session limit.
- Cache hit rate is cache reads over all prompt tokens. Tokens per hour count
  new (uncached) tokens over the elapsed wall-clock time of the window.
- Limit pace is a straight-line projection from the last report. It is left
  out for the first 5% of a window and for limits of unknown length.
- Only logs modified in the last 7 days are read. Logs are tailed
  incrementally: after the first scan a refresh parses only appended lines.
- These on-disk formats are undocumented and may change between releases.

## Layout

```
main.go              flags and program setup
internal/sysmon      procfs/sysfs sampler (no cgo, no dependencies)
internal/agents      provider detection, log tailing, usage aggregation
  tail.go            incremental JSONL tailer
  summarize.go       provider-independent aggregation
  claude.go codex.go provider-specific parsing
internal/ui          Bubble Tea model, layout and widgets
```

Adding a tool means implementing `agents.Provider` and passing it to
`agents.NewCollector`.

## Not in this demo

GPU and disk I/O panels, per-process tree and signals, estimated cost, and
themes.
