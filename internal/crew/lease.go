package crew

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
)

// Lease reserves the paths matching Glob, relative to the repository root, for one member until Expires.
type Lease struct {
	Glob    string    `json:"glob"`
	Member  string    `json:"member"`
	Expires time.Time `json:"expires"`
}

// Conflict is a path that another member holds.
type Conflict struct {
	Path  string
	Lease Lease
}

// cleanPath trims white space and cleans a path until neither changes it, so a stored lease stays as stored:
// cleaning "a /" once leaves "a ", which trims to "a".
func cleanPath(p string) string {
	for {
		c := strings.TrimPrefix(path.Clean("/"+strings.TrimSpace(p)), "/")
		if c == p {
			return c
		}
		p = c
	}
}

// ValidGlob checks a lease pattern. `**` matches any number of folders; other parts follow path.Match.
// A pattern without wildcards covers that file or everything under that folder.
func ValidGlob(glob string) error {
	if err := capped("the pattern", glob, MaxGlob); err != nil {
		return err
	}
	if Flat(glob) != glob {
		return fmt.Errorf("pattern %q has a control, format or line-break character", glob)
	}
	g := cleanPath(glob)
	if g == "" || g == "." {
		return errors.New("lease an actual path or pattern, for example 'src/ui/**'")
	}
	for _, part := range strings.Split(g, "/") {
		if _, err := path.Match(part, ""); err != nil {
			return fmt.Errorf("pattern %q: %w", glob, err)
		}
	}
	return nil
}

// Match reports whether a lease pattern covers a path relative to the repository root.
// A path that leaves the repository, or an absolute one, is never covered.
func Match(glob, name string) bool {
	if n := path.Clean(strings.TrimSpace(name)); path.IsAbs(n) || n == ".." || strings.HasPrefix(n, "../") {
		return false
	}
	glob, name = cleanPath(glob), cleanPath(name)
	if !strings.ContainsAny(glob, "*?[") {
		return name == glob || strings.HasPrefix(name, glob+"/")
	}
	return matchParts(strings.Split(glob, "/"), strings.Split(name, "/"))
}

func matchParts(glob, name []string) bool {
	for len(glob) > 0 {
		if glob[0] == "**" {
			rest := glob[1:]
			if len(rest) == 0 {
				return true
			}
			for i := range len(name) + 1 {
				if matchParts(rest, name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		if ok, err := path.Match(glob[0], name[0]); err != nil || !ok {
			return false
		}
		glob, name = glob[1:], name[1:]
	}
	return len(name) == 0
}

// Live returns the leases that have not expired and whose holder is still in the crew.
func (c *Crew) Live(now time.Time) []Lease {
	var out []Lease
	for _, l := range c.Leases {
		if now.Before(l.Expires) && (l.Member == You || c.Members[l.Member] != nil) {
			out = append(out, l)
		}
	}
	return out
}

// Check returns the paths that member may not commit because another member holds them.
// Worktree members commit only their own tree, so nothing blocks them; readonly members share the checkout.
func (c *Crew) Check(member string, paths []string, now time.Time) []Conflict {
	if m := c.Members[member]; m != nil && m.Mode == Worktree {
		return nil
	}
	var out []Conflict
	live := c.Live(now)
	for _, p := range paths {
		for _, l := range live {
			if l.Member != member && Match(l.Glob, p) {
				out = append(out, Conflict{Path: p, Lease: l})
				break
			}
		}
	}
	return out
}

// heldByOther reports, as an error, that another member holds a pattern that some path matches along with glob.
func (c *Crew) heldByOther(member, glob string, now time.Time) error {
	for _, o := range c.Live(now) {
		if o.Member == member {
			continue
		}
		if w, ok := Overlap(o.Glob, glob); ok {
			return fmt.Errorf("%[1]s holds %[2]s until %[3]s, which covers %[4]s too; ask: baton cue \"@%[1]s may I take %[2]s?\" or lease a narrower path",
				o.Member, o.Glob, o.Expires.Local().Format("15:04"), w)
		}
	}
	return nil
}

// MayLease reports, as an error, why member may never take a lease: it is not in the crew or does not edit files.
func (c *Crew) MayLease(member string) error {
	m := c.Members[member]
	if member != You && m == nil {
		return fmt.Errorf("%s is not in the ensemble", member)
	}
	if m != nil && m.Mode == Readonly {
		return fmt.Errorf("%s works in readonly mode and does not edit files, so it cannot take a lease", member)
	}
	return nil
}

// canLease reports, as an error, why member may not lease glob now.
func (c *Crew) canLease(member, glob string, now time.Time) error {
	if err := c.MayLease(member); err != nil {
		return err
	}
	return c.heldByOther(member, glob, now)
}

// Lease takes or renews a lease. It fails if another member holds a pattern that overlaps it.
func (s *Store) Lease(ctx context.Context, id, member, glob string, ttl time.Duration) (Lease, error) {
	if err := ValidGlob(glob); err != nil {
		return Lease{}, err
	}
	if ttl <= 0 {
		return Lease{}, errors.New("a lease needs a positive --ttl")
	}
	now := s.now()
	l := Lease{Glob: cleanPath(glob), Member: member, Expires: now.Add(ttl)}
	_, err := update(ctx, s.Core, crewDoc(id), func(c *Crew, exists bool) error {
		if !exists {
			return fmt.Errorf("no ensemble %s on this core", id)
		}
		if err := c.canLease(member, l.Glob, now); err != nil {
			return err
		}
		if err := c.leaseRoom(member, l.Glob, now); err != nil {
			return err
		}
		var keep []Lease
		for _, o := range c.Live(now) {
			if o.Glob != l.Glob {
				keep = append(keep, o)
			}
		}
		c.Leases = append(keep, l)
		return nil
	})
	return l, err
}

// Unlease drops a member's lease on glob, or all of its leases when glob is empty. It returns how many it dropped.
func (s *Store) Unlease(ctx context.Context, id, member, glob string) (int, error) {
	dropped := 0
	glob = cleanPath(glob)
	all := glob == "" || glob == "."
	now := s.now()
	_, err := update(ctx, s.Core, crewDoc(id), func(c *Crew, exists bool) error {
		if !exists {
			return fmt.Errorf("no ensemble %s on this core", id)
		}
		dropped = 0
		var keep []Lease
		for _, l := range c.Live(now) {
			if l.Member == member && (all || l.Glob == glob) {
				dropped++
				continue
			}
			keep = append(keep, l)
		}
		c.Leases = keep
		return nil
	})
	return dropped, err
}

// Kinds of BreakLease target. Auto takes a member name or a leased pattern, whichever target is.
const (
	BreakAuto   = ""
	BreakMember = "member"
	BreakGlob   = "glob"
)

// BreakLease releases leases another member holds: those on the pattern target, or every lease of the member
// named target. Only the lead or You may break a lease. It returns the leases it released.
func (s *Store) BreakLease(ctx context.Context, id, by, target, kind string) ([]Lease, error) {
	var broken []Lease
	now := s.now()
	_, err := update(ctx, s.Core, crewDoc(id), func(c *Crew, exists bool) error {
		if !exists {
			return fmt.Errorf("no ensemble %s on this core", id)
		}
		if by != c.Lead && by != You {
			return fmt.Errorf("only the conductor (%s) or you can break a lease", c.Lead)
		}
		live := c.Live(now)
		glob := cleanPath(target)
		byGlob := kind != BreakMember && slices.ContainsFunc(live, func(l Lease) bool { return l.Glob == glob })
		byName := kind != BreakGlob && (c.Members[target] != nil || target == You)
		if byGlob && byName {
			return fmt.Errorf("%s is both a player and a leased pattern; add --player or --glob", target)
		}
		broken = nil
		var keep []Lease
		for _, l := range live {
			if (byGlob && l.Glob == glob) || (byName && l.Member == target) {
				broken = append(broken, l)
				continue
			}
			keep = append(keep, l)
		}
		if len(broken) == 0 {
			if byName {
				return fmt.Errorf("%s holds no lease", target)
			}
			return fmt.Errorf("no live lease on %s; see baton status", target)
		}
		c.Leases = keep
		return nil
	})
	return broken, err
}
