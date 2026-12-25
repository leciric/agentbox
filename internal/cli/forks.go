package cli

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
)

// newForksCmd shows a project's pull requests from forks, and changes which
// the user trusts.
func newForksCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "forks <project> [allow <number>|disallow <number>|always <login>|remove <login>]",
		Short: "Which pull requests from forks a project's agents may trust",
		Long: `Shows a project's open pull requests from forks, and changes which you trust.

A pull request from a fork is code and text from somebody you may not know. An
agent made for one starts without the project's secrets, env files, connectors,
GitHub access and memory, can't commit, and has none of the files that tools
load by themselves in its folder, until you allow the pull request:

  allow <number>    this one, at the commit it is at: a later push isn't allowed
  disallow <number> take that back, for agents made from then on
  always <login>    every pull request this GitHub user opens from a fork of
                    their own, now and later
  remove <login>    take them off that list

People are kept by GitHub's account number, so whoever takes a renamed login
isn't trusted. An agent already made stays as it was made: code may have run in
its machine.`,
		Args: cobra.RangeArgs(1, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 2 {
				return fmt.Errorf("use allow <number>, disallow <number>, always <login> or remove <login>")
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			ctx, project, out := cmd.Context(), args[0], cmd.OutOrStdout()
			if len(args) == 1 {
				pulls, err := c.ProjectPullRequests(ctx, project)
				if err != nil {
					return err
				}
				authors, err := c.ForkAuthors(ctx, project)
				if err != nil {
					return err
				}
				printForks(out, project, pulls.PullRequests, authors)
				return nil
			}
			switch args[1] {
			case "allow", "disallow":
				n, err := strconv.Atoi(strings.TrimLeft(args[2], "#!"))
				if err != nil || n <= 0 {
					return fmt.Errorf("%q isn't a pull request's number", args[2])
				}
				if args[1] == "disallow" {
					if _, err := c.DisallowForkPull(ctx, project, n); err != nil {
						return err
					}
					_, _ = fmt.Fprintf(out, "Pull request #%d isn't allowed any more. Agents already made for it keep what they have.\n", n)
					return nil
				}
				pr, err := c.PullRequestDetail(ctx, project, n)
				if err != nil {
					return err
				}
				if _, err := c.AllowForkPull(ctx, project, n, pr.HeadSHA); err != nil {
					return err
				}
				_, _ = fmt.Fprintf(out, "Allowed pull request #%d at %.7s, by @%s: %s\nThe next agent made for it has the project's access.\n", n, pr.HeadSHA, pr.Author, pr.Title)
				return nil
			case "always", "remove":
				authors, err := c.ForkAuthors(ctx, project)
				if err != nil {
					return err
				}
				login := strings.TrimPrefix(args[2], "@")
				if args[1] == "always" {
					authors, err = c.AddForkAuthor(ctx, project, login)
				} else {
					var id int64
					for _, u := range authors.Users {
						if strings.EqualFold(u.Login, login) {
							id = u.ID
						}
					}
					if id == 0 {
						return fmt.Errorf("%s isn't listed in %s", login, project)
					}
					authors, err = c.RemoveForkAuthor(ctx, project, id)
				}
				if err != nil {
					return err
				}
				printForkAuthors(out, authors)
				return nil
			}
			return fmt.Errorf("use allow <number>, disallow <number>, always <login> or remove <login>")
		},
	}
}

func printForks(out io.Writer, project string, pulls []api.PullRequest, authors api.ForkAuthors) {
	n := 0
	for _, pr := range pulls {
		if pr.From == nil || pr.State != "open" {
			continue
		}
		n++
		repo := pr.From.Repo
		if repo == "" {
			repo = "a fork"
		}
		_, _ = fmt.Fprintf(out, "#%d %s\n  %s, by @%s (account %d): %s\n", pr.Number, pr.Title, repo, pr.Author, pr.From.AuthorID, forkTrustWords(*pr.From))
	}
	if n == 0 {
		_, _ = fmt.Fprintf(out, "%s has no open pull request from a fork.\n", project)
	}
	printForkAuthors(out, authors)
}

func forkTrustWords(f api.PullFork) string {
	switch {
	case f.Trust == api.ForkOwn:
		return "yours"
	case f.Trust == api.ForkAuthor:
		return "its author is always allowed"
	case f.Trust == api.ForkAllowed:
		return "allowed, at this commit"
	case f.Moved:
		return "not allowed: it was pushed to since you allowed it"
	}
	return "not allowed"
}

func printForkAuthors(out io.Writer, authors api.ForkAuthors) {
	if authors.Problem != "" {
		_, _ = fmt.Fprintln(out, authors.Problem)
		return
	}
	if len(authors.Users) == 0 {
		_, _ = fmt.Fprintln(out, "Nobody's pull requests are always allowed.")
		return
	}
	_, _ = fmt.Fprintln(out, "Always allowed, from forks of their own:")
	for _, u := range authors.Users {
		_, _ = fmt.Fprintf(out, "  @%s (GitHub account %d), since %s\n", u.Login, u.ID, u.AddedAt.Local().Format("2 Jan 2006 15:04"))
	}
}
