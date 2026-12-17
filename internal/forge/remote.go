package forge

import (
	"regexp"
	"strings"
)

// The URL forms git writes, as internal/github reads them: a remote with a
// scheme keeps its host after any embedded credentials and before any port;
// the scp-like form has no scheme and separates host from path with a colon.
var (
	remoteWithScheme = regexp.MustCompile(`^(?:https?|ssh|git)://(?:[^/@]*@)?([^/:]+)(?::\d+)?/(.+)$`)
	remoteSCPLike    = regexp.MustCompile(`^(?:[^/@]*@)?([^/:]+):(.+)$`)
)

// SplitRemote pulls the host and the repository's whole path out of a git
// remote URL: "gitlab.com" and "group/sub/app" for
// git@gitlab.com:group/sub/app.git. It doesn't decide what the host runs.
func SplitRemote(remote string) (host, path string, ok bool) {
	remote = strings.TrimSpace(remote)
	m := remoteWithScheme.FindStringSubmatch(remote)
	if m == nil {
		m = remoteSCPLike.FindStringSubmatch(remote)
	}
	if m == nil {
		return "", "", false
	}
	path = strings.Trim(strings.TrimPrefix(m[2], "/"), "/")
	path = strings.TrimSuffix(path, ".git")
	if !strings.Contains(path, "/") || strings.Contains(path, "//") {
		return "", "", false
	}
	return strings.ToLower(m[1]), path, true
}

// NestedRepo splits a path whose owner may be a group with subgroups, as on
// GitLab: everything before the last slash is the owner.
func NestedRepo(path string) Repo {
	i := strings.LastIndex(path, "/")
	return Repo{Owner: path[:i], Name: path[i+1:]}
}

// NormalizeHost is a host as AgentBox stores it: lower case, with no scheme,
// path or trailing slash, so "https://GitLab.example.com/" and
// "gitlab.example.com" are the same token's host. A port stays.
func NormalizeHost(host string) string {
	host = strings.TrimSpace(strings.ToLower(host))
	for _, prefix := range []string{"https://", "http://"} {
		host = strings.TrimPrefix(host, prefix)
	}
	if i := strings.IndexByte(host, '/'); i >= 0 {
		host = host[:i]
	}
	return host
}

// validHost is a host name, with an optional port: what may become a file
// name in the credentials directory.
var validHost = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?$`)

// ValidHost reports whether host (normalized) is a plain host name.
func ValidHost(host string) bool { return validHost.MatchString(host) && !strings.Contains(host, "..") }
