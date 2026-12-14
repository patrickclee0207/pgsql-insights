package dto

import (
	"testing"
)

// TestMetricFamilyVocabulary is the check the Go side has in place of the TS
// union's exhaustiveness.
//
// `web/src/pages/SystemInsights.tsx:149` gets its guarantee from tsc: the
// `Record<MetricFamilyKey, "R5.3" | "R5.2">` cannot omit a member of the union
// or name one outside it, which is the mechanism A3's S151 asked for (a card
// naming a group that resolves to the wrong number). A Go `map[string]string`
// has no such check — nothing stops the const block and the map from disagreeing
// — so this test is the only thing between the two halves of system.go and a
// silent divergence, and it is why the file exists as a separate artifact rather
// than as a comment.
//
// The `testdata/api/system.json` fixture is checked by TestSystemFixtureIsCanonical
// below. R16.8's rule is "a checked-in JSON fixture per endpoint under
// `testdata/api/`, created by the phase that first serves it" (quoted at
// dimensions_test.go:8-11), and Phase 7 is the phase that first serves it: the fixture,
// the handler, and the route's move out of `api/x-planned-paths.yaml` land in one commit.
// That is the pairing the rule exists to keep — a fixture written before the route exists
// documents a response nobody serves, and one written after ships without the byte check
// that would have caught a tag change.
func TestMetricFamilyVocabulary(t *testing.T) {
	// The fourteen names, written out a third time on purpose: the test's job is
	// to catch the two declarations in system.go agreeing with each other and
	// both being wrong against the requirement, so the expectation cannot be
	// derived from either of them.
	consts := []string{
		FamilyCPU, FamilyMemory, FamilyDisk, FamilyNetwork,
		FamilyTransactions, FamilyTuples, FamilyBlocks, FamilyTemp,
		FamilyDeadlocks, FamilyBackends, FamilySizes, FamilyAge,
		FamilyWAL, FamilyCheckpoints,
	}

	if len(consts) != 14 {
		t.Errorf("const block has %d names, want 14 (R5.3's four + R5.2's ten)", len(consts))
	}
	if len(MetricFamilies) != 14 {
		t.Errorf("MetricFamilies has %d entries, want 14", len(MetricFamilies))
	}

	// Every const must be a key, and every key must be a const. A name in the map
	// with no const is a family the handler can return that nothing in Go can
	// name; a const with no map entry has no requirement id behind it.
	for _, name := range consts {
		if _, ok := MetricFamilies[name]; !ok {
			t.Errorf("const %q is not a key in MetricFamilies", name)
		}
	}
	for name := range MetricFamilies {
		found := false
		for _, c := range consts {
			if c == name {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("MetricFamilies key %q has no const in the block", name)
		}
	}

	// The requirement id each name resolves to has to be the row that names it.
	// R5.3's four are the OS row, R5.2's ten are the DB row; a family filed under
	// the wrong one is the S151 bug in table form.
	want := map[string]string{
		FamilyCPU:          "R5.3",
		FamilyMemory:       "R5.3",
		FamilyDisk:         "R5.3",
		FamilyNetwork:      "R5.3",
		FamilyTransactions: "R5.2",
		FamilyTuples:       "R5.2",
		FamilyBlocks:       "R5.2",
		FamilyTemp:         "R5.2",
		FamilyDeadlocks:    "R5.2",
		FamilyBackends:     "R5.2",
		FamilySizes:        "R5.2",
		FamilyAge:          "R5.2",
		FamilyWAL:          "R5.2",
		FamilyCheckpoints:  "R5.2",
	}
	for name, id := range want {
		if got := MetricFamilies[name]; got != id {
			t.Errorf("MetricFamilies[%q] = %q, want %q", name, got, id)
		}
	}

	// MetricFamilyNames is derived from the map, so it has to agree with it and be
	// sorted (the handler's error message and the test's diff both read better
	// with a stable order).
	names := MetricFamilyNames()
	if len(names) != len(MetricFamilies) {
		t.Errorf("MetricFamilyNames() returned %d, want %d", len(names), len(MetricFamilies))
	}
	for i := 1; i < len(names); i++ {
		if names[i-1] > names[i] {
			t.Errorf("MetricFamilyNames() not sorted: %s before %s", names[i-1], names[i])
		}
	}
}

// TestIsMetricFamily covers the handler's validation path, including the one
// name that looks like a family and is not: `os`. R5.3's clause (2) keeps the
// fourteen-member family vocabulary apart from the page's eleven-member
// navigation type, where `os` is a section over the four OS families — so `os`
// must not validate here, or the API would answer a question the page cannot
// render a tab for.
func TestIsMetricFamily(t *testing.T) {
	for _, name := range MetricFamilyNames() {
		if !IsMetricFamily(name) {
			t.Errorf("IsMetricFamily(%q) = false, want true", name)
		}
	}

	for _, name := range []string{"os", "OS", "CPU", "locks", "pgbouncer", "", "queries"} {
		if IsMetricFamily(name) {
			t.Errorf("IsMetricFamily(%q) = true, want false", name)
		}
	}
}

// systemFixturePath is this endpoint's checked-in fixture, declared beside the tests
// that read it the way clusters_test.go:30 declares goldenPath for clusters.json.
const systemFixturePath = "../../../testdata/api/system.json"

// TestSystemFixtureIsCanonical is the R16.8 byte check: the file must be exactly what
// json.MarshalIndent produces from its parsed form, so a changed tag, a reordered
// field, or a new omitempty fails here even when every test that reads the fixture
// still passes. It reuses the package's shared assertCanonical (queries_test.go:49)
// and the shared -update flag whose single-declaration rule that file documents.
func TestSystemFixtureIsCanonical(t *testing.T) {
	var env Envelope[SystemGroupView]
	readFixture(t, systemFixturePath, &env)
	assertCanonical(t, systemFixturePath, env)
}

// TestSystemFixtureRowsMatchVocabulary pins the fixture's rows against the family
// vocabulary from both directions: every row's group must be a family the DTO declares,
// and every family the DTO declares must have a row. The fixture is the payload the
// route serves, so a fixture that ships nine rows while MetricFamilies has fourteen is
// the same R16.8 divergence the rest of this file guards, seen from the other side.
func TestSystemFixtureRowsMatchVocabulary(t *testing.T) {
	var env Envelope[SystemGroupView]
	readFixture(t, systemFixturePath, &env)

	if len(env.Data) != 14 {
		t.Errorf("fixture has %d rows, want 14 (R5.3's four + R5.2's ten)", len(env.Data))
	}

	seen := make(map[string]int, len(env.Data))
	for _, row := range env.Data {
		if !IsMetricFamily(row.Group) {
			t.Errorf("fixture row group %q is not a family MetricFamilies declares", row.Group)
		}
		seen[row.Group]++
	}
	for group, n := range seen {
		if n > 1 {
			t.Errorf("fixture has %d rows for group %q, want 1", n, group)
		}
	}
	for _, name := range MetricFamilyNames() {
		if seen[name] == 0 {
			t.Errorf("family %q has no row in the fixture", name)
		}
	}
}
