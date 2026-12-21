// Tests for dto/system_series.go — the `{metric}` route's response types.
//
// The two files this mirrors are both real: dto/system_test.go for the
// fixture-pairing shape (a canonical byte check plus a vocabulary check) and
// dto/series_test.go for the document check (its TestDocumentExampleMatchesFixture
// is hardcoded to the queries/series path, so the promise the new path entry makes
// about its own fixture needs its own test rather than an extension of that one).

package dto

import (
	"encoding/json"
	"testing"
	"time"
)

// pointAt is the fixture's own first point timestamp, reused so this test's value and
// the fixture's agree on one instant rather than each inventing one.
var pointAt = time.Date(2026, 11, 21, 9, 11, 0, 0, time.UTC)

// systemMetricFixturePath is this endpoint's checked-in fixture, declared beside the
// tests that read it the way system_test.go:128 declares systemFixturePath.
const systemMetricFixturePath = "../../../testdata/api/system-metric.json"

// TestSystemMetricFixtureIsCanonical is the R16.8 byte check: the file must be exactly
// what json.MarshalIndent produces from its parsed form, so a changed tag, a reordered
// field, or a new omitempty fails here even when every test that reads the fixture
// still passes. It reuses the package's shared assertCanonical (queries_test.go:49)
// and the shared -update flag whose single-declaration rule that file documents.
func TestSystemMetricFixtureIsCanonical(t *testing.T) {
	var env Envelope[SystemMetricSeries]
	readFixture(t, systemMetricFixturePath, &env)
	assertCanonical(t, systemMetricFixturePath, env)
}

// TestDocumentExampleMatchesSystemMetricFixture is the same promise
// series_test.go:253 makes for its own route, made for this one: the document's
// `example:` block and testdata/api/system-metric.json are one payload, not two
// spellings of it. The comparison is decoded-value to decoded-value for the reason
// that test states — the document's example is YAML with comments, and re-marshalling
// both sides through `any` is the one normalisation that makes the comparison honest.
//
// It is a separate test rather than a table row in that one because that test names
// its path in a const and its fixture in another; folding a second route in would
// rewrite the file whose whole argument is that it owns the queries/series pair.
func TestDocumentExampleMatchesSystemMetricFixture(t *testing.T) {
	doc := readOpenAPIDocument(t)

	example := lookupPath(t, doc,
		"paths", "/api/v1/insights/system/{metric}", "get",
		"responses", "200", "content", "application/json", "example")

	var fixture any
	readFixture(t, systemMetricFixturePath, &fixture)

	got, err := json.Marshal(example)
	if err != nil {
		t.Fatalf("re-encode the document's example: %v", err)
	}
	want, err := json.Marshal(fixture)
	if err != nil {
		t.Fatalf("re-encode %s: %v", systemMetricFixturePath, err)
	}
	if string(got) != string(want) {
		t.Errorf("api/openapi.yaml's example for /api/v1/insights/system/{metric} and %s "+
			"disagree about the payload shape.\n"+
			"document: %s\n\nfixture: %s\n\n"+
			"The document's example is authored from the fixture; if the fixture changed, "+
			"regenerate the document with `make openapi` rather than editing the block.",
			systemMetricFixturePath, got, want)
	}
}

// TestSystemMetricSeriesLabelsAreR93 pins the label set on the series object against
// the closed base set in requirements.md:181 — namespace, cluster, pod, instance_role.
//
// The check is on the encoded bytes rather than on the struct, because the struct is
// visible by reading it and the R16.8 failure this guards is a field the struct has and
// the wire does not (a missing tag makes Go emit the Go name). Marshalling a value with
// every label populated and reading the keys back is the shortest way to ask the
// question the header answers at length.
func TestSystemMetricSeriesLabelsAreR93(t *testing.T) {
	raw, err := json.Marshal(SystemMetricSeries{
		Metric:       "cpu",
		PromQL:       "sum by (pod) (rate(node_cpu_seconds_total{mode!=\"idle\"}[5m])) * 100",
		Namespace:    "open-webui",
		Cluster:      "open-webui-pg",
		Pod:          "open-webui-pg-1",
		InstanceRole: "primary",
		Points:       []SystemSeriesPoint{},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, key := range []string{"metric", "promql", "namespace", "cluster", "pod", "instanceRole", "points"} {
		if _, ok := obj[key]; !ok {
			t.Errorf("SystemMetricSeries serialises without %q (R9.3's base set plus the route's own two fields)", key)
		}
	}
	// R9.3's per-family additions are mapped to the family kinds that need them, and
	// the system family is scoped by (namespace, cluster, pod) — not by database or
	// user. A `datname` here would be the header's "second copy of a string the route
	// does not need" showing up on the wire.
	for _, key := range []string{"datname", "usename", "pooler"} {
		if _, ok := obj[key]; ok {
			t.Errorf("SystemMetricSeries carries %q, which R9.3's ruling maps to the pooler, database and user families — not this one", key)
		}
	}
}

// TestSystemSeriesPointShape pins the point to its two fields. The header's argument
// (a sample's third member, the labels, live on the series) is only testable as a
// negative: a third field appearing here is the shape the header rejects.
func TestSystemSeriesPointShape(t *testing.T) {
	raw, err := json.Marshal(SystemSeriesPoint{Timestamp: pointAt, Value: 41.3})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(obj) != 2 {
		t.Errorf("SystemSeriesPoint serialises %d fields, want 2 (timestamp, value): %s", len(obj), raw)
	}
	if _, ok := obj["timestamp"]; !ok {
		t.Errorf("SystemSeriesPoint has no `timestamp`: %s", raw)
	}
	if _, ok := obj["value"]; !ok {
		t.Errorf("SystemSeriesPoint has no `value`: %s", raw)
	}
}
