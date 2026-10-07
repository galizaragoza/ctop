// Package sysmon samples Linux system resource usage straight from procfs
// and sysfs, without cgo or external dependencies.
//
// A [Sampler] keeps the counters of the previous sample so that rates (CPU
// percentages, network throughput, per-process CPU) can be derived from the
// difference between two consecutive calls to [Sampler.Sample].
package sysmon

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// clockTicks is the kernel's USER_HZ: the unit of the per-process CPU times
// in /proc/<pid>/stat. It is 100 on every mainstream Linux architecture, so
// it is hard-coded rather than queried through cgo's sysconf(_SC_CLK_TCK).
const clockTicks = 100

// Snapshot is a point-in-time view of the whole system.
type Snapshot struct {
	Time   time.Time
	Uptime time.Duration
	Load   [3]float64 // 1, 5 and 15 minute load averages
	CPU    CPU
	Mem    Memory
	Disks  []Disk
	Net    Net
	Procs  []Process
}

// Sampler produces [Snapshot] values. It is not safe for concurrent use;
// callers must serialise calls to Sample.
type Sampler struct {
	root     string // procfs mount point
	pageSize uint64

	cpuModel string
	tempPath string // hwmon file holding the CPU package temperature, if any

	prevTime time.Time
	prevCPU  []cpuTimes
	prevNet  netCounters

	procs map[int]*procEntry
	users map[uint32]string
	gen   uint64 // sample generation, used to evict dead processes
}

// NewSampler returns a Sampler reading from /proc.
func NewSampler() *Sampler {
	s := &Sampler{
		root:     "/proc",
		pageSize: uint64(os.Getpagesize()),
		procs:    make(map[int]*procEntry),
		users:    make(map[uint32]string),
	}
	s.cpuModel = readCPUModel(s.root)
	s.tempPath = findCPUTempSensor("/sys/class/hwmon")
	return s
}

// Sample reads the current system state. Collection is best-effort: a
// section whose source files cannot be read is left at its zero value, so a
// restricted environment degrades the display instead of failing it.
//
// Rates are computed against the previous call and are therefore zero on the
// first one.
func (s *Sampler) Sample() Snapshot {
	now := time.Now()
	var dt float64
	if !s.prevTime.IsZero() {
		dt = now.Sub(s.prevTime).Seconds()
	}
	s.prevTime = now
	s.gen++

	snap := Snapshot{
		Time:  now,
		CPU:   s.sampleCPU(),
		Mem:   sampleMemory(s.root),
		Disks: sampleDisks(s.root),
		Net:   s.sampleNet(dt),
		Procs: s.sampleProcs(dt),
	}
	snap.Uptime, snap.Load = readUptime(s.root), readLoad(s.root)
	return snap
}

func readLoad(root string) (load [3]float64) {
	f := strings.Fields(readString(root + "/loadavg"))
	for i := 0; i < len(load) && i < len(f); i++ {
		load[i], _ = strconv.ParseFloat(f[i], 64)
	}
	return load
}

func readUptime(root string) time.Duration {
	f := strings.Fields(readString(root + "/uptime"))
	if len(f) == 0 {
		return 0
	}
	secs, _ := strconv.ParseFloat(f[0], 64)
	return time.Duration(secs * float64(time.Second))
}

// readString returns the contents of path, or "" if it cannot be read.
func readString(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}
