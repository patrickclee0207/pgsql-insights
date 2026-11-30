// latency_test.go is the test set for R3.9's sampled histogram: the bucket list,
// the boundaries, the cumulative accounting, the writer's key, and the detail page
// that renders the result.
//
// The tests are split along the same line latency.go splits the code — the pure
// half (BucketFor, histogramFrom) needs no database and is where the arithmetic
// bugs live, and the SQL half (RecordLatencySamples, latencyDurations) is where
// the key bugs live. A single "record then read" test would cover both and
// attribute neither: a wrong cumulative count and a collapsed PK both show up as
// "the numbers are off", and the two are fixed in different files.
package store

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestLatencyBucketLeSet pins the bucket list to the literal R3.9 writes into
// requirements.md:100 ("using our own named buckets
// (`1, 5, 25, 100, 500, 1000, 5000, 10000` ms)").
//
// The want list is typed here rather than parsed out of the spec, which is the
// normal duplication, and it earns its keep on the second assertion: R9.13's
// accounted series count is arithmetic on this slice's length, so a bucket added to
// the set without re-doing §5's budget fails this test.
//
// The spec's own two numbers disagree and the test says so rather than picking one
// silently (filed to A3, 2026-11-30): requirements.md:192 writes "50 fingerprints ×
// (8 buckets + `_sum` + `_count`) = **450 series per cluster**", and the formula it
// gives is 10 series per fingerprint — eight named buckets plus `_sum` plus `_count`,
// with `+Inf` not a separate Prometheus series because `_count` is it — so 50 × 10
// is 500, not 450. 450 is the product for 9 series per fingerprint (no `_sum`) or
// for 45 fingerprints. The test asserts the formula's value, because the formula is
// what the code implements; the cell's product is A3's to amend.
func TestLatencyBucketLeSet(t *testing.T) {
	want := []string{"1", "5", "25", "100", "500", "1000", "5000", "10000"}
	if len(LatencyBucketLe) != len(want) {
		t.Fatalf("LatencyBucketLe = %v, want %v", LatencyBucketLe, want)
	}
	for i := range want {
		if LatencyBucketLe[i] != want[i] {
			t.Errorf("LatencyBucketLe[%d] = %q, want %q", i, LatencyBucketLe[i], want[i])
		}
	}
	if n := 50 * (len(LatencyBucketLe) + 2); n != 500 {
		t.Errorf("R9.13 series count from this bucket set = %d, want 500 (50 × (8 buckets + _sum + _count))", n)
	}
}

// TestBucketFor is the boundary table.
//
// Every label gets a case at exactly its own value, because `le` is inclusive in
// the Prometheus convention dto.HistogramBucket follows and an off-by-one in the
// comparison (a `<` where the spec needs `<=`) moves exactly one duration per
// bucket and is invisible in a test that samples 3 ms and 40 ms. The +Inf cases are
// the two above the top label.
func TestBucketFor(t *testing.T) {
	for _, tc := range []struct {
		ms   float64
		want string
	}{
		{0.4, "1"},
		{1, "1"},
		{1.0000001, "5"},
		{5, "5"},
		{5.000001, "25"},
		{25, "25"},
		{25.5, "100"},
		{100, "100"},
		{100.5, "500"},
		{500, "500"},
		{500.5, "1000"},
		{1000, "1000"},
		{1000.5, "5000"},
		{5000, "5000"},
		{5000.5, "10000"},
		{10000, "10000"},
		{10000.5, "+Inf"},
		{99999, "+Inf"},
	} {
		if got := BucketFor(tc.ms); got != tc.want {
			t.Errorf("BucketFor(%g) = %q, want %q", tc.ms, got, tc.want)
		}
	}
}

// TestHistogramFrom is the accounting: per-exact counts, the prefix sum, and the
// invariant dto.LatencyView documents ("the +Inf bucket and `_count` agree").
//
// The counts are compared through itoa (retention_test.go:70) so the want table can
// hold them as strings next to the string labels they pair with.
//
// The sample set puts exactly one duration in most buckets and three in the "100"
// one, so a bucket that swallows its neighbour's samples shows up as a wrong number
// rather than as a plausible total. The durations are not sorted and not unique:
// the function must not depend on input order, and duplicate durations are the
// common case (two sessions of the same query in one round).
func TestHistogramFrom(t *testing.T) {
	durations := []float64{20000, 30, 0.5, 2000, 700, 3, 30, 0.5, 30}

	h := histogramFrom(durations)

	// Cumulative: each bucket's count is every sample at or below its label.
	want := [][2]string{
		{"1", "2"},   // 0.5, 0.5
		{"5", "3"},   // + 3
		{"25", "3"},  // nothing lands in (5, 25]
		{"100", "6"}, // + 30, 30, 30
		{"500", "6"}, // nothing lands in (100, 500]
		{"1000", "7"},
		{"5000", "8"},
		{"10000", "8"}, // nothing lands in (5000, 10000]
		{"+Inf", "9"},
	}
	if len(h.buckets) != len(want) {
		t.Fatalf("buckets = %d, want %d (R3.9's eight plus +Inf)", len(h.buckets), len(want))
	}
	for i, w := range want {
		got := h.buckets[i]
		if got.Le != w[0] || itoa(got.Count) != w[1] {
			t.Errorf("buckets[%d] = {%s,%d}, want {%s,%s}", i, got.Le, got.Count, w[0], w[1])
		}
	}

	if h.count != 9 {
		t.Errorf("count = %d, want 9", h.count)
	}
	if sum := 22794.0; h.sumMs != sum {
		t.Errorf("sumMs = %g, want %g", h.sumMs, sum)
	}
	// The invariant, stated as code: the overflow bucket and _count are the same
	// number, which is what makes dto's "every bucketed duration is counted
	// exactly once" auditable rather than merely asserted.
	if h.buckets[len(h.buckets)-1].Count != h.count {
		t.Errorf("+Inf bucket = %d, _count = %d, want them equal",
			h.buckets[len(h.buckets)-1].Count, h.count)
	}

	b, err := json.Marshal(h.buckets)
	if err != nil {
		t.Fatalf("json.Marshal(buckets) = %v", err)
	}
	if !strings.Contains(string(b), `"le":"+Inf"`) {
		t.Errorf("marshalled buckets %s has no +Inf member", b)
	}

	// The empty input is the answer-not-available half of R3.14: no buckets, not
	// nine empty ones. detail_test.go's TestDetailPairLatency renders this value,
	// so the branch is asserted here and consumed there.
	for _, empty := range [][]float64{nil, {}} {
		e := histogramFrom(empty)
		if e.buckets == nil || len(e.buckets) != 0 {
			t.Errorf("histogramFrom(%v).buckets = %v, want an empty non-nil slice", empty, e.buckets)
		}
		if e.count != 0 || e.sumMs != 0 {
			t.Errorf("histogramFrom(%v) = %g ms over %d, want 0/0", empty, e.sumMs, e.count)
		}
	}
}

// TestLatencySampleValidate is the write gate.
//
// The four rules are latency.go's validate(); the cases are one per rule plus the
// two fields it deliberately does not check. Pod and usename are absent from the
// switch because both have a legal empty value in the table's own key — usename's
// empty-string DEFAULT in schema.go's DDL is the spec's answer for a session
// with no role, and an empty pod is a session the collector could not place — so
// rejecting them would reject rows the table is built to store.
func TestLatencySampleValidate(t *testing.T) {
	fp := fpNamed("aa")
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	good := LatencySample{
		Fingerprint: fp, Namespace: "prod", Cluster: "pg", Pod: "pg-1",
		Datname: "db1", Usename: "appuser", PID: 4001, SampledAt: now, DurationMS: 3,
	}
	if err := good.validate(); err != nil {
		t.Fatalf("validate(good) = %v, want nil", err)
	}

	for _, tc := range []struct {
		name string
		mut  func(*LatencySample)
		want string
	}{
		{"bad fingerprint", func(s *LatencySample) { s.Fingerprint = "not-64-hex" }, "invalid fingerprint"},
		{"empty namespace", func(s *LatencySample) { s.Namespace = "" }, "empty namespace"},
		{"empty cluster", func(s *LatencySample) { s.Cluster = "" }, "empty cluster"},
		{"negative duration", func(s *LatencySample) { s.DurationMS = -0.5 }, "negative duration"},
	} {
		s := good
		tc.mut(&s)
		err := s.validate()
		if err == nil {
			t.Errorf("%s: validate = nil, want an error", tc.name)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: validate = %v, want it to mention %q", tc.name, err, tc.want)
		}
	}
}

// TestRecordLatencySamples is the writer and the key.
//
// The three assertions are the three ways the write can be wrong. The first is the
// round-trip: every duration the batch carried comes back, and the ORDER BY's
// output (pod, then pid) is what proves the rows are distinct rather than
// deduplicated by a key too narrow to hold them. The second is the replacement:
// re-sampling one session in the same round replaces its duration instead of
// adding a second one, which is what the pid in the PK buys — without it the two
// pg-1 sessions collapse to one row and the read returns two durations, not three.
// The third is the batch's atomicity: a bad row anywhere in the batch means no row
// is written, because validate runs over the whole slice before the transaction
// opens.
func TestRecordLatencySamples(t *testing.T) {
	s, now, fp := detailFixture(t)
	ctx := context.Background()

	batch := []LatencySample{
		{Fingerprint: fp, Namespace: "prod", Cluster: "pg", Pod: "pg-1", Datname: "db1",
			Usename: "appuser", PID: 4001, SampledAt: now, DurationMS: 3},
		{Fingerprint: fp, Namespace: "prod", Cluster: "pg", Pod: "pg-1", Datname: "db1",
			Usename: "appuser", PID: 4002, SampledAt: now, DurationMS: 700},
		{Fingerprint: fp, Namespace: "prod", Cluster: "pg", Pod: "pg-2", Datname: "db1",
			Usename: "appuser", PID: 5001, SampledAt: now, DurationMS: 20000},
	}
	if err := s.RecordLatencySamples(ctx, batch); err != nil {
		t.Fatalf("RecordLatencySamples: %v", err)
	}

	got, err := s.latencyDurations(ctx, "prod", "pg", fp, "db1", "appuser")
	if err != nil {
		t.Fatalf("latencyDurations: %v", err)
	}
	want := []float64{3, 700, 20000} // pg-1/4001, pg-1/4002, pg-2/5001
	if len(got) != len(want) {
		t.Fatalf("durations = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("durations[%d] = %g, want %g", i, got[i], want[i])
		}
	}

	// Re-sample pg-1/4001 with a new duration: the PK's (pid, sampled_at) pair
	// matches, so the row is replaced and the count stays 3.
	if err := s.RecordLatencySamples(ctx, []LatencySample{{
		Fingerprint: fp, Namespace: "prod", Cluster: "pg", Pod: "pg-1", Datname: "db1",
		Usename: "appuser", PID: 4001, SampledAt: now, DurationMS: 9,
	}}); err != nil {
		t.Fatalf("re-record: %v", err)
	}
	got, err = s.latencyDurations(ctx, "prod", "pg", fp, "db1", "appuser")
	if err != nil {
		t.Fatalf("latencyDurations after re-record: %v", err)
	}
	if len(got) != 3 || got[0] != 9 {
		t.Errorf("durations after re-record = %v, want [9 700 20000]", got)
	}

	// The other pair in the same cluster: db2's samples must not appear on db1's
	// read. The fixture has a (pg-1, db2, appuser) row, so the FK is satisfied and
	// this is a real row, not one the schema rejects.
	if err := s.RecordLatencySamples(ctx, []LatencySample{{
		Fingerprint: fp, Namespace: "prod", Cluster: "pg", Pod: "pg-1", Datname: "db2",
		Usename: "appuser", PID: 6001, SampledAt: now, DurationMS: 44,
	}}); err != nil {
		t.Fatalf("record db2 sample: %v", err)
	}
	got, err = s.latencyDurations(ctx, "prod", "pg", fp, "db1", "appuser")
	if err != nil {
		t.Fatalf("latencyDurations after db2 write: %v", err)
	}
	if len(got) != 3 {
		t.Errorf("db1 durations after a db2 write = %v, want the same 3 (the read is keyed by datname)", got)
	}

	// An empty batch is not an error and opens no transaction.
	if err := s.RecordLatencySamples(ctx, nil); err != nil {
		t.Errorf("RecordLatencySamples(nil) = %v, want nil", err)
	}

	// A bad row in the middle of a batch writes nothing.
	before := countRows(t, s, "latency_sample")
	err = s.RecordLatencySamples(ctx, []LatencySample{
		{Fingerprint: fp, Namespace: "prod", Cluster: "pg", Pod: "pg-1", Datname: "db1",
			Usename: "appuser", PID: 7001, SampledAt: now, DurationMS: 5},
		{Fingerprint: "bad", Namespace: "prod", Cluster: "pg", Pod: "pg-1", Datname: "db1",
			Usename: "appuser", PID: 7002, SampledAt: now, DurationMS: 5},
		{Fingerprint: fp, Namespace: "prod", Cluster: "pg", Pod: "pg-1", Datname: "db1",
			Usename: "appuser", PID: 7003, SampledAt: now, DurationMS: 5},
	})
	if err == nil {
		t.Fatal("RecordLatencySamples with an invalid row = nil, want an error")
	}
	if n := countRows(t, s, "latency_sample"); n != before {
		t.Errorf("rows after a rejected batch = %d, want %d (validate runs before the transaction)", n, before)
	}
}

// TestQueryDetailServesHistogram is the wiring: the detail route's Latency field
// is built from the samples the store holds, not from the statement counters alone.
//
// detail_test.go's TestDetailPairLatency tests the pure render and this test covers
// the line that joins the read to it — the call site in queryDetail, which is where
// a wrong pair (db2's samples on a db1 page) or a dropped argument would show up.
func TestQueryDetailServesHistogram(t *testing.T) {
	s, now, fp := detailFixture(t)
	ctx := context.Background()

	if err := s.RecordLatencySamples(ctx, []LatencySample{
		{Fingerprint: fp, Namespace: "prod", Cluster: "pg", Pod: "pg-1", Datname: "db1",
			Usename: "appuser", PID: 4001, SampledAt: now, DurationMS: 3},
		{Fingerprint: fp, Namespace: "prod", Cluster: "pg", Pod: "pg-2", Datname: "db1",
			Usename: "appuser", PID: 5001, SampledAt: now, DurationMS: 20000},
	}); err != nil {
		t.Fatalf("RecordLatencySamples: %v", err)
	}

	d, err := s.queryDetail(ctx, "prod", "pg", fp, "db1", "")
	if err != nil {
		t.Fatalf("queryDetail: %v", err)
	}
	if !d.Latency.Sampled {
		t.Error("Latency.Sampled = false, want true (the pair has samples)")
	}
	if len(d.Latency.Buckets) != 9 {
		t.Fatalf("Latency.Buckets = %d, want 9 (R3.9's eight plus +Inf)", len(d.Latency.Buckets))
	}
	// The histogram's own numbers, not the pair's: 3 + 20000 over 2 samples, where
	// the statement counters are 140+80 ms over 22 calls.
	if d.Latency.SumMs != 20003 || d.Latency.Count != 2 {
		t.Errorf("Latency.SumMs/Count = %g/%d, want 20003/2 (the histogram's, not the pair's 220/22)",
			d.Latency.SumMs, d.Latency.Count)
	}
	if d.Latency.MeanMs != 10 {
		t.Errorf("Latency.MeanMs = %g, want 10 (220/22, the statement mean; the histogram's own mean is the biased one)",
			d.Latency.MeanMs)
	}
	// The db2 page gets db2's one sample, not db1's two.
	d2, err := s.queryDetail(ctx, "prod", "pg", fp, "db2", "")
	if err != nil {
		t.Fatalf("queryDetail(db2): %v", err)
	}
	if d2.Latency.Sampled {
		t.Error("db2 Latency.Sampled = true, want false (no samples recorded for that pair)")
	}
	if len(d2.Latency.Buckets) != 0 {
		t.Errorf("db2 Latency.Buckets = %d, want 0", len(d2.Latency.Buckets))
	}
	if d2.Latency.SumMs != 50 || d2.Latency.Count != 5 {
		t.Errorf("db2 Latency.SumMs/Count = %g/%d, want 50/5 (the pair's own counters)",
			d2.Latency.SumMs, d2.Latency.Count)
	}
}

// TestPurgeDeletesLatencySamples is the retention half: the table ages at the
// store's window and the report counts what it removed.
//
// The fresh row must survive and the aged one must not, which is the pair of
// assertions a single DELETE can fail in two directions: a predicate that is too
// aggressive empties the table, and one that never matches leaves the report at
// zero forever.
func TestPurgeDeletesLatencySamples(t *testing.T) {
	s, now, fp := detailFixture(t)
	ctx := context.Background()

	// The fixture's fingerprint, so the FK's parent row exists; its own sources are
	// at now-1h and now-30m, inside the 24 h memory window, so the orphan pass has
	// no opinion about it and the only thing this Purge can do to this fingerprint
	// is age its samples.
	if err := s.RecordLatencySamples(ctx, []LatencySample{
		{Fingerprint: fp, Namespace: "prod", Cluster: "pg", Pod: "pg-1", Datname: "db1",
			Usename: "appuser", PID: 1, SampledAt: now, DurationMS: 5},
		{Fingerprint: fp, Namespace: "prod", Cluster: "pg", Pod: "pg-1", Datname: "db1",
			Usename: "appuser", PID: 2, SampledAt: now.Add(-48 * time.Hour), DurationMS: 6},
	}); err != nil {
		t.Fatalf("RecordLatencySamples: %v", err)
	}

	report, err := s.Purge(ctx)
	if err != nil {
		t.Fatalf("Purge: %v", err)
	}
	if report.LatencySamplesDeleted != 1 {
		t.Errorf("LatencySamplesDeleted = %d, want 1 (the 48 h-old row, inside the 24 h memory window)",
			report.LatencySamplesDeleted)
	}
	if n := countRows(t, s, "latency_sample"); n != 1 {
		t.Errorf("rows after Purge = %d, want 1", n)
	}
}
