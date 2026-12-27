package runner

import (
	"sort"

	"agent-farm/internal/node/harness"
)

const (
	tailLines       = 300 // last lines kept for Finish
	keepFirstLines  = 3   // the first interesting lines (the init event with the model)
	keepRecentLines = 100 // the last interesting lines (results, errors, agent messages)
	keepLimitLines  = 30  // the last lines with usage-limit data
)

// collector keeps the raw lines Finish needs: the last tailLines lines, plus
// the first and the most recent "interesting" lines (harness.Interesting) even
// when they scrolled out of the tail. Lines come back in order, each once.
type collector struct {
	n      int
	tail   []numbered
	first  []numbered
	recent []numbered
	// limit holds the lines with usage-limit data: the last few events and the
	// newest report, which Finish does not need but the limits reader does.
	limit []numbered
}

type numbered struct {
	n int
	b []byte
}

func newCollector() *collector { return &collector{} }

// Add records one raw line (a copy is kept).
func (c *collector) Add(raw []byte) {
	c.n++
	l := numbered{c.n, append([]byte(nil), raw...)}
	c.tail = append(c.tail, l)
	if len(c.tail) > tailLines {
		c.tail = c.tail[len(c.tail)-tailLines:]
	}
	if harness.IsLimitLine(raw) {
		c.limit = append(c.limit, l)
		if len(c.limit) > keepLimitLines {
			c.limit = c.limit[len(c.limit)-keepLimitLines:]
		}
	}
	if harness.Interesting(raw) {
		if len(c.first) < keepFirstLines {
			c.first = append(c.first, l)
		} else {
			c.recent = append(c.recent, l)
			if len(c.recent) > keepRecentLines {
				c.recent = c.recent[len(c.recent)-keepRecentLines:]
			}
		}
	}
}

// Lines returns the kept lines in the order they were read, without repeats.
func (c *collector) Lines() [][]byte {
	all := make([]numbered, 0, len(c.first)+len(c.recent)+len(c.tail))
	all = append(all, c.first...)
	all = append(all, c.recent...)
	all = append(all, c.tail...)
	sort.SliceStable(all, func(i, j int) bool { return all[i].n < all[j].n })
	out := make([][]byte, 0, len(all))
	last := 0
	for _, l := range all {
		if l.n != last {
			out = append(out, l.b)
			last = l.n
		}
	}
	return out
}

// LimitLines returns the kept lines with usage-limit data, oldest first.
func (c *collector) LimitLines() [][]byte {
	out := make([][]byte, 0, len(c.limit))
	for _, l := range c.limit {
		out = append(out, l.b)
	}
	return out
}
