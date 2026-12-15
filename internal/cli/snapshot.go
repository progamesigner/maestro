package cli

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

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
		Crew: *id, Terminal: r.terminalID(), Member: r.player(), Posts: *posts,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(r.Stdout).Encode(snap)
	}
	if snap.Crew == nil {
		fmt.Fprintln(r.Stdout, `No ensemble is open; start one with: baton init --conductor claude --title "T" --goal "G"`)
		return nil
	}
	fmt.Fprintf(r.Stdout, "%s (ensemble %s), conducted by %s\n", crew.Flat(snap.Crew.Title), crew.Flat(snap.Crew.ID), crew.Flat(snap.Crew.Lead))
	r.printNeeds(snap.NeedsYou)
	var st []string
	for _, m := range snap.Members {
		st = append(st, crew.Flat(m.Name)+" "+orDash(m.Status))
	}
	fmt.Fprintf(r.Stdout, "Players: %s\n", strings.Join(st, ", "))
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
		fmt.Fprintln(r.Stdout, "  "+crew.Flat(needLine(n, r.now())))
	}
}

func needLine(n crew.Need, now time.Time) string {
	switch n.Type {
	case crew.NeedBlocked:
		return strings.TrimSpace(fmt.Sprintf("! %s is waiting for you: %s %s", n.Member, n.Kind, n.Msg)) + waited(n, now, " (%s)")
	case crew.NeedPost:
		return fmt.Sprintf("@ #%d from %s%s: %s", n.Seq, n.From, waited(n, now, " (%s ago)"), n.Text)
	case crew.NeedIdle:
		if w := waited(n, now, " for %s"); w != "" {
			return fmt.Sprintf("○ %s has been idle%s", n.Member, w)
		}
		return fmt.Sprintf("○ %s has been idle since %s", n.Member, n.Since.Local().Format("15:04"))
	}
	return fmt.Sprintf("✕ %s: %s", n.Member, n.Msg) + waited(n, now, " (%s)")
}

// waited formats how long a need has waited, as 12m or 2h05m, into format; "" when unknown or under a minute.
func waited(n crew.Need, now time.Time, format string) string {
	if n.SinceMS == 0 {
		return ""
	}
	d := now.Sub(time.UnixMilli(n.SinceMS)).Truncate(time.Minute)
	if d < time.Minute {
		return ""
	}
	s := fmt.Sprintf("%dm", int(d.Minutes()))
	if d >= time.Hour {
		s = fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf(format, s)
}
