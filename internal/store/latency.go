// latency.go is R3.9's second half: the sampled latency histogram.
//
// R3.9 splits the latency panel in two. The four stats (min/mean/max/stddev) come
// from pg_stat_statements and are columns of query_source, so detail.go's
// detailPair already carries them and detailPair.latency has always rendered them.
// The histogram is the other half, and R3.9 names its source rather than leaving
// it open: "plus a **sampled** histogram built from the `activity` collector's
// per-session durations (R4), using our own named buckets
// (`1, 5, 25, 100, 500, 1000, 5000, 10000` ms) and accounted in §5 as R9.13."
//
// So the histogram is not derivable from the four stats — that is the whole
// divergence R3.9 records ("pg_stat_statements gives min/mean/max/stddev, not a
// distribution") — and it needs its own storage: one row per sampled session
// duration, keyed by the identity the store's other per-row tables use.
//
// # Why a table of samples rather than a table of buckets
//
// The alternative shape is one row per (identity, bucket) with an incremented
// count — the shape R9.13's Prometheus export has, and the one that would let the
// read be a single GROUP BY. It is rejected because it bakes the bucket set into
// stored rows. R3.9's eight labels would be written at write time, so a later
// change to the set leaves the old rows answering with the old one, and a bucket
// count cannot be re-derived into the durations behind it. Storing the duration and
// computing the buckets at read time keeps R3.9's bucket list in exactly one place
// — LatencyBucketLe below — which is the same property phase-6.md:230 credits the
// UI half for ("the bucket list itself comes from the payload, not from a second
// copy in TS").
//
// # The PK, and why it has a pid
//
// The four statement tables share one identity expression (R10.7's ruling:
// fingerprint, namespace, cluster, pod, datname, usename) and the two plan tables
// add a time column to it. This table adds a pid as well, for the reason that made
// plan_sample's key grow from two columns to seven (A3's R10.7 extension, quoted
// at schema.go's plan_sample docblock): two sessions of one fingerprint running
// concurrently in one round share all six columns and are sampled at the same
// instant, so a six-column key gives them one row and INSERT OR REPLACE keeps
// whichever the driver read last.
//
// For a plan sample that collision is rare enough to be the exception A3 named; for
// a sampled histogram it is the normal case, and R3.9 says why in its own words —
// "a 60 s sample of pg_stat_activity observes long-running statements far more
// often than short ones". A long-running statement is exactly the one with time to
// run twice in a round, so collapsing concurrent executions would bias the
// histogram in the same direction as the sampling itself and hide it. The pid is
// the session's own identity, the activity collector already returns it, and
// naming it in the key means two concurrent executions produce two durations instead
// of one surviving at random.
package store

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/frankellis/pgsql-insights/internal/api/dto"
)

// The DDL is schema.go's latencySampleTable, where every table's const lives; the
// PK argument is in that file's docblock and the reason the table exists at all is
// above.

// LatencyBucketLe is R3.9's named bucket set, in the order R3.9 lists it:
// "using our own named buckets (`1, 5, 25, 100, 500, 1000, 5000, 10000` ms)".
//
// It is a package-level slice rather than eight consts or an inline literal in the
// histogram function, because two products consume the same list and must not
// disagree about it: R9.13's Prometheus export ("50 fingerprints × (8 buckets +
// `_sum` + `_count`) = 500 series per cluster") enumerates the bucket labels, and
// dto.LatencyView.Buckets renders them. R9.13's series count is arithmetic on this
// slice's length, so the number and the labels have one source.
//
// Strings and not float64 because the set R9.13 completes has a +Inf member and
// encoding/json cannot marshal +Inf at all — dto.HistogramBucket.Le makes the same
// argument for the same reason, and a single type for both surfaces is cheaper
// than two spellings of one label set.
var LatencyBucketLe = []string{"1", "5", "25", "100", "500", "1000", "5000", "10000"}

// LatencyBucketsSeconds returns the same eight boundaries as LatencyBucketLe, in
// the seconds a Prometheus histogram needs.
//
// It is a function over the same slice and not a second []float64 literal, which
// is the rule this file's own header states as the reason the table-of-buckets
// storage shape was rejected: the eight labels have exactly one home, and a second
// literal in the file that renders R9.13's export would be a second copy of the
// contract (R16.8) that could be edited without this one moving. The parse is the
// same strconv.ParseFloat call BucketFor:88 makes on every comparison, so a
// malformed label is handled identically in both paths — skipped here rather than
// returned from, because one bad label must not truncate the set the way it would
// end BucketFor's loop.
//
// The division is msPerSecond (store/series.go:116), the store's own conversion,
// and it is the same one perquery.go:229 applies to the execution-time counter: a
// histogram whose `le` labels were milliseconds and whose `_sum` was seconds would
// put every observation in +Inf.
//
// metrics/http.go:80's HTTPBuckets() is the same accessor shape for the same
// reason — the set stays a package value a caller cannot append to, and callers get
// a derived copy. collector.NewHistogram copies the slice it is given, so the fresh
// slice per call costs nothing at the call site.
func LatencyBucketsSeconds() []float64 {
	out := make([]float64, 0, len(LatencyBucketLe))
	for _, le := range LatencyBucketLe {
		ms, err := strconv.ParseFloat(le, 64)
		if err != nil {
			continue
		}
		out = append(out, ms/msPerSecond)
	}
	return out
}

// BucketFor returns the name of the bucket a duration belongs in: the smallest
// label in LatencyBucketLe that is greater than or equal to it, or "+Inf" when
// none is.
//
// The comparison is done on the parsed float rather than on the label string, so
// the labels are data and this function is the only place their ordering is
// encoded. A duration of exactly 5 lands in "5" — R9.13's buckets are the
// Prometheus convention, where `le` is inclusive — and 5.000001 lands in "25".
func BucketFor(ms float64) string {
	for _, le := range LatencyBucketLe {
		bound, err := strconv.ParseFloat(le, 64)
		if err != nil {
			// A malformed label in a package-level literal is a programming
			// error, not a runtime condition, and the loop cannot recover from it:
			// skipping the entry would silently widen every other bucket.
			continue
		}
		if ms <= bound {
			return le
		}
	}
	return "+Inf"
}

// latencyHistogram is the rendered form of one row's sampled durations.
//
// It exists so detailPair.latency can be given the histogram as one value with one
// invariant — buckets is non-nil exactly when count is non-zero — instead of
// re-deriving that invariant from a bare slice at the point of use.
type latencyHistogram struct {
	// buckets is the full R3.9 set with cumulative counts when there are samples,
	// and an empty non-nil slice when there are none. Never nil: Buckets has no
	// omitempty, and `null` is what a nil slice marshals to, which the UI reads as
	// "the field is missing" rather than "there are no samples".
	buckets []dto.HistogramBucket
	sumMs   float64
	count   int64
}

// histogramFrom buckets a set of sampled durations into R3.9's histogram.
//
// The counts are cumulative — the "5" bucket counts every sample at or below 5 ms,
// not just the ones in (1, 5] — because that is what dto.HistogramBucket.Count
// specifies ("the number of sampled executions at or below Le") and what R9.13's
// Prometheus histogram shape requires. The implementation counts per exact bucket
// and then prefix-sums, which is one pass over the samples plus one over the
// labels, rather than a nested loop over both.
//
// An empty input yields an empty bucket list and a zero count, and that is the
// answer-not-available case rather than a histogram of nothing: R3.14's rule that
// "we have not measured this" and "the answer is zero" are different answers,
// applied to the histogram. A store that has never run the activity collector
// renders no buckets; one that has, and measured a query no longer running,
// renders nine buckets with zero in each.
func histogramFrom(durations []float64) latencyHistogram {
	if len(durations) == 0 {
		return latencyHistogram{buckets: []dto.HistogramBucket{}}
	}

	// One pass to count per exact bucket. The +Inf member is not in
	// LatencyBucketLe — it is the overflow bucket R9.13 counts as `_count` — so
	// the map is seeded with every label plus that one.
	counts := make(map[string]int64, len(LatencyBucketLe)+1)
	for _, le := range LatencyBucketLe {
		counts[le] = 0
	}
	var sum float64
	for _, ms := range durations {
		counts[BucketFor(ms)]++
		sum += ms
	}

	// Prefix-sum in label order. The order matters and is why the loop walks
	// LatencyBucketLe rather than the map: a cumulative histogram's "100" bucket
	// must already contain the "25" bucket's samples, and that is only true if the
	// running total is accumulated in ascending order.
	buckets := make([]dto.HistogramBucket, 0, len(LatencyBucketLe)+1)
	var running int64
	for _, le := range LatencyBucketLe {
		running += counts[le]
		buckets = append(buckets, dto.HistogramBucket{Le: le, Count: running})
	}
	// The overflow bucket closes the set. Its count is the total, which is the
	// invariant dto.LatencyView documents ("the +Inf bucket and `_count` agree")
	// and the reason Count is emitted alongside it rather than instead of it.
	running += counts["+Inf"]
	buckets = append(buckets, dto.HistogramBucket{Le: "+Inf", Count: running})

	return latencyHistogram{buckets: buckets, sumMs: sum, count: int64(len(durations))}
}

// LatencySample is one sampled session duration: R3.9's histogram input, in the
// shape the activity collector's rows translate into.
//
// It carries a fingerprint rather than a query string, for the same reason
// QuerySource does: the fingerprint is the store's canonical key (R3.4) and the
// caller that produced the sample is the one that knows how to normalize the text.
// A store-side Normalize here would put a second normalization call on the write
// path and make the store's key depend on which of the two call sites ran.
type LatencySample struct {
	Fingerprint string
	Namespace   string
	Cluster     string
	Pod         string
	Datname     string
	Usename     string
	PID         int
	// SampledAt is the round's timestamp, from the collector's injected clock
	// (R13.11) rather than from time.Now inside the store — the same rule
	// DimensionRollup.Bucket and the plan tables' captured_at follow, and the one
	// that makes a test able to write a sample at a known instant and read it back.
	SampledAt  time.Time
	DurationMS float64
}

// validate rejects the rows the table cannot key or the histogram cannot use.
//
// The rules are the other per-row tables' rules, unchanged: a 64-hex fingerprint
// (validFingerprint, the same check every write path applies), a non-empty
// namespace and cluster (the two PK parts sink.go's Publish validates on their own
// so a half-empty target cannot slip past), and a non-negative duration — a
// negative one has no bucket, and a row that cannot be bucketed is a row the
// histogram would silently drop.
func (ls LatencySample) validate() error {
	switch {
	case !validFingerprint(ls.Fingerprint):
		return fmt.Errorf("store: latency sample: invalid fingerprint %q", ls.Fingerprint)
	case ls.Namespace == "":
		return fmt.Errorf("store: latency sample %s: empty namespace", ls.Fingerprint)
	case ls.Cluster == "":
		return fmt.Errorf("store: latency sample %s: empty cluster", ls.Fingerprint)
	case ls.DurationMS < 0:
		return fmt.Errorf("store: latency sample %s: negative duration %g ms", ls.Fingerprint, ls.DurationMS)
	}
	return nil
}

// upsertLatencySampleSQL writes one sampled duration.
//
// INSERT OR REPLACE matches the other sample tables' statement shape
// (upsertDimensionSQL, and plan_sample's writer). Here the OR is load-bearing in
// the other direction from the usual reading: re-sampling the same session in the
// same round is the same measurement, and replacing it is what stops one session
// sampled twice from counting twice in the histogram.
const upsertLatencySampleSQL = `
	INSERT OR REPLACE INTO latency_sample
		(fingerprint, namespace, cluster, pod, datname, usename, pid, sampled_at, duration_ms)
	VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`

// latencyDurationsSQL is the read behind the histogram.
//
// Five of the PK's seven columns, not seven: the same narrowing detailPlansSQL
// documents for the plan list. The route has no pod parameter and detailPair is a
// fold across pods, so the page shows the pair's samples from every pod in the
// cluster; naming one of them would hide the others behind a choice no caller made.
// It also has no time predicate, for the reason detailPlansSQL gives — the detail
// route has no window parameter — and it needs no LIMIT because R9.13 fixes the
// cardinality at one row per (session, round) and retention.go ages the rows.
const latencyDurationsSQL = `
SELECT duration_ms FROM latency_sample
WHERE fingerprint = ? AND namespace = ? AND cluster = ? AND datname = ? AND usename = ?
ORDER BY pod, pid, sampled_at
`

// RecordLatencySamples writes a batch of sampled durations in one transaction.
//
// It is the histogram's writer, and the batch shape is the other tables' shape for
// the reason PutSnapshot gives: one round of the activity collector produces every
// session on every pod at once, so the unit of writing is a round, not a row.
// Validation runs over the whole batch before the transaction opens, so a bad row
// in position 40 does not leave 39 rows written and the rest not.
//
// An empty batch returns nil without opening a transaction. It is not an error:
// a cluster with no active sessions genuinely produced nothing this round, and the
// difference between "this round was empty" and "we have never run this collector"
// is R3.14's answer-not-available-vs-zero distinction, which an empty transaction
// and no transaction answer identically.
func (s *Store) RecordLatencySamples(ctx context.Context, samples []LatencySample) error {
	if len(samples) == 0 {
		return nil
	}
	for _, ls := range samples {
		if err := ls.validate(); err != nil {
			return err
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin latency samples: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(ctx, upsertLatencySampleSQL)
	if err != nil {
		return fmt.Errorf("store: prepare latency sample: %w", err)
	}
	defer stmt.Close()

	for _, ls := range samples {
		if _, err := stmt.ExecContext(ctx,
			ls.Fingerprint, ls.Namespace, ls.Cluster, ls.Pod, ls.Datname, ls.Usename,
			ls.PID, unix(ls.SampledAt), ls.DurationMS,
		); err != nil {
			return fmt.Errorf("store: record latency sample %s/%d: %w", ls.Fingerprint, ls.PID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit latency samples: %w", err)
	}
	return nil
}

// latencyDurations reads back every sampled duration for one (fingerprint,
// namespace, cluster, datname, usename) row, across pods.
//
// The returned slice is empty-and-non-nil when the row has no samples, so the
// caller cannot confuse an empty read with a failed one by way of a nil slice, and
// histogramFrom's empty-input branch is reachable without a nil check at every
// call site.
func (s *Store) latencyDurations(
	ctx context.Context,
	namespace, cluster, fingerprint, datname, usename string,
) ([]float64, error) {
	rows, err := s.db.QueryContext(ctx, latencyDurationsSQL,
		fingerprint, namespace, cluster, datname, usename)
	if err != nil {
		return nil, fmt.Errorf("store: latency durations for %s in %s/%s: %w",
			fingerprint, namespace, cluster, err)
	}
	defer rows.Close()

	durations := []float64{}
	for rows.Next() {
		var ms float64
		if err := rows.Scan(&ms); err != nil {
			return nil, fmt.Errorf("store: scan latency duration for %s: %w", fingerprint, err)
		}
		durations = append(durations, ms)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: read latency durations for %s: %w", fingerprint, err)
	}
	return durations, nil
}
