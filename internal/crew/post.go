package crew

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/progamesigner/maestro/internal/hc"
)

// Limits on one log segment and on a post kept inline.
const (
	SegmentMaxPosts = 200
	SegmentMaxBytes = 512 << 10
	InlineLimit     = 600
	summaryLimit    = 120
)

// Post is one message on the board. A long post keeps only a summary here; its body is in an attachment.
type Post struct {
	Seq  int       `json:"seq"`
	From string    `json:"from"`
	To   []string  `json:"to"`
	Text string    `json:"text"`
	Att  string    `json:"att,omitempty"`
	Size int       `json:"size,omitempty"`
	At   time.Time `json:"at"`
	Op   string    `json:"op,omitempty"`  // member#n for a post that came from a remote outbox
	Via  string    `json:"via,omitempty"` // the terminal the sender posted from, for auditing a self-declared sender
	// Notice marks a post baton wrote for a command, such as a task notice, so it never answers a question.
	Notice bool `json:"notice,omitempty"`
}

type segment struct {
	First int    `json:"first"`
	Posts []Post `json:"posts"`
}

func (g *segment) full() bool {
	if len(g.Posts) >= SegmentMaxPosts {
		return true
	}
	b, _ := json.Marshal(g)
	return len(b) >= SegmentMaxBytes
}

type attachment struct {
	Text string `json:"text"`
}

// Addressed reports whether a post is for name.
func (p Post) Addressed(name string) bool {
	return p.From != name && (slices.Contains(p.To, name) || slices.Contains(p.To, "all"))
}

// Recipients splits the leading @names off a message. The text keeps them.
func Recipients(text string) []string {
	var to []string
	for _, f := range strings.Fields(text) {
		if !strings.HasPrefix(f, "@") || len(f) == 1 {
			break
		}
		name := strings.TrimRight(strings.TrimPrefix(f, "@"), ",:")
		if !slices.Contains(to, name) {
			to = append(to, name)
		}
	}
	return to
}

// CheckPost validates a message from a sender and returns its recipients.
func (c *Crew) CheckPost(from, text string) ([]string, error) {
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("nothing to post")
	}
	if from != You && c.Members[from] == nil {
		return nil, fmt.Errorf("%s is not in the crew", from)
	}
	if err := capped("the post", text, MaxPost); err != nil {
		return nil, err
	}
	to := Recipients(text)
	if len(to) == 0 {
		example := "@you"
		if names := c.MemberNames(); len(names) > 0 {
			example = "@" + names[0]
		}
		return nil, fmt.Errorf(`start the message with @name, @you or @all, for example: baton cue "%s the cart is yours"; baton tutti "text" posts to everyone`, example)
	}
	for _, n := range to {
		if n != "all" && n != You && c.Members[n] == nil {
			if near := closest(n, append(c.MemberNames(), You, "all")); near != "" {
				return nil, fmt.Errorf("@%s is not in the crew; did you mean @%s? Members: %s", clip(n, 40), near, strings.Join(c.MemberNames(), ", "))
			}
			return nil, fmt.Errorf("@%s is not in the crew; members: %s", clip(n, 40), strings.Join(c.MemberNames(), ", "))
		}
	}
	return to, nil
}

// Post appends a message to the crew's log. Its leading @names are the recipients.
func (s *Store) Post(ctx context.Context, c *Crew, from, text string) (Post, error) {
	return s.post(ctx, c, from, "", text, "", false)
}

// PostVia is Post from the terminal via, which the log keeps so the person can see where a post came from.
func (s *Store) PostVia(ctx context.Context, c *Crew, from, via, text string) (Post, error) {
	return s.post(ctx, c, from, via, text, "", false)
}

// Notice posts text like PostVia, marked as a notice that answers no one.
func (s *Store) Notice(ctx context.Context, c *Crew, from, via, text string) (Post, error) {
	return s.post(ctx, c, from, via, text, "", true)
}

func (s *Store) post(ctx context.Context, c *Crew, from, via, text, op string, notice bool) (Post, error) {
	text = strings.TrimSpace(Clean(text))
	to, err := c.CheckPost(from, text)
	if err != nil {
		return Post{}, err
	}
	p := Post{From: from, To: to, Text: text, At: s.now(), Op: op, Via: via, Notice: notice}
	if len(text) > InlineLimit {
		// The body is written first, under a fresh key, so a reader never sees a post whose body is missing.
		key := randomHex(8)
		if _, err := s.Core.DocSet(ctx, attachmentDoc(c.ID, key), attachment{Text: text}, 0); err != nil {
			return Post{}, fmt.Errorf("store the long post: %w", err)
		}
		p.Att, p.Size, p.Text = key, len(text), summarize(text)
	}
	return s.appendPost(ctx, c, p)
}

func summarize(text string) string {
	line := text
	if i := strings.IndexAny(text, "\r\n"); i >= 0 {
		line = text[:i] // a CR would send the terminal's cursor back over the summary
	}
	r := []rune(line)
	if len(r) > summaryLimit {
		return string(r[:summaryLimit]) + "…"
	}
	return line
}

func (s *Store) appendPost(ctx context.Context, c *Crew, p Post) (Post, error) {
	n := max(c.Segments, 1)
	if p.Op != "" && n > 1 {
		// The op's post may have filled the segment before; that one is final, so one read settles it.
		g, _, err := get[segment](ctx, s.Core, segmentDoc(c.ID, n-1))
		if err != nil {
			return Post{}, err
		}
		if i := slices.IndexFunc(g.Posts, func(o Post) bool { return o.Op == p.Op }); i >= 0 {
			return g.Posts[i], nil
		}
	}
	for range 64 {
		var lastSeq int
		var full bool
		_, err := update(ctx, s.Core, segmentDoc(c.ID, n), func(g *segment, exists bool) error {
			if !exists {
				if n != 1 {
					return fmt.Errorf("log segment %d is missing", n)
				}
				g.First = 1
			}
			if i := slices.IndexFunc(g.Posts, func(o Post) bool { return p.Op != "" && o.Op == p.Op }); i >= 0 {
				p = g.Posts[i] // a racing drainer applied this op already
				return errStop
			}
			if g.full() {
				full, lastSeq = true, g.First+len(g.Posts)-1
				return errStop
			}
			p.Seq = g.First + len(g.Posts)
			g.Posts = append(g.Posts, p)
			return nil
		})
		if full {
			n++
			next := segment{First: lastSeq + 1, Posts: []Post{}}
			if _, err := s.Core.DocSet(ctx, segmentDoc(c.ID, n), next, 0); err != nil && !errors.Is(err, hc.ErrConflict) {
				return Post{}, err
			}
			continue
		}
		if err != nil && err != errStop {
			return Post{}, err
		}
		if n > c.Segments {
			c.Segments = n
			s.bumpSegments(ctx, c.ID, n)
		}
		return p, nil
	}
	return Post{}, errors.New("the log is changing too fast, try again")
}

// bumpSegments records the newest segment as a hint for readers. Readers also probe past it.
func (s *Store) bumpSegments(ctx context.Context, id string, n int) {
	update(ctx, s.Core, crewDoc(id), func(c *Crew, exists bool) error {
		if !exists || c.Segments >= n {
			return errStop
		}
		c.Segments = n
		return nil
	})
}

// Posts returns the posts after seq since, oldest first. It starts at the segment that holds since+1.
func (s *Store) Posts(ctx context.Context, c *Crew, since int) ([]Post, error) {
	since = max(since, 0)
	n, g, ok, err := s.segmentOf(ctx, c, since+1)
	if err != nil || !ok {
		return nil, err
	}
	var out []Post
	for {
		out = after(out, g.Posts, since)
		seen := g.First + len(g.Posts) - 1 // the last seq of segment n, as read
		next, ok, err := get[segment](ctx, s.Core, segmentDoc(c.ID, n+1))
		if err != nil {
			return nil, err
		}
		if !ok {
			return out, nil // segments are created in order, each only after the one before is full
		}
		if next.First > seen+1 {
			// Segment n filled up after we read it. Now that it has a successor it never changes: take its tail.
			prev, _, err := get[segment](ctx, s.Core, segmentDoc(c.ID, n))
			if err != nil {
				return nil, err
			}
			out = after(out, prev.Posts, max(since, seen))
		}
		n, g = n+1, next
	}
}

// after appends the posts with a seq above since.
func after(out, posts []Post, since int) []Post {
	for _, p := range posts {
		if p.Seq > since {
			out = append(out, p)
		}
	}
	return out
}

// segmentOf finds the segment that holds post seq, and reports false when there is no such post yet.
// No segment holds more than SegmentMaxPosts posts, so segment (seq-1)/SegmentMaxPosts+1 starts at or before seq.
// Past it, it tries c.Segments, the newest segment as last recorded, then gallops forward and bisects: a post near
// the end costs a few reads and one further back O(log segments), even with segments cut short by size.
func (s *Store) segmentOf(ctx context.Context, c *Crew, seq int) (int, segment, bool, error) {
	lo := (seq-1)/SegmentMaxPosts + 1 // segment lo starts at or before seq
	g, ok, err := get[segment](ctx, s.Core, segmentDoc(c.ID, lo))
	if err != nil || !ok {
		return lo, g, false, err
	}
	hi, hiExists := 0, false // once hi > 0, segment hi starts after seq or does not exist
	step := 0                // 0 until the hint is tried; then the gallop stride, doubled on each probe
	for seq >= g.First+len(g.Posts) {
		n := lo + step
		switch {
		case hi > 0:
			n = (lo + hi) / 2
		case step == 0 && c.Segments > lo:
			n = c.Segments
		case step == 0:
			n = lo + 1
		}
		step = max(step*2, 1)
		if n == lo {
			break // hi == lo+1
		}
		h, ok, err := get[segment](ctx, s.Core, segmentDoc(c.ID, n))
		if err != nil {
			return n, h, false, err
		}
		if ok && h.First <= seq {
			lo, g = n, h
		} else {
			hi, hiExists = n, ok
		}
	}
	if seq < g.First+len(g.Posts) {
		return lo, g, true, nil
	}
	if !hiExists {
		return lo, g, false, nil // seq is past the newest post
	}
	// Segment lo ended before seq and its successor starts after it: lo filled up after we read it.
	g, _, err = get[segment](ctx, s.Core, segmentDoc(c.ID, lo))
	if err != nil {
		return lo, g, false, err
	}
	if seq < g.First || seq >= g.First+len(g.Posts) {
		return lo, g, false, fmt.Errorf("log segment %d ends before #%d and segment %d starts after it", lo, seq, hi)
	}
	return lo, g, true, nil
}

// Read returns one post and its full text.
func (s *Store) Read(ctx context.Context, c *Crew, seq int) (Post, string, error) {
	if seq < 1 {
		return Post{}, "", fmt.Errorf("no post #%d", seq)
	}
	_, g, ok, err := s.segmentOf(ctx, c, seq)
	if err != nil {
		return Post{}, "", err
	}
	if !ok {
		return Post{}, "", fmt.Errorf("no post #%d", seq)
	}
	p := g.Posts[seq-g.First]
	if p.Att == "" {
		return p, p.Text, nil
	}
	a, ok, err := get[attachment](ctx, s.Core, attachmentDoc(c.ID, p.Att))
	if err != nil {
		return p, "", err
	}
	if !ok {
		return p, "", fmt.Errorf("the body of #%d is gone", seq)
	}
	return p, a.Text, nil
}

// Clean makes post text safe to type into a terminal: \r\n, \r and the Unicode line breaks (NEL, U+2028,
// U+2029) become \n, and other C0 controls (ESC, ^C…), DEL, C1, format characters (zero-width and bidi
// controls), bytes that are not UTF-8 and U+FFFD, which JSON makes of them, are dropped.
func Clean(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var b strings.Builder
	for i := 0; i < len(text); {
		r, n := utf8.DecodeRuneInString(text[i:])
		i += n
		switch {
		case r == '\r' || r == 0x85 || r == '\u2028' || r == '\u2029':
			b.WriteByte('\n')
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r == utf8.RuneError, r < 0x20, r >= 0x7f && r <= 0x9f, unicode.Is(unicode.Cf, r):
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Flat is Clean for a field printed on one line, such as a title, role or glob: line breaks and tabs
// become spaces. Every stored field an agent can read goes through it, since hc doc set skips entry checks.
func Flat(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		return r
	}, Clean(s))
}

// Continuation starts every line of a post after its first, so no line of a post can pass for another post.
const Continuation = "  | "

// Line is how a post is typed into a member's terminal.
func (p Post) Line() string { return p.line(p.From) }

// Listing is how baton read and wait list a post: Line plus the terminal it was posted from.
func (p Post) Listing() string {
	if p.Via == "" {
		return p.Line()
	}
	return p.line(p.From + " via " + p.Via)
}

func (p Post) line(from string) string {
	s := fmt.Sprintf("[maestro #%d from %s] %s", p.Seq, from, p.Text)
	if p.Att != "" {
		s = fmt.Sprintf("[maestro #%d from %s, %s] %s Read it: baton read %d", p.Seq, from, humanSize(p.Size), p.Text, p.Seq)
	}
	// Cleaned again: a document written with hc doc set skips post().
	return strings.ReplaceAll(Clean(s), "\n", "\n"+Continuation)
}

func humanSize(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f KB", float64(n)/1024)
}

// closest returns the one name near s, ignoring case, or "" when none or several are. Near is one edit for
// short names and two for longer ones, so @qa does not suggest @pm.
func closest(s string, names []string) string {
	found := ""
	limit := 1
	if len([]rune(s)) > 4 {
		limit = 2
	}
	for _, n := range names {
		if editDistance(strings.ToLower(s), strings.ToLower(n)) <= limit {
			if found != "" {
				return ""
			}
			found = n
		}
	}
	return found
}

// editDistance is the Damerau (optimal string alignment) distance, so a swapped pair of letters counts once.
func editDistance(a, b string) int {
	x, y := []rune(a), []rune(b)
	d := make([][]int, len(x)+1)
	for i := range d {
		d[i] = make([]int, len(y)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(x); i++ {
		for j := 1; j <= len(y); j++ {
			cost := 1
			if x[i-1] == y[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && x[i-1] == y[j-2] && x[i-2] == y[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(x)][len(y)]
}
