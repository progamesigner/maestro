package crew

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Caps keep one field from filling the crew document, which herdr-core holds to 1 MiB, and so blocking
// every later write. Remote ops are checked against them too.
const (
	MaxTitle     = 2 << 10 // a crew's title or goal
	MaxTaskTitle = 300
	MaxNote      = 2 << 10 // a done or reopened task's note
	MaxGlob      = 200
	// A member's agent, model, terminal and machine; its role; its folder.
	MaxMemberWord = 64
	MaxRole       = 100
	MaxCwd        = 4096
	MaxFailure    = 200       // a remote refusal as stored and told
	MaxPost       = 256 << 10 // a post's text, attachment included
	MaxLeases     = 50        // live leases per member
	MaxMembers    = 32
	// MaxBatchOps and MaxBatchBytes bound what one drain of a remote outbox takes.
	MaxBatchOps   = 100
	MaxBatchBytes = 1 << 20
)

// The task caps are variables only so tests can shrink them; nothing else changes them.
var (
	MaxOpenTasks = 200 // open and claimed tasks
	// Once the crew document passes TaskBudget, adding or finishing a task drops the oldest done tasks
	// beyond the last KeepDone.
	TaskBudget = 512 << 10
	KeepDone   = 100
)

// capped refuses s when it is longer than max bytes.
func capped(what, s string, max int) error {
	if len(s) > max {
		return fmt.Errorf("%s is %d bytes; the limit is %d", what, len(s), max)
	}
	return nil
}

// clip shortens s to at most max bytes, cut at a rune boundary and marked with "…".
func clip(s string, max int) string {
	if len(s) <= max {
		return s
	}
	n := max - len("…")
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// isCommitID reports whether s is a full SHA-1 or SHA-256 commit id in lowercase hex.
func isCommitID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	return strings.Trim(s, "0123456789abcdef") == ""
}

// taskRoom refuses a new task once the crew has MaxOpenTasks open or claimed ones.
func (c *Crew) taskRoom() error {
	n := 0
	for _, t := range c.Tasks {
		if t.State != Done {
			n++
		}
	}
	if n >= MaxOpenTasks {
		return fmt.Errorf("the crew has %d open tasks, the most it can; finish some first", n)
	}
	return nil
}

// pruneDone drops the oldest done tasks, other than task keep, once the crew document passes TaskBudget:
// all but the last KeepDone, and more while it is still over. Open and claimed tasks are never dropped.
func (c *Crew) pruneDone(keep int) {
	b, err := json.Marshal(c)
	if err != nil || len(b) <= TaskBudget {
		return
	}
	size, done := len(b), 0
	for _, t := range c.Tasks {
		c.NextTask = max(c.NextTask, t.ID) // a dropped task's number is never given out again
		if t.State == Done && t.ID != keep {
			done++
		}
	}
	c.Tasks = slices.DeleteFunc(c.Tasks, func(t Task) bool {
		if t.State != Done || t.ID == keep || (done <= KeepDone && size <= TaskBudget) {
			return false
		}
		tb, _ := json.Marshal(t)
		size, done = size-len(tb)-1, done-1
		return true
	})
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
