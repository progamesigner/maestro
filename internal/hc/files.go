package hc

import (
	"context"
	"encoding/base64"
)

// Files writes files here or on another machine.
type Files interface {
	// WriteFile replaces path whole, making missing folders; a relative path starts at that machine's home.
	WriteFile(ctx context.Context, on, path string, data []byte) error
}

func (c *Client) WriteFile(_ context.Context, on, path string, data []byte) error {
	p := map[string]any{"path": path, "data": base64.StdEncoding.EncodeToString(data)}
	if on != "" {
		p["on"] = on
	}
	return c.Call("file.write", p, nil)
}
