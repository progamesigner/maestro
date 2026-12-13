package crew

import (
	"encoding/json"
	"fmt"
	"time"
)

// Caps keep one field from filling the crew document, which herdr-core holds to 1 MiB, and so blocking
// every later write. Remote ops are checked against them too.
const (
	MaxTitle     = 2 << 10 // a crew's title or goal
	MaxTaskTitle = 300
	MaxNote      = 2 << 10 // a done task's note
	MaxGlob      = 200
	MaxLeases    = 50 // live leases per member
	MaxMembers   = 32
	// MaxBatchOps and MaxBatchBytes bound what one drain of a remote outbox takes.
	MaxBatchOps   = 100
	MaxBatchBytes = 1 << 20
)

// capped refuses s when it is longer than max bytes.
func capped(what, s string, max int) error {
	if len(s) > max {
		return fmt.Errorf("%s is %d bytes; the limit is %d", what, len(s), max)
	}
	return nil
}

// leaseRoom refuses a new lease pattern once member holds MaxLeases live ones; renewing one is fine.
func (c *Crew) leaseRoom(member, glob string, now time.Time) error {
	n := 0
	for _, l := range c.Live(now) {
		if l.Member == member {
			if l.Glob == glob {
				return nil
			}
			n++
		}
	}
	if n >= MaxLeases {
		return fmt.Errorf("%s holds %d leases, the most a member can; drop some with baton unlease", member, n)
	}
	return nil
}

// batch takes the first ops that fit one drain: at most MaxBatchOps, and at most MaxBatchBytes as JSON.
func batch(ops []Op) []Op {
	size := 2 // the brackets
	for i, op := range ops {
		b, _ := json.Marshal(op)
		size += len(b) + 1
		if i == MaxBatchOps || (i > 0 && size > MaxBatchBytes) {
			return ops[:i]
		}
	}
	return ops
}
