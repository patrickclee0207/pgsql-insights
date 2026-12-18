// query_plans.go is the SQLite half of R8.2's
// GET /api/v1/insights/queries/{fingerprint}/plans route: the method that makes
// the route answer for the fingerprints the store has, instead of the 404 its
// stub hands back for all of them.
//
// # The gap this file closes
//
// The route exists: api/query_plans.go:78 declares QueryPlansPath, :192 renders
// its 404 branch, :211 sets meta.total from the source's slice length. The table
// exists: schema.go:345's planSampleTable, written on every snapshot by
// statements.go:93's insertPlanSampleSQL. The store had no method, so the
// accessor at api/query_plans.go:142 fell through to :130's
// emptyQueryPlansSource, whose QueryPlans at :133 answers ErrQueryPlansNotFound
// for every triple — a 404 for fingerprints that have samples in the table.
//
// It is the Events gap one route over. api/events.go:47-51 promised store.Events
// by name, 987e8cc wrote the method, and the one line in cmd/pgsi/main.go that
// stops api.Config's accessor choosing the stub landed separately in f2fc83f.
// This file is the same two halves for QueryPlans: the method here, the field
// assignment there.
//
// # The two answers this route has to tell apart
//
// api/query_plans.go:126-129 is this method's spec, quoted: "A real source
// distinguishes the two cases this default cannot: a query row with zero captured
// samples answers 200 with `data: []` (R3.10's capture is bounded at
// 5 plans/minute/cluster, so most rows legitimately have none yet), and only a
// fingerprint the store has never seen answers 404."
//
// Both directions are the bug, and they cost different things. A 404 for a real
// row with no samples tells the client the query does not exist when R3.10's own
// ceiling means most rows have none yet. A 200-with-empty for a triple that was
// never seen turns a mistyped fingerprint into a page that says "no plans",
// which is a true-looking answer to a question nobody asked. So the method reads
// plan_sample first and consults the existence query only when that read comes
// back empty: plan_sample.fingerprint REFERENCES query(fingerprint)
// (schema.go:347, A3's S30) means rows present *prove* the row exists, so the
// common case costs one query rather than two.
//
// # Which samples one triple owns
//
// Three columns — fingerprint, namespace, cluster — because those are the route's
// three parameters, and api/query_plans.go:38-41 says "the three together are the
// row". detail.go's detailPlansSQL at :117 constrains five, adding datname and
// usename, because R10.7 scopes the detail page to one (database, user) pair and
// that route has two optional parameters to say which. This route has no
// optionals, so the set it names is the whole fingerprint: every pod, every
// database, every user. That is why this is a separate statement and not a shared
// one — the two routes ask for different row sets with the same three values plus
// two this caller cannot supply.
//
// The existence check is query_source JOIN query, the same predicate detail.go's
// detailSourcesSQL uses, not query alone. query's PK is the fingerprint by itself
// (schema.go:79's table has no namespace or cluster column), so a check against
// query would answer 200-with-empty for a cluster the fingerprint was never seen
// in — the second failure direction above, arriving through the back door.
// query_source is where the triple lives, and joining it is what makes a sample
// under ns-a fail to answer for ns-b in both directions.
//
// # Why a second store sentinel
//
// store.go:640's ErrUnknownFingerprint is this package's existing not-found value
// and it is not reusable here: it wraps api.ErrQueryDetailNotFound, and
// api/query_plans.go:192 matches only api.ErrQueryPlansNotFound. Reusing it would
// drop the plans handler into its `case err != nil` at :195 and answer 503
// Unavailable to a 404 question — the exact failure A3's S35 split exists to
// prevent, one route over. ErrQueryPlansNotFound in store.go wraps the plans
// sentinel and is what this method returns; the test asserts both hops of the
// chain, because asserting only the store's own name is how a route ends up with
// a not-found error its handler cannot see.
//
// # Why this SELECT has no LIMIT
//
// detail.go:150 caps its inline copy at 20 for the reason its own docblock gives:
// the detail page shows a summary and the paged route holds the rest. This route
// *is* that route, and it does not page — handleQueryPlans sets Truncated:false
// at :212 and Total:len(plans) at :211 unconditionally, so a LIMIT here would
// make both fields lie: total would report the cap and truncated would deny it.
// The unbounded set is bounded by retention instead — R3.10's 5 plans per minute
// per cluster over the 7 d window is 5×60×24×7 = 50 400 rows per cluster, and
// retention is what keeps the table at that size.
//
// # The row type, and why detail.go now scans through it
//
// planSampleRow is the seven selected columns in one place, with scanArgs and
// view as its only two methods. detail.go's detailPlans had the same seven fields
// declared inline and the same seven-field literal; topn.go's queryListRow is the
// precedent for the fix (detail.go:156-157 says so outright: "one mapping from a
// stored row to the DTO, shared by the list route and this one"), and events.go's
// argument for sharing a statement applies to a scan list too: two copies of a
// column list drift, and the drift is a runtime "no such column", not a compile
// error.
//
// # The nil receiver
//
// api/server.go:202 carries the typed-nil caveat (2b63f1e): `cfg.X =
// (*store.Store)(nil)` is not `== nil`, so the accessor hands back the typed nil
// and the implementation must answer on a nil receiver. QueryPlans answers the
// not-found error, which is what emptyQueryPlansSource answers and therefore what
// a caller already accepts from an unconfigured server. events.go:196's Events
// follows the same rule for its route; detail.go:232's QueryDetail does not — it
// reads s.db unguarded and panics — which is the difference between the two
// precedents and the reason this file follows events.go's.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/syst-m/pgsql-insights/internal/api"
	"github.com/syst-m/pgsql-insights/internal/api/dto"
)

// The contract this file exists to satisfy, asserted rather than implied.
// api/query_plans.go:112 is the interface; the test-side twin of the assertion is
// TestStoreImplementsQueryPlansSource, for the reason events_test.go:106-111 gives
// (a signature that drifts fails the test build, and the source-side assertion is
// the one staticcheck can see).
var _ api.QueryPlansSource = (*Store)(nil)

// queryPlansSQL is the route's read: every plan_sample row the triple owns, newest
// first.
//
// Its column list is detail.go's detailPlansSQL list verbatim — see the header for
// why the two statements are separate and the row type is not. No LIMIT, for the
// reason the header gives.
const queryPlansSQL = `
SELECT captured_at, method, availability, sql, plan_json, plan_hash, message
FROM plan_sample
WHERE fingerprint = ? AND namespace = ? AND cluster = ?
ORDER BY captured_at DESC
`

// queryPlansRowSQL answers the question the sample read cannot answer on its own:
// does the store have a query row for this triple at all.
//
// It runs only when queryPlansSQL returned nothing, and it is scoped through
// query_source rather than through query because query is keyed on the fingerprint
// alone — the header's "Which samples one triple owns" carries the argument, and
// detail.go's detailSourcesSQL is the in-house precedent for the same join with
// the same three values.
const queryPlansRowSQL = `
SELECT 1
FROM query_source s
JOIN query q ON q.fingerprint = s.fingerprint
WHERE s.fingerprint = ? AND s.namespace = ? AND s.cluster = ?
LIMIT 1
`

// planSampleRow is one plan_sample row as the SELECT returns it.
//
// It exists so detail.go and this file share one scan-and-map. The struct is the
// seven selected columns and nothing more: the six PK columns the SELECT does not
// name (fingerprint, namespace, cluster, pod, datname, usename) are the caller's
// WHERE clause, already in hand, and copying them into the row would be a second
// place for the pair to disagree with the query that filtered on them.
type planSampleRow struct {
	capturedAt   int64
	method       string
	availability string
	sql          string
	planJSON     []byte
	planHash     string
	message      string
}

// scanArgs is the row's scan target, in queryPlansSQL's column order.
//
// A pointer receiver, and it has to be one: with a value receiver the &-addresses
// this returns point at the copy, rows.Scan fills the copy, and the caller's row
// stays zero — a failure mode that compiles, and that topn.go's value-receiver
// view() cannot have because view only reads. It is also a method rather than
// seven &-address arguments at each call site so the order lives in exactly one
// place: rows.Scan matches positionally and silently, so a swapped pair compiles,
// runs, and puts the method string in the sql field.
func (r *planSampleRow) scanArgs() []any {
	return []any{
		&r.capturedAt, &r.method, &r.availability,
		&r.sql, &r.planJSON, &r.planHash, &r.message,
	}
}

// view is the row as the DTO.
//
// plan_json is the nullable column: an unavailable plan (R3.10's (c), insufficient
// table privileges) has a row with no plan bytes, and json.RawMessage of a nil
// []byte marshals to nothing under omitempty — which is exactly dto's rule
// ("Omitted when there is no plan, which is R3.10's (c)"). detail.go's inline scan
// carried the same comment; it moved here with the mapping rather than being written
// twice.
func (r planSampleRow) view() dto.PlanSampleView {
	return dto.PlanSampleView{
		CapturedAt:   timeFromUnix(r.capturedAt),
		Method:       r.method,
		Availability: r.availability,
		SQL:          r.sql,
		PlanJSON:     json.RawMessage(r.planJSON),
		PlanHash:     r.planHash,
		Message:      r.message,
	}
}

// QueryPlans implements api.QueryPlansSource: every captured plan the
// (namespace, cluster, fingerprint) triple owns, newest first, unpaged.
//
// The return is always non-nil alongside a nil error, so a caller's `len(x)` and
// `x != nil` agree (the rule sink.go:165-168 states for Samples and every list
// read in this package follows). The handler normalises nil at
// api/query_plans.go:205-207 anyway; the rule exists because the store's other
// callers are tests and other store methods, not the handler.
//
// The two answers the header describes are the whole control flow: rows, then —
// only if there are none — the existence check.
func (s *Store) QueryPlans(ctx context.Context, namespace, cluster, fingerprint string) ([]dto.PlanSampleView, error) {
	if s == nil || s.db == nil {
		// The typed-nil answer api/server.go:202 requires; see the header. It is
		// the error, not the empty slice, because that is what the stub this
		// method replaces answers, and a caller that handled the stub must keep
		// getting the same thing.
		return nil, fmt.Errorf("store: query plans: %w", ErrQueryPlansNotFound)
	}

	rows, err := s.db.QueryContext(ctx, queryPlansSQL, fingerprint, namespace, cluster)
	if err != nil {
		return nil, fmt.Errorf("store: query plans: %w", err)
	}
	defer rows.Close()

	out := []dto.PlanSampleView{}
	for rows.Next() {
		var r planSampleRow
		if err := rows.Scan(r.scanArgs()...); err != nil {
			return nil, fmt.Errorf("store: query plans scan: %w", err)
		}
		out = append(out, r.view())
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: query plans rows: %w", err)
	}
	if len(out) > 0 {
		return out, nil
	}

	// Empty. Now the question the sample read cannot answer on its own.
	//
	// The order is not a style choice: a row in plan_sample implies a row in
	// query through the FK, so a non-empty result needs no second query, and the
	// only fingerprints that pay for the existence check are the ones about to
	// answer 200-with-empty or 404 — which is the minority and the set where the
	// extra read is the entire point.
	var exists int64
	err = s.db.QueryRowContext(ctx, queryPlansRowSQL, fingerprint, namespace, cluster).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("store: no query row for %s/%s/%s: %w", namespace, cluster, fingerprint, ErrQueryPlansNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("store: query plans exists check: %w", err)
	}
	return out, nil
}
