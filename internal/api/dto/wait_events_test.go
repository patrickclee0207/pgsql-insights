package dto

import (
	"reflect"
	"slices"
	"testing"
)

// The fixture for the shape wait_events.go declares.
//
// The three tests below are the three sessions_test.go runs on
// active-queries.json — canonical, wire keys, arithmetic — for the three reasons
// those files already give: sessions_test.go:7-19 carries the R16.8 argument
// (one checked-in JSON file per endpoint under `testdata/api/`, created by the
// phase that first serves it, imported by `web/src/api/types.ts` so `tsc` is the
// drift check rather than a second hand-written field list) and
// queries_test.go:44-48 carries what `assertCanonical` actually guarantees (the
// file must be the canonical encoding of its own parsed form, so a renamed tag, a
// reordered field or a new `omitempty` fails CI even when every test that *uses*
// the struct still passes). Restating either here would be the duplication the
// package keeps refusing.
//
// The one thing this file has to say for itself is who wrote the bytes. The
// fixture's owner is the slot that owns the route, and this route's handler is
// A2's; the coordinator's ruling — extending the DTO reversal that moved
// `internal/api/dto/` to A1 — names this fixture as part of the same artifact, on
// R16.8's own framing. The reason is mechanical: the DTO commit's canonical test
// cannot pass without the file, and a handler commit cannot regenerate a fixture
// that belongs to a struct in a file it does not own, so splitting the write makes
// one of the two commits fail its own gate. A1 writes the struct and the fixture
// in one commit; A2's handler commit cites these bytes rather than restating them.
const waitEventsPath = "../../../testdata/api/wait-events.json"

func TestWaitEventsFixtureIsCanonical(t *testing.T) {
	var v WaitEventsResponse
	readFixture(t, waitEventsPath, &v)
	assertCanonical(t, waitEventsPath, v)
}

// TestWaitEventsWireKeys is the reflect-side check on both types: the key set is
// the one wait_events.go declares, and the field *types* are the ones the
// docblocks claim.
//
// The type half is not decoration. `sessions_test.go:200-224` asserts
// ActiveQueriesResponse's field types rather than only its keys because a key
// survives a type change and a client reading `data` off one list route and
// `data` off another gets two different shapes; the same argument applies to the
// four keys here, and `sessions.go:50` is the reason `sessions` is
// `[]dto.SessionView` and not a wait-events-shaped row — a second projection of
// one session in one package is the mistake the package docblock exists to stop.
//
// The fourth key is `preCutSessions`, added when the count the docblock promised
// `meta.total` carried turned out to be the top-50 cut rather than the rollup's
// input. It is a field on this struct rather than on dto.Meta because Meta is the
// envelope every list route shares and only this route's rollup is computed over
// more sessions than it serves.
func TestWaitEventsWireKeys(t *testing.T) {
	got := jsonKeys(reflect.TypeOf(WaitEventsResponse{}))
	want := []string{"buckets", "meta", "preCutSessions", "sessions"}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(want, got) {
		t.Errorf("WaitEventsResponse's wire properties.\n got %v\nwant %v", got, want)
	}

	got = jsonKeys(reflect.TypeOf(WaitEventBucketView{}))
	want = []string{"count", "sessionPids", "unknownWaitEvent", "waitEvent", "waitEventType"}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(want, got) {
		t.Errorf("WaitEventBucketView's wire properties.\n got %v\nwant %v", got, want)
	}

	rt := reflect.TypeOf(WaitEventsResponse{})
	for _, tc := range []struct{ field, want string }{
		{"Buckets", "[]dto.WaitEventBucketView"},
		{"Sessions", "[]dto.SessionView"},
		{"Meta", "dto.Meta"},
		{"PreCutSessions", "int"},
	} {
		f, ok := rt.FieldByName(tc.field)
		if !ok {
			t.Errorf("WaitEventsResponse has no %s field", tc.field)
			continue
		}
		if typ := f.Type.String(); typ != tc.want {
			t.Errorf("WaitEventsResponse.%s is %s, want %s", tc.field, typ, tc.want)
		}
	}

	// `sessionPids` is the field the DTO adds over collector.WaitEventCount, so
	// both halves of it are asserted: the element type, because it has to be the
	// same integer `SessionView.Pid` (sessions.go:54) carries and R4.5's terminate
	// route addresses, and the absence of `omitempty`, because dto's rule is that a
	// list field is never null — `[]` and `null` would be two encodings of one fact
	// (sessions.go:180-182's wording), and an empty cell on a cluster where every
	// backend is idle is exactly the case that would otherwise get both.
	f, ok := reflect.TypeOf(WaitEventBucketView{}).FieldByName("SessionPids")
	if !ok {
		t.Fatal("WaitEventBucketView has no SessionPids field")
	}
	if f.Type.String() != "[]int" {
		t.Errorf("SessionPids is %s, want []int (the same pid type SessionView.Pid uses)", f.Type)
	}
	if tag := f.Tag.Get("json"); tag != "sessionPids" {
		t.Errorf("SessionPids json tag is %q, want `sessionPids` with no omitempty", tag)
	}
}

// TestWaitEventBucketArithmeticMatchesRows recomputes the rollup from the
// fixture's own `sessions` and compares the result to the fixture's `buckets`,
// which is the fixture-side twin of what the collector's own
// `internal/collector/activity_test.go:655` TestWaitEventRollup pins.
//
// It is the test that makes the shape honest. `buckets` and `sessions` are two
// keys over one fact — the cells and the rows inside them — and every field in
// `buckets` is derivable from `sessions`, so a fixture where the two disagree is a
// fixture that documents a bug rather than a response. The same argument is why
// TestScorecardArithmeticMatchesRows exists for the active-queries fixture
// (sessions_test.go:103-106); this is that test with the rollup in place of the
// scorecard.
//
// The fixture has no top-50 cut, so every cell's count equals the number of its
// rows — the stronger fixture would have 60 rows and a cell whose count exceeds
// the rows it names, and the reason it does not is the same one
// sessions_test.go:104-106 gives for its own three rows: the file is also the UI's
// import, and a readable fixture beats an exhaustive one.
func TestWaitEventBucketArithmeticMatchesRows(t *testing.T) {
	var v WaitEventsResponse
	readFixture(t, waitEventsPath, &v)

	type waitKey struct{ eventType, event string }
	counts := map[waitKey]int{}
	pids := map[waitKey][]int{}
	unknown := map[waitKey]bool{}
	for _, s := range v.Sessions {
		// The not-waiting session is in `sessions` and in no cell, which is
		// activity.go:697's rule and the divergence wait_events.go:53-62 settles
		// against the chart's. Skipping it here is what makes this test check that
		// rule instead of tripping over it.
		if s.WaitEventType == "" && s.WaitEvent == "" {
			continue
		}
		k := waitKey{s.WaitEventType, s.WaitEvent}
		counts[k]++
		pids[k] = append(pids[k], s.Pid)
		// The flag is a property of the pair, not of the row: two rows in one cell
		// must agree, because the answer comes from one catalogue lookup. A fixture
		// that put `true` on one row and `false` on its cell-mate would be caught
		// here and nowhere else.
		if _, seen := unknown[k]; seen && unknown[k] != s.UnknownWaitEvent {
			t.Errorf("%s/%s: two rows in one cell disagree on unknownWaitEvent", k.eventType, k.event)
		}
		unknown[k] = s.UnknownWaitEvent
	}

	if len(v.Buckets) != len(counts) {
		t.Errorf("buckets has %d cells, sessions implies %d:\n%+v", len(v.Buckets), len(counts), v.Buckets)
	}
	for _, b := range v.Buckets {
		k := waitKey{b.WaitEventType, b.WaitEvent}
		if b.Count != counts[k] {
			t.Errorf("bucket %s/%s count = %d, want %d recomputed from sessions",
				k.eventType, k.event, b.Count, counts[k])
		}
		got := append([]int{}, b.SessionPids...)
		slices.Sort(got)
		want := append([]int{}, pids[k]...)
		slices.Sort(want)
		if !slices.Equal(want, got) {
			t.Errorf("bucket %s/%s sessionPids = %v, want %v", k.eventType, k.event, got, want)
		}
		if b.UnknownWaitEvent != unknown[k] {
			t.Errorf("bucket %s/%s unknownWaitEvent = %v, want the rows' %v",
				k.eventType, k.event, b.UnknownWaitEvent, unknown[k])
		}
	}

	// The order is part of the contract the DTO inherits: count desc, then type,
	// then event (activity.go:713-721). The fixture's order is asserted against it
	// because the response promises the collector's order, and a fixture in
	// alphabetical order would let a handler that re-sorts pass while the page's
	// bars render in an order the collector never produced.
	for i := 1; i < len(v.Buckets); i++ {
		prev, cur := v.Buckets[i-1], v.Buckets[i]
		ordered := prev.Count > cur.Count ||
			(prev.Count == cur.Count && prev.WaitEventType < cur.WaitEventType) ||
			(prev.Count == cur.Count && prev.WaitEventType == cur.WaitEventType && prev.WaitEvent < cur.WaitEvent)
		if !ordered {
			t.Errorf("buckets[%d] %+v then buckets[%d] %+v are not in count-desc, type, event order",
				i-1, prev, i, cur)
		}
	}
}
