package crew

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// RefusalNotices writes, for each holder in the order it first appears, the post that says which of its
// leases stopped the sender from doing verb to which paths.
func RefusalNotices(verb string, cs []Conflict) []string {
	var holders []string
	paths, globs := map[string][]string{}, map[string][]string{}
	for _, cf := range cs {
		h := cf.Lease.Member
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
	var out []string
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
		out = append(out, fmt.Sprintf("@%s I could not %s %s: your %s on %s %s %s. Run %s once you are done with %s.",
			h, verb, named, lease, strings.Join(gs, ", "), holds, it, unlease, it))
	}
	return out
}

// Told reports whether from posted text as a notice at or after since.
func Told(posts []Post, from, text string, since time.Time) bool {
	return slices.ContainsFunc(posts, func(p Post) bool {
		return p.Notice && p.From == from && p.Text == text && !p.At.Before(since)
	})
}
