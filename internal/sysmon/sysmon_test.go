package sysmon

import "testing"

func TestParseCPUTimes(t *testing.T) {
	const stat = `cpu  100 0 50 800 50 0 0 0 0 0
cpu0 60 0 20 400 20 0 0 0 0 0
cpu1 40 0 30 400 30 0 0 0 0 0
intr 12345
`
	got := parseCPUTimes(stat)
	want := []cpuTimes{{busy: 150, total: 1000}, {busy: 80, total: 500}, {busy: 70, total: 500}}
	if len(got) != len(want) {
		t.Fatalf("got %d entries, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	next := cpuTimes{busy: 200, total: 1100}
	if pct := next.percentSince(got[0]); pct != 50 {
		t.Errorf("percentSince = %v, want 50", pct)
	}
	if pct := got[0].percentSince(next); pct != 0 {
		t.Errorf("percentSince with counters going backwards = %v, want 0", pct)
	}
}

func TestParseProcStat(t *testing.T) {
	// The comm field may contain spaces and parentheses.
	const stat = "4242 (tmux: (srv) x) S 1 4242 4242 0 -1 4194560 500 0 0 0 " +
		"30 12 0 0 20 0 3 0 98765 123456789 2048 18446744073709551615 0 0 0"
	got, ok := parseProcStat(stat)
	if !ok {
		t.Fatal("parseProcStat failed")
	}
	want := procStat{name: "tmux: (srv) x", state: 'S', ppid: 1, ticks: 42, threads: 3, start: 98765, rssPages: 2048}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}

	if _, ok := parseProcStat("1 (short) S 0"); ok {
		t.Error("truncated stat line was accepted")
	}
}

func TestParseNetDev(t *testing.T) {
	const dev = `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo:    9999      10    0    0    0     0          0         0     9999      10    0    0    0     0       0          0
  eth0:    1000      10    0    0    0     0          0         0      200      10    0    0    0     0       0          0
 wlan0:     500       5    0    0    0     0          0         0       50       5    0    0    0     0       0          0
`
	if got, want := parseNetDev(dev), (netCounters{rx: 1500, tx: 250}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// TestSampleLive exercises the sampler against the running system.
func TestSampleLive(t *testing.T) {
	s := NewSampler()
	s.Sample()
	snap := s.Sample()
	if len(snap.CPU.Cores) == 0 || snap.Mem.Total == 0 || len(snap.Procs) == 0 {
		t.Errorf("implausible snapshot: %d cores, %d bytes of memory, %d processes",
			len(snap.CPU.Cores), snap.Mem.Total, len(snap.Procs))
	}
}
