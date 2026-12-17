// Tests for internal/api/system_source.go — R5.3's three-tier metrics source,
// phase-7.md's task 6.
//
// The handler tests (system_test.go, system_metric_test.go) test the routes against stub
// sources, which is the right division: a stub proves the handler honours its own contract,
// and only a real source can prove the sourcing rule is the one the requirement states.
// R5.3's rule has three branches and each one is a separate claim, so each gets its own
// test rather than one test that exercises whichever branch the config happens to select:
//
//   - S7 when Prometheus is configured      → TestSourcedSystemPrometheus*
//   - metrics.k8s.io when only that exists  → TestSourcedSystemMetricsAPI*
//   - degraded-with-a-note when neither     → TestSourcedSystemDegraded*
//
// plus the table itself (TestSystemOSQueriesMatchFixture), which is the R16.8 check that
// stops the fixture and the source from being two copies of the four strings.
//
// A3's S237 rewrote the assertions in this file that compared a value to the constant that
// produced it. An expectation now comes from somewhere other than the line under test — a
// literal group list (assertGroups), the published fixture (rowsByGroup over
// loadSystemFixture), the query string the fake server actually received, or a whole
// expected struct compared with reflect.DeepEqual — so a wrong value fails where a
// restatement cannot. The two dead assertions became tests of their own (the upstream that
// answers 500, and the fake's `miss` path), and the tests that fed one shape now feed the
// other one too: the instant-form series, the memory series, the zero timestamp, the
// cluster-scoped URL, the non-200 status and the unparseable body.

package api

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/syst-m/pgsql-insights/internal/api/dto"
)

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// osQueryTable returns the configured table keyed by family, so a test that needs "the
// cpu row" does not index by position (which makes every assertion depend on the table's
// order) and does not retype the PromQL string (which would be a fourth copy of it).
func osQueryTable(t *testing.T) map[string]SystemOSQuery {
	t.Helper()
	out := make(map[string]SystemOSQuery, len(SystemOSQueries))
	for _, q := range SystemOSQueries {
		if _, dup := out[q.Family]; dup {
			t.Fatalf("SystemOSQueries lists %s twice", q.Family)
		}
		out[q.Family] = q
	}
	return out
}

// wantAllFamilies is the sorted family list every tier owes R5.3: the four OS families,
// reading or not. It is written as a literal because the checks it replaces —
// `len(rows) != len(SystemOSQueries)` at three sites — compared a value to the length of
// the very list the source builds its answer by iterating, which is a restatement of the
// code and not an assertion (A3's S237).
var wantAllFamilies = []string{"cpu", "disk", "memory", "network"}

// groupsOf returns the sorted family names an answer publishes, and assertGroups compares
// them to a literal list. A count hides two different failures — a missing family and a
// duplicated one both leave the total alone — so the names are what gets compared.
func groupsOf(rows []dto.SystemGroupView) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Group)
	}
	sort.Strings(out)
	return out
}

func assertGroups(t *testing.T, rows []dto.SystemGroupView, want ...string) {
	t.Helper()
	got := strings.Join(groupsOf(rows), ",")
	if wantS := strings.Join(want, ","); got != wantS {
		t.Errorf("groups = [%s], want [%s]", got, wantS)
	}
}

// f64 returns a pointer to v. The DTO's Value is a *float64 (dto/system.go:173) so every
// expectation that wants a number needs one, and writing it inline in a literal is the
// shortest way to say "this family has a reading" without a per-test temporary.
func f64(v float64) *float64 { return &v }

// promResponse builds the body a Prometheus answers /api/v1/query with, from a
// resultType and a pre-marshalled result.
func promResponse(t *testing.T, resultType, result string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"status": "success",
		"data": map[string]any{
			"resultType": resultType,
			"result":     json.RawMessage(result),
		},
	})
	if err != nil {
		t.Fatalf("marshal prometheus body: %v", err)
	}
	return string(b)
}

// fakePrometheus is a stand-in S7. It answers each query string from a table so a test can
// give four families four different answers in one server, and it records every query it
// was asked so a test can assert the source asked the table's query and not a paraphrase.
// `miss` is the body for a query the table does not carry; a test that leaves it empty
// turns an un-canned query into a 500, which is what makes the field load-bearing rather
// than decorative (A3's S237: it was set by no fixture in the file that declared it).
type fakePrometheus struct {
	answers map[string]string // query -> response body
	miss    string            // body for a query not in answers ("{}" result)

	queries []string
}

func (f *fakePrometheus) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("query")
	f.queries = append(f.queries, query)
	body, ok := f.answers[query]
	if !ok {
		if f.miss == "" {
			http.Error(w, "fakePrometheus: no canned answer for "+query, http.StatusInternalServerError)
			return
		}
		body = f.miss
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(body))
}

// newFakePrometheus starts the server and returns its URL, closing it with the test.
func newFakePrometheus(t *testing.T, f *fakePrometheus) string {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return srv.URL
}

// vectorOf builds a vector result from (labels, value) pairs — the shape a `sum(...)`
// instant query returns.
func vectorOf(labels map[string]string, value string) string {
	b, _ := json.Marshal([]map[string]any{{
		"metric": labels,
		"value":  []any{1765000000.0, value},
	}})
	return string(b)
}

// emptyVector is the answer for a family the Prometheus has no series for.
const emptyVector = "[]"

// podMetricsBody builds a metrics.k8s.io PodMetricsList body from pod specs, so a tier-2
// test can describe a cluster in one literal instead of hand-writing the JSON each time.
type podSpec struct {
	name      string
	namespace string
	cpu       string
	memory    string
}

// podBodyTS is the timestamp every podMetricsBody item carries, written out so a test can
// name it in an expectation instead of trusting the fixture's string.
var podBodyTS = time.Date(2026, 11, 20, 9, 12, 0, 0, time.UTC)

func podMetricsBody(t *testing.T, pods ...podSpec) string {
	t.Helper()
	items := make([]map[string]any, 0, len(pods))
	for _, p := range pods {
		items = append(items, map[string]any{
			"metadata":  map[string]any{"name": p.name, "namespace": p.namespace},
			"timestamp": "2026-11-20T09:12:00Z",
			"containers": []map[string]any{{
				"name":  "postgres",
				"usage": map[string]any{"cpu": p.cpu, "memory": p.memory},
			}},
		})
	}
	b, err := json.Marshal(map[string]any{
		"kind":       "PodMetricsList",
		"apiVersion": "metrics.k8s.io/v1beta1",
		"items":      items,
	})
	if err != nil {
		t.Fatalf("marshal PodMetricsList: %v", err)
	}
	return string(b)
}

// newMetricsAPIServer starts a metrics.k8s.io stand-in that answers every path with the
// given status and body, and returns the paths it was asked for. The recorded paths are the
// point: the old fixture answered every path with one body and threw the request away, so
// the namespaced and cluster-scoped URL forms produced the same answer and neither was
// checked, and a non-200 status was a shape no test could ask for (A3's S237).
func newMetricsAPIServer(t *testing.T, status int, body string) (string, *[]string) {
	t.Helper()
	paths := &[]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*paths = append(*paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, paths
}

// newFakeMetricsAPI starts a server that answers every path with body and 200.
func newFakeMetricsAPI(t *testing.T, body string) string {
	t.Helper()
	url, _ := newMetricsAPIServer(t, http.StatusOK, body)
	return url
}

// newClosedServer starts an httptest server, closes it, and returns the URL it had plus a
// count of the requests that reached its handler. The URL is dead, which is the state under
// test; the count is what turns the old test's dead handler body into an assertion — that
// handler answered "upstream exploded" from a server closed before the request, so its body
// could never run (A3's S237).
func newClosedServer(t *testing.T, body string) (string, *int) {
	t.Helper()
	hits := new(int)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*hits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	srv.Close()
	return srv.URL, hits
}

// rowsByGroup indexes a System answer by family so each assertion names the family it is
// about. The handler sorts its rows (system.go:103's default is `group` ascending) but a
// source owes no order, so indexing is the only way to assert a specific family's value
// without coupling the test to a sort the source does not own.
func rowsByGroup(rows []dto.SystemGroupView) map[string]dto.SystemGroupView {
	out := make(map[string]dto.SystemGroupView, len(rows))
	for _, r := range rows {
		out[r.Group] = r
	}
	return out
}

// metricURL builds the per-family route for one family out of SystemMetricPath, so a test
// never retypes the prefix (R16.8). Requesting the constant verbatim is not the same
// thing: Go's ServeMux matches `{metric}` as a pattern, so the literal string
// "/api/v1/insights/system/{metric}" also routes to the handler, which then reads the
// placeholder as the family name and answers 404 — a passing-looking request that tested
// nothing but the 404 branch.
func metricURL(family string) string {
	return strings.Replace(SystemMetricPath, "{metric}", family, 1)
}

// ---------------------------------------------------------------------------
// the table (R16.8)
// ---------------------------------------------------------------------------

// TestSystemOSQueriesMatchFixture is the one-copy check. The four OS PromQL strings used to
// exist in two places — testdata/api/system.json and, as prose examples,
// openapi_annotations.go — and a source needs them in Go. This test is what stops the Go
// table from becoming a third copy that is allowed to drift: every family the fixture
// publishes for the four OS families must carry byte-identical PromQL here.
//
// It compares only the four, not all fourteen: the other ten are R5.2's, whose queries are
// promql_catalogue.go's (see the source header's "Which half of the fourteen rows this
// is"), and their fixture-vs-code equality is already pinned by the catalogue's own tests.
func TestSystemOSQueriesMatchFixture(t *testing.T) {
	table := osQueryTable(t)
	fixture := rowsByGroup(loadSystemFixture(t))

	for _, family := range []string{"cpu", "memory", "disk", "network"} {
		q, ok := table[family]
		if !ok {
			t.Errorf("SystemOSQueries has no %s row, but R5.3 names it and the fixture publishes it", family)
			continue
		}
		row, ok := fixture[family]
		if !ok {
			t.Errorf("testdata/api/system.json has no %s row", family)
			continue
		}
		if q.Aggregate != row.PromQL {
			t.Errorf("%s: table Aggregate\n  %s\nfixture promql\n  %s\n(R16.8: the source's table and the published fixture must be one string)",
				family, q.Aggregate, row.PromQL)
		}
	}
}

// TestSystemOSQueryFamiliesAreValid keeps the table inside the DTO's vocabulary. Every
// family name here must be one dto.IsMetricFamily accepts, because the route's 404 check
// (system_metric.go:190) is that function — a family in this table that the DTO does not
// know would be answerable by the source and unreachable through the route.
func TestSystemOSQueryFamiliesAreValid(t *testing.T) {
	for _, q := range SystemOSQueries {
		if !dto.IsMetricFamily(q.Family) {
			t.Errorf("SystemOSQueries family %q is not in dto.MetricFamilies — the route would 404 it", q.Family)
		}
		if strings.TrimSpace(q.PerInstance) == "" {
			t.Errorf("family %q has an empty PerInstance query (R5.7 needs the grouped form to compare instances)", q.Family)
		}
	}
}

// ---------------------------------------------------------------------------
// tier selection (R5.3's precedence)
// ---------------------------------------------------------------------------

// TestSourcedSystemTierSelection is R5.3's precedence table. A3's S238 renamed the fifth case:
// it was "blank strings are not configured" while asserting TierPrometheus for a
// whitespace-only PrometheusURL, which is the opposite of what the row proves — a
// non-empty string counts as configured, spaces included.
func TestSourcedSystemTierSelection(t *testing.T) {
	tests := []struct {
		name string
		cfg  SystemSourceConfig
		want string
	}{
		{
			name: "prometheus only",
			cfg:  SystemSourceConfig{PrometheusURL: "http://prom:9090"},
			want: TierPrometheus,
		},
		{
			// The precedence case. R5.3's wording puts S7 first ("from S7 when Prometheus
			// is configured, from metrics.k8s.io when only that exists"), and "when only
			// that exists" is the whole rule: metrics.k8s.io is the fallback, never the
			// choice when Prometheus is there to answer all four families.
			name: "both configured -> prometheus wins",
			cfg: SystemSourceConfig{
				PrometheusURL: "http://prom:9090",
				MetricsAPIURL: "https://api/apis/metrics.k8s.io/v1beta1",
			},
			want: TierPrometheus,
		},
		{
			name: "metrics api only",
			cfg:  SystemSourceConfig{MetricsAPIURL: "https://api/apis/metrics.k8s.io/v1beta1"},
			want: TierMetricsAPI,
		},
		{
			name: "neither",
			cfg:  SystemSourceConfig{},
			want: TierDegraded,
		},
		{
			// A whitespace-only URL is not empty, so NewSourcedSystem treats it as
			// configured and the tier is Prometheus — the rule the case used to name
			// backwards (A3's S238), and the one the switch cannot get wrong by accident.
			name: "whitespace-only urls are configured",
			cfg:  SystemSourceConfig{PrometheusURL: " ", MetricsAPIURL: " "},
			want: TierPrometheus,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NewSourcedSystem(tt.cfg).Tier(); got != tt.want {
				t.Errorf("Tier() = %s, want %s", got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// tier 3: degraded
// ---------------------------------------------------------------------------

// TestSourcedSystemDegradedAnswersAllFamiliesWithNulls is R5.3's
// "degraded-with-a-note when neither does. Never render a blank chart without saying why."
//
// The four rows are all present and every Value is nil. That shape is the note:
// dto/system.go:173 makes Value a *float64 precisely so "no reading" is `null` on the wire
// and not a measured zero, so a caller rendering the family list sees four families and
// four nulls — the chart saying why it is blank instead of being blank.
func TestSourcedSystemDegradedAnswersAllFamiliesWithNulls(t *testing.T) {
	src := NewSourcedSystem(SystemSourceConfig{})
	rows, err := src.System(context.Background(), ListQuery{})
	if err != nil {
		t.Fatalf("System(): %v", err)
	}
	assertGroups(t, rows, wantAllFamilies...)
	byGroup := rowsByGroup(rows)
	fixture := rowsByGroup(loadSystemFixture(t))

	for _, family := range []string{"cpu", "memory", "disk", "network"} {
		row, ok := byGroup[family]
		if !ok {
			t.Errorf("no row for family %s", family)
			continue
		}
		if row.Value != nil {
			t.Errorf("%s: Value = %v, want nil with no metrics source (a zero would claim a reading)",
				family, *row.Value)
		}
		// The expectation is the published fixture's string, not the table entry the row
		// was built from: comparing a field to the value the production line copied it
		// from cannot fail (A3's S237). TestSystemOSQueriesMatchFixture is what ties the table
		// to the fixture, so this test checks the row and that one checks the table.
		if fx, ok := fixture[family]; ok && row.PromQL != fx.PromQL {
			t.Errorf("%s: PromQL = %q, want the fixture's published query %q", family, row.PromQL, fx.PromQL)
		}
	}
}

// TestSourcedSystemDegradedServesBothRoutes wires the tier-3 source into a real Server and
// hits both of R8.2's routes, which is the only way to prove the new source is reachable
// through the handlers rather than only through its own methods.
func TestSourcedSystemDegradedServesBothRoutes(t *testing.T) {
	src := NewSourcedSystem(SystemSourceConfig{})
	s := New(Config{Listen: "127.0.0.1:0", System: src, SystemMetric: src})
	s.readiness.SetListening(true)

	env := getSystem(t, s, SystemPath)
	assertGroups(t, env.Data, wantAllFamilies...)

	rec := do(t, s, http.MethodGet, metricURL("cpu")+"?namespace=ns&cluster=c&range=1h")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200\nbody: %s", metricURL("cpu"), rec.Code, rec.Body.String())
	}
	var mEnv SystemMetricEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &mEnv); err != nil {
		t.Fatalf("decode %s body: %v\nbody: %s", metricURL("cpu"), err, rec.Body.String())
	}
	// Tier 3 has no series to offer, and the envelope says so honestly: total 0, not a
	// number the builder invented. This is the same answer emptySystemMetricSource gives,
	// which is the point — the degraded tier and the no-source default agree.
	if len(mEnv.Data) != 0 || mEnv.Meta.Total != 0 {
		t.Errorf("degraded tier: data %d rows / total %d, want 0/0 (no series, no invented count)",
			len(mEnv.Data), mEnv.Meta.Total)
	}
}

// ---------------------------------------------------------------------------
// tier 1: Prometheus (S7)
// ---------------------------------------------------------------------------

// TestSourcedSystemPrometheusAnswersTableQueries runs the aggregate route against a fake
// S7 and asserts two things at once: the values it returns, and the queries it asked. The
// second is the one that catches a source that reads its table correctly but asks something
// else — a paraphrased query is invisible in the response and visible only in the request.
func TestSourcedSystemPrometheusAnswersTableQueries(t *testing.T) {
	table := osQueryTable(t)
	answers := map[string]string{}
	for _, family := range []string{"cpu", "memory", "disk"} {
		answers[table[family].Aggregate] = promResponse(t, "vector",
			vectorOf(map[string]string{"namespace": "cnpg", "cluster": "db"}, "42.5"))
	}
	// network is the fixture's null family: a valid query, an empty vector back.
	answers[table["network"].Aggregate] = promResponse(t, "vector", emptyVector)

	fake := &fakePrometheus{answers: answers}
	url := newFakePrometheus(t, fake)
	src := NewSourcedSystem(SystemSourceConfig{PrometheusURL: url})

	rows, err := src.System(context.Background(), ListQuery{})
	if err != nil {
		t.Fatalf("System(): %v", err)
	}
	assertGroups(t, rows, wantAllFamilies...)
	byGroup := rowsByGroup(rows)

	for _, family := range []string{"cpu", "memory", "disk"} {
		row := byGroup[family]
		if row.Value == nil {
			t.Errorf("%s: Value = nil, want 42.5", family)
			continue
		}
		if *row.Value != 42.5 {
			t.Errorf("%s: Value = %v, want 42.5", family, *row.Value)
		}
		// The published query is the one that was asked. The value above came from this
		// string, so the pair is the claim (A3's S239's rule on the tier that has a query to
		// publish): a row that answers 42.5 and links elsewhere is a panel whose number
		// and deep link disagree.
		if row.PromQL != table[family].Aggregate {
			t.Errorf("%s: PromQL = %q, want the query the value came from", family, row.PromQL)
		}
	}
	// The empty-vector case: a family the Prometheus has no series for answers null, not
	// 0. This is the distinction dto/system.go:173's pointer exists to keep.
	if byGroup["network"].Value != nil {
		t.Errorf("network: Value = %v, want nil for an empty vector (an empty result is not a zero)",
			*byGroup["network"].Value)
	}

	// Every family's query was asked, exactly as the table spells it.
	asked := strings.Join(fake.queries, "\n")
	for _, q := range SystemOSQueries {
		if !strings.Contains(asked, q.Aggregate) {
			t.Errorf("source never queried %s with the table's string %q\nasked:\n%s",
				q.Family, q.Aggregate, asked)
		}
	}
}

// TestSourcedSystemPrometheusSumsMultiSeriesVector covers the grouped shape: an aggregate
// query with a `by` clause returns more than one series, and summing them is what produces
// the family's number. Taking the first series would publish one group's value and label it
// the family's.
func TestSourcedSystemPrometheusSumsMultiSeriesVector(t *testing.T) {
	// The OS table's four are all ungrouped, so this test exercises the summing rule
	// through a configured table that is grouped — the shape the DB half's `backends`
	// family uses (A3's S240: that family is not in the OS table and never reaches
	// instantValue, so the grouped path is covered here, on a table this test writes).
	grouped := SystemSourceConfig{
		Queries: []SystemOSQuery{{
			Family:      "cpu",
			Aggregate:   `sum by (mode) (rate(node_cpu_seconds_total[5m]))`,
			PerInstance: `sum by (namespace, cluster, pod, instance_role) (rate(node_cpu_seconds_total[5m]))`,
		}},
	}
	result := `[{"metric":{"mode":"user"},"value":[1765000000.0,"1.5"]},` +
		`{"metric":{"mode":"system"},"value":[1765000000.0,"0.5"]}]`
	fake := &fakePrometheus{answers: map[string]string{
		grouped.Queries[0].Aggregate: promResponse(t, "vector", result),
	}}
	grouped.PrometheusURL = newFakePrometheus(t, fake)

	rows, err := NewSourcedSystem(grouped).System(context.Background(), ListQuery{})
	if err != nil {
		t.Fatalf("System(): %v", err)
	}
	// The expectation is the family name and the query the server recorded, not the length
	// of the table the test built two lines up (A3's S237's `c2fba69:internal/api/system_source_test.go:434`).
	assertGroups(t, rows, "cpu")
	if len(fake.queries) != 1 || fake.queries[0] != grouped.Queries[0].Aggregate {
		t.Errorf("source asked %v, want exactly [%s]", fake.queries, grouped.Queries[0].Aggregate)
	}
	if rows[0].Value == nil || *rows[0].Value != 2.0 {
		t.Errorf("Value = %s, want 2.0 (1.5 + 0.5 summed across the two series)",
			deref(rows[0].Value))
	}
}

// TestSourcedSystemPrometheusUnreachableIsAnError is the 503 path's first half: the
// upstream cannot be reached at all. A dead Prometheus must surface as an error so the
// handler answers 503 Unavailable (system.go's rule), not as four null rows — which would
// report "no readings" for a dependency that is down and silently turn a dependency failure
// into a healthy-looking page.
//
// The old version of this test closed the server but left a handler answering 500 in it, so
// the handler body could never run and the test asserted connection-refused while reading
// like it asserted an upstream error (A3's S237's dead-code half). The handler now counts
// requests, which is the thing this state actually proves.
func TestSourcedSystemPrometheusUnreachableIsAnError(t *testing.T) {
	url, hits := newClosedServer(t, promResponse(t, "vector", emptyVector))

	src := NewSourcedSystem(SystemSourceConfig{
		PrometheusURL: url,
		HTTPClient:    &http.Client{Timeout: 2 * time.Second},
	})
	if _, err := src.System(context.Background(), ListQuery{}); err == nil {
		t.Fatal("System() with an unreachable Prometheus returned no error; the route would answer 200 with nulls")
	}
	if *hits != 0 {
		t.Errorf("%d requests reached the closed server's handler, want 0 (the URL is dead)", *hits)
	}
}

// TestSourcedSystemPrometheusAnswers500IsAnError is the 503 path's other half, which the
// file used to assert only through a closed server: the upstream is reachable and answers
// 500. promql.go:621 decodes the body before it checks the status (promql.go:625), so a
// plain http.Error body fails the decode first and the status branch never runs — this
// server writes a valid JSON envelope with a 500 status so the assertion is about the
// status and not about the body's shape.
func TestSourcedSystemPrometheusAnswers500IsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"status":"error","errorType":"execution","error":"server busy"}`))
	}))
	t.Cleanup(srv.Close)

	src := NewSourcedSystem(SystemSourceConfig{PrometheusURL: srv.URL, HTTPClient: srv.Client()})
	_, err := src.System(context.Background(), ListQuery{})
	if err == nil {
		t.Fatal("System() against a Prometheus that answers 500 returned no error")
	}
	// The mapping under test is promql.go:634's: an upstream 500 becomes 503
	// Unavailable, not a 500 of its own. The message is the upstream's own string —
	// promql.go:666's upstreamMessage prefers the envelope's `error` over the status
	// line — so "server busy" appearing at all is the proof the 500 body was decoded and
	// surfaced rather than rejected as unparseable, which is the branch this test exists
	// to reach (promql.go:621 decodes before promql.go:625 checks the status).
	if !strings.Contains(err.Error(), "503 Unavailable") {
		t.Errorf("error = %q, want a 503 Unavailable (promql.go:634 maps an upstream 500 to a dependency failure)", err)
	}
	if !strings.Contains(err.Error(), "server busy") {
		t.Errorf("error = %q, want it to echo the upstream's own message", err)
	}
}

// TestSourcedSystemPrometheusUnansweredQueryIsAnError gives the fake's `miss` field the
// test it never had (A3's S237: declared at `c2fba69:internal/api/system_source_test.go:74`, read at `c2fba69:internal/api/system_source_test.go:84` and `c2fba69:internal/api/system_source_test.go:88`, set by none of the
// literals that built a fake). `answers` is empty, so every one of the four queries takes
// the miss branch, and the source has to turn that one canned answer into four null rows —
// which is also the check that the fake is consulted by query string rather than by order.
func TestSourcedSystemPrometheusUnansweredQueryIsAnError(t *testing.T) {
	fake := &fakePrometheus{answers: map[string]string{}, miss: promResponse(t, "vector", emptyVector)}
	src := NewSourcedSystem(SystemSourceConfig{PrometheusURL: newFakePrometheus(t, fake)})

	rows, err := src.System(context.Background(), ListQuery{})
	if err != nil {
		t.Fatalf("System(): %v", err)
	}
	assertGroups(t, rows, wantAllFamilies...)
	for _, r := range rows {
		if r.Value != nil {
			t.Errorf("%s: Value = %v, want nil — the miss answer is an empty vector", r.Group, deref(r.Value))
		}
	}
	if len(fake.queries) != len(wantAllFamilies) {
		t.Errorf("fake was asked %d queries (%v), want one per family", len(fake.queries), fake.queries)
	}
}

// TestSourcedSystemMetricPerInstanceLabels is R5.7's half: the `{metric}` route's series
// must carry the R9.3 label set, because a series with no `pod` cannot be one of the five
// instances R5.7 lets a user compare. The labels come off the Prometheus series and the
// samples into Points, which is the split dto/system_series.go:17-37 argues for.
func TestSourcedSystemMetricPerInstanceLabels(t *testing.T) {
	table := osQueryTable(t)
	asked := table["cpu"].PerInstance
	q := SystemMetricQuery{
		Metric:    "cpu",
		Namespace: "cnpg",
		Cluster:   "ha-cluster",
		Range:     Range1Hour,
		Start:     time.Unix(1765000000, 0).UTC().Add(-time.Hour),
		End:       time.Unix(1765000000, 0).UTC(),
	}
	// Two instances of the cluster, one matrix series each — R5.7's comparison, in the
	// shape a range query returns.
	result := `[{"metric":{"namespace":"cnpg","cluster":"ha-cluster","pod":"ha-cluster-1","instance_role":"replica"},` +
		`"values":[[1764996400.0,"0.11"],[1764996460.0,"0.13"]]},` +
		`{"metric":{"namespace":"cnpg","cluster":"ha-cluster","pod":"ha-cluster-2","instance_role":"primary"},` +
		`"values":[[1764996400.0,"1.91"],[1764996460.0,"1.88"]]},` +
		// A third series from a different cluster: the request scoped to ha-cluster, so
		// this one must be filtered out rather than published with the wrong scope.
		`{"metric":{"namespace":"cnpg","cluster":"other","pod":"other-1","instance_role":"primary"},` +
		`"values":[[1764996400.0,"0.5"]]}]`
	fake := &fakePrometheus{answers: map[string]string{asked: promResponse(t, "matrix", result)}}
	src := NewSourcedSystem(SystemSourceConfig{PrometheusURL: newFakePrometheus(t, fake)})

	series, err := src.SystemMetric(context.Background(), q)
	if err != nil {
		t.Fatalf("SystemMetric(): %v", err)
	}
	// The whole expected pair, written out from the fixture's numbers: labels, family,
	// query and every sample. The old test checked each field against the value the
	// production line copied it from (A3's S237's `c2fba69:internal/api/system_source_test.go:500` and `c2fba69:internal/api/system_source_test.go:503`) or against a property of how
	// it was built — `c2fba69:internal/api/system_source_test.go:517` checked a timestamp's *location* was UTC, which
	// system_source.go:430's `.UTC()` guarantees, and never read the value. A DeepEqual
	// against an expectation fails on any wrong field, including the two numbers.
	want := []dto.SystemMetricSeries{
		{
			Metric: "cpu", PromQL: asked, Namespace: "cnpg", Cluster: "ha-cluster",
			Pod: "ha-cluster-1", InstanceRole: "replica",
			Points: []dto.SystemSeriesPoint{
				{Timestamp: time.Unix(1764996400, 0).UTC(), Value: 0.11},
				{Timestamp: time.Unix(1764996460, 0).UTC(), Value: 0.13},
			},
		},
		{
			Metric: "cpu", PromQL: asked, Namespace: "cnpg", Cluster: "ha-cluster",
			Pod: "ha-cluster-2", InstanceRole: "primary",
			Points: []dto.SystemSeriesPoint{
				{Timestamp: time.Unix(1764996400, 0).UTC(), Value: 1.91},
				{Timestamp: time.Unix(1764996460, 0).UTC(), Value: 1.88},
			},
		},
	}
	if len(series) != len(want) {
		t.Fatalf("got %d series, want %d (the third belongs to cluster \"other\", outside the request's scope)",
			len(series), len(want))
	}
	for i := range want {
		if !reflect.DeepEqual(series[i], want[i]) {
			t.Errorf("series %d:\n got %+v\nwant %+v", i, series[i], want[i])
		}
	}
	// The published query is the query that was actually asked — the fake's record, not the
	// table field the response was assembled from.
	if len(fake.queries) != 1 || fake.queries[0] != asked {
		t.Errorf("source asked %v, want exactly [%s]", fake.queries, asked)
	}
}

// TestSourcedSystemMetricInstantSeriesIsOnePoint covers the branch the matrix fixture never
// reached (A3's S237's `system_source.go:412`): a proxy of an *instant* query answers with
// `value`, not `values`, and the source has to publish the one-point series that form
// carries. The same source answers both shapes, so both shapes need a fixture.
func TestSourcedSystemMetricInstantSeriesIsOnePoint(t *testing.T) {
	table := osQueryTable(t)
	cfg := SystemSourceConfig{Queries: []SystemOSQuery{{
		Family:      "cpu",
		Aggregate:   table["cpu"].Aggregate,
		PerInstance: `sum by (namespace, cluster, pod, instance_role) (rate(node_cpu_seconds_total[5m]))`,
	}}}
	asked := cfg.Queries[0].PerInstance
	fake := &fakePrometheus{answers: map[string]string{
		asked: promResponse(t, "vector",
			`[{"metric":{"namespace":"cnpg","cluster":"ha","pod":"ha-1","instance_role":"primary"},"value":[1764996400.0,"0.25"]}]`),
	}}
	cfg.PrometheusURL = newFakePrometheus(t, fake)

	series, err := NewSourcedSystem(cfg).SystemMetric(context.Background(), SystemMetricQuery{
		Metric: "cpu", Namespace: "cnpg", Cluster: "ha", Range: Range1Hour,
		Start: time.Unix(1764996400, 0).UTC().Add(-time.Hour), End: time.Unix(1764996400, 0).UTC(),
	})
	if err != nil {
		t.Fatalf("SystemMetric(): %v", err)
	}
	want := dto.SystemMetricSeries{
		Metric: "cpu", PromQL: asked, Namespace: "cnpg", Cluster: "ha",
		Pod: "ha-1", InstanceRole: "primary",
		Points: []dto.SystemSeriesPoint{{Timestamp: time.Unix(1764996400, 0).UTC(), Value: 0.25}},
	}
	if len(series) != 1 {
		t.Fatalf("got %d series, want 1\n got: %+v", len(series), series)
	}
	if !reflect.DeepEqual(series[0], want) {
		t.Errorf("instant-form series:\n got %+v\nwant %+v", series[0], want)
	}
}

// TestSourcedSystemMetricUnknownFamilyIsEmpty guards the table-miss path. The handler
// validates the family before it calls (system_metric.go:190), so a direct caller asking
// for a family outside the table gets an empty answer rather than a panic — the interface's
// contract is to answer, and a missing table row is not a reason to crash a request.
//
// A3's S238 renamed this from ...IsNotEmpty: the body asserts emptiness (`len(series) != 0`
// fails a non-empty answer), so the old name promised the reverse of what it proves. The
// body is the truth and the name moved.
func TestSourcedSystemMetricUnknownFamilyIsEmpty(t *testing.T) {
	src := NewSourcedSystem(SystemSourceConfig{})
	series, err := src.SystemMetric(context.Background(), SystemMetricQuery{
		Metric: "backends", Namespace: "ns", Cluster: "c",
	})
	if err != nil {
		t.Fatalf("SystemMetric(): %v", err)
	}
	if len(series) != 0 {
		t.Errorf("got %d series for a family this source does not own, want 0", len(series))
	}
}

// ---------------------------------------------------------------------------
// tier 2: metrics.k8s.io
// ---------------------------------------------------------------------------

// TestSourcedSystemMetricsAPIAnswersCPUAndMemoryOnly is the tier-2 shape claim: two of the
// four families have values and two are null, because the metrics-server API has no disk
// or network surface. The two nulls are not a gap in the implementation — they are the
// source saying "this tier cannot read that", which is the same answer R5.3's degraded
// branch gives and for the same reason.
//
// The whole four-row answer is one expected table, so the values, the nulls and the
// published `promql` are all asserted at once (A3's S237 replaced the count and the two
// nil-checks; A3's S239 is why cpu and memory now publish no query string of their own).
func TestSourcedSystemMetricsAPIAnswersCPUAndMemoryOnly(t *testing.T) {
	table := osQueryTable(t)
	url := newFakeMetricsAPI(t, podMetricsBody(t,
		podSpec{name: "db-1", namespace: "cnpg", cpu: "125000000n", memory: "536870912"},
		podSpec{name: "db-2", namespace: "cnpg", cpu: "250000000n", memory: "1073741824"},
	))
	src := NewSourcedSystem(SystemSourceConfig{MetricsAPIURL: url})

	rows, err := src.System(context.Background(), ListQuery{Namespace: "cnpg", Cluster: "db"})
	if err != nil {
		t.Fatalf("System(): %v", err)
	}
	// 125m + 250m cores = 0.375, summed across the namespace's two pods.
	//
	// The values are powers of two on purpose. resource.Quantity converts a decimal
	// string to float64, and 0.15 has no exact float64 — `150000000n` comes back as
	// 0.15000000000000002 while `150m` comes back as 0.15, two answers to the same
	// quantity. Asserting on a value the parser cannot reproduce exactly would make
	// this test a check of Go's rounding rather than of the source's arithmetic, so the
	// fixture uses values both forms agree on exactly. The parser table pins the
	// imprecise ones with a tolerance instead.
	//
	// cpu and memory publish no promql: their number came from metrics-server, which has
	// no query to name (A3's S239), and disk and network keep the table's string because a
	// row with no reading publishes the query the family would use — tier 3's convention
	// for the same rows.
	want := map[string]dto.SystemGroupView{
		"cpu":     {Group: "cpu", Value: f64(0.375)},
		"memory":  {Group: "memory", Value: f64(1610612736)},
		"disk":    {Group: "disk", PromQL: table["disk"].Aggregate},
		"network": {Group: "network", PromQL: table["network"].Aggregate},
	}
	assertGroups(t, rows, wantAllFamilies...)
	for family, w := range want {
		got, ok := rowsByGroup(rows)[family]
		if !ok {
			t.Errorf("no %s row, want %+v", family, w)
			continue
		}
		if !reflect.DeepEqual(got, w) {
			t.Errorf("%s row:\n got %+v\nwant %+v", family, got, w)
		}
	}
}

// TestSourcedSystemMetricsAPIEmptyListIsNotZero is the same empty-vs-zero distinction as
// the tier-1 empty-vector test, on the tier where it is easiest to get wrong: an empty
// PodMetricsList decodes cleanly, so a source that summed into a float64 and published it
// would report 0 cores in use for a cluster it simply has no readings from.
func TestSourcedSystemMetricsAPIEmptyListIsNotZero(t *testing.T) {
	src := NewSourcedSystem(SystemSourceConfig{
		MetricsAPIURL: newFakeMetricsAPI(t, `{"kind":"PodMetricsList","items":[]}`),
	})
	rows, err := src.System(context.Background(), ListQuery{Namespace: "cnpg", Cluster: "db"})
	if err != nil {
		t.Fatalf("System(): %v", err)
	}
	byGroup := rowsByGroup(rows)
	for _, family := range []string{"cpu", "memory"} {
		if v := byGroup[family].Value; v != nil {
			t.Errorf("%s Value = %s for an empty PodMetricsList, want nil (no readings is not zero)",
				family, deref(v))
		}
	}
}

// TestSourcedSystemMetricsAPIBadBodyIsAnError keeps a malformed metrics body an error
// rather than an empty answer, for the same reason tier 1's unreachable Prometheus does:
// the handler's rule is that a source error is 503, and a 200-with-nothing here would
// report a broken API as a cluster with no pods.
func TestSourcedSystemMetricsAPIBadBodyIsAnError(t *testing.T) {
	src := NewSourcedSystem(SystemSourceConfig{MetricsAPIURL: newFakeMetricsAPI(t, "not json")})
	if _, err := src.System(context.Background(), ListQuery{Namespace: "cnpg"}); err == nil {
		t.Fatal("System() against a non-JSON metrics body returned no error")
	}
}

// TestSourcedSystemMetricsAPINon200IsAnError covers the status branch the old fixture could
// not ask for: every one of its servers answered 200, so `resp.StatusCode != 200` had no
// test (A3's S237's `system_source.go:623`).
func TestSourcedSystemMetricsAPINon200IsAnError(t *testing.T) {
	url, _ := newMetricsAPIServer(t, http.StatusNotFound, `{"kind":"PodMetricsList","items":[]}`)
	src := NewSourcedSystem(SystemSourceConfig{MetricsAPIURL: url})
	_, err := src.System(context.Background(), ListQuery{Namespace: "cnpg"})
	if err == nil {
		t.Fatal("System() against a metrics API that answers 404 returned no error")
	}
	if !strings.Contains(err.Error(), "404") {
		t.Errorf("error %q does not name the status", err)
	}
}

// TestSourcedSystemMetricsAPIUnreachableIsAnError is tier 1's connection-refused test, on
// the tier that had none (A3's S237's `system_source.go:618`).
func TestSourcedSystemMetricsAPIUnreachableIsAnError(t *testing.T) {
	url, _ := newClosedServer(t, `{}`)
	src := NewSourcedSystem(SystemSourceConfig{
		MetricsAPIURL: url,
		HTTPClient:    &http.Client{Timeout: 2 * time.Second},
	})
	if _, err := src.System(context.Background(), ListQuery{Namespace: "cnpg"}); err == nil {
		t.Fatal("System() against an unreachable metrics API returned no error")
	}
}

// TestSourcedSystemMetricsAPIURLForms asserts the two URL shapes podMetrics builds — the
// namespaced form for a named namespace, the cluster-scoped form for an empty one — by
// reading the paths the fake recorded. Both arms used to produce the same answer from the
// same fixture and neither path was looked at (A3's S237's `system_source.go:607`), so the
// request itself is now the thing under test.
func TestSourcedSystemMetricsAPIURLForms(t *testing.T) {
	body := podMetricsBody(t, podSpec{name: "db-1", namespace: "cnpg", cpu: "125000000n", memory: "536870912"})

	namespaced, paths := newMetricsAPIServer(t, http.StatusOK, body)
	if _, err := NewSourcedSystem(SystemSourceConfig{MetricsAPIURL: namespaced}).
		podMetrics(context.Background(), "cnpg"); err != nil {
		t.Fatalf("podMetrics(cnpg): %v", err)
	}
	if len(*paths) != 1 || (*paths)[0] != "/namespaces/cnpg/pods" {
		t.Errorf("namespaced request went to %v, want [/namespaces/cnpg/pods]", *paths)
	}

	scoped, paths2 := newMetricsAPIServer(t, http.StatusOK, body)
	if _, err := NewSourcedSystem(SystemSourceConfig{MetricsAPIURL: scoped}).
		podMetrics(context.Background(), ""); err != nil {
		t.Fatalf("podMetrics(\"\"): %v", err)
	}
	if len(*paths2) != 1 || (*paths2)[0] != "/pods" {
		t.Errorf("cluster-scoped request went to %v, want [/pods] (the aggregated API's other documented path)", *paths2)
	}
}

// TestPodMetricsURLErrors covers podMetrics' two pre-request failures: no URL at all (the
// guard that keeps a tier-3 source from dialling an empty string) and a URL that is not
// parseable. They are reached directly because System() only calls podMetrics on the tier
// where a URL is set, so no tier test can reach the first one (A3's S237's `system_source.go:600`).
func TestPodMetricsURLErrors(t *testing.T) {
	if _, err := (&SourcedSystem{}).podMetrics(context.Background(), "cnpg"); err == nil {
		t.Error("podMetrics with no MetricsAPIURL returned no error")
	}
	src := NewSourcedSystem(SystemSourceConfig{MetricsAPIURL: "http://exa mple/"})
	if _, err := src.podMetrics(context.Background(), "cnpg"); err == nil {
		t.Error("podMetrics with an unparseable MetricsAPIURL returned no error")
	}
}

// TestSourcedSystemMetricsAPIMetricSeriesPerPod is tier 2's `{metric}` half: one series per
// pod for each of the two families the API can answer, and no series at all for the two it
// cannot.
func TestSourcedSystemMetricsAPIMetricSeriesPerPod(t *testing.T) {
	table := osQueryTable(t)
	url := newFakeMetricsAPI(t, podMetricsBody(t,
		podSpec{name: "db-1", namespace: "cnpg", cpu: "125000000n", memory: "536870912"},
		podSpec{name: "db-2", namespace: "cnpg", cpu: "250000000n", memory: "1073741824"},
		// A pod outside the requested namespace. The API is asked namespaced, but a body
		// that carries a foreign pod must not leak into the answer — the filter at
		// system_source.go:457, which no earlier fixture reached.
		podSpec{name: "elsewhere-1", namespace: "other", cpu: "100000000n", memory: "1048576"},
	))
	src := NewSourcedSystem(SystemSourceConfig{MetricsAPIURL: url})
	now := time.Unix(1765000000, 0).UTC()

	query := func(family string) SystemMetricQuery {
		return SystemMetricQuery{
			Metric: family, Namespace: "cnpg", Cluster: "db", Range: Range1Hour,
			Start: now.Add(-time.Hour), End: now,
		}
	}
	// The two families with a surface, each expected as a full pair of series. The old
	// test built cpu only, so the memory arm of the per-pod sum (A3's S237's
	// `system_source.go:472`) had no test and a source that read cpu for both families
	// would have passed it.
	cases := []struct {
		family string
		want   []dto.SystemMetricSeries
	}{
		{"cpu", []dto.SystemMetricSeries{
			{Metric: "cpu", PromQL: table["cpu"].PerInstance, Namespace: "cnpg", Cluster: "db", Pod: "db-1",
				Points: []dto.SystemSeriesPoint{{Timestamp: podBodyTS, Value: 0.125}}},
			{Metric: "cpu", PromQL: table["cpu"].PerInstance, Namespace: "cnpg", Cluster: "db", Pod: "db-2",
				Points: []dto.SystemSeriesPoint{{Timestamp: podBodyTS, Value: 0.25}}},
		}},
		{"memory", []dto.SystemMetricSeries{
			{Metric: "memory", PromQL: table["memory"].PerInstance, Namespace: "cnpg", Cluster: "db", Pod: "db-1",
				Points: []dto.SystemSeriesPoint{{Timestamp: podBodyTS, Value: 536870912}}},
			{Metric: "memory", PromQL: table["memory"].PerInstance, Namespace: "cnpg", Cluster: "db", Pod: "db-2",
				Points: []dto.SystemSeriesPoint{{Timestamp: podBodyTS, Value: 1073741824}}},
		}},
	}
	for _, tc := range cases {
		got, err := src.SystemMetric(context.Background(), query(tc.family))
		if err != nil {
			t.Fatalf("SystemMetric(%s): %v", tc.family, err)
		}
		if len(got) != len(tc.want) {
			t.Errorf("%s: got %d series, want %d (the pod in namespace \"other\" is outside the request)\n got: %+v",
				tc.family, len(got), len(tc.want), got)
			continue
		}
		for i := range tc.want {
			if !reflect.DeepEqual(got[i], tc.want[i]) {
				t.Errorf("%s series %d:\n got %+v\nwant %+v", tc.family, i, got[i], tc.want[i])
			}
		}
	}

	// A family the API has no surface for answers no series at all — not a series with a
	// zero. A3's S237 counts the old single-family check as a restatement (the source returns
	// `nil, nil` for any family that is not cpu or memory), so it is asserted here as the
	// pair it belongs to: the two families with a surface return series (above) and the
	// two without return none, so a source that answered everything with nothing — or
	// nothing with something — fails one of the four.
	for _, family := range []string{"disk", "network"} {
		got, err := src.SystemMetric(context.Background(), query(family))
		if err != nil {
			t.Fatalf("SystemMetric(%s): %v", family, err)
		}
		if len(got) != 0 {
			t.Errorf("got %d %s series, want 0 (metrics.k8s.io has no %s surface)", len(got), family, family)
		}
	}
}

// TestSourcedSystemMetricsAPIMetricSeriesFallsBackToQueryEnd covers the timestamp
// fallback (A3's S237's `system_source.go:476`): a PodMetrics item with no `timestamp` decodes
// to the zero time, and the source substitutes the query's End rather than publishing
// 1970-01-01. Every other fixture carries a timestamp, so the branch had no test.
func TestSourcedSystemMetricsAPIMetricSeriesFallsBackToQueryEnd(t *testing.T) {
	table := osQueryTable(t)
	body := `{"kind":"PodMetricsList","apiVersion":"metrics.k8s.io/v1beta1","items":[` +
		`{"metadata":{"name":"db-1","namespace":"cnpg"},"containers":[{"name":"postgres",` +
		`"usage":{"cpu":"125000000n","memory":"536870912"}}]}]}`
	end := time.Unix(1765000000, 0).UTC()
	src := NewSourcedSystem(SystemSourceConfig{MetricsAPIURL: newFakeMetricsAPI(t, body)})

	got, err := src.SystemMetric(context.Background(), SystemMetricQuery{
		Metric: "cpu", Namespace: "cnpg", Cluster: "db", Range: Range1Hour,
		Start: end.Add(-time.Hour), End: end,
	})
	if err != nil {
		t.Fatalf("SystemMetric(cpu): %v", err)
	}
	want := dto.SystemMetricSeries{
		Metric: "cpu", PromQL: table["cpu"].PerInstance, Namespace: "cnpg", Cluster: "db", Pod: "db-1",
		Points: []dto.SystemSeriesPoint{{Timestamp: end, Value: 0.125}},
	}
	if len(got) != 1 {
		t.Fatalf("got %d series, want 1\n got: %+v", len(got), got)
	}
	if !reflect.DeepEqual(got[0], want) {
		t.Errorf("series with no pod timestamp:\n got %+v\nwant %+v (the query's End, not the epoch)", got[0], want)
	}
}

// ---------------------------------------------------------------------------
// the quantity parsers
// ---------------------------------------------------------------------------

// TestParseK8sQuantities pins the metrics.k8s.io value forms. resource.Quantity is the
// parser (k8s.io/apimachinery is already a direct dependency), and the table is here to
// prove the units are read as units: the API emits `n`, `u`, `m` and bare integers
// depending on the runtime, and a parser that reads `150000000n` as 150000000 cores is a
// 1000× error that looks like a plausible number.
//
// The CPU rows compare with a tolerance. `150m`, `150000u` and `150000000n` are the same
// quantity written in three units, but they are not the same float64: Quantity's decimal →
// binary conversion lands on 0.15 for the first two and on 0.15000000000000002 for the
// nanocore form. A tolerance of 1e-9 is tight enough to fail a misread unit (the nearest
// wrong answer is 0.00015 or 150, both ~1000× away) and loose enough not to assert on
// Go's rounding. The memory rows need none — every byte count here is an integer below
// 2^53 and therefore exact.
func TestParseK8sQuantities(t *testing.T) {
	tests := []struct {
		in   string
		want float64
		tol  float64
	}{
		{"150000000n", 0.15, 1e-9},
		{"150m", 0.15, 1e-9},
		{"150000u", 0.15, 1e-9},
		{"2", 2, 0},
		{"1500m", 1.5, 0},
		{"", 0, 0},
		{"not-a-quantity", 0, 0},
	}
	for _, tt := range tests {
		if got := parseK8sCPU(tt.in); math.Abs(got-tt.want) > tt.tol {
			t.Errorf("parseK8sCPU(%q) = %v, want %v (±%g)", tt.in, got, tt.want, tt.tol)
		}
	}

	memTests := []struct {
		in   string
		want float64
	}{
		{"536870912", 536870912},
		{"512Mi", 536870912},
		{"1Gi", 1073741824},
		{"1Ki", 1024},
		{"", 0},
		{"not-a-quantity", 0},
	}
	for _, tt := range memTests {
		if got := parseK8sMemory(tt.in); got != tt.want {
			t.Errorf("parseK8sMemory(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

// TestParseSampleValue pins the Prometheus string-value parser. The value is a string on
// the wire (promql.go:146 keeps it one so "1.5" and "1.5000000000000002" stay
// distinguishable), so parsing it back is a separate step with its own failure mode — and
// a malformed sample must be a missing point, never a reading of zero.
//
// A3's S237's short-circuit lived in this test's condition: `ok != tt.wantOK || (ok && got !=
// tt.want)` never reads `tt.want` on a wantOK:false row, so a parser returning (5, false)
// for "NaN" passed. The condition now compares both halves on every row.
func TestParseSampleValue(t *testing.T) {
	tests := []struct {
		in     string
		want   float64
		wantOK bool
	}{
		{"42.5", 42.5, true},
		{"0", 0, true},
		{"-1.25", -1.25, true},
		{"1e3", 1000, true},
		{"", 0, false},
		{"NaN", 0, false},
		{"not a number", 0, false},
	}
	for _, tt := range tests {
		got, ok := parseSampleValue(tt.in)
		if ok != tt.wantOK || got != tt.want {
			t.Errorf("parseSampleValue(%q) = (%v, %v), want (%v, %v)", tt.in, got, ok, tt.want, tt.wantOK)
		}
	}
}

// TestDecodeVectorOrMatrixForms pins the decode helper's inputs directly. The proxied path
// can only feed it a non-empty result (promql.go's proxy rejects a null one), so the
// empty-result guard and the unmarshal-failure branch had no test that could reach them
// through System() (A3's S237's `system_source.go:528` and `system_source.go:533`); calling the function is the
// only way to cover them.
func TestDecodeVectorOrMatrixForms(t *testing.T) {
	tests := []struct {
		name    string
		resp    *PromQLQueryResponse
		want    int
		wantErr bool
	}{
		{"nil response", nil, 0, false},
		{"nil result", &PromQLQueryResponse{}, 0, false},
		{"empty result", &PromQLQueryResponse{PromQLResult: &PromQLResult{
			ResultType: "vector", Result: json.RawMessage("[]")}}, 0, false},
		{"one series", &PromQLQueryResponse{PromQLResult: &PromQLResult{
			ResultType: "vector",
			Result:     json.RawMessage(`[{"metric":{"namespace":"cnpg"},"value":[1765000000.0,"1.5"]}]`),
		}}, 1, false},
		{"unparseable result", &PromQLQueryResponse{PromQLResult: &PromQLResult{
			ResultType: "vector", Result: json.RawMessage("not json")}}, 0, true},
	}
	for _, tt := range tests {
		got, err := decodeVectorOrMatrix(tt.resp)
		if (err != nil) != tt.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", tt.name, err, tt.wantErr)
			continue
		}
		if len(got) != tt.want {
			t.Errorf("%s: %d series, want %d", tt.name, len(got), tt.want)
		}
	}
}

// ---------------------------------------------------------------------------
// the interface pair
// ---------------------------------------------------------------------------

// TestSourcedSystemImplementsBothSources is the assertion system.go:171-176 and
// system_metric.go:141-146 promise. The `var _` pair in system_source.go is the compile-
// time form, and A3's S237 counts the runtime pair that used to be this test's whole body as a
// restatement of it — the package cannot compile if either assertion would fail. The
// runtime half now checks what the compile-time pair cannot see: that each accessor hands
// back the source the Config names, and falls back to its empty default when the field is
// nil. A source mounted on one route and not the other is the failure mode that used to be
// invisible (A3's S236's `cb8ab05:cmd/pgsi/main.go:616` is the unmounted state it filed).
func TestSourcedSystemImplementsBothSources(t *testing.T) {
	src := NewSourcedSystem(SystemSourceConfig{})
	if _, ok := any(src).(SystemSource); !ok {
		t.Error("SourcedSystem does not satisfy SystemSource")
	}
	if _, ok := any(src).(SystemMetricSource); !ok {
		t.Error("SourcedSystem does not satisfy SystemMetricSource")
	}

	s := New(Config{Listen: "127.0.0.1:0", System: src, SystemMetric: src})
	if got := s.systemSource(); got != SystemSource(src) {
		t.Errorf("systemSource() returned %T, want the configured *SourcedSystem", got)
	}
	if got := s.systemMetricSource(); got != SystemMetricSource(src) {
		t.Errorf("systemMetricSource() returned %T, want the configured *SourcedSystem", got)
	}

	empty := New(Config{Listen: "127.0.0.1:0"})
	if _, ok := empty.systemSource().(emptySystemSource); !ok {
		t.Errorf("a Config with no System yields %T, want emptySystemSource", empty.systemSource())
	}
	if _, ok := empty.systemMetricSource().(emptySystemMetricSource); !ok {
		t.Errorf("a Config with no SystemMetric yields %T, want emptySystemMetricSource", empty.systemMetricSource())
	}
}

// deref renders a *float64 for an error message without printing an address, so a failure
// names the value that was wrong. The package has no existing formatter for this (the
// other tests compare whole JSON bodies, so a pointer's contents never appear in a
// message on their own), and strconv's shortest round-trip form is the one that prints
// 1610612736 rather than 1.610612736e+09.
func deref(v *float64) string {
	if v == nil {
		return "nil"
	}
	return strconv.FormatFloat(*v, 'g', -1, 64)
}
