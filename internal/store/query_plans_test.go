// query_plans_test.go is the test half of query_plans.go, and it is organised
// around the one distinction the route exists to make: a fingerprint with samples,
// a fingerprint with a row and no samples, and a triple the store has never seen.
//
// The fixture is not detail_test.go's. detailFixture gives one fingerprint across
// three sources, which is the right shape for a page that folds (datname,
// usename) pairs and the wrong one here: this route's scoping question is
// namespace-and-cluster, and a fixture with one namespace and one cluster cannot
// ask it. So this file builds three fingerprints across two namespaces and two
// clusters, one of which has no plans at all — the three states the method answers
// differently, in one store.
//
// The table test carries the three states plus both scoping directions; the three
// tests after it each pin one thing the table cannot, because a whole-slice compare
// reports them as the wrong symptom: an ORDER BY that dropped (it would show up as
// "sample 0 has the wrong availability"), and a nullable column that stopped being
// omittable (it would show up as a wrong `plan` string rather than as a key that
// should not be on the wire at all).

package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/syst-m/pgsql-insights/internal/api"
	"github.com/syst-m/pgsql-insights/internal/api/dto"
)

// The three SQL texts, one per fixture fingerprint. They differ in the table
// name, not only the literal, and that is load-bearing: the normalizer replaces
// literals with placeholders, so three texts that differ only by their literal all
// normalize to one template and the store registers one fingerprint for all three
// (detail_test.go's fixture relies on exactly that). Distinct tables is what makes
// three fingerprints exist.
const (
	plansSQLa = "SELECT id FROM invoices WHERE order_id = 101"
	plansSQLb = "SELECT id FROM orders WHERE order_id = 202"
	plansSQLc = "SELECT id FROM customers WHERE order_id = 303"
)

// plansFixture is a store with three fingerprints and the exact plan counts the
// route documents:
//
//	fpA  prod/pg-a/pg-a-1/appdb        two samples, one available, one not
//	fpB  staging/pg-b/pg-b-1/appdb     one sample
//	fpC  prod/pg-a/pg-a-2/appdb        zero samples — a query row and no plan rows
//
// fpA and fpC share a namespace and a cluster so the zero-sample case has a
// neighbour that is not empty; fpA and fpB share nothing but their shape, so every
// scoping assertion has a second row to be wrong about.
type plansFixture struct {
	s        *Store
	fpA      string
	fpB      string
	fpC      string
	samplesA []dto.PlanSampleView
	sampleB  dto.PlanSampleView
}

func newPlansFixture(t *testing.T) plansFixture {
	t.Helper()
	s := openMem(t, seriesNow)
	ctx := context.Background()
	t0, t1 := seriesNow.Add(-time.Hour), seriesNow.Add(-30*time.Minute)
	epoch := seriesNow.Add(-720 * time.Hour)

	// fpA's two samples: the older one available, the newer one R3.10's (c) —
	// unavailable for insufficient table privileges, the shape with a message and
	// no plan bytes.
	// The two fpA samples, named by which round they come from rather than by
	// index, because the fixture writes them in chronological order (t0's snapshot
	// first) and the route returns them in reverse — so samplesA below is
	// {newest, oldest} while the two PutSnapshots are called with oldest, newest.
	sampleAOld := dto.PlanSampleView{
		CapturedAt:   t0,
		Method:       dto.MethodExplain,
		Availability: dto.PlanAvailable,
		SQL:          plansSQLa,
		PlanJSON:     json.RawMessage(`[{"Plan":{"Node Type":"Seq Scan","Relation Name":"invoices"}}]`),
		PlanHash:     "aaa1",
	}
	sampleANew := dto.PlanSampleView{
		CapturedAt:   t1,
		Method:       dto.MethodExplain,
		Availability: dto.PlanUnavailableTablePrivileges,
		SQL:          plansSQLa,
		PlanHash:     "aaa1",
		Message:      "permission denied for table invoices",
	}
	samplesA := []dto.PlanSampleView{sampleANew, sampleAOld}
	sampleB := dto.PlanSampleView{
		CapturedAt:   t1,
		Method:       dto.MethodPrepareExecute,
		Availability: dto.PlanAvailable,
		SQL:          plansSQLb,
		PlanJSON:     json.RawMessage(`[{"Plan":{"Node Type":"Index Scan"}}]`),
		PlanHash:     "bbb1",
	}

	srcA := sourceAt("prod", "pg-a", "pg-a-1")
	srcB := sourceAt("staging", "pg-b", "pg-b-1")
	srcC := sourceAt("prod", "pg-a", "pg-a-2")

	// The rows carry the plans, because that is how the collector delivers them
	// and it is the only way a test exercises the plan_json passthrough — see
	// detail_test.go:96 for the same argument. fpC's rows have no Plan at all,
	// which is what leaves a query row with nothing in plan_sample.
	for _, snap := range []Snapshot{
		snapFrom(srcA, t0, epoch, rowCarrying("101", plansSQLa, "appuser", 4, 40, sampleAOld)),
		snapFrom(srcA, t1, epoch, rowCarrying("101", plansSQLa, "appuser", 14, 140, sampleANew)),
		snapFrom(srcB, t1, epoch, rowCarrying("202", plansSQLb, "appuser", 2, 20, sampleB)),
		snapFrom(srcC, t0, epoch, rowFor("303", plansSQLc, "appuser", 1, 10)),
		snapFrom(srcC, t1, epoch, rowFor("303", plansSQLc, "appuser", 5, 50)),
	} {
		if err := s.PutSnapshot(ctx, snap); err != nil {
			t.Fatalf("PutSnapshot for %s/%s at %s: %v",
				snap.Source.Namespace, snap.Source.Pod, snap.CapturedAt, err)
		}
	}

	return plansFixture{
		s:        s,
		fpA:      fpForSource(t, s, "prod", "pg-a", "pg-a-1"),
		fpB:      fpForSource(t, s, "staging", "pg-b", "pg-b-1"),
		fpC:      fpForSource(t, s, "prod", "pg-a", "pg-a-2"),
		samplesA: samplesA,
		sampleB:  sampleB,
	}
}

// sourceAt is testSource's shape with the (namespace, cluster, pod) triple named.
// Role, Address, Source and PGMajor come from testSource unchanged, so the three
// fixture sources differ only in the three columns the route scopes by.
func sourceAt(namespace, cluster, pod string) QuerySource {
	src := testSource()
	src.Namespace, src.Cluster, src.Pod = namespace, cluster, pod
	return src
}

// rowCarrying is rowFor plus an exact plan.
//
// detail_test.go's rowWithPlan cannot be reused here: it hardcodes
// Method=explain, Availability=available and a fixed plan body, so it can only
// build an available sample — and this fixture's whole point includes the sample
// that is *not* available. The expectation and the stored row are built from the
// same value here, so a mismatch is the read's, not the fixture's.
func rowCarrying(queryid, sql, usename string, calls int64, totalMs float64, plan dto.PlanSampleView) StatementRow {
	r := rowFor(queryid, sql, usename, calls, totalMs)
	r.Plan = &plan
	return r
}

// fpForSource reads the fingerprint one (namespace, cluster, pod) source
// registered. Read from the store rather than recomputed, for the reason
// oneFingerprint gives: a test that re-derives it here would be testing the
// normalizer a second time.
func fpForSource(t *testing.T, s *Store, namespace, cluster, pod string) string {
	t.Helper()
	var fp string
	err := s.DB().QueryRow(`
		SELECT fingerprint FROM query_source
		WHERE namespace = ? AND cluster = ? AND pod = ?
		LIMIT 1`, namespace, cluster, pod).Scan(&fp)
	if err != nil {
		t.Fatalf("fingerprint for %s/%s/%s: %v", namespace, cluster, pod, err)
	}
	return fp
}

// TestStoreImplementsQueryPlansSource is the test-side half of the assertion in
// query_plans.go's var block — the half events_test.go:106-111 argues for
// separately, because a signature that drifts fails the test build and the
// source-side assertion is the one staticcheck can see.
func TestStoreImplementsQueryPlansSource(t *testing.T) {
	var _ api.QueryPlansSource = openMem(t, seriesNow)
}

// TestQueryPlans is the spec at api/query_plans.go:126-129 read literally.
//
// Three rows cover the three answers a store can give — samples, empty, not-found —
// and two more cover the half of the sentence that is easy to get wrong: a
// fingerprint that exists *somewhere* must not answer for a triple it was never
// seen in. That is the failure a check against the query table alone produces,
// because query's PK is the fingerprint by itself with no namespace or cluster to
// compare, and it is why the existence check goes through query_source.
func TestQueryPlans(t *testing.T) {
	f := newPlansFixture(t)
	ctx := context.Background()

	const neverSeen = "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"

	tests := []struct {
		name        string
		namespace   string
		cluster     string
		fingerprint string
		want        []dto.PlanSampleView
		wantErr     bool
	}{
		{
			name:      "two samples",
			namespace: "prod", cluster: "pg-a", fingerprint: f.fpA,
			want: f.samplesA,
		},
		{
			name:      "one sample, second namespace",
			namespace: "staging", cluster: "pg-b", fingerprint: f.fpB,
			want: []dto.PlanSampleView{f.sampleB},
		},
		{
			name:      "row exists with zero samples: 200 and an empty list",
			namespace: "prod", cluster: "pg-a", fingerprint: f.fpC,
			want: []dto.PlanSampleView{},
		},
		{
			name:      "fingerprint exists, wrong cluster: not found",
			namespace: "prod", cluster: "pg-b", fingerprint: f.fpA,
			wantErr: true,
		},
		{
			name:      "fingerprint exists, wrong namespace: not found",
			namespace: "staging", cluster: "pg-a", fingerprint: f.fpB,
			wantErr: true,
		},
		{
			name:      "fingerprint the store has never seen: not found",
			namespace: "prod", cluster: "pg-a", fingerprint: neverSeen,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := f.s.QueryPlans(ctx, tt.namespace, tt.cluster, tt.fingerprint)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("QueryPlans(%s/%s/%s) = %d samples, want an error",
						tt.namespace, tt.cluster, tt.fingerprint[:12], len(got))
				}
				// Both hops of the chain. The handler matches the api one, so a
				// store that wraps the wrong sentinel answers 503 to a 404
				// question — the failure A3's S35 split exists to prevent.
				if !errors.Is(err, ErrQueryPlansNotFound) {
					t.Errorf("err = %v, want it to wrap ErrQueryPlansNotFound", err)
				}
				if !errors.Is(err, api.ErrQueryPlansNotFound) {
					t.Errorf("err = %v, want it to wrap api.ErrQueryPlansNotFound", err)
				}
				if got != nil {
					t.Errorf("got %v alongside an error, want nil", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("QueryPlans(%s/%s/%s): %v", tt.namespace, tt.cluster, tt.fingerprint[:12], err)
			}
			if got == nil {
				t.Fatal("QueryPlans returned a nil slice with a nil error")
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %d samples, want %d", len(got), len(tt.want))
			}
			for i := range got {
				if got[i].CapturedAt != tt.want[i].CapturedAt ||
					got[i].Method != tt.want[i].Method ||
					got[i].Availability != tt.want[i].Availability ||
					got[i].SQL != tt.want[i].SQL ||
					got[i].PlanHash != tt.want[i].PlanHash ||
					got[i].Message != tt.want[i].Message ||
					string(got[i].PlanJSON) != string(tt.want[i].PlanJSON) {
					t.Errorf("sample %d = %+v, want %+v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

// TestQueryPlansNewestFirst pins the ORDER BY on its own.
//
// The table compares whole slices, so a dropped ORDER BY shows up there as a field
// mismatch on sample 0 — true, but pointing at the wrong thing. This names the
// column: the fixture's t1 sample must sort before its t0 one.
func TestQueryPlansNewestFirst(t *testing.T) {
	f := newPlansFixture(t)
	got, err := f.s.QueryPlans(context.Background(), "prod", "pg-a", f.fpA)
	if err != nil {
		t.Fatalf("QueryPlans: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d samples, want 2", len(got))
	}
	if !got[0].CapturedAt.After(got[1].CapturedAt) {
		t.Errorf("samples are not newest-first: %s then %s", got[0].CapturedAt, got[1].CapturedAt)
	}
}

// TestQueryPlansUnavailableSample covers R3.10's (c) on the wire.
//
// The unavailable sample has a message and no plan bytes. The DTO's rule is that
// `plan` is omitted when there is no plan, and the only way to honour it from a
// NULL TEXT column is a nil []byte so json.RawMessage's omitempty fires. Marshalling
// the sample is the only assertion that checks the rule rather than the field: a
// non-nil empty RawMessage marshals to `"plan":null`, which the DTO forbids and
// which a field-by-field compare cannot see.
func TestQueryPlansUnavailableSample(t *testing.T) {
	f := newPlansFixture(t)
	got, err := f.s.QueryPlans(context.Background(), "prod", "pg-a", f.fpA)
	if err != nil {
		t.Fatalf("QueryPlans: %v", err)
	}
	var unavailable *dto.PlanSampleView
	for i := range got {
		if got[i].Availability == dto.PlanUnavailableTablePrivileges {
			unavailable = &got[i]
		}
	}
	if unavailable == nil {
		t.Fatal("no unavailable sample in the fixture")
	}
	if len(unavailable.PlanJSON) != 0 {
		t.Errorf("unavailable sample carries plan bytes %s, want none", unavailable.PlanJSON)
	}
	b, err := json.Marshal(unavailable)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if want := `"message":"permission denied for table invoices"`; !contains(string(b), want) {
		t.Errorf("marshalled sample %s lacks %s", b, want)
	}
	if contains(string(b), `"plan":`) {
		t.Errorf("marshalled sample %s has a `plan` key, want it omitted", b)
	}
}

// TestQueryPlansNilReceiver is the 2b63f1e typed-nil contract api/server.go:202
// states. The answer is the not-found error rather than the empty slice, which is
// what emptyQueryPlansSource at api/query_plans.go:133 answers and therefore what
// a caller that previously had no store keeps getting.
func TestQueryPlansNilReceiver(t *testing.T) {
	var s *Store
	got, err := s.QueryPlans(context.Background(), "prod", "pg",
		"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	if err == nil {
		t.Fatalf("QueryPlans on a nil store returned %v, want an error", got)
	}
	if !errors.Is(err, api.ErrQueryPlansNotFound) {
		t.Errorf("err = %v, want it to wrap api.ErrQueryPlansNotFound", err)
	}
	if got != nil {
		t.Errorf("got %v alongside an error, want nil", got)
	}
}
