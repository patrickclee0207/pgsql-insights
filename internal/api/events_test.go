// Tests for R5.9's events timeline — GET /api/v1/events.
//
// The file is built around the two risks every paged list route has, which
// tags_test.go states for its own route and which apply here unchanged: the
// *paging* (R8.4's `meta.total` counts the rows that match before the page is
// cut, a page shorter than `limit` carries no cursor, and walking every cursor
// yields every row exactly once — TestEventsPagination) and the *doc pairing*
// (R14.7 forbids a route in code the document omits and a documented route that
// 404s — TestEventsRouteIsDocumented reads the embedded document for the path
// under `paths` and requires it gone from `x-planned-paths`).
//
// Two risks are specific to this route, and each gets the test only this package
// can write:
//
//   - the *transcription*. dto.EventView is a hand-copy of collector.Event
//     (dto/events.go's header gives the argument for the copy), and a copy with
//     no checker is the failure R16.8 names. The check cannot live in dto —
//     collector/plans.go:68 imports dto, so a dto test importing collector is an
//     import cycle — so it lives here, where server.go:41 already imports
//     collector: TestEventViewMirrorsCollectorEvent walks both structs by
//     reflect and requires the field names and json tags to agree.
//   - the *timestamp sort key*. R8.10 needs a lexicographically orderable string
//     per row, and time.Time's JSON form is not one (events.go's eventTimeKey
//     explains why: trailing zeros are dropped, so "…T09:11:42Z" and
//     "…T09:11:42.5Z" order the wrong way round). TestEventsSortKeys pins the
//     `at` column's first row in both directions, which is the assertion that
//     fails if the key ever becomes the RFC3339 string.
//
// What this file deliberately does NOT contain is a fixture-canonicality test.
// dto/events_test.go's TestEventsFixtureIsCanonical byte-compares
// testdata/api/events.json against the DTO's own marshalling, and a second copy
// here would be R16.8's failure inside the test suite. The one fixture-derived
// assertion kept here is the one only this package can make: that the rows the
// *handler* emits are byte-identical to the fixture's rows
// (TestEventsRowJSONMatchesFixture) — the handler's projection, not the struct's.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	openapi "github.com/syst-m/pgsql-insights/api"
	"github.com/syst-m/pgsql-insights/internal/api/dto"
	"github.com/syst-m/pgsql-insights/internal/collector"
)

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// eventsFixturePath is R16.8's named location for this route's contract
// (repo-root testdata/api/events.json), reached from this package's directory.
// The same file is the SPA's Vitest fixture (web/src/api/fixtures.ts) and the
// subject of dto.TestEventsFixtureIsCanonical; this is the third consumer.
const eventsFixturePath = "../../testdata/api/events.json"

// loadEventFixture returns the frozen event rows.
func loadEventFixture(t *testing.T) []dto.EventView {
	t.Helper()
	raw, err := os.ReadFile(eventsFixturePath)
	if err != nil {
		t.Fatalf("read %s: %v", eventsFixturePath, err)
	}
	var env EventsEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("parse %s: %v", eventsFixturePath, err)
	}
	if len(env.Data) == 0 {
		t.Fatalf("%s has no rows", eventsFixturePath)
	}
	return env.Data
}

// stubEvents is an EventsSource that returns a fixed answer and records the query
// it was asked, so the tests can assert the handler passed the *parsed* query
// through rather than the raw query string (the stubTags and stubQueries pattern).
type stubEvents struct {
	rows []dto.EventView
	err  error

	called int
	last   ListQuery
}

func (st *stubEvents) Events(_ context.Context, q ListQuery) ([]dto.EventView, error) {
	st.called++
	st.last = q
	// The stub hands back a copy: pageRows sorts the slice it is given in place,
	// and a source that let the caller sort its own backing array would corrupt the
	// next request's order.
	rows := make([]dto.EventView, len(st.rows))
	copy(rows, st.rows)
	return rows, st.err
}

// newEventsServer builds a ready Server whose only subsystem is R5.9's source. A
// process with no Fleet is ready once it is listening (R8.7(ii)), which is what
// makes the 200 paths reachable without a discovery stub — the reason
// newTagsServer and newQueriesServer exist.
func newEventsServer(t *testing.T, src EventsSource) *Server {
	t.Helper()
	s := New(Config{Listen: "127.0.0.1:0", Events: src})
	s.readiness.SetListening(true)
	return s
}

// getEvents performs the request and decodes the 200 body, failing the test on
// either step, so a body that stops being valid JSON fails once with the body
// quoted.
func getEvents(t *testing.T, s *Server, target string) EventsEnvelope {
	t.Helper()
	rec := do(t, s, http.MethodGet, target)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200\nbody: %s", target, rec.Code, rec.Body.String())
	}
	var env EventsEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("GET %s: decode body: %v\nbody: %s", target, err, rec.Body.String())
	}
	return env
}

// ---------------------------------------------------------------------------
// route
// ---------------------------------------------------------------------------

// TestEventsRouteRegistered is the pairing the brief names: the path server.go
// registers is the path EventsPath names, proven by asking for EventsPath and
// getting back the envelope only this route serves. An EventView row has a
// `class` and an `at`; a TagView row has neither, so a registration that pointed
// at the wrong handler — or at no handler, which is a 404 — fails here.
//
// The stronger form of the same pairing lives in openapi_gen_test.go's
// TestRouteTable, which walks the package's registrations with go/ast and lists
// "GET /api/v1/events" among the `"GET "+Const` routes; that test proves the
// *generator* resolves the const, and this one proves the *mux* answers it.
func TestEventsRouteRegistered(t *testing.T) {
	rows := loadEventFixture(t)
	env := getEvents(t, newEventsServer(t, &stubEvents{rows: rows}), EventsPath)

	if len(env.Data) != len(rows) {
		t.Fatalf("data has %d rows, want %d", len(env.Data), len(rows))
	}
	if env.Meta.Total != len(rows) {
		t.Errorf("meta.total = %d, want %d (R8.4: rows matching before the page was cut)",
			env.Meta.Total, len(rows))
	}
	if env.Meta.Truncated {
		t.Errorf("meta.truncated = true for %d rows at the default limit of %d",
			len(rows), DefaultLimit)
	}
	if env.Meta.NextCursor != "" {
		t.Errorf("meta.nextCursor = %q, want empty when the whole set fits in one page",
			env.Meta.NextCursor)
	}
	// The field that distinguishes this envelope's row type from every other list
	// route's. Without it the assertion above is a count, and a count is satisfied
	// by any route that returns the right number of rows.
	if env.Data[0].Class == "" || env.Data[0].At.IsZero() {
		t.Errorf("row 0 has class %q and at %v — an EventView row carries both, so a "+
			"response with them empty is not this route's envelope", env.Data[0].Class, env.Data[0].At)
	}
}

// TestEventViewMirrorsCollectorEvent is the R16.8 check the DTO cannot make from
// inside its own package: dto.EventView is a transcription of collector.Event, and a
// hand-copy that gains or loses a field is invisible to the compiler and to the
// OpenAPI generator alike. It lives here because collector/plans.go:68 imports dto.
// Class is dto `string` over a collector `EventClass` on purpose, so the check
// requires the *underlying kind* to agree rather than the named type. And fields 0
// and 1 are the (namespace, cluster) pair R8.4's amendment added on the api side.
func TestEventViewMirrorsCollectorEvent(t *testing.T) {
	col := reflect.TypeOf(collector.Event{})
	view := reflect.TypeOf(dto.EventView{})

	if col.Kind() != reflect.Struct || view.Kind() != reflect.Struct {
		t.Fatalf("collector.Event is %v and dto.EventView is %v, want both structs", col.Kind(), view.Kind())
	}
	if view.NumField() != col.NumField()+2 {
		t.Fatalf("dto.EventView has %d fields, collector.Event has %d — the transcription "+
			"must add the (namespace, cluster) pair and nothing else (R16.8)", view.NumField(), col.NumField())
	}

	// Fields 0 and 1 are the pair R8.4's third amendment added. collector.Event has
	// never carried it — the pair is the stored row's key, not a field the watch
	// produces — so the loop below pairs the producer's field i against the view's
	// i+2, and these two are checked on their own terms here.
	for i, want := range [2]string{"Namespace", "Cluster"} {
		vf, tag := view.Field(i), strings.Split(view.Field(i).Tag.Get("json"), ",")[0]
		if vf.Name != want || tag != strings.ToLower(want) {
			t.Errorf("dto.EventView field %d is %s tagged %q, want %q", i, vf.Name, tag, want)
		} else if _, ok := vf.Tag.Lookup("omitempty"); ok {
			t.Errorf("dto.EventView.%s carries omitempty — the empty key is an answer", want)
		}
	}

	for i := 0; i < col.NumField(); i++ {
		cf, vf := col.Field(i), view.Field(i+2)
		// Order matters as much as the name set: the order the five are transcribed in
		// is what the fixture's key order and the document's property order come from.
		if cf.Name != vf.Name {
			t.Errorf("field %d is %q in collector.Event and %q in dto.EventView", i, cf.Name, vf.Name)
			continue
		}
		// The json tag is the wire name and R8.1's generator turns it into the property
		// name — so a tag that stops being the lower-cased field name renames the API.
		tag := strings.Split(vf.Tag.Get("json"), ",")[0]
		if tag != strings.ToLower(cf.Name) {
			t.Errorf("dto.EventView field %q has json tag %q, want %q", vf.Name, tag, strings.ToLower(cf.Name))
		}
		if _, ok := vf.Tag.Lookup("omitempty"); ok {
			t.Errorf("dto.EventView field %q has omitempty — dto/events.go's \"Why no field "+
				"carries omitempty\" rules every one of the seven present, including the empty ones", vf.Name)
		}
		if cf.Type.Kind() != vf.Type.Kind() {
			t.Errorf("field %q is %s in collector.Event and %s in dto.EventView — the "+
				"transcription may name a type differently (Class) but not change its kind",
				vf.Name, cf.Type, vf.Type)
		}
	}
}

// TestEventsRowJSONMatchesFixture is the cross-check only this package can make:
// the rows the handler emits are byte-identical to the fixture's rows. dto's test
// proves the struct marshals to the fixture; this proves the *route* serves them —
// a handler that built its own response map, dropped one of the seven, or reordered
// the fields fails here and nowhere else.
func TestEventsRowJSONMatchesFixture(t *testing.T) {
	rows := loadEventFixture(t)
	env := getEvents(t, newEventsServer(t, &stubEvents{rows: rows}), EventsPath)

	if len(env.Data) != len(rows) {
		t.Fatalf("served %d rows, fixture has %d", len(env.Data), len(rows))
	}
	// Compare as a set keyed by the row identity: the handler sorts, the file does
	// not, and pairing by index would test the sort rather than the projection.
	byID := map[string]dto.EventView{}
	for _, r := range env.Data {
		byID[eventIdentity(r)] = r
	}
	for _, want := range rows {
		got, ok := byID[eventIdentity(want)]
		if !ok {
			t.Errorf("row %s/%s missing from the response", want.Class, want.At.Format(time.RFC3339))
			continue
		}
		if d := canonical(t, got); d != canonical(t, want) {
			t.Errorf("row %s/%s differs from the fixture:\n%s",
				want.Class, want.At.Format(time.RFC3339), d)
		}
	}
}

// TestEventsDefaultSourceIsAnEmptyPage covers the state the route ships in today:
// no store assigned (internal/store has no Events method — events.go's header
// records the measurement), so the empty source answers. The three meta fields have
// to agree with each other (dto.Meta's own invariant) — `data: []`, total 0,
// truncated false — because an empty `data` beside a non-zero total is the bug D18
// exists to prevent.
func TestEventsDefaultSourceIsAnEmptyPage(t *testing.T) {
	s := New(Config{Listen: "127.0.0.1:0"})
	s.readiness.SetListening(true)

	rec := do(t, s, http.MethodGet, EventsPath)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200\nbody: %s", EventsPath, rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"data":[]`) {
		t.Errorf("body = %s, want `data` to be [] (not null) — R8.4's envelope always emits an array", body)
	}
	var env EventsEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v\nbody: %s", err, body)
	}
	if env.Meta.Total != 0 || env.Meta.Truncated {
		t.Errorf("meta = %+v, want total 0 and truncated false for an empty store", env.Meta)
	}
	if strings.Contains(body, "nextCursor") {
		t.Errorf("body carries a nextCursor for an empty page: %s", body)
	}
}

// TestEventsPassesTheParsedQueryToTheSource is the reason the stub records its
// argument. A handler that parsed the query string, validated it, and then asked
// the source for *everything* would pass every other test in this file. Only the
// argument proves the parse is wired to the read — and for this route it is the
// only thing that proves the store receives the scope at all, since EventView
// carries no namespace or cluster of its own.
func TestEventsPassesTheParsedQueryToTheSource(t *testing.T) {
	st := &stubEvents{rows: loadEventFixture(t)}
	s := newEventsServer(t, st)

	const when = "2026-11-20T09:12:00Z"
	env := getEvents(t, s, EventsPath+
		"?namespace=postgres&cluster=pgs-db&db=app"+
		"&sort=-class&limit=1&from="+when+"&to="+when)

	want := ListQuery{
		Namespace: "postgres",
		Cluster:   "pgs-db",
		DB:        "app",
		Sort:      "class",
		Desc:      true,
		Limit:     1,
		From:      time.Date(2026, 11, 20, 9, 12, 0, 0, time.UTC),
		To:        time.Date(2026, 11, 20, 9, 12, 0, 0, time.UTC),
	}
	if st.called != 1 {
		t.Fatalf("source called %d times, want 1", st.called)
	}
	// cursor is unexported and empty here (no cursor in the request), so a struct
	// comparison covers every field including it.
	if st.last != want {
		t.Errorf("source got %+v\n           want %+v", st.last, want)
	}
	// The limit was honoured by the pager, not just parsed: one row back, five
	// still matching. This is also the assertion that the source did not honour
	// `limit` itself — a source that returned one row would report total 1
	// (R8.10's D18 rule, spelled out in EventsSource's doc).
	if len(env.Data) != 1 {
		t.Errorf("data has %d rows, want 1 (limit=1)", len(env.Data))
	}
	if env.Meta.Total != len(st.rows) {
		t.Errorf("meta.total = %d, want %d — the limit cuts the page, not the count",
			env.Meta.Total, len(st.rows))
	}
}

// ---------------------------------------------------------------------------
// readiness and source failure (R8.7, R8.5, R10.12)
// ---------------------------------------------------------------------------

// TestEventsNotReady is R8.7's rule applied to this route: 503 NotReady, not a 200
// whose empty `data` looks like a fleet that has produced no events. R10.12 is the
// reason the distinction is a requirement rather than a nicety — an empty state and
// an unavailable state that render the same are the bug its title names.
func TestEventsNotReady(t *testing.T) {
	s := New(Config{Listen: "127.0.0.1:0", Events: &stubEvents{rows: loadEventFixture(t)}})
	rec := do(t, s, http.MethodGet, EventsPath)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET %s before start = %d, want 503", EventsPath, rec.Code)
	}
	var body dto.ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Error.Code != dto.ErrNotReady {
		t.Errorf("error code = %q, want %q", body.Error.Code, dto.ErrNotReady)
	}
	// The ordering half: a not-ready server must not read the source at all. The
	// parse runs first (TestEventsQueryValidation pins that), readiness second, and
	// the read last.
	if s.cfg.Events.(*stubEvents).called != 0 {
		t.Errorf("source was read %d times while not ready, want 0", s.cfg.Events.(*stubEvents).called)
	}
}

// TestEventsSourceErrorIsUnavailable is R10.12's `unavailable` state on the server
// side, and R8.5's Unavailable code: the store's failure mode, with the underlying
// error carried in the message so an operator sees *why* — the clusters and tags
// handlers' rule, applied to the route that has no store yet.
func TestEventsSourceErrorIsUnavailable(t *testing.T) {
	boom := errors.New("sqlite: no such table: events")
	st := &stubEvents{err: boom}
	rec := do(t, newEventsServer(t, st), http.MethodGet, EventsPath)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET %s = %d, want 503\nbody: %s", EventsPath, rec.Code, rec.Body.String())
	}
	var body dto.ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Error.Code != dto.ErrUnavailable {
		t.Errorf("error code = %q, want %q", body.Error.Code, dto.ErrUnavailable)
	}
	if !strings.Contains(body.Error.Message, boom.Error()) {
		t.Errorf("message %q does not carry the source error %q", body.Error.Message, boom)
	}
}

// ---------------------------------------------------------------------------
// parameter validation
// ---------------------------------------------------------------------------

// TestEventsQueryValidation is R8.4's parameter set for this route. The messages
// are the ones openapi.yaml documents, so the documented and the emitted bodies
// agree, and the supported-sort list in the message is generated from the route's
// real vocabulary — which makes this the test that fails if a sort key is added to
// the const block without being added to the document.
func TestEventsQueryValidation(t *testing.T) {
	const sorts = "at, class, reason, subject, detail"

	tests := []struct {
		target string
		want   string
	}{
		{EventsPath + "?limit=0", "invalid limit: 0 is below the minimum of 1"},
		{EventsPath + "?limit=5000", "invalid limit: 5000 exceeds the maximum of 500"},
		{EventsPath + "?limit=abc", `invalid limit: "abc" is not an integer`},
		{EventsPath + "?sort=bogus", `invalid sort: "bogus" (supported: ` + sorts + `; prefix "-" for descending)`},
		{EventsPath + "?sort=-bogus", `invalid sort: "-bogus" (supported: ` + sorts + `; prefix "-" for descending)`},
		{EventsPath + "?from=yesterday", `invalid from: "yesterday" is not RFC 3339`},
		{EventsPath + "?to=2026-13-40", `invalid to: "2026-13-40" is not RFC 3339`},
		{EventsPath + "?cursor=not-a-cursor", `invalid cursor: "not-a-cursor" is not a pgsi cursor`},
	}
	st := &stubEvents{rows: loadEventFixture(t)}
	s := newEventsServer(t, st)
	for _, tt := range tests {
		rec := do(t, s, http.MethodGet, tt.target)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s = %d, want 400\nbody: %s", tt.target, rec.Code, rec.Body.String())
			continue
		}
		var body dto.ErrorBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Errorf("GET %s: decode: %v", tt.target, err)
			continue
		}
		if body.Error.Code != dto.ErrInvalidRequest || body.Error.Message != tt.want {
			t.Errorf("GET %s\n got %+v\nwant InvalidRequest %q", tt.target, body.Error, tt.want)
		}
	}
	// The ordering guarantee: a malformed request on a *ready* server must not reach
	// the source either. Answering 400 requires the parse to run first.
	if st.called != 0 {
		t.Errorf("source was read %d times for eight malformed requests, want 0", st.called)
	}
}

// TestEventsQueryAccepts is the other half: the values that must not be rejected.
// Every declared sort key parses, the route takes all eight shared parameters with
// none inlined as required, and the default sort is the documented one.
func TestEventsQueryAccepts(t *testing.T) {
	q, err := parseEventsQuery(url.Values{})
	if err != nil {
		t.Fatalf("empty query string: %v", err)
	}
	// R5.9 asks for a timeline, and a timeline whose first row is the oldest event
	// answers "what just happened" backwards — which is why DefaultDesc is true
	// here rather than the parser's default false.
	if q.Sort != SortAt || !q.Desc {
		t.Errorf("default sort = %q desc=%v, want %q desc=true (R5.9's newest-first timeline)",
			q.Sort, q.Desc, SortAt)
	}
	if q.Limit != DefaultLimit {
		t.Errorf("default limit = %d, want %d (R8.4's shared default)", q.Limit, DefaultLimit)
	}

	// Every declared key parses, and every one of them has a case in eventSortKey.
	// The second half is the reason the const set is exhaustive rather than curated:
	// a key the parser accepts but the switch omits silently pages by the identity
	// while claiming to sort by the key.
	rows := loadEventFixture(t)
	row := rows[0]
	for _, key := range eventsListQuerySpec.Sorts {
		got, err := parseEventsQuery(url.Values{"sort": {key}})
		if err != nil {
			t.Errorf("sort=%q rejected: %v", key, err)
			continue
		}
		if got.Sort != key || got.Desc {
			t.Errorf("sort=%q parsed as %+v, want Sort=%q Desc=false", key, got, key)
		}
		if k := eventSortKey(row, key); key != SortClass && k == eventIdentity(row)+"|"+eventIdentity(row) {
			t.Errorf("eventSortKey(_, %q) = %q, the no-case rendering — the switch has no case "+
				"for it, so the route would page by the whole row while claiming to sort by it", key, k)
		}
	}
}

// ---------------------------------------------------------------------------
// paging and sorting
// ---------------------------------------------------------------------------

// TestEventsPagination walks every cursor and requires every row exactly once. The
// expectation is written out rather than computed from sortEvents: a test that
// derives its expectation by calling the function under test can only fail on a
// crash.
func TestEventsPagination(t *testing.T) {
	rows := loadEventFixture(t)
	st := &stubEvents{rows: rows}
	s := newEventsServer(t, st)

	// Order is `at` descending (the route's default): 09:11:42, 09:08:03, 09:04:11,
	// 09:02:58, 08:57:20. The classes are unique across the fixture, so naming rows
	// by class is a readable expectation that still identifies each one.
	want := []string{"backup", "fencing", "k8s-event", "promotion", "phase-transition"}

	// Every page carries limit=2, including the first: a walk that requests the
	// first page without a limit gets all five rows and then a single page that
	// happens to look like a correct walk.
	target := EventsPath + "?limit=2"
	var got []string
	pages := 0
	for {
		env := getEvents(t, s, target)
		pages++
		if pages > 10 {
			t.Fatalf("walked %d pages without terminating; cursor loop is not converging", pages)
		}
		if env.Meta.Total != len(rows) {
			t.Fatalf("page %d: meta.total = %d, want %d (the count is pre-cut)", pages, env.Meta.Total, len(rows))
		}
		wantSize := 2
		if remaining := len(rows) - (pages-1)*2; remaining < wantSize {
			wantSize = remaining
		}
		if len(env.Data) != wantSize {
			t.Fatalf("page %d: %d rows, want %d", pages, len(env.Data), wantSize)
		}
		for _, r := range env.Data {
			got = append(got, r.Class)
		}
		if env.Meta.NextCursor == "" {
			if env.Meta.Truncated {
				t.Errorf("page %d: truncated=true but nextCursor is empty", pages)
			}
			break
		}
		if !env.Meta.Truncated {
			t.Errorf("page %d: nextCursor set but truncated=false", pages)
		}
		target = EventsPath + "?limit=2&cursor=" + url.QueryEscape(env.Meta.NextCursor)
	}

	if pages != 3 {
		t.Errorf("walked %d pages, want 3 (5 rows at limit=2)", pages)
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("walked order != the documented order\ngot:\n  %s\nwant:\n  %s",
			strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// TestEventsSortKeys pins the row that sorts first, ascending and descending, for
// every key the route declares — all five, which is what makes it a check on the
// switch's coverage rather than a spot check. The expectations are written out
// rather than computed, and two of the ten cells are the cases a reader
// mispredicts:
//
//   - `subject` ascending starts at the k8s-event row, not the backup row. The key
//     is primary + "|" + identity, and '|' (ASCII 124) outranks '-' (45), so
//     "pgs-db-2|…" sorts *before* "pgs-db|…" — the shared pager's format, not this
//     route's, and the same surprise tags_test.go documents for its own rows.
//   - `subject` descending starts at the phase-transition row, whose subject is
//     empty. An empty primary is "|" + identity, which outranks every non-empty
//     value, so the empty subject sorts last ascending and first descending.
//
// The `at` row is the one this route exists to get right: it is the assertion that
// fails if eventTimeKey ever becomes the RFC3339 string (see the header).
func TestEventsSortKeys(t *testing.T) {
	tests := []struct {
		key      string
		wantAsc  string // class of the first row ascending
		wantDesc string // …descending
	}{
		{SortClass, "backup", "promotion"},             // backup < fencing < k8s-event < phase-transition < promotion
		{SortAt, "phase-transition", "backup"},         // 08:57:20 … 09:11:42
		{SortReason, "backup", "fencing"},              // BackupSucceeded < ClusterHealthy < RoleChanged < StartReplica < Unfence
		{SortSubject, "k8s-event", "phase-transition"}, /* see header: the pgs-db-2 pair, and the empty subject */
		{SortDetail, "backup", "promotion"},
	}
	for _, tt := range tests {
		for _, desc := range []bool{false, true} {
			rows := loadEventFixture(t)
			sortEvents(rows, tt.key, desc)
			want := tt.wantAsc
			if desc {
				want = tt.wantDesc
			}
			if len(rows) == 0 {
				t.Fatalf("sortEvents(%q) returned no rows", tt.key)
			}
			if rows[0].Class != want {
				t.Errorf("sort=%q desc=%v: first row is %s, want %s", tt.key, desc, rows[0].Class, want)
			}
			// The tiebreaker rule: sorting twice must produce an identical order,
			// which is what stops two rows with equal values swapping between pages
			// (sort.Slice is not stable without a total order). The subject key is
			// the live case here — two rows share "pgs-db-2".
			again := loadEventFixture(t)
			sortEvents(again, tt.key, desc)
			if canonical(t, again) != canonical(t, rows) {
				t.Errorf("sort=%q desc=%v is not deterministic across two calls", tt.key, desc)
			}
		}
	}
}

// ---------------------------------------------------------------------------
// document pairing (R14.7)
// ---------------------------------------------------------------------------

// TestEventsRouteIsDocumented is the R14.7 pairing: the path must be under `paths`
// with x-status implemented and $ref the envelope the handler serves, and it must
// be gone from x-planned-paths. A route in code and absent from the doc is a
// defect, and so is one in both lists — the two lists are disjoint by construction
// (R8.1b), which is why landing this route deletes its manifest entry rather than
// marking it.
func TestEventsRouteIsDocumented(t *testing.T) {
	raw, err := openapi.OpenAPIDocument()
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	const key = "  " + EventsPath + ":\n"
	pathsAt := strings.Index(doc, "\npaths:\n")
	plannedAt := strings.Index(doc, "\nx-planned-paths:\n")
	if pathsAt < 0 || plannedAt < 0 {
		t.Fatal("document has no paths: or x-planned-paths: section")
	}
	paths, planned := doc[pathsAt:plannedAt], doc[plannedAt:]

	if at := strings.Index(paths, key); at < 0 {
		t.Fatalf("%s is not under paths: — the handler is registered, so R14.7 requires it documented",
			EventsPath)
	} else {
		item := paths[at:]
		if next := strings.Index(item[2:], "\n  /"); next >= 0 {
			item = item[:next+2]
		}
		if !strings.Contains(item, "x-status: implemented") {
			t.Errorf("%s has no `x-status: implemented`", EventsPath)
		}
		// The 200 body must be the envelope the handler serves. EventsEnvelope is an
		// alias over dto.Envelope[dto.EventView], so the name the doc refs and the
		// name Go declares cannot drift silently — the R16.8 argument, applied to the
		// response type.
		if !strings.Contains(item, "$ref: '#/components/schemas/EventsEnvelope'") {
			t.Errorf("%s's responses do not $ref EventsEnvelope", EventsPath)
		}
	}
	// The manifest lists routes that are *not* in code. The entry was deleted rather
	// than marked when the route landed (the rule the earlier promotions state), so
	// the check is over the `- ` lines, which is what scripts/check-openapi.py treats
	// as the list's contents — a prose note naming the route is expected and carries
	// no route.
	for _, line := range strings.Split(planned, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		fields := strings.Fields(line[2:])
		if len(fields) > 0 && fields[0] == EventsPath {
			t.Errorf("%s is still listed in x-planned-paths: it is in code now, "+
				"and `paths` and x-planned-paths must be disjoint (R14.7)", EventsPath)
		}
	}
}
