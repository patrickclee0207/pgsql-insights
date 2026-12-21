package dto

import "testing"

// The fixture for the shape events.go declares.
//
// R16.8's rule is one checked-in JSON fixture per endpoint under `testdata/api/`,
// created by the phase that first serves it, and the six fixtures above this one
// (clusters.json, queries.json, query-detail.json, query-plans.json, tags.json,
// active-queries.json, sessions-terminate.json) are the precedent this joins —
// sessions_test.go:9-20 carries the argument in full, so this header does not
// restate it.
//
// What is different here, and why this file is thinner than queries_test.go: the
// other DTO test files pair the canonical check with a field-set test that
// enumerates the struct's json keys against the requirement's own sentence
// (sessions_test.go:41 TestR41ColumnSetIsComplete, queries_test.go's
// TestTagViewCarriesR312sDimensions). That pair exists because those requirements
// name their columns in prose, so the prose is a second contract worth checking
// the struct against. R5.9 names no fields — it names five event *classes* and
// the collector's type is where the field list lives — so a literal list here
// would be a third copy of the field list (struct, fixture, test) checking the
// second against the first, which is the duplication R16.8 argues against rather
// than the check it asks for.
//
// The cross-package assertion — that dto.EventView's json tags are exactly
// collector.Event's field names, which is the actual R16.8 risk this DTO carries —
// is in internal/api/events_test.go, which can import internal/collector without
// a cycle (server.go:41 already does). It cannot live here: collector/plans.go:68
// imports this package, so a dto test importing collector is an import cycle in the
// test binary.
const eventsPath = "../../../testdata/api/events.json"

func TestEventsFixtureIsCanonical(t *testing.T) {
	var env Envelope[EventView]
	readFixture(t, eventsPath, &env)
	assertCanonical(t, eventsPath, env)
}
