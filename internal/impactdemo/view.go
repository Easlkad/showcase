package impactdemo

import (
	"fmt"
	"html/template"
	"net/url"
	"strings"
)

var funcs = template.FuncMap{
	"short": func(sha string) string {
		if len(sha) > 7 {
			return sha[:7]
		}
		return sha
	},
	"dict": func(kv ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	},
	"signed": func(n int) string {
		if n > 0 {
			return fmt.Sprintf("+%d", n)
		}
		return fmt.Sprint(n)
	},
}

// maxListed is how many functions a list shows; the JSON has them all.
const maxListed = 60

// reportView is a report prepared for the template: links built, call
// paths turned into names, long lists cut.
type reportView struct {
	R          *Report
	RepoURL    string
	PRURL      string
	BaseURL    string
	HeadURL    string
	CompareURL string

	Changed                    []fnView
	Direct                     []fnView
	Transitive                 []fnView
	MoreDirect, MoreTransitive int
	Endpoints                  []endpointView
	Workers                    []kindView
	Tests                      []kindView
	MoreTests                  int
}

type fnView struct {
	Name, Package, File string
	Line                int
	Link                string
	Change              string
	Distance            int
	Via                 []string // names on the call path after this function
}

type endpointView struct {
	Method, Path string
	Handler      fnView
}

type kindView struct {
	Fn   fnView
	Kind string
}

func newReportView(rec *Record) (*reportView, error) {
	r, err := ParseReport(rec.Report)
	if err != nil {
		return nil, err
	}
	t := rec.Target
	repo := "https://github.com/" + t.Owner + "/" + t.Repo
	v := &reportView{
		R:          r,
		RepoURL:    repo,
		BaseURL:    repo + "/commit/" + t.Base,
		HeadURL:    repo + "/commit/" + t.Head,
		CompareURL: repo + "/compare/" + t.Base + "..." + t.Head,
	}
	if t.PR > 0 {
		v.PRURL = fmt.Sprintf("%s/pull/%d", repo, t.PR)
	}

	names := map[string]string{}
	for _, list := range [][]Function{r.Changed, r.DirectImpact, r.TransitiveImpact} {
		for _, f := range list {
			names[f.ID] = f.Name
		}
	}
	fn := func(f Function) fnView {
		commit := t.Head
		if f.Change == "deleted" {
			commit = t.Base
		}
		fv := fnView{
			Name: f.Name, Package: f.Package, File: f.File, Line: f.Line,
			Change: f.Change, Distance: f.Distance,
			Link: fmt.Sprintf("%s/blob/%s/%s#L%d", repo, commit, escapePath(f.File), f.Line),
		}
		// Path runs from f (first) to the changed function (last).
		for i, id := range f.Path {
			if i == 0 {
				continue
			}
			name := names[id]
			if name == "" {
				name = id
			}
			fv.Via = append(fv.Via, name)
		}
		return fv
	}
	list := func(fs []Function) ([]fnView, int) {
		more := 0
		if len(fs) > maxListed {
			fs, more = fs[:maxListed], len(fs)-maxListed
		}
		out := make([]fnView, len(fs))
		for i, f := range fs {
			out[i] = fn(f)
		}
		return out, more
	}
	v.Changed, _ = list(r.Changed)
	v.Direct, v.MoreDirect = list(r.DirectImpact)
	v.Transitive, v.MoreTransitive = list(r.TransitiveImpact)
	for _, e := range r.Endpoints {
		v.Endpoints = append(v.Endpoints, endpointView{e.Method, e.Path, fn(e.Handler)})
	}
	for _, w := range r.Workers {
		v.Workers = append(v.Workers, kindView{fn(w.Function), w.Kind})
	}
	for i, tst := range r.Tests {
		if i == maxListed {
			v.MoreTests = len(r.Tests) - maxListed
			break
		}
		v.Tests = append(v.Tests, kindView{fn(tst.Function), tst.Kind})
	}
	return v, nil
}

func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}
