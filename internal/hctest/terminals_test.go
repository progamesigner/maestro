package hctest

import "testing"

func TestGetReturnsACopyOfTheLabels(t *testing.T) {
	c := New()
	c.AddTerminal("t1", map[string]string{"k": "a"})
	before, _ := c.Get(t.Context(), "t1")
	c.Label(t.Context(), "t1", map[string]string{"k": "b"})
	before.Labels["mine"] = "x"
	after, _ := c.Get(t.Context(), "t1")
	if before.Labels["k"] != "a" || after.Labels["k"] != "b" || after.Labels["mine"] != "" {
		t.Fatalf("before %v, after %v", before.Labels, after.Labels)
	}
}
