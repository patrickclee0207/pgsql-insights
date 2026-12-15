// Package metrics is pgsi's MetricHub: the R9.8 self-observability surface, and
// the package R9.8's own row names as the home of the eight named self-metrics
// (IMPLEMENTATION.md §3.9's R9.8 row: "`internal/metrics/` (A2)").
//
// The hub exists because of a sentence in A1's internal/api/server.go. The
// function that rendered pgsi_build_info was exported "so the Phase 2 MetricHub
// renders the same line rather than a second copy of it". This package is that
// hub, and the move is the entire change: leaving BuildInfoMetric in the api
// package while a second package composed the exposition would be the second
// copy that sentence existed to prevent, and R16.8 files a second copy of a
// contract more often than this project files anything else.
//
// # The eight families, and where each one renders
//
// R9.8 names eight. IMPLEMENTATION.md §3.9's R9.8 row is the authority on the
// count; this is the same accounting read from the package's side:
//
//	here      pgsi_build_info{version,commit}     R11.3   BuildInfo
//	here      pgsi_collector_duration_seconds     R2.2    collector.Stats.RenderDuration
//	here      pgsi_collector_errors_total         R2.2    collector.Stats.RenderErrors
//	here      pgsi_up{namespace,cluster,pod,instance_role}  R9.12  collector.UpTracker.Render
//	here      pgsi_store_size_bytes               R13.5   StoreSize (store.go)
//	here      pgsi_http_request_duration_seconds  R9.8    HTTPRequests.Render (http.go)
//	here      pgsi_scheduler_queue_depth          R2.9    collector.SchedulerMetrics.Render
//	here      pgsi_scheduler_shed_total           R2.9    collector.SchedulerMetrics.Render
//
// One spelling note the two rows force. R9.8's list names this family
// `pgsi_scrape_target_up{cluster,pod}`; R9.12's row — added later, per the
// requirements.md §9 changelog entry reading "+R9.12 `pgsi_up`" — names it
// `pgsi_up{namespace,cluster,pod,instance_role}`, and `pgsi_up` is what
// collector.UpTracker renders. The table follows the code and R9.12, the newer
// of the two texts and the one the collector implements.
//
// No family here is stubbed, and a stub is the wrong move for a reason the
// exposition format states rather than one this package invents: a family with
// no series is absent, not a HELP/TYPE pair beside a value the process never
// measured. collector.Stats.Render, collector.UpTracker.Render and
// collector.SchedulerMetrics.Render each implement that rule on their nil
// receivers, and `promtool check metrics` reports the empty-family shape the
// stub would produce. Each family therefore lands in the commit that gives it a
// value, and adding one costs one Hub field plus one line in Render — the
// growth shape collector/metrics.go:49-51 documents as this package's contract:
// "A2's shape is the contract here: family, returning a string, carrying its own
// `# HELP` and `# TYPE` lines, so the hub is a strings.Builder over N calls with
// no per-family special-casing."
//
// The scheduler pair was the last of the eight to land, and it was blocked on the
// subsystem rather than on a metric, in the same way the two rows above were:
// R2.9's global budget with its shed counter had to exist before there was a
// queue depth to report or anything to increment. collector.SchedulerMetrics is
// that budget's observable half — the channel collections are admitted into and
// the counter of what was refused — so the pair now renders from it, and the
// sentence "needs the scheduler queue and its budget" that those two rows used to
// carry is what the commit adding the type satisfied. The two families that were
// blocked on something other than the scheduler are both rendered too, and each
// one's blocker names what it was. The HTTP duration family needed a renderer, and it is in http.go; the
// api-side middleware that feeds it was wired into Server.Handler by aee9046, so
// a running process now has observations for it. Before that commit the renderer
// existed with no caller and the family rendered absent — the same answer the
// rule above gives for any family with no series, which is why the absence was
// not a bug and why the fix was a call site rather than a change here. The
// store-size family needed a route to a number that already exists, and it is in
// store.go: the route is a one-method interface rather than
// collector.Sink, because that interface declares Publish and Samples only,
// which is the whole reason this row used to read "no route to it yet". A hub
// with no source passed to WithStoreSize renders it absent, which is the state
// every server is in until api.Config grows the sink field.
//
// # Catalogue families, and why two of them are here too
//
// R9.5's per-query family is not one of the eight. It is a catalogue family —
// top-N only, `metrics.topN` default 50, range 0..1000, N=0 disabling it — and
// requirements.md's own repo layout at :245 names this package "MetricHub: our
// registry, label contract, top-N (R9)", which is the spec assigning top-N to
// the hub rather than to a handler. IMPLEMENTATION.md §3.11 files the family's
// absence as "R14.7's inverse: a metric documented and absent", so composing it
// here closes the gap that sentence records.
//
// The body is A5's internal/store/perquery.go (3418da3), and metrics cannot
// import store: store imports api and api imports metrics, so that edge closes
// a cycle. The consumer-side interface is the answer — PerQueryFamily declares
// only the method store already has, so *store.Store satisfies it without
// importing anything, and the exposition keeps one composition point instead of
// the handler composing hub-plus-family, which is the split 0f4b154 removed.
//
// R9.6's per-tag family is the section's second member, and it is the same shape
// for the same reason: the family's series need the R9.3 identity labels
// (docs/requirements/cardinality.md:18 fixes the label cell as `…,tag_hash`),
// which live on the store's rows and not on the api DTO, so the hub holds a
// TagFamily interface and the render is the provider's. Its metric names are
// provisional and marked as such on the interface itself, per R9.11's naming rule
// as applied in chart/templates/prometheusrule.yaml's header.
//
// R9.2's configurable `metrics.prefix` is the config half of the same contract,
// and IMPLEMENTATION.md §3.9's R9.2/R9.3 row assigns that config key to this
// package. The key's home is Hub.prefix — set through WithPrefix, read by every
// render through Hub.Prefix — so a hub with no option set renders
// collector.DefaultPrefix, the value R9.2 names as the default, and a hub with
// one renders whatever that value is. The two surfaces that would feed the
// option are not this package's: R11.8's flag table in cmd/pgsi (A1's) declares
// no --metrics-prefix row yet, and the chart's values key is A4's. Neither
// blocks the requirement's half here — R9.2 asks that the prefix be
// *configurable*, which is a thing a caller can now set, not a flag listing in
// another slot's file.
package metrics

import (
	"context"
	"fmt"
	"strings"

	"github.com/syst-m/pgsql-insights/internal/collector"
	"github.com/syst-m/pgsql-insights/internal/version"
)

// BuildInfo renders pgsi_build_info — R11.3's build metadata, and the first
// family R9.8's list names. R9.8 fixes its label set as {version,commit} and
// nothing else: R9.3's normative identity labels (namespace, cluster, pod,
// instance_role) describe per-instance series, and the running binary's own
// build is not per-instance, so this family carries the pair R9.8 names and no
// others.
//
// This is the moved body of internal/api/server.go's BuildInfoMetric, not a
// re-derivation of it: the three lines are byte-identical to what that function
// returned, which is what TestBuildInfoRendersTheMovedFamily pins and what
// lets internal/api's TestBuildInfoMetricMatchesHandler keep comparing the
// /metrics response against this function. R11.3's acceptance is that the same
// two ldvar values appear in the OCI label, in the /api/v1/version body, and in
// this metric (IMPLEMENTATION.md §5's D6 note is how CI asserts the three
// agree), and reading version.Version and version.Commit here, at render time,
// is what keeps the metric and the endpoint from ever disagreeing — a string
// cached at construction could not, because the test surface and the linker
// both set those vars after a Server is built.
//
// The prefix half of the name is a parameter, not a literal, for the reason
// collector.NewStats has for delegating to collector.NewStatsWithPrefix: R9.2
// makes `metrics.prefix` configurable, so the default has to be a value the code
// names (collector.DefaultPrefix) rather than a string this function bakes into
// three places at once. BuildInfo is the default spelling;
// BuildInfoWithPrefix is the general one, and Render uses it with the hub's
// configured prefix, which is what stops build_info being the one family a
// deployment with metrics.prefix: "acme_" cannot rename.
func BuildInfo() string { return BuildInfoWithPrefix(collector.DefaultPrefix) }

// BuildInfoWithPrefix renders the R11.3 build family under a given R9.2 prefix:
// the metric name is prefix + "build_info", so the default spelling is
// pgsi_build_info and a configured one renames it in lockstep with every other
// family in the exposition. An empty prefix selects collector.DefaultPrefix —
// the selector every other renderer in this package uses (StoreSize,
// HTTPRequests.Render, collector.UpTracker.Render,
// collector.SchedulerMetrics.Render, store.RenderPerQuery) — which is what makes
// BuildInfo() and BuildInfoWithPrefix("") one contract rather than two strings
// that happen to agree today.
func BuildInfoWithPrefix(prefix string) string {
	if prefix == "" {
		prefix = collector.DefaultPrefix
	}
	name := prefix + "build_info"
	return "# HELP " + name + " Build metadata of the running pgsi binary.\n" +
		"# TYPE " + name + " gauge\n" +
		fmt.Sprintf("%s{version=%q,commit=%q} 1\n", name, version.Version, version.Commit)
}

// PerQueryFamily is R9.5's per-query family as its owner provides it — the one
// method internal/store/perquery.go:464 defines, declared here rather than
// imported because importing store from here closes the cycle
// api→metrics→store→api. Declaring an interface in the consuming package is the
// Go answer to that shape and it is the one that keeps R16.8 intact: the family
// body stays A5's, the hub stays the single composition point, and neither
// package gains a second copy of the render.
//
// The signature is store's exactly — ctx, topN, prefix — so *store.Store
// satisfies it with no adapter. topN and prefix are arguments rather than Hub
// fields for the reason store's own docblock gives ("the value belongs to the
// exposition, not to the database"); Render passes R9.5's defaults and the
// Option below is where a configured value arrives once R11.8's chain lands.
type PerQueryFamily interface {
	RenderPerQuery(ctx context.Context, topN int, prefix string) (string, error)
}

// TagFamily is R9.6's per-tag family as its owner provides it. It is the same
// shape as PerQueryFamily for the same reason: the provider lives in
// internal/store, which this package cannot import without closing the cycle
// api→metrics→store→api, so the hub declares the method and the render stays
// the provider's.
//
// The signature has no topN. R9.5's method takes one because R9.5's own sentence
// caps the family at N; R9.6's has no N, and cardinality.md:18's Control cell
// for per-tag is the R3.12 gate ("Off unless R3.12 enabled"), not a cap — so
// inventing one here would be a number the spec does not have.
//
// PROVISIONAL metric names (dated 2026-11-28, written before the provider
// exists). R9.6 names a *family* and no metric, which is R9.11's provisional-naming case: name
// it, mark it provisional here, bound the blast radius. Five of the six are the
// R9.4 aggregate list at internal/api/promql_catalogue.go:129-133 with `query`
// → `tag` — the same derivation R9.5's names use, and the catalogue states the
// reason ("named once and reused by R9.5's per-query variants so the two
// families cannot disagree about what 'execution time' means"):
//
//	pgsi_tag_execution_time_seconds_total  ← aggregate.execution_time
//	pgsi_tag_rows_total                    ← aggregate.rows
//	pgsi_tag_lock_time_seconds_total       ← aggregate.lock_time
//	pgsi_tag_shared_blocks_hit_total       ← aggregate.shared_blocks_hit
//	pgsi_tag_shared_blocks_read_total      ← aggregate.shared_blocks_read
//
// The sixth, pgsi_tag_io_time_seconds_total, has no aggregate counterpart: it
// comes from Cloud SQL's own pertag member list
// (docs/research/cloud-sql-insights.md:334-339), and R2.4's matrix gates the
// underlying column by PG major (requirements.md:81 — blk_read_time/blk_write_time
// → shared_blk_read_time/shared_blk_write_time at PG17), so this is the name most
// likely to change. `latencies` is absent by construction: R9.13's histogram is
// keyed by fingerprint (cardinality.md:17), so there is no per-tag bucket set to
// export.
//
// Blast radius: if the provider chooses different names, this header and the
// provider change and nothing else in this package does.
type TagFamily interface {
	RenderTags(ctx context.Context, prefix string) (string, error)
}

// Option configures a Hub beyond its two collector sources. Options exist so
// that adding a family never changes New's signature again: 0f4b154 shipped
// New(collectors, up), and every family this package gains since — R9.5's and
// R9.6's catalogue ones, R9.8's HTTP-duration one and R13.5's store-size one —
// would otherwise cost a signature change plus a call-site change in
// internal/api, which is how a one-line addition turns into a two-package
// commit.
type Option func(*Hub)

// WithPerQuery adds R9.5's per-query family to the hub. The zero value (no
// option passed) renders the family absent, which is the same rule the two
// collector sources follow when they have nothing to say.
func WithPerQuery(f PerQueryFamily) Option {
	return func(h *Hub) { h.perQuery = f }
}

// WithHTTPRequests adds R9.8's pgsi_http_request_duration_seconds family, the
// one R9.8 family this package renders itself (http.go) rather than importing
// from the collector package. A nil *HTTPRequests is legal and renders the
// family absent, so a server can pass the option before its middleware has
// served a request.
func WithHTTPRequests(m *HTTPRequests) Option {
	return func(h *Hub) { h.http = m }
}

// WithStoreSize adds R13.5's pgsi_store_size_bytes family, R9.8's sixth
// (store.go). The source is a StoreSizer rather than a sink type so the option is
// passable today: *collector.MemSink satisfies it and collector.Sink — the
// interface api.Config and the scheduler hold — does not, so the option does not
// have to wait on A1 deciding which sink type Config carries. A nil source
// renders the family absent, which is the state of a hub built by New alone.
func WithStoreSize(src StoreSizer) Option {
	return func(h *Hub) { h.store = src }
}

// WithScheduler adds R2.9's scheduler pair — pgsi_scheduler_queue_depth and
// pgsi_scheduler_shed_total — as the collector package renders it
// (collector/scheduler_metrics.go). It is an Option rather than a third
// positional argument to New for the reason the Option type's own docblock
// gives: New(collectors, up) shipped at 0f4b154 and every family since — R9.5's,
// R9.8's HTTP one, R13.5's store-size one — arrived as an option so the
// signature and internal/api's call sites stop moving. A nil *SchedulerMetrics
// is legal and renders both families absent, which is SchedulerMetrics.Render's
// own nil-receiver answer and not a check in this package.
func WithScheduler(m *collector.SchedulerMetrics) Option {
	return func(h *Hub) { h.scheduler = m }
}

// WithTags adds R9.6's per-tag family to the hub. Like WithPerQuery it takes an
// interface rather than a concrete type — the provider is store-side and this
// package cannot import store — so a hub built by New alone leaves the field nil
// and the family renders absent, which is the state of every server until the
// provider exists. R9.6's own gate is R3.12's: the option is passed when tags
// are enabled, and passing it when they are not is the provider's problem, not
// the hub's.
func WithTags(f TagFamily) Option {
	return func(h *Hub) { h.tags = f }
}

// WithPrefix sets R9.2's `metrics.prefix` — the config key R9.2's own row names
// ("Prefix all exported metrics `pgsi_` (configurable `metrics.prefix`)") and
// that IMPLEMENTATION.md's Phase 2 R9.2/R9.3 row assigns to this package. It is
// an Option rather than a third argument to New for the reason the Option type
// gives: New(collectors, up) shipped and every addition since has been an option
// so the signature and internal/api's one call site stop moving.
//
// An empty value is legal and means the default, resolving in Prefix() rather
// than here so that the three ways a hub can have no configured prefix — built
// by New alone, passed WithPrefix(""), declared as `var h *Hub` — all answer
// collector.DefaultPrefix from one expression. A caller wiring R11.8's chain
// passes the resolved value here and the same value to
// collector.NewStatsWithPrefix, which is the only way the whole exposition moves
// together: Stats takes its prefix at construction and Render cannot restamp it.
func WithPrefix(prefix string) Option {
	return func(h *Hub) { h.prefix = prefix }
}

// Hub composes the self-observability families one process can render (R9.8).
//
// It is a value over its sources, not a registry: every family arrives as a
// string from the package that owns it, and Render concatenates them in the
// order R9.8 lists them. That is the shape collector/metrics.go:50-51 names as
// this package's contract — "the hub is a strings.Builder over N calls with no
// per-family special-casing" — and the reason the hub takes *collector.Stats
// and *collector.UpTracker rather than strings: a string argument would let a
// caller hand the hub a pre-rendered body and bypass the owner's own rules about
// when a family is absent, which is the second-copy risk again.
type Hub struct {
	// prefix is R9.2's `metrics.prefix`, set through WithPrefix. The empty string
	// means unset and resolves to collector.DefaultPrefix in Prefix(), so
	// RenderContext has one expression for it and no render site repeats the
	// rule. It is a field and not a constant because R9.2 says "configurable";
	// collector.Stats has the same field for the same reason
	// (collector.NewStatsWithPrefix), and the two are fed the same configured
	// value by a caller wiring R11.8's chain — see WithPrefix's doc for why one
	// cannot restamp the other's output.
	prefix string

	// collectors is the R2.2 pair — pgsi_collector_duration_seconds and
	// pgsi_collector_errors_total — as the collector package renders it.
	// A nil *collector.Stats is legal and renders nothing.
	collectors *collector.Stats

	// up is R9.12's pgsi_scrape_target_up: one series per discovered instance.
	// A nil *collector.UpTracker is legal and renders nothing.
	up *collector.UpTracker

	// store is R13.5's pgsi_store_size_bytes — R9.8's sixth family — supplied
	// through WithStoreSize. StoreSize handles the untyped nil and the typed-nil
	// *collector.MemSink that `== nil` misses, so this needs no check of its own;
	// the third shape — a StoreSizer holding (*store.Store)(nil) — is answered by
	// store.Used() itself (0, since f634142), because this package cannot name
	// store's type to assert on it. StoreSize's docblock carries the reasoning.
	store StoreSizer

	// perQuery is R9.5's catalogue family, supplied through WithPerQuery. A nil
	// interface — the state of a hub built by New alone — renders the family
	// absent rather than empty, and that is also the state of a server whose
	// store has not been constructed.
	perQuery PerQueryFamily

	// tags is R9.6's per-tag catalogue family, supplied through WithTags. Like
	// perQuery it is an interface, so a nil field — the state of a hub built by
	// New alone — renders the family absent rather than empty.
	tags TagFamily

	// http is R9.8's pgsi_http_request_duration_seconds, supplied through
	// WithHTTPRequests. Unlike perQuery it is a concrete type, so its nil case
	// is handled by HTTPRequests.Render's own nil receiver rather than by a
	// check here — the same way collectors and up are handled above.
	http *HTTPRequests

	// scheduler is R2.9's pair — pgsi_scheduler_queue_depth and
	// pgsi_scheduler_shed_total — supplied through WithScheduler. It is a
	// concrete collector-package type like collectors and up, so its nil case is
	// SchedulerMetrics.Render's nil receiver, not a check here.
	scheduler *collector.SchedulerMetrics
}

// New returns the hub over the given sources. Both are nil-safe —
// *collector.Stats and *collector.UpTracker each define Render on a nil
// receiver, returning "" — so a server with no scheduler and no recorded
// collector still has a hub, and it renders exactly BuildInfo.
//
// Families that arrive from outside the collector package, and the R9.2 prefix,
// are passed as Options (WithPerQuery, WithTags, WithHTTPRequests,
// WithStoreSize, WithScheduler and WithPrefix today), which is what lets this
// signature stay put while the hub grows. A hub built by New alone has no
// configured prefix, which Prefix resolves to collector.DefaultPrefix.
func New(collectors *collector.Stats, up *collector.UpTracker, opts ...Option) *Hub {
	h := &Hub{collectors: collectors, up: up}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

// Prefix reports the R9.2 `metrics.prefix` this hub renders with: the value
// WithPrefix set, or collector.DefaultPrefix when none was set. It is the single
// place the default is resolved for this package's five argument-taking renderers
// — mirroring collector.Stats.Prefix, which answers the same question for the
// collector pair and is nil-safe for the same reason — so RenderContext passes
// one value to every source instead of five sites each re-deciding what "" means.
func (h *Hub) Prefix() string {
	if h == nil || h.prefix == "" {
		return collector.DefaultPrefix
	}
	return h.prefix
}

// Render is RenderContext with a background context — the form every existing
// call site uses, kept as its own method so a caller with no context to hand
// (internal/api's metricsBody today, a test, a CLI dump) does not have to
// invent one. A caller that has a request context should call RenderContext
// with it: the per-query family reads the store, and a scrape whose client goes
// away should cancel that read rather than finish it.
func (h *Hub) Render() string { return h.RenderContext(context.Background()) }

// RenderContext concatenates the families this hub can render, in R9.8's listed
// order: build info, then the collector pair, then the scrape-target gauge, then
// the store-size gauge, then the HTTP-duration family, then the catalogue
// families.
//
// A source with nothing to say contributes no bytes rather than an empty family.
// That rule is not this package's invention — collector.Stats.Render and
// collector.UpTracker.Render both return "" for a nil receiver and for an empty
// set, and collector/metrics.go:200 and collector/up.go:178 each document that
// a family with no series is absent because promtool reports the alternative.
// The consequence for a bare server is that its whole exposition is
// BuildInfo(), which is what internal/api's TestBuildInfoMetricMatchesHandler
// pins from the handler side and TestHubOnEmptySourcesRendersBuildInfoOnly from
// this one.
//
// The prefix every source receives is h.Prefix() — R9.2's `metrics.prefix`, set
// through WithPrefix and collector.DefaultPrefix for a hub built by New alone.
// This is the shape this doc used to describe as pending ("when R11.8's
// precedence chain lands, the prefix becomes a Hub field threaded to both
// sources"); the field exists now, and the one source it cannot restamp is the
// one that sentence already named: collector.Stats takes its prefix at
// construction (collector.NewStatsWithPrefix), so a hub configured with
// WithPrefix("acme_") over collector.NewStats() renders acme_build_info beside
// pgsi_collector_duration_seconds. One configured value fed to both is the
// caller's job and the reason New takes a *Stats rather than a rendered string.
// For a hub with no configuration the threading is byte-preserving: every
// renderer in this package treats "" and collector.DefaultPrefix as the same
// answer, so the five sites that passed "" now pass the resolved default and
// emit identical bytes — which is what lets internal/api's
// TestBuildInfoMetricMatchesHandler keep comparing the response to BuildInfo().
//
// A family that errors is absent too, and its error is not returned. Render's
// contract is a string because /metrics' contract is a body with a 200, and the
// only errors the one family that can fail returns are an out-of-range topN
// (a construction bug, caught by TestHubPerQueryFamilyGetsR9_5sDefaults) and a
// closed store (shutdown, where the endpoint is already failing readiness).
// Returning an error would make the handler choose between dropping the whole
// exposition and inventing a status code R9.1 does not define; omitting the
// family is the same call the nil sources already get.
func (h *Hub) RenderContext(ctx context.Context) string {
	if h == nil {
		// The zero hub has no sources, and the only family a sourceless process
		// has is its own build info. Reachable because api.Config's Scheduler can
		// be the zero value, and because a caller can declare `var h *Hub`. The
		// prefix is the one a nil hub reports (collector.DefaultPrefix), so this
		// line and BuildInfo() are the same expression.
		return BuildInfoWithPrefix((*Hub)(nil).Prefix())
	}

	prefix := h.Prefix()

	var b strings.Builder
	b.WriteString(BuildInfoWithPrefix(prefix))
	b.WriteString(h.collectors.Render())
	b.WriteString(h.up.Render(prefix))
	// R13.5's store-size gauge, R9.8's sixth family. No nil check here:
	// StoreSize returns "" for a nil source, and for the typed-nil
	// *collector.MemSink that an `== nil` on this field would not catch.
	b.WriteString(StoreSize(h.store, prefix))
	// R9.8's HTTP-duration family. No nil check: HTTPRequests.Render is defined
	// on a nil receiver and returns "", which is this package's answer for a
	// family with no series and the same shape the two collector sources get.
	b.WriteString(h.http.Render(prefix))
	// R2.9's scheduler pair. No nil check: SchedulerMetrics.Render is defined on
	// a nil receiver and returns "", the same answer collectors and up and h.http
	// give for a family with no series. It takes the hub's prefix like every other
	// argument-taking render here, so the configured value renames this pair in
	// lockstep with the family above it.
	b.WriteString(h.scheduler.Render(prefix))
	// The catalogue families are last, and they are last in the body as well as in
	// the sentence above: 7a8e158 appended the HTTP render after this block rather
	// than before it, which contradicted both this doc and
	// TestHubPerQueryFamilyGetsR9_5sDefaults' "catalogue families come after the
	// eight" — the store-size line is what put the order back, since R9.8 lists
	// store_size before http_request_duration and does not list the catalogue
	// families at all.
	if h.perQuery != nil {
		// Both arguments come from a single home rather than from a literal here:
		// collector.DefaultTopN is R9.5's default N, and prefix is h.Prefix(),
		// which is collector.DefaultPrefix for an unconfigured hub. That is what
		// keeps this call site from becoming a second copy of either default while
		// still letting a configured prefix reach this family.
		if body, err := h.perQuery.RenderPerQuery(ctx, collector.DefaultTopN, prefix); err == nil {
			b.WriteString(body)
		}
	}
	// R9.6's per-tag family, the section's second catalogue member and the last
	// render in the body. Same two rules as the block above: a nil interface
	// contributes no bytes, and a family that errors is absent rather than
	// half-written. There is no topN to pass — R9.6's sentence has no N, and the
	// per-tag row's Control cell in cardinality.md:18 is the R3.12 gate rather
	// than a cap — so prefix is the only argument, and it is the hub's resolved
	// prefix, as in the five renders above.
	if h.tags != nil {
		if body, err := h.tags.RenderTags(ctx, prefix); err == nil {
			b.WriteString(body)
		}
	}
	return b.String()
}
