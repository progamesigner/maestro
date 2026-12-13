package hctest

import (
	"encoding/json"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

// Report sets a terminal's full OSC 7501 record and when it changed, and emits a status event.
func (c *Core) Report(address string, st hc.AgentStatus, at time.Time) {
	c.mu.Lock()
	if c.reports == nil {
		c.reports, c.statusMS = map[string]hc.AgentStatus{}, map[string]int64{}
	}
	c.Statuses[address] = st.State
	c.reports[address] = st
	c.statusMS[address] = at.UnixMilli()
	t := c.termLocked(address)
	c.mu.Unlock()
	data, _ := json.Marshal(st)
	c.emit(hc.Event{Type: "status", Terminal: address, Data: data}, t.Labels)
}
