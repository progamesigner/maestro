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
		Crew: *id, Terminal: r.terminalID(), Member: r.Getenv("MAESTRO_MEMBER"), Posts: *posts,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(r.Stdout).Encode(snap)
	}
	if snap.Crew == nil {
		fmt.Fprintln(r.Stdout, `No crew is open; start one with: baton init --shape trio --title "T" --goal "G"`)
		return nil
	}
	fmt.Fprintf(r.Stdout, "%s (crew %s), led by %s\n", crew.Flat(snap.Crew.Title), crew.Flat(snap.Crew.ID), crew.Flat(snap.Crew.Lead))
	if len(snap.NeedsYou) == 0 {
		fmt.Fprintln(r.Stdout, "Nothing needs you.")
	} else {
		fmt.Fprintf(r.Stdout, "Needs you (%d):\n", len(snap.NeedsYou))
		for _, n := range snap.NeedsYou {
			fmt.Fprintln(r.Stdout, "  "+crew.Flat(needLine(n)))
		}
	}
	var st []string
	for _, m := range snap.Members {
		st = append(st, crew.Flat(m.Name)+" "+orDash(m.Status))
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
