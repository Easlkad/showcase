package impactdemo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Impact runs the impact CLI. The demo uses impact only through its JSON
// output, so switching to a library later changes this file alone.
type Impact struct {
	Path string // impact binary, default "impact"
	// MemLimit is passed as GOMEMLIMIT (e.g. "300MiB") so the analyzer's
	// garbage collector works harder before the container limit is hit.
	MemLimit string
	// Env is added to impact's minimal environment.
	Env []string
}

// SchemaVersion is the version of impact's JSON report this demo reads.
const SchemaVersion = 1

var (
	errAnalyzeTooSlow = errInput("The analysis took too long, so it was stopped.")
	errReportTooBig   = errInput("The report for this change is too large for the demo.")
)

// Analyze runs "impact analyze" on two commits of the repository in dir
// and returns the JSON report.
func (im *Impact) Analyze(ctx context.Context, dir string, k Key, lim Limits) (json.RawMessage, error) {
	path := im.Path
	if path == "" {
		path = "impact"
	}
	ctx, cancel := context.WithTimeout(ctx, lim.AnalyzeTime)
	defer cancel()

	cmd := exec.CommandContext(ctx, path, "analyze", "--format", "json", dir, k.Base, k.Head)
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + filepath.Dir(dir),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
		// impact only reads local objects; no protocol is needed.
		"GIT_ALLOW_PROTOCOL=none",
	}
	if v := os.Getenv("SYSTEMROOT"); v != "" {
		cmd.Env = append(cmd.Env, "SYSTEMROOT="+v)
	}
	if im.MemLimit != "" {
		cmd.Env = append(cmd.Env, "GOMEMLIMIT="+im.MemLimit)
	}
	cmd.Env = append(cmd.Env, im.Env...)
	isolate(cmd)
	cmd.WaitDelay = 2 * time.Second

	var stdout, stderr bytes.Buffer
	out := &limitedBuffer{max: int(lim.ReportBytes), buf: &stdout}
	cmd.Stdout, cmd.Stderr = out, &limitedBuffer{max: 16 << 10, buf: &stderr}
	err := cmd.Run()
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, errAnalyzeTooSlow
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		return nil, fmt.Errorf("impact analyze: %w: %s", err, lastLine(stderr.String()))
	case out.overflow:
		return nil, errReportTooBig
	}

	var head struct {
		SchemaVersion int `json:"schemaVersion"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &head); err != nil {
		return nil, fmt.Errorf("impact analyze: reading the report: %w", err)
	}
	if head.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("impact analyze: report schema %d, the demo reads %d", head.SchemaVersion, SchemaVersion)
	}
	return json.RawMessage(stdout.Bytes()), nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	return s
}

// Report is the part of impact's JSON report (schema 1) the pages show.
type Report struct {
	SchemaVersion int `json:"schemaVersion"`
	Tool          struct {
		Version string `json:"version"`
	} `json:"tool"`
	ChangedFiles []struct {
		Path    string `json:"path"`
		OldPath string `json:"oldPath"`
		Status  string `json:"status"`
	} `json:"changedFiles"`
	Changed          []Function `json:"changed"`
	DirectImpact     []Function `json:"directImpact"`
	TransitiveImpact []Function `json:"transitiveImpact"`
	Packages         []struct {
		ID         string `json:"id"`
		Dir        string `json:"dir"`
		Changed    int    `json:"changed"`
		Direct     int    `json:"direct"`
		Transitive int    `json:"transitive"`
	} `json:"packages"`
	Endpoints []struct {
		Method  string   `json:"method"`
		Path    string   `json:"path"`
		Handler Function `json:"handler"`
	} `json:"endpoints"`
	Workers []struct {
		Function
		Kind string `json:"kind"`
	} `json:"workers"`
	Tests []struct {
		Function
		Kind string `json:"kind"`
	} `json:"tests"`
	Warnings []string `json:"warnings"`
	Summary  struct {
		ChangedFiles     int `json:"changedFiles"`
		Changed          int `json:"changed"`
		DirectImpact     int `json:"directImpact"`
		TransitiveImpact int `json:"transitiveImpact"`
		Packages         int `json:"packages"`
		Endpoints        int `json:"endpoints"`
		Workers          int `json:"workers"`
		Tests            int `json:"tests"`
	} `json:"summary"`
	Risk       Score `json:"risk"`
	Confidence Score `json:"confidence"`
}

// Function is a changed or impacted function.
type Function struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Package  string   `json:"package"`
	File     string   `json:"file"`
	Line     int      `json:"line"`
	Impact   string   `json:"impact"`
	Distance int      `json:"distance"`
	Change   string   `json:"change"`
	Path     []string `json:"path"`
}

// Score is the risk or the confidence.
type Score struct {
	Value   int    `json:"value"`
	Level   string `json:"level"`
	Factors []struct {
		Name   string `json:"name"`
		Delta  int    `json:"delta"`
		Reason string `json:"reason"`
	} `json:"factors"`
}

// ParseReport decodes a report returned by Analyze.
func ParseReport(raw json.RawMessage) (*Report, error) {
	var r Report
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	if r.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("report schema %d, want %d", r.SchemaVersion, SchemaVersion)
	}
	return &r, nil
}
