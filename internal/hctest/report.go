package hctest

import (
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

// Report sets a terminal's full OSC 7501 record and when its state changed, and emits a status event.
func (c *Core) Report(address string, st hc.AgentStatus, at time.Time) {
	c.mu.Lock()
	if c.reports == nil {
		c.reports, c.statusMS = map[string]hc.AgentStatus{}, map[string]int64{}
	}
	if _, ok := c.statusMS[address]; !ok || c.Statuses[address] != st.State {
		c.statusMS[address] = at.UnixMilli()
	}
	c.Statuses[address] = st.State
	c.reports[address] = st
	c.emitStatusLocked(address)
	c.mu.Unlock()
}
