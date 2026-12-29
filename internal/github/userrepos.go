package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// UserRepo is a repository the token's account can reach (UserRepos,
// UserReposPage).
type UserRepo struct {
	FullName    string    `json:"full_name"`
	Description string    `json:"description"`
	Private     bool      `json:"private"`
	Archived    bool      `json:"archived"`
	PushedAt    time.Time `json:"pushed_at"`
	CloneURL    string    `json:"clone_url"`
	Permissions struct {
		Push bool `json:"push"`
	} `json:"permissions"`
}

// UserReposPage is one page of the repositories an account reaches, and what
// GitHub said beside them.
type UserReposPage struct {
	Repos []UserRepo
	// Last is the number of the last page.
	Last int
	// SSOOrgs are the ids of the organisations GitHub left out because the
	// token isn't authorised for their single sign-on.
	SSOOrgs []int64
	// OAuthClient is the client id of the OAuth app the token is from, ""
	// for a personal token. An organisation may hide its private repositories
	// from an app it hasn't approved, which GitHub never mentions.
	OAuthClient string
}

const (
	userReposPageSize = 100
	// userRepoPages is how many pages UserRepos reads: the repositories
	// someone works on are the recently pushed ones.
	userRepoPages = 3
)

type unkeptKey struct{}

// withoutKeeping has a read's answer not kept for a conditional request
// later: a page of repositories is 600 KB and moves with every push, so
// keeping an account's would only push pull requests out of that cache.
func withoutKeeping(ctx context.Context) context.Context {
	return context.WithValue(ctx, unkeptKey{}, true)
}

func unkeptOf(ctx context.Context) bool {
	unkept, _ := ctx.Value(unkeptKey{}).(bool)
	return unkept
}

// UserReposPage reads one page, from 1, of the repositories the token's
// account owns, collaborates on or reaches through an organisation, most
// recently pushed first, those it can only read included.
func (c Client) UserReposPage(ctx context.Context, page int) (UserReposPage, error) {
	path := fmt.Sprintf("/user/repos?affiliation=owner,collaborator,organization_member&sort=pushed&per_page=%d&page=%d", userReposPageSize, page)
	data, header, err := c.send(withoutKeeping(ctx), http.MethodGet, path, nil)
	if err != nil {
		return UserReposPage{}, err
	}
	out := UserReposPage{Last: lastPage(header.Get("Link"), page), SSOOrgs: ssoOrgs(header.Get("X-GitHub-SSO")), OAuthClient: header.Get("X-OAuth-Client-Id")}
	return out, json.Unmarshal(data, &out.Repos)
}

// UserRepos lists the repositories the token's account can push to among its
// most recently pushed ones: what someone might make their first project of.
func (c Client) UserRepos(ctx context.Context) ([]UserRepo, error) {
	var out []UserRepo
	for page := 1; page <= userRepoPages; page++ {
		got, err := c.UserReposPage(ctx, page)
		if err != nil {
			return nil, err
		}
		for _, r := range got.Repos {
			if r.Permissions.Push {
				out = append(out, r)
			}
		}
		if page >= got.Last {
			break
		}
	}
	return out, nil
}

// LoginOf is the login of the user or organisation with an id.
func (c Client) LoginOf(ctx context.Context, id int64) (string, error) {
	var who struct {
		Login string `json:"login"`
	}
	err := c.get(ctx, fmt.Sprintf("/user/%d", id), &who)
	return who.Login, err
}

var linkLast = regexp.MustCompile(`<([^>]+)>;\s*rel="last"`)

// lastPage reads the last page's number from a Link header, which the last
// page itself, and a list of one page, come without.
func lastPage(link string, page int) int {
	m := linkLast.FindStringSubmatch(link)
	if m == nil {
		return page
	}
	u, err := url.Parse(m[1])
	if err != nil {
		return page
	}
	last, err := strconv.Atoi(u.Query().Get("page"))
	if err != nil {
		return page
	}
	return max(last, page)
}

// ssoOrgs reads X-GitHub-SSO on an answer some organisations were left out
// of: "partial-results; organizations=21955855,20582480".
func ssoOrgs(header string) []int64 {
	kind, rest, _ := strings.Cut(header, ";")
	if strings.TrimSpace(kind) != "partial-results" {
		return nil
	}
	_, list, _ := strings.Cut(rest, "organizations=")
	var out []int64
	for id := range strings.SplitSeq(list, ",") {
		if n, err := strconv.ParseInt(strings.TrimSpace(id), 10, 64); err == nil {
			out = append(out, n)
		}
	}
	return out
}
