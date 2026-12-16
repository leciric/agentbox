package cli

import (
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode"

	"agentbox/internal/api"
)

// GitHub's upload limits, as gh applies them to --attach: images 10 MiB; for
// video the real cap depends on the account's plan, so 100 MiB is the generous
// bound and the server refuses the rest.
const (
	maxPRImageBytes int64 = 10 << 20
	maxPRVideoBytes int64 = 100 << 20
)

var assetTypes = map[string]string{
	"image/png": "png", "image/jpeg": "jpg", "image/gif": "gif", "image/webp": "webp",
	"video/mp4": "mp4", "video/quicktime": "mov", "video/webm": "webm",
}

// prItem is one piece of media laid out in the proof.
type prItem struct {
	ID, Name, Kind, Mime, Text string
	Size                       int64
	Duration                   float64 // seconds, for a recording
	Group, Caption, Made       string  // Made: app, preview, daemon or ""
	Target                     string  // browser, display, android, ios
	Pair, Side                 string  // a before/after pair, Side before or after
	Agent                      string
	Open                       func() (io.ReadCloser, error)

	Link string // where it was uploaded
	Data []byte // its bytes, kept for the HTML gallery
	Err  error  // why it wasn't uploaded
}

func (it *prItem) isImage() bool { return strings.HasPrefix(it.Mime, "image/") }
func (it *prItem) isVideo() bool { return strings.HasPrefix(it.Mime, "video/") }

// uploadable says why the item can't go to GitHub, or nil.
func (it *prItem) uploadable() error {
	ext, ok := assetTypes[it.Mime]
	limit := maxPRImageBytes
	if it.isVideo() {
		limit = maxPRVideoBytes
	}
	switch {
	case it.Kind == "note":
		return nil
	case !ok || ext == "":
		return fmt.Errorf("%s can't be uploaded to GitHub, only png, jpg, gif, webp, mp4, mov and webm", orDefault(it.Mime, "this file type"))
	case it.Size > limit:
		return fmt.Errorf("it is %d MiB, over GitHub's %d MiB limit for this kind of file", it.Size>>20, limit>>20)
	}
	return nil
}

func (it *prItem) fileName() string { return slug(it.Name, "media") + "." + assetTypes[it.Mime] }

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// nameSide is the before or after at either end of a name, as agent.checkPair
// reads it: "switcher-before" is the before of "switcher".
var nameSide = regexp.MustCompile(`(?i)^(before|after)[-_ ]+|[-_ ]+(before|after)$`)

// newPRItem lays out a media item: its caption is the one it was saved with,
// else the claims it proves, else its name in words; its pair the one it was
// saved in, else the -before/-after of its name.
func newPRItem(it api.MediaItem, claims map[string]string) *prItem {
	p := &prItem{ID: it.ID, Name: it.Name, Kind: it.Kind, Mime: it.Mime, Text: it.Text, Size: it.Size,
		Duration: it.Meta.Duration, Group: strings.TrimSpace(it.Meta.Group), Caption: strings.TrimSpace(it.Meta.Caption),
		Made: it.Meta.Made, Target: it.Meta.Target, Pair: it.Meta.Pair, Side: it.Meta.Side, Agent: it.AgentName}
	if p.Caption == "" {
		var cs []string
		for _, id := range it.Meta.Claims {
			if c := strings.TrimSpace(claims[id]); c != "" {
				cs = append(cs, c)
			}
		}
		p.Caption = strings.Join(cs, " ")
	}
	if p.Caption == "" && it.Kind != "note" {
		p.Caption = words(it.Name)
	}
	if p.Pair == "" || p.Side == "" {
		if m := nameSide.FindStringSubmatch(it.Name); m != nil {
			p.Pair, p.Side = nameSide.ReplaceAllString(it.Name, ""), strings.ToLower(m[1]+m[2])
		} else {
			p.Pair, p.Side = "", ""
		}
	}
	if p.Made == "" {
		p.Made = guessMade(it)
	}
	return p
}

// guessMade is how an item was most likely made, when the agent didn't say:
// a browser page of the desktop's preview harness shows fixtures; anything
// else captured on a screen is taken as the real app.
func guessMade(it api.MediaItem) string {
	switch {
	case it.Kind == "note" || (it.Kind != "screenshot" && it.Kind != "recording"):
		return ""
	case strings.Contains(it.Meta.URL, "/dev/preview.html"):
		return "preview"
	case it.Meta.Target != "":
		return "app"
	}
	return "" // a file added from disk: nothing says how it was made
}

// madeText says how an item was made, for a reader.
func (it *prItem) madeText() string {
	var s string
	switch it.Made {
	case "app":
		s = "Real app"
	case "preview":
		s = "Preview fixtures"
	case "daemon":
		s = "Real daemon"
	}
	where := map[string]string{"browser": "browser", "display": "desktop", "android": "Android emulator", "ios": "iOS simulator"}[it.Target]
	switch {
	case s == "":
		return where
	case where != "":
		return s + ", " + where
	}
	return s
}

// words turns a media name into a caption: "settings-dark-before" is
// "Settings dark before".
func words(name string) string {
	s := strings.Join(strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' }), " ")
	r := []rune(s)
	if len(r) > 0 {
		r[0] = unicode.ToUpper(r[0])
	}
	return string(r)
}

// slug is s as part of an artifact's name: lower case letters and digits,
// dashes between.
func slug(s, def string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
			if b.Len() >= 60 {
				break
			}
		} else {
			dash = true
		}
	}
	if b.Len() == 0 {
		return def
	}
	return b.String()
}

func clock(seconds float64) string {
	d := time.Duration(seconds * float64(time.Second)).Round(time.Second)
	if d >= time.Hour {
		return fmt.Sprintf("%d:%02d:%02d", int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60)
	}
	return fmt.Sprintf("%d:%02d", int(d.Minutes()), int(d.Seconds())%60)
}

// prGroup is a screen or flow: its own artifact.
type prGroup struct {
	Title, Slug string
	Items       []*prItem
	Number      int // its artifact's, once written
}

// defaultGroup holds the media that names no group.
const defaultGroup = "General"

// groupItems puts the items in their groups, in the order they first
// appear; media with no group goes to one default group, last.
func groupItems(items []*prItem) []*prGroup {
	var groups []*prGroup
	by := map[string]*prGroup{}
	var def *prGroup
	taken := map[string]bool{"gallery": true} // <artifact>-gallery is the HTML page's
	for _, it := range items {
		key := strings.ToLower(it.Group)
		g := by[key]
		if g == nil {
			title := it.Group
			if key == "" {
				title = defaultGroup
			}
			s := slug(title, "general")
			for n := 2; taken[s]; n++ {
				s = fmt.Sprintf("%s-%d", slug(title, "general"), n)
			}
			taken[s] = true
			g = &prGroup{Title: title, Slug: s}
			by[key] = g
			if key == "" {
				def = g
			} else {
				groups = append(groups, g)
			}
		}
		g.Items = append(g.Items, it)
	}
	if def != nil {
		groups = append(groups, def)
	}
	return groups
}

// prPair is a before and its after.
type prPair struct {
	Name          string
	Before, After *prItem
}

// layout splits a group into its pairs (both halves present), and the rest
// in order.
func (g *prGroup) layout() (pairs []prPair, rest []*prItem) {
	type halves struct{ b, a *prItem }
	found := map[string]*halves{}
	var order []string
	for _, it := range g.Items {
		if it.Pair == "" {
			continue
		}
		k := strings.ToLower(it.Pair)
		h := found[k]
		if h == nil {
			h = &halves{}
			found[k] = h
			order = append(order, k)
		}
		if it.Side == "before" && h.b == nil {
			h.b = it
		} else if it.Side == "after" && h.a == nil {
			h.a = it
		}
	}
	paired := map[*prItem]bool{}
	for _, k := range order {
		h := found[k]
		if h.b != nil && h.a != nil {
			pairs = append(pairs, prPair{Name: h.b.Pair, Before: h.b, After: h.a})
			paired[h.b], paired[h.a] = true, true
		}
	}
	for _, it := range g.Items {
		if !paired[it] {
			rest = append(rest, it)
		}
	}
	return pairs, rest
}

// thumb is the picture that stands for the group: an after, else any
// uploaded image.
func (g *prGroup) thumb() *prItem {
	var first *prItem
	for _, it := range g.Items {
		if it.isImage() && it.Link != "" {
			if it.Side == "after" {
				return it
			}
			if first == nil {
				first = it
			}
		}
	}
	return first
}

// counts is what the group holds, in words.
func (g *prGroup) counts() string {
	pairs, rest := g.layout()
	var shots, recs, notes, other int
	var secs float64
	for _, it := range rest {
		switch {
		case it.Kind == "note":
			notes++
		case it.isVideo():
			recs++
			secs += it.Duration
		case it.isImage():
			shots++
		default:
			other++
		}
	}
	var parts []string
	add := func(n int, one, many string) {
		if n == 1 {
			parts = append(parts, "1 "+one)
		} else if n > 1 {
			parts = append(parts, fmt.Sprintf("%d %s", n, many))
		}
	}
	add(len(pairs), "before/after pair", "before/after pairs")
	add(shots, "screenshot", "screenshots")
	if recs > 0 {
		add(recs, "recording", "recordings")
		if secs > 0 {
			parts[len(parts)-1] += " (" + clock(secs) + ")"
		}
	}
	add(notes, "note", "notes")
	add(other, "file", "files")
	return strings.Join(parts, " · ")
}

// cell makes text safe in a Markdown table cell, or on one line.
func cell(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.ReplaceAll(s, "|", `\|`)
}

// alt makes text safe as an image's alt text.
func alt(s string) string {
	return strings.NewReplacer("[", "(", "]", ")").Replace(cell(s))
}

// linkOf is where the item is shown from: its upload, or in a dry run a
// placeholder naming the file that would be uploaded.
func (it *prItem) linkOf() string {
	if it.Link != "" {
		return it.Link
	}
	return "upload:" + it.fileName()
}

func (it *prItem) failed(b *strings.Builder) bool {
	if it.Err == nil {
		return false
	}
	fmt.Fprintf(b, "_%s: not uploaded (%v); it is in the agent's Media tab._\n\n", cell(it.Caption), it.Err)
	return true
}

func (it *prItem) meta() string {
	var parts []string
	if it.isVideo() && it.Duration > 0 {
		parts = append(parts, clock(it.Duration))
	}
	if m := it.madeText(); m != "" {
		parts = append(parts, m)
	}
	parts = append(parts, "`"+cell(it.Name)+"`")
	return strings.Join(parts, " · ")
}

// writeItem shows one item on its own.
func writeItem(b *strings.Builder, it *prItem) {
	if it.Kind == "note" {
		fmt.Fprintf(b, "**%s**\n\n", cell(words(it.Name)))
		for _, l := range strings.Split(strings.TrimSpace(it.Text), "\n") {
			fmt.Fprintf(b, "> %s\n", l)
		}
		b.WriteString("\n")
		return
	}
	if it.failed(b) {
		return
	}
	fmt.Fprintf(b, "**%s**\n\n", cell(it.Caption))
	if it.isVideo() {
		b.WriteString(it.linkOf() + "\n\n") // a bare asset URL on its own line renders as a player
	} else {
		fmt.Fprintf(b, "![%s](%s)\n\n", alt(it.Caption), it.linkOf())
	}
	fmt.Fprintf(b, "<sub>%s</sub>\n\n", it.meta())
}

// writePair shows a before and its after side by side: images in a table,
// recordings one under the other (a player only renders on a line of its
// own, not in a table).
func writePair(b *strings.Builder, h string, p prPair) {
	fmt.Fprintf(b, "%s %s\n\n", h, cell(words(p.Name)))
	if p.Before.isImage() && p.After.isImage() && p.Before.Err == nil && p.After.Err == nil {
		b.WriteString("| Before | After |\n| --- | --- |\n")
		fmt.Fprintf(b, "| ![%s](%s) | ![%s](%s) |\n", alt(p.Before.Caption), p.Before.linkOf(), alt(p.After.Caption), p.After.linkOf())
		fmt.Fprintf(b, "| %s | %s |\n", cell(p.Before.Caption), cell(p.After.Caption))
		fmt.Fprintf(b, "| <sub>%s</sub> | <sub>%s</sub> |\n\n", p.Before.meta(), p.After.meta())
		return
	}
	for _, it := range []*prItem{p.Before, p.After} {
		fmt.Fprintf(b, "_%s_ ", strings.ToUpper(it.Side[:1])+it.Side[1:])
		writeItem(b, it)
	}
}

// writeGroupBody is a group's content, its headings starting at level.
func writeGroupBody(b *strings.Builder, g *prGroup, level int) {
	h := strings.Repeat("#", level)
	pairs, rest := g.layout()
	if len(pairs) > 0 {
		fmt.Fprintf(b, "%s Before and after\n\n", h)
		for _, p := range pairs {
			writePair(b, h+"#", p)
		}
	}
	sections := []struct {
		title string
		is    func(*prItem) bool
	}{
		{"Screenshots", func(it *prItem) bool { return it.isImage() }},
		{"Recordings", func(it *prItem) bool { return it.isVideo() }},
		{"Notes", func(it *prItem) bool { return it.Kind == "note" }},
		{"Other files", func(it *prItem) bool { return !it.isImage() && !it.isVideo() && it.Kind != "note" }},
	}
	for _, s := range sections {
		var in []*prItem
		for _, it := range rest {
			if s.is(it) {
				in = append(in, it)
			}
		}
		if len(in) == 0 {
			continue
		}
		fmt.Fprintf(b, "%s %s\n\n", h, s.title)
		for _, it := range in {
			writeItem(b, it)
		}
	}
}

// proofDoc is everything an artifact needs besides its groups.
type proofDoc struct {
	T        prTarget
	Summary  string
	MainLink string // the main artifact, for a group's way back; "" before it exists
	Gallery  string // the gallery artifact's link, if there is one
}

func (d proofDoc) commitLine() string {
	if d.T.Head == "" {
		return ""
	}
	short := d.T.Head[:min(7, len(d.T.Head))]
	return fmt.Sprintf("[`%s`](%s)", short, d.T.commitLink(d.T.Head))
}

// renderGroup is a group's artifact.
func (d proofDoc) renderGroup(g *prGroup) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", cell(g.Title))
	var line []string
	if d.T.Title != "" {
		line = append(line, "Proof for **"+cell(d.T.Title)+"**")
	}
	if c := d.commitLine(); c != "" {
		line = append(line, "at "+c)
	}
	if d.MainLink != "" {
		line = append(line, "[all proof]("+d.MainLink+")")
	}
	if len(line) > 0 {
		b.WriteString(strings.Join(line, " · ") + "\n\n")
	}
	writeGroupBody(&b, g, 2)
	return b.String()
}

// renderMain is the summary: the PR's title, a line of what changed, a table
// of the groups linking to their artifacts, the commit, and how the media was
// made. With no links (GitHub gave no artifact numbers), the groups are
// sections of it instead.
func (d proofDoc) renderMain(groups []*prGroup, sections bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", cell(orDefault(d.T.Title, "Proof")))
	if d.Summary != "" {
		b.WriteString(cell(d.Summary) + "\n\n")
	}
	b.WriteString("| Group | | What's in it |\n| --- | --- | --- |\n")
	for _, g := range groups {
		title := "**" + cell(g.Title) + "**"
		switch {
		case !sections && g.Number > 0:
			title = fmt.Sprintf("**[%s](%s)**", cell(g.Title), d.T.link(g.Number))
		case sections:
			title = fmt.Sprintf("**[%s](#%s)**", cell(g.Title), slug(g.Title, "general"))
		}
		thumb := ""
		if it := g.thumb(); it != nil {
			thumb = fmt.Sprintf(`<img src="%s" alt="%s" width="200">`, it.linkOf(), strings.ReplaceAll(alt(it.Caption), `"`, "&quot;"))
		}
		fmt.Fprintf(&b, "| %s | %s | %s |\n", title, thumb, g.counts())
	}
	b.WriteString("\n")
	if d.Gallery != "" {
		fmt.Fprintf(&b, "Before/after sliders and every screenshot on one page: [gallery](%s).\n\n", d.Gallery)
	}
	if c := d.commitLine(); c != "" {
		fmt.Fprintf(&b, "**Commit:** %s, the pull request's head when this was written.\n\n", c)
	}
	fmt.Fprintf(&b, "**How it was made:** %s\n\n", captured(groups))
	if sections {
		b.WriteString("_The groups are sections of this artifact: GitHub gave no artifact numbers to link to._\n\n")
		for _, g := range groups {
			fmt.Fprintf(&b, "## %s\n\n", cell(g.Title))
			writeGroupBody(&b, g, 3)
		}
	}
	return b.String()
}

// captured says how the media was made: who captured it and in what.
func captured(groups []*prGroup) string {
	made := map[string]int{}
	var order []string
	agent := ""
	for _, g := range groups {
		for _, it := range g.Items {
			if agent == "" {
				agent = it.Agent
			}
			m := map[string]string{"app": "in the real app", "preview": "with the desktop's preview fixtures", "daemon": "in the app on a real daemon"}[it.Made]
			if m == "" {
				continue
			}
			if made[m] == 0 {
				order = append(order, m)
			}
			made[m]++
		}
	}
	who := "captured with `agentbox media`"
	if agent != "" {
		who = "captured by AgentBox agent `" + agent + "` with `agentbox media`, in its own machine"
	}
	if len(order) == 0 {
		return strings.ToUpper(who[:1]) + who[1:] + "."
	}
	var parts []string
	for _, m := range order {
		parts = append(parts, fmt.Sprintf("%d %s", made[m], m))
	}
	return strings.ToUpper(who[:1]) + who[1:] + ": " + strings.Join(parts, ", ") + "."
}

// summaryLine is a line of what changed: the first line of prose in the
// pull request's description, cut at a word near 240 characters.
func summaryLine(body string) string {
	for _, l := range strings.Split(body, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.ContainsAny(l[:1], "#<!|>-*[") || strings.HasPrefix(l, "```") || strings.HasPrefix(l, "Built with") {
			continue
		}
		if r := []rune(l); len(r) > 240 {
			l = string(r[:240])
			if i := strings.LastIndexByte(l, ' '); i > 160 {
				l = l[:i]
			}
			l += "…"
		}
		return l
	}
	return ""
}
