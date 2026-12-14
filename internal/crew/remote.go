package crew

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/progamesigner/maestro/internal/hc"
)

func mirrorDoc(id string) string { return "maestro-" + id + "-mirror" }

// MachineOf returns the machine part of a terminal address (vps for vps/t7), or "" for a local terminal.
func MachineOf(terminal string) string {
	m, _, ok := strings.Cut(terminal, "/")
	if !ok {
		return ""
	}
	return m
}

// RemoteMembers returns the members whose terminal is on another machine, in name order.
func (s *Store) RemoteMembers(c *Crew) []*Member {
	var out []*Member
	for _, n := range c.MemberNames() {
		if m := c.Members[n]; MachineOf(m.Terminal) != "" {
			out = append(out, m)
		}
	}
	return out
}

// mirrorRecord is maestro-<id>-mirror on the hub: what was copied to each machine.
type mirrorRecord struct {
	Machines map[string]*mirrored `json:"machines"`
}

type mirrored struct {
	Docs   map[string]copied `json:"docs"`
	Sealed int               `json:"sealed,omitempty"` // log segments up to this one are full and copied
	Atts   []string          `json:"atts,omitempty"`   // attachment keys copied
	Index  bool              `json:"index,omitempty"`  // the crew is in the machine's maestro-index
}

// copied pairs the hub version that was copied with the version the copy has on the machine.
type copied struct {
	Hub    uint64 `json:"hub"`
	Remote uint64 `json:"remote"`
	Sent   string `json:"sent,omitempty"` // for the cursor document, the cursors copied, so a claim alone copies nothing
}

func (s *Store) remote(machine string) (hc.Core, error) {
	m, ok := s.Core.(hc.Machines)
	if !ok {
		return nil, errors.New("this core cannot reach other machines")
	}
	return m.On(machine), nil
}

// Mirror copies the crew document, its log, the long posts and the delivery cursors to machine under the same
// names, so baton there reads the crew from its own core. Only documents that changed since the last copy are
// sent. It returns how many documents it wrote.
func (s *Store) Mirror(ctx context.Context, c *Crew, machine string) (int, error) {
	// The lock saves this Store's own copies from planning against each other. A copy that another Store or
	// process made meanwhile shows as a stale version, and a fresh plan reads the hub again. The last try
	// overwrites, for a copy deleted on the machine. A copy racing that last try can leave an older copy
	// recorded as what it is; the next Mirror, at the latest after one outbox wait, copies again.
	s.mirrorMu.Lock()
	defer s.mirrorMu.Unlock()
	for try := 1; ; try++ {
		n, err := s.mirror(ctx, c, machine, try == 3)
		if !errors.Is(err, errStaleCopy) {
			return n, err
		}
	}
}

// errStaleCopy says a copy changed on the machine since this core recorded it.
var errStaleCopy = errors.New("the copy changed since it was recorded")

func (s *Store) mirror(ctx context.Context, c *Crew, machine string, force bool) (int, error) {
	rc, err := s.remote(machine)
	if err != nil {
		return 0, err
	}
	rec, _, err := get[mirrorRecord](ctx, s.Core, mirrorDoc(c.ID))
	if err != nil {
		return 0, err
	}
	was := rec.Machines[machine]
	if was == nil {
		was = &mirrored{}
	}
	now := mirrored{Docs: map[string]copied{}, Sealed: was.Sealed, Atts: slices.Clone(was.Atts), Index: was.Index}
	for k, v := range was.Docs {
		now.Docs[k] = v
	}
	wrote := 0
	put := func(name string, d hc.Doc) error {
		prev := now.Docs[name]
		if prev.Hub == d.Version && prev.Remote > 0 {
			return nil
		}
		known := prev.Remote
		if force {
			known = 0
		}
		v, err := setCopy(ctx, rc, name, d.Value, known)
		if err != nil {
			return fmt.Errorf("mirror %s to %s: %w", name, machine, err)
		}
		now.Docs[name] = copied{Hub: d.Version, Remote: v}
		wrote++
		return nil
	}

	// Bodies first, then the log, then the crew document, so a reader there never sees a post without its body.
	crewD, err := s.Core.DocGet(ctx, crewDoc(c.ID))
	if err != nil {
		return 0, err
	}
	if !crewD.Exists() {
		return 0, fmt.Errorf("no crew %s on this core", c.ID)
	}
	var segs []hc.Doc
	for n := now.Sealed + 1; ; n++ {
		d, err := s.Core.DocGet(ctx, segmentDoc(c.ID, n))
		if err != nil {
			return 0, err
		}
		if !d.Exists() {
			break
		}
		segs = append(segs, d)
	}
	parsed := make([]segment, len(segs))
	for i, d := range segs {
		g := &parsed[i]
		if err := json.Unmarshal(d.Value, g); err != nil {
			return 0, err
		}
		for _, p := range g.Posts {
			if p.Att == "" || slices.Contains(now.Atts, p.Att) {
				continue
			}
			a, err := s.Core.DocGet(ctx, attachmentDoc(c.ID, p.Att))
			if err != nil {
				return 0, err
			}
			if a.Exists() {
				if _, err := setCopy(ctx, rc, attachmentDoc(c.ID, p.Att), a.Value, 0); err != nil {
					return 0, fmt.Errorf("mirror the body of #%d to %s: %w", p.Seq, machine, err)
				}
				wrote++
			}
			now.Atts = append(now.Atts, p.Att)
		}
	}
	for i, d := range segs {
		n := was.Sealed + 1 + i
		if err := put(segmentDoc(c.ID, n), d); err != nil {
			return wrote, err
		}
		// A full segment never changes again. A later segment alone does not prove that the copy read here
		// was full: the last post may have landed between the two reads.
		if g := parsed[i]; i < len(segs)-1 && g.full() && now.Sealed == n-1 {
			now.Sealed = n
			delete(now.Docs, segmentDoc(c.ID, n))
			now.Atts = slices.DeleteFunc(now.Atts, func(key string) bool {
				return slices.ContainsFunc(g.Posts, func(p Post) bool { return p.Att == key })
			})
		}
	}
	if err := put(crewDoc(c.ID), crewD); err != nil {
		return wrote, err
	}
	cur, err := s.Core.DocGet(ctx, cursorDoc(c.ID))
	if err != nil {
		return wrote, err
	}
	if cur.Exists() {
		// Remote readers use only At, while a claim changes the document twice more each delivery.
		var cs cursorState
		if err := json.Unmarshal(cur.Value, &cs); err != nil {
			return wrote, err
		}
		at, err := json.Marshal(cursorState{At: cs.At})
		if err != nil {
			return wrote, err
		}
		name := cursorDoc(c.ID)
		if prev := now.Docs[name]; prev.Remote > 0 && prev.Sent == string(at) {
			prev.Hub = cur.Version // recorded with the next write, if any
			now.Docs[name] = prev
		} else {
			if err := put(name, hc.Doc{Value: at, Version: cur.Version}); err != nil {
				return wrote, err
			}
			d := now.Docs[name]
			d.Sent = string(at)
			now.Docs[name] = d
		}
	}
	if !now.Index || was.Docs[crewDoc(c.ID)].Hub != crewD.Version {
		var hub Crew
		if err := json.Unmarshal(crewD.Value, &hub); err != nil {
			return wrote, err
		}
		if _, err := update(ctx, rc, indexDoc, func(ix *index, _ bool) error {
			e := IndexEntry{Title: hub.Title, Created: hub.Created, Closed: hub.Closed}
			if ix.Crews == nil {
				ix.Crews = map[string]IndexEntry{}
			}
			if old, ok := ix.Crews[hub.ID]; ok && old == e {
				return errStop
			}
			ix.Crews[hub.ID] = e
			return nil
		}); err != nil && err != errStop {
			return wrote, fmt.Errorf("list the crew on %s: %w", machine, err)
		}
		now.Index = true
	}
	if wrote == 0 && now.Index == was.Index {
		return 0, nil
	}
	_, err = update(ctx, s.Core, mirrorDoc(c.ID), func(r *mirrorRecord, _ bool) error {
		if r.Machines == nil {
			r.Machines = map[string]*mirrored{}
		}
		// Another process may have recorded a newer copy of a document since this one read the record.
		if old := r.Machines[machine]; old != nil {
			for k, v := range old.Docs {
				if v.Remote > now.Docs[k].Remote {
					now.Docs[k] = v
				}
			}
		}
		r.Machines[machine] = &now
		return nil
	})
	return wrote, err
}

// setCopy writes a copy on the other machine over the version the hub recorded. With none recorded (a first
// copy, or a lost record) it reads the machine's version once; a recorded one that moved means another
// process copied meanwhile, which errStaleCopy reports so the caller can plan again.
func setCopy(ctx context.Context, rc hc.Core, name string, value json.RawMessage, version uint64) (uint64, error) {
	v, err := rc.DocSet(ctx, name, value, version)
	if !errors.Is(err, hc.ErrConflict) {
		return v, err
	}
	if version != 0 {
		return 0, errStaleCopy
	}
	d, err := rc.DocGet(ctx, name)
	if err != nil {
		return 0, err
	}
	return rc.DocSet(ctx, name, value, d.Version)
}
