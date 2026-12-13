// Command fakeagent stands in for a coding agent in end-to-end tests. It reports the OSC 7501 status
// written in its control file and echoes every line typed into it as "> line". Like a real agent, it
// works on what it is sent: it reports working for one short turn, then the control file's status again.
package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"os"
	"regexp"
	"time"
)

// pasteMarks are the bracketed-paste brackets hc send may wrap text in.
var pasteMarks = regexp.MustCompile(`\x1b\[20[01]~`)

func main() {
	state := flag.String("state", "", "control file holding the status to report (idle, working, done, blocked)")
	turn := flag.Duration("turn", 200*time.Millisecond, "how long it works on each input")
	flag.Parse()
	if *state == "" {
		fmt.Fprintln(os.Stderr, "fakeagent: -state is required")
		os.Exit(2)
	}
	fmt.Printf("fakeagent %s\n", os.Getenv("HC_TERMINAL_ID"))
	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(os.Stdin)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			lines <- pasteMarks.ReplaceAllString(sc.Text(), "")
		}
		close(lines)
	}()
	last := ""
	var busyUntil time.Time
	report := func(st string) {
		if st != last {
			fmt.Printf("\x1b]7501;state=%s\x07[state] %s\n", st, st)
			last = st
		}
	}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		b, err := os.ReadFile(*state)
		if st := string(bytes.TrimSpace(b)); err == nil && st != "" && time.Now().After(busyUntil) {
			report(st)
		}
		select {
		case l, ok := <-lines:
			if !ok {
				return
			}
			fmt.Printf("> %s\n", l)
			report("working")
			busyUntil = time.Now().Add(*turn)
		case <-tick.C:
		}
	}
}
