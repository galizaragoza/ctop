package sysmon

import (
	"strconv"
	"strings"
	"syscall"
)

// Memory describes RAM and swap usage, in bytes.
type Memory struct {
	Total     uint64
	Used      uint64 // Total - Available
	Available uint64
	Cached    uint64 // page cache plus buffers
	Free      uint64
	SwapTotal uint64
	SwapUsed  uint64
}

func sampleMemory(root string) Memory {
	var m Memory
	var buffers, swapFree uint64
	for line := range strings.Lines(readString(root + "/meminfo")) {
		key, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		var dst *uint64
		switch key {
		case "MemTotal":
			dst = &m.Total
		case "MemFree":
			dst = &m.Free
		case "MemAvailable":
			dst = &m.Available
		case "Cached":
			dst = &m.Cached
		case "Buffers":
			dst = &buffers
		case "SwapTotal":
			dst = &m.SwapTotal
		case "SwapFree":
			dst = &swapFree
		default:
			continue
		}
		// Values look like "  16303428 kB".
		kb, _ := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(rest), " kB"), 10, 64)
		*dst = kb << 10
	}
	m.Cached += buffers
	m.Used = m.Total - min(m.Available, m.Total)
	m.SwapUsed = m.SwapTotal - min(swapFree, m.SwapTotal)
	return m
}

// Disk describes the usage of one mounted block-device filesystem, in bytes.
type Disk struct {
	Mount  string
	Device string
	Total  uint64
	Used   uint64
	Free   uint64 // space available to unprivileged users
}

// sampleDisks lists mounted filesystems backed by a real block device. Each
// device is reported once, at its first mount point, so btrfs subvolumes and
// bind mounts do not show up as duplicates.
func sampleDisks(root string) []Disk {
	var disks []Disk
	seen := make(map[string]bool)
	for line := range strings.Lines(readString(root + "/self/mounts")) {
		f := strings.Fields(line)
		if len(f) < 2 || !strings.HasPrefix(f[0], "/dev/") || strings.HasPrefix(f[0], "/dev/loop") || seen[f[0]] {
			continue
		}
		mount := strings.ReplaceAll(f[1], `\040`, " ") // mounts escapes spaces
		var st syscall.Statfs_t
		if err := syscall.Statfs(mount, &st); err != nil || st.Blocks == 0 {
			continue
		}
		seen[f[0]] = true
		bsize := uint64(st.Bsize)
		disks = append(disks, Disk{
			Mount:  mount,
			Device: f[0],
			Total:  st.Blocks * bsize,
			Used:   (st.Blocks - st.Bfree) * bsize,
			Free:   st.Bavail * bsize,
		})
	}
	return disks
}
