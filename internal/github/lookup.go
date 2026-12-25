package github

import (
	"context"
	"fmt"
	"strings"
	"time"

	"agentbox/internal/forge"
)

const lookupQuery = `query($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) { issueOrPullRequest(number: $number) {
    __typename
    ... on Issue { number title state url author { login } }
    ... on PullRequest { number title state isDraft url author { login }
      commits(last: 1) { nodes { commit { statusCheckRollup { state } } } } }
  } }
}`

// Lookup reads what a number names, a pull request with its checks or an
// issue, in one request. GitHub numbers the two together, so what the caller
// took it for doesn't matter.
func (c Client) Lookup(ctx context.Context, repo Repo, number int, _ bool) (forge.Reference, error) {
	var out struct {
		Data struct {
			Repository *struct {
				Item *struct {
					Type   string `json:"__typename"`
					Number int    `json:"number"`
					Title  string `json:"title"`
					State  string `json:"state"`
					Draft  bool   `json:"isDraft"`
					URL    string `json:"url"`
					Author *struct {
						Login string `json:"login"`
					} `json:"author"`
					Commits struct {
						Nodes []struct {
							Commit struct {
								Rollup *struct {
									State string `json:"state"`
								} `json:"statusCheckRollup"`
							} `json:"commit"`
						} `json:"nodes"`
					} `json:"commits"`
				} `json:"issueOrPullRequest"`
			} `json:"repository"`
		} `json:"data"`
		Errors []struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if _, err := c.graphQL(ctx, map[string]any{
		"query":     lookupQuery,
		"variables": map[string]any{"owner": repo.Owner, "name": repo.Name, "number": number},
	}, &out); err != nil {
		return forge.Reference{}, err
	}
	for _, e := range out.Errors {
		if e.Type == "RATE_LIMITED" {
			return forge.Reference{}, &RateLimitError{Until: time.Now().Add(time.Hour), Message: e.Message}
		}
	}
	// A token that may not read checks gets the rest, with an error beside it.
	if out.Data.Repository == nil || out.Data.Repository.Item == nil {
		msg := fmt.Sprintf("no pull request or issue #%d in %s", number, repo)
		if len(out.Errors) > 0 {
			msg = out.Errors[0].Message
		}
		return forge.Reference{}, fmt.Errorf("%w: %s", ErrNoAccess, msg)
	}
	item := out.Data.Repository.Item
	ref := forge.Reference{
		IsPull: item.Type == "PullRequest", Number: item.Number, Title: item.Title,
		State: strings.ToLower(item.State), Draft: item.Draft, URL: item.URL,
	}
	if item.Author != nil {
		ref.Author = item.Author.Login
	}
	if n := item.Commits.Nodes; len(n) > 0 && n[0].Commit.Rollup != nil {
		ref.Checks = rollupWord(n[0].Commit.Rollup.State)
	}
	return ref, nil
}
