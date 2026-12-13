package crew

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"
)

// checkLongPost posts body after a fixed recipient, then checks the stored summary and that read returns the
// posted text byte for byte. The posted text is the body with surrounding white space trimmed, as baton cue does.
func checkLongPost(t *testing.T, body string) {
	t.Helper()
	if !utf8.ValidString(body) {
		return // JSON documents carry only valid UTF-8; see TestInvalidUTF8IsReplacedNotLost
	}
	s, _, c := newCrew(t)
	ctx := context.Background()
	text := "@engineer x" + body
	want := strings.TrimSpace(text)
	p, err := s.Post(ctx, c, "pm", text)
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	if long := len(want) > InlineLimit; long != (p.Att != "") {
		t.Fatalf("%d bytes stored by reference: %v", len(want), p.Att != "")
	}
	if p.Att != "" {
		if !utf8.ValidString(p.Text) || strings.ContainsAny(p.Text, "\r\n") {
			t.Fatalf("summary %q is not one line of valid UTF-8", p.Text)
		}
		if n := utf8.RuneCountInString(p.Text); n > summaryLimit+1 || len(p.Text) > InlineLimit {
			t.Fatalf("summary has %d runes, %d bytes", n, len(p.Text))
		}
		if p.Size != len(want) {
			t.Fatalf("size %d, want %d", p.Size, len(want))
		}
		if line := p.Line(); strings.ContainsAny(line, "\r\n") {
			t.Fatalf("terminal line %q spans lines", line)
		}
	}
	got, full, err := s.Read(ctx, c, p.Seq)
	if err != nil || full != want || got.Seq != p.Seq {
		t.Fatalf("read #%d = %q, %v; want %q", p.Seq, full, err, want)
	}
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

// Invalid UTF-8 cannot survive a JSON document; it must come back as U+FFFD, never as a post that fails to read.
func TestInvalidUTF8IsReplacedNotLost(t *testing.T) {
	s, _, c := newCrew(t)
	ctx := context.Background()
	for _, body := range []string{"@engineer bad \xff byte", "@engineer " + strings.Repeat("\xe2\x82", 400)} {
		p, err := s.Post(ctx, c, "pm", body)
		if err != nil {
			t.Fatal(err)
		}
		_, full, err := s.Read(ctx, c, p.Seq)
		// JSON replaces each invalid byte with U+FFFD, as decoding rune by rune does.
		if want := strings.Map(func(r rune) rune { return r }, body); err != nil || full != want {
			t.Fatalf("read %q, %v", full, err)
		}
	}
}
