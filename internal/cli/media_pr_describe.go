package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// The proof's section of a pull request's description, when it goes there
// for want of the Artifacts tab: a rerun replaces it rather than adding
// another.
const (
	describeStart = "<!-- agentbox-proof -->"
	describeEnd   = "<!-- /agentbox-proof -->"
)

var describeRE = regexp.MustCompile(`(?s)\n*` + regexp.QuoteMeta(describeStart) + `.*?` + regexp.QuoteMeta(describeEnd) + `\n*`)

// describeSection is the proof as a section of the description, each file
// referenced as ./<file>, which gh pr edit --attach uploads and points at.
// Recordings are left out: gh gives a video no alt text, so a reference to
// one isn't rewritten, and an attachment nothing references is appended
// below the section, where a rerun can't find it to replace it.
func describeSection(groups []*prGroup) (string, []*prItem) {
	var b strings.Builder
	var files []*prItem
	use := func(it *prItem) string {
		files = append(files, it)
		return "./" + it.fileName()
	}
	b.WriteString(describeStart + "\n## Proof\n\n")
	videos := 0
	for _, g := range groups {
		pairs, rest := g.layout()
		var shots []*prItem
		for _, it := range rest {
			switch {
			case it.isVideo():
				videos++
			case it.isImage() && it.Err == nil:
				shots = append(shots, it)
			}
		}
		var tables []prPair
		for _, p := range pairs {
			if p.Before.isImage() && p.After.isImage() && p.Before.Err == nil && p.After.Err == nil {
				tables = append(tables, p)
			} else {
				videos++
			}
		}
		if len(tables) == 0 && len(shots) == 0 {
			continue
		}
		if len(groups) > 1 {
			fmt.Fprintf(&b, "### %s\n\n", cell(g.Title))
		}
		for _, p := range tables {
			fmt.Fprintf(&b, "| Before | After |\n| --- | --- |\n| ![%s](%s) | ![%s](%s) |\n| %s | %s |\n\n",
				alt(p.Before.Caption), use(p.Before), alt(p.After.Caption), use(p.After), cell(p.Before.Caption), cell(p.After.Caption))
		}
		for _, it := range shots {
			fmt.Fprintf(&b, "![%s](%s)\n%s\n\n", alt(it.Caption), use(it), cell(it.Caption))
		}
	}
	if videos > 0 {
		fmt.Fprintf(&b, "_%d recording(s) are in the agent's Media tab: a video can't be placed here by gh --attach._\n\n", videos)
	}
	b.WriteString(describeEnd)
	return b.String(), files
}

// withSection is the description with the proof's section in place of the
// one an earlier run wrote, or at its end.
func withSection(body, section string) string {
	body = strings.TrimRight(describeRE.ReplaceAllString(body, "\n\n"), "\n")
	// The AgentBox credit stays the description's last line.
	tail := ""
	if i := strings.LastIndex(body, "\n"); strings.HasPrefix(body[i+1:], "Built with [AgentBox]") {
		body, tail = strings.TrimRight(body[:i+1], "\n"), "\n\n"+body[i+1:]
	}
	if body == "" {
		return strings.TrimLeft(section+tail, "\n") + "\n"
	}
	return body + "\n\n" + section + tail + "\n"
}

// describe puts the proof in the pull request's description with gh pr edit
// --attach, the fallback for a login without the Artifacts tab.
func (t prTarget) describe(ctx context.Context, groups []*prGroup, out io.Writer) error {
	section, files := describeSection(groups)
	if len(files) == 0 {
		return fmt.Errorf("nothing to put in the description: only screenshots go there")
	}
	if len(files) > 50 {
		return fmt.Errorf("%d screenshots, over gh's 50 attachments a command: name fewer", len(files))
	}
	dir, err := os.MkdirTemp("", "agentbox-proof-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	args := []string{"pr", "edit", strconv.Itoa(t.Number), "--repo", t.Owner + "/" + t.Repo, "--body-file", "body.md"}
	for _, it := range files {
		if err := saveItem(it, filepath.Join(dir, it.fileName())); err != nil {
			return fmt.Errorf("%s: %w", it.Name, err)
		}
		args = append(args, "--attach", "./"+it.fileName()+"#"+alt(it.Caption))
	}
	if err := os.WriteFile(filepath.Join(dir, "body.md"), []byte(withSection(t.Body, section)), 0o600); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, out, out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("gh pr edit --attach: %w", err)
	}
	return nil
}

func saveItem(it *prItem, file string) error {
	data := it.Data
	if data == nil {
		r, err := it.Open()
		if err != nil {
			return err
		}
		defer func() { _ = r.Close() }()
		if data, err = io.ReadAll(io.LimitReader(r, maxPRVideoBytes+1)); err != nil {
			return err
		}
	}
	return os.WriteFile(file, data, 0o600)
}
