package ensemble

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Caps keep one field from filling the ensemble document, which herdr-core holds to 1 MiB, and so blocking
// every later write. Remote ops are checked against them too.
const (
	MaxTitle     = 2 << 10 // an ensemble's title or goal
	MaxTaskTitle = 300
	MaxNote      = 2 << 10 // a done or reopened task's note
	MaxGlob      = 200
	// A player's agent, model, terminal and machine; its role; its folder.
	MaxPlayerWord = 64
	MaxRole       = 100
	MaxCwd        = 4096
	MaxPost       = 256 << 10 // a post's text, attachment included
	MaxLeases     = 50        // live leases per player
	MaxPlayers    = 32
)

// The task caps are variables only so tests can shrink them; nothing else changes them.
var (
	MaxOpenTasks = 200 // open and claimed tasks
	// Once the ensemble document passes TaskBudget, adding or finishing a task drops the oldest done tasks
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

// taskRoom refuses a new task once the ensemble has MaxOpenTasks open or claimed ones.
func (c *Ensemble) taskRoom() error {
	n := 0
	for _, t := range c.Tasks {
		if t.State != Done {
			n++
		}
	}
	if n >= MaxOpenTasks {
		return fmt.Errorf("the ensemble has %d open tasks, the most it can; finish some first", n)
	}
	return nil
}

// pruneDone drops unreferenced done tasks except keep and returns the remaining size in bytes.
func (c *Ensemble) pruneDone(keep int) int {
	b, err := json.Marshal(c)
	if err != nil || len(b) <= TaskBudget {
		return len(b)
	}
	size, done := len(b), 0
	refs := map[int]int{}
	for _, t := range c.Tasks {
		refs[t.Parent]++
		for _, dep := range t.Dependencies {
			refs[dep]++
		}
		c.NextTask = max(c.NextTask, t.ID) // a dropped task's number is never given out again
		if t.State == Done && t.ID != keep {
			done++
		}
	}
	// Removing a done leaf can free its prerequisites on the next pass.
	for {
		before := done
		c.Tasks = slices.DeleteFunc(c.Tasks, func(t Task) bool {
			// Keyed cards retain their ID and evidence across repeated imports.
			if t.Key != "" || t.State != Done || t.ID == keep || refs[t.ID] > 0 || (done <= KeepDone && size <= TaskBudget) {
				return false
			}
			refs[t.Parent]--
			for _, dep := range t.Dependencies {
				refs[dep]--
			}
			tb, _ := json.Marshal(t)
			size, done = size-len(tb)-1, done-1
			return true
		})
		if size <= TaskBudget || done == before {
			return size
		}
	}
}

// leaseRoom refuses a new lease pattern once player holds MaxLeases live ones; renewing one is fine.
func (c *Ensemble) leaseRoom(player, glob string, now time.Time) error {
	n := 0
	for _, l := range c.Live(now) {
		if l.Player == player {
			if l.Glob == glob {
				return nil
			}
			n++
		}
	}
	if n >= MaxLeases {
		return fmt.Errorf("%s holds %d leases, the most a player can; drop some with baton unlease", player, n)
	}
	return nil
}
