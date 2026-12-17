// R4.3's wait-event analysis — GET /api/v1/insights/wait-events.
//
// The route behind R10.9's Wait Events page. requirements.md's R10.9 row is
// "donut/bar by `wait_event_type` with a drill to per-event counts and the
// sessions currently in each", and the body that answers it is
// `dto.WaitEventsResponse`, declared in dto/wait_events.go and fixed there to the
// collector's rollup plus the shared `SessionView` rather than restated from the
// requirement text — the reason is R16.8's and the argument is on that file's
// header.
//
// # Which requirement this is, and what the manifest said
//
// The path is the catalogue's own string, not one this file chooses.
// `api/x-planned-paths.yaml` listed it as
// `- /api/v1/insights/wait-events          # R4.3, R10.9 (was: R4, R10.7)`, and
// this commit deletes that line and registers the route in the same commit, for
// the reason the five promotions above it give: R14.7 counts one name per route
// and the two lists being disjoint is what makes the check work. The generator
// re-emits the manifest into api/openapi.yaml, so the deletion and the new `paths`
// entry move together through `make openapi` — one more way the two halves of this
// commit cannot be staged apart.
//
// The same R4.3 row carries A3's ruling on a question this route's existence
// prompted: "R4.3's rollup is not a metric family — it is the Wait Events page's
// payload — and the catalogue's 25 families are the correct count." That is why
// the answer here is a REST route and not an entry in internal/metrics: the
// rollup is a per-cluster page payload, and exporting it as a Prometheus family
// would count a page as a metric and move the number the page renders out of the
// place that renders it.
//
// # Who builds it
//
// requirements.md rows R4.1–R4.8 as Phase 6a, owned by A1, and docs/agents.md's
// roster gives A2 the API surface — `internal/api/*.go` except `server.go` and
// `dto/`. So the three pieces of this route have three owners and one commit:
//
//   - the DTO (dto/wait_events.go) is A1's and already landed;
//   - the producer (cmd/pgsi/activity_source.go's `WaitEvents` method) is A1's,
//     and it derives both payload keys from the one `CollectSessions` round its
//     `ActiveQueries` method already does — which is the cmd-side half of the
//     same "one read, two views" argument dto/wait_events.go:130-133 makes for
//     the body;
//   - the handler is this file, and the `server.go` field and registration are
//     A1's to commit and mine to write (requirements.md:392, and docs/agents.md
//     §5 rule 6: write the change, flag it, let the owner commit it).
//
// The interface is why the last two are separable at all. Every source interface in
// this package is declared next to its handler — ActiveQueriesSource at
// active_queries.go:120, EventsSource at events.go:225, TerminateSource at
// sessions.go:141, QueryListSource at queries.go:250 — and server.go only declares
// the field typed by it. So the handler file is the interface's home, the field is
// server.go's, and neither compiles without the other.
//
// # Routing
//
// `/api/v1/insights/wait-events` is a literal path with no parameters of its own
// beyond the query string, so it cannot shadow anything: past the shared
// `/api/v1/insights/` segment it shares no prefix with the queries family, the
// system pair or the three R3.7 rollups. It is also not a verb on
// `/api/v1/active-queries`: R4.1's route answers the session list and this one
// answers the rollup, and dto/wait_events.go:127-133 gives the reason the two are
// separate bodies — the buckets reference the rows, so putting the rollup beside
// the list would put the rows in one response twice.
package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/syst-m/pgsql-insights/internal/api/dto"
)

// WaitEventsPath is R4.3's route, named once so server.go's registration, this
// handler, the tests, the document and web/src/routes.ts:245-253 all spell it
// identically — the pattern ActiveQueriesPath, EventsPath, TagsPath and the rest
// of the package's route constants set.
//
// The string is not a choice this file makes: it is the one
// api/x-planned-paths.yaml carried under r8.2-catalogue and the one
// web/src/routes.ts:249 already carries as R10.9's endpoint
// (`endpoint: "GET /api/v1/insights/wait-events"`), so the Go side is catching up
// with two documents that already agree.
const WaitEventsPath = "/api/v1/insights/wait-events"

// waitEventsQuerySpec is this route's R8.4 vocabulary for the shared parser. It
// names the one sort key active_queries.go declares rather than minting a second
// "rank" constant (A3's S397, and R16.8's one-copy rule): R4.3's rows are R4.1's top-50
// cut, so the two routes rank the same rows the same way, and the buckets have no
// order a client can choose — they are count desc, then type, then event.
var waitEventsQuerySpec = QuerySpec{
	Sorts:   []string{SortSessionRank},
	Default: SortSessionRank,
}

// WaitEventsSource is the read side of R4.3's rollup as this route needs it:
// given a cluster, the response body minus its meta.
//
// The signature is cmd/pgsi/activity_source.go:484's, verbatim —
// `WaitEvents(ctx, namespace, cluster) (dto.WaitEventsResponse, error)` — and it
// returns the whole response rather than a bucket slice for the reason
// ActiveQueriesSource returns its whole response rather than a row slice: the
// rollup and the rows are two views of one read, and a source that returned only
// one would force the handler to derive the other from something it did not
// receive. The source leaves `meta` zero and the handler fills it, which is the
// division every other route makes (dto/wait_events.go:135-139 states it for this
// type specifically).
//
// The `q ListQuery` parameter is A3's S397's fix, for the reason ActiveQueriesSource
// gives: the route had no parsed parameter set to pass down, so R8.4's `?limit=` and
// `?sort=` were accepted and dropped.
type WaitEventsSource interface {
	WaitEvents(ctx context.Context, namespace, cluster string, q ListQuery) (dto.WaitEventsResponse, error)
}

// emptyWaitEventsSource is the default, and its answer is an empty rollup over an
// empty session set.
//
// It exists for the same reason emptyActiveQueriesSource exists
// (active_queries.go:124-138) and for the same reason the keyed routes have their
// own versions: an `api`-only role with no collector has no `pg_stat_activity` to
// read, and the documented route must still answer. It follows the list routes
// rather than the keyed ones — "no wait events" is a complete answer to "what is
// this cluster waiting on", just as "no sessions" is a complete answer for a
// cluster with no backends, and the 404 rule belongs to routes that name a row.
//
// The empty response is not a zero value. `buckets` and `sessions` are both
// initialised to empty rather than nil, because encoding/json renders nil as
// `null` and dto's contract is that its list fields are never null — dto's own
// header says it for this type at wait_events.go:156-159 and :156.
type emptyWaitEventsSource struct{}

// WaitEvents implements WaitEventsSource by reporting nothing waiting on any
// cluster. The cluster is not validated against a fleet here, for the reason
// emptyActiveQueriesSource gives: a default that knows nothing about the fleet
// cannot distinguish "no such cluster" from "no sessions", and guessing is
// costlier than answering empty one round away from the real source.
func (emptyWaitEventsSource) WaitEvents(_ context.Context, _, _ string, _ ListQuery) (dto.WaitEventsResponse, error) {
	return dto.WaitEventsResponse{
		Buckets:  []dto.WaitEventBucketView{},
		Sessions: []dto.SessionView{},
	}, nil
}

// waitEventsSource is cfg.WaitEvents with the default applied, so a Config that
// sets nothing still serves the documented route and New needs no change. The
// accessor rather than a default inside New, for the reason the four source fields
// above it give: the field is read at request time, so assigning a source after
// New takes effect without rebuilding the server. Their shared typed-nil caveat
// (2b63f1e) applies here in its usual form — `cfg.WaitEvents =
// (*activitySource)(nil)` is not == nil, so the accessor hands back the typed nil
// and the implementation must answer on a nil receiver.
func (s *Server) waitEventsSource() WaitEventsSource {
	if s.cfg.WaitEvents == nil {
		return emptyWaitEventsSource{}
	}
	return s.cfg.WaitEvents
}

// applyWaitEventActions fills the Action column on every session row R4.3's
// response carries.
//
// The field's rule is actionFor's, declared once in actions.go (R16.8's home for
// the R12.8 vocabulary), and the reason this is a second function rather than a
// call to active_queries.go:195's applyActions is that the two response types
// share no type: applyActions walks ActiveQueriesResponse's four sites (data, the
// scorecard's two pointers, each chain's blocked session and blockers) and this
// walks WaitEventsResponse's one. The rule is one copy; the walks are per-type,
// and folding them into one function would mean one function taking two unrelated
// structs.
//
// The handler owns the field and the source does not: activity_source.go:616-623
// says so for both projections it writes ("The `action` column is deliberately not
// filled here… The handler owns it and fills every copy of it… a projection that
// set it would be a second answer, and the handler would overwrite it anyway"),
// and the fixture agrees — every session in testdata/api/wait-events.json carries
// `"action": "disabled"`, which is what actionFor returns for the default
// `--allow-actions=false`. A handler that forwarded the source's empty string
// would put `""` on the wire for a column R4.1 says is "never silently blank".
func applyWaitEventActions(v *dto.WaitEventsResponse, action string) {
	for i := range v.Sessions {
		v.Sessions[i].Action = action
	}
}

// handleWaitEvents is R4.3's read path, with the same three checks in the same
// order the other list routes use: parameters first (a malformed request is
// malformed whether or not the collector has run), readiness second (the same
// Readiness /readyz answers, so a server that has not synced cannot answer "no
// wait events" for a cluster it has not read), then the payload.
//
// # The R8.4 parameter set, and what this route does with each
//
// The sibling route's header (active_queries.go:219-247) argues the case for all
// seven, and A3's S397 moved this route's implementation onto the same parser. The
// reasons the five non-required ones mean nothing here survive below, because
// validating a parameter and having something to do with it are different things:
//
//	namespace, cluster — required, inline rather than $refs, because the rollup is
//	  computed over one cluster's `pg_stat_activity` read. web/src/routes.ts:245-253
//	  declares the page `scope: "cluster"` with `path: "/c/:ns/:name/wait-events"`,
//	  so the SPA supplies both halves of the pair from the route it is on.
//	db                 — the database is a column of each row (SessionView.Database),
//	  not a scope; the rollup is over the instance's backends.
//	from, to           — R4.3's rollup is a live snapshot, the same one R4.1's list
//	  reads. It has no window to name.
//	limit, sort        — A3's S397's pair. The rows are R4.1's top-50 cut
//	  (collector.TopSessions, activity.go:801) and the buckets are ordered count
//	  desc, then type, then event (activity.go:713), so `sort` has the one legal
//	  value active_queries.go declares and `limit` is now passed to the source,
//	  which cuts `sessions` to it while `buckets` keeps counting every backend.
//
// `meta.total` follows the package convention — `total = len(sessions)`,
// `truncated = false`, empty cursor — the three fields every other list route
// sets the same way (active_queries.go:295-297) and the value the fixture shows
// (4 sessions, `meta.total: 4`). It is not the count the rollup was computed
// over: R4.1's top-50 cut caps `sessions` at 50 rows while the buckets count
// every backend. The field that carries the pre-cut count is
// dto.WaitEventsResponse.PreCutSessions (dto/wait_events.go:163-171), which the
// source sets and this handler passes through untouched — this route has no
// scorecard, so where ActiveQueriesResponse answers with `scorecard.total`
// (active_queries.go:243-247) this one has its own field.
func (s *Server) handleWaitEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	namespace := strings.TrimSpace(q.Get("namespace"))
	cluster := strings.TrimSpace(q.Get("cluster"))
	if namespace == "" || cluster == "" {
		writeErrorBody(w, http.StatusBadRequest, dto.NewError(dto.ErrInvalidRequest,
			"namespace and cluster are required (R4.3): the rollup is computed over one "+
				"cluster's pg_stat_activity read, so the route names a cluster and cannot answer for the fleet"))
		return
	}
	// A3's S397: the rest of R8.4's set goes through the shared parser, with the required
	// pair checked first for the reason handleActiveQueries gives, and the parsed
	// pair written back so the source is handed the trimmed values.
	lq, err := parseListQuery(q, waitEventsQuerySpec)
	if err != nil {
		writeErrorBody(w, http.StatusBadRequest, dto.NewError(dto.ErrInvalidRequest, err.Error()))
		return
	}
	lq.Namespace, lq.Cluster = namespace, cluster
	if !s.readiness.Ready() {
		writeErrorBody(w, http.StatusServiceUnavailable,
			dto.NewError(dto.ErrNotReady, "discovery has not completed its first sync"))
		return
	}

	resp, err := s.waitEventsSource().WaitEvents(r.Context(), namespace, cluster, lq)
	if err != nil {
		writeErrorBody(w, http.StatusServiceUnavailable,
			dto.NewError(dto.ErrUnavailable, fmt.Sprintf("wait events are not readable: %v", err)))
		return
	}

	// The two normalisations the dto contract requires of a response this handler
	// did not build: the Action column, which the projection leaves empty because
	// the gate is the server's, and the nil-slice-to-empty rule, which a source
	// returning a zero response would otherwise put on the wire as `null`.
	applyWaitEventActions(&resp, actionFor(s.cfg.Actions, ActionNameTerminate))
	if resp.Buckets == nil {
		resp.Buckets = []dto.WaitEventBucketView{}
	}
	if resp.Sessions == nil {
		resp.Sessions = []dto.SessionView{}
	}
	resp.Meta = dto.Meta{
		Total:       len(resp.Sessions),
		Truncated:   false,
		GeneratedAt: time.Now().UTC(),
	}

	s.logDebug("wait events served",
		"route", WaitEventsPath,
		"namespace", namespace,
		"cluster", cluster,
		"buckets", len(resp.Buckets),
		"sessions", len(resp.Sessions),
	)
	writeJSON(w, http.StatusOK, resp)
}
