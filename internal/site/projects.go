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
		Slug:    "rush",
		Name:    "rush",
		Tagline: "A sandbox flash sale: 400 seats, 2000 virtual buyers at once, no seat sold twice and nobody charged twice.",
		Status:  StatusLive,
		Stack:   []string{"Go", "PostgreSQL", "Raft", "conveyor", "settle"},
		Story: []string{
			"rush sells the seats of a fictional concert the moment a sale opens, when everyone arrives in the same second: play money, made-up events, no real tickets. It is there to solve the hard parts of that moment on a small scale: never selling a seat twice, giving a seat back when its payment never comes, a fair waiting room, a limit per buyer that two checkouts at once cannot get around, and paying through an outside payment provider without ever charging twice. That provider is settle, the other sandbox on this site: rush is its customer, through its public API and its signed webhooks, like any shop would be.",
			"When a sale opens, every buyer gets a number in a waiting room kept in Postgres, and throttle lets them in at a fixed rate, oldest number first, with a signed entry that expires. Seats are accounts in the same Raft ledger settle keeps its money in: holding a seat is a pending transfer, selling it posts the transfer, giving it back voids it. A seat holds one unit, so a second hold is refused by the ledger itself, and an order's seats are held in one batch, so an order is always sold or given back whole.",
			"Each checkout is a saga on conveyor: hold the seats, create the payment at settle under an idempotency key derived from the order, wait for settle's webhook or ask settle, then sell the seats and sign the tickets. If the reservation runs out first, the seats go back, and a payment that arrives late is refunded. A reconciliation compares rush's orders, the ledger and settle's payments, fixes what is safe to fix and reports the rest. When a sale closes it is reconciled one last time and its accounts are removed from the ledger.",
			"Start a sale and 2000 virtual buyers race you for 400 seats. Wait in line, pick seats and pay, or break things on the way: kill the ledger's leader in the middle of the sale (settle's payments stall too, it is the same cluster), break the webhook receiver so rush has to ask settle, make the bank time out, send the same checkout twice, or walk away from a hold and watch the seats come back. At the end, seats sold equal payments kept equal tickets issued, and nothing is sold or charged twice.",
		},
		Highlights: []string{
			"Seats as accounts in a Raft ledger: overselling is refused by the ledger, tested in quorum's deterministic simulator",
			"A waiting room in Postgres: gapless numbers, a fixed rate let in oldest first, signed entries that expire",
			"Checkout as a conveyor saga with compensations, tested with a crash before and after every step",
			"A real customer of settle: idempotent payments, signed webhooks, asking settle when a webhook never comes",
			"Reconciliation of orders, ledger and payments that fixes what is safe: leaked holds, missing tickets, late payments",
			"Live demo: 2000 virtual buyers, kill the ledger's leader mid-sale, break webhooks, send a checkout twice",
		},
		DemoURL: "https://rush.easlkad.live",
	},
	{
		Slug:    "settle",
		Name:    "settle",
		Tagline: "A sandbox payment API built on my own engines: no double charges and no lost money, whatever you break.",
		Status:  StatusLive,
		Stack:   []string{"Go", "PostgreSQL", "Raft", "conveyor", "relay"},
		Story: []string{
			"settle is a small payment API in a sandbox: play money, no cards, no real payments. It is there to solve the hard parts behind real payment APIs on a small scale: idempotent requests, a charge whose outcome is unknown because the bank never answered, undoing a payment that failed halfway, a double-entry ledger, reliable webhooks and reconciliation. And it runs on the other projects on this site, each doing the job it was built for.",
			"A request comes in through the gateway, which limits every API key with throttle. settle stores the Idempotency-Key in the same transaction as the request's effects, so a repeated request gets the same answer and two sent at once are processed once. A confirmed payment becomes a saga on conveyor: hold the amount in the ledger, charge the sandbox bank, capture the hold. If a step fails for good, the steps already done are undone in reverse. When the bank does not answer, the saga asks the bank what happened under the same reference before it tries again, so a lost answer never turns into a second charge.",
			"Balances live only in the ledger: a state machine of my own on quorum's Raft core, in a three-node cluster of its own. It has accounts, pending transfers that are posted or voided, transfer IDs that make every write idempotent, and invariants checked after every command: debits equal credits, and no balance goes below zero. It is tested in quorum's deterministic simulator under crashes, partitions and message loss, with a linearizability checker. Payment events go out through relay as signed webhooks to a receiver inside settle. A reconciliation job on conveyor compares the payments, the ledger and the bank's own records, fixes what is safe to fix and reports the rest. pulse watches the API and every ledger node.",
			"In the panel you get a session with its own test key and play money. Send requests from the console, each one also shown as curl, and repeat one with the same key. Then break things: make the bank time out, kill the ledger's leader in the middle of a payment, send the same request twice at once, or break your webhook receiver and watch the retries. After each one the ledger still sums to zero, nothing is charged twice and the reconciliation comes back clean.",
		},
		Highlights: []string{
			"Idempotency keys stored with the effects in one transaction; a concurrent duplicate waits and gets the same answer",
			"Payments and refunds as conveyor sagas with compensations, tested with a crash before and after every step",
			"Bank timeouts with an unknown outcome resolved by an idempotent status lookup: no double charges",
			"Double-entry ledger on Raft: pending, post and void, idempotent transfer IDs, invariants checked under simulated faults",
			"Signed webhooks through relay, and a reconciliation that fixes what is safe and reports the rest",
			"Live demo: kill the ledger's leader mid-payment, time out the bank, send a request twice",
		},
		DemoURL: "https://settle.easlkad.live",
	},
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
		Slug:    "relay",
		Name:    "relay",
		Tagline: "Webhook delivery that survives slow, failing and misconfigured receivers.",
		Status:  StatusLive,
		Stack:   []string{"Go", "PostgreSQL", "conveyor", "htmx"},
		Story: []string{
			"Sending a webhook is one HTTP request. Delivering it reliably is harder: the receiver can be slow, down or broken, and the event must not be lost, must be provably from you, and must be safe to receive twice. relay is the service behind that, in the style of the webhooks Stripe and GitHub send.",
			"An event is stored and fanned out to every subscribed endpoint in one transaction, as jobs in conveyor, my Postgres job queue. Every attempt is its own job: it signs the body with HMAC-SHA256 (Standard Webhooks), records the status, duration and response, and in the same transaction schedules the next attempt with exponential backoff and jitter, or dead-letters the delivery. A circuit breaker stops hammering an endpoint that keeps failing and lets a single probe test it again.",
			"Delivery is at least once and in no particular order, and it says so: receivers deduplicate by the message id. Idempotency keys keep a retried publish from creating a second event, secret rotation signs with both secrets during the switch, and a dead delivery can be resent with a fresh retry budget.",
			"In the demo one event goes to five receivers running next to relay, each failing in its own way: one is healthy, one fails half the time, one is slower than the timeout, one is down for ten seconds and one expects a different secret. The event page shows all five timelines live. Nothing is sent outside the server and visitors cannot enter URLs.",
		},
		Highlights: []string{
			"Event, deliveries and their jobs commit in one transaction",
			"Every attempt recorded: status, duration, error, response",
			"Standard Webhooks signatures, receiver-side verify package with a replay window",
			"Circuit breaker with a single half-open probe, idempotency keys, secret rotation, manual resend",
			"Live demo: send one event and watch five receivers fail and recover",
		},
		DemoURL: "https://relay.easlkad.live",
	},
	{
		Slug:    "throttle",
		Name:    "throttle",
		Tagline: "Five rate limiting algorithms behind one Go interface, in memory, Postgres or Redis.",
		Status:  StatusLive,
		Stack:   []string{"Go", "PostgreSQL", "Redis", "Lua"},
		Story: []string{
			"Every API needs a rate limiter, and the algorithm decides who gets hurt: whether a burst passes, whether a client can double the limit across a window boundary, how much memory each key costs. throttle is a Go library with five of them behind one interface, so the choice is a line of code and the trade-offs can be measured.",
			"Token bucket, leaky bucket, fixed window, sliding window log and sliding window counter are each a pure step function over a small state: given the state, the time and the request, they return the new state and the decision, with Retry-After. A store keeps that state per key. The in-memory store is sharded; the Postgres store does the whole read-decide-write in one INSERT … ON CONFLICT statement, and the Redis store in one Lua script, so instances sharing a limit cannot race each other.",
			"All stores run the same conformance tests against a fake clock, and the distributed ones are also tested with several instances hammering one key on real Postgres and Redis. The net/http middleware sends the RateLimit headers, answers 429 with Retry-After, reads the client IP from a proxy header only when the proxy is trusted, and lets requests through if the store is down unless told to fail closed.",
			"In the demo you send the same requests to all five limiters at once and watch each one's state and decisions on a shared timeline: a burst, a steady stream above the limit, or a burst just before and just after a window boundary, where the fixed window lets twice the limit through and the others hold. The page itself is protected by throttle's middleware.",
		},
		Highlights: []string{
			"Five algorithms as pure step functions, one interface, Retry-After for every denial",
			"Postgres store: one atomic SQL statement; Redis store: one Lua script",
			"Same conformance tests for every store, fake clock, race tests with concurrent instances",
			"net/http middleware: RateLimit headers, 429, trusted proxy IPs, fail-open or fail-closed",
			"Live demo: send bursts and streams to all five and see where they disagree",
		},
		DemoURL: "https://throttle.easlkad.live",
	},
	{
		Slug:    "quorum",
		Name:    "quorum",
		Tagline: "A Raft key-value store written from the paper, without a Raft library, tested with a deterministic simulation.",
		Status:  StatusLive,
		Stack:   []string{"Go", "Raft"},
		Story: []string{
			"Raft is how etcd, Consul and CockroachDB keep several copies of their data in agreement while machines crash and networks split. quorum implements it from the paper: leader election with randomized timeouts, log replication with the commit rule that survives the paper's Figure 8 scenario, persisted terms and votes, log compaction with snapshots and InstallSnapshot, and on top a key-value store with exactly-once writes and linearizable reads through ReadIndex.",
			"The consensus core is a pure state machine with no goroutines, clocks or sockets, so the same code runs in a deterministic simulator and behind real HTTP. The simulator drives timeouts, message delays, drops, duplicates, crashes and partitions from one seed and checks Raft's safety properties after every event; key-value histories recorded under those faults go through a linearizability checker written for this project. Any failure replays from its seed. Thousands of seeds pass, and deliberately broken variants of the code are caught.",
			"A real node writes a checksummed write-ahead log, synced before any message leaves, and keeps the latest snapshot in a file replaced atomically; on restart it cuts off a torn tail and refuses anything else that is damaged. Each node here runs in its own container with its own volume, under a supervisor that can kill it and bring it back from disk.",
			"In the demo you watch three nodes and every message between them, write and read keys, kill the leader and see another one elected while your data stays, or cut a node off the network and watch it fall behind and catch up. The kill and cut buttons are shared by every visitor and rest 30 seconds after each use.",
		},
		Highlights: []string{
			"Raft from the paper: elections, replication, persistence, snapshots and InstallSnapshot",
			"Deterministic simulation: one seed replays any failure, safety invariants checked after every event",
			"Linearizability checker (Wing & Gong with Lowe's memoization) over histories recorded under faults",
			"Checksummed write-ahead log and atomic snapshot files, recovery tested at every byte of a torn write",
			"Live demo: kill the leader or cut a node off and watch the cluster recover",
		},
		DemoURL: "https://quorum.easlkad.live",
	},
	{
		Slug:    "gateway",
		Name:    "gateway",
		Tagline: "The reverse proxy in front of every demo on this site: rate limits, circuit breakers and a live traffic page.",
		Status:  StatusLive,
		Stack:   []string{"Go", "net/http", "Prometheus"},
		Story: []string{
			"Every request to this site and its demos passes through one small Go reverse proxy before it reaches them. It routes by Host, enforces each route's methods, body size and timeout, removes hop-by-hop headers, keeps the upstreams' own headers from leaking out, and believes a client IP or X-Forwarded header only from a trusted proxy. Server-sent event streams pass through unbuffered, and on shutdown the gateway ends them first so the remaining requests can finish.",
			"Rate limits come from throttle, my rate limiting library: a loose limit per client address over everything, and policies per route where one is needed, answered with 429, RateLimit headers and Retry-After. Each demo has a circuit breaker that watches connection failures and timeouts in a sliding window and probes the demo's health endpoint on its own; when it opens, visitors get a themed 503 at once instead of waiting on a dead backend, and one request at a time decides when to close it again.",
			"Every request is logged as one JSON line with its route, path template, status, duration and the limit or breaker decision. Client addresses never reach the log: they are replaced by a keyed hash whose key lives in memory only and changes every day. Prometheus metrics are on a separate admin port that nothing routes to.",
			"The traffic page shows the last five minutes of every route: requests per second by outcome, p50 and p95 latency, 429s and each breaker's state. You can fire a burst at the gateway's own echo route to run into your own 429, or break a canary upstream inside the gateway and watch its breaker open, probe and close. Neither touches a real demo.",
		},
		Highlights: []string{
			"Standard library reverse proxy: Host routing, header hygiene, trusted proxies, request IDs, streaming",
			"Rate limits per client and per route from throttle, with RateLimit headers and Retry-After",
			"Circuit breaker per upstream: passive failure ratio and active health checks, tested with a fake clock",
			"JSON access log without client IPs, Prometheus metrics on an admin port",
			"Live demo: watch the site's traffic, hit your own 429 and trip a breaker",
		},
		DemoURL: "https://gateway.easlkad.live",
	},
	{
		Slug:    "pulse",
		Name:    "pulse",
		Tagline: "The status page of this site: scheduled checks, uptime history and incidents that announce themselves.",
		Status:  StatusLive,
		Stack:   []string{"Go", "PostgreSQL", "conveyor", "relay"},
		Story: []string{
			"pulse checks every demo on this site from inside the lab network, twice: through the gateway, the way visitors reach it, and directly, past the gateway. When the first fails and the second does not, the page says so, and the problem is on the gateway path. HTTP checks never follow redirects, never use a proxy and report errors from a fixed vocabulary, so the public page cannot leak an address.",
			"The checks are durable periodic jobs on conveyor, my Postgres job queue: one process is elected to schedule them, and after a crash it catches up. A burst of caught-up runs collapses into a single check, because each run first claims the target in the database. Single results are kept for 48 hours, then rolled up into hourly rows with a latency histogram, from which uptime and p50/p95 are computed for any window up to 90 days.",
			"Each result runs an incident state machine in the same transaction: a few failed checks in a row open an incident, a few passing ones close it, and slow checks make a demo degraded instead of down. Every change writes a note and an outbox job in that transaction, and the job publishes the note to relay, my webhook delivery service. relay signs it and delivers it back to pulse, which checks the signature and shows the delivery next to the note.",
			"The canary is a small upstream inside the gateway. Break it from the page and you can watch the whole cycle: the incident opens, relay delivers the signed notification, the canary heals and the incident closes. No real demo is touched.",
		},
		Highlights: []string{
			"Checks scheduled as durable conveyor jobs, catch-up bursts collapsed by a claim in the database",
			"Incident state machine with hysteresis and a degraded state, tested over every sequence",
			"Transactional outbox: the result, the incident and the notification job commit together",
			"Notifications delivered through relay as signed webhooks, the delivery verified and shown",
			"Hourly rollups with latency histograms, 90-day uptime bars",
			"Live demo: break the canary and watch an incident open, get announced and close",
		},
		DemoURL: "https://status.easlkad.live",
	},
	{
		Slug:    "showcase",
		Name:    "this site",
		Tagline: "A small Go server on my home server, isolated from everything else on it.",
		Status:  StatusLive,
		Stack:   []string{"Go", "Docker", "Coolify", "Traefik", "Cloudflare Tunnel"},
		Story: []string{
			"The site itself is part of the portfolio. It is a Go standard library server with embedded templates and no external dependencies, built into a distroless image and deployed with Coolify.",
			"It runs on a home server next to private services, so isolation is not optional. Requests arrive through a Cloudflare Tunnel, Traefik and the gateway; the container sits on its own internal Docker network with CPU and memory limits and cannot open a connection to the home network, the host or the internet.",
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
