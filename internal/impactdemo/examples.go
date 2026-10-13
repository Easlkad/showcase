package impactdemo

// Example is a ready-made analysis on the start page. Its commits are
// pinned, so it costs no GitHub API calls and its report never changes.
type Example struct {
	Slug        string
	Title       string
	Description string // why it is an interesting report
	Target      Target
}

// Examples are analyzed on start if they are not stored yet, so a click
// opens a finished report. Each one shows a different side of the report.
var Examples = []Example{
	{
		Slug:        "miniflux-auth",
		Title:       "An auth fix that reaches two endpoints",
		Description: "A small security fix, but the call graph leads to POST /settings and PUT /v1/users/{userID}: critical risk, with the reasons listed.",
		Target: Target{
			Key: Key{
				Owner: "miniflux", Repo: "v2",
				Base: "589659ffc541ae2496871ef038f9856e8e956927",
				Head: "181d3faafa244d268157bc5dbe8f555a8a9590f7",
			},
			PR:      4526,
			Title:   "fix(auth): enforce DISABLE_LOCAL_AUTH on the API and password changes",
			BaseRef: "main",
			HeadRef: "fix/disable-local-auth-api",
		},
	},
	{
		Slug:        "caddy-reverseproxy",
		Title:       "A reverse proxy fix inside a goroutine",
		Description: "Three changed functions in Caddy's reverse proxy reach a background goroutine worker, and 42 tests exercise them.",
		Target: Target{
			Key: Key{
				Owner: "caddyserver", Repo: "caddy",
				Base: "401582cccfb3d1b6de382d48929e4070ef6663f2",
				Head: "18e93836c06ce5918383f0923c54173ab46a3e23",
			},
			PR:      8207,
			Title:   "reverseproxy: Don't drop read errors with unlimited buffers",
			BaseRef: "master",
			HeadRef: "fix-unlimited-buffers-read-error",
		},
	},
	{
		Slug:        "chi-clientip",
		Title:       "A wide change that stays contained",
		Description: "26 functions change in chi's middleware, yet almost nothing calls them from elsewhere: low risk, high confidence.",
		Target: Target{
			Key: Key{
				Owner: "go-chi", Repo: "chi",
				Base: "167e1e3bd039d060696b99c8da4e876ae04f42c1",
				Head: "deb7f1733a4a8a4e08d6026fb11e701677c723e3",
			},
			PR:      1214,
			Title:   "middleware: treat RemoteAddr as the rightmost hop in ClientIPFrom*",
			BaseRef: "master",
			HeadRef: "client-ip-trusted-peer",
		},
	},
	{
		Slug:        "impact-release",
		Title:       "impact on itself: a whole release",
		Description: "Two tags compared instead of a pull request: everything between impact v0.1.0 and v0.1.1, with 97 changed functions and 122 tests.",
		Target: Target{
			Key: Key{
				Owner: "Easlkad", Repo: "impact",
				Base: "f2363a7e380c8187e39b4bf2eafe38a138371752",
				Head: "96393c101a79a75e556d3c549e6a1dc82452c77d",
			},
			BaseRef: "v0.1.0",
			HeadRef: "v0.1.1",
		},
	},
}
