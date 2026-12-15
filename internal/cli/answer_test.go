package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCueOptionsAndAnswer(t *testing.T) {
	h := newHarness(t)
	id := h.ensemble()
	for _, args := range [][]string{
		{"--option", "x"}, {"--recommend", "1"}, {"--option", "x", "--option", "y", "--recommend", "0"},
		{"--option", "x", "--option", "y", "--recommend", "3"}, {"--option", "x", "--option", "a\nb"},
		{"--option", "x", "--option", strings.Repeat("界", 81)}, {"--option", "x", "--option", "\u202e"},
		{"--option", "a", "--option", "b", "--option", "c", "--option", "d", "--option", "e"},
	} {
		if _, _, code := h.run(append(append([]string{"cue"}, args...), "--", "@you decide")...); code == 0 {
			t.Fatal(args)
		}
	}
	if _, _, code := h.run("cue", "--option", "x", "--option", "y", "--", "@engineer ask @you"); code == 0 {
		t.Fatal("non-leading @you")
	}
	h.ok("cue", "--option", "flag\u202e it", "--option", strings.Repeat("界", 80), "--recommend", "1", "--", "@you ship?")
	h.ok("cue", "@you plain")
	if _, _, code := h.run("answer", "1", "1"); code == 0 {
		t.Fatal("player answered as you")
	}
	delete(h.env, "HC_TERMINAL_ID")
	type post struct {
		Options                    []string
		Recommend, Answers, Choice int
		Text, From, Type           string
	}
	var snap struct {
		Posts    []post
		NeedsYou []post `json:"needs_you"`
	}
	read := func() {
		if err := json.Unmarshal([]byte(h.ok("snapshot", "--json")), &snap); err != nil {
			t.Fatal(err)
		}
	}
	read()
	for _, p := range []post{snap.Posts[0], snap.NeedsYou[0]} {
		if len(p.Options) != 2 || p.Options[0] != "flag it" || p.Recommend != 1 {
			t.Fatalf("%+v", p)
		}
	}
	for _, args := range [][]string{{"2", "1"}, {"1", "0"}, {"1", "3"}, {"9", "1"}} {
		if _, _, code := h.run(append([]string{"answer"}, args...)...); code == 0 {
			t.Fatal(args)
		}
	}
	h.ok("answer", "1", "1", "--ensemble", id, "--", "--ship", "today")
	read()
	p := snap.Posts[2]
	if p.From != "you" || p.Text != "@pm #1 → flag it --ship today" || p.Answers != 1 || p.Choice != 1 || len(snap.NeedsYou) != 0 {
		t.Fatalf("%+v", snap)
	}
	if !strings.Contains(h.ok("help", "cue"), "--recommend") {
		t.Fatal("missing help")
	}
}
