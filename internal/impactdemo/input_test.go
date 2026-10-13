package impactdemo

import "testing"

func TestParseInput(t *testing.T) {
	ok := []struct {
		link, base, head string
		want             Request
	}{
		{"https://github.com/miniflux/v2/pull/4526", "", "", Request{Owner: "miniflux", Repo: "v2", PR: 4526}},
		{"github.com/go-chi/chi/pull/1214/files", "", "", Request{Owner: "go-chi", Repo: "chi", PR: 1214}},
		{"  https://www.github.com/a/b/pull/1?diff=split#x  ", "", "", Request{Owner: "a", Repo: "b", PR: 1}},
		{"https://github.com/Easlkad/impact/compare/v0.1.0...v0.1.1", "", "", Request{Owner: "Easlkad", Repo: "impact", Base: "v0.1.0", Head: "v0.1.1"}},
		{"https://github.com/a/b/compare/main..feature/x", "", "", Request{Owner: "a", Repo: "b", Base: "main", Head: "feature/x"}},
		{"https://github.com/a/b.git", "abc1234", "main", Request{Owner: "a", Repo: "b", Base: "abc1234", Head: "main"}},
		{"https://github.com/a/b/tree/main", " v1 ", " v2 ", Request{Owner: "a", Repo: "b", Base: "v1", Head: "v2"}},
	}
	for _, c := range ok {
		got, err := ParseInput(c.link, c.base, c.head)
		if err != nil || got != c.want {
			t.Errorf("ParseInput(%q, %q, %q) = %+v, %v; want %+v", c.link, c.base, c.head, got, err, c.want)
		}
	}

	bad := []struct{ link, base, head string }{
		{"", "", ""},
		{"https://gitlab.com/a/b/pull/1", "", ""},
		{"https://github.com.evil.com/a/b/pull/1", "", ""},
		{"https://user@github.com/a/b/pull/1", "", ""},
		{"https://github.com:8443/a/b/pull/1", "", ""},
		{"ftp://github.com/a/b/pull/1", "", ""},
		{"file:///etc/passwd", "", ""},
		{"https://github.com/a", "", ""},
		{"https://github.com/a/b/pull/0", "", ""},
		{"https://github.com/a/b/pull/abc", "", ""},
		{"https://github.com/a/b/issues/1", "", ""},
		{"https://github.com/a/b", "", ""},
		{"https://github.com/a/b", "main", ""},
		{"https://github.com/a/b", "--upload-pack=x", "main"},
		{"https://github.com/a/b", "main", "a..b"},
		{"https://github.com/a/b", "main", "x y"},
		{"https://github.com/a/b/compare/main", "", ""},
		{"https://github.com/-a/b/pull/1", "", ""},
		{"https://github.com/a/../pull/1", "", ""},
		{"https://github.com/a/b%20c/pull/1", "", ""},
	}
	for _, c := range bad {
		if got, err := ParseInput(c.link, c.base, c.head); err == nil {
			t.Errorf("ParseInput(%q, %q, %q) = %+v, want an error", c.link, c.base, c.head, got)
		}
	}
}
