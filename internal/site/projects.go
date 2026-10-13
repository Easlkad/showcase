package site

// Status says how far a project is from being tried live on this site.
type Status string

const (
	StatusLive     Status = "live"
	StatusSoon     Status = "demo soon"
	StatusBuilding Status = "in development"
)

// Project is one entry on the showcase.
type Project struct {
	Slug    string
	Name    string
	Tagline string
	Status  Status
	Stack   []string
	// Story is the project page, one string per paragraph.
	Story []string
	// Highlights are short facts shown as a list under the story.
	Highlights []string
	RepoURL    string // empty for private repositories
	DemoURL    string // empty until the demo is live
}

// projects is the order shown on the home page.
var projects = []Project{
	{
		Slug:    "impact",
		Name:    "impact",
		Tagline: "Which Go code does this pull request really affect, and how risky is it?",
		Status:  StatusLive,
		Stack:   []string{"Go", "go/ast", "call graphs", "git"},
		Story: []string{
			"Reviewers see the lines a pull request changes, not the code that depends on them. impact reads a Go repository at two commits, finds the functions that were changed, added or deleted, and walks the call graph to list every function that reaches them, with the call path that explains why.",
			"It then tells you where the change matters (packages, net/http endpoints, goroutine workers, tests) and scores the risk and a separate confidence, factor by factor, so the number is never a black box.",
			"It is a single CLI with no server, database or account. It never modifies the repository and prints text for terminals, JSON for tools and Markdown for pull requests.",
		},
		Highlights: []string{
			"Analyzes a PR or any two commits: impact analyze . main HEAD --merge-base",
			"Explains every affected function with its call path",
			"Risk and confidence scores, each broken down into factors",
			"Live demo: paste a GitHub PR link and get the report in seconds",
		},
		RepoURL: "https://github.com/Easlkad/impact",
		DemoURL: "https://impact.easlkad.live",
	},
	{
		Slug:    "conveyor",
		Name:    "conveyor",
		Tagline: "A background job queue for Go, built on Postgres.",
		Status:  StatusLive,
		Stack:   []string{"Go", "PostgreSQL", "LISTEN/NOTIFY"},
		Story: []string{
			"Most Go services already run on Postgres, so a separate broker is one more thing to operate. conveyor keeps jobs in the same database and can enqueue them in the same transaction as the business change, so a job exists exactly when the data it is about exists.",
			"Workers are registered with typed arguments. Jobs have independent queues, priorities, concurrency limits, retries with discard, scheduling, unique jobs and cancellation. Leases with heartbeats and a rescuer bring back jobs from workers that died.",
			"On this site conveyor runs the impact analyses, with a public read-only dashboard and a rate-limited \"kill a worker\" button so you can watch demo jobs survive a real process crash. Analyses run in a separate worker.",
		},
		Highlights: []string{
			"Transactional enqueue: the job commits or rolls back with your data",
			"Lease, heartbeat and rescuer: no job is lost when a worker dies",
			"LISTEN/NOTIFY wakes workers without polling delays",
		},
		DemoURL: "https://conveyor.easlkad.live",
	},
	{
		Slug:    "jobradar",
		Name:    "jobradar",
		Tagline: "Finds remote Go and backend jobs I can apply to from Türkiye and explains the fit.",
		Status:  StatusLive,
		Stack:   []string{"Go", "SQLite", "html/template", "htmx"},
		Story: []string{
			"Remote job boards are full of postings that are only open to one country. jobradar collects postings from 65+ company boards and public feeds, keeps the remote ones that match a profile, and decides for each one whether it can be applied to from Türkiye, showing the reason.",
			"Cheap rules come first: they decide about 97% of postings for free, and only the unclear rest goes to an LLM. Fit against the CV is scored 0 to 100 with matched and missing skills, and a tailored one-page CV and cover letter draft is one click away.",
			"It never applies, logs in or scrapes: it only reads public APIs and feeds.",
			"The demo here is jobradar itself in a read-only mode, on fictional postings and a fictional candidate. Eligibility, fit scores and two tailored CVs were produced once by its real pipeline and frozen into the binary, so the page makes no LLM calls, fetches nothing and holds no personal data.",
		},
		Highlights: []string{
			"Rules first, LLM only for the hard ~3%",
			"Every eligibility decision shows its reason",
			"Fit scores are batched and cached",
			"Live demo: browse the matches, the reasons and a tailored CV with every change listed",
		},
		DemoURL: "https://jobradar.easlkad.live",
	},
	{
		Slug:    "showcase",
		Name:    "this site",
		Tagline: "A small Go server on my home server, isolated from everything else on it.",
		Status:  StatusLive,
		Stack:   []string{"Go", "Docker", "Coolify", "Traefik", "Cloudflare Tunnel"},
		Story: []string{
			"The site itself is part of the portfolio. It is a Go standard library server with embedded templates and no external dependencies, built into a distroless image and deployed with Coolify.",
			"It runs on a home server next to private services, so isolation is not optional. Requests arrive through a Cloudflare Tunnel and Traefik; the container sits on its own internal Docker network with CPU and memory limits and cannot open a connection to the home network, the host or the internet.",
			"That claim is tested, not assumed: the binary has a -netcheck mode that tries to reach the router, the host's ports and the internet from inside the running container and fails if anything answers.",
			"The impact demo has to download from GitHub, so it gets exactly one way out: a small CONNECT proxy, also written in Go, that opens TLS tunnels to github.com and api.github.com only. It resolves names itself and refuses any address that is not public, so a DNS answer pointing at the home network goes nowhere.",
		},
		Highlights: []string{
			"Go standard library only, templates embedded in the binary",
			"Internal Docker network: no route out of the container",
			"Built-in isolation self-test: showcase -netcheck",
			"Allowlist egress proxy: github.com only, public IPs only, size and time limits per tunnel",
		},
		RepoURL: "https://github.com/Easlkad/showcase",
	},
}

func findProject(list []Project, slug string) (Project, bool) {
	for _, p := range list {
		if p.Slug == slug {
			return p, true
		}
	}
	return Project{}, false
}
