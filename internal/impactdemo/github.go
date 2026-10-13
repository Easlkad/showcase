package impactdemo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Key identifies an analysis: a repository and two commits. The same key
// always gives the same report, so it is the cache key.
type Key struct {
	Owner, Repo string // as GitHub spells them
	Base, Head  string // full commit hashes; Base is the merge base
}

// Target is a resolved request: the commits to analyze and what to show
// about them.
type Target struct {
	Key
	PR      int    `json:",omitempty"`
	Title   string `json:",omitempty"` // pull request title
	BaseRef string // what the visitor gave, or the PR's base branch
	HeadRef string
}

// GitHub resolves requests with the REST API. It never sees git traffic.
type GitHub struct {
	BaseURL string // default https://api.github.com
	Token   string // optional; raises the rate limit from 60 to 5000 an hour
	HTTP    *http.Client
	// MaxRepoKB rejects repositories whose reported size is larger. The
	// size covers the whole history, so it overestimates what a two-commit
	// fetch downloads.
	MaxRepoKB int
}

// Resolve turns a request into a Target pinned to full commit hashes.
func (g *GitHub) Resolve(ctx context.Context, req Request) (Target, error) {
	var repo struct {
		FullName string `json:"full_name"`
		Private  bool   `json:"private"`
		Size     int    `json:"size"` // KB
	}
	if err := g.get(ctx, fmt.Sprintf("/repos/%s/%s", req.Owner, req.Repo), &repo); err != nil {
		return Target{}, err
	}
	owner, name, ok := strings.Cut(repo.FullName, "/")
	if repo.Private || !ok {
		return Target{}, errNotFound
	}
	if g.MaxRepoKB > 0 && repo.Size > g.MaxRepoKB {
		return Target{}, errInput(fmt.Sprintf("This repository is too large for the demo (%d MB, the limit is %d MB).", repo.Size/1024, g.MaxRepoKB/1024))
	}
	t := Target{Key: Key{Owner: owner, Repo: name}, PR: req.PR, BaseRef: req.Base, HeadRef: req.Head}
	base, head := req.Base, req.Head

	if req.PR > 0 {
		var pr struct {
			Title string `json:"title"`
			Base  struct {
				Ref string `json:"ref"`
				SHA string `json:"sha"`
			} `json:"base"`
			Head struct {
				Ref string `json:"ref"`
				SHA string `json:"sha"`
			} `json:"head"`
		}
		if err := g.get(ctx, fmt.Sprintf("/repos/%s/%s/pulls/%d", owner, name, req.PR), &pr); err != nil {
			return Target{}, err
		}
		t.Title, t.BaseRef, t.HeadRef = pr.Title, pr.Base.Ref, pr.Head.Ref
		// base.sha is the base branch as of the PR's last update. Comparing
		// from it, not from the branch today, keeps merged PRs meaningful:
		// once merged, the branch contains the head and the diff is empty.
		base, head = pr.Base.SHA, pr.Head.SHA
	}

	var cmp struct {
		MergeBase struct {
			SHA string `json:"sha"`
		} `json:"merge_base_commit"`
		Status string `json:"status"`
	}
	// per_page=1 keeps the response small: only the merge base is needed.
	path := fmt.Sprintf("/repos/%s/%s/compare/%s...%s?per_page=1", owner, name, url.PathEscape(base), url.PathEscape(head))
	if err := g.get(ctx, path, &cmp); err != nil {
		if errors.Is(err, errNotFound) {
			return Target{}, errInput("GitHub could not find one of those commits, branches or tags.")
		}
		return Target{}, err
	}
	t.Base, t.Head = cmp.MergeBase.SHA, head
	if validSHA(head) != nil {
		// A branch, tag or short hash: the compare response does not name
		// the head commit, so ask for it.
		sha, err := g.fetch(ctx, fmt.Sprintf("/repos/%s/%s/commits/%s", owner, name, url.PathEscape(head)), "application/vnd.github.sha")
		if err != nil {
			return Target{}, err
		}
		t.Head = strings.TrimSpace(string(sha))
	}
	if validSHA(t.Base) != nil || validSHA(t.Head) != nil {
		return Target{}, errors.New("github: unexpected commit hash in response")
	}
	if t.Base == t.Head {
		return Target{}, errInput("There is nothing to compare: the head has no commits that the base does not have.")
	}
	return t, nil
}

var (
	errNotFound  = errInput("GitHub has no public repository or pull request at that link.")
	errRateLimit = errInput("The demo has used up its GitHub API allowance for now. Try one of the examples, or come back in a while.")
)

// maxAPIResponse bounds what is read from one API response. A compare
// response lists up to 300 changed files with their patches.
const maxAPIResponse = 16 << 20

func (g *GitHub) get(ctx context.Context, path string, v any) error {
	body, err := g.fetch(ctx, path, "application/vnd.github+json")
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("github: %s: %w", path, err)
	}
	return nil
}

func (g *GitHub) fetch(ctx context.Context, path, accept string) ([]byte, error) {
	base := g.BaseURL
	if base == "" {
		base = "https://api.github.com"
	}
	client := g.HTTP
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "impact-demo (lab.easlkad.live)")
	if g.Token != "" {
		req.Header.Set("Authorization", "Bearer "+g.Token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github: %w", err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusUnavailableForLegalReasons:
		return nil, errNotFound
	case resp.StatusCode == http.StatusTooManyRequests,
		resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0":
		return nil, errRateLimit
	case resp.StatusCode == http.StatusUnprocessableEntity:
		return nil, errInput("GitHub cannot compare those commits.")
	default:
		return nil, fmt.Errorf("github: %s: %s", path, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIResponse+1))
	if err != nil {
		return nil, fmt.Errorf("github: %s: %w", path, err)
	}
	if len(body) > maxAPIResponse {
		return nil, errInput("GitHub's answer for this comparison is too large for the demo.")
	}
	return body, nil
}
