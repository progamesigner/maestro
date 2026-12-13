package hctest

import "github.com/progamesigner/maestro/internal/hc"

// Mute stops or resumes events, so a test can make changes a subscriber never hears about.
func (c *Core) Mute(on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.muted = on
}

// Miss tells every subscriber it fell behind, as the real core does after an overflow.
func (c *Core) Miss() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.subs {
		select {
		case s.ch <- hc.Event{Type: "missed"}:
		default:
		}
	}
}

// Subscribers counts the live subscriptions, so a test can wait until a watcher is listening.
func (c *Core) Subscribers() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.subs)
}
