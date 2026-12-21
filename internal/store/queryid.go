// queryid.go is R4.7's join: the queryid → fingerprint read that turns the id on
// an Active Queries row into the address of R10.7's detail page.
//
// The requirement's second half — requirements.md:118's "link it to the R3 query
// detail when the id is known" — needs a fingerprint, and R3.4 makes the
// fingerprint the canonical key with the queryid informational, so the two are
// not two spellings of one value and no amount of client-side formatting converts
// between them. The one table in the schema holding both halves on one row is
// query_source: `internal/store/schema.go:143` carries
// `queryid TEXT NOT NULL DEFAULT ”` inside a primary key that begins with the
// fingerprint (`internal/store/schema.go:187`), which is exactly the mapping this
// file reads.
//
// # Why the store answers it and not the normalizer
//
// The other way to name a session's fingerprint is to run that session's own
// `query` text through query.Normalize and hash the result — no store, no query,
// no schema. It is also wrong for long statements. pg_stat_activity truncates
// `query` at track_activity_query_size (1024 bytes by default), and
// `internal/store/schema.go:88-90` records the rule that makes truncation fatal:
// "hashing the truncated form yields a different fingerprint from hashing the
// whole template". A truncated session row would produce a digest the store has
// never seen, and the link R4.7 asked for would answer not-found on exactly the
// long queries a user has a reason to click. The queryid route is exact, and it
// is what PG's query_id column exists for: the collector's own naming entry
// (`internal/collector/naming.go:288`) calls it "R4.7's link to the R3 detail",
// because PG documents pg_stat_activity.query_id as matching
// pg_stat_statements.queryid — the value statements.go writes into query_source.
//
// # Why the answer is scoped to one (namespace, cluster)
//
// A global `WHERE queryid = ?` can return a fingerprint that exists only for a
// different cluster. The caller is building a link scoped to the session's own
// cluster, so a fingerprint from elsewhere renders a detail page that answers
// not-found — the dead link R4.7's "when the id is known" exists to avoid.
// Scoping costs nothing: `internal/store/schema.go:193-194`'s
// idx_query_source_source leads with (namespace, cluster), so the index every
// other query_source read uses serves this predicate too.
//
// # Why one query for a whole page
//
// ActiveQueries returns up to collector.MaxSessions (50) rows and each row has at
// most one queryid, so the per-row alternative is fifty SELECTs for fifty
// answers. whereBuilder.in turns the page into one statement with fifty
// placeholders — the same shape series.go gives R8.11's batched read for the same
// stated reason.
package store

import (
	"context"
	"fmt"
)

// queryIDFingerprintSQL is the SELECT half of the join: every queryid in scope
// and the fingerprint it belongs to.
//
// MIN(fingerprint) with GROUP BY queryid is what makes the answer deterministic in
// the one case the schema permits it: queryid is per (database, jumble) — the
// argument `internal/store/schema.go:73-78` gives for keeping it out of the query
// table's identity — so two databases in one cluster running one template produce
// two query_source rows with the same queryid and the same fingerprint, and a
// genuine jumble collision gives two rows with the same queryid and two different
// fingerprints. Without the aggregate the driver picks whichever row the index
// reaches first and the same page can link to two different details on two
// refreshes.
//
// `queryid <> ”` is not a nicety. The empty string is the schema's documented
// sentinel for "PG reported none" (`internal/store/schema.go:141-142`), and
// without the guard an empty queryid joins to a real fingerprint and hands a
// PG13 session a link to a query it never ran.
const queryIDFingerprintSQL = `
SELECT queryid, MIN(fingerprint)
FROM query_source
`

const queryIDGroupBy = `
GROUP BY queryid
`

// FingerprintByQueryIDs resolves each queryid in queryIDs to its fingerprint
// within one (namespace, cluster) pair, and is the producer of
// dto.SessionView.Fingerprint — the field that makes requirements.md:118's "link
// it to the R3 query detail" a link rather than a number.
//
// The answer is a map, not a parallel slice, because the caller has the queryids
// and needs the fingerprint for one of them: a slice would make the pairing
// positional, and a page whose rows were re-sorted between the two calls pairs an
// id with its neighbour's fingerprint. A queryid with no row in the store is
// simply absent from the map, which is the answer that keeps R4.7's "when the id
// is known" honest — the caller leaves the field empty and the UI renders the cell
// as text.
//
// Empty input returns an empty map and no error rather than running the query.
// whereBuilder.in would render `AND 0` for the empty list (SQLite rejects `IN ()`)
// and answer no rows anyway; returning early says the same thing without a round
// trip, which is the choice series.go:230-235 makes for the identical case.
func (s *Store) FingerprintByQueryIDs(ctx context.Context, namespace, cluster string, queryIDs []string) (map[string]string, error) {
	out := make(map[string]string, len(queryIDs))
	if len(queryIDs) == 0 {
		return out, nil
	}

	w := newWhere()
	if namespace != "" {
		w.eq("namespace", namespace)
	}
	if cluster != "" {
		w.eq("cluster", cluster)
	}
	w.raw("queryid <> ''")
	w.in("queryid", queryIDs)

	rows, err := s.db.QueryContext(ctx, queryIDFingerprintSQL+w.String()+queryIDGroupBy, w.Args()...)
	if err != nil {
		return nil, fmt.Errorf("store: fingerprint by queryid: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var queryid, fingerprint string
		if err := rows.Scan(&queryid, &fingerprint); err != nil {
			return nil, fmt.Errorf("store: fingerprint by queryid scan: %w", err)
		}
		out[queryid] = fingerprint
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: fingerprint by queryid rows: %w", err)
	}
	return out, nil
}
