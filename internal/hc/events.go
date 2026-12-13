package hc

import (
	"context"
	"encoding/json"
	"fmt"
)

// Subscriber opens a dedicated `hc connect` per subscription, because a subscribed connection carries only notifications.
type Subscriber struct {
	Bin string
}

// Subscribe starts the stream. The first event is a synthetic "subscribed" one, so callers know the stream is live.
func (s Subscriber) Subscribe(ctx context.Context, w Watch) (<-chan Event, error) {
	bin := s.Bin
	if bin == "" {
		bin = "hc"
	}
	ctx, cancel := context.WithCancel(ctx)
	c, err := Dial(ctx, bin, "")
	if err != nil {
		cancel()
		return nil, err
	}
	var res struct {
		Seq uint64 `json:"seq"`
	}
	if err := c.Call("events.subscribe", w, &res); err != nil {
		cancel()
		c.Close()
		return nil, fmt.Errorf("subscribe: %w", err)
	}
	ch := make(chan Event, 64)
	go func() {
		defer cancel()
		defer close(ch)
		defer c.Close()
		ch <- Event{Type: "subscribed", Seq: res.Seq}
		for {
			line, err := c.r.ReadBytes('\n')
			if err != nil {
				return
			}
			var n struct {
				Method string `json:"method"`
				Params Event  `json:"params"`
			}
			if json.Unmarshal(line, &n) != nil {
				continue
			}
			switch n.Method {
			case "event":
			case "missed":
				n.Params = Event{Type: "missed"} // the subscriber fell behind: re-read everything
			default:
				continue // heartbeats
			}
			select {
			case ch <- n.Params:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch, nil
}
