package impactdemo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// fakeGitHub serves the API calls Resolve makes for the repository
// Owner/repo. Its commits map refs to hashes; mergeBase answers compare.
type fakeGitHub struct {
	private   bool
	sizeKB    int
	commits   map[string]string
	mergeBase string
	limited   bool
	prs       map[int][2]string // number -> base sha, head sha; 7 defaults to main, fix
	calls     int
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.calls++
	if f.limited {
		w.Header().Set("X-RateLimit-Remaining", "0")
		http.Error(w, "rate limited", http.StatusForbidden)
		return
	}
	p := r.URL.Path
	switch {
	case p == "/repos/owner/repo":
		fmt.Fprintf(w, `{"full_name":"Owner/repo","private":%v,"size":%d}`, f.private, f.sizeKB)
	case strings.HasPrefix(p, "/repos/Owner/repo/pulls/"):
		n, _ := strconv.Atoi(strings.TrimPrefix(p, "/repos/Owner/repo/pulls/"))
		pr, ok := f.prs[n]
		if !ok && n == 7 {
			pr, ok = [2]string{f.commits["main"], f.commits["fix"]}, true
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"title":"Fix it","base":{"ref":"main","sha":%q},"head":{"ref":"fix","sha":%q}}`, pr[0], pr[1])
	case strings.HasPrefix(p, "/repos/Owner/repo/compare/"):
		b, h, _ := strings.Cut(strings.TrimPrefix(p, "/repos/Owner/repo/compare/"), "...")
		if !f.known(b) || !f.known(h) {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"merge_base_commit":{"sha":%q},"status":"ahead"}`, f.mergeBase)
	case strings.HasPrefix(p, "/repos/Owner/repo/commits/"):
		ref := strings.TrimPrefix(p, "/repos/Owner/repo/commits/")
		if r.Header.Get("Accept") != "application/vnd.github.sha" || f.commits[ref] == "" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, f.commits[ref])
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeGitHub) known(ref string) bool {
	for _, pr := range f.prs {
		if pr[0] == ref || pr[1] == ref {
			return true
		}
	}
	if f.commits[ref] != "" {
		return true
	}
	for _, sha := range f.commits {
		if sha == ref {
			return true
		}
	}
	return false
}

func newFakeGitHub(t *testing.T, f *fakeGitHub) *GitHub {
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return &GitHub{BaseURL: srv.URL, MaxRepoKB: 1000}
}

func TestResolvePR(t *testing.T) {
	f := &fakeGitHub{commits: map[string]string{"main": sha('a'), "fix": sha('b')}, mergeBase: sha('c')}
	gh := newFakeGitHub(t, f)
	got, err := gh.Resolve(context.Background(), Request{Owner: "owner", Repo: "repo", PR: 7})
	if err != nil {
		t.Fatal(err)
	}
	want := Target{Key: Key{Owner: "Owner", Repo: "repo", Base: sha('c'), Head: sha('b')}, PR: 7, Title: "Fix it", BaseRef: "main", HeadRef: "fix"}
	if got != want {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestResolveRefs(t *testing.T) {
	f := &fakeGitHub{commits: map[string]string{"v1": sha('a'), "v2": sha('b')}, mergeBase: sha('a')}
	gh := newFakeGitHub(t, f)
	got, err := gh.Resolve(context.Background(), Request{Owner: "owner", Repo: "repo", Base: "v1", Head: "v2"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Base != sha('a') || got.Head != sha('b') || got.BaseRef != "v1" || got.HeadRef != "v2" {
		t.Fatalf("got %+v", got)
	}
}

func TestResolveErrors(t *testing.T) {
	commits := map[string]string{"v1": sha('a'), "v2": sha('b')}
	tests := []struct {
		name string
		f    fakeGitHub
		req  Request
		want error
	}{
		{"unknown repo", fakeGitHub{commits: commits}, Request{Owner: "nobody", Repo: "x", PR: 1}, errNotFound},
		{"private", fakeGitHub{private: true, commits: commits}, Request{Owner: "owner", Repo: "repo", PR: 7}, errNotFound},
		{"rate limit", fakeGitHub{limited: true}, Request{Owner: "owner", Repo: "repo", PR: 7}, errRateLimit},
		{"too large", fakeGitHub{sizeKB: 5000, commits: commits}, Request{Owner: "owner", Repo: "repo", PR: 7}, nil},
		{"unknown ref", fakeGitHub{commits: commits, mergeBase: sha('a')}, Request{Owner: "owner", Repo: "repo", Base: "v1", Head: "nope"}, nil},
		{"nothing to compare", fakeGitHub{commits: commits, mergeBase: sha('b')}, Request{Owner: "owner", Repo: "repo", Base: "v1", Head: "v2"}, nil},
	}
	for _, tt := range tests {
		gh := newFakeGitHub(t, &tt.f)
		_, err := gh.Resolve(context.Background(), tt.req)
		var in errInput
		if !errors.As(err, &in) {
			t.Errorf("%s: err = %v, want a visitor-facing error", tt.name, err)
		}
		if tt.want != nil && !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.want)
		}
	}
}
