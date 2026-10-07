package sysmon

import (
	"os"
	"os/user"
	"strconv"
	"strings"
	"syscall"
)

// Process describes one userspace process.
type Process struct {
	PID     int
	User    string
	Name    string // kernel comm, at most 15 bytes
	Cmd     string // full command line, or Name if unavailable
	State   byte   // R, S, D, Z, ... as in ps(1)
	Threads int
	CPU     float64 // percent of one core since the previous sample
	RSS     uint64  // resident memory in bytes
}

// procEntry caches per-process data between samples: the CPU counter needed
// for rate computation, and the fields that never change during a process's
// lifetime and are comparatively expensive to read.
type procEntry struct {
	start uint64 // start time in jiffies; detects PID reuse
	ticks uint64 // utime+stime at the previous sample
	user  string
	cmd   string
	gen   uint64
}

// procStat is the subset of /proc/<pid>/stat that the sampler uses.
type procStat struct {
	name     string
	state    byte
	ppid     int
	ticks    uint64 // utime + stime
	threads  int
	start    uint64
	rssPages uint64
}

// parseProcStat parses the contents of /proc/<pid>/stat.
func parseProcStat(data string) (procStat, bool) {
	// The comm field is parenthesised and may itself contain spaces and
	// parentheses, so it is delimited by the first '(' and the last ')'.
	open, end := strings.IndexByte(data, '('), strings.LastIndexByte(data, ')')
	if open < 0 || end < open {
		return procStat{}, false
	}
	// f[0] is field 3 (state) of proc(5); field N lives at f[N-3].
	f := strings.Fields(data[end+1:])
	if len(f) < 22 {
		return procStat{}, false
	}
	utime, _ := strconv.ParseUint(f[11], 10, 64)
	stime, _ := strconv.ParseUint(f[12], 10, 64)
	st := procStat{name: data[open+1 : end], state: f[0][0], ticks: utime + stime}
	st.ppid, _ = strconv.Atoi(f[1])
	st.threads, _ = strconv.Atoi(f[17])
	st.start, _ = strconv.ParseUint(f[19], 10, 64)
	st.rssPages, _ = strconv.ParseUint(f[21], 10, 64)
	return st, true
}

func (s *Sampler) sampleProcs(dt float64) []Process {
	dir, err := os.Open(s.root)
	if err != nil {
		return nil
	}
	names, _ := dir.Readdirnames(-1)
	dir.Close()

	procs := make([]Process, 0, len(s.procs))
	for _, name := range names {
		pid, err := strconv.Atoi(name)
		if err != nil {
			continue // not a process directory
		}
		base := s.root + "/" + name
		st, ok := parseProcStat(readString(base + "/stat"))
		if !ok || pid == 2 || st.ppid == 2 {
			continue // vanished mid-scan, or a kernel thread
		}

		e := s.procs[pid]
		var cpu float64
		if e == nil || e.start != st.start {
			e = &procEntry{start: st.start, user: s.owner(base), cmd: readCmdline(base, st.name)}
			s.procs[pid] = e
		} else if dt > 0 && st.ticks >= e.ticks {
			cpu = 100 * float64(st.ticks-e.ticks) / clockTicks / dt
		}
		e.ticks, e.gen = st.ticks, s.gen

		procs = append(procs, Process{
			PID:     pid,
			User:    e.user,
			Name:    st.name,
			Cmd:     e.cmd,
			State:   st.state,
			Threads: st.threads,
			CPU:     cpu,
			RSS:     st.rssPages * s.pageSize,
		})
	}

	for pid, e := range s.procs {
		if e.gen != s.gen {
			delete(s.procs, pid)
		}
	}
	return procs
}

// owner returns the user name owning the process directory dir.
func (s *Sampler) owner(dir string) string {
	info, err := os.Stat(dir)
	if err != nil {
		return ""
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	name, ok := s.users[st.Uid]
	if !ok {
		name = strconv.FormatUint(uint64(st.Uid), 10)
		if u, err := user.LookupId(name); err == nil {
			name = u.Username
		}
		s.users[st.Uid] = name
	}
	return name
}

// readCmdline returns the space-joined argv of the process in dir, falling
// back to name when it is empty or unreadable. Control characters, which
// would corrupt a terminal display, are replaced by spaces.
func readCmdline(dir, name string) string {
	raw := strings.TrimRight(readString(dir+"/cmdline"), "\x00")
	if raw == "" {
		return name
	}
	return strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, raw)
}
