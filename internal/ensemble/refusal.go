package ensemble

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Refusal is the notice to one holder that its leases on Globs stopped a change.
type Refusal struct {
	Globs []string
	Text  string
}

// RefusalNotices writes, for each holder in the order it first appears, the post that says which of its
// leases stopped the sender from doing verb to which paths.
func RefusalNotices(verb string, cs []Conflict) []Refusal {
	var holders []string
	paths, globs := map[string][]string{}, map[string][]string{}
	for _, cf := range cs {
		h := cf.Lease.Player
		if paths[h] == nil {
			holders = append(holders, h)
		}
		if !slices.Contains(paths[h], cf.Path) {
			paths[h] = append(paths[h], cf.Path)
		}
		if !slices.Contains(globs[h], cf.Lease.Glob) {
			globs[h] = append(globs[h], cf.Lease.Glob)
		}
	}
	var out []Refusal
	for _, h := range holders {
		ps, gs := paths[h], globs[h]
		named := strings.Join(ps[:min(len(ps), 3)], ", ")
		if len(ps) > 3 {
			named += fmt.Sprintf(" and %d more", len(ps)-3)
		}
		it, holds := "them", "holds"
		if len(ps) == 1 {
			it = "it"
		}
		lease, unlease := "lease", "baton unlease "+gs[0]
		if len(gs) > 1 {
			lease, holds, unlease = "leases", "hold", "baton unlease"
		}
		out = append(out, Refusal{Globs: gs, Text: fmt.Sprintf("@%s I could not %s %s: your %s on %s %s %s. Run %s once you are done with %s.",
			h, verb, named, lease, strings.Join(gs, ", "), holds, it, unlease, it)})
	}
	return out
}

// Told reports whether from posted text as a notice at or after since.
func Told(posts []Post, from, text string, since time.Time) bool {
	return slices.ContainsFunc(posts, func(p Post) bool {
		return p.Notice && p.From == from && p.Text == text && !p.At.Before(since)
	})
}

// refusedNeeds lists, newest first, each player whose change a lease that is still held stopped,
// except you, who saw it, and the players in skip, which already carry a need under the same key.
func refusedNeeds(posts []Post, live []Lease, skip map[string]bool) []Need {
	var out []Need
	seen := map[string]bool{}
	for i := len(posts) - 1; i >= 0; i-- {
		p := posts[i]
		if len(p.Refused) == 0 || len(p.To) == 0 || p.From == You || skip[p.From] || seen[p.From] {
			continue
		}
		var held []string
		for _, l := range live {
			if l.Player == p.To[0] && slices.Contains(p.Refused, l.Glob) && !slices.Contains(held, l.Glob) {
				held = append(held, l.Glob)
			}
		}
		if len(held) == 0 {
			continue
		}
		seen[p.From] = true
		out = append(out, Need{Key: "lease:" + p.From, Type: NeedError, Player: p.From, SinceMS: p.At.UnixMilli(),
			Msg: fmt.Sprintf("blocked by %s's lease on %s", p.To[0], strings.Join(held, ", "))})
	}
	return out
}
