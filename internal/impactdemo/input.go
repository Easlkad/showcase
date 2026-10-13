package impactdemo

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Request is what a visitor asked to analyze, before it is resolved to
// commits: a pull request, or two refs of a repository.
type Request struct {
	Owner, Repo string
	PR          int    // 0 when Base and Head are set
	Base, Head  string // branch, tag or commit; only sent to the GitHub API
}

func (r Request) String() string {
	if r.PR > 0 {
		return fmt.Sprintf("%s/%s#%d", r.Owner, r.Repo, r.PR)
	}
	return fmt.Sprintf("%s/%s %s...%s", r.Owner, r.Repo, r.Base, r.Head)
}

var (
	ownerRE = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	repoRE  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	refRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$`)
)

// errInput is shown to the visitor as is.
type errInput string

func (e errInput) Error() string { return string(e) }

const inputHelp = "Paste a GitHub pull request link (https://github.com/owner/repo/pull/123), a compare link (https://github.com/owner/repo/compare/main...feature), or a repository link with two commits."

// ParseInput reads a pull request URL, a compare URL, or a repository URL
// with base and head refs given separately.
func ParseInput(link, base, head string) (Request, error) {
	link = strings.TrimSpace(link)
	base, head = strings.TrimSpace(base), strings.TrimSpace(head)
	if link == "" {
		return Request{}, errInput(inputHelp)
	}
	if len(link) > 500 {
		return Request{}, errInput("That link is too long.")
	}
	if !strings.Contains(link, "://") {
		link = "https://" + link
	}
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return Request{}, errInput(inputHelp)
	}
	if h := strings.ToLower(u.Hostname()); h != "github.com" && h != "www.github.com" {
		return Request{}, errInput("Only public repositories on github.com are supported.")
	}
	if u.Port() != "" || u.User != nil {
		return Request{}, errInput(inputHelp)
	}

	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 {
		return Request{}, errInput(inputHelp)
	}
	r := Request{Owner: parts[0], Repo: strings.TrimSuffix(parts[1], ".git")}
	if !ownerRE.MatchString(r.Owner) || !repoRE.MatchString(r.Repo) || r.Repo == "." || r.Repo == ".." {
		return Request{}, errInput("That does not look like a GitHub repository link.")
	}

	rest := parts[2:]
	switch {
	case len(rest) >= 2 && (rest[0] == "pull" || rest[0] == "pulls"):
		// Also accepts .../pull/123/files and .../pull/123/commits.
		n, err := strconv.Atoi(rest[1])
		if err != nil || n <= 0 || n > 1e9 {
			return Request{}, errInput("That pull request number is not valid.")
		}
		r.PR = n
		return r, nil

	case len(rest) >= 2 && rest[0] == "compare":
		spec := strings.Join(rest[1:], "/")
		b, h, ok := strings.Cut(spec, "...")
		if !ok {
			b, h, ok = strings.Cut(spec, "..")
		}
		if !ok {
			return Request{}, errInput("A compare link looks like https://github.com/owner/repo/compare/main...feature.")
		}
		base, head = b, h

	case len(rest) > 0 && rest[0] != "tree":
		return Request{}, errInput(inputHelp)
	}

	if base == "" || head == "" {
		return Request{}, errInput("For a repository link, enter both a base and a head commit, branch or tag.")
	}
	for _, ref := range []string{base, head} {
		if !refRE.MatchString(ref) || strings.Contains(ref, "..") || strings.HasSuffix(ref, "/") {
			return Request{}, errInput(fmt.Sprintf("%q is not a valid branch, tag or commit.", truncate(ref, 60)))
		}
	}
	r.Base, r.Head = base, head
	return r, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

var shaRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

func validSHA(s string) error {
	if !shaRE.MatchString(s) {
		return errors.New("not a full commit hash")
	}
	return nil
}
