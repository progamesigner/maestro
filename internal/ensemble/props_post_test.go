package ensemble

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// checkLongPost posts body after a fixed recipient, then checks the stored summary and that read returns the
// cleaned text byte for byte: refCleanText, with surrounding white space trimmed, as baton cue does.
func checkLongPost(t *testing.T, body string) {
	t.Helper()
	s, _, c := newEnsemble(t)
	ctx := context.Background()
	text := "@engineer x" + body
	want := strings.TrimSpace(refCleanText(text))
	p, err := s.Post(ctx, c, "pm", text)
	if len(want) > MaxPost {
		if err == nil {
			t.Fatalf("a %d-byte post was taken", len(want))
		}
		return
	}
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	if long := len(want) > InlineLimit; long != (p.Att != "") {
		t.Fatalf("%d bytes stored by reference: %v", len(want), p.Att != "")
	}
	if p.Att != "" {
		if summary := refSummary(want); p.Text != summary {
			t.Fatalf("summary %q, want %q", p.Text, summary)
		}
		if p.Size != len(want) {
			t.Fatalf("size %d, want %d", p.Size, len(want))
		}
		line := p.Line()
		if strings.ContainsAny(line, "\r\n") || !strings.Contains(line, p.Text) || !strings.HasSuffix(line, fmt.Sprintf("Read it: baton read %d", p.Seq)) {
			t.Fatalf("terminal line %q", line)
		}
	}
	got, full, err := s.Read(ctx, c, p.Seq)
	if err != nil || full != want || got.Seq != p.Seq {
		t.Fatalf("read #%d = %q, %v; want %q", p.Seq, full, err, want)
	}
}

var (
	lineBreaks = regexp.MustCompile(`[\r\x{85}\x{2028}\x{2029}]`)
	unsafeRune = regexp.MustCompile(`[\x00-\x08\x0b-\x1f\x7f-\x{9f}\p{Cf}\x{FFFD}]`)
)

// refCleanText is what a post may hold, stated with regexps rather than Clean's loop: CRLF and the
// other line breaks become LF; bytes that are not UTF-8, U+FFFD, controls other than tab and LF, and
// format characters go.
func refCleanText(text string) string {
	text = strings.ToValidUTF8(strings.ReplaceAll(text, "\r\n", "\n"), "\uFFFD")
	return unsafeRune.ReplaceAllString(lineBreaks.ReplaceAllString(text, "\n"), "")
}

// refSummary is the summary a long post must show: its text up to the first CR or LF, cut after 120 runes
// with "…" added when longer. It walks the runes itself rather than share summarize's code.
func refSummary(text string) string {
	var out strings.Builder
	n := 0
	for _, r := range text {
		if r == '\r' || r == '\n' {
			break
		}
		if n == summaryLimit {
			return out.String() + "…"
		}
		out.WriteRune(r)
		n++
	}
	return out.String()
}

var longPostSeeds = []string{
	"",
	" short",
	strings.Repeat("a", InlineLimit-11),
	strings.Repeat("a", InlineLimit-10),
	strings.Repeat("é", 300),
	"b" + strings.Repeat("é", 300),
	strings.Repeat("😀", 160),
	"first line\r\nsecond line\r\n" + strings.Repeat("z", 700),
	"\r" + strings.Repeat("z", 700),
	strings.Repeat("ü", 130) + "\n" + strings.Repeat("y", 700),
	"\t\n " + strings.Repeat("中", 400) + " \n\t",
	"\x1b[31m\u202e" + strings.Repeat("r", 700) + "\u2028tail\x85end\u200b",
	"bad \xff byte\r\xff\n" + strings.Repeat("\xe2\x82", 400),
}

func TestLongPostSeeds(t *testing.T) {
	for _, b := range longPostSeeds {
		checkLongPost(t, b)
	}
}

func FuzzLongPost(f *testing.F) {
	for _, b := range longPostSeeds {
		f.Add(b)
	}
	f.Fuzz(checkLongPost)
}
