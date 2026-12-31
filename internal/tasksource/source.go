// Package tasksource reads user-selected task plans without changing the source.
package tasksource

// Config identifies the source on the ensemble's hub. Credentials stay on the hub.
type Config struct {
	Kind    string `json:"kind"`
	Path    string `json:"path"`
	Profile string `json:"profile,omitempty"`
}

// Item references other items by source ID before the ensemble assigns task numbers.
type Item struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Parent       string   `json:"parent,omitempty"`
	Dependencies []string `json:"dependencies,omitempty"`
	Acceptance   []string `json:"acceptance,omitempty"`
}
