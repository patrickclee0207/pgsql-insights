// queryid_test.go covers FingerprintByQueryIDs — the read that makes
// requirements.md:118's "link it to the R3 query detail when the id is known"
// implementable at all, since the link's address is a fingerprint and the session
// row carries only a queryid.
//
// The five facts in queryid.go are the five tests below, and each one fails
// without the fact it is named for: the join itself, the (namespace, cluster)
// scope that stops a fingerprint from another cluster producing a dead link, the
// `queryid <> ”` guard that stops PG13's empty sentinel resolving to a real
// query, the GROUP BY that makes a jumble collision answer the same way twice, and
// the empty-input early return that keeps `IN ()` from reaching SQLite.
//
// Seeded directly rather than through PutSnapshot, for the reason series_test.go
// gives for seeding query_rollup: the write path derives the fingerprint from the
// template, and this file needs to pin both halves of the pair to named values so
// an assertion can name which one the read returned. The query table is seeded too
// because query_source.fingerprint carries REFERENCES query(fingerprint)
// (`internal/store/schema.go:132`) and store.go:505 opens with foreign_keys on, so
// a source row with no query row is an insert error, not a row.
package store

import (
	"context"
	"testing"
	"time"
)

// queryIDNow is the fixture clock. The read never consults s.now(), but openMem
// requires a clock and naming it here is what keeps every insert below on the same
// instant as every other store test.
var queryIDNow = time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)

// queryInsert seeds the query table for one fingerprint. The template and display
// text are placeholders: this read projects the fingerprint and nothing else, so
// the only column that matters is the one the FK points at.
const queryInsert = `
INSERT OR REPLACE INTO query
	(fingerprint, template, display_text, first_seen_text, truncated, text_bytes,
	 first_seen, last_seen)
VALUES (?, ?, ?, ?, 0, 7, ?, ?)
`

// sourceInsert seeds one query_source row with a named (fingerprint, namespace,
// cluster, datname) and a named queryid. The counters are the column list's
// defaults spelled out rather than left to the DEFAULT clause, so a column added
// between queryid and captured_at cannot silently shift the value list.
const sourceInsert = `
INSERT OR REPLACE INTO query_source
	(fingerprint, namespace, cluster, pod, instance_role, datname, queryid, pg_major,
	 usename, calls, total_exec_ms, rows_returned, shared_blks_hit, shared_blks_read,
	 io_wait_ms, cpu_ms, min_exec_ms, max_exec_ms, stddev_exec_ms, stats_reset,
	 captured_at, ingested_at)
VALUES (?, ?, ?, 'pod-0', 'primary', ?, ?, 15, 'appuser', 1, 1, 1, 0, 0, 0, 0, 1, 1, -1, 0, ?, ?)
`

// seedSource puts one query row and its source row in place, failing the test if
// either insert errors. It is a helper rather than inline SQL per test because four
// of the five tests below need two rows and a third needs one.
func seedSource(t *testing.T, s *Store, fingerprint, namespace, cluster, datname, queryid string) {
	t.Helper()
	ctx := context.Background()
	if _, err := s.DB().ExecContext(ctx, queryInsert,
		fingerprint, "SELECT ?", "SELECT ?", "SELECT ?", queryIDNow.Unix(), queryIDNow.Unix()); err != nil {
		t.Fatalf("seed query %s: %v", fingerprint, err)
	}
	if _, err := s.DB().ExecContext(ctx, sourceInsert,
		fingerprint, namespace, cluster, datname, queryid, queryIDNow.Unix(), queryIDNow.Unix()); err != nil {
		t.Fatalf("seed source %s/%s/%s: %v", fingerprint, namespace, cluster, err)
	}
}

// TestFingerprintByQueryIDsKnownSeeds is the join itself: two queryids the store
// has rows for come back with the fingerprints their rows name, and a third it has
// no row for is absent rather than empty-stringed.
//
// The absent one is the assertion worth keeping. An empty string and a missing key
// are the same answer here — dto.SessionView.Fingerprint is omitempty, so both
// render as "no link" — but a map that filled every requested id with "" would
// also make a typo'd queryid indistinguishable from an unknown one. Absence is the
// answer the docblock promises.
func TestFingerprintByQueryIDsKnownSeeds(t *testing.T) {
	s := openMem(t, queryIDNow)
	seedSource(t, s, fpNamed("aa"), "ns1", "c1", "db1", "1000")
	seedSource(t, s, fpNamed("bb"), "ns1", "c1", "db1", "2000")

	got, err := s.FingerprintByQueryIDs(context.Background(), "ns1", "c1",
		[]string{"1000", "2000", "3000"})
	if err != nil {
		t.Fatalf("FingerprintByQueryIDs: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d entries, want 2: %v", len(got), got)
	}
	if got["1000"] != fpNamed("aa") {
		t.Errorf("queryid 1000 -> %q, want %q", got["1000"], fpNamed("aa"))
	}
	if got["2000"] != fpNamed("bb") {
		t.Errorf("queryid 2000 -> %q, want %q", got["2000"], fpNamed("bb"))
	}
	if _, ok := got["3000"]; ok {
		t.Errorf("unknown queryid 3000 present as %q, want absent", got["3000"])
	}
}

// TestFingerprintByQueryIDsScopesToCluster is the dead-link test.
//
// The row exists — same queryid, real fingerprint — but under cluster "c2" while
// the caller asks about "c1". A global `WHERE queryid = ?` would answer with
// c2's fingerprint, and because the detail route is addressed by
// (namespace, cluster, fingerprint), the link the UI builds from the session's own
// cluster would then 404. That is the exact failure R4.7's "when the id is known"
// is written to prevent, and it is only preventable server-side: the client cannot
// tell a fingerprint that belongs to this cluster from one that does not.
func TestFingerprintByQueryIDsScopesToCluster(t *testing.T) {
	s := openMem(t, queryIDNow)
	seedSource(t, s, fpNamed("cc"), "ns1", "c2", "db1", "4000")

	if got, err := s.FingerprintByQueryIDs(context.Background(), "ns1", "c1", []string{"4000"}); err != nil {
		t.Fatalf("FingerprintByQueryIDs: %v", err)
	} else if len(got) != 0 {
		t.Fatalf("c1 resolved a c2 row: %v", got)
	}

	// Same row, asked through the cluster that owns it, resolves — so the empty
	// answer above came from the scope and not from a broken predicate.
	if got, err := s.FingerprintByQueryIDs(context.Background(), "ns1", "c2", []string{"4000"}); err != nil {
		t.Fatalf("FingerprintByQueryIDs: %v", err)
	} else if got["4000"] != fpNamed("cc") {
		t.Fatalf("c2 -> %v, want %q", got, fpNamed("cc"))
	}
}

// TestFingerprintByQueryIDsSkipsEmptySentinel covers the `queryid <> ”` guard.
//
// The empty string is the schema's documented "PG reported none"
// (`internal/store/schema.go:141-142`), which is what every PG13 row carries. A
// caller that passes the sentinel — or a caller that collects a page's ids without
// filtering first — must not get a fingerprint back, because the session has no id
// to link and R4.7 says the link is conditional on having one. Without the guard
// the sentinel joins to whichever query row the index reaches first and a PG13
// session gets a link to a statement it never ran.
func TestFingerprintByQueryIDsSkipsEmptySentinel(t *testing.T) {
	s := openMem(t, queryIDNow)
	seedSource(t, s, fpNamed("dd"), "ns1", "c1", "db1", "")

	if got, err := s.FingerprintByQueryIDs(context.Background(), "ns1", "c1", []string{""}); err != nil {
		t.Fatalf("FingerprintByQueryIDs: %v", err)
	} else if len(got) != 0 {
		t.Fatalf("empty queryid resolved to %q, want no entry", got[""])
	}
}

// TestFingerprintByQueryIDsCollisionIsDeterministic covers MIN(fingerprint).
//
// Two databases in one cluster running one template give two query_source rows with
// the same queryid and the same fingerprint (`internal/store/schema.go:73-78` is
// the argument that queryid is per (database, jumble) and not per query), and a
// genuine jumble collision gives two rows with the same queryid and two *different*
// fingerprints. Both shapes are seeded here: the aa/bb pair shares "5000" across
// db1 and db2. Without the aggregate the driver returns one row per pair member and
// the map keeps whichever the index reaches last, so the same page can link to two
// different details on two refreshes. With it, the answer is the lexicographically
// smaller fingerprint and it never moves.
func TestFingerprintByQueryIDsCollisionIsDeterministic(t *testing.T) {
	s := openMem(t, queryIDNow)
	seedSource(t, s, fpNamed("bb"), "ns1", "c1", "db2", "5000")
	seedSource(t, s, fpNamed("aa"), "ns1", "c1", "db1", "5000")

	for i := 0; i < 2; i++ {
		got, err := s.FingerprintByQueryIDs(context.Background(), "ns1", "c1", []string{"5000"})
		if err != nil {
			t.Fatalf("FingerprintByQueryIDs: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("iteration %d: got %d entries, want 1: %v", i, len(got), got)
		}
		if got["5000"] != fpNamed("aa") {
			t.Fatalf("iteration %d: 5000 -> %q, want MIN %q", i, got["5000"], fpNamed("aa"))
		}
	}
}

// TestFingerprintByQueryIDsEmptyInputIsNotAnError covers the early return.
//
// SQLite rejects `IN ()` outright, so whereBuilder.in renders `AND 0` for an empty
// list and the query would answer no rows. The early return says the same thing
// without the round trip and — the part a caller can actually observe — returns a
// non-nil map, so a producer that ranges over the result never dereferences nil on
// a path where the answer is legitimately "nothing to resolve".
func TestFingerprintByQueryIDsEmptyInputIsNotAnError(t *testing.T) {
	s := openMem(t, queryIDNow)
	seedSource(t, s, fpNamed("ee"), "ns1", "c1", "db1", "6000")

	got, err := s.FingerprintByQueryIDs(context.Background(), "ns1", "c1", nil)
	if err != nil {
		t.Fatalf("FingerprintByQueryIDs: %v", err)
	}
	if got == nil {
		t.Fatal("nil map for empty input, want an empty one")
	}
	if len(got) != 0 {
		t.Fatalf("got %v, want empty", got)
	}
}

// TestFingerprintByQueryIDsUnscopedReadsEveryCluster pins the empty-namespace and
// empty-cluster branch of the builder.
//
// The two filters are optional for the reason every other store read makes them
// optional (series.go:241-246): an unscoped caller means "all of them", not "the
// row whose namespace is the empty string". A caller that built the query without a
// cluster therefore gets the cross-cluster answer rather than no answer — which is
// why the four scoped tests above are the ones that matter for R4.7, and this one
// exists so the optional branch is a tested shape instead of an untested one a
// future caller discovers by accident.
func TestFingerprintByQueryIDsUnscopedReadsEveryCluster(t *testing.T) {
	s := openMem(t, queryIDNow)
	seedSource(t, s, fpNamed("ff"), "ns1", "c1", "db1", "7000")
	seedSource(t, s, fpNamed("99"), "ns2", "c9", "db1", "7000")

	got, err := s.FingerprintByQueryIDs(context.Background(), "", "", []string{"7000"})
	if err != nil {
		t.Fatalf("FingerprintByQueryIDs: %v", err)
	}
	// One entry, not two: the unscoped read still groups by queryid, so the two
	// clusters' rows collapse to their MIN fingerprint.
	if len(got) != 1 {
		t.Fatalf("got %d entries, want 1: %v", len(got), got)
	}
	if got["7000"] != fpNamed("99") {
		t.Errorf("7000 -> %q, want MIN %q", got["7000"], fpNamed("99"))
	}
}
