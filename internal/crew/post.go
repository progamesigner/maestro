package crew

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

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
	Op   string    `json:"op,omitempty"` // member#n for a post that came from a remote outbox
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
			return nil, fmt.Errorf("@%s is not in the crew; members: %s", n, strings.Join(c.MemberNames(), ", "))
		}
	}
	return to, nil
}

// Post appends a message to the crew's log. Its leading @names are the recipients.
func (s *Store) Post(ctx context.Context, c *Crew, from, text string) (Post, error) {
	return s.post(ctx, c, from, text, "")
}

func (s *Store) post(ctx context.Context, c *Crew, from, text, op string) (Post, error) {
	text = strings.TrimSpace(text)
	to, err := c.CheckPost(from, text)
	if err != nil {
		return Post{}, err
	}
	p := Post{From: from, To: to, Text: text, At: s.now(), Op: op}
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
	line, _, _ := strings.Cut(text, "\n")
	r := []rune(line)
	if len(r) > summaryLimit {
		return string(r[:summaryLimit]) + "…"
	}
	return line
}

func (s *Store) appendPost(ctx context.Context, c *Crew, p Post) (Post, error) {
	n := max(c.Segments, 1)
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
		for _, p := range g.Posts {
			if p.Seq > since {
				out = append(out, p)
			}
		}
		n++
		if g, ok, err = get[segment](ctx, s.Core, segmentDoc(c.ID, n)); err != nil {
			return nil, err
		}
		if !ok {
			return out, nil // segments are created in order, each only after the one before is full
		}
	}
}

// segmentOf finds the segment that holds post seq, and reports false when there is no such post yet.
// No segment holds more than SegmentMaxPosts posts, so counting that many per segment never lands past seq's
// segment; only segments cut short by SegmentMaxBytes make it read more than one.
func (s *Store) segmentOf(ctx context.Context, c *Crew, seq int) (int, segment, bool, error) {
	n := (seq-1)/SegmentMaxPosts + 1
	for {
		g, ok, err := get[segment](ctx, s.Core, segmentDoc(c.ID, n))
		if err != nil || !ok {
			return n, g, false, err
		}
		end := g.First + len(g.Posts)
		if seq < g.First {
			return n, g, false, fmt.Errorf("log segment %d starts at #%d, after #%d", n, g.First, seq)
		}
		if seq < end {
			return n, g, true, nil
		}
		n += 1 + (seq-end)/SegmentMaxPosts
	}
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

// Line is how a post appears in a terminal or a listing.
func (p Post) Line() string {
	if p.Att == "" {
		return fmt.Sprintf("[maestro #%d from %s] %s", p.Seq, p.From, p.Text)
	}
	return fmt.Sprintf("[maestro #%d from %s, %s] %s Read it: baton read %d", p.Seq, p.From, humanSize(p.Size), p.Text, p.Seq)
}

func humanSize(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f KB", float64(n)/1024)
}
