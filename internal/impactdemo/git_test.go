package impactdemo

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// testRepo is a local repository with two commits, served over file://.
type testRepo struct {
	dir        string
	base, head string
}

func (r testRepo) remote() string { return "file://" + filepath.ToSlash(r.dir) }

func gitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newTestRepo(t *testing.T) testRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	gitCmd(t, dir, "init", "-q")
	write := func(name, content string) {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/m\n\ngo 1.22\n")
	write("main.go", "package main\n\nfunc main() { helper() }\n\nfunc helper() {}\n")
	write("vendor/x/x.go", "package x\n")
	write("README.md", "hi\n")
	gitCmd(t, dir, "add", ".")
	gitCmd(t, dir, "commit", "-q", "-m", "base")
	base := gitCmd(t, dir, "rev-parse", "HEAD")
	write("main.go", "package main\n\nfunc main() { helper() }\n\nfunc helper() { println(1) }\n")
	gitCmd(t, dir, "commit", "-q", "-am", "head")
	head := gitCmd(t, dir, "rev-parse", "HEAD")
	return testRepo{dir: dir, base: base, head: head}
}

func testGit() *Git { return &Git{Protocols: "file"} }

func TestFetchAndStats(t *testing.T) {
	repo := newTestRepo(t)
	g := testGit()
	dir := filepath.Join(t.TempDir(), "work")
	if err := g.Fetch(context.Background(), dir, repo.remote(), []string{repo.base, repo.head}, DefaultLimits); err != nil {
		t.Fatal(err)
	}
	st, err := g.Stats(context.Background(), dir, repo.head)
	if err != nil {
		t.Fatal(err)
	}
	// go.mod, main.go, README.md and the vendored file; only main.go is analyzed.
	if st.Files != 4 || st.GoFiles != 1 || st.GoBytes == 0 {
		t.Fatalf("stats = %+v", st)
	}
	if err := st.Check(DefaultLimits); err != nil {
		t.Fatal(err)
	}
	lim := DefaultLimits
	lim.Files = 3
	if err := st.Check(lim); err == nil {
		t.Error("file limit not enforced")
	}
	if err := (TreeStats{Files: 3}).Check(DefaultLimits); err == nil {
		t.Error("a tree without Go files should be refused")
	}
	// Nothing was checked out: only .git exists.
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != ".git" {
		t.Errorf("work dir holds %v", entries)
	}
}

func TestFetchSizeLimit(t *testing.T) {
	repo := newTestRepo(t)
	lim := DefaultLimits
	lim.FetchBytes = 1 // git init alone is larger
	err := testGit().Fetch(context.Background(), filepath.Join(t.TempDir(), "w"), repo.remote(), []string{repo.base, repo.head}, lim)
	if !errors.Is(err, errFetchTooBig) {
		t.Fatalf("err = %v, want errFetchTooBig", err)
	}
}

func TestFetchRefusesOtherProtocols(t *testing.T) {
	repo := newTestRepo(t)
	g := &Git{} // https only
	err := g.Fetch(context.Background(), filepath.Join(t.TempDir(), "w"), repo.remote(), []string{repo.head}, DefaultLimits)
	if err == nil {
		t.Fatal("file:// fetch should be refused when only https is allowed")
	}
}

func TestFetchRejectsNonHashes(t *testing.T) {
	err := testGit().Fetch(context.Background(), t.TempDir(), "file:///nowhere", []string{"--upload-pack=touch /tmp/x"}, DefaultLimits)
	if err == nil {
		t.Fatal("a non-hash ref reached git")
	}
}

func TestAnalyzed(t *testing.T) {
	yes := []string{"main.go", "a/b/c.go", "a/b_test.go"}
	no := []string{"README.md", "vendor/x.go", "a/testdata/x.go", ".github/x.go", "_old/x.go", "a/_x.go", "a/.x.go", "go.mod"}
	for _, p := range yes {
		if !analyzed(p) {
			t.Errorf("analyzed(%q) = false", p)
		}
	}
	for _, p := range no {
		if analyzed(p) {
			t.Errorf("analyzed(%q) = true", p)
		}
	}
}
