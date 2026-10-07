package sysmon

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// CPU describes processor utilisation.
type CPU struct {
	Model string
	Total float64   // utilisation across all cores, 0-100
	Cores []float64 // per-core utilisation, 0-100
	Temp  float64   // package temperature in °C, 0 if unavailable
}

// cpuTimes holds cumulative jiffies for one "cpu" line of /proc/stat.
type cpuTimes struct{ busy, total uint64 }

// percentSince returns the utilisation between prev and t.
func (t cpuTimes) percentSince(prev cpuTimes) float64 {
	if t.total <= prev.total || t.busy < prev.busy {
		return 0
	}
	return 100 * float64(t.busy-prev.busy) / float64(t.total-prev.total)
}

// parseCPUTimes parses the leading "cpu" lines of /proc/stat. Element 0 is
// the aggregate line, followed by one element per core.
func parseCPUTimes(stat string) []cpuTimes {
	var out []cpuTimes
	for line := range strings.Lines(stat) {
		if !strings.HasPrefix(line, "cpu") {
			break // the cpu lines come first
		}
		var t cpuTimes
		i := -1 // index of the value column; the first field is the label
		for field := range strings.FieldsSeq(line) {
			if i++; i == 0 {
				continue
			}
			// Columns: user nice system idle iowait irq softirq steal.
			// The trailing guest columns are already counted in user/nice.
			if i > 8 {
				break
			}
			n, _ := strconv.ParseUint(field, 10, 64)
			t.total += n
			if i != 4 && i != 5 { // neither idle nor iowait
				t.busy += n
			}
		}
		out = append(out, t)
	}
	return out
}

func (s *Sampler) sampleCPU() CPU {
	cpu := CPU{Model: s.cpuModel}
	cur := parseCPUTimes(readString(s.root + "/stat"))
	if len(cur) == 0 {
		return cpu
	}
	cpu.Cores = make([]float64, len(cur)-1)
	if len(s.prevCPU) == len(cur) { // also false after CPU hotplug
		cpu.Total = cur[0].percentSince(s.prevCPU[0])
		for i := range cpu.Cores {
			cpu.Cores[i] = cur[i+1].percentSince(s.prevCPU[i+1])
		}
	}
	s.prevCPU = cur

	if s.tempPath != "" {
		milli, _ := strconv.ParseFloat(strings.TrimSpace(readString(s.tempPath)), 64)
		cpu.Temp = milli / 1000
	}
	return cpu
}

func readCPUModel(root string) string {
	for line := range strings.Lines(readString(root + "/cpuinfo")) {
		if name, ok := strings.CutPrefix(line, "model name"); ok {
			return strings.TrimSpace(strings.TrimLeft(name, " \t:"))
		}
	}
	return ""
}

// findCPUTempSensor returns the hwmon input file of the CPU package
// temperature, or "" if no known CPU sensor driver is loaded.
func findCPUTempSensor(hwmon string) string {
	names, _ := filepath.Glob(hwmon + "/hwmon*/name")
	for _, name := range names {
		switch strings.TrimSpace(readString(name)) {
		case "coretemp", "k10temp", "zenpower", "cpu_thermal":
			input := filepath.Join(filepath.Dir(name), "temp1_input")
			if _, err := os.Stat(input); err == nil {
				return input
			}
		}
	}
	return ""
}
