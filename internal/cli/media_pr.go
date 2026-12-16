package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
)

// artifactNameRE is GitHub's rule for a pull request artifact's name.
var artifactNameRE = regexp.MustCompile(`^[\p{L}\p{N}]([\p{L}\p{N}\p{M} ._-]{0,229}[\p{L}\p{N}\p{M}])?$`)

func checkArtifactName(n string) error {
	if !artifactNameRE.MatchString(n) || strings.Trim(n, "0123456789") == "" {
		return fmt.Errorf("artifact name %q isn't allowed: letters, numbers, spaces, . - _, starting with a letter or number, not only digits, at most 231 characters", n)
	}
	return nil
}

// prOptions are media pr's flags.
type prOptions struct {
	artifact, summary        string
	groups, pairs            []string // NAME=item,item and before,after
	gallery, dryRun, recheck bool
	description              bool // the description even with the preview on
}

// selectItems are the named media (newest of a name), or with none named
// every screenshot, recording and note, the newest of each name, oldest
// first.
func selectItems(all []api.MediaItem, names []string, claims map[string]string) ([]*prItem, error) {
	var picked []api.MediaItem
	if len(names) == 0 {
		seen := map[string]bool{}
		for _, it := range all { // newest first
			if (it.Kind == "screenshot" || it.Kind == "recording" || it.Kind == "note") && !seen[it.Name] && it.Meta.Entry == "" {
				seen[it.Name] = true
				picked = append(picked, it)
			}
		}
		slices.Reverse(picked)
		if len(picked) == 0 {
			return nil, errors.New("no screenshots, recordings or notes yet: see agentbox media list")
		}
	}
	for _, name := range names {
		i := slices.IndexFunc(all, func(it api.MediaItem) bool { return it.ID == name || it.Name == name })
		if i < 0 {
			return nil, fmt.Errorf("no media with id or name %q: see agentbox media list", name)
		}
		if all[i].Kind != "note" && all[i].Meta.Entry != "" {
			return nil, fmt.Errorf("%q is a directory: zip it, or use one screenshot of it", name)
		}
		picked = append(picked, all[i])
	}
	items := make([]*prItem, len(picked))
	for i, it := range picked {
		items[i] = newPRItem(it, claims)
	}
	return items, nil
}

// applyFlags puts --group's and --pair's choices on the items.
func applyFlags(items []*prItem, groups, pairs []string) error {
	find := func(n string) *prItem {
		for _, it := range items {
			if it.ID == n || it.Name == n {
				return it
			}
		}
		return nil
	}
	for _, g := range groups {
		name, list, ok := strings.Cut(g, "=")
		name = strings.TrimSpace(name)
		if !ok || name == "" || strings.TrimSpace(list) == "" {
			return fmt.Errorf(`--group %q: give it as "<group>=<media>,<media>"`, g)
		}
		for _, n := range strings.Split(list, ",") {
			it := find(strings.TrimSpace(n))
			if it == nil {
				return fmt.Errorf("--group %s: %q isn't among the media being shown", name, n)
			}
			it.Group = name
		}
	}
	for _, p := range pairs {
		bn, an, ok := strings.Cut(p, ",")
		b, a := find(strings.TrimSpace(bn)), find(strings.TrimSpace(an))
		if !ok || b == nil || a == nil {
			return fmt.Errorf(`--pair %q: give the before and the after, both among the media being shown, as "<before>,<after>"`, p)
		}
		name := nameSide.ReplaceAllString(b.Name, "")
		b.Pair, b.Side, a.Pair, a.Side = name, "before", name, "after"
	}
	return nil
}

// newMediaPRCmd puts media on the agent's pull request as artifacts: GitHub's
// Artifacts tab, in public preview since 15 December 2026.
func newMediaPRCmd(a *app) *cobra.Command {
	var o prOptions
	cmd := &cobra.Command{
		Use:   "pr [agent] [media...]",
		Short: "Show screenshots and recordings in the pull request's Artifacts tab",
		Long: `Lays out the named media (by name or id; newest of a name), or with none named every screenshot,
recording and note, on the pull request of the branch checked out here, in its Artifacts tab:

  - one artifact per group, a screen or flow, named <artifact>-<group>. Media is grouped by the
    --group it was saved with (media screenshot/record/add --group), or by --group here; media
    with none is in one default group. Before/after pairs sit side by side: the pair an item was
    saved in, a name ending in -before/-after, or --pair here. Each item is captioned with the
    --caption it was saved with, else the claims it proves, else its name in words, and says how it
    was made (--made, else guessed: the real app, preview fixtures or a real daemon). Recordings
    play, with their length.
  - a main artifact, <artifact>: the pull request's title, a line of what changed (--summary, else
    the description's first line), a table of the groups with a picture of each and a link to it,
    the commit, and how the media was made.
  - with --gallery, <artifact>-gallery, an HTML page with a before/after slider for each pair and
    every screenshot, pictures inlined.

Each is written by name, so a rerun replaces it, and a group's artifact is deleted when the group
is gone. Uploads use gh's login and the same endpoint as gh --attach: images up to 10 MiB (png,
jpg, gif, webp), videos up to 100 MiB (mp4, mov, webm). Something that can't be uploaded is named
with the reason, and in a warning.

It needs write access and the "Pull Request Artifacts" feature preview on the gh login. Without it
(GitHub answers 404 or 403 to listing the artifacts; remembered for this session, --recheck asks
again) the screenshots go into a section of the pull request's description instead, with gh pr
edit --attach, replaced on a rerun. --dry-run shows which, and what would be written, without
uploading or writing anything.`,
		Example: `  agentbox media pr
  agentbox media pr --group "Switcher=switcher-before,switcher-after,switcher-flow" settings
  agentbox media pr --pair old-menu,new-menu --gallery --dry-run`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkArtifactName(o.artifact); err != nil {
				return err
			}
			if len(o.artifact) > 160 {
				return errors.New("--artifact is longer than 160 characters: its groups' names add to it")
			}
			ref, names := splitRef(args, 0)
			c, err := a.scopedClient(cmd, ref)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			all, err := c.Media(ctx, ref)
			if err != nil {
				return err
			}
			claims := map[string]string{}
			if cs, err := c.Claims(ctx, ref); err == nil {
				for _, cl := range cs {
					claims[cl.ID] = cl.Text
				}
			}
			items, err := selectItems(all, names, claims)
			if err != nil {
				return err
			}
			if err := applyFlags(items, o.groups, o.pairs); err != nil {
				return err
			}
			for _, it := range items {
				id := it.ID
				it.Open = func() (io.ReadCloser, error) { return c.MediaFile(ctx, ref, id) }
			}
			dir := "."
			if ref != "" {
				ag, err := c.Agent(ctx, ref)
				if err != nil {
					return err
				}
				dir = ag.Worktree
			}
			t, err := ghTarget(ctx, dir)
			if err != nil {
				return err
			}
			return runMediaPR(ctx, t, items, o, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.artifact, "artifact", "agentbox-proof", "the main artifact's name; the groups' are <artifact>-<group>")
	f.StringVar(&o.summary, "summary", "", "one line of what changed, for the main artifact (default: the description's first line)")
	f.StringArrayVar(&o.groups, "group", nil, `put media in a group: "<group>=<media>,<media>"; repeat for more`)
	f.StringArrayVar(&o.pairs, "pair", nil, `pair two media as before and after: "<before>,<after>"; repeat for more`)
	f.BoolVar(&o.gallery, "gallery", false, "also write <artifact>-gallery, an HTML page with before/after sliders and every screenshot")
	f.BoolVar(&o.dryRun, "dry-run", false, "say whether the Artifacts tab is on, and print what would be written, without uploading or writing")
	f.BoolVar(&o.recheck, "recheck", false, "ask GitHub again whether the Artifacts preview is on, rather than this session's answer")
	f.BoolVar(&o.description, "description", false, "put the screenshots in the description, as when the Artifacts preview is off")
	return cmd
}

// runMediaPR writes the proof: artifacts with the preview, the description
// without it.
func runMediaPR(ctx context.Context, t prTarget, items []*prItem, o prOptions, out, errOut io.Writer) error {
	warn := func(m string) { _, _ = fmt.Fprintln(errOut, "warning: "+m) }
	state, existing, err := t.probe(ctx, o.recheck)
	if err != nil {
		return fmt.Errorf("checking for the Artifacts tab: %w", err)
	}
	if o.dryRun {
		_, _ = fmt.Fprintf(out, "Pull Request Artifacts preview for this gh login on %s/%s: %s\n", t.Owner, t.Repo, state)
	}
	for _, it := range items {
		if it.Err = it.uploadable(); it.Err != nil {
			warn(it.Name + ": " + it.Err.Error())
		}
	}
	groups := groupItems(items)
	doc := proofDoc{T: t, Summary: orDefault(o.summary, summaryLine(t.Body))}

	if !state.On || o.description {
		why := "the Artifacts preview is off for this gh login (" + state.Reason + ")"
		if state.On {
			why = "--description"
		}
		_, _ = fmt.Fprintf(out, "Putting the screenshots in the pull request's description with gh pr edit --attach, not the Artifacts tab: %s.\n", why)
		if o.dryRun {
			section, _ := describeSection(groups)
			_, _ = fmt.Fprintf(out, "\n%s\n", section)
			return nil
		}
		return t.describe(ctx, groups, out)
	}

	uploaded, uploadable := 0, 0
	for _, it := range items {
		if it.Kind == "note" || it.Err != nil {
			continue
		}
		uploadable++
		if o.dryRun {
			continue
		}
		data, err := readItem(it)
		if err == nil {
			it.Link, err = t.upload(ctx, data, it.fileName(), it.Mime)
		}
		if err != nil {
			it.Err = err
			warn(it.Name + ": " + err.Error())
			continue
		}
		if o.gallery && it.isImage() {
			it.Data = data
		}
		uploaded++
	}
	if !o.dryRun && uploadable+len(items) > 0 && uploaded == 0 && slices.ContainsFunc(items, func(it *prItem) bool { return it.Kind != "note" }) {
		return errors.New("nothing could be uploaded")
	}

	number := map[string]int{}
	for _, a := range existing {
		number[a.Name] = a.Number
	}
	main, galleryName := o.artifact, o.artifact+"-gallery"
	groupName := func(g *prGroup) string { return o.artifact + "-" + g.Slug }
	write := func(name, typ, body string) (int, error) {
		if o.dryRun {
			_, _ = fmt.Fprintf(out, "\n=== %s (%s, %d bytes)\n", name, typ, len(body))
			if typ == "generic" {
				_, _ = fmt.Fprintln(out, body)
			}
			return number[name], nil
		}
		n, created, err := t.put(ctx, name, typ, body, t.Head)
		if err != nil {
			return 0, fmt.Errorf("writing artifact %s: %w", name, err)
		}
		verb := "Updated"
		if created {
			verb = "Created"
		}
		where := ""
		if n > 0 {
			where = ": " + t.link(n)
		}
		_, _ = fmt.Fprintf(out, "%s %s%s\n", verb, name, where)
		return n, nil
	}

	// The groups link back to the main artifact, so it is made first when
	// it doesn't exist yet.
	if number[main] == 0 && !o.dryRun {
		if number[main], err = write(main, "generic", "# "+cell(orDefault(t.Title, "Proof"))+"\n\n_Being written…_\n"); err != nil {
			return err
		}
	}
	if n := number[main]; n > 0 {
		doc.MainLink = t.link(n)
	}
	sections := false
	keep := map[string]bool{main: true}
	for _, g := range groups {
		name := groupName(g)
		keep[name] = true
		if g.Number, err = write(name, "generic", doc.renderGroup(g)); err != nil {
			return err
		}
		if g.Number == 0 && !o.dryRun {
			sections = true
		}
	}
	if o.gallery {
		keep[galleryName] = true
		page, skipped := renderGallery(doc, groups)
		if skipped > 0 {
			warn(fmt.Sprintf("%d picture(s) left out of the gallery to keep it under %d MiB", skipped, galleryBudget>>20))
		}
		n, err := write(galleryName, "embedded_html", page)
		if err != nil {
			return err
		}
		if n > 0 {
			doc.Gallery = t.link(n)
		}
	}
	if _, err := write(main, "generic", doc.renderMain(groups, sections)); err != nil {
		return err
	}
	if sections {
		warn("GitHub gave no artifact numbers to link to, so the main artifact holds the groups as sections")
	}
	for _, a := range existing {
		if keep[a.Name] || !strings.HasPrefix(a.Name, o.artifact+"-") {
			continue
		}
		if o.dryRun {
			_, _ = fmt.Fprintf(out, "\nWould delete %s: its group is gone\n", a.Name)
			continue
		}
		switch err := t.del(ctx, a.Name); {
		case err == nil:
			_, _ = fmt.Fprintf(out, "Deleted %s: its group is gone\n", a.Name)
		case statusOf(err) == 404: // someone else's of that name
		default:
			warn("deleting " + a.Name + ": " + err.Error())
		}
	}
	return nil
}

func readItem(it *prItem) ([]byte, error) {
	r, err := it.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	return io.ReadAll(io.LimitReader(r, maxPRVideoBytes+1))
}
