// Package api is pgsi's HTTP surface (R8.1).
//
// Phase 0 shipped the four endpoints the packaging requirements need; Phase 1b
// added the SPA at `/` (R10.1). Together they satisfy R11.14's deploy-and-
// observe acceptance ("GET /healthz answers through the Service") with real code
// rather than a stub binary:
//
//	GET /healthz          liveness probe target (R8.7, R11.2 httpGet probes)
//	GET /readyz           readiness probe target (R8.7)
//	GET /api/v1/clusters  the fleet inventory (R8.2; see clusters.go)
//	GET /api/v1/insights/queries/series  batched per-minute series for up to 50
//	                                    fingerprints (R8.11; see series.go)
//	GET /api/v1/version   build metadata (R11.3)
//	GET /metrics          the R9.8 hub (internal/metrics/):
//	                      R11.3's pgsi_build_info, the R2.2 pair,
//	                      pgsi_up
//	GET /debug/pprof/*    Go runtime profiles (R8.7; follows --auth per R8.9)
//	GET /                 the embedded SPA and its assets (R10.1 — see spa.go)
//
// R10.16's client-side routes (/c/<ns>/<name>) also answer from `GET /`, which
// returns the shell for any non-API path so the router can render the view.
//
// The auth gate is in auth.go (R8.8) and the CORS policy in cors.go (R8.9);
// both are mounted by Handler() below. The R8.2 resource catalogue and the
// PromQL pair are Phase 1 and Phase 5 work. R14.7 requires every route in code
// to be documented: openapi.yaml is that document, and this comment lists the
// routes so the package still reads standalone.
package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/pprof"
	"time"

	"github.com/syst-m/pgsql-insights/internal/api/dto"
	"github.com/syst-m/pgsql-insights/internal/collector"
	"github.com/syst-m/pgsql-insights/internal/discovery"
	"github.com/syst-m/pgsql-insights/internal/metrics"
	"github.com/syst-m/pgsql-insights/internal/version"
)

// Fleet is the read side of discovery, as the API needs it: the current
// inventory plus the readiness flag R8.7 makes both /readyz and the R8.5
// ErrNotReady path answer from. *discovery.Discoverer satisfies it, and so does
// the stub in clusters_test.go, which is the point of naming the interface here
// rather than taking the concrete type — the handler is testable without a kube
// client, and Phase 2's store-backed fleet needs no change to be plugged in.
type Fleet interface {
	Inventory() discovery.Inventory
	Ready() bool
}

// Config configures the HTTP server. The full flag/env/ConfigMap precedence
// chain is R11.8 (Phase 2); Phase 0 takes only the listen address and the
// shutdown budget.
type Config struct {
	// Listen is the address the server binds, e.g. ":8080" (R8.7).
	Listen string
	// ShutdownTimeout bounds the graceful-shutdown drain (R13.8). Zero means 10s.
	// The chart keeps this below the pod's terminationGracePeriodSeconds.
	ShutdownTimeout time.Duration

	// ServeUI is R8.6's `--serve-ui`: whether this process serves the embedded
	// SPA at all. A *bool and not a bool, because the requirement's default is to
	// serve and a plain bool's zero value is the opt-out — declaring the field
	// `bool` would make `api.Config{}` an API-only server, inverting every
	// deployment that exists today. So nil means serve, and New normalises nil to
	// a pointer to true the way it normalises Metrics and HTTPMetrics, for the
	// same "a default that lives in one place cannot be forgotten by the next
	// caller" reason those two give. serveUI() below repeats the rule so a Server
	// built without New answers it too instead of dereferencing nil.
	//
	// False unregisters `GET /` rather than mounting a handler that declines.
	// `GET /` is the mux's subtree pattern (R10.1), so removing it is what makes
	// `/`, every R10.16 client-side route (`/c/<ns>/<name>`) and every asset path
	// answer 404 — the honest answer for a process with no UI, where a
	// mounted-but-declining handler would have to invent a body for paths it no
	// longer serves. This is D9's reserved `api` role expressed as a flag, the
	// same role whose sink-less StoreSize is documented below.
	//
	// A2's annotation for this route
	// (internal/api/openapi_annotations.go:2111) records this field and the gate
	// in Handler as R8.6's implementation. It cites the file by line and does not
	// quote it: a quoted sentence in a sibling's file is a second contract with no
	// checker, so it rots the day they rewrite the sentence, whereas a line cite
	// either resolves or a reviewer sees that it does not.
	ServeUI *bool

	// Auth is R8.8's per-route-group policy. Nil means every route is
	// unauthenticated, which is what Phase 0's Config (and its tests) had
	// before the auth flag existed — so leaving it unset is not a behaviour
	// change. cmd/pgsi builds it from --auth/--auth-metrics/--auth-token*.
	Auth *Authz
	// CORS is R8.9. Nil, or a config with no allowed origins, adds no headers:
	// R8.6 serves the SPA from this same binary, so the default deployment is
	// same-origin and needs none. See cors.go for why "*" is not the default.
	CORS *CORSConfig

	// Actions is R12.8's `--allow-actions` value: the mutations this process is
	// permitted to perform, named individually. It sits with Auth and CORS
	// because it is the third of the three policy flags — Auth says who may call,
	// CORS says which origins may, Actions says which mutations a caller may
	// cause — and all three are read per request rather than at construction for
	// the same reason.
	//
	// A []string and not a bool, because R12.8 generalised the flag from
	// "terminate session only" (0.1.0) to "the full set of mutations the product
	// performs: pg_terminate_backend (R4.5), the spec.parameters patch (R3.15),
	// and any future action — each individually named in the flag's value, not
	// covered by one global boolean." R4.1's own sentence still spells it
	// `--allow-actions=false`, which is the 0.1.0 phrasing that sentence kept;
	// the generalised form is what R12.8 rules, and a list represents both — the
	// string `false` is simply not a member of any action set, so a config parsed
	// from the old spelling yields an empty list, which is the off state.
	//
	// Empty is the default and is R12.8's "off by default so a read-only product
	// cannot become a mutation surface by surprise". Its only reader today is
	// active_queries.go's actionFor, which turns membership into R4.1's `Action`
	// column; R3.15's enablement path reads the same field when it is built, and
	// a second field per action is the second copy that would let the two gates
	// disagree.
	Actions []string

	// AllowAnalyzeWrite is R3.10's `--allow-analyze-write`
	// (requirements.md:101): whether EXPLAIN ANALYZE may be run on a statement
	// that is not a SELECT. The requirement rules it in one clause — "EXPLAIN
	// ANALYZE is **never** run automatically (it executes the statement); it is
	// available on explicit user request, and only for `SELECT`s unless
	// --allow-analyze-write=true" — so false is the spec's default (the quoted
	// `=true` is the value that lifts the restriction) and true is the opt-in
	// that lets an explicit request execute a write.
	//
	// It sits with Actions because the two are this struct's two mutation gates
	// and they gate different questions: Actions says which mutations a caller
	// may cause at all (R12.8), this says whether an explain request may execute
	// the statement it is explaining. A plain bool, not a *bool — ServeUI is a
	// pointer only because its default is true and a plain bool's zero value
	// would invert it; here the zero value is the spec's answer, so api.Config{}
	// needs no normalisation and New has nothing to derive.
	//
	// cmd/pgsi's flag is the carrier (its cmd/pgsi/config.go row cites R3.10,
	// which is what gives the flag a PGSI_ALLOW_ANALYZE_WRITE spelling and a
	// `config dump` line under R11.8), and this field is where the resolved value
	// lands for the API to read per request — A3's S403's fix is that read: the handler
	// passes it to Explain, exactly as Actions has with parseAllowActions.
	AllowAnalyzeWrite bool

	// PromQL is R8.3's pair: GET|POST /api/v1/metrics/query and
	// GET|POST /api/v1/metrics/system. It registers its own four routes, so
	// Handler mounts it rather than listing them (see Mount). Nil leaves the
	// four documented routes unregistered, which is the honest state for a
	// process that has no catalogue and no Prometheus to proxy through — an
	// unknown path answers 404, which is what R8.3 says a query nothing can
	// answer deserves. cmd/pgsi builds it from --prometheus-url.
	PromQL *PromQL

	// Series is R8.11's batched series route (GET /api/v1/insights/queries/series,
	// implemented in series.go). Nil selects the empty source, so the route still
	// answers `data: []` instead of 404 — the document lists it, and R14.7 forbids
	// a documented route that 404s. Phase 3's per-minute store replaces the default
	// by assigning this field; nothing else in the wiring changes when it does.
	Series QuerySeriesSource

	// Queries is R8.2's query list (GET /api/v1/insights/queries, implemented in
	// queries.go). Nil selects the empty source, so the route answers an empty
	// page instead of 404 — the same rule Series follows and for the same reason:
	// the document lists the path, and R14.7 forbids a documented route that 404s.
	// Phase 3's query store replaces the default by assigning this field.
	Queries QueryListSource

	// ExtensionPresence is R3.1's per-database presence report, the third key of
	// the query-list response (GET /api/v1/insights/queries, implemented in
	// queries.go). Nil selects the empty source, so the field answers `[]` — the
	// rule Queries and Series above follow for a producer this process has not
	// wired, and the same answer the route shipped with while the field was
	// hardcoded empty.
	//
	// It is a separate field from Queries because the one response has two
	// producers: R3.2's rows come from the Phase 3 query store, R3.1's rows from
	// the collector's per-database `pg_extension` probe (A1's `6e88618` fan-out,
	// which is what finally fills the `database` half that
	// openapi_annotations.go:4154's `required: [namespace, cluster, database]`
	// asked for). A process can run one producer and not the other, and one field
	// per interface is what lets it — the reason QueryDetail and QueryPlans are
	// separate fields too.
	//
	// `cmd/pgsi/main.go:928` assigns it — `api.NewProbePresenceSource(pr, …)`, the
	// producer that turns the collector's published samples into
	// `dto.ExtensionPresenceView` rows. The field used to be the seam with nothing
	// on the other side of it, and wiring cmd/pgsi's assignment was described as
	// A1's call to make from their side, not a constraint this field places there.
	ExtensionPresence ExtensionPresenceSource
	// Findings serves GET /api/v1/insights/findings (R5.11, R5.12, R3.16).
	// Nil returns an empty list once discovery is ready.
	Findings FindingSource

	// QueryDetail is R10.7's query detail (GET /api/v1/insights/queries/
	// {fingerprint}, implemented in query_detail.go). Nil selects the not-found
	// source, so the route answers 404 for every fingerprint instead of
	// panicking or inventing a body — the same rule Queries follows, with the
	// answer that route's shape allows: a list can be empty, an object cannot.
	//
	// It is a separate field from Queries because R8.2 has two routes here and
	// QueryDetailSource is a separate interface, so a store can serve the list
	// before the detail (and A5's Phase 3 store, now assigned at
	// `cmd/pgsi/main.go:891`, assigns both without either route being stubbed).
	QueryDetail QueryDetailSource

	// QueryPlans is R3.10's plan samples (GET /api/v1/insights/queries/
	// {fingerprint}/plans, implemented in query_plans.go). Nil selects the
	// not-found source, so a nil field answers 404 — the rule QueryDetail follows
	// for keyed routes and the one Queries does not: a list with no store behind
	// it can answer 200 with an empty page, a question that names a row cannot.
	// The route is registered because R14.7 requires a documented route to answer,
	// and since `cmd/pgsi/main.go:925` assigned it (A5's `74c0cd7`) it does: 200
	// with `data: []` for a zero-sample row, 404 only for an unseen triple.
	//
	// It is a separate field from QueryDetail because R8.2 counts the two routes
	// separately and QueryPlansSource is a separate interface — the manifest's own
	// words were that the detail response "carries the same list inline in `plans`"
	// and an inline array on one response is not the route — so a store can serve
	// one without the other. The default is applied in queryPlansSource rather than
	// in New, which is the pattern the two fields above it set and which is also
	// where the typed-nil caveat from 2b63f1e lives for this field: `cfg.QueryPlans
	// = (*store.Store)(nil)` is not == nil, so the accessor hands back the typed nil
	// and the implementation must answer on a nil receiver, the way
	// store.RenderPerQuery does for PerQueryMetrics.
	QueryPlans QueryPlansSource

	// Explain is R8.2's `/explain` route — the on-request EXPLAIN R3.10 makes
	// available "on explicit user request" (requirements.md:101), the route
	// requirements.md:164 lists and api/x-planned-paths.yaml still carries under
	// r8.2-catalogue. It sits beside QueryPlans because the two are R3.10's pair:
	// that field serves the plans the collector captured, this one serves the
	// plan the user asks for, and both answer with dto.PlanSampleView.
	//
	// Nil means this process has no explain producer, and the answer that
	// produces is the keyed-route rule QueryPlans and QueryDetail follow, not the
	// list rule Queries follows: a request that names a query and gets nothing
	// has one true answer, and "no rows" is not it. It is not a 404 either — an
	// unwired source knows nothing about the fleet, so it cannot say the query has
	// no plan, only that it cannot ask. That is a 503 Unavailable naming which
	// source is missing, the way errNoTerminateSource answers R4.5's unwired
	// case, and it is the answer A2's explain.go applies from its own accessor.
	//
	// The default implementation lives beside the handler rather than here, which
	// is the pattern every source field on this struct follows (queryPlansSource
	// in query_plans.go, terminateSource in sessions.go, systemSource in
	// system.go): the accessor exists so assigning a source after New takes effect
	// without rebuilding the server, and the handler file is where the accessor
	// belongs. Until explain.go exists this field has no reader — the state Events
	// was in before cmd/pgsi assigned it — and the route is deliberately not
	// registered: R14.7 forbids documenting a route that 404s, so the path stays
	// in api/x-planned-paths.yaml and moves to `paths` in the commit that
	// registers it, which is the handler's commit and not this one.
	Explain ExplainSource

	// ActiveQueries is R4.1's live session list (GET /api/v1/active-queries,
	// implemented in active_queries.go). Nil selects the empty source, so the
	// route answers 200 with an empty list — the rule Queries follows, and the
	// one QueryDetail and QueryPlans do not: a list with no store behind it can
	// answer "no sessions", a question that names a row cannot.
	//
	// It is a separate field from Queries because ActiveQueriesSource is a
	// separate interface and the two routes answer different questions from
	// different data: R3's list comes from the SQLite query store (R8.1's
	// fingerprint rollups) while R4.1's comes from a live `pg_stat_activity` read
	// (R2.7's activity collector, A1's, already built in
	// internal/collector/activity.go). A deployment can serve one and not the
	// other — an `api`-only role with no collector answers the query list from
	// the store and answers this route empty — and one field per interface is what
	// lets it.
	//
	// The default is applied in activeQueriesSource rather than in New, the way
	// the four source fields above it do it, so assigning a store after New takes
	// effect without rebuilding the server; their shared typed-nil caveat
	// (2b63f1e) applies here too.
	ActiveQueries ActiveQueriesSource

	// Terminate is R4.5's action (POST /api/v1/sessions/{pid}/terminate,
	// implemented in sessions.go). It sits next to ActiveQueries because the two
	// routes are the two halves of one requirement group: R4.1's list renders the
	// `Action` column and R4.5's route is the action that column names, both
	// gated by the same Actions field above through the same actionFor call.
	//
	// Nil selects a source that answers "this process has no SQL endpoint", which
	// is the keyed-route rule (a request that names a pid and gets nothing has one
	// true answer, and "no rows" is not it) rather than the list rule. In practice
	// the default is rarely reached, because Actions defaults to empty and the
	// gate is checked before the source is consulted: a stock server answers 403
	// Unsupported. The field exists so the documented route is registered and
	// answering for the wrong reason-free R14.7 reason on a process that serves
	// the API without collecting.
	Terminate TerminateSource

	// WaitEvents is R4.3's wait-event rollup (GET /api/v1/insights/wait-events,
	// implemented in wait_events.go). It sits next to ActiveQueries and Terminate
	// because the three are one requirement group's routes and, in cmd/pgsi, one
	// value: activity_source.go's activitySource answers all three from the
	// collector and main.go assigns all three from one `src`. Nil selects the empty
	// source — an empty rollup over an empty session set — which is the list-route
	// rule the two above it follow and not the keyed routes' rule, for the reason
	// they give: a cluster with nothing waiting has an answer, and only a route that
	// names a row can be told the row is missing.
	//
	// It is a separate field from ActiveQueries because WaitEventsSource is a
	// separate interface, and the two routes answer different questions from the
	// same read: R4.1's is the list of backends, R4.3's is the rollup over them.
	// dto/wait_events.go:127-133 gives the reason one body cannot serve both.
	WaitEvents WaitEventsSource

	// Tags is R3.12's tag rollups (GET /api/v1/insights/tags, implemented in
	// tags.go). Nil selects the empty source, so the route answers 200 with an
	// empty list — the list-route rule Queries and ActiveQueries follow, not the
	// rule QueryDetail and QueryPlans follow, for the reason they give: a list with
	// no store behind it can answer "no tags", a question that names a row cannot.
	//
	// It is a separate field from Queries because TagsSource is a separate
	// interface, and the two read different tables of the same store: R3.2's
	// fingerprint rollups there, R3.12's dimension rollups here. The store satisfies
	// both — internal/store/rollups.go asserts each on its own line, which is what
	// lets a build wire one and not the other.
	//
	// The default is applied in tagsSource rather than in New, the way the five
	// source fields above it do it, so assigning a store after New takes effect
	// without rebuilding the server; their shared typed-nil caveat (2b63f1e)
	// applies here too.
	Tags TagsSource

	// Databases, Users and ClientAddresses are R3.7's three remaining per-dimension
	// rollups — GET /api/v1/insights/databases, /users and /client-addresses,
	// implemented in databases.go, users.go and client_addresses.go. R3.7's fourth,
	// the by-application-name rollup, is the Tags field above (requirements.md:314's
	// ruling names `application` as TagView's dimension spelling, and
	// requirements.md:359 (R6.4) letters the four as (a) the session list and (b) the
	// by-client-address rollup, with the routes at requirements.md:380).
	//
	// They are three fields because they are three interfaces over one store table:
	// the rows all live in store.DimensionRollup (rollups.go:307), and the
	// store's per-dimension accessors are separate methods, so a build that wires the
	// databases rollup and not the users rollup is a build the Config can express —
	// the same reason Tags sits beside Queries rather than inside it.
	//
	// All three follow the list-route rule (200 with an empty list when nil), not the
	// keyed-route rule Terminate documents, and each default is applied in its own
	// accessor rather than in New, the way Tags and the five fields above it do it;
	// their shared typed-nil caveat (2b63f1e) applies to all three.
	Databases       DatabasesSource
	Users           UsersSource
	ClientAddresses ClientAddressesSource

	// System is R5.3's family aggregate (system.go), and it is not part of the trio
	// above: their comment counts three because those three are R3.7's remaining
	// rollups, and this route's requirements are R5's. It follows the same list-route
	// rule — 200 with an empty list when nil, applied in systemSource() rather than in
	// New — and R5.3's S7 / metrics.k8s.io / degraded-with-a-note tiering is the
	// implementation's side of the interface, not a second knob on this struct.
	System SystemSource

	// SystemMetric is R8.2's `{metric}` route (system_metric.go) — the per-instance
	// series half of the same pair R5.3's aggregate sits in. It is a separate field and
	// not a second method on SystemSource because the two routes read two different
	// sources: the aggregate answers one row per family for a whole cluster, this one
	// answers one series per instance for one family, and system.go:41-45 names that
	// difference as the reason the pair could not be staged apart. Splitting the
	// interfaces is what lets a Config that has one and not the other still serve both
	// routes — which is the R14.7 rule (never document a route that 404s) satisfied
	// without forcing an implementation of either.
	SystemMetric SystemMetricSource

	// Events is R8.2's `/events` route (events.go) — R5.9's timeline, and the last
	// route in the twenty-route catalogue this package had left to wire. The store
	// method it reads from exists now — 987e8cc's `func (s *Store) Events`
	// (internal/store/events.go:195, asserted at internal/store/events.go:97) — and
	// cmd/pgsi/main.go:620's api.Config literal does not assign it yet, so the binary
	// answers this route from emptyEventsSource until that one line lands. The field
	// is an interface so that wiring is a cmd/pgsi edit and not a handler change,
	// the reason tags.go:31-46 gives for its own source field and events.go's does.
	Events EventsSource

	// Metrics is the collector self-observability state whose two R2.2 families
	// (pgsi_collector_duration_seconds, pgsi_collector_errors_total) /metrics
	// renders alongside pgsi_build_info — R9.8's composition, and the call
	// BuildInfoMetric's own comment was written for ("Exported so the Phase 2
	// MetricHub renders the same line rather than a second copy of it").
	//
	// New defaults it to collector.NewStats(), which is not the same as leaving
	// it nil and letting the handler cope: (*Stats).Render locks s.mu, so a nil
	// *Stats panics where the zero value answers "". It is also not
	// &collector.Stats{} — the zero value's prefix is empty, so it would render
	// `collector_duration_seconds`, and R9.4's prefix rule names `pgsi_` as the
	// only correct spelling. NewStats sets it; that is why the default is the
	// constructor and not the literal.
	//
	// A process that does run a scheduler assigns that scheduler's own *Stats
	// here, so /metrics and the collection loop read one value — the same
	// single-source rule R8.7(i) states for readiness. The import itself is the
	// one internal/collector/conn.go:115
	// predicts ("internal/api … will import the collectors at step 4"), and
	// naming the type here rather than an interface is deliberate: Stats has no
	// second implementation to plan for, and an interface with one implementation
	// and no test double is a second name for a concrete type.
	Metrics *collector.Stats
	// Scheduler is the Phase 2 collection loop, and the only source of
	// pgsi_scrape_target_up (R9.4, R9.12) — the metric is per-target state, so it
	// lives with the loop that observes it and is read through Scheduler.Up().
	//
	// Unlike Metrics, nil needs no default: (*Scheduler).Up is defined on a nil
	// receiver and returns nil, and (*UpTracker).Render is defined on a nil
	// tracker and returns "". A server with no scheduler therefore renders the
	// family as absent rather than panicking or emitting an empty HELP/TYPE pair
	// for a set of targets it has never seen.
	Scheduler *collector.Scheduler
	// PerQueryMetrics is R9.5's per-query family, the fourth family the R9.8 hub
	// composes (internal/metrics's PerQueryFamily, implemented by
	// internal/store/perquery.go's RenderPerQuery). It is an interface rather than
	// a *store.Store for the same reason PromQL is one and Metrics is not: PromQL
	// has a second implementation to plan for (the catalogue-only source vs the
	// Prometheus proxy) and a test double, and so does this — the empty source
	// queries_test can hand it, versus a hard dependency on the SQLite store in
	// every api test.
	//
	// Nil renders the family absent, which is the hub's rule for every optional
	// source ("a source with nothing to say contributes no bytes rather than an
	// empty family"), so this field needs no default in New the way Metrics does.
	//
	// The hub's check is `h.perQuery != nil`, so a typed nil
	// (`cfg.PerQueryMetrics = (*store.Store)(nil)`) passes it and the call reaches
	// a nil receiver — a hazard A2 raised and A5 closed at d2415b1, where
	// RenderPerQuery now opens with `if s == nil { return "", nil }`, matching
	// collector/metrics.go's Render and collector/up.go's. All three of the hub's
	// sources are therefore nil-safe, so both nils — the nil interface and a typed
	// nil — render the family absent, and the assignment cmd/pgsi makes has no
	// constraint on which one it uses.
	PerQueryMetrics metrics.PerQueryFamily
	// TagMetrics is R9.6's per-tag family, the second catalogue member the R9.8 hub
	// composes (internal/metrics's TagFamily, implemented by
	// internal/store/pertag.go:248's RenderTags, A5's 2a36c33). It sits beside
	// PerQueryMetrics rather than beside Tags for the reason that field has for
	// sitting beside Queries: Tags is the API's R3.12 rollup (dto.TagView rows off
	// GET /api/v1/insights/tags) and this is the metrics-plane export of the same
	// rows — R9.1's two-plane rule splits them, so the two fields differ in type,
	// owner and renderer while reading one table.
	//
	// Nil renders the family absent (internal/metrics/metrics.go:408 guards on
	// h.tags != nil), so this needs no default in New. The typed-nil hazard the
	// PerQueryMetrics doc above spells out is already closed on this provider:
	// internal/store/pertag.go:249 opens with an s == nil return, so
	// cfg.TagMetrics = (*store.Store)(nil) renders absent as well and the
	// assignment cmd/pgsi makes has no constraint on which nil it uses.
	TagMetrics metrics.TagFamily
	// HTTPMetrics is R9.8's pgsi_http_request_duration_seconds family, the fifth
	// one the hub composes (internal/metrics's HTTPRequests, fed by
	// internal/api/metrics_mw.go's instrumentRequests and rendered by
	// metrics.WithHTTPRequests).
	//
	// It is a concrete pointer rather than an interface because there is only one
	// implementation to plan for — the reason Metrics is a *collector.Stats and
	// PromQL is an interface — and it is a field rather than a value for the same
	// reason: a caller that has not wired it gets a family that is absent from
	// /metrics, which is the documented answer for a source with nothing to say,
	// not a broken one.
	//
	// New defaults it to metrics.NewHTTPRequests(), so a server built by New
	// always records. The type is nil-safe on both paths (Observe drops, Render
	// returns ""), so the default is a convenience rather than a requirement and a
	// caller can still set it to nil to opt out.
	HTTPMetrics *metrics.HTTPRequests
	// StoreSize is R13.5's pgsi_store_size_bytes gauge, the sixth family the R9.8
	// hub composes (internal/metrics's StoreSizer, rendered by metrics.StoreSize at
	// internal/metrics/store.go:90 and passed to the hub through
	// metrics.WithStoreSize at :169). It is an interface for the reason
	// PerQueryMetrics is one and HTTPMetrics is not: WithStoreSize's parameter type
	// is the interface, so naming the interface here names what the call site takes
	// — and there are two implementations to plan for, collector.MemSink
	// (collector/sink.go:174, asserted at metrics/store.go:59) and *store.Store
	// (internal/store/retention.go:400, since f634142), which no single concrete
	// field could hold.
	//
	// It has no default in New, and that is the field's only content beyond the
	// type: metrics.StoreSize returns "" for a nil source (store.go:91-92), so an
	// unwired server — D9's `api` role, or any caller with no sink — renders the
	// family absent, which is the hub's documented answer for a source with nothing
	// to say. Defaulting it would mean constructing a sink this server never writes
	// to, and a gauge reporting the size of an unused store is a wrong number rather
	// than an absent one. The rule is also why cmd/pgsi assigns the sink it already
	// builds for the scheduler rather than a second one: the gauge must report the
	// store that is actually being filled.
	//
	// The typed-nil caveat is this field's, not a copy of the one above: the hub has
	// no nil check on the store line (metrics.go:283-286 says so), so the renderer
	// handles the shapes, and its two answers differ — a typed-nil
	// *collector.MemSink renders the family absent (store.go:94-95) while a
	// typed-nil *store.Store renders it at 0 (store.Used()'s nil-receiver answer,
	// pinned from inside store by d2451de's TestStoreSizeOfNilStore).
	// TestNewAcceptsTypedNilPerQuery below covers both from this side, in one New
	// call, because both fields are on the same Config.
	StoreSize metrics.StoreSizer

	// Fleet is the inventory /api/v1/clusters serves (R8.2) and, through
	// Readiness below, the thing /readyz reports on. In `pgsi serve` it is the
	// *discovery.Discoverer; nil means this process runs no discovery — Phase 0's
	// shape and D9's reserved `api` role — so the route answers 503 NotReady
	// rather than rendering a fleet it never collected.
	Fleet Fleet
	// Readiness is R8.7's single readiness signal, read by both /readyz and the
	// API's R8.5 ErrNotReady path. Nil makes New derive it from Fleet (see
	// readiness.go), which is the wiring that stops the probe and the API from
	// disagreeing; set it explicitly only to add a subsystem's source.
	Readiness *Readiness

	// Log is the structured logger (R13.7). Nil discards, so a caller that has
	// not wired internal/logx yet still gets a working Server; cmd/pgsi builds it
	// from --log-level and --log-field.
	Log *slog.Logger
}

// ExplainSource is the read side of R8.2's `/explain` route — the on-request
// EXPLAIN R3.10 rules available "on explicit user request"
// (requirements.md:101, requirements.md:164).
//
// Why the type is declared here and not beside its handler: every other source
// interface lives in the file that implements its route (QueryPlansSource in
// query_plans.go, TerminateSource in sessions.go, TagsSource in tags.go), and
// the one exception is Fleet above, which this file owns because the Config
// field is the contract and the file that owns the field owns the type.
// internal/api/explain.go is A2's charter — docs/HANDOFF.md's A2 row names this
// exact type as the thing blocking that slot's `/api/v1/explain` work — so
// declaring it here is what unblocks the handler without A1 authoring it, and
// the handler's own file is where the accessor and the empty implementation go
// when it lands.
//
// The method answers with dto.PlanSampleView, the type R3.10's captured samples
// already use, rather than a new ExplainView. The dto's own docblock is the
// reason: it says a sample obtained by request "is MethodAnalyze, so the
// automatic and the requested cases are distinguishable in the list rather than
// being conflated into one 'here is the plan' field" — so a requested EXPLAIN
// and a requested EXPLAIN ANALYZE are MethodExplain/MethodPrepareExecute and
// MethodAnalyze on the type that already enumerates them. Authoring a second
// response struct would be R16.8's second name for a contract the DTO states.
//
// The three scope parameters mirror QueryPlansSource's for R3.4's reason: a
// fingerprint is canonical within a cluster, so the triple is the row. The two
// booleans are R3.10's rule in full: `analyze` is the request's half and
// `allowAnalyzeWrite` is Config.AllowAnalyzeWrite above, the process's. A3's S403
// ruled the second one reaches the source as a parameter, not as a copy the
// handler consults after the call — a conjunction split across two components is
// evaluated in exactly one of them. Both are parameters rather than a per-call
// options struct for the reason this paragraph already gave: the keyed-route
// siblings take their scope as parameters and their extra inputs as one more.
type ExplainSource interface {
	// Explain returns the plan for one query: EXPLAIN (FORMAT JSON) of the
	// statement, or EXPLAIN ANALYZE when analyze is true and the gate permits it.
	Explain(ctx context.Context, namespace, cluster, fingerprint string, analyze, allowAnalyzeWrite bool) (dto.PlanSampleView, error)
}

// Server serves the documented endpoints.
type Server struct {
	cfg  Config
	http *http.Server
	// readiness is cfg.Readiness (never nil after New), kept as a field so
	// handleReadyz and handleClusters read the identical value (R8.7(i)).
	readiness *Readiness
	// log is cfg.Log (never nil after New).
	log *slog.Logger
	// metrics is cfg.Metrics (never nil after New, for the reason its Config doc
	// gives), kept as a field for the same reason readiness is: the handler reads
	// the defaulted value instead of re-deriving it on every request.
	metrics *collector.Stats
}

// New builds a Server without binding the socket.
func New(cfg Config) *Server {
	if cfg.Listen == "" {
		cfg.Listen = ":8080"
	}
	if cfg.ShutdownTimeout <= 0 {
		cfg.ShutdownTimeout = 10 * time.Second
	}
	// R8.6: nil means serve, so nil becomes a pointer to true and every reader
	// after this line sees a value rather than a nil to interpret. The field's
	// docblock gives the reason a plain bool cannot carry that rule.
	if cfg.ServeUI == nil {
		serve := true
		cfg.ServeUI = &serve
	}
	// The readiness derivation is the whole of R8.7(i) in three lines: a server
	// given a fleet gets one whose sources are that fleet's Ready(), so the probe
	// and the API cannot report different answers, and a server given no fleet
	// gets a source-less one that is ready once it is listening (R8.7(ii): only
	// the subsystems this process run).
	if cfg.Readiness == nil {
		if cfg.Fleet != nil {
			cfg.Readiness = NewReadiness(cfg.Fleet.Ready)
		} else {
			cfg.Readiness = NewReadiness()
		}
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.NewJSONHandler(io.Discard, nil))
	}
	// The R9.8 default, applied here rather than at the handler for the reason
	// cfg.Metrics documents: the type is not nil-safe, and a default that lives
	// in one place cannot be forgotten by the next caller.
	if cfg.Metrics == nil {
		cfg.Metrics = collector.NewStats()
	}
	// The same one-place default for the HTTP family. Unlike Metrics this type is
	// nil-safe, so the default is not preventing a panic — it is making sure the
	// family exists for every server built by New, so a deployment cannot ship the
	// middleware without shipping the thing the middleware records into.
	if cfg.HTTPMetrics == nil {
		cfg.HTTPMetrics = metrics.NewHTTPRequests()
	}
	s := &Server{cfg: cfg, readiness: cfg.Readiness, log: cfg.Log, metrics: cfg.Metrics}
	s.http = &http.Server{
		Addr:              cfg.Listen,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	return s
}

// serveUI reports whether this process serves the embedded SPA — R8.6's
// `--serve-ui`, read in one place so the gate in Handler and the normalisation
// in New cannot state the rule twice and disagree. New already turns a nil into
// a pointer to true; the nil check here is for the Server built as &Server{}
// (internal/api/metrics_mw_test.go:32), which has no normalised cfg and must
// still answer "serve" rather than dereference nil.
func (s *Server) serveUI() bool {
	return s.cfg.ServeUI == nil || *s.cfg.ServeUI
}

// Handler returns the routed handler, separated from Run so tests can drive it
// with httptest instead of binding a port.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /readyz", s.handleReadyz)
	// R4.1's session list (active_queries.go), first of the /api/v1/* routes
	// because that is the path order the rest of this block follows — the queries
	// route's comment states the rule for its own pair. The path comes from
	// ActiveQueriesPath, which is the string web/src/routes.ts:215 already carries
	// as R10.8's endpoint and the one api/x-planned-paths.yaml listed as
	// `# R3.11` until this commit moved it up to `paths` with the id corrected
	// (active_queries.go's header gives the reason the correction is not cosmetic).
	mux.HandleFunc("GET "+ActiveQueriesPath, s.handleActiveQueries)
	// R4.5's terminate action (sessions.go), registered next to R4.1's list for
	// the reason the two files give: the list's `Action` column and this route are
	// one requirement group's two halves, both gated by the Actions field through
	// the same actionFor call. POST only — active_queries.go's header rules that
	// the terminate action "is not a verb on this route", so the two requirements
	// get two paths, which is how R8.2 counts them. The path comes from
	// SessionsTerminatePath so this line, the annotation entry and
	// sessions_test.go's pairing test cannot drift apart.
	mux.HandleFunc("POST "+SessionsTerminatePath, s.handleTerminateSession)
	// R4.3's wait-event rollup (wait_events.go), registered beside the two R4
	// routes it shares a source with rather than in path order among the
	// /insights/* family: the three are one requirement group's routes and one
	// activitySource value in cmd/pgsi, and the block's own rule (the R3.7 comment
	// below states it) is that a requirement group stays together when path order
	// would split its work across the file. The path comes from WaitEventsPath so
	// this line, the annotation entry, api/openapi.yaml and
	// web/src/routes.ts:249 cannot spell it four ways (R14.7), and the
	// api/x-planned-paths.yaml line it occupied is deleted in this same commit.
	mux.HandleFunc("GET "+WaitEventsPath, s.handleWaitEvents)
	mux.HandleFunc("GET "+ClustersPath, s.handleClusters)
	// R8.2's `/clusters/{ns}/{name}` (cluster_detail.go) — Phase 5's first new
	// route. Same inline-listing reason as the series route below, and the path
	// comes from ClusterDetailPath so the registration and api/openapi.yaml
	// cannot spell it two ways (R14.7).
	mux.HandleFunc("GET "+ClusterDetailPath, s.handleClusterDetail)
	// R8.2's events route (events.go) — R5.9's timeline, and the last of the
	// twenty-route catalogue still registered only in the document's
	// x-planned-paths list. Listed inline for the same reason as the two routes
	// around it, and the path comes from EventsPath so the registration and
	// api/openapi.yaml cannot spell it two ways (R14.7).
	mux.HandleFunc("GET "+EventsPath, s.handleEvents)
	// R8.2's query list (queries.go). Listed inline for the same reason as the two
	// routes above it — one pattern, one dependency — and listed *before* the
	// series route so the two `/insights/queries` patterns read in path order.
	// The path comes from QueriesPath, which is also the string A4's
	// web/src/routes.ts:182 carries as its endpoint.
	mux.HandleFunc("GET "+QueriesPath, s.handleQueries)
	mux.HandleFunc("GET "+FindingsPath, s.handleFindings)
	// R8.11's batched series route (series.go). Listed inline rather than mounted
	// through a subsystem like PromQL/CORS, because it is one pattern with one
	// dependency — and the path comes from the package's QuerySeriesPath const so
	// the registration and api/openapi.yaml cannot spell it two ways.
	mux.HandleFunc("GET "+QuerySeriesPath, s.handleQuerySeries)
	// R10.7's query detail (query_detail.go), listed after the two literals above
	// because that is the order the mux resolves them in: a literal pattern beats
	// a wildcard, so /insights/queries/series stays the batched route's and
	// /insights/queries/{fingerprint} is this one's. The path comes from
	// QueryDetailPath, which is also the string A4's web/src/routes.ts:193 carries
	// as the query-detail page's endpoint (R14.7).
	mux.HandleFunc("GET "+QueryDetailPath, s.handleQueryDetail)
	// R3.10's plan samples (query_plans.go), listed after the detail route because
	// that is the order the four /insights/queries patterns resolve in: the two
	// literals first, then {fingerprint}, then {fingerprint}/plans. The path comes
	// from QueryPlansPath, which is the string api/openapi.yaml carries now and the
	// one api/x-planned-paths.yaml carried until this commit moved it up to `paths`
	// (R14.7 — and the two lists being disjoint is what makes that checkable).
	mux.HandleFunc("GET "+QueryPlansPath, s.handleQueryPlans)
	// R3.10's requested plan (explain.go), registered beside R3.10's captured plans
	// for the reason the Config field above gives — "the two are R3.10's pair: that
	// field serves the plans the collector captured, this one serves the plan the
	// user asks for" — rather than in path order between /api/v1/events and
	// /api/v1/insights/queries. The path comes from ExplainPath so this line, the
	// annotation entry and api/openapi.yaml cannot spell it three ways (R14.7), and
	// the api/x-planned-paths.yaml line it occupied is deleted in this same commit.
	mux.HandleFunc("GET "+ExplainPath, s.handleExplain)
	// R5.3's family aggregate (system.go), registered in path order between the
	// /insights/queries patterns and /insights/tags — the one route in this block that
	// needs no order exception, because R8.2's catalogue order and the mux's pattern
	// order agree on it. The path comes from SystemPath so this line, the annotation
	// entry and api/openapi.yaml cannot spell it three ways (R14.7), and the
	// api/x-planned-paths.yaml line it occupied is deleted in this same commit.
	mux.HandleFunc("GET "+SystemPath, s.handleSystem)
	// R8.2's `{metric}` sibling (system_metric.go), registered immediately after the
	// aggregate it completes the pair with — path order and R8.2's catalogue order agree
	// here too, and Go's mux resolves the literal `/insights/system` and the
	// `{metric}` pattern as two distinct patterns, so registering both is not an
	// ambiguity. The path comes from SystemMetricPath so this line, the annotation entry
	// and api/openapi.yaml cannot spell it three ways (R14.7), and the
	// api/x-planned-paths.yaml line it occupied is deleted in this same commit.
	mux.HandleFunc("GET "+SystemMetricPath, s.handleSystemMetric)
	// R3.12's tag rollups (tags.go), last of the four /insights/* list routes: the
	// path comes from TagsPath, which is the string api/openapi.yaml carries now and
	// the one api/x-planned-paths.yaml carried under r8.2-catalogue until this commit
	// moved it up to `paths` (R14.7 — the two lists being disjoint is what makes that
	// checkable, and the promotion deletes the line in both files because the
	// generator re-emits the planned manifest into the document).
	mux.HandleFunc("GET "+TagsPath, s.handleTags)
	// R3.7's three remaining rollups (databases.go, users.go, client_addresses.go),
	// mounted beside the fourth they complete. The block above orders routes by path,
	// and two of these three break that order to stay with their requirement:
	// `/insights/client-addresses` and `/insights/databases` sort before
	// `/insights/queries`, and `/insights/users` after `/insights/tags`, where it
	// already sits. The grouping is stated here rather than left to be rediscovered,
	// for the reason the pooler pair gives for landing in one commit ("a list route
	// and its detail route that share one source cannot be staged apart") — three
	// routes that are one requirement's remaining half land together, and splitting
	// them to satisfy the alphabetical rule would put one commit's work in two places.
	// The paths come from DatabasesPath, UsersPath and ClientAddressPath so these
	// lines, the three annotation entries and api/openapi.yaml cannot spell them three
	// ways (R14.7), and the three api/x-planned-paths.yaml lines they occupy are
	// deleted in this same commit.
	mux.HandleFunc("GET "+DatabasesPath, s.handleDatabases)
	mux.HandleFunc("GET "+UsersPath, s.handleUsers)
	mux.HandleFunc("GET "+ClientAddressPath, s.handleClientAddresses)
	// R8.2's `/search?q=` (search.go), promoted from api/x-planned-paths.yaml's
	// r8.2-catalogue in this commit, mounted immediately after the three R3.7
	// rollups it reads alongside the fourth. It breaks path order for the reason the
	// block above gives for the trio above it — "two of these three break that order
	// to stay with their requirement": path order would put `/api/v1/search` between
	// PoolersPath and `/api/v1/version`, but this route has no data of its own and
	// its whole body is the four routes above it plus the queries route, so
	// registering it away from them would separate a consumer from the four producers
	// it is composed of. R10.17's ⌘K palette is the consumer, and its blocker (A4's
	// palette, 0f1beed) has landed, which is what makes this route servable rather
	// than planned. The path comes from SearchPath so this line, the annotation entry
	// and api/openapi.yaml cannot spell it three ways (R14.7), and the
	// api/x-planned-paths.yaml line it occupied is deleted in this same commit.
	mux.HandleFunc("GET "+SearchPath, s.handleSearch)
	// R6's pooler pair (poolers.go), promoted from api/x-planned-paths.yaml's
	// r8.2-catalogue in the same commit that registers them: the two paths move out
	// of the planned manifest and into `paths` together, because R14.7 counts one
	// name per route and the disjointness of the two lists is what makes the move
	// checkable. The paths come from PoolersPath and PoolerDetailPath, the two
	// constants api/openapi.yaml now carries, so the registration and the document
	// cannot spell them two ways.
	mux.HandleFunc("GET "+PoolersPath, s.handlePoolers)
	mux.HandleFunc("GET "+PoolerDetailPath, s.handlePoolerDetail)
	mux.HandleFunc("GET "+VersionPath, s.handleVersion)
	// R8.3's pair registers four patterns of its own (GET and POST on each of
	// /api/v1/metrics/query and /api/v1/metrics/system), so it mounts here
	// instead of being listed — same shape as CORS and Auth: an unconfigured
	// subsystem is not mounted at all, rather than mounted and answering wrong.
	if s.cfg.PromQL != nil {
		s.cfg.PromQL.Mount(mux)
	}
	mux.HandleFunc("GET /metrics", s.handleMetrics)
	// R8.7's third surface, and R8.9's ruling that it follows --auth (it is
	// introspection, not a probe, so auth.go's default branch puts it in
	// GroupAPI). These five are what net/http/pprof registers on the default
	// mux; listing them here rather than mounting a second ServeMux keeps the
	// whole route table readable from one function.
	mux.HandleFunc("GET /debug/pprof/", pprof.Index)
	mux.HandleFunc("GET /debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)
	// R10.1: the SPA is served by this binary. `GET /` is the mux's root
	// pattern — it matches every GET the patterns above do not, because a
	// trailing-slash pattern is a subtree match.
	//
	// R8.6's `--serve-ui=false` takes the registration away rather than mounting
	// a handler that declines, which is the shape the PromQL block above uses for
	// an unconfigured subsystem ("not mounted at all, rather than mounted and
	// answering wrong"). serveUI() is the one place the nil-means-serve rule is
	// written, so the gate cannot be re-derived differently here than in New.
	if s.serveUI() {
		mux.HandleFunc("GET /", s.handleSPA)
	}

	// Middleware order is CORS-then-auth, and the reason is a browser detail:
	// a CORS preflight (OPTIONS) carries no Authorization header, so if auth
	// ran first every preflight would answer 401 and the real request would
	// never be issued. cors.go returns `next` unchanged when unconfigured, so
	// this line is a no-op for a same-origin deployment.
	//
	// The innermost handler is the R9.8 instrumentation rather than the bare mux,
	// and the position is not free. instrumentRequests serves through mux by
	// construction (it needs the mux to ask which pattern matched, because the
	// route label has to be the pattern and not the URL), so wrapping the finished
	// chain instead of the mux would route every request past auth. Inside auth is
	// the consequence: a 401 answered by R8.9's middleware never reaches this
	// wrapper and so is not recorded — correct on the merits, since the response
	// came from auth and has no route latency to attribute to the pattern it was
	// addressed to.
	var h http.Handler = s.instrumentRequests(mux, s.cfg.HTTPMetrics)
	if s.cfg.CORS != nil {
		h = s.cfg.CORS.Middleware(h)
	}
	// auth.go's middleware is per-route-group, so this single wrap covers
	// R8.8's whole surface including "--auth-metrics=none so Prometheus need
	// not hold a token" (R8.9). A nil Authz returns next unchanged.
	h = s.cfg.Auth.Middleware(h)
	return h
}

// Run binds the socket, serves until ctx is cancelled, then drains.
//
// Readiness is not Run's to decide (R8.7(i)): the socket being up is only the
// process's own contribution to it, and what the probe reports is the Readiness
// New assembled — for `pgsi serve`, discovery's first sync. Run tells that value
// when the socket is bound and when it starts draining (R13.8), which is the
// half of readiness the HTTP server actually owns. Before this, Run's
// `ready.Store(true)` *was* the readiness, which is how a pod passed its probe
// while its fleet was empty.
func (s *Server) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", s.cfg.Listen, err)
	}
	s.readiness.SetListening(true)
	// R13.7: the startup line carries the readiness verdict so a pod that is
	// serving-but-not-ready is distinguishable from the logs alone, without
	// curling the probe.
	s.log.Info("serving", "listen", s.cfg.Listen, "ready", s.readiness.Ready())

	errCh := make(chan error, 1)
	go func() {
		err := s.http.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		s.readiness.SetListening(false)
		if err != nil {
			s.log.Error("server stopped", "error", err.Error())
		} else {
			s.log.Info("server stopped")
		}
		return err
	case <-ctx.Done():
		// R13.8: stop advertising readiness, then drain in-flight requests.
		// Clearing it first is what makes the kubelet pull the pod from the
		// Service endpoints while the drain runs (R8.9's unconditional probe
		// exemption is what lets it do so without a token).
		s.readiness.SetListening(false)
		s.log.Info("shutting down", "timeout", s.cfg.ShutdownTimeout.String())
		shutCtx, cancel := context.WithTimeout(context.Background(), s.cfg.ShutdownTimeout)
		defer cancel()
		// The fresh background context is deliberate, not a dropped ctx: R13.8's
		// drain must outlive the context that just fired (ctx is already Done, so
		// deriving from it would abort the drain at once), and Shutdown's own
		// deadline is the budget for it.
		//nolint:contextcheck // intentional context.Background() for the R13.8 drain window
		if err := s.http.Shutdown(shutCtx); err != nil {
			s.log.Error("drain", "error", err.Error())
			return err
		}
		return nil
	}
}

// handleHealthz answers R8.7's liveness question — "is the process up and the
// mux serving" — and nothing else. If a request reached this handler, the answer
// is yes, so it is a constant 200 with no reference to readiness: R8.7(iii)
// splits the two probes precisely because folding readiness in here would make a
// pod that is up-but-not-ready look dead and get restarted for no reason.
func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

// handleReadyz answers R8.7's readiness question from the single Readiness value
// the API's R8.5 ErrNotReady path also answers from (R8.7(i)). R8.9 makes this
// route's answer load-bearing: it is exempt from auth under every --auth value,
// so it is what the kubelet and the Service both consult, and a 200 here is a pod
// receiving traffic.
func (s *Server) handleReadyz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if !s.readiness.Ready() {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("not ready\n"))
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ready\n"))
}

// logDebug emits a debug-level structured line (R13.7's level-configurable
// logging) from alternating key/value pairs, so handlers do not each re-derive
// that slog wants pairs.
func (s *Server) logDebug(msg string, kv ...any) { s.log.Debug(msg, kv...) }

// VersionResponse is the body of GET /api/v1/version (R11.3).
type VersionResponse struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

// handleVersion answers R11.3's third surface: the running binary's own
// version/commit pair, the same two ldvar values the OCI label and
// pgsi_build_info carry (see metrics.BuildInfo in internal/metrics/ and the D6
// note in IMPLEMENTATION.md §5 for how CI asserts they agree).
func (s *Server) handleVersion(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, VersionResponse{Version: version.Version, Commit: version.Commit})
}

// handleMetrics is R9.1's exposition surface: the R9.8 hub's body, plus the
// content type and status the endpoint contract requires.
//
// The body is metrics.Hub's, composed in internal/metrics/metrics.go. This
// handler used to build that string itself, which is what the exported
// BuildInfoMetric it once existed for ("Exported so the Phase 2 MetricHub
// renders the same line rather than a second copy of it"); the hub has landed, so
// the composition lives there and this handler is the HTTP half only.
func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(s.metricsBody(r.Context())))
}

// metricsBody is the one call site connecting this server to the R9.8 hub. The
// hub composes the eight families R9.8 names, in internal/metrics/metrics.go's
// RenderContext order: pgsi_build_info (R11.3), the R2.2 collector pair
// (pgsi_collector_duration_seconds, pgsi_collector_errors_total), pgsi_up
// (R9.12), pgsi_store_size_bytes (R13.5), pgsi_http_request_duration_seconds
// (R9.8), and the R2.9 scheduler pair (pgsi_scheduler_queue_depth,
// pgsi_scheduler_shed_total). The two catalogue families appended after them —
// R9.5's per-query and R9.6's per-tag — are not R9.8 self-metrics; the "seven"
// this docblock claimed counted those two and omitted the scheduler pair the
// same call passes at WithScheduler, which is what A3's S342 rules. Five values
// here cover seven of the eight — s.metrics (*collector.Stats) for the R2.2
// pair, s.cfg.Scheduler.Up() for the up gauge, s.cfg.Scheduler.Metrics() for
// the R2.9 pair, and cfg.StoreSize and cfg.HTTPMetrics — the build info being
// the eighth, rendered from the version package rather than passed as a value.
//
// The ctx is the request's, threaded to metrics.RenderContext rather than
// dropped on Render()'s context.Background() floor. Only the catalogue pair
// consumes one — R9.5's and R9.6's renders read the SQLite store, so a scrape
// whose client disconnects mid-render can cancel those reads. The eight are
// synchronous: StoreSize(src, prefix), HTTPRequests.Render(prefix) (http.go:151)
// and collector.Stats.Render() (collector/metrics.go:200) take no ctx argument,
// so threading it neither gains nor loses anything for R9.8's own set.
func (s *Server) metricsBody(ctx context.Context) string {
	return metrics.New(s.metrics, s.cfg.Scheduler.Up(),
		metrics.WithPerQuery(s.cfg.PerQueryMetrics),
		metrics.WithTags(s.cfg.TagMetrics),
		metrics.WithHTTPRequests(s.cfg.HTTPMetrics),
		metrics.WithStoreSize(s.cfg.StoreSize),
		// R2.9's scheduler pair, from the scheduler itself rather than from a
		// second queue the handler keeps: Scheduler.Metrics() is the third
		// accessor beside Up() and Stats(), and it exists for the reason they do
		// — the field is unexported, the families are not, and a caller that
		// builds a Scheduler has no other way to name what the loop writes. It is
		// nil-safe on a nil *Scheduler and its Render is nil-safe on a nil
		// *SchedulerMetrics, so this needs no guard where cfg.Scheduler's own
		// nil-ness is already handled by Up() one line above.
		metrics.WithScheduler(s.cfg.Scheduler.Metrics())).RenderContext(ctx)
}

// ClustersPath and VersionPath are the two api/v1 routes that had no constant to
// register through (A3's S399): the file's other nineteen registrations are built
// from a …Path const and these two lines carried the path inline, which is the
// one spelling R14.7's pairing cannot cross-check — a rename on either side
// diverges silently, in the one direction the annotation layer exists to catch.
// The convention puts a path const beside its handler (DatabasesPath in
// databases.go, PoolersPath in poolers.go), and VersionPath follows it because
// handleVersion is in this file; ClustersPath does not, because clusters.go is
// A2's and the finding assigns the pair here. They sit at the file's end rather
// than beside the registrations because any placement above the first one moves
// every line-numbered cite below it (docs/agents.md rule 1's fifth mode), and
// the two lines being replaced are themselves cited at :670 and :777.
const (
	ClustersPath = "/api/v1/clusters"
	VersionPath  = "/api/v1/version"
)
