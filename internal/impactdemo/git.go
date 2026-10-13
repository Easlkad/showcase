package impactdemo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Limits bound what one analysis may cost.
type Limits struct {
	FetchTime   time.Duration // git fetch
	FetchBytes  int64         // size of the repository on disk after fetching
	Files       int           // files in either commit
	GoFiles     int           // .go files in either commit
	GoBytes     int64         // total size of .go files in either commit
	AnalyzeTime time.Duration // impact analyze
	ReportBytes int64         // JSON report
}

// DefaultLimits keep one analysis well under a minute and a few hundred MB.
var DefaultLimits = Limits{
	FetchTime:   30 * time.Second,
	FetchBytes:  150 << 20,
	Files:       20000,
	GoFiles:     5000,
	GoBytes:     40 << 20,
	AnalyzeTime: 30 * time.Second,
	ReportBytes: 32 << 20,
}

// Git runs git with a locked-down environment. Only full commit hashes that
// came back from the GitHub API reach its command line.
type Git struct {
	Path string // git binary, default "git"
	// Protocols allowed for the remote, default "https". Tests add "file".
	Protocols string
	// Env is added to the environment, e.g. HTTPS_PROXY.
	Env []string
}

func (g *Git) env(home string) []string {
	protocols := g.Protocols
	if protocols == "" {
		protocols = "https"
	}
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_ALLOW_PROTOCOL=" + protocols,
		"GIT_ASKPASS=",
		"GIT_LFS_SKIP_SMUDGE=1",
	}
	if v := os.Getenv("SYSTEMROOT"); v != "" { // git on Windows needs it
		env = append(env, "SYSTEMROOT="+v)
	}
	return append(env, g.Env...)
}

func (g *Git) run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	path := g.Path
	if path == "" {
		path = "git"
	}
	cmd := exec.CommandContext(ctx, path, append([]string{"-C", dir}, args...)...)
	cmd.Env = g.env(filepath.Dir(dir))
	isolate(cmd)
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	out := &limitedBuffer{max: maxGitOutput, buf: &stdout}
	cmd.Stdout, cmd.Stderr = out, &limitedBuffer{max: 16 << 10, buf: &stderr}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	if out.overflow {
		return nil, errGitOutput
	}
	return stdout.Bytes(), nil
}

// maxGitOutput bounds the output of one git command; ls-tree of the largest
// tree the limits allow is a few MB.
const maxGitOutput = 16 << 20

var (
	errGitOutput    = errInput("The repository has too many files for the demo.")
	errFetchTooBig  = errInput("The repository is too large for the demo: the download was stopped.")
	errFetchTooSlow = errInput("Downloading the repository took too long, so it was stopped.")
)

// Fetch creates a repository in dir holding only the given commits (no
// history, no checkout: impact reads files from git objects). A watchdog
// stops the download when dir grows past the limit.
func (g *Git) Fetch(ctx context.Context, dir, remote string, shas []string, lim Limits) error {
	for _, s := range shas {
		if err := validSHA(s); err != nil {
			return fmt.Errorf("fetch %q: %w", s, err)
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if _, err := g.run(ctx, dir, "init", "-q"); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, lim.FetchTime)
	defer cancel()
	var tooBig atomic.Bool
	done := make(chan struct{})
	defer close(done)
	go func() {
		tick := time.NewTicker(200 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				if dirSize(dir) > lim.FetchBytes {
					tooBig.Store(true)
					cancel()
					return
				}
			}
		}
	}()

	args := []string{
		"-c", "protocol.version=2",
		"-c", "fetch.recurseSubmodules=false",
		"-c", "http.lowSpeedLimit=10000", "-c", "http.lowSpeedTime=10",
		"fetch", "-q", "--depth=1", "--no-tags", "--no-write-fetch-head", remote,
	}
	_, err := g.run(ctx, dir, append(args, shas...)...)
	switch {
	case tooBig.Load() || (err == nil && dirSize(dir) > lim.FetchBytes):
		return errFetchTooBig
	case errors.Is(err, context.DeadlineExceeded):
		return errFetchTooSlow
	}
	return err
}

func dirSize(dir string) int64 {
	var n int64
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}

// TreeStats counts what a commit holds.
type TreeStats struct {
	Files, GoFiles int
	GoBytes        int64
}

// Stats reads the file list of commit from the fetched objects.
func (g *Git) Stats(ctx context.Context, dir, commit string) (TreeStats, error) {
	if err := validSHA(commit); err != nil {
		return TreeStats{}, err
	}
	out, err := g.run(ctx, dir, "ls-tree", "-r", "-l", "-z", "--full-tree", commit)
	if err != nil {
		return TreeStats{}, err
	}
	var s TreeStats
	// Each entry: "<mode> <type> <object> <size>\t<path>\x00".
	for _, entry := range bytes.Split(out, []byte{0}) {
		meta, path, ok := bytes.Cut(entry, []byte{'\t'})
		if !ok {
			continue
		}
		fields := strings.Fields(string(meta))
		if len(fields) != 4 || fields[1] != "blob" {
			continue
		}
		s.Files++
		if analyzed(string(path)) {
			size, _ := strconv.ParseInt(fields[3], 10, 64)
			s.GoFiles++
			s.GoBytes += size
		}
	}
	return s, nil
}

// analyzed reports whether impact reads the file at path: a .go file
// outside vendor, testdata and directories starting with "." or "_" (the
// same rule as impact's Go analyzer, tests included).
func analyzed(path string) bool {
	elems := strings.Split(path, "/")
	for _, e := range elems[:len(elems)-1] {
		if e == "vendor" || e == "testdata" || strings.HasPrefix(e, ".") || strings.HasPrefix(e, "_") {
			return false
		}
	}
	base := elems[len(elems)-1]
	return strings.HasSuffix(base, ".go") && !strings.HasPrefix(base, ".") && !strings.HasPrefix(base, "_")
}

// Check returns a visitor-facing error when s exceeds the limits.
func (s TreeStats) Check(lim Limits) error {
	switch {
	case s.GoFiles == 0:
		return errInput("This commit has no Go files. impact analyzes Go code only.")
	case s.Files > lim.Files:
		return errInput(fmt.Sprintf("The repository has %d files; the demo stops at %d.", s.Files, lim.Files))
	case s.GoFiles > lim.GoFiles:
		return errInput(fmt.Sprintf("The repository has %d Go files; the demo stops at %d.", s.GoFiles, lim.GoFiles))
	case s.GoBytes > lim.GoBytes:
		return errInput(fmt.Sprintf("The repository has %d MB of Go code; the demo stops at %d MB.", s.GoBytes>>20, lim.GoBytes>>20))
	}
	return nil
}

// limitedBuffer keeps the first max bytes written and drops the rest.
type limitedBuffer struct {
	max      int
	buf      *bytes.Buffer
	overflow bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if room := l.max - l.buf.Len(); room > 0 {
		if len(p) > room {
			l.buf.Write(p[:room])
			l.overflow = true
		} else {
			l.buf.Write(p)
		}
	} else if len(p) > 0 {
		l.overflow = true
	}
	return len(p), nil
}
