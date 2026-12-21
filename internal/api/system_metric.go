// GET /api/v1/insights/system/{metric} — one family's per-instance series, the second
// half of R8.2's system pair and of R10.10's page contract.
//
//	GET /api/v1/insights/system/{metric}?namespace=…&cluster=…&range=1h
//
// # Which requirements ask for this
//
// requirements.md:164 (R8.2) lists `/insights/system/{metric}` beside `/insights/system`
// in the core catalogue. requirements.md:207 (R10.10) is the ruling that names it as the
// page's second data contract — "the page renders from `/api/v1/insights/system` for the
// group aggregate and `/api/v1/insights/system/{metric}` for each tab's series — R8.2's
// two routes — and not from R8.3's `/api/v1/metrics/system`". requirements.md:131 (R5.7)
// is the one that decides the response shape, via R9.3's label contract, and
// requirements.md:181's base set is what every series here carries.
//
// # Why this commit exists at all
//
// system.go:31-45 registered one of R8.2's two routes and said why in a section headed
// "Why this commit registers one route and not two": the `{metric}` route "answers 'what
// is this family's series', which needs a per-metric series DTO that does not exist: the
// same ruling names inventing a shape there 'the class of bug R16.8 mints rows from', so
// it lands with its own DTO." This commit is that DTO — internal/api/dto/system_series.go
// — and the handler that serves it. The DTO file carries the argument for the shape (the
// labels on the series, not on the point, and why); this header carries the argument for
// the route.
//
// # Why namespace and cluster are required here and optional on the aggregate
//
// The aggregate route takes them as scope: `SystemQuery = ListQuery`, and a missing pair
// means "every cluster I know about" (system.go:108-112). Here they are required, for the
// reason query_detail.go:79-86 gives for its own route: the response's rows are labelled
// with the pair (R9.3's identity triple), and a server that has not been told which
// cluster to answer for cannot fill in a label it is about to publish. R8.2 spells this
// route with one path parameter, so the pair arrives as query parameters — the same
// choice query_detail.go:79-81 documents for `/insights/queries/{fingerprint}`, which has
// the same shape for the same reason.
//
// # Why the metric check runs before the readiness gate
//
// The path parameter is validated against `dto.MetricFamilies` (dto/system.go:100), a
// static table — the check needs no data, so it is answerable whether or not discovery has
// finished, and it belongs with the other parameter checks, which every route's handler
// runs first (system.go:203-209 states the order and query_detail.go:66-86 follows it).
// The answer is 404 `NotFound`, not 400: the vocabulary is the route's set of valid
// resource names, and asking for a family that is not one of the fourteen is asking about
// something that does not exist, which is what R8.3's house rule — quoted in
// dto/system.go:131-133, the doc of the very function this calls — asks for: "an
// unanswerable question says so instead of answering it with nothing." A known family with
// no readings answers 200 and `data: []`; only a name that is not a family answers 404.
//
// # Why the envelope is hand-built and not pageRows
//
// system.go pages its fourteen rows with the shared `pageRows`. This route's answer is
// bounded by the request — one family, the cluster's instances — so there is no page to
// cut and no cursor to mint, which is the same conclusion buildSeriesEnvelope reaches for
// R8.11's batch (series.go:319-363) and for the same stated reason: R8.10's paging rules
// govern list routes, and a request that names its own result set has no next page. The
// two rules it does share with that builder — copy the slice rather than alias the
// source's, and normalise a nil `Points` to `[]` — are the ones that keep R8.4's `data`
// from ever being null.

package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/syst-m/pgsql-insights/internal/api/dto"
)

// SystemMetricPath is R8.2's `{metric}` route, named once so server.go's registration,
// this handler, the tests and openapi_annotations.go's path entry all spell it
// identically — the pattern SystemPath (system.go:83) and QuerySeriesPath (series.go:47)
// set for their routes.
const SystemMetricPath = "/api/v1/insights/system/{metric}"

// SystemMetricEnvelope is the route's response type: R8.4's generic over the row type its
// DTO defines, aliased so the handler's signature names the route rather than the generic
// instantiation (system.go:85-88's pattern, and series.go:92-96's before it).
type SystemMetricEnvelope = dto.Envelope[dto.SystemMetricSeries]

// SystemMetricSeries is an alias for the dto row type, so the api package's naming
// convention the OpenAPI table's `Go:` fields name (one `api.<Name>` per route) holds
// without creating a second type — series.go:98-109 states the alias argument.
type SystemMetricSeries = dto.SystemMetricSeries

// SystemSeriesPoint is an alias for the dto point type for the same reason: the
// envelope above nests it, and every type this package's routes serve is named.
type SystemSeriesPoint = dto.SystemSeriesPoint

// SystemMetricQuery is the parsed, validated request: the family from the path, the scope
// from the query string, and the range already resolved to a concrete window so a source
// never re-derives it from a preset name (the SeriesQuery contract, series.go:111-130).
type SystemMetricQuery struct {
	// Metric is the path parameter, already validated against dto.MetricFamilies.
	Metric string

	Namespace string
	Cluster   string

	// Range is the normalised range name — one of series.go's Range* constants — with
	// Start/End the window it resolved to. R10.15's vocabulary is shared with the query
	// series route through parseRange; R5.8's retention contract ("30 days of system
	// metrics retained and served") is why 30d is a legal answer here and not a stretch.
	Range string
	Start time.Time
	End   time.Time
}

// parseSystemMetricQuery validates the query-string half of the request and returns it.
// The path parameter is the handler's (its error is a 404, not a 400 — the header explains
// why), so this function takes it as given and owns only the rules a table test can cover:
// the required pair, and the range vocabulary.
func parseSystemMetricQuery(metric string, q url.Values, now time.Time) (SystemMetricQuery, error) {
	out := SystemMetricQuery{Metric: metric}
	out.Namespace = strings.TrimSpace(q.Get("namespace"))
	out.Cluster = strings.TrimSpace(q.Get("cluster"))
	if out.Namespace == "" || out.Cluster == "" {
		return out, fmt.Errorf("namespace and cluster are required (R9.3): the series this route " +
			"returns are labelled with the pair, so the request has to name the cluster they belong to")
	}

	rng, start, end, err := parseRange(q, now)
	if err != nil {
		return out, err
	}
	out.Range, out.Start, out.End = rng, start, end
	return out, nil
}

// SystemMetricSource is the read side of the per-family series as this route needs it:
// given a parsed query, every instance's series for the named family. The contract on an
// implementation is the one every other read interface states (system.go:165-176 gives it
// for the aggregate): return the rows in q's scope and let the handler assemble the
// envelope, and never answer a nil `Points` where an empty array is the honest "none".
//
// `SourcedSystem` (system_source.go:173) is that implementation and its `var _
// SystemMetricSource = (*SourcedSystem)(nil)` at system_source.go:180 is the assertion:
// phase-7.md's task 6, landed. R5.3's three-tier sourcing (S7, then metrics.k8s.io, then
// degraded-with-a-note) is that source's work and the interface is deliberately the read,
// not the strategy, so the handler never learns which tier answered; the empty source
// below is the fallback for a Config that names none, as `f950e0c:cmd/pgsi/main.go:616` shows.
type SystemMetricSource interface {
	SystemMetric(ctx context.Context, q SystemMetricQuery) ([]dto.SystemMetricSeries, error)
}

// emptySystemMetricSource is the default, and it answers no series at all.
//
// It differs from emptyQuerySeries on purpose. That one answers one entry per requested
// fingerprint (series.go:250-256) because the request names a set of fifty and `data: []`
// beside `total: 50` would claim a truncation that did not happen. This route's request
// names one family and no instance set, so a process with no metrics source has zero
// series to offer and zero is the truth — which is also what makes the envelope's meta
// honest (total 0, truncated false) rather than a number the builder has to invent.
type emptySystemMetricSource struct{}

func (emptySystemMetricSource) SystemMetric(context.Context, SystemMetricQuery) ([]dto.SystemMetricSeries, error) {
	return nil, nil
}

// systemMetricSource applies the default in the accessor rather than in New, the way every
// other source field's accessor does it, so a typed-nil passed in Config still reaches the
// empty implementation.
func (s *Server) systemMetricSource() SystemMetricSource {
	if s.cfg.SystemMetric == nil {
		return emptySystemMetricSource{}
	}
	return s.cfg.SystemMetric
}

// handleSystemMetric serves GET /api/v1/insights/system/{metric}.
//
// The order is the shared one — parameters, readiness, read, log, write — with the one
// addition the route's shape forces: the path parameter is checked first and its failure
// is a 404, because the metric vocabulary is a set of resource names and not a syntax
// rule. Everything after it is the pattern system.go:203-238 states: a bad query string is
// bad whether or not discovery finished; a page from a half-synced server is a wrong answer
// rather than an early one; and a read that errors is Unavailable, not a server fault.
func (s *Server) handleSystemMetric(w http.ResponseWriter, r *http.Request) {
	metric := strings.TrimSpace(r.PathValue("metric"))
	if metric == "" {
		writeErrorBody(w, http.StatusBadRequest, dto.NewError(dto.ErrInvalidRequest,
			"metric is required (R8.2): the path parameter names the family whose series this is"))
		return
	}
	if !dto.IsMetricFamily(metric) {
		writeErrorBody(w, http.StatusNotFound, dto.NewError(dto.ErrNotFound,
			fmt.Sprintf("unknown metric family %q: the fourteen families R5.2 and R5.3 define are %s",
				metric, strings.Join(dto.MetricFamilyNames(), ", "))))
		return
	}

	q, err := parseSystemMetricQuery(metric, r.URL.Query(), time.Now().UTC())
	if err != nil {
		writeErrorBody(w, http.StatusBadRequest, dto.NewError(dto.ErrInvalidRequest, err.Error()))
		return
	}

	if !s.readiness.Ready() {
		writeErrorBody(w, http.StatusServiceUnavailable,
			dto.NewError(dto.ErrNotReady, "discovery has not completed its first sync"))
		return
	}

	series, err := s.systemMetricSource().SystemMetric(r.Context(), q)
	if err != nil {
		writeErrorBody(w, http.StatusServiceUnavailable,
			dto.NewError(dto.ErrUnavailable, fmt.Sprintf("metric series are not readable: %v", err)))
		return
	}

	env := buildSystemMetricEnvelope(series, time.Now().UTC())
	s.logDebug("system metric series served",
		"route", SystemMetricPath,
		"metric", q.Metric,
		"namespace", q.Namespace,
		"cluster", q.Cluster,
		"range", q.Range,
		"rows", len(env.Data),
	)
	writeJSON(w, http.StatusOK, env)
}

// buildSystemMetricEnvelope assembles R8.4's meta for a collection that has no page.
//
// `total` is `len(data)` and `truncated` is false, always — the two values the invariant
// dto.Meta states (`truncated` ⟺ `len(data) < total`) produce when there is no requested
// count to be short of. The three rules it inherits from buildSeriesEnvelope are the ones
// that generalise: data is never null, a nil `Points` inside an entry becomes `[]`, and
// the slice is copied so a caller that keeps its own copy of the rows cannot be
// mutated through the response; `internal/api/system_metric.go:247-248` is A3's S241.
func buildSystemMetricEnvelope(series []SystemMetricSeries, now time.Time) SystemMetricEnvelope {
	data := make([]SystemMetricSeries, len(series))
	copy(data, series)
	for i := range data {
		if data[i].Points == nil {
			data[i].Points = []SystemSeriesPoint{}
		}
	}
	return SystemMetricEnvelope{
		Data: data,
		Meta: dto.Meta{
			Total:       len(data),
			Truncated:   false,
			GeneratedAt: now,
			// NextCursor stays empty: this route has no next page (see the header's
			// "Why the envelope is hand-built and not pageRows"), and Failed/Loading
			// are discovery's per-namespace fields — this route reads the metrics
			// source, so it has no namespace discovery to report on.
		},
	}
}
