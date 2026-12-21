// GET /api/v1/insights/system — one row per metric family, the aggregate half of the
// System Insights page's data contract.
//
// # Which requirements ask for this
//
// Four rows are behind this route and they want four different things from it.
// requirements.md:164 (R8.2) lists `/insights/system` among the core endpoints, which
// is the row that puts it in the manifest. requirements.md:207 (R10.10) is the ruling
// that names this exact path as the page's data contract — "the page renders from
// `/api/v1/insights/system` for the group aggregate and `/api/v1/insights/system/{metric}`
// for each tab's series — R8.2's two routes — and not from R8.3's `/api/v1/metrics/system`".
// requirements.md:127 (R5.3) provides the four OS families and requirements.md:126
// (R5.2) the ten DB ones; R5.3's ruling is what pins the fourteen names this route's
// `group` column draws from, and dto/system.go:100 is the catalogue that materialises
// that union with each name's owning requirement beside it.
//
// requirements.md:127's sourcing rule — S7 when Prometheus is configured,
// `metrics.k8s.io` when only that exists, degraded-with-a-note when neither does, and
// "Never render a blank chart without saying why" — is the source's contract, not this
// handler's, in the same division client_addresses.go:19-29 makes for R6.4's
// attribution caveats: which families have readings is decided where the rows are
// produced, and a handler that re-derived it would be a second implementation of a rule
// it has no access to the inputs of. What the route owes R5.3 is the honest empty
// answer, and `emptySystemSource` is that: `data: []` with total 0, not a 500.
//
// Until this commit the path's only home was api/x-planned-paths.yaml, under
// `r8.2-catalogue:`, with the comment `# R5, R10.10 (was: R5, R10.13)`; this commit
// deletes that line and the route appears under `paths` in api/openapi.yaml (the
// delete-rather-than-mark rule, api/x-planned-paths.yaml:120-124).
//
// # Why this commit registers one route and not two
//
// R8.2 enumerates both `/insights/system` and `/insights/system/{metric}`, and R10.10's
// ruling needs both for the page. Only the first is registerable here. The row type is
// internal/api/dto/system.go:170's SystemGroupView — three fields, and the third is a
// single aggregate number — so this route answers "what is each family's value" and
// nothing else. The `{metric}` route answers "what is this family's series", which needs
// a per-metric series DTO that does not exist: the same ruling names inventing a shape
// there as "the class of bug R16.8 mints rows from", so it lands with its own DTO.
//
// The pooler precedent for pairing two routes in one commit — client_addresses.go's note
// that "a list route and its detail route that share one source cannot be staged apart"
// (api/x-planned-paths.yaml:143-144) — does not carry here, because the two system
// routes read two different sources: an aggregate here, a series there. The general rule
// the note states is about a shared source, and there is no shared source to stage.
//
// The shared reasoning — one file per route on the api side, the route's job relative to
// the DTO, and the single-field-identity caveat keyset paging inherits from a DTO with no
// namespace or cluster fields — is written once in databases.go's header
// (databases.go:1-51) and not restated here.
//
// # Why the sort vocabulary is three, and why one of them needs a new renderer
//
// A sort key is the field's wire spelling and not a second name for it
// (client_addresses.go:49-50), and SystemGroupView has three fields — `group`, `promql`,
// `value` (dto/system.go:171-173) — so the vocabulary is exactly those three. The default
// is `group` ascending, which is the first route of its kind to default to ascending:
// every numeric rollup route defaults descending because its rows are a ranking, and this
// one's rows are a catalogue, so ordering by identity is the order the page's tab strip
// reads. `value` descending is the ranking R5.1's summary cards are drawn from.
//
// queries.go:140's `sortableFloat` takes a `float64`, and dto's value is `*float64`
// (dto/system.go:173) precisely so a family with no reading renders null rather than a
// measured zero — the api/openapi.yaml `SystemGroupView` schema carries it as
// `nullable: true` for the same reason. So this file renders the pointer itself, with a
// rendering no `%020.6f` value can produce and placed below every number so a null leads
// an ascending page; system.go:134 gives the rendering and the reason it is not "".
package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/syst-m/pgsql-insights/internal/api/dto"
)

// SystemPath is R8.2's system route, named once so server.go's registration and
// openapi_annotations.go's path entry agree on the string, the way ClientAddressPath
// (client_addresses.go:70) is the only place its route's path is spelled.
const SystemPath = "/api/v1/insights/system"

// SystemEnvelope is the route's response type: the generic envelope over the row type
// this route's DTO defines, aliased so the handler's signature names the route rather
// than the generic instantiation (client_addresses.go:75's pattern for the same reason).
type SystemEnvelope = dto.Envelope[dto.SystemGroupView]

// The sort vocabulary, one const per json tag on dto.SystemGroupView — see the header's
// "Why the sort vocabulary is three" for why there are exactly three and why `group` is
// the default.
const (
	SortGroup  = "group"
	SortPromQL = "promql"
	SortValue  = "value"
)

// systemListQuerySpec is the route's sort whitelist. Unlike the rollup routes there is no
// `DefaultDesc: true`: this route's default sort is its row identity ascending, because
// the payload is a catalogue of families and not a ranking (the header's sort section
// gives the reason, and R5.1's ranking is available as `sort=value&dir=desc`).
var systemListQuerySpec = QuerySpec{
	Sorts:   []string{SortGroup, SortPromQL, SortValue},
	Default: SortGroup,
}

// SystemQuery is this route's parsed query. The route takes the shared ListQuery —
// namespace, cluster, db, from, to, limit, sort, cursor — with no route-specific member:
// R5.4's database-count guard and R5.7's compare-up-to-5 both constrain the *page*, and
// the `{metric}` route's `range` belongs to the series DTO that route does not have yet.
type SystemQuery = ListQuery

// parseSystemQuery validates the query string against systemListQuerySpec and returns it.
func parseSystemQuery(q url.Values) (SystemQuery, error) {
	return parseListQuery(q, systemListQuerySpec)
}

// systemIdentity is the row's identity for cursor encoding. SystemGroupView carries no
// namespace/cluster pair — dto/system.go:166-169 explains why the pair would be a copy of
// the request — so the family name alone is the whole identity, which is the single-field
// case databases.go:1-51's header names as the one keyset paging degrades on. Two rows can
// only share a `group` if the source violates the fourteen-name vocabulary, and the
// cursor's tiebreak below still makes the order total.
func systemIdentity(v dto.SystemGroupView) string { return v.Group }

// sortableNullableFloat renders a nullable metric value as a sortable string: a space for
// an absent reading, queries.go:140's sortableFloat for a present one.
//
// The empty string is the rendering that first suggests itself and it is wrong. The caller
// composes primary + "|" + identity, and "|" (0x7C) sorts above every digit, so "" yields
// "|network" — after every numeric key, making a missing reading last ascending and first
// descending. A space is below "-" (0x2D), so it precedes every number, either sign.
func sortableNullableFloat(v *float64) string {
	if v == nil {
		return " "
	}
	return sortableFloat(*v)
}

// systemSortKey returns the string the row sorts on for one sort key, with the identity
// appended as the tiebreak so equal values still produce a total order (the shape
// client_addresses.go:125's equivalent gives for the same reason).
func systemSortKey(v dto.SystemGroupView, key string) string {
	primary := v.Group
	switch key {
	case SortPromQL:
		primary = v.PromQL
	case SortValue:
		primary = sortableNullableFloat(v.Value)
	}
	return primary + "|" + systemIdentity(v)
}

// sortSystemRows orders rows for a response, reusing the shared comparator.
func sortSystemRows(rows []dto.SystemGroupView, key string, desc bool) {
	sortRowsBy(rows, systemSortKey, key, desc)
}

// pageSystemRows sorts and cuts one page, minting the cursor from the last row on it.
func pageSystemRows(rows []dto.SystemGroupView, q SystemQuery, now time.Time) SystemEnvelope {
	return pageRows(rows, q, systemSortKey, dto.Meta{GeneratedAt: now})
}

// SystemSource is the read side of the family aggregate as this route needs it: given a
// parsed query, every family row in its scope. The contract on an implementation is the
// one QueryList states and rollups.go follows — return the rows that match q's scope, not
// a page, because the handler pages them and that is what makes `meta.total` mean R8.4's
// "matching objects before the page was cut".
//
// `SourcedSystem` (system_source.go:173) is the implementation and its `var _
// SystemSource = (*SourcedSystem)(nil)` at system_source.go:179 is the assertion — the
// interface is deliberately the read, not the strategy, so the handler does not learn
// which tier answered. R5.3's three-tier sourcing (S7, then metrics.k8s.io, then
// degraded-with-a-note) is that source's work; emptySystemSource below is the fallback
// for a Config that names none, and `f950e0c:cmd/pgsi/main.go:616` names one.
type SystemSource interface {
	System(ctx context.Context, q ListQuery) ([]dto.SystemGroupView, error)
}

// emptySystemSource is the default, and it returns nil rows: pageRows turns that into
// `data: []` with total 0 and truncated false — the true answer for a process running
// without a metrics source, which a 500 would falsify by implying the data is unreadable
// rather than absent. R5.3's "Never render a blank chart without saying why" is the
// page's rule to satisfy with a note; the route's part is to answer honestly that there
// are no rows.
type emptySystemSource struct{}

func (emptySystemSource) System(context.Context, ListQuery) ([]dto.SystemGroupView, error) {
	return nil, nil
}

// systemSource applies the default in the accessor rather than in New, the way every
// other source field's accessor does it (client_addresses.go:190's pattern) so a typed-nil
// passed in Config still reaches the empty implementation.
func (s *Server) systemSource() SystemSource {
	if s.cfg.System == nil {
		return emptySystemSource{}
	}
	return s.cfg.System
}

// handleSystem serves GET /api/v1/insights/system.
//
// The order is the shared one and each step is the reason the previous one returned:
// parse first, so a malformed sort value is a 400 before the readiness question (a bad
// query is bad whether or not discovery finished); then readiness, because a page of rows
// from a half-synced cluster is a wrong answer rather than an early one; then the read,
// whose error is a 503 because unreadable data is unavailable, not a server fault.
func (s *Server) handleSystem(w http.ResponseWriter, r *http.Request) {
	q, err := parseSystemQuery(r.URL.Query())
	if err != nil {
		writeErrorBody(w, http.StatusBadRequest, dto.NewError(dto.ErrInvalidRequest, err.Error()))
		return
	}

	if !s.readiness.Ready() {
		writeErrorBody(w, http.StatusServiceUnavailable, dto.NewError(dto.ErrNotReady, "discovery has not completed its first sync"))
		return
	}

	rows, err := s.systemSource().System(r.Context(), q)
	if err != nil {
		writeErrorBody(w, http.StatusServiceUnavailable, dto.NewError(dto.ErrUnavailable, fmt.Sprintf("system metrics are not readable: %v", err)))
		return
	}

	env := pageSystemRows(rows, q, time.Now().UTC())
	s.logDebug("system served",
		"route", SystemPath,
		"namespace", q.Namespace,
		"cluster", q.Cluster,
		"sort", q.Sort,
		"rows", len(env.Data),
		"total", env.Meta.Total,
	)
	writeJSON(w, http.StatusOK, env)
}
