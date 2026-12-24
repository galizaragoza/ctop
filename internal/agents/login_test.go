package agents

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestLoggedOut(t *testing.T) {
	for out, want := range map[string]bool{
		`{"loggedIn": false, "authMethod": "none"}`: true,
		`{"loggedIn": true}`:                        false,
		`{}`:                                        false, // unknown: let /usage try
		`error: unknown command 'auth'`:             false,
		``:                                          false,
	} {
		if got := loggedOut([]byte(out)); got != want {
			t.Errorf("loggedOut(%q) = %v", out, got)
		}
	}
}

// TestLoggedOutNote checks that being logged out is reported, retried
// sooner than the refresh period, and cleared after logging in.
func TestLoggedOutNote(t *testing.T) {
	result := errLoggedOut
	runs := 0
	c := NewClaude(t.TempDir())
	c.refreshRun = func(context.Context) error { runs++; return result }
	c.RefreshLimits(time.Hour)

	now := time.Now()
	refresh := func(at time.Time) string {
		c.refreshLimits(at)
		for c.refreshing.Load() {
			time.Sleep(time.Millisecond)
		}
		return c.Snapshot(at).LimitsNote
	}
	if note := refresh(now); note == "" {
		t.Error("logged out, but no note")
	}
	result = nil
	if note := refresh(now.Add(minLimitRefresh)); note != "" || runs != 2 {
		t.Errorf("after login: note %q, %d runs", note, runs)
	}
	result = errors.New("offline")
	if note := refresh(now.Add(3 * time.Hour)); note != "" {
		t.Errorf("other failure: note %q", note)
	}
}
