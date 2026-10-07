// Command ctop is a btop-style terminal resource monitor for Linux that also
// tracks agentic AI coding tools. Next to CPU, memory, network and process
// panels it shows, for every detected tool (Claude Code, Codex), the current
// rate limits and the token usage, model calls and tool calls of recent
// sessions, broken down by model and by subagent.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/x02/ctop/internal/agents"
	"github.com/x02/ctop/internal/sysmon"
	"github.com/x02/ctop/internal/ui"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "ctop:", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		interval      = flag.Duration("interval", 2*time.Second, "system refresh interval")
		agentInterval = flag.Duration("agent-interval", 5*time.Second, "AI agent usage refresh interval")
		claudeDir     = flag.String("claude-dir", "", "Claude Code data directory (default $CLAUDE_CONFIG_DIR or ~/.claude)")
		codexDir      = flag.String("codex-dir", "", "Codex data directory (default $CODEX_HOME or ~/.codex)")
		limitRefresh  = flag.Duration("limit-refresh", 5*time.Minute, "renew Claude Code rate limits older than this by running 'claude -p /usage'; 0 to never")
		dump          = flag.Bool("json", false, "print one AI agent usage snapshot as JSON and exit")
	)
	flag.Parse()
	if *interval <= 0 || *agentInterval <= 0 {
		return fmt.Errorf("refresh intervals must be positive")
	}

	if *limitRefresh < 0 {
		return fmt.Errorf("limit refresh period must not be negative")
	}

	claude := agents.NewClaude(*claudeDir)
	collector := agents.NewCollector(claude, agents.NewCodex(*codexDir))
	if *dump {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(collector.Collect(time.Now()))
	}

	claude.RefreshLimits(*limitRefresh)
	model := ui.New(sysmon.NewSampler(), collector, ui.Options{
		Interval:      *interval,
		AgentInterval: *agentInterval,
	})

	// Bubble Tea handles SIGINT and SIGTERM itself, but not the terminal
	// going away; without this a closed terminal would leave ctop running.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGHUP)
	defer stop()
	_, err := tea.NewProgram(model, tea.WithContext(ctx)).Run()
	if ctx.Err() != nil {
		return nil // hung up: nobody is left to report to
	}
	return err
}
