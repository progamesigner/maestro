package cli

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/progamesigner/maestro/internal/ensemble"
)

func (r *runner) snapshot(args []string) error {
	fs, id := r.flags("snapshot")
	asJSON := fs.Bool("json", false, "print the panel's JSON (docs/panel.md)")
	posts := fs.Int("posts", ensemble.DefaultSnapshotPosts, "how many recent posts to include")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	snap, err := r.st.Snapshot(r.ctx, r.core, ensemble.SnapshotOptions{
		Ensemble: *id, Terminal: r.terminalID(), Player: r.playerName(), Posts: *posts,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(r.Stdout).Encode(snap)
	}
	if snap.Ensemble == nil {
		fmt.Fprintln(r.Stdout, `No ensemble is open; start one with: baton init --conductor claude --title "T" --goal "G"`)
		return nil
	}
	fmt.Fprintf(r.Stdout, "%s (ensemble %s), conducted by %s\n", ensemble.Flat(snap.Ensemble.Title), ensemble.Flat(snap.Ensemble.ID), ensemble.Flat(snap.Ensemble.Conductor))
	r.printNeeds(snap.NeedsYou)
	var st []string
	for _, m := range snap.Players {
		st = append(st, ensemble.Flat(m.Name)+" "+orDash(m.Status))
	}
	fmt.Fprintf(r.Stdout, "Players: %s\n", strings.Join(st, ", "))
	open := 0
	for _, t := range snap.Tasks {
		if t.State != ensemble.Done {
			open++
		}
	}
	fmt.Fprintf(r.Stdout, "Tasks: %d not done of %d. Posts: %d. Leases: %d.\n", open, len(snap.Tasks), snap.LastSeq, len(snap.Leases))
	return nil
}

func (r *runner) printNeeds(needs []ensemble.Need) {
	if len(needs) == 0 {
		fmt.Fprintln(r.Stdout, "Nothing needs you.")
		return
	}
	fmt.Fprintf(r.Stdout, "Needs you (%d):\n", len(needs))
	for _, n := range needs {
		fmt.Fprintln(r.Stdout, "  "+ensemble.Flat(needLine(n, r.now())))
	}
}

func needLine(n ensemble.Need, now time.Time) string {
	switch n.Type {
	case ensemble.NeedBlocked:
		return strings.TrimSpace(fmt.Sprintf("! %s is waiting for you: %s %s", n.Player, n.Kind, n.Msg)) + waited(n, now, " (%s)")
	case ensemble.NeedPost:
		return fmt.Sprintf("@ #%d from %s%s: %s", n.Seq, n.From, waited(n, now, " (%s ago)"), n.Text)
	case ensemble.NeedStalled:
		n.SinceMS -= ensemble.StalledAfter.Milliseconds()
		return fmt.Sprintf("#%d stalled (%s)", n.Task, n.Player) + waited(n, now, " · quiet %s")
	case ensemble.NeedIdle:
		if w := waited(n, now, " for %s"); w != "" {
			return fmt.Sprintf("○ %s has been idle%s", n.Player, w)
		}
		return fmt.Sprintf("○ %s has been idle since %s", n.Player, n.Since.Local().Format("15:04"))
	}
	return fmt.Sprintf("✕ %s: %s", n.Player, n.Msg) + waited(n, now, " (%s)")
}

// waited formats how long a need has waited, as 12m or 2h05m, into format; "" when unknown or under a minute.
func waited(n ensemble.Need, now time.Time, format string) string {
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

func (r *runner) snooze(args []string) error {
	fs, id := r.flags("snooze")
	span := fs.String("for", "", "15m, 1h or 1d")
	clear := fs.Bool("clear", false, "show this need again")
	c, pos, err := r.target(fs, id, args, "KEY")
	if err != nil {
		return err
	}
	me, err := r.sender(c)
	if err != nil {
		return err
	}
	if me != ensemble.You {
		return fmt.Errorf("only the person can snooze a need")
	}
	d := map[string]time.Duration{"15m": 15 * time.Minute, "1h": time.Hour, "1d": 24 * time.Hour}[*span]
	if (*clear && *span != "") || (!*clear && d == 0) {
		return fmt.Errorf("use --for 15m, 1h or 1d, or --clear")
	}
	return r.st.Snooze(r.ctx, r.core, c.ID, pos[0], d)
}
