// system_series.go is R5.8's store half: the writer and the read behind
// GET /api/v1/insights/system/{metric}.
//
// # Which half of R5.8 this is
//
// requirements.md:132 is one sentence and it names two sources inside a
// parenthesis: "Retain and serve 30 days of system metrics (**from Prometheus when
// configured, from the store otherwise**) with a 1-minute auto-refresh, matching
// Cloud SQL's stated retention and refresh." The Prometheus half is
// api.SourcedSystem (internal/api/system_source.go:173, A2's — R5.3's tier chain:
// S7, then metrics.k8s.io, then degraded-with-a-note). This file is the
// "otherwise", and the two are interchangeable behind one interface:
// api.SystemMetricSource (internal/api/system_metric.go:157), which the handler
// selects through Config.SystemMetric (system_metric.go:170) without knowing
// which tier answered.
//
// # Why the write path takes the DTO's type
//
// Every other write method in this package takes a store-side row type —
// []DimensionRollup, []LatencySample, Snapshot — and this one does not. The
// reason is the interface above: an implementation of a route's source has to
// return what the route publishes, and the route publishes
// dto.SystemMetricSeries (internal/api/dto/system_series.go, fixture
// testdata/api/system-metric.json). Defining a store-side SystemSeries for the
// input and converting it to the DTO on the way out would put two structs with
// the same seven fields in the tree — R16.8's one-copy rule's subject — separated
// by a conversion that can only be tested for being the identity. Taking the DTO
// on both sides makes the store's output the shape the API already publishes, by
// construction rather than by a test that would have to be written to notice.
//
// # The bucket, and the arithmetic R5.8's two numbers produce
//
// The bucket is minuteBucket() (store.go:508), R3.8's existing minute-boundary
// function, not a second truncation: R5.8's "1-minute auto-refresh" and R8.11's
// query-series bucket are the same minute, and dto/system_series.go says so —
// "the same bucket R8.11 fixes for the query series, so the two routes' points
// are comparable on one chart". A second function that truncated a timestamp to
// the same minute is R16.8's second copy; one that truncated it to a *different*
// minute is what would break that sentence.
//
// The window and the interval are the requirement's other two numbers, and they
// are the whole of §5's budget: 30 d × 1440 min/d = **43 200 points per series**.
// docs/requirements/cardinality.md sizes the system family (R9.7:186) at ~4 000
// series per cluster and the reference environment at four clusters, so this
// table's family is 16 000 series × 43 200 points ≈ 691.2 M samples — 1.04 GB at
// the ~1.5 B/sample that document's Prometheus figure uses, out of the 1.57 GB it
// predicts in total. That is the largest single family in the budget, and it is
// why R5.8's window is its own knob rather than a widening of the statement
// store's 7 d (see DefaultSystemRetention for the pairing requirements.md:348
// makes). The 1.5 B/sample is that document's *Prometheus* compression number and
// not a SQLite row size — the store's rows are wider, as query_rollup's are — and
// §3.4:218's "a single 1 Gi PVC gives 7–30 days of history" is the sentence that
// sizes the SQLite side; the commit message carries the same arithmetic.
package store

import (
	"context"
	"fmt"
	"time"

	"github.com/syst-m/pgsql-insights/internal/api"
	"github.com/syst-m/pgsql-insights/internal/api/dto"
)

// The read interface the store now implements, asserted for the reason
// detail.go:52 and series.go:53 give — a Go method no interface names is never
// checked, and the first draft of this package had two such methods.
//
// Only the series route's. api.SystemSource (internal/api/system.go:165, the
// fourteen-row aggregate) is deliberately not implemented here: R5.8 scopes "the
// system series", which is the `{metric}` route, and the aggregate's per-family
// single value is R5.1/R5.2's contract with its own source tier and its own
// not-available-vs-zero rules (dto.SystemGroupView.Value is a *float64 for
// reasons this file has no bearing on).
var _ api.SystemMetricSource = (*Store)(nil)

// upsertSystemSeriesSQL writes one series row, keeping the earliest and newest
// minute the store has ever seen for it.
//
// INSERT OR REPLACE — the statement shape upsertLatencySampleSQL and
// upsertDimensionSQL use — is wrong here for one reason and it is the column
// retention reads. A replace rewrites the whole row, so republishing a series each
// round would move first_seen to this round's minute and the series would age
// forever: retention.go's age rule ("a series whose newest minute is older than
// the window is gone") needs first_seen/last_seen to be the span of the data, not
// the timestamp of the last write. statements.go:52 and :63 are the precedent this
// follows — the two places in the package that already need MIN/MAX over an
// existing row — and the DO UPDATE keeps promql and instance_role refreshing in
// place, which is what a re-resolved role or a corrected query string needs.
const upsertSystemSeriesSQL = `
INSERT INTO system_series
	(namespace, cluster, pod, metric, promql, instance_role, first_seen, last_seen)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(namespace, cluster, pod, metric) DO UPDATE SET
	promql        = excluded.promql,
	instance_role = excluded.instance_role,
	first_seen    = MIN(first_seen, excluded.first_seen),
	last_seen     = MAX(last_seen, excluded.last_seen)`

// insertSystemSampleSQL writes one minute of one series.
//
// OR REPLACE, and the OR is load-bearing in the same direction
// upsertLatencySampleSQL documents: re-publishing a minute the collector already
// reported is a re-measurement of the same interval, and replacing it is what
// stops one round that ran twice from producing two values for one minute.
const insertSystemSampleSQL = `
INSERT OR REPLACE INTO system_sample
	(namespace, cluster, pod, metric, bucket, value)
VALUES (?, ?, ?, ?, ?, ?)`

// systemSeriesSQL is the route's series list: every instance the store has a
// series for, for the requested family and cluster.
//
// It is a separate query from the points below, and that is what makes the
// fixture's third entry representable. testdata/api/system-metric.json's last
// entry is `open-webui-pg-3` with `"points": []`, and dto/system_series.go's rule
// for it is "`Points` is `[]`, never null, for an instance the source has no
// minutes for". A points-only table cannot say that — a series with no rows is
// not a row — so the series is one table and the minutes are another, which is the
// same split schema.go's query/query_rollup pair makes for the same reason.
const systemSeriesSQL = `
SELECT pod, instance_role, promql FROM system_series
WHERE namespace = ? AND cluster = ? AND metric = ?
ORDER BY pod`

// systemSampleSQL is the window's points for every instance in one query.
//
// The window predicate is the reason this is not folded into the query above:
// R5.8's 30 d retention and R10.15's range vocabulary are two different numbers,
// and a chart asked for 1 h of a 30 d series has to be able to get one hour. The
// ORDER BY is (pod, bucket) so each instance's points arrive oldest-first, which
// is the order the DTO's slice keeps and the order the chart draws — the same
// choice seriesGroupBy makes for the query series.
const systemSampleSQL = `
SELECT pod, bucket, value FROM system_sample
WHERE namespace = ? AND cluster = ? AND metric = ? AND bucket >= ? AND bucket <= ?
ORDER BY pod, bucket`

// validateSystemSeries rejects the rows the table cannot key or the route cannot
// serve.
//
// The rules are the other write paths' rules, applied to the DTO's fields: the
// metric has to be one of the fourteen families the route's own vocabulary
// recognises (dto.IsMetricFamily — the same call system_metric.go:194 makes
// before it ever reaches a source, so a store that accepted a fifteenth name would
// write rows no route can ask for); namespace and cluster are the two every write
// path validates on their own (sink.go's Publish, latency.go:243); and pod is
// required here because R9.3's base set names it and this table's PK is the
// triple, even though the DTO's tag makes it omitempty for the aggregate-shaped
// case that sibling has and this route does not.
//
// promql is required for the reason it is a column at all: the route publishes it
// and an empty string there is the fixture's field rendered as `""` — a chart
// toolbar whose "View in Prometheus" link (R5.6) has no query to link with.
//
// A point's timestamp must be non-zero. Its value has no rule: R9.3's sample value
// is a float64 and every number a collector reports is legal, including 0 — which
// is why the DTO makes this field a plain float64 rather than the pointer its two
// siblings use (dto/system_series.go's "Why `value` is a plain float64 here").
func validateSystemSeries(r dto.SystemMetricSeries) error {
	switch {
	case !dto.IsMetricFamily(r.Metric):
		return fmt.Errorf("store: system series %q: not one of the families dto.MetricFamilies defines (R5.2)", r.Metric)
	case r.Namespace == "":
		return fmt.Errorf("store: system series %s: empty namespace", r.Metric)
	case r.Cluster == "":
		return fmt.Errorf("store: system series %s/%s: empty cluster", r.Namespace, r.Metric)
	case r.Pod == "":
		return fmt.Errorf("store: system series %s/%s: empty pod (R9.3's base set puts it in every series' labels, and in this table's PK)", r.Namespace, r.Metric)
	case r.PromQL == "":
		return fmt.Errorf("store: system series %s/%s/%s: empty promql", r.Namespace, r.Metric, r.Pod)
	}
	for _, p := range r.Points {
		if p.Timestamp.IsZero() {
			return fmt.Errorf("store: system series %s/%s/%s: point with zero timestamp", r.Namespace, r.Metric, r.Pod)
		}
	}
	return nil
}

// systemSeriesSpan returns the earliest and newest bucket a row's points fall in.
//
// A row with no points answers (now, now) rather than (0, 0): the fixture's
// empty-points entry is a series the store knows about and has no minutes for, and
// the two columns are the age rule's input. Zeroing them would put the row at
// 1970-01-01 and the very next Purge would delete the series the write path had
// just created — the same failure unix()'s zero-time guard exists to avoid, one
// table over.
func (s *Store) systemSeriesSpan(points []dto.SystemSeriesPoint) (int64, int64) {
	if len(points) == 0 {
		n := unix(s.now())
		return n, n
	}
	first, last := minuteBucket(points[0].Timestamp), minuteBucket(points[0].Timestamp)
	for _, p := range points[1:] {
		b := minuteBucket(p.Timestamp)
		if b < first {
			first = b
		}
		if b > last {
			last = b
		}
	}
	return first, last
}

// PutSystemSeries writes a batch of per-instance series in one transaction.
//
// The batch shape is the other tables' shape for the reason RecordLatencySamples
// gives: one round of the system collectors produces every instance's series at
// once, so the unit of writing is a round, not a row. Validation runs over the
// whole batch before the transaction opens, so a bad series in position 40 does
// not leave 39 written and the rest not.
//
// An empty batch returns nil without opening a transaction, for the same stated
// reason: a round that produced nothing and "we have never run this" are different
// answers (R3.14's not-available-vs-zero) and an empty transaction and no
// transaction answer them identically.
//
// It is idempotent per minute: writing the same round twice replaces the same
// buckets and moves neither first_seen nor last_seen (upsertSystemSeriesSQL's
// MIN/MAX), which is what makes a retried round safe.
func (s *Store) PutSystemSeries(ctx context.Context, rows []dto.SystemMetricSeries) error {
	if len(rows) == 0 {
		return nil
	}
	for _, r := range rows {
		if err := validateSystemSeries(r); err != nil {
			return err
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin system series: %w", err)
	}
	defer tx.Rollback()

	seriesStmt, err := tx.PrepareContext(ctx, upsertSystemSeriesSQL)
	if err != nil {
		return fmt.Errorf("store: prepare system series: %w", err)
	}
	defer seriesStmt.Close()

	sampleStmt, err := tx.PrepareContext(ctx, insertSystemSampleSQL)
	if err != nil {
		return fmt.Errorf("store: prepare system sample: %w", err)
	}
	defer sampleStmt.Close()

	for _, r := range rows {
		first, last := s.systemSeriesSpan(r.Points)
		if _, err := seriesStmt.ExecContext(ctx,
			r.Namespace, r.Cluster, r.Pod, r.Metric, r.PromQL, r.InstanceRole, first, last,
		); err != nil {
			return fmt.Errorf("store: put system series %s/%s/%s: %w", r.Namespace, r.Metric, r.Pod, err)
		}
		for _, p := range r.Points {
			if _, err := sampleStmt.ExecContext(ctx,
				r.Namespace, r.Cluster, r.Pod, r.Metric, minuteBucket(p.Timestamp), p.Value,
			); err != nil {
				return fmt.Errorf("store: put system sample %s/%s/%s: %w", r.Namespace, r.Metric, r.Pod, err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit system series: %w", err)
	}
	return nil
}

// SystemMetric is api.SystemMetricSource's method: the store tier's answer to
// GET /api/v1/insights/system/{metric}.
//
// The two queries are the two tables, and the order matters for the fixture's
// third entry: the series list comes first and every row in it gets a non-nil
// Points slice before a single sample is read, so a series with no minutes in the
// requested window is present with `[]` rather than missing. The handler's
// builder (system_metric.go:236) normalises a nil slice too, so the rule survives
// a caller that builds the struct by hand — but this file is the place the
// invariant is actually produced, and producing it here is what makes the store's
// answer and the fixture's agree without a second normalisation step.
//
// A sample whose pod is not in the series list is skipped rather than invented
// into a series: the series table is the inventory, and a sample with no series
// row is a write that bypassed PutSystemSeries (the FK-less pair schema.go
// documents for query_rollup's shape), not a series the route should draw.
func (s *Store) SystemMetric(ctx context.Context, q api.SystemMetricQuery) ([]dto.SystemMetricSeries, error) {
	if !dto.IsMetricFamily(q.Metric) {
		return nil, fmt.Errorf("store: system metric %q: not one of the families dto.MetricFamilies defines (R5.2)", q.Metric)
	}
	// The window is the route's, already resolved from R10.15's range vocabulary by
	// parseSystemMetricQuery. A zero end would make `bucket <= 0` match nothing and
	// answer "no points" for a store that has them, so it is rejected rather than
	// answered — the same reason unix() refuses to store the zero time as a date.
	if q.Start.IsZero() || q.End.IsZero() {
		return nil, fmt.Errorf("store: system metric %s: empty window (start %s, end %s): the route resolves a range before asking a source",
			q.Metric, q.Start.Format(time.RFC3339), q.End.Format(time.RFC3339))
	}
	if q.Namespace == "" || q.Cluster == "" {
		return nil, fmt.Errorf("store: system metric %s: empty namespace or cluster (R9.3: the series this route returns are labelled with the pair)", q.Metric)
	}

	seriesRows, err := s.db.QueryContext(ctx, systemSeriesSQL, q.Namespace, q.Cluster, q.Metric)
	if err != nil {
		return nil, fmt.Errorf("store: system series: %w", err)
	}
	defer seriesRows.Close()

	var out []dto.SystemMetricSeries
	byPod := make(map[string]int)
	for seriesRows.Next() {
		var pod, role, promql string
		if err := seriesRows.Scan(&pod, &role, &promql); err != nil {
			return nil, fmt.Errorf("store: scan system series: %w", err)
		}
		// A duplicate pod is a schema-level impossibility (the PK is the triple plus
		// the metric, and the metric is fixed by the WHERE) — but the map's answer
		// to a duplicate decides which row the points land on, so it is decided here
		// rather than left to iteration order.
		if _, dup := byPod[pod]; dup {
			continue
		}
		byPod[pod] = len(out)
		out = append(out, dto.SystemMetricSeries{
			Metric:       q.Metric,
			PromQL:       promql,
			Namespace:    q.Namespace,
			Cluster:      q.Cluster,
			Pod:          pod,
			InstanceRole: role,
			Points:       []dto.SystemSeriesPoint{},
		})
	}
	if err := seriesRows.Err(); err != nil {
		return nil, fmt.Errorf("store: system series: %w", err)
	}

	sampleRows, err := s.db.QueryContext(ctx, systemSampleSQL,
		q.Namespace, q.Cluster, q.Metric, unix(q.Start), unix(q.End))
	if err != nil {
		return nil, fmt.Errorf("store: system samples: %w", err)
	}
	defer sampleRows.Close()

	for sampleRows.Next() {
		var (
			pod    string
			bucket int64
			value  float64
		)
		if err := sampleRows.Scan(&pod, &bucket, &value); err != nil {
			return nil, fmt.Errorf("store: scan system sample: %w", err)
		}
		i, ok := byPod[pod]
		if !ok {
			continue
		}
		out[i].Points = append(out[i].Points, dto.SystemSeriesPoint{
			Timestamp: timeFromUnix(bucket),
			Value:     value,
		})
	}
	if err := sampleRows.Err(); err != nil {
		return nil, fmt.Errorf("store: system samples: %w", err)
	}
	return out, nil
}
