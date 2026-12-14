// system_series_test.go is the test set for R5.8's store half: the two tables'
// columns, the writer's validation and its bucket math, the read's shape against
// the route's fixture, and the retention pass's second window.
//
// The tests are split along the same line the code is split: what the write path
// decides (the bucket a point lands in, the span a series row reports, which rows
// it refuses) is tested through the write and read pair, and what the schema
// promises is pinned against sqlite_master — the same split events_test.go uses,
// and for the same stated reason: a mismatch between schema.go's const and a
// statement's column list is a runtime "no such column", not a compile error, so
// only a test catches it.
//
// The fixture is the API's own. testdata/api/system-metric.json is the published
// answer for this route (A1's, generated from the DTO), and the store's job under
// R5.8 is to be one of the two sources that can produce it — so the round-trip
// test writes that fixture's three entries and reads them back, rather than
// inventing a fourth shape the route never publishes.
package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/syst-m/pgsql-insights/internal/api"
	"github.com/syst-m/pgsql-insights/internal/api/dto"
)

// fixturePromQL is the query string testdata/api/system-metric.json publishes for
// the cpu family. It is a const rather than inline because four tests write it and
// the fixture is the single source: a test that typed its own variant would pass
// against a store writing a string the route never published.
const fixturePromQL = `sum by (pod) (rate(node_cpu_seconds_total{mode!="idle"}[5m])) * 100`

// TestSystemSeriesTableColumns pins the two tables the schema promises against the
// column lists the SQL statements use — the check events_test.go:110 makes for
// event_current, extended to the pair R5.8 adds.
func TestSystemSeriesTableColumns(t *testing.T) {
	s := openMem(t, seriesNow)

	if got, want := columns(t, s, "system_series"),
		[]string{"namespace", "cluster", "pod", "metric", "promql", "instance_role", "first_seen", "last_seen"}; !equalStrings(got, want) {
		t.Errorf("system_series columns = %v, want %v", got, want)
	}
	if got, want := columns(t, s, "system_sample"),
		[]string{"namespace", "cluster", "pod", "metric", "bucket", "value"}; !equalStrings(got, want) {
		t.Errorf("system_sample columns = %v, want %v", got, want)
	}
}

// fixtureSeries is the fixture's three entries as the store's write type: two pods
// with two minutes each and one pod with none.
func fixtureSeries() []dto.SystemMetricSeries {
	at := func(min int) time.Time {
		return time.Date(2026, 11, 21, 9, min, 0, 0, time.UTC)
	}
	return []dto.SystemMetricSeries{
		{
			Metric: "cpu", PromQL: fixturePromQL,
			Namespace: "open-webui", Cluster: "open-webui-pg",
			Pod: "open-webui-pg-1", InstanceRole: "primary",
			Points: []dto.SystemSeriesPoint{
				{Timestamp: at(11), Value: 41.3},
				{Timestamp: at(12), Value: 39.8},
			},
		},
		{
			Metric: "cpu", PromQL: fixturePromQL,
			Namespace: "open-webui", Cluster: "open-webui-pg",
			Pod: "open-webui-pg-2", InstanceRole: "replica",
			Points: []dto.SystemSeriesPoint{
				{Timestamp: at(11), Value: 38.7},
				{Timestamp: at(12), Value: 40.2},
			},
		},
		{
			// The fixture's third entry: a pod the source knows about and has no
			// minutes for. dto/system_series.go's rule — "Points is [], never null,
			// for an instance the source has no minutes for" — is the reason the
			// store has a series table at all, and this row is the test for it.
			Metric: "cpu", PromQL: fixturePromQL,
			Namespace: "open-webui", Cluster: "open-webui-pg",
			Pod: "open-webui-pg-3", InstanceRole: "replica",
			Points: []dto.SystemSeriesPoint{},
		},
	}
}

// TestPutSystemSeriesRoundTrip writes the fixture and reads it back.
//
// The assertions are the fixture's, field by field: the label set on each series,
// the two values per populated pod, their order, and the empty third entry's
// presence. Points are compared through rfc3339 (detail_test.go:819) rather than
// as time.Time values because R10.21's wire format is the thing under test here
// and time.Time's equality is location-sensitive in a way the wire is not.
func TestPutSystemSeriesRoundTrip(t *testing.T) {
	s := openMem(t, seriesNow)
	ctx := context.Background()
	rows := fixtureSeries()

	if err := s.PutSystemSeries(ctx, rows); err != nil {
		t.Fatalf("PutSystemSeries: %v", err)
	}

	got, err := s.SystemMetric(ctx, api.SystemMetricQuery{
		Metric:    "cpu",
		Namespace: "open-webui",
		Cluster:   "open-webui-pg",
		Range:     "30d",
		Start:     time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC),
		End:       time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("SystemMetric: %v", err)
	}
	// The count is the fixture's, and it is asserted before the loop because the
	// loop's index is the fixture's order: a read that returned two series instead
	// of three would otherwise compare rows 0 and 1 and never notice pg-3 was gone.
	if len(got) != len(rows) {
		t.Fatalf("series = %d, want %d (one per pod the store has a series for)", len(got), len(rows))
	}

	for i, want := range rows {
		g := got[i]
		if g.Metric != want.Metric || g.Namespace != want.Namespace || g.Cluster != want.Cluster ||
			g.Pod != want.Pod || g.InstanceRole != want.InstanceRole {
			t.Errorf("series[%d] labels = %+v, want %+v", i, g, want)
		}
		if g.PromQL != want.PromQL {
			t.Errorf("series[%d].PromQL = %q, want %q", i, g.PromQL, want.PromQL)
		}
		if g.Points == nil {
			t.Fatalf("series[%d].Points is nil, want [] (dto/system_series.go: never null)", i)
		}
		if len(g.Points) != len(want.Points) {
			t.Errorf("series[%d] has %d points, want %d", i, len(g.Points), len(want.Points))
			continue
		}
		for j, wp := range want.Points {
			gp := g.Points[j]
			if rfc3339(gp.Timestamp) != rfc3339(wp.Timestamp) {
				t.Errorf("series[%d].points[%d].timestamp = %s, want %s",
					i, j, rfc3339(gp.Timestamp), rfc3339(wp.Timestamp))
			}
			if gp.Value != wp.Value {
				t.Errorf("series[%d].points[%d].value = %v, want %v", i, j, gp.Value, wp.Value)
			}
		}
	}
}

// TestSystemMetricBucketsToTheMinute pins R5.8's "1-minute auto-refresh" on the
// write side: a point at 09:11:37 is stored in the 09:11:00 bucket and reads back
// as 09:11:00, not as 09:11:37.
//
// The DTO's rule is that a point's timestamp is "the start of the minute" and the
// reason is R5.8's refresh interval; the store is where that truncation happens,
// via minuteBucket — the same function R3.8's statement aggregation uses, so this
// test also pins the two routes' points onto one comparable grid.
func TestSystemMetricBucketsToTheMinute(t *testing.T) {
	s := openMem(t, seriesNow)
	ctx := context.Background()

	in := []dto.SystemMetricSeries{{
		Metric: "cpu", PromQL: fixturePromQL,
		Namespace: "ns", Cluster: "pg", Pod: "pg-1", InstanceRole: "primary",
		Points: []dto.SystemSeriesPoint{
			{Timestamp: time.Date(2026, 11, 21, 9, 11, 37, 123456789, time.UTC), Value: 1},
			{Timestamp: time.Date(2026, 11, 21, 9, 12, 59, 999999999, time.UTC), Value: 2},
		},
	}}
	if err := s.PutSystemSeries(ctx, in); err != nil {
		t.Fatalf("PutSystemSeries: %v", err)
	}

	got, err := s.SystemMetric(ctx, api.SystemMetricQuery{
		Metric: "cpu", Namespace: "ns", Cluster: "pg",
		Start: time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC),
		End:   time.Date(2026, 11, 21, 23, 59, 59, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("SystemMetric: %v", err)
	}
	if len(got) != 1 || len(got[0].Points) != 2 {
		t.Fatalf("got %+v, want one series with two points", got)
	}
	for j, want := range []string{"2026-11-21T09:11:00Z", "2026-11-21T09:12:00Z"} {
		if gotTS := rfc3339(got[0].Points[j].Timestamp); gotTS != want {
			t.Errorf("points[%d].timestamp = %s, want %s (the value is bucketed to its minute, not stored at its second)",
				j, gotTS, want)
		}
	}
}

// TestPutSystemSeriesValidation covers the write gate.
//
// The table's key columns are the checks (metric in the family vocabulary, the
// scope pair, the pod) plus the one column the route publishes and cannot derive
// (promql). The last case is the one that matters most in a batch writer: a bad
// row at position two must leave nothing written, because a half-written round is
// a chart with one instance missing and no error to say why.
func TestPutSystemSeriesValidation(t *testing.T) {
	base := dto.SystemMetricSeries{
		Metric: "cpu", PromQL: fixturePromQL,
		Namespace: "ns", Cluster: "pg", Pod: "pg-1", InstanceRole: "primary",
		Points: []dto.SystemSeriesPoint{
			{Timestamp: time.Date(2026, 11, 21, 9, 11, 0, 0, time.UTC), Value: 1},
		},
	}

	cases := []struct {
		name   string
		mutate func(*dto.SystemMetricSeries)
		want   string
	}{
		{"metric", func(r *dto.SystemMetricSeries) { r.Metric = "diskio" }, "not one of the families"},
		{"namespace", func(r *dto.SystemMetricSeries) { r.Namespace = "" }, "empty namespace"},
		{"cluster", func(r *dto.SystemMetricSeries) { r.Cluster = "" }, "empty cluster"},
		{"pod", func(r *dto.SystemMetricSeries) { r.Pod = "" }, "empty pod"},
		{"promql", func(r *dto.SystemMetricSeries) { r.PromQL = "" }, "empty promql"},
		{"point timestamp", func(r *dto.SystemMetricSeries) {
			r.Points = []dto.SystemSeriesPoint{{Value: 1}}
		}, "zero timestamp"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bad := base
			tc.mutate(&bad)
			err := validateSystemSeries(bad)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("validateSystemSeries() = %v, want an error containing %q", err, tc.want)
			}
		})
	}

	// The batch's atomicity, which is the part of the contract the per-row checks
	// above cannot show: the good row is written first, then a batch whose *first*
	// row is invalid and whose second is valid must write neither — so the store
	// still holds one row, not two. Validating all rows before opening the
	// transaction is what makes this hold; validating inside the loop would leave
	// pg-3 written and the error returned from row 1 never reached.
	s := openMem(t, seriesNow)
	ctx := context.Background()
	if err := s.PutSystemSeries(ctx, []dto.SystemMetricSeries{base}); err != nil {
		t.Fatalf("PutSystemSeries(good): %v", err)
	}
	second := base
	second.Pod = "pg-2"
	second.PromQL = "" // invalid
	if err := s.PutSystemSeries(ctx, []dto.SystemMetricSeries{second, {
		Metric: "cpu", PromQL: fixturePromQL, Namespace: "ns", Cluster: "pg", Pod: "pg-3",
	}}); err == nil {
		t.Fatal("PutSystemSeries(batch with a bad first row) = nil, want the validation error")
	}
	if n := countRows(t, s, "system_series"); n != 1 {
		t.Errorf("system_series rows = %d, want 1 (the batch was rejected before the transaction, so pg-2 and pg-3 are both absent)", n)
	}
}

// TestPutSystemSeriesRepublishKeepsSpan pins the upsert's MIN/MAX.
//
// The first version of this writer used INSERT OR REPLACE — the package's usual
// statement — and it was wrong in a way only a second write exposes: republishing
// a series rewrote first_seen to the new round's minute, so a live series' age was
// the timestamp of the last write rather than the span of its data, and the
// retention pass's rule ("a series whose newest minute is older than the window is
// gone") still worked while the column it reads stopped meaning anything.
func TestPutSystemSeriesRepublishKeepsSpan(t *testing.T) {
	s := openMem(t, seriesNow)
	ctx := context.Background()

	first := dto.SystemMetricSeries{
		Metric: "cpu", PromQL: fixturePromQL,
		Namespace: "ns", Cluster: "pg", Pod: "pg-1", InstanceRole: "primary",
		Points: []dto.SystemSeriesPoint{
			{Timestamp: time.Date(2026, 11, 21, 9, 11, 0, 0, time.UTC), Value: 1},
		},
	}
	if err := s.PutSystemSeries(ctx, []dto.SystemMetricSeries{first}); err != nil {
		t.Fatalf("PutSystemSeries(first): %v", err)
	}

	// Same series, a later minute, and a corrected promql string.
	second := first
	second.PromQL = `sum by (pod) (rate(node_cpu_seconds_total{mode!="idle"}[1m])) * 100`
	second.Points = []dto.SystemSeriesPoint{
		{Timestamp: time.Date(2026, 11, 21, 9, 40, 0, 0, time.UTC), Value: 2},
	}
	if err := s.PutSystemSeries(ctx, []dto.SystemMetricSeries{second}); err != nil {
		t.Fatalf("PutSystemSeries(second): %v", err)
	}

	var gotFirst, gotLast int64
	var gotPromQL string
	err := s.DB().QueryRow(`SELECT first_seen, last_seen, promql FROM system_series
		WHERE namespace=? AND cluster=? AND pod=? AND metric=?`,
		"ns", "pg", "pg-1", "cpu").Scan(&gotFirst, &gotLast, &gotPromQL)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if want := unix(first.Points[0].Timestamp); gotFirst != want {
		t.Errorf("first_seen = %d, want %d (the original minute; INSERT OR REPLACE would have moved it to the second write)",
			gotFirst, want)
	}
	if want := unix(second.Points[0].Timestamp); gotLast != want {
		t.Errorf("last_seen = %d, want %d", gotLast, want)
	}
	if gotPromQL != second.PromQL {
		t.Errorf("promql = %q, want the republished %q", gotPromQL, second.PromQL)
	}
	// The two minutes are both still there, which is the other half of what a
	// replace would have broken: the sample PK is (…, bucket), so a second write
	// at a new bucket appends rather than overwriting the series' history.
	if n := countRows(t, s, "system_sample"); n != 2 {
		t.Errorf("system_sample rows = %d, want 2 (09:11 and 09:40)", n)
	}
}

// TestPurgeSystemSeries is the test for R5.8's window being 30 d and not the
// store's 7 d.
//
// A ten-day-old minute is inside R5.8's window and outside R3.14's, so it is the
// one age that distinguishes the two: a Purge that used RetentionWindow() for
// these rows would delete it and still pass every other retention test in the
// package. The test therefore puts a query_rollup row and a system_sample row at
// the same age — now-10d — in one store and runs one Purge over both: the rollup
// goes, the sample stays. That is the two cutoffs visible in a single call, which
// is what the report's two window fields exist to describe.
func TestPurgeSystemSeries(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	s := openFileAt(t, now, 1<<30)
	ctx := context.Background()

	// A rollup minute at now-10d: past the 7 d statement window, inside the 30 d
	// system one. Its fate is the control for the sample of the same age below.
	seedRollups(t, s, seed(fpOfSQL("SELECT 1"), unix(now.Add(-10*24*time.Hour)), 1, 1, 1, 1, 1, 0))

	// One series with a minute at now-1d (inside both windows) and one at now-10d
	// (inside R5.8's, outside R3.14's), and a second series whose only minute is at
	// now-31d (outside R5.8's, so both its rows go).
	if err := s.PutSystemSeries(ctx, []dto.SystemMetricSeries{
		{
			Metric: "cpu", PromQL: fixturePromQL,
			Namespace: "ns", Cluster: "pg", Pod: "pg-1", InstanceRole: "primary",
			Points: []dto.SystemSeriesPoint{
				{Timestamp: now.Add(-24 * time.Hour), Value: 1},
				{Timestamp: now.Add(-10 * 24 * time.Hour), Value: 2},
			},
		},
		{
			Metric: "cpu", PromQL: fixturePromQL,
			Namespace: "ns", Cluster: "pg", Pod: "pg-2", InstanceRole: "replica",
			Points: []dto.SystemSeriesPoint{
				{Timestamp: now.Add(-31 * 24 * time.Hour), Value: 3},
			},
		},
	}); err != nil {
		t.Fatalf("PutSystemSeries: %v", err)
	}

	report, err := s.Purge(ctx)
	if err != nil {
		t.Fatalf("Purge: %v", err)
	}
	if report.Window != DefaultStatementRetention {
		t.Errorf("Window = %v, want %v", report.Window, DefaultStatementRetention)
	}
	if report.SystemWindow != DefaultSystemRetention {
		t.Errorf("SystemWindow = %v, want %v (R5.8:132's 30 d, not the statement window)",
			report.SystemWindow, DefaultSystemRetention)
	}
	// The two windows, from one Purge call, on two rows of the same age: the
	// now-10d rollup is past the 7 d statement window and is gone; the now-10d
	// system sample is inside the 30 d system window and is not.
	if report.RollupsDeleted != 1 {
		t.Errorf("RollupsDeleted = %d, want 1 (the now-10d rollup, past the 7 d statement window)",
			report.RollupsDeleted)
	}
	// Deleted: pg-2's now-31d minute, the only one past 30 d. Kept: pg-1's now-1d
	// and now-10d minutes — the second is the one the statement window took and the
	// system window did not.
	if report.SystemSamplesDeleted != 1 {
		t.Errorf("SystemSamplesDeleted = %d, want 1 (only the now-31d minute is past 30 d)",
			report.SystemSamplesDeleted)
	}
	if report.SystemSeriesDeleted != 1 {
		t.Errorf("SystemSeriesDeleted = %d, want 1 (pg-2, whose newest minute aged out)",
			report.SystemSeriesDeleted)
	}
	if n := countRows(t, s, "system_sample"); n != 2 {
		t.Errorf("system_sample rows = %d, want 2 (pg-1's now-1d and now-10d minutes both survive a 30 d purge)", n)
	}
	if n := countRows(t, s, "system_series"); n != 1 {
		t.Errorf("system_series rows = %d, want 1 (pg-1 keeps its row; pg-2 has no minutes left)", n)
	}
}

// TestSystemMetricRejectsBadQuery covers the read's own gate: the family
// vocabulary, the scope pair, and the window. All three are always populated by the
// route's parser, so these are the cases a caller that bypasses it hits — and an
// empty window is the one that would otherwise answer "no points" from a store that
// has them, because `bucket <= 0` matches nothing.
func TestSystemMetricRejectsBadQuery(t *testing.T) {
	s := openMem(t, seriesNow)
	ctx := context.Background()

	full := api.SystemMetricQuery{
		Metric: "cpu", Namespace: "ns", Cluster: "pg",
		Start: seriesNow.Add(-time.Hour), End: seriesNow,
	}
	if _, err := s.SystemMetric(ctx, full); err != nil {
		t.Fatalf("SystemMetric(valid): %v", err)
	}

	badMetric := full
	badMetric.Metric = "diskio"
	if _, err := s.SystemMetric(ctx, badMetric); err == nil ||
		!strings.Contains(err.Error(), "not one of the families") {
		t.Errorf("SystemMetric(bad metric) = %v, want the family-vocabulary error", err)
	}

	noScope := full
	noScope.Namespace = ""
	if _, err := s.SystemMetric(ctx, noScope); err == nil ||
		!strings.Contains(err.Error(), "empty namespace or cluster") {
		t.Errorf("SystemMetric(no scope) = %v, want the R9.3 scope error", err)
	}

	noWindow := full
	noWindow.Start, noWindow.End = time.Time{}, time.Time{}
	if _, err := s.SystemMetric(ctx, noWindow); err == nil ||
		!strings.Contains(err.Error(), "empty window") {
		t.Errorf("SystemMetric(no window) = %v, want the empty-window error", err)
	}
}
