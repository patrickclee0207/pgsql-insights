// Command pgsi is the single pgsql-insights binary (R11.1): API, collector and
// embedded UI in one process.
//
// Subcommand surface (R3.1): serve | collect | api | version, plus R11.8's
// `config dump`, which prints the resolved config and exits without starting
// anything.
// Per spec §3.1 and IMPLEMENTATION.md D9 (A3-M1), v1 ships exactly one working
// role — serve. `collect` and `api` are reserved stubs that exit without doing
// work, so the v1.x --role=collect|serve split can land without breaking the
// CLI contract that Phase 0 freezes.
//
// Phase 1a wired the two subsystems `serve` actually runs: the discovery loop
// (internal/discovery, R1.1-R1.9) and the logger (internal/logx, R13.7). The
// flags below are those two packages' Config structs spelled as CLI flags —
// there is no third source of truth, and the flag set is the contract R11.8's
// precedence chain (CLI > PGSI_* env > ConfigMap > defaults) will read in
// Phase 2.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/syst-m/pgsql-insights/internal/api"
	"github.com/syst-m/pgsql-insights/internal/collector"
	"github.com/syst-m/pgsql-insights/internal/discovery"
	"github.com/syst-m/pgsql-insights/internal/kube"
	"github.com/syst-m/pgsql-insights/internal/logx"
	"github.com/syst-m/pgsql-insights/internal/metrics"
	"github.com/syst-m/pgsql-insights/internal/store"
	"github.com/syst-m/pgsql-insights/internal/version"
)

const usage = `pgsi — pgsql-insights (see requirements.md)

usage: pgsi <command> [flags]

commands:
  serve     run the API + collector + UI in one process (the v1 role, §3.1)
  enable    enable an extension on one cluster (R3.15, R12.8's gated mutation)
  collect   reserved: the collector role of the v1.x role split (D9) — no-op in v1
  api       reserved: the API-only role of the v1.x role split (D9) — no-op in v1
  version   print the build version and commit (R11.3)
  config    dump the resolved config for a set of serve flags (R11.8)

serve flags (run "pgsi serve -h" for the full set):
  --listen                      address the HTTP server binds (R8.7)         :8080
  --shutdown-timeout            graceful-shutdown drain budget (R13.8)       10s
  --auth                        none|token|kube-rbac-proxy (R8.8)            token
  --auth-metrics                auth for /metrics only (R8.9)                none
  --auth-token / --auth-token-file
                                bearer token, or the Secret file holding it  /etc/pgsi/auth/token
  --auth-metrics-token / --auth-metrics-token-file
                                R8.8's separate /metrics credential; falls    (unset)
                                back to --auth-token[-file] when unset
  --cors-allow-origin           CORS allow-list (R8.9); empty = same-origin  (none)
  --cors-allow-credentials      Access-Control-Allow-Credentials (R8.9)      false
  --cors-max-age                preflight cache lifetime (R8.9)              5m
  --allow-actions               mutations this process may perform (R12.8)   (none)
  --allow-analyze-write         run EXPLAIN ANALYZE on non-SELECTs (R3.10)   false
  --prometheus-url              Prometheus the R8.3 pair proxies PromQL to;  (unset)
                                empty serves the fixed catalogue only (R8.3)
  --metrics-api-url             R5.3's tier 2, the metrics.k8s.io API URL;   (unset)
                                empty leaves tier 2 unconfigured (R5.3)

  --discover                    run discovery in this process (D9's role      true
                                knob; --discover=false is the ` + "`api`" + ` role,
                                which serves an empty fleet and is still Ready)
  --namespaces                  comma-separated allow list (R1.1)             (all visible)
  --exclude-namespaces          comma-separated deny list (R1.1)              (none)
  --resync                      informer resync period (R1.1)                 30s
  --stale-grace                 post-deletion series grace (R1.9)             15m
  --credential-secret           R1.8's app-secret override (ns/name or name)  (unset)
  --credential-username/-password/-dbname
                                R1.8's single configured credential           (unset)

  --kubeconfig                  kubeconfig path (R1.7)                        $KUBECONFIG/~/.kube/config
  --kube-context                context within it (R1.7)                      (current)
  --api-server-url              explicit endpoint, bypassing the kubeconfig   (unset)
                                (R1.11's tunnelled cluster)
  --bearer-token / --client-cert / --client-key / --insecure-skip-verify
                                auth for --api-server-url (R1.11)             (unset)
  --use-proxy                   force pods/proxy for instance access (R1.7)   false
  --qps / --burst               client rate limit (25/50; the 5/10 client-go
                                default is tuned for one controller)
  --request-timeout             bound on one API request                      15s

  --log-level                   debug|info|warn|error (R13.7)                 info
  --log-field                   k=v structured field, repeatable; also accepts
                                R13.7's --log-field-<key>=<value> shape       (none)

enable flags (R3.15; declared on serve's set, the way config dump's are):
  --cluster                     cluster to act on, as namespace/name         (required)
  --dry-run                     print the offer and exit without patching      false

`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}

	switch os.Args[1] {
	case "serve":
		os.Exit(runServe(os.Args[2:]))
	case "enable":
		// R3.15 — pg_stat_statements enablement as a product flow
		// (`requirements.md:322`, implemented in cmd/pgsi/enable.go). The
		// extension name is positional there, so this one takes os.Args[2:]
		// apart before it parses anything.
		os.Exit(runEnable(os.Args[2:]))
	case "config":
		// R11.8 — resolve the chain and print it, without starting anything.
		// The flags it accepts are serve's, so `pgsi config dump --listen=:9`
		// answers "what would serve use", which is the question the requirement
		// says the dump is for.
		os.Exit(runConfig(os.Args[2:]))
	case "collect", "api":
		// Reserved for the v1.x role split (D9). Exiting 0 keeps scripts and
		// CI honest about the contract without pretending the split exists.
		// The knob that actually selects the split today is `serve --discover`
		// (see runServe): `pgsi api` stays a stub so the subcommand names
		// Phase 0 froze keep their documented behaviour.
		fmt.Printf("pgsi %s: v1 ships a single role (serve); %q is reserved for v1.x (IMPLEMENTATION.md D9)\n",
			os.Args[1], os.Args[1])
	case "version", "-v", "--version":
		fmt.Println(version.String())
	case "-h", "--help", "help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "pgsi: unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
}

// serveFlags is the `pgsi serve` flag set: the FlagSet itself plus a typed
// pointer to every flag's value.
//
// It exists so the flag set has exactly one enumeration. Before R11.8 the
// declarations lived inline in runServe, and the only way to hand the same set
// to the resolver was to rebuild it — and a rebuilt set is a second list of
// flag names, which is the third source of truth main.go's package doc promises
// does not exist. Embedding the FlagSet and naming each pointer as a field keeps
// every downstream `*listen` / `*resync` read working while making the
// constructor the single place a flag is declared, and it is what
// TestTableCoversEveryFlag compares the R11.8 table against.
//
// Field types mirror the flag constructors.
type serveFlags struct {
	*flag.FlagSet

	listen               *string
	shutdown             *time.Duration
	serveUI              *bool
	authMode             *string
	authMetrics          *string
	authToken            *string
	authTokenFile        *string
	authMetricsToken     *string
	authMetricsTokenFile *string
	corsOrigin           *string
	corsCreds            *bool
	corsMaxAge           *time.Duration
	prometheusURL        *string
	metricsAPIURL        *string
	logLevel             *string
	logField             logx.Fields
	discover             *bool
	namespaces           *string
	exclude              *string
	resync               *time.Duration
	staleGrace           *time.Duration
	credSecret           *string
	credUser             *string
	credPass             *string
	credDB               *string
	kubeconfig           *string
	kubeContext          *string
	apiServer            *string
	bearer               *string
	clientCert           *string
	clientKey            *string
	insecure             *bool
	useProxy             *bool
	qps                  *float64
	burst                *int
	reqTimeout           *time.Duration
	logSource            *string

	// R2.9 — the global scheduler budget. R2.1's per-cluster cap has no flag of
	// its own (its default of 4 is a constant the scheduler applies), but R2.9's
	// three do, because that requirement names each one by name and R11.8's dump
	// has to print what the scheduler was configured with. They are a separate
	// alignment group from the block above only so that adding a 24-character
	// field name does not re-pad thirty existing lines.
	maxConcurrentSQL         *int
	maxConcurrentHTTPScrapes *int
	schedulerQueueDepth      *int

	// R2.7 — the per-query statement_timeout the SQL collectors run under. One
	// field because R2.7 spells one value ("`statement_timeout` from config
	// (default 5 s)"); the 5 s it names is internal/collector/sql.go:49's
	// DefaultStatementTimeout, and this is the config half of that sentence —
	// sql.go's own docblock documents the constant and R2.7's row named this flag
	// as the thing that was missing. Its own alignment group for the same reason
	// the R2.9 block above has one: a new 16-character field name would otherwise
	// re-pad the R2.9 block's three.
	statementTimeout *time.Duration

	// R2.3's two halves, which the requirement spells in two shapes and so cannot
	// share one declaration. disableCollector is a declared flag: R2.3's
	// `--disable-collector=a,b` is a single static string whose value is the list.
	// intervals is a pre-scan product: `--interval.<collector>=` puts the
	// collector name inside the flag *name*, and the flag package cannot declare a
	// name it has to invent at runtime, so scanArgs lifts those entries out of
	// argv before Parse and this field holds what it found — the same reason
	// logField above carries logx's pre-scan result alongside its fs.Var.
	disableCollector *string
	intervals        map[string]time.Duration

	// store selects which store the process writes to: R11.6's two profiles,
	// §3.4:218's SQLite file and §3.4:219's ring buffers. Its group boundary here
	// is readability, not gofmt: at five characters it re-pads nothing, because
	// gofmt only re-pads a run when a name *longer* than that run's widest joins
	// it — which is the real reason the R2.9 trio above is separate (24 characters
	// against that block's 20) and the reason the sentence this one replaces, "a
	// five-character name joined to that block re-pads all three", was never true
	// of store.
	store *string

	// R3.13's two write-side flags (`requirements.md:320`), which the store has
	// had since Phase 3 and the CLI has not: internal/store/store.go:183 and
	// :164 declare RecordClientAddress and ApplicationTagSource on Config, and
	// openStoreFile is now the caller that fills them from these two pointers
	// rather than leaving both at their zero values on every SQLite open. A bool
	// and a string, not two bools, because R3.12 gives the application dimension
	// two sources and R3.13 has to name which one is recorded:
	// store.ValidApplicationTagSource is the gate on the value and
	// store.DefaultApplicationTagSource its default, both referenced here rather
	// than restated, so the flag's value set and the Config's cannot drift apart.
	recordClientAddress  *bool
	applicationTagSource *string

	// R3.10's --allow-analyze-write (`requirements.md:101`): whether EXPLAIN
	// ANALYZE may be run on a statement that is not a SELECT. R3.10 rules the
	// behaviour in one clause — "EXPLAIN ANALYZE is **never** run automatically
	// (it executes the statement); it is available on explicit user request, and
	// only for `SELECT`s unless --allow-analyze-write=true" — and this is the
	// only flag the spec names for it, so the flag is the setting's carrier and
	// false is the spec's own default: the quoted `=true` is the value that
	// lifts the SELECT-only restriction, and nothing in the row describes a
	// default where ANALYZE runs on writes.
	//
	// A plain *bool with a false default rather than the *bool-with-nil pattern
	// api.Config.ServeUI uses: that one is a pointer only because its default is
	// true and a plain bool's zero value would invert it. This flag's default is
	// false, so the zero value is the spec's answer and api.Config's plain bool
	// field needs no normalisation to express it.
	allowAnalyzeWrite *bool

	// R12.8's --allow-actions (`requirements.md:475`) and R3.15's --cluster and
	// --dry-run (`requirements.md:322`). All three are declared here rather than in
	// a per-command FlagSet because newServeFlags is the one place this binary
	// declares a flag — which is why runConfig calls it instead of declaring its own
	// subset, and why runEnable does too. Only Actions is read by serve: --cluster
	// and --dry-run are enable-only, so serve accepts and ignores them, the same
	// wart `config dump` accepts for every flag it dumps but does not act on.
	actions *string
	cluster *string
	dryRun  *bool
}

// prescan is everything argv holds that the serve FlagSet cannot declare.
//
// Go's flag package only accepts names it was told about, so the two flag
// families whose names get built at runtime have to be lifted out of argv before
// Parse runs: R13.7's `--log-field-<key>=<value>` set, which logx's scanner
// returns, and R2.3's `--interval.<collector>=<duration>` set, which
// collector.IntervalOverridesFromArgs returns. This is what the lift produces,
// plus the argument list left over for Parse.
//
// One type and one function because two commands have to agree about it. `serve`
// and `config dump` both read argv, and R11.8's claim for the dump is that it
// answers "what would serve use" — two commands each writing their own scanner
// calls is the bug that claim exists to catch, which is the same argument
// applyFlags' docblock makes about the ConfigMap layer. With one function here,
// the two call sites differ only in their error prefix.
type prescan struct {
	// logFields is R13.7's --log-field-* set.
	logFields logx.Fields
	// intervals is R2.3's --interval.<collector>= set.
	intervals map[string]time.Duration
	// rest is argv with both sets removed: the list to hand to flag.Parse.
	rest []string
}

// scanArgs runs both pre-scans, in one order, for both commands.
//
// The order between the two scanners does not matter — each strips only its own
// prefix, so logx's output is a valid input for the interval scanner and the
// reverse would do — but having *an* order does. It is the difference between one
// rule about argv and two that can drift apart.
func scanArgs(args []string) (prescan, error) {
	fields, afterFields, err := logx.FieldsFromArgs(args)
	if err != nil {
		return prescan{}, err
	}
	intervals, rest, err := collector.IntervalOverridesFromArgs(afterFields)
	if err != nil {
		return prescan{}, err
	}
	return prescan{logFields: fields, intervals: intervals, rest: rest}, nil
}

// newServeFlags declares every `pgsi serve` flag and returns them as one value.
//
// `pre` is the argv pre-scan, the two dynamic flag names lifted out before Parse
// (see prescan). Its logFields half seeds the --log-field flag's value so both
// R13.7 spellings accumulate into one set, exactly as runServe did before the
// extraction; its intervals half is stored on the struct for newRegistry, the
// only consumer, because there is no flag name to declare it under.
func newServeFlags(pre prescan) *serveFlags {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	sf := &serveFlags{FlagSet: fs}

	sf.listen = fs.String("listen", ":8080", "address the HTTP server binds (R8.7)")
	sf.shutdown = fs.Duration("shutdown-timeout", 0, "graceful-shutdown drain budget (R13.8); 0 selects 10s")
	sf.serveUI = fs.Bool("serve-ui", true, "serve the embedded SPA from this binary (R8.6); false is an API-only deployment")

	// --- R8.8 auth -------------------------------------------------------
	// The defaults are the requirement's own words: "Default `token` with a
	// bearer token from a Secret; `none` for lab", plus "--auth-metrics=none so
	// Prometheus need not hold a token". A bare `pgsi serve` therefore requires
	// a token and fails to start without one — see resolveAuth below.
	//
	// Which path each flag governs is R8.9's table (f08b6ac), not a detail:
	// --auth covers / and /api/v1/* and /debug/pprof/*; --auth-metrics covers
	// /metrics alone; /healthz and /readyz are never auth-gated under any value
	// of either flag, because kubelet's httpGet probe cannot present a bearer
	// token and a 401 on a probe is a pod that never becomes Ready.
	sf.authMode = fs.String("auth", string(api.DefaultAuthMode), "auth mode for /, /api/v1/* and /debug/pprof/*: none|token|kube-rbac-proxy (R8.8)")
	sf.authMetrics = fs.String("auth-metrics", string(api.AuthNone), "auth mode for /metrics only (R8.8/R8.9); /healthz and /readyz are never auth-gated. none lets Prometheus scrape without a token")
	sf.authToken = fs.String("auth-token", "", "bearer token for --auth=token; takes precedence over --auth-token-file")
	// The default is the path the chart mounts the Secret at, exported from
	// internal/api as TokenFile so the chart and the binary cannot disagree
	// about it. Off-pod, `--auth=token` with no --auth-token produces a clear
	// "no such file" error rather than a silently unauthenticated server.
	sf.authTokenFile = fs.String("auth-token-file", api.TokenFile, "file holding the bearer token (R8.8's Secret, mounted by the chart); used when --auth-token is empty")

	// --- R8.8's second secret: /metrics' own token ------------------------
	// R8.8 says the /metrics credential is separate from the API credential,
	// and A3's review of f9aae41 ruled that "separate" means a separate
	// *secret*, not merely a separate mode: --auth-metrics alone let a
	// deployment run --auth-metrics=token while /metrics accepted the API's
	// bearer, so the Prometheus scrape credential and the human UI credential
	// were the same string and rotating one rotated the other.
	//
	// Both default to empty rather than to api.TokenFile, and that is what
	// keeps every existing invocation working: an empty pair falls back to
	// --auth-token/--auth-token-file inside AuthzConfig.Build, so a chart that
	// sets only the API flags gets the old behaviour and a chart that sets
	// --auth-metrics-token-file gets a real second Secret. A default of
	// api.TokenFile here would instead make the fallback unreachable, because
	// "unset" and "the chart's API path" would be the same string.
	sf.authMetricsToken = fs.String("auth-metrics-token", "", "bearer token for --auth-metrics=token (R8.8's separate /metrics credential); falls back to --auth-token when empty; takes precedence over --auth-metrics-token-file")
	sf.authMetricsTokenFile = fs.String("auth-metrics-token-file", "", "file holding the /metrics bearer token; falls back to --auth-token-file when empty and --auth-metrics-token is unset")

	// --- R8.9 CORS -------------------------------------------------------
	// Empty --cors-allow-origin means no CORS headers at all. R8.6 serves the
	// SPA from this same binary, so the normal deployment is same-origin and
	// defaulting to "*" would open the API to every origin for nobody's
	// benefit (and "*" is invalid alongside credentials). See internal/api/cors.go.
	sf.corsOrigin = fs.String("cors-allow-origin", "", "comma-separated CORS allow-list (R8.9); empty means same-origin only, no CORS headers")
	sf.corsCreds = fs.Bool("cors-allow-credentials", false, "send Access-Control-Allow-Credentials on CORS responses (R8.9)")
	sf.corsMaxAge = fs.Duration("cors-max-age", 0, "how long a browser may cache a preflight (R8.9); 0 selects 5m")

	// --- R8.3 PromQL pair --------------------------------------------------
	// One flag picks the mode the pair answers in. Set, and
	// /api/v1/metrics/{query,system} proxy the query to that Prometheus, so any
	// PromQL the cluster's Prometheus can evaluate is answerable. Empty — the
	// default — and they answer only the fixed catalogue of named queries (R9.4's
	// aggregates, R9.5's per-query rollups, R9.7's system family) and return
	// PromQLUnavailable for anything else, because §3.4 keeps raw samples out of
	// SQLite and the binary ships no PromQL evaluator. The pair is mounted either
	// way; the flag changes what it can answer, not whether it exists.
	sf.prometheusURL = fs.String("prometheus-url", "", "base URL of the Prometheus the R8.3 pair proxies PromQL to (R8.3); empty serves the fixed named-query catalogue only")
	sf.metricsAPIURL = fs.String("metrics-api-url", "", "R5.3's tier 2: the metrics.k8s.io API URL, e.g. https://<api-server>/apis/metrics.k8s.io/v1beta1; empty leaves tier 2 unconfigured")

	// --- R13.7 logging ---------------------------------------------------
	sf.logLevel = fs.String("log-level", "info", "log level: debug|info|warn|error (R13.7); debug is where a collector dumps the SQL it ran")
	// The flag value is seeded with the --log-field-* fields the pre-scan
	// found, so both spellings accumulate into one set and flag's usage output
	// still shows --log-field.
	sf.logField = pre.logFields
	fs.Var(&sf.logField, "log-field", "extra structured log field as k=v (R13.7), repeatable; --log-field-<key>=<value> is also accepted")

	// --- R1.1/R1.9 discovery ---------------------------------------------
	// D9's role knob, one flag ahead of the v1.x subcommand split: --discover=
	// false runs the API without the collector, which is exactly the reserved
	// `api` role. R8.7(ii) is what makes that useful — a process that runs no
	// discovery is ready once it is listening, not permanently unready under a
	// discovery-only rule.
	sf.discover = fs.Bool("discover", true, "run cluster discovery in this process (D9's role knob; --discover=false serves the API with an empty fleet)")
	sf.namespaces = fs.String("namespaces", "", "comma-separated namespace allow list (R1.1); empty means every namespace the RBAC can see")
	sf.exclude = fs.String("exclude-namespaces", "", "comma-separated namespace deny list (R1.1); applies to the allow list, or to the visible set when it is empty")
	sf.resync = fs.Duration("resync", 0, "informer resync period (R1.1's 30s); 0 selects 30s")
	sf.staleGrace = fs.Duration("stale-grace", 0, "how long a deleted cluster's series stay labelled stale (R1.9); 0 selects 15m")

	// --- R1.8 credentials -------------------------------------------------
	// The configured side of R1.8's precedence; the cluster side (<cluster>-app)
	// is read by discovery itself. These three flags are the pre-multi-cluster
	// single-credential shape, kept working.
	sf.credSecret = fs.String("credential-secret", "", "app credential Secret as namespace/name or a bare name (R1.8's first level); outranks every other source")
	sf.credUser = fs.String("credential-username", "", "configured app username (R1.8's third level) when no secret is configured")
	sf.credPass = fs.String("credential-password", "", "configured app password (R1.8)")
	sf.credDB = fs.String("credential-dbname", "", "configured app database name (R1.8)")

	// --- R1.7/R1.11 kube client ------------------------------------------
	sf.kubeconfig = fs.String("kubeconfig", "", "kubeconfig path (R1.7); empty uses $KUBECONFIG/~/.kube/config, or in-cluster config inside a pod")
	sf.kubeContext = fs.String("kube-context", "", "kubeconfig context to use (R1.7); empty uses the current-context")
	sf.apiServer = fs.String("api-server-url", "", "explicit API server endpoint (R1.11's tunnelled cluster); bypasses the kubeconfig")
	sf.bearer = fs.String("bearer-token", "", "bearer token for --api-server-url (R1.11); required unless the endpoint accepts anonymous")
	sf.clientCert = fs.String("client-cert", "", "client certificate for --api-server-url (R1.11)")
	sf.clientKey = fs.String("client-key", "", "client key for --api-server-url (R1.11)")
	sf.insecure = fs.Bool("insecure-skip-verify", false, "skip TLS verification of --api-server-url (R1.11's self-signed tunnels)")
	sf.useProxy = fs.Bool("use-proxy", false, "force the pods/proxy transport for instance access even when the pod IP is reachable (R1.7's --use-proxy=true)")
	sf.qps = fs.Float64("qps", 0, "API request rate limit (R1.7); 0 selects 25 — client-go's 5 default is tuned for one controller, not a fleet-wide watch")
	sf.burst = fs.Int("burst", 0, "request burst for --qps (R1.7); 0 selects 50")
	sf.reqTimeout = fs.Duration("request-timeout", 0, "bound on a single API request (R1.7); 0 selects 15s")

	// --- R2.9 scheduler budget ---------------------------------------------
	//
	// All three default to 0 and name the real number in the usage string, which
	// is the pattern the three R1.7 lines above them set (--qps 0 "0 selects 25",
	// --burst 0 "0 selects 50", --request-timeout 0 "0 selects 15s"). Here it is
	// more than a convention: collector.Config.withDefaults maps every non-positive
	// field to its Default constant, so 0 is the value that means "use 32" and a
	// --max-concurrent-sql -1 also lands on 32 instead of reaching makechan, which
	// panics outright on a negative capacity and would crash the binary at startup.
	sf.maxConcurrentSQL = fs.Int("max-concurrent-sql", 0, "global cap on concurrent Postgres-wire collections (R2.9); 0 selects 32")
	sf.maxConcurrentHTTPScrapes = fs.Int("max-concurrent-http-scrapes", 0, "global cap on concurrent HTTP scrapes (R2.9); 0 selects 64")
	sf.schedulerQueueDepth = fs.Int("scheduler-queue-depth", 0, "collections the scheduler queues before it starts shedding them (R2.9); 0 selects 512")

	// --- R2.7 SQL collector settings -------------------------------------------
	//
	// R2.7's sentence has two halves and only one of them is a flag: the
	// transaction half is internal/collector/sql.go's Tx interface (one
	// read-only transaction per view group), and the `statement_timeout` from
	// config half is this line. Default 0 with the number in the usage string,
	// the pattern the R2.9 block above sets: SQLConfig.withDefaults maps every
	// non-positive StatementTimeout to DefaultStatementTimeout, so 0 means "use
	// the requirement's 5 s" and a negative value lands on the same constant
	// instead of reaching pgxopener.go:562's `SET LOCAL statement_timeout TO
	// -1000`, which Postgres rejects.
	sf.statementTimeout = fs.Duration("statement-timeout", 0, "per-query statement_timeout on every SQL collector (R2.7); 0 selects 5s")

	// --- R2.3 collector selection --------------------------------------------
	//
	// One requirement, two flags, and only one of them is declarable here.
	// registry.go:188-191 says which one and why: --disable-collector "is a single
	// static flag (its value is the list, `--disable-collector=a,b`), so cmd/pgsi
	// declares it with fs.String and splits on commas. Only the interval form has a
	// dynamic *name*, and only it needs this function." So the interval half is
	// assigned from the pre-scan rather than declared — there is no single name to
	// declare, since --interval.wal and --interval.database are two names and R2.3's
	// lab profile passes whichever subset it wants. The assignment sits here, next
	// to the flag it is the other half of, exactly as the R13.7 block above assigns
	// sf.logField from the same pre-scan before declaring its fs.Var.
	sf.disableCollector = fs.String("disable-collector", "", "collectors to leave out of the registry (R2.3), comma-separated; empty enables every collector this process can build")
	sf.intervals = pre.intervals

	// --- R5.10 log source ----------------------------------------------------
	//
	// requirements.md:134 names the flag and its two values, and the default is
	// the load-bearing half: with `off` the R5.1 card must stay unmeasured rather
	// than report zero, which is the requirement's own closing sentence — "an
	// unmeasured card and a zero card are different answers, and conflating them
	// is how a product lies". The value set therefore lives in
	// collector.ParseLogSource and is parsed there rather than restated here, the
	// same reference-not-restate rule --application-tag-source follows two
	// sections down.
	sf.logSource = fs.String("log-source", "off", "pod log source (R5.10): off (default) or pods-log; off registers no log collector, so the R5.1 card stays unmeasured")

	// --- R11.6 store profile ------------------------------------------------
	// requirements.md spells the flag once — `--store=memory`, §3.4:219's
	// Alternative row, whose rationale names the lab profile (R11.6) — and the
	// chart spells the same key's value set as `sqlite | memory`
	// (chart/values.yaml:64, still a commented Phase 2+ key under config.extra).
	// Both spellings are accepted here, plus a bare path, because
	// internal/store/store.go:479's isMemory already recognises ":memory:",
	// "memory", "mem" and "" as one profile and treats any other string as a
	// filename; a flag that rejected a value its own store accepts would be a
	// second answer to "what did we configure". The default is memory, which is
	// what the binary ran on before this flag existed and what R11.6's lab
	// profile ships.
	sf.store = fs.String("store", defaultStoreProfile, "query store (R11.6's two profiles, §3.4:218-219): memory (R13.5's ring buffers) | sqlite (the "+defaultStoreFile+" file) | an explicit SQLite path")

	// --- R3.13 client address and application tags ---------------------------
	// `requirements.md:320` names both flags in one row, and internal/store has
	// implemented both since Phase 3; this is the CLI half that was missing. The
	// bool defaults to false because that is what store.go:145-149 documents
	// ("Off — the default — the store writes no client_address dimension rows"),
	// and a flag defaulting to true would make the documented default unreachable
	// from the flag that exists to expose it — R3.13's whole point being the team
	// that turns addresses off without losing the rest. The string takes
	// store.DefaultApplicationTagSource as its default rather than the literal
	// "application_name", so the flag and store.Config cannot disagree about what
	// "no flag given" means; store.ValidApplicationTagSource is what rejects a
	// fourth spelling at Open, which is the check the bool never needs.
	sf.recordClientAddress = fs.Bool("record-client-address", false,
		"record the client_address dimension (R3.13): off by default, so IP-privacy teams turn the address off and keep the other dimensions")
	sf.applicationTagSource = fs.String("application-tag-source", store.DefaultApplicationTagSource,
		"source for the application tag dimension (R3.13, R3.12's two sources plus off): application_name | query_comment | off")

	// --- R3.10 analyze-write gate --------------------------------------------
	// R3.10 (`requirements.md:101`) is the only requirement that names this
	// setting, and it names it with this spelling: "only for `SELECT`s unless
	// --allow-analyze-write=true". The value is a bool and its default is the
	// spec's own — false, because the quoted `=true` is what turns the
	// restriction off and a flag defaulting to true would ship the off state as
	// the default.
	//
	// It is declared on serve's set, and not inside the R12.8 block below it,
	// because newServeFlags is the binary's only declaration site: a flag any
	// command reads has to be here or it has no R11.8 table row, no PGSI_
	// spelling and no `config dump` line (TestTableCoversEveryFlag is what makes
	// that true). Its reader is api.Config.AllowAnalyzeWrite, which the /explain
	// handler passes to Explain so the source can answer whether the gate permits
	// it (S403) — the same one-value-per-side shape --allow-actions has with api.Config.Actions.
	sf.allowAnalyzeWrite = fs.Bool("allow-analyze-write", false,
		"run EXPLAIN ANALYZE on non-SELECT statements (R3.10): off by default, so an explicit analyze request is limited to SELECTs")

	// --- R12.8 action gate, R3.15 enablement ---------------------------------
	// The default is the empty string, which parseAllowActions reads as the empty
	// action set — `requirements.md:475`'s "off by default so a read-only product
	// cannot become a mutation surface by surprise". The value grammar (a
	// comma-separated list of action names, plus the true/false/none spellings
	// R4.1's row kept) is parseAllowActions's and is documented there rather than
	// restated in full here, so the flag and the parser describe the value once.
	//
	// --cluster and --dry-run are R3.15's (`requirements.md:322`). They are here
	// because this function is the binary's only flag-declaration site; the struct
	// comment says what serve does with the two enable-only flags (nothing).
	sf.actions = fs.String("allow-actions", "",
		"mutations this process may perform (R12.8): comma-separated action names, or true|false|none")
	sf.cluster = fs.String("cluster", "",
		"cluster to act on, as namespace/name (R3.15; required by `pgsi enable`)")
	sf.dryRun = fs.Bool("dry-run", false,
		"print the plan and exit without applying it (R3.15; enable-only)")

	return sf
}

// kubeConfig is the kube.Config the serve and enable paths both hand to kube.New.
//
// It was, until now, a twelve-line literal inside runServe's `if *sf.discover`
// block. runEnable needs the identical eleven dereferences, and a second copy of
// them is how a flag gets read by one path and not the other — the failure this
// file already names for the two dynamic flag families and for the DTO. One
// function, two callers.
func (sf *serveFlags) kubeConfig() kube.Config {
	return kube.Config{
		Kubeconfig:         *sf.kubeconfig,
		Context:            *sf.kubeContext,
		APIServerURL:       *sf.apiServer,
		BearerToken:        *sf.bearer,
		ClientCertFile:     *sf.clientCert,
		ClientKeyFile:      *sf.clientKey,
		InsecureSkipVerify: *sf.insecure,
		UseProxy:           *sf.useProxy,
		QPS:                float32(*sf.qps),
		Burst:              *sf.burst,
		Timeout:            *sf.reqTimeout,
	}
}

func runServe(args []string) int {
	// Both dynamic flag names come out of argv before Parse sees it: R13.7's
	// `--log-field-*` family and R2.3's `--interval.<collector>=` family. Neither
	// can be declared as a Go flag (the flag package has no dynamic flag names),
	// and scanArgs is the one place the two scanners are composed, so `serve` and
	// `config dump` cannot disagree about what argv meant. Everything else parses
	// normally, including the plain repeatable `--log-field k=v`.
	pre, err := scanArgs(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "serve: %v\n", err)
		return 2
	}

	sf := newServeFlags(pre)

	// Parse, then resolve. The order IS R11.8's precedence chain expressed as
	// control flow: flag.Parse records which flags the command line actually set,
	// and apply writes only to the ones it did not — so a flag given on the
	// command line beats the env and ConfigMap layers by construction rather than
	// by a comparison. Running apply before Parse would invert that, because
	// every env value would then be overwritten by the flag's own default.
	if err := sf.Parse(pre.rest); err != nil {
		return 2
	}
	if _, err := applyFlags(sf.FlagSet, OSEnv()); err != nil {
		// Before the logger exists, so this is the same Fprintf the pre-scan
		// failure gets: R13.7 wants a startup failure to be a log line, and there
		// is no logger to make one yet.
		fmt.Fprintf(os.Stderr, "serve: %v\n", err)
		return 2
	}

	// The logger is built before anything else that can talk, so a startup
	// failure is a log line and not a printf of unknown shape (R13.7).
	log, err := logx.NewFromFlags(*sf.logLevel, sf.logField)
	if err != nil {
		fmt.Fprintf(os.Stderr, "serve: %v\n", err)
		return 2
	}

	// Auth is built before the listener is opened, and a bad combination is a
	// startup failure (exit 2, the same code a flag parse error gets) rather
	// than a serving pod that 401s everything: a deployment that rolled out
	// with an empty Secret looks healthy in the Deployment and broken through
	// the Service.
	authz, err := api.AuthzConfig{
		Mode:             api.AuthMode(*sf.authMode),
		MetricsMode:      api.AuthMode(*sf.authMetrics),
		Token:            *sf.authToken,
		TokenFile:        *sf.authTokenFile,
		MetricsToken:     *sf.authMetricsToken,
		MetricsTokenFile: *sf.authMetricsTokenFile,
	}.Build()
	if err != nil {
		log.Error("auth configuration", "error", err.Error())
		return 2
	}

	// R12.8's gate, parsed here because the docblock on api.Config.Actions
	// (`internal/api/server.go:105`) names this flag as the field's source and
	// until now no such flag existed: main.go declared none, so the field was
	// always empty and actionFor (`internal/api/active_queries.go:179`) answered
	// "disabled" for every request on every deployment. Parsing the flag is the
	// fix; enabling an action stays the operator's, through the flag.
	actions, err := parseAllowActions(*sf.actions)
	if err != nil {
		log.Error("allow-actions", "error", err.Error())
		return 2
	}

	cfg := api.Config{Listen: *sf.listen, ShutdownTimeout: *sf.shutdown, ServeUI: sf.serveUI, Auth: authz, Log: log, Actions: actions, AllowAnalyzeWrite: *sf.allowAnalyzeWrite, System: sourcedSystem(*sf.prometheusURL, *sf.metricsAPIURL), SystemMetric: sourcedSystem(*sf.prometheusURL, *sf.metricsAPIURL)}

	// --- CORS (R8.9) -----------------------------------------------------
	// An empty allow-list leaves cfg.CORS nil, which cors.go treats as "no CORS
	// headers at all" — the correct answer for the same-origin deployment R8.6
	// describes, and the reason "*" is not the default here.
	if origins := api.ParseCORSAllowOrigin(*sf.corsOrigin); len(origins) > 0 {
		cfg.CORS = &api.CORSConfig{
			AllowedOrigins:   origins,
			AllowCredentials: *sf.corsCreds,
			MaxAge:           *sf.corsMaxAge,
		}
	}

	// --- R8.3 PromQL pair --------------------------------------------------
	// Built unconditionally, unlike the nil-unless-configured CORS above: with
	// --prometheus-url the pair proxies, without it it serves the catalogue
	// (NewPromQL fills in DefaultCatalogue and an empty source), and there is no
	// configuration in which the two documented routes should not exist.
	cfg.PromQL = api.NewPromQL(api.PromQLConfig{PrometheusURL: *sf.prometheusURL})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// --- discovery (R1.1) -------------------------------------------------
	// The Discoverer is the API's Fleet, so New derives the single readiness
	// signal from it (R8.7(i)): the socket opens, /readyz answers 503 and
	// /api/v1/clusters answers ErrNotReady until the first sync completes,
	// which is the failure D6-era `Run()` had (ready at net.Listen, so a pod
	// served an empty fleet and still passed its probe).
	//
	// It runs in a goroutine because Run blocks until ctx is done. Its failure
	// cancels the shared context, so a dead watch takes the process with it
	// rather than leaving a pod serving a fleet it can no longer update.
	var disc *discovery.Discoverer
	discDone := make(chan error, 1)
	schedDone := make(chan error, 1)
	// retentionDone closes when runRetention returns. It is a struct channel and
	// not a third error channel like the two above it because there is no error to
	// carry: runRetention logs its own failures and exits only on cancellation, so
	// an error channel it could only ever send nil through would make the drain
	// below an assertion that cannot fail. The channel's whole job is ordering — it
	// is what guarantees the deferred bundle.close() cannot close the SQLite handle
	// while a Purge is in flight on it.
	retentionDone := make(chan struct{})
	if *sf.discover {
		kc, err := kube.New(sf.kubeConfig())
		if err != nil {
			log.Error("kube client", "error", err.Error())
			return 2
		}
		disc = discovery.New(discovery.Config{
			Namespaces:        splitList(*sf.namespaces),
			ExcludeNamespaces: splitList(*sf.exclude),
			Resync:            *sf.resync,
			StaleGrace:        *sf.staleGrace,
			Credentials: discovery.CredentialsConfig{
				Secret:   *sf.credSecret,
				Username: *sf.credUser,
				Password: *sf.credPass,
				DBName:   *sf.credDB,
			},
		}, kc, log)
		cfg.Fleet = disc
		go func() { discDone <- disc.Run(ctx) }()

		// --- collectors (Phase 2 step 5's wiring, R2.1) -------------------
		// The registry, the sink and the loop. Before this block the three
		// framework types existed with no caller outside a test: NewRegistry,
		// NewScheduler and NewMemSink were all constructed in their own package's
		// tests and nowhere in the binary, so `pgsi serve` answered /metrics with
		// an empty pgsi_collector_* family and no pgsi_scrape_target_up at all
		// while every collector in internal/collector sat unrun.
		//
		// It is inside the discovery branch because the target set comes from the
		// inventory: with --discover=false there is no fleet, so there is nothing
		// to collect from, and Run over an empty target set is a goroutine that
		// logs rounds of nothing. The `api` role D9 reserves is exactly the role
		// that serves without collecting.
		//
		// The opener is built from the same credential flags the discovery block
		// above gets (R1.8's --credential-secret / --credential-username /
		// --credential-password), so the process has one answer to "who do we
		// connect as" rather than one per consumer. It is nil when kc has no
		// clientset, and newRegistry treats a nil opener as "no SQL collectors"
		// rather than as eight collectors that fail every round.
		opener := newSQLOpener(kc, collector.ConnConfig{
			Secret:   *sf.credSecret,
			Username: *sf.credUser,
			Password: *sf.credPass,
			SSLMode:  "",
		})
		// The overrides are built from argv now: the interval map the pre-scan
		// lifted out of it, and the disable list split out of --disable-collector
		// by registry.go's own DisabledFromFlag. The argument used to be a bare
		// collector.Overrides{}, which newRegistry's docblock documented as a gap
		// left open on purpose pending R2.3's cmd/pgsi half — this is that half, so
		// the two registry.go helpers that existed uncalled are now called.
		// R5.10's value set is validated here rather than by the flag: fs.String
		// accepts any string, and collector.ParseLogSource is the one place the
		// off|pods-log vocabulary is written down (logs.go:113), so a typo fails at
		// startup with the two legal values named instead of silently selecting
		// neither. The result has two consumers, the registry below and the target
		// producer in the scheduler goroutine further down, because R5.10 needs both
		// halves at once: a registered collector with no target never runs
		// (scheduler.go:858 pairs entries to targets on Descriptor.Source), and an
		// S10 target with no registered collector is a target nothing is paired with.
		logSource, err := collector.ParseLogSource(*sf.logSource)
		if err != nil {
			log.Error("log source", "error", err.Error())
			return 2
		}
		sqlCfg := collector.SQLConfig{StatementTimeout: *sf.statementTimeout}
		reg, err := newRegistry(kc, opener, collector.Overrides{
			Intervals: pre.intervals,
			Disabled:  collector.DisabledFromFlag(*sf.disableCollector),
		}, sqlCfg, logSource)
		if err != nil {
			log.Error("collector registry", "error", err.Error())
			return 2
		}
		// The sink comes from --store. The comment that used to sit here called
		// the SQLite sink "A5's" and said selecting between the two was
		// "R11.8's --store= flag, which serveFlags does not have yet" — this
		// commit closes that gap and fixes two misattributions in the sentence
		// with it: the requirement that names the flag is R11.6's
		// (`requirements.md:221`'s `--store=memory` row, whose rationale is the lab
		// profile), while R11.8 is the config-*precedence* requirement the flag is
		// listed under in config.go, and R13.5's named flag is --max-store-bytes,
		// not --store. The selection is now openSink below rather than a permanent
		// NewMemSink(0).
		//
		// The Stats is not passed in and then re-named — it is read back out of the
		// scheduler, which is the only shape that cannot produce two of them.
		// api.Config.Metrics' docblock states the rule ("A process that does run a
		// scheduler assigns that scheduler's own *Stats here, so /metrics and the
		// collection loop read one value") and Scheduler.Stats()'s docblock exists
		// to satisfy it ("A caller that builds a Scheduler ... has no way to name
		// the *Stats that scheduler writes into"). Passing collector.NewStats()
		// into NewScheduler and assigning the same variable to cfg.Metrics is
		// equally correct; reading it back makes the equality structural instead of
		// a thing to remember.
		// The two R3.13 fields ride along here rather than being re-read inside
		// openStoreFile: runServe is where the flags exist, and the Config is what
		// carries them to the one place that consumes them. For the memory profile
		// they are inert — a MemSink takes no Config — which is the same answer
		// R3.13 gives for every other field the store has and the ring buffers lack.
		bundle, err := openSink(*sf.store, store.Config{
			RecordClientAddress:  *sf.recordClientAddress,
			ApplicationTagSource: *sf.applicationTagSource,
		})
		if err != nil {
			log.Error("store", "error", err.Error(), "store", *sf.store)
			return 2
		}
		// The SQLite handle closes on the way out, after both loops are drained:
		// the scheduler is the writer (R11.15's single-writer half), so closing
		// before srv.Run returns would fail in-flight publishes rather than the
		// ones after shutdown. The memory profile owns no handle, so bundle.close
		// is nil and nothing is deferred for it.
		if bundle.close != nil {
			defer func() {
				if err := bundle.close(); err != nil {
					log.Error("store close", "error", err.Error())
				}
			}()
		}
		// R4.1's session list and R4.5's terminate action, from the activity
		// collector the registry above just built — §5-D20's fix.
		//
		// api.Config declares both fields (`internal/api/server.go:228`,
		// `internal/api/server.go:244`) and A2 mounted both routes, but the
		// construction at `cmd/pgsi/main.go:616` assigned six fields and neither of
		// those two, so each route fell back to its empty default and answered a
		// valid-but-empty payload. The reason no test, probe or page noticed is the
		// one the row gives: an empty 200 looks like a quiet cluster.
		//
		// Registry.Get plus a type assertion, rather than a registry field or a
		// constructor that returns ten collectors and one collector: the registry
		// owns ten and the Config needs one. The assertion is also what makes the
		// nil-opener shape correct — `newRegistry`'s gate registers pooler alone when
		// the opener is nil, so `Get` misses, both fields stay nil, and each api
		// accessor hands back its documented empty source. That is the answer for a
		// process that cannot run the query, and it is not the same thing as
		// assigning a source that cannot answer, which is the typed-nil class
		// 2b63f1e documents for these fields.
		//
		// One value fills three fields. server.go:214-226 argues at length for
		// separating the two *fields* it names — the routes "answer different questions
		// from different data" and a deployment can serve one without the other — and
		// that argument does not require two implementations. §5-D20's resolution names
		// one source for both, and one value is what stops the list route and the
		// action route disagreeing about which instance a pid lives on.
		//
		// R4.3's wait-events route is the third field that value now fills, and it
		// joins for the same reason rather than a new one: activity_source.go's
		// WaitEvents method derives its two payload keys from the same
		// CollectSessions round ActiveQueries does, so a second source would be a
		// second read of pg_stat_activity answering the same instant twice and letting
		// the page's buckets and the list's rows disagree. "Both" in the paragraph
		// above was written when there were two; the field list is now ActiveQueries,
		// Terminate and WaitEvents, and the comment says so rather than keeping a
		// count the block below contradicts.
		//
		// It moved. This block used to sit at the registry's own feet, immediately after
		// the `if err != nil` above, and R4.7's fingerprint field is why it now sits here,
		// after the sink is open: the constructor's fifth argument is
		// `storeQueryIDs(bundle.store)` — the queryid → fingerprint read at
		// `internal/store/queryid.go:97` — and `bundle` does not exist until the openSink
		// call above, so the source has to be built after it. The alternative was a
		// two-phase init (construct at the registry, assign the field at the bundle), which
		// is the shape the paragraph above exists to argue against: a source that exists
		// before its dependencies do is a source that can be used half-built, and the
		// typed-nil class 2b63f1e documents for exactly these fields is what a half-built
		// one produces.
		if e, ok := reg.Get(collector.CollectorActivity); ok {
			if ac, ok := e.Col.(*collector.ActivityCollector); ok {
				src := newActivitySource(ac, opener, sqlCfg, targetResolver(disc, kc.RestConfig().Host, logSource), storeQueryIDs(bundle.store))
				cfg.ActiveQueries = src
				cfg.Terminate = src
				cfg.WaitEvents = src
			}
		}
		// The three R2.9 flags are read here, at the one place a Config is built for
		// a real round. A flag declared and never passed is the failure R11.8's dump
		// exists to expose — the dump would print --max-concurrent-sql 8 while the
		// scheduler ran on 32 — so this literal is the flags' only consumer and each
		// field is named rather than left at zero. A flag left at 0 still reaches
		// withDefaults and gets its documented default, which is what lets 0 mean
		// "unset" in the flag and in the Config without two separate rules.
		sched := collector.NewScheduler(collector.Config{
			MaxConcurrentSQL:         *sf.maxConcurrentSQL,
			MaxConcurrentHTTPScrapes: *sf.maxConcurrentHTTPScrapes,
			SchedulerQueueDepth:      *sf.schedulerQueueDepth,
		}, reg, log, bundle.sink, nil)
		cfg.Scheduler = sched
		cfg.Metrics = sched.Stats()
		// The store-size gauge gets the sink the scheduler writes into, for the
		// reason cfg.Metrics gets the scheduler's own *Stats: one value, read out of
		// the consumer rather than built a second time. api.Config.StoreSize's
		// docblock states the rule (defaulting it would report the size of a store
		// nobody writes to); this assignment is what makes the gauge report the one
		// that is being filled. It is inside the discovery branch with the sink
		// itself, so --discover=false leaves it nil and the family absent — the same
		// answer that branch already gives for the scheduler's two families.
		cfg.StoreSize = bundle.storeSize
		// R9.5's per-query family is the third field fed by the same object, and
		// the reason the two profiles cannot be assigned identically: only
		// *store.Store has a RenderPerQuery, so the memory profile leaves this nil
		// (the nil-interface case api.Config.PerQueryMetrics' docblock describes,
		// not a typed nil) and /metrics renders the family absent. Assigning a
		// store while the scheduler wrote to a MemSink — the shape A5's request
		// asked for on its own — would give a family that renders nothing but
		// exists: internal/store/perquery.go returns "" for a store with no rows,
		// which TestRenderPerQueryEmptyStore pins, so the assignment is only
		// meaningful once the store is the sink. That is why it lands in this commit
		// rather than as the one-line change on its own.
		cfg.PerQueryMetrics = bundle.perQuery
		// R9.6's per-tag family is the fourth field fed by the same object, and it
		// follows the line above in every respect: only *store.Store has a
		// RenderTags (internal/store/pertag.go:248, A5's 2a36c33), so the memory
		// profile leaves this nil and /metrics renders the family absent rather
		// than emitting an empty one. api.Config.TagMetrics — the field, its
		// docblock and the metrics.WithTags(s.cfg.TagMetrics) line in
		// metricsBody — is the server half of R9.6's wiring; this line is the
		// cmd/pgsi half, and it is the assignment that field's docblock is written
		// in the present tense about ("the assignment cmd/pgsi makes has no
		// constraint on which nil it uses") because until this commit the field
		// existed with no caller outside metrics_test.go, which is the same
		// half-wired shape the four read routes below had before their own
		// assigning lines landed.
		cfg.TagMetrics = bundle.tagMetrics
		// The four Phase 3 read routes, from the same handle. api.Config names one
		// field per route and each docblock says the Phase 3 store "replaces the
		// default by assigning this field"; Phase 3 shipped the store, and these four
		// lines are the assigning it never did, so a SQLite-backed pgsi served
		// emptyQuerySource, emptyQuerySeries, emptyQueryDetail and emptyTags on four
		// documented routes while holding the rows those routes serve. In the memory
		// profile all four are the plain nil and each accessor turns that into its
		// documented empty source — the same shape the line above gives for R9.5's
		// family.
		cfg.Queries = bundle.queries
		cfg.Series = bundle.series
		cfg.QueryDetail = bundle.detail
		cfg.Tags = bundle.tags
		// R3.7's other three rollups, same handle, same defect one field over:
		// `internal/api/server.go:351-353` declares the three fields and
		// `internal/store/rollups.go:572-574` proves *Store answers all three, but
		// nothing assigned them, so a SQLite-backed pgsi served emptyDatabasesSource,
		// emptyUsersSource and emptyClientAddressesSource on
		// `api/openapi.yaml:2139`, `api/openapi.yaml:2276` and
		// `api/openapi.yaml:2400` while holding the rows. The memory profile leaves
		// all three nil and each accessor applies its documented empty source,
		// exactly as the four lines above do for theirs.
		cfg.Databases = bundle.databases
		cfg.Users = bundle.users
		cfg.ClientAddresses = bundle.clientAddresses
		// R5.9's timeline read: the field existed, internal/store/events.go:97 proves
		// the store answers it, and nothing assigned it -- so /api/v1/events served its
		// empty source on a store full of events.
		cfg.Events = bundle.events
		// R3.10's plan samples, the same gap one route over: the field existed,
		// internal/store/query_plans.go:122 proves the store answers it, and nothing
		// assigned it -- so every fingerprint on a store full of plan rows answered 404
		// from api/query_plans.go:130's empty source.
		cfg.QueryPlans = bundle.queryPlans
		// R3.1's extension-presence route, and the one api.Config field not fed by
		// sinkBundle: NewProbePresenceSource needs the fleet, which openSink has no
		// handle on, so it is built here rather than added to the bundle. The sink is
		// type-asserted rather than passed directly because ProbeReader is deliberately
		// not part of Sink (collector/sink.go): the memory profile's MemSink answers it,
		// the SQLite store has no probe table and does not, so the sqlite profile leaves
		// this nil and api's accessor serves its documented empty source — the same
		// answer the four lines above give for their own nils.
		//
		// The target func re-reads disc.Inventory() on every call instead of closing
		// over a snapshot, which is the rule the scheduler's targets func two lines
		// below already follows: a cluster that appears mid-round has to be resolvable
		// by this route in the same round it becomes collectable.
		cfg.Findings = api.TargetFindings(
			func() []collector.Target { return collectTargets(disc.Inventory(), kc.RestConfig().Host, logSource) },
			bundle.sink.Samples,
		)
		if pr, ok := bundle.sink.(collector.ProbeReader); ok {
			cfg.ExtensionPresence = api.NewProbePresenceSource(pr,
				func(namespace, cluster string) (collector.Target, bool) {
					for _, t := range collectTargets(disc.Inventory(), kc.RestConfig().Host, logSource) {
						if t.Namespace == namespace && t.Cluster == cluster {
							return t, true
						}
					}
					return collector.Target{}, false
				})
		}
		// The targets func is called once per round rather than snapshotted here,
		// which is what makes R1.9's "drop collectors within one resync" work: a
		// pod that scaled out appears in the next round's set and starts
		// exporting, and one that scaled in stops, with no resync plumbing in the
		// scheduler beyond calling the func again.
		go func() {
			schedDone <- sched.Run(ctx, func() []collector.Target { return collectTargets(disc.Inventory(), kc.RestConfig().Host, logSource) })
		}()
		// R3.14's retention loop, on the same ctx as the other two loops. This is
		// Purge's first non-test caller: the function existed with 12 tests in
		// internal/store/retention_test.go and nothing in the binary ever called
		// it, so a running SQLite process accumulated rows forever and R3.14's
		// retention window and R13.5's byte ceiling were both enforced only by
		// whatever a test happened to invoke.
		//
		// It is gated on bundle.store rather than on the branch it sits in, because
		// the two store profiles differ here even though the branch does not: the
		// memory profile has no *store.Store at all (a collector.MemSink owns no
		// file, and R13.5's ring eviction inside MemSink is that profile's whole
		// retention story), so Purge would have nothing to purge and the loop would
		// log a zero report once a day for a store that does not exist. The
		// else-branch close below covers the --discover=false case, where openSink
		// never ran and there is no bundle to gate on.
		if bundle.store != nil {
			go func() {
				defer close(retentionDone)
				runRetention(ctx, bundle.store, defaultRetentionInterval, log)
			}()
		} else {
			close(retentionDone)
		}
	} else {
		// D9's `api` role: no fleet, so New gives the server a source-less
		// Readiness that turns true once the socket opens (R8.7(ii)).
		log.Info("discovery disabled", "role", "api", "reason", "--discover=false (D9's reserved API role)")
		discDone <- nil
		// No scheduler was started, so there is nothing to drain; the channel
		// needs a value for the same reason discDone does, and Run's error is the
		// one thing this branch can guarantee.
		schedDone <- nil
		// Same rule for the retention loop: this branch never reaches openSink, so
		// there is no store to purge and no goroutine to wait for. Closing it here
		// is what lets the drain below be unconditional rather than a second copy of
		// the branch above.
		close(retentionDone)
	}

	srv := api.New(cfg)

	serveErr := srv.Run(ctx)
	// R13.8: Run has drained the in-flight requests; collect discovery's exit
	// status before deciding the process's own. Run returns ctx.Err() on
	// cancellation, which is the normal path, not a failure.
	discErr := <-discDone
	if discErr != nil && !errors.Is(discErr, context.Canceled) {
		log.Error("discovery stopped", "error", discErr.Error())
		if serveErr == nil {
			return 1
		}
	}
	// The scheduler is drained second, in start order after discovery, so the
	// shutdown log reads in the order the subsystems started. Both loops share the
	// signal ctx, so both return at the instant srv.Run returns; the only failure
	// this can surface that discovery's cannot is Run's own "nil targets func"
	// error, which is a wiring bug rather than a runtime one and belongs at the
	// same exit code as a discovery failure.
	schedErr := <-schedDone
	if schedErr != nil && !errors.Is(schedErr, context.Canceled) {
		log.Error("collector scheduler stopped", "error", schedErr.Error())
		if serveErr == nil {
			return 1
		}
	}
	// Joined last because it is the last loop started, and joined at all because of
	// what happens on the way out: bundle.close() is deferred at the top of the
	// discovery branch, so it runs the instant this function returns. Without the
	// join, a Purge still in flight would find its database handle closed under it
	// — an error that used to be unreachable only because nothing called Purge.
	<-retentionDone
	if serveErr != nil {
		return 1
	}
	return 0
}

// runRetention is the maintenance loop Store.Purge's docblock promises ("the
// caller is a maintenance loop") and that no file in the repo provided: Purge
// existed with tests in internal/store/retention_test.go and no non-test caller,
// so a running SQLite process never expired rows and never enforced R13.5's
// ceiling through the store.
//
// Purge runs first and the wait comes after it, rather than the loop starting on
// a time.Ticker. A ticker fires its first tick one interval after it starts, so
// a pod that restarts more often than the cadence — a daily interval on a pod
// that lives six hours — never runs the pass in its lifetime. Purging at start
// makes the first round immediate and costs one extra pass per restart, which is
// the pass R3.14's window is enforced by either way.
//
// It returns without an error value because there is no error to return: Purge's
// own failure is logged inside the loop, and the only way out of the for is a
// cancelled ctx. That is why runServe joins a closed chan struct{} rather than a
// chan error — an error channel this function could only ever send nil through
// would make the receive an assertion that cannot fail.
func runRetention(ctx context.Context, st *store.Store, interval time.Duration, log *slog.Logger) {
	for {
		report, err := st.Purge(ctx)
		if err != nil {
			// context.Canceled is the shutdown case: a Purge interrupted mid-call
			// by the signal ctx is not a retention failure. The suppression matches
			// the one runServe applies to the discovery and scheduler drains, which
			// log every error but that one.
			if !errors.Is(err, context.Canceled) {
				log.Error("retention purge", "error", err.Error())
			}
		} else {
			// Every field of the report, not a subset: the counts are the answer to
			// "did retention run", and a report logged with two of its ten fields
			// present is a log line that cannot be audited against the struct.
			log.Info("retention purge",
				"rollups_deleted", report.RollupsDeleted,
				"evicted_rollups", report.EvictedRollups,
				"plans_deleted", report.PlansDeleted,
				"changes_deleted", report.ChangesDeleted,
				"sink_deleted", report.SinkDeleted,
				"latency_samples_deleted", report.LatencySamplesDeleted,
				"queries_deleted", report.QueriesDeleted,
				"bytes_before", report.BytesBefore,
				"bytes_after", report.BytesAfter,
				"window", report.Window.String(),
			)
		}
		if ctx.Err() != nil {
			return
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// defaultStoreProfile is --store's default value: §3.4:219's memory profile,
// spelled as `requirements.md:221` spells it. It is a constant rather than the
// literal "memory" in the flag declaration because openSink compares against
// it, and a flag default and a switch case that are the same string in two
// places is how a binary ends up defaulting to a profile its own switch does
// not recognise.
const defaultStoreProfile = "memory"

// defaultStoreFile is the SQLite file the sqlite profile opens when --store
// names the profile without a path. §3.4:218 names the engine and R11.15 names
// the RWO PVC, but neither names a filename; the repo spells one in two places
// that agree — chart/values.yaml:192's persistence.mountPath (/var/lib/pgsi)
// and internal/store/store_test.go:257's Config{Path: "/var/lib/pgsi/store.db"}
// — so this is the third copy of an existing agreement, not a new one. A future
// --store-path flag would replace it rather than contradict it.
const defaultStoreFile = "/var/lib/pgsi/store.db"

// defaultRetentionInterval is how often runServe re-runs Store.Purge.
//
// A constant and not a flag, because §3.4:222 names three retention knobs
// (retention.statementSnapshots, retention.plans, retention.maxBytes) and none of
// the three is a purge cadence. A --retention-interval flag would be a config
// surface the spec does not have, and every serve flag needs its row in config.go's
// R11.8 table — which is exactly where a flag with no requirement behind it gets
// caught, by config_test.go's TestEveryRowCitesARequirement.
//
// The value is the daily cadence retention.go's own eviction-pass argument assumes:
// "The expire pass therefore does not VACUUM (a daily rewrite of a 1 GiB file to
// make room the next insert would reuse anyway is cost without a consumer)"
// (internal/store/retention.go:69). That sentence prices one VACUUM a day, so
// running the pass that contains the VACUUM more often than daily would be paying
// more often than the file's own reasoning says to. The expire half is four DELETEs
// and an orphan pass and would tolerate an hourly cadence; the eviction half
// VACUUMs, and the two halves share one function, so the cadence is set by the
// expensive half.
const defaultRetentionInterval = 24 * time.Hour

// sinkBundle is one store resolved into every api.Config field that reads it.
//
// The first three fields are separate types — collector.Sink for the scheduler,
// metrics.StoreSizer for R13.5's gauge, metrics.PerQueryFamily for R9.5's
// family — and a process that fills them with three different objects reports
// the size of one store while serving queries from another.
// api.Config.StoreSize's docblock states the rule ("cmd/pgsi assigns the sink it
// already builds for the scheduler rather than a second one"); constructing the
// bundle once is how the code enforces it instead of restating it. The field
// types make each assignment a compile-time check that the concrete type
// implements that interface, which is why the branches below assign concrete
// values rather than passing a collector.Sink around and asserting it back at
// the call site — an assertion without the ok form panics, and with the ok form
// it silently degrades to "family absent" on a type the day someone adds a
// fourth sink implementation.
type sinkBundle struct {
	sink      collector.Sink
	storeSize metrics.StoreSizer
	perQuery  metrics.PerQueryFamily

	// R9.6's per-tag family, the second catalogue member the R9.8 hub composes,
	// and the reason this struct has two metrics fields rather than one per
	// catalogue section. It is a separate field from Tags for the reason Tags is
	// separate from PerQueryMetrics: R9.1's two-plane rule splits the API row
	// (dto.TagView off GET /api/v1/insights/tags, the Tags field) from the
	// metrics-plane export of those same rows (internal/metrics's TagFamily, this
	// field). The two differ in type, owner and renderer while reading one table,
	// so assigning one from the other is not possible and omitting this one leaves
	// R9.6's family absent from /metrics on a store that has the tags to render.
	// api.Config.TagMetrics carries the same rule on the assignment's other side.
	tagMetrics metrics.TagFamily

	// The four Phase 3 read-side views of the same handle: R3.2's query list,
	// R3.9's series, R3.13's detail and R3.11's tags. They are in this struct for
	// the reason the three above are — api.Config names one field per route and
	// each docblock says "Phase 3's query store replaces the default by assigning
	// this field", the store shipped, and nothing in cmd/pgsi did the assigning, so
	// a SQLite-backed process served emptyQuerySource on four documented routes
	// while holding the rows it serves. Declaring them as the api interface types
	// rather than as *store.Store keeps each assignment a compile-time check that
	// the store satisfies that route's contract, which is the argument the three
	// fields above give for their own types.
	queries api.QueryListSource
	series  api.QuerySeriesSource
	detail  api.QueryDetailSource
	tags    api.TagsSource

	// R3.7's other three per-dimension rollups — the databases, users and
	// client-addresses views. `internal/api/server.go:351-353` declares them and
	// `internal/store/rollups.go:572-574` asserts all three on *Store; the four
	// fields above got their assigning lines first and these three did not, so a
	// SQLite-backed process answered three documented routes with their empty
	// sources. R3.7's fourth rollup is the tags field above. Declared as the api
	// interface types for the reason the four above are: each assignment stays a
	// compile-time check that the store satisfies that route's contract.
	databases       api.DatabasesSource
	users           api.UsersSource
	clientAddresses api.ClientAddressesSource

	// R5.9's timeline read, the eighth read route api.Config names, declared as the
	// api interface for the reason the seven above are.
	events api.EventsSource

	// R3.10's plan samples, the ninth read route api.Config names, declared as the
	// api interface for the reason the eight above are.
	queryPlans api.QueryPlansSource

	// store is the *store.Store behind the two sqlite profiles, nil for the memory
	// profile because a collector.MemSink is not a store.Store. Every other field
	// here is a narrower interface over the same object — collector.Sink,
	// metrics.StoreSizer, the two catalogue families, the read routes — and the one
	// method on that object that belongs to none of those interfaces, Purge
	// (R3.14's retention pass), consequently had no caller outside
	// internal/store/retention_test.go. runRetention takes this field as its
	// argument. It is a declared field rather than a type assertion off `sink` for
	// the reason the docblock above gives for the four read views: an assertion
	// degrades silently to "no store" the day a second collector.Sink implementation
	// appears, and a nil check on a declared field cannot.
	store *store.Store

	// close is the SQLite handle's Close, nil for the memory profile because a
	// collector.MemSink owns no file. A func field rather than an io.Closer
	// assertion so the nil case is a nil check, not a type switch.
	close func() error
}

// openSink resolves --store's value into the sinkBundle the server and the
// scheduler share.
//
// Three value shapes, tested in this order:
//
//   - "memory" (case-insensitive) → collector.NewMemSink(0), R13.5's ring-buffer
//     store at its own DefaultMaxBytes. R9.5's and R9.6's families are both nil
//     here: MemSink has no RenderPerQuery and no RenderTags to offer, so both
//     fields stay nil and /metrics renders both catalogue families absent. The
//     four read-side views are nil for the same reason — a
//     MemSink holds samples, not the normalised query rows R3.2's route serves —
//     and api's accessors turn each nil into its documented empty source.
//   - "sqlite" / "sqlite:" (case-insensitive) → the §3.4:218 profile at
//     defaultStoreFile, the path the chart's PVC mounts. All three fields fill
//     from the one *store.Store. The trailing-colon spelling is accepted because
//     store.Config.isMemory accepts "memory:" and a value that only half the
//     spellings of one profile resolve to is how "sqlite:" ends up opening a
//     file named "sqlite:" in the working directory.
//   - anything else → that string as a SQLite path. This is what
//     store.Config.Path takes, and it is what a deployment with a non-default
//     mount needs; chart/values.yaml:64 says the value is passed through
//     verbatim, and this arm is what honours that. One consequence is worth
//     naming: --store=:memory: lands here rather than in the MemSink arm, so it
//     opens a SQLite database in RAM instead of the ring buffers — which is what
//     internal/store/store.go:479's isMemory does with that string, and the
//     reason this switch recognises the profile *name* and lets the store
//     interpret every other spelling of it.
//
// The sqlite arms open eagerly and hand back the handle's Close, so a bad path
// fails `pgsi serve` at startup with the path in the error rather than one
// collection round later inside a Publish.
//
// cfg is the store.Config the SQLite arms open with — the R3.13 pair, carried in
// from serveFlags rather than rebuilt inside openStoreFile, because the profile
// switch and the Config are two halves of the same answer and runServe is the one
// place that has both. The memory arm ignores it: R13.5's ring buffers have no
// store.Config to fill (their knob is NewMemSink's maxBytes), so the fields the
// two flags set exist only where a SQLite store exists, which is exactly what
// store.Config's docblocks say they are.
func openSink(spec string, cfg store.Config) (sinkBundle, error) {
	switch strings.ToLower(strings.TrimSpace(spec)) {
	case defaultStoreProfile:
		sink := collector.NewMemSink(0)
		return sinkBundle{sink: sink, storeSize: sink}, nil
	case "sqlite", "sqlite:":
		return openStoreFile(defaultStoreFile, cfg)
	default:
		return openStoreFile(spec, cfg)
	}
}

// openStoreFile fills all thirteen fields from one *store.Store, which is the whole
// point: the sink the scheduler writes to, the gauge /metrics reads, the two
// catalogue families R9.5 and R9.6 render and the nine read routes the API serves
// are one handle, opened once, closed once. Splitting the write side from the read side — a store the
// scheduler fills and a second store the routes read — is the shape the struct's
// docblock refuses, and it is the shape the seven read fields had before this
// function filled them: the store existed, the assignment did not.
//
// cfg arrives complete except for Path. Path is set here rather than by the
// caller because resolving "sqlite" to defaultStoreFile is openSink's job, and
// letting the caller pass a Config with a Path in it would give two places an
// answer to "which file"; every other field — R3.13's two above all — is the
// caller's, because the flags that set them are read in runServe.
func openStoreFile(path string, cfg store.Config) (sinkBundle, error) {
	cfg.Path = path
	st, err := store.Open(cfg)
	if err != nil {
		return sinkBundle{}, err
	}
	return sinkBundle{
		sink: st, storeSize: st, perQuery: st, tagMetrics: st,
		queries: st, series: st, detail: st, tags: st,
		databases: st, users: st, clientAddresses: st, events: st, queryPlans: st,
		// store is set here for the reason the field's docblock gives: it is the
		// one member of the bundle that is the concrete *store.Store rather than a
		// narrower interface over it, and runRetention's gate (main.go:978) reads
		// it. Omitting it left that gate false for both profiles, so the SQLite
		// retention loop the comment above it announces never ran — the bug the
		// gate was written to fix stayed live. sink_bundle_test.go is what caught
		// it: TestOpenSinkProfiles only checks the twelve interface fields, and
		// every one of those passed while store was nil.
		store: st,
		close: st.Close,
	}, nil
}

// newRegistry builds this process's collector set: the []Collector argument
// R2.1's registry takes, with R2.3's overrides applied over each Descriptor.
//
// It holds ten collectors when the opener is non-nil and one when it is nil,
// and the two shapes exist because the two halves of §3.3 have different
// dependencies.
//
// The eight SQL collectors — activity, database, io, locks, replication,
// settings, statements and wal — all take an `opener SQLOpener` as their first
// argument, and for most of this repository's life there was no value to pass
// them: the paragraph documenting the SQL seam (sql.go:34-48, inside
// DefaultStatementTimeout's docblock) declared the seam an interface precisely
// because go.mod had no driver, and declined to choose one. That paragraph now
// names the answer in the same breath — pgx/v5 via pgx/stdlib, in
// internal/collector/pgxopener, the driver R13.10 names — and this function is
// the caller that deferral was waiting for.
//
// go.mod's own module comment was rewritten in the same commit that added the
// driver, for the reason A3's S67 records: the old comment said the module
// "names only client-go plus, for Phase 3, modernc.org/sqlite" while the direct
// require block listed five modules. Prose describing its own file has no
// checker, so the only cheap moment to fix it is the commit that makes it false.
//
// The pooler-clients collector is the ninth and the pooler itself the tenth;
// the pooler is constructible independently of the opener: NewPoolerCollector
// takes a MetricsFetch, and pooler.go:51-54 says the production implementation
// "is a method value — kube.Client.GetDirect(ctx, url) has exactly this signature
// (client.go:300) — so wiring it in cmd/pgsi is `kube.GetDirect` with no
// adapter". That is what the first argument below is: a method value, no adapter,
// exactly as promised.
//
// Two of §3.3's fourteen — progress and instance-metrics (S3) — still have no
// file; see targets.go for why their targets are not produced either. The third
// name that list carried, inventory, is built below too, and the fourth,
// k8s-events, is S11 (not the S4: requirements.md:349's ruling, collector.go:150).
//
// The overrides argument is built from argv now, by runServe's scanArgs. The
// paragraph this replaces said it was "empty rather than built from argv, and that
// is a gap this commit leaves open on purpose": R2.3's two flags needed R11.8's
// dynamic flag pre-scan before cmd/pgsi had anything to pass, because the interval
// form has a dynamic *name* and so needs the logx.FieldsFromArgs pattern applied
// to a second flag name, and registry.go's IntervalOverridesFromArgs and
// DisabledFromFlag existed for that and stayed uncalled. R2.3's own row filed the
// cmd/pgsi half with step 5's R11.8 work rather than with that wiring; the chain
// landed at bf55762, the second scan landed with the prescan/scanArgs pair in this
// file, and both helpers are called from runServe now — so the registry gets the
// intervals and the disable list the operator actually passed instead of defaults.
//
// The sqlCfg argument is R2.7's other half. The body used to build
// `cfg := collector.SQLConfig{}` inline, which let every field fall through to
// SQLConfig.withDefaults: correct defaults, unreachable by config, which is
// exactly what R2.7's row filed as pending ("the value exists ... but nothing
// reads a config yet"). R11.8's chain landed at bf55762, so runServe now passes
// the resolved SQLConfig in and the literal is gone.
//
// The logSource argument is R5.10's, and it gates the S10 registration below
// rather than configuring it. Under off the registry is the exact set this
// function built before the flag existed — which is what TestNewRegistryShapes
// pins — and that is the requirement's own requirement: "when off, the card
// renders `not configured` rather than `0`" is a claim about a value no collector
// produced, so a registered collector emitting 0 would fail it.
func newRegistry(kc *kube.Client, opener collector.SQLOpener, ov collector.Overrides, sqlCfg collector.SQLConfig, logSource collector.LogSource) (*collector.Registry, error) {
	pooler, err := collector.NewPoolerCollector(kc.GetDirect, collector.PoolerConfig{})
	if err != nil {
		return nil, err
	}
	// The same method value, a second time. events.go:90-112's EventsFetch names
	// kube.Client.GetDirect (client.go:300) as its production implementation too,
	// and the gap that comment records — GetDirect sends no bearer token, which
	// §3.2's S11 row's "RBAC read on `events`" needs — is an internal/kube fix,
	// not something a call site can work around.
	events, err := collector.NewEventsCollector(kc.GetDirect, collector.EventsConfig{})
	if err != nil {
		return nil, err
	}
	// The same method value, a third time, and the third named fetch type in
	// collector (pooler.go:74's MetricsFetch, events.go:112's EventsFetch,
	// inventory.go's ClusterStatusFetch). R5.9's other four event classes are this
	// collector's output, not events.go's: the k8s-events collector can only ever
	// emit EventK8sEvent, because Descriptor.Source admits one source per
	// collector and events.go:262-268 says so.
	inventory, err := collector.NewInventoryCollector(kc.GetDirect)
	if err != nil {
		return nil, err
	}
	collectors := []collector.Collector{pooler, events, inventory}

	// R5.10's S10 entry, and the only one behind a flag. kc.PodLogs is the method
	// value logs.go:151's PodLogsFetch names as its production implementation,
	// taken here the way kc.GetDirect is taken twice above; unlike GetDirect it has
	// no known gap to work around, because PodLogs builds its own request through
	// the clientset rather than sharing the transport GetDirect's missing bearer
	// token lives on.
	if logSource == collector.LogSourcePodsLog {
		logs, err := collector.NewLogsCollector(kc.PodLogs, collector.LogsConfig{})
		if err != nil {
			return nil, err
		}
		collectors = append(collectors, logs)
	}

	// The nine §3.3 SQL collectors plus pooler-clients ride the opener — ten
	// constructors in the append below — and the nil check is the reason the
	// signature has an opener parameter at all. Each of the ten constructors is
	// `func NewXCollector(opener SQLOpener, cfg SQLConfig) *XCollector` — one
	// return value, no error — so each accepts a nil opener at construction and
	// only fails when Collect runs. Registering ten collectors that cannot
	// collect would turn a wiring gap into nine error logs per round on a healthy
	// /metrics endpoint, which is R8.7's shape (a process that answers 200 and is
	// not actually working) reproduced inside the registry. Gating here makes the
	// registry's contents say what the process can actually do.
	//
	// pooler-clients joins this branch rather than riding with its S5 sibling above
	// it, and the branch is chosen by what the collector needs, not by which §3.3
	// row it came from: pooler_clients.go's constructor takes an SQLOpener because
	// SHOW CLIENTS is a psql round-trip on 5432, so with no opener it cannot
	// collect, which is the exact condition this gate exists to detect. pooler.go
	// above needs kc.GetDirect and nothing else, which is why it is outside.
	if opener != nil {
		collectors = append(collectors,
			collector.NewPoolerClientsCollector(opener, sqlCfg),
			collector.NewActivityCollector(opener, sqlCfg),
			collector.NewBloatCollector(opener, sqlCfg),
			collector.NewDatabaseCollector(opener, sqlCfg),
			collector.NewIOCollector(opener, sqlCfg),
			collector.NewLocksCollector(opener, sqlCfg),
			collector.NewReplicationCollector(opener, sqlCfg),
			collector.NewSequencesCollector(opener, sqlCfg),
			collector.NewSettingsCollector(opener, sqlCfg),
			collector.NewStatementsCollector(opener, sqlCfg).WithPlanSampler(collector.NewPlanSampler(collector.PlanConfig{Now: sqlCfg.Now})),
			collector.NewWALCollector(opener, sqlCfg),
			collector.NewXminCollector(opener, sqlCfg),
		)
	}
	return collector.NewRegistry(collectors, ov)
}

// splitList turns a comma-separated flag value into a slice, dropping empties
// and trimming spaces so "--namespaces=a, b" and "--namespaces=a,b" agree.
// R1.1's flag is a list, and the chart passes it as one quoted argument, so
// this is the only place the separator is interpreted.
func splitList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// sourcedSystem is R5.3's metrics source, mounted on both system routes (A3's S236).
//
// 50e25ac added `internal/api/system_source.go:189`'s NewSourcedSystem and never
// mounted it, so `internal/api/server.go:308`'s System and
// `internal/api/server.go:319`'s SystemMetric stayed nil and the two routes answered
// through `internal/api/system.go:187`'s emptySystemSource and
// `internal/api/system_metric.go:159`'s emptySystemMetricSource — `data: []` on both.
//
// The tier is not chosen here. `internal/api/system_source.go:203-214`'s precedence is
// R5.3's own — S7 when PrometheusURL is set, metrics.k8s.io when only MetricsAPIURL is,
// degraded-with-a-note when neither — and handing it both flag values is what lets that
// rule answer: with --prometheus-url the route serves tier 1's four evaluated families,
// with only --metrics-api-url it serves tier 2's metrics.k8s.io readings, and with
// neither it serves tier 3's four nulls, which is the answer R5.3's "Never render a
// blank chart without saying why" asks for and `data: []` is not.
//
// MetricsAPIURL is --metrics-api-url and is not derived. `internal/api/system_source.go:152-156`
// documents empty as "the API is not configured, which is the common case"
// (metrics-server is optional on every distribution), so deriving
// `https://<api-server>/apis/metrics.k8s.io/v1beta1` from the kube host would claim a
// source the deployment may not have; the flag is what makes tier 2 reachable without
// that guess, and it is the pair's own upstream — `internal/api/server.go:319`'s
// SystemMetric resolves the same way `internal/api/server.go:308`'s System does.
//
// Called twice, once per field, because api.Config declares two fields and
// NewSourcedSystem returns one value. The alternative — one local on a line of its own —
// would shift every line below :616 in this file: 54 cites point at lines below it,
// from 13 files, twelve of them outside this slot's pathspec (the checker's own
// parser, at 7c541ad). A stateless second instance is cheaper than those 54.
func sourcedSystem(prometheusURL, metricsAPIURL string) *api.SourcedSystem {
	return api.NewSourcedSystem(api.SystemSourceConfig{PrometheusURL: prometheusURL, MetricsAPIURL: metricsAPIURL})
}
