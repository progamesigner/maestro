package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/progamesigner/maestro/internal/crew"
)

func init() { commands["snapshot"] = (*runner).snapshot }

func (r *runner) snapshot(args []string) error {
	fs, id := r.flags("snapshot")
	asJSON := fs.Bool("json", false, "print the panel's JSON (docs/panel.md)")
	posts := fs.Int("posts", crew.DefaultSnapshotPosts, "how many recent posts to include")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	snap, err := r.st.Snapshot(r.ctx, r.core, crew.SnapshotOptions{
		Crew: *id, Terminal: r.Getenv("HC_TERMINAL_ID"), Member: r.Getenv("MAESTRO_MEMBER"), Posts: *posts,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(r.Stdout).Encode(snap)
	}
	if snap.Crew == nil {
		fmt.Fprintln(r.Stdout, "No crew is open; start one with baton init.")
		return nil
	}
	fmt.Fprintf(r.Stdout, "%s (crew %s), led by %s\n", snap.Crew.Title, snap.Crew.ID, snap.Crew.Lead)
	r.printNeeds(snap.NeedsYou)
	var st []string
	for _, m := range snap.Members {
		st = append(st, m.Name+" "+orDash(m.Status))
	}
	fmt.Fprintf(r.Stdout, "Members: %s\n", strings.Join(st, ", "))
	open := 0
	for _, t := range snap.Tasks {
		if t.State != crew.Done {
			open++
		}
	}
	fmt.Fprintf(r.Stdout, "Tasks: %d not done of %d. Posts: %d. Leases: %d.\n", open, len(snap.Tasks), snap.LastSeq, len(snap.Leases))
	return nil
}

func (r *runner) printNeeds(needs []crew.Need) {
	if len(needs) == 0 {
		fmt.Fprintln(r.Stdout, "Nothing needs you.")
		return
	}
	fmt.Fprintf(r.Stdout, "Needs you (%d):\n", len(needs))
	for _, n := range needs {
		fmt.Fprintln(r.Stdout, "  "+needLine(n))
	}
}

func needLine(n crew.Need) string {
	switch n.Type {
	case crew.NeedBlocked:
		return strings.TrimSpace(fmt.Sprintf("! %s is waiting for you: %s %s", n.Member, n.Kind, n.Msg))
	case crew.NeedPost:
		return fmt.Sprintf("@ #%d from %s: %s", n.Seq, n.From, n.Text)
	case crew.NeedIdle:
		return fmt.Sprintf("○ %s has been idle since %s", n.Member, n.Since.Local().Format("15:04"))
	}
	return fmt.Sprintf("✕ %s: %s", n.Member, n.Msg)
}
