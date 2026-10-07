package sysmon

import (
	"strconv"
	"strings"
)

// Net describes network throughput summed over all non-loopback interfaces.
type Net struct {
	RxRate, TxRate   float64 // bytes per second
	RxTotal, TxTotal uint64  // bytes since boot
}

type netCounters struct{ rx, tx uint64 }

// parseNetDev sums the byte counters of /proc/net/dev, skipping loopback.
func parseNetDev(data string) netCounters {
	var c netCounters
	for line := range strings.Lines(data) {
		iface, rest, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(iface) == "lo" {
			continue // header line or loopback
		}
		// Columns: 8 receive counters then 8 transmit counters, bytes first.
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		rx, _ := strconv.ParseUint(f[0], 10, 64)
		tx, _ := strconv.ParseUint(f[8], 10, 64)
		c.rx += rx
		c.tx += tx
	}
	return c
}

func (s *Sampler) sampleNet(dt float64) Net {
	cur := parseNetDev(readString(s.root + "/net/dev"))
	n := Net{RxTotal: cur.rx, TxTotal: cur.tx}
	// Counters drop when an interface disappears; report no rate then.
	if dt > 0 && cur.rx >= s.prevNet.rx && cur.tx >= s.prevNet.tx {
		n.RxRate = float64(cur.rx-s.prevNet.rx) / dt
		n.TxRate = float64(cur.tx-s.prevNet.tx) / dt
	}
	s.prevNet = cur
	return n
}
