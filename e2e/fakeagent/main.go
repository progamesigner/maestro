// Command fakeagent stands in for a coding agent in end-to-end tests. It reports the OSC 7501 status
// written in its control file and echoes every line typed into it as "> line". Like a real agent, it
// works on what it is sent: it reports working for one short turn, then the control file's status again.
//
// Run as `fakeagent -state FILE`, or under an agent's name (claude, codex, agy, pi) through a symlink with
// any arguments, as baton add --spawn starts it; then the control file is $HOME/fakeagent/$MAESTRO_PLAYER.
//
// Every line it receives is appended to the control file plus ".log", with the time, the status it last
// reported and how many milliseconds before: "unixms<TAB>state<TAB>ms<TAB>line".
//
// A control file holds one line: a status word, then optionally kind=K, progress=N and msg=free text, last.
// Use progress=auto to keep the screen active until the control file changes.
package main

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// turn is how long it works on each input.
const turn = 200 * time.Millisecond

// pasteMarks are the bracketed-paste brackets hc send may wrap text in.
var pasteMarks = regexp.MustCompile(`\x1b\[20[01]~`)

func main() {
	state, args, err := control(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "fakeagent:", err)
		os.Exit(2)
	}
	fmt.Printf("fakeagent %s as %s, player %q, terminal %s\n", state, filepath.Base(os.Args[0]), os.Getenv("MAESTRO_PLAYER"), os.Getenv("HC_TERMINAL_ID"))
	if len(args) > 0 {
		fmt.Printf("args: %.300s\n", strings.Join(args, " "))
	}
	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(os.Stdin)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			lines <- pasteMarks.ReplaceAllString(sc.Text(), "")
		}
		close(lines)
	}()
	last, lastAt := "", time.Now()
	var busyUntil time.Time
	report := func(payload string) {
		if payload != last {
			fmt.Printf("\x1b]7501;%s\x07[state] %s\n", payload, payload)
			last, lastAt = payload, time.Now()
		}
	}
	received, err := os.OpenFile(state+".log", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fakeagent:", err)
		os.Exit(2)
	}
	defer received.Close()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	progress := 0
	for {
		if b, err := os.ReadFile(state); err == nil && time.Now().After(busyUntil) {
			if p := payload(string(b)); p != "" {
				if base, auto := strings.CutSuffix(p, ":progress=auto"); auto {
					progress = progress%90 + 1
					p = fmt.Sprintf("%s:progress=%d", base, progress)
				}
				report(p)
			}
		}
		select {
		case l, ok := <-lines:
			if !ok {
				return
			}
			fmt.Printf("> %s\n", l)
			word, _, _ := strings.Cut(strings.TrimPrefix(last, "state="), ":")
			fmt.Fprintf(received, "%d\t%s\t%d\t%s\n", time.Now().UnixMilli(), word, time.Since(lastAt).Milliseconds(), l)
			report("state=working")
			busyUntil = time.Now().Add(turn)
		case <-tick.C:
		}
	}
}

// control returns the control file and the arguments meant for the agent.
func control(args []string) (string, []string, error) {
	if len(args) >= 2 && args[0] == "-state" {
		return args[1], args[2:], nil
	}
	player, home := os.Getenv("MAESTRO_PLAYER"), os.Getenv("HOME")
	if player == "" || home == "" {
		return "", nil, fmt.Errorf("run me with -state FILE, or with MAESTRO_PLAYER and HOME set")
	}
	return filepath.Join(home, "fakeagent", player), args, nil
}

// payload turns "blocked kind=permission msg=run npm test" into an OSC 7501 record. The core takes
// colon-separated fields and a base64 msg, and drops a record whose msg is not base64.
func payload(line string) string {
	line, msg, hasMsg := strings.Cut(strings.TrimSpace(line), "msg=")
	f := strings.Fields(line)
	if len(f) == 0 {
		return ""
	}
	out := append([]string{"state=" + f[0]}, f[1:]...)
	if hasMsg {
		out = append(out, "msg="+base64.StdEncoding.EncodeToString([]byte(strings.TrimSpace(msg))))
	}
	return strings.Join(out, ":")
}
