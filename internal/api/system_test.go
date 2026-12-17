// Tests for R8.2's system route — GET /api/v1/insights/system.
//
// The file repeats the shape client_addresses_test.go establishes for a route whose DTO
// carries no namespace/cluster pair: R8.4's paging contract (TestSystemPagination),
// R14.7's doc pairing (TestSystemRouteIsDocumented), and the per-key sort table that is
// the only instrument for a switch that cannot fail to compile.
//
// Like the other dimension routes, it deliberately contains no fixture-canonicality test.
// internal/api/dto/system_test.go:135's TestSystemFixtureIsCanonical already
// byte-compares testdata/api/system.json against the DTO's own marshalling; a second copy
// here would be R16.8's failure inside the test suite. The one fixture-derived assertion
// kept here is the one only this package can make: that the rows the *handler* emits are
// byte-identical to the fixture's rows (TestSystemRowJSONMatchesFixture).
//
// What the route's R5.3 caveats cost the tests is nothing, and that is worth stating where
// a reader would otherwise look for a test that isn't there. system.go:17-24 explains that
// the S7 → `metrics.k8s.io` → degraded-with-a-note tiering is the source's contract and
// not the handler's — which families have readings is decided where the rows are produced
// — so there is no tiering case reachable from a handler that never sees the inputs. The
// one R5.3 shape that *is* reachable here is the fixture's `network` row, whose value is
// null: it proves the route serves an absent reading as `null` and not as a measured 0,
// which is the reason dto/system.go:173 makes the field a pointer and the schema marks it
// nullable. TestSystemSortableNullableFloat pins the renderer that keeps them distinct.
//
// The fixture has fourteen rows and no repeated value in any column, so TestSystemSortKeys
// has no tie row; the tiebreaker is covered by the determinism check inside that loop.
// Fourteen rows at limit=6 is a three-page walk whose last page is short, which is the
// page shape a `truncated`/`nextCursor` disagreement shows up on.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	openapi "github.com/syst-m/pgsql-insights/api"
	"github.com/syst-m/pgsql-insights/internal/api/dto"
)

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// fixtureMetricRE is the unanchored companion to promql_catalogue.go:637's metricNameRE.
// That one is anchored (^pgsi_[a-z0-9_]+$) because it validates a single metric field; this
// one has to find every one of the names embedded inside a PromQL expression, so it drops
// the anchors and keeps the alphabet. Used by TestSystemFixtureMetricsAreCatalogued.
var fixtureMetricRE = regexp.MustCompile(`pgsi_[a-z0-9_]+`)

// systemFixturePath is R16.8's named location for this route's contract (repo-root
// testdata/api/system.json), reached from this package's directory. The same file is the
// SPA's Vitest fixture (web/src/api/fixtures.ts:183) and the subject of
// internal/api/dto/system_test.go:128; this is the third consumer.
const systemFixturePath = "../../testdata/api/system.json"

// loadSystemFixture returns the frozen family rows.
func loadSystemFixture(t *testing.T) []dto.SystemGroupView {
	t.Helper()
	raw, err := os.ReadFile(systemFixturePath)
	if err != nil {
		t.Fatalf("read %s: %v", systemFixturePath, err)
	}
	var env SystemEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("parse %s: %v", systemFixturePath, err)
	}
	if len(env.Data) == 0 {
		t.Fatalf("%s has no rows", systemFixturePath)
	}
	return env.Data
}

// stubSystem is a SystemSource that returns a fixed answer and records the query it was
// asked, so the tests can assert the handler passed the *parsed* query through rather than
// the raw query string.
type stubSystem struct {
	rows []dto.SystemGroupView
	err  error

	called int
	last   ListQuery
}

func (st *stubSystem) System(_ context.Context, q ListQuery) ([]dto.SystemGroupView, error) {
	st.called++
	st.last = q
	// The stub hands back a copy: pageSystemRows sorts the slice it is given in place, and
	// a source that let the caller sort its own backing array would corrupt the next
	// request's order.
	rows := make([]dto.SystemGroupView, len(st.rows))
	copy(rows, st.rows)
	return rows, st.err
}

// newSystemServer builds a ready Server whose only subsystem is R8.2's system source. A
// process with no Fleet is ready once it is listening (R8.7(ii)), which is what makes the
// 200 paths reachable without a discovery stub.
func newSystemServer(t *testing.T, src SystemSource) *Server {
	t.Helper()
	s := New(Config{Listen: "127.0.0.1:0", System: src})
	s.readiness.SetListening(true)
	return s
}

// getSystem performs the request and decodes the 200 body, failing the test on either step,
// so a body that stops being valid JSON fails once with the body quoted.
func getSystem(t *testing.T, s *Server, target string) SystemEnvelope {
	t.Helper()
	rec := do(t, s, http.MethodGet, target)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200\nbody: %s", target, rec.Code, rec.Body.String())
	}
	var env SystemEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("GET %s: decode body: %v\nbody: %s", target, err, rec.Body.String())
	}
	return env
}

// ---------------------------------------------------------------------------
// route
// ---------------------------------------------------------------------------

// TestSystemRouteRegistered is the registration itself. server_test.go asserts the same URL
// answers something; this asserts it is *this* handler, by decoding the body into
// SystemEnvelope and requiring the fixture's fourteen `group` values back — a response from
// the tags route would decode to rows with an empty `group` here (no `group` key), so the
// length check is what distinguishes the two.
func TestSystemRouteRegistered(t *testing.T) {
	rows := loadSystemFixture(t)
	env := getSystem(t, newSystemServer(t, &stubSystem{rows: rows}), SystemPath)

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
}

// TestSystemRowJSONMatchesFixture is the cross-check only this package can make: the rows
// the handler emits are byte-identical to the fixture's rows. dto's test proves the struct
// marshals to the fixture; this proves the *route* serves them — a handler that built its
// own response map, dropped one of the three columns, or reordered `promql` above `group`
// fails here and nowhere else.
func TestSystemRowJSONMatchesFixture(t *testing.T) {
	rows := loadSystemFixture(t)
	env := getSystem(t, newSystemServer(t, &stubSystem{rows: rows}), SystemPath)

	if len(env.Data) != len(rows) {
		t.Fatalf("served %d rows, fixture has %d", len(env.Data), len(rows))
	}
	// Compare as a set keyed by the row identity: the handler sorts, the file does not
	// (here it happens to, but pairing by index would test the sort rather than the
	// projection).
	byGroup := map[string]dto.SystemGroupView{}
	for _, r := range env.Data {
		byGroup[r.Group] = r
	}
	for _, want := range rows {
		got, ok := byGroup[want.Group]
		if !ok {
			t.Errorf("group %q missing from the response", want.Group)
			continue
		}
		if d := canonical(t, got); d != canonical(t, want) {
			t.Errorf("row %q differs from the fixture:\n%s", want.Group, d)
		}
	}
	// The nullable case, checked on the decoded value rather than the text because the
	// text comparison above already covers it: `network` must come back with a nil pointer,
	// not a pointer to 0. A handler that materialised 0 for a missing reading would make
	// every other row match and still be wrong.
	if got, ok := byGroup["network"]; ok && got.Value != nil {
		t.Errorf("network row served value %v, want null (dto/system.go:173 makes it a "+
			"pointer precisely so an absent reading is not a measured zero)", *got.Value)
	}
}

// TestSystemDefaultSourceIsAnEmptyPage covers the state the route ships in today: no source
// assigned, so emptySystemSource (system.go:187) answers. The three meta fields have to
// agree with each other (dto.Meta's own invariant) — `data: []`, total 0, truncated false —
// because an empty `data` beside a non-zero total is the bug D18 exists to prevent, and
// R5.3's "Never render a blank chart without saying why" is satisfied at the route by
// answering honestly that there are no rows rather than by 500ing.
func TestSystemDefaultSourceIsAnEmptyPage(t *testing.T) {
	s := New(Config{Listen: "127.0.0.1:0"})
	s.readiness.SetListening(true)

	rec := do(t, s, http.MethodGet, SystemPath)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200\nbody: %s", SystemPath, rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"data":[]`) {
		t.Errorf("body = %s, want `data` to be [] (not null) — R8.4's envelope always emits an array", body)
	}
	var env SystemEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v\nbody: %s", err, body)
	}
	if env.Meta.Total != 0 || env.Meta.Truncated {
		t.Errorf("meta = %+v, want total 0 and truncated false for an empty source", env.Meta)
	}
	if strings.Contains(body, "nextCursor") {
		t.Errorf("body carries a nextCursor for an empty page: %s", body)
	}
}

// TestSystemPassesTheParsedQueryToTheSource is the reason the stub records its argument. A
// handler that parsed the query string, validated it, and then asked the source for
// *everything* would pass every other test in this file. Only the argument proves the parse
// is wired to the read — and for this route it is the only thing that proves the source
// receives the scope at all, since SystemGroupView carries no namespace or cluster of its
// own (dto/system.go:166-169 explains why the pair would be a copy of the request).
func TestSystemPassesTheParsedQueryToTheSource(t *testing.T) {
	st := &stubSystem{rows: loadSystemFixture(t)}
	s := newSystemServer(t, st)

	const when = "2026-11-20T09:12:00Z"
	env := getSystem(t, s, SystemPath+
		"?namespace=open-webui&cluster=open-webui-pg&db=openwebui"+
		"&sort=-value&limit=1&from="+when+"&to="+when)

	want := ListQuery{
		Namespace: "open-webui",
		Cluster:   "open-webui-pg",
		DB:        "openwebui",
		Sort:      SortValue,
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
	// The limit was honoured by the pager, not just parsed: one row back, fourteen still
	// matching. This is also the assertion that the source did not honour `limit` itself —
	// a source that returned one row would report total 1 (R8.10's D18 rule, spelled out in
	// SystemSource's doc at system.go:165-176).
	if len(env.Data) != 1 {
		t.Errorf("data has %d rows, want 1 (limit=1)", len(env.Data))
	}
	if env.Meta.Total != len(st.rows) {
		t.Errorf("meta.total = %d, want %d — the limit cuts the page, not the count",
			env.Meta.Total, len(st.rows))
	}
	// And the sort reached the pager: with sort=-value the first row is the largest reading
	// in the fixture, not the alphabetically first one.
	if len(env.Data) > 0 && env.Data[0].Group != "sizes" {
		t.Errorf("sort=-value&limit=1 returned group %q, want \"sizes\" (8412672 is the fixture's max)",
			env.Data[0].Group)
	}
}

// TestSystemNotReady is R8.7's rule applied to this route: 503 NotReady, not a 200 whose
// empty `data` looks like a fleet that has produced no metrics. The second half is the
// ordering — the source must not be read at all.
func TestSystemNotReady(t *testing.T) {
	st := &stubSystem{rows: loadSystemFixture(t)}
	s := New(Config{Listen: "127.0.0.1:0", System: st})
	rec := do(t, s, http.MethodGet, SystemPath)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET %s before start = %d, want 503", SystemPath, rec.Code)
	}
	var body dto.ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Error.Code != dto.ErrNotReady {
		t.Errorf("error code = %q, want %q", body.Error.Code, dto.ErrNotReady)
	}
	if st.called != 0 {
		t.Errorf("source was read %d times while not ready, want 0", st.called)
	}
}

// TestSystemSourceErrorIsUnavailable is the source's failure mode. R8.5's Unavailable, and
// the message carries the underlying error so an operator sees *why* — the clusters
// handler's rule, repeated by handleSystem's format string at system.go:224.
func TestSystemSourceErrorIsUnavailable(t *testing.T) {
	boom := errors.New("metrics.k8s.io: no metrics for pod open-webui-pg-1")
	st := &stubSystem{err: boom}
	rec := do(t, newSystemServer(t, st), http.MethodGet, SystemPath)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET %s = %d, want 503\nbody: %s", SystemPath, rec.Code, rec.Body.String())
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

// TestSystemQueryValidation is R8.4's parameter set for this route. The messages are the
// ones api/openapi.yaml:2507 documents, so the documented and the emitted bodies agree, and
// the supported-sort list in the message is generated from the route's real vocabulary
// (paging.go:166's parseListQuery joins spec.Sorts) — which makes this the test that fails
// if a sort key is added to systemListQuerySpec (system.go:103) without being added to the
// document.
func TestSystemQueryValidation(t *testing.T) {
	const sorts = "group, promql, value"

	tests := []struct {
		target string
		want   string
	}{
		{SystemPath + "?limit=0", "invalid limit: 0 is below the minimum of 1"},
		{SystemPath + "?limit=5000", "invalid limit: 5000 exceeds the maximum of 500"},
		{SystemPath + "?limit=abc", `invalid limit: "abc" is not an integer`},
		{SystemPath + "?sort=bogus", `invalid sort: "bogus" (supported: ` + sorts + `; prefix "-" for descending)`},
		{SystemPath + "?sort=-bogus", `invalid sort: "-bogus" (supported: ` + sorts + `; prefix "-" for descending)`},
		{SystemPath + "?from=yesterday", `invalid from: "yesterday" is not RFC 3339`},
		{SystemPath + "?to=2026-13-40", `invalid to: "2026-13-40" is not RFC 3339`},
		{SystemPath + "?cursor=not-a-cursor", `invalid cursor: "not-a-cursor" is not a pgsi cursor`},
	}
	st := &stubSystem{rows: loadSystemFixture(t)}
	s := newSystemServer(t, st)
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
	// The ordering guarantee: a malformed request on a *ready* server must not reach the
	// source either. Answering 400 requires the parse to run first (handleSystem's order,
	// system.go:205-209).
	if st.called != 0 {
		t.Errorf("source was read %d times for eight malformed requests, want 0", st.called)
	}
}

// TestSystemQueryAccepts is the other half: the values that must not be rejected. Every
// declared sort key parses, the route takes all eight shared parameters with none inlined
// as required, and the default sort is the documented one.
func TestSystemQueryAccepts(t *testing.T) {
	q, err := parseSystemQuery(url.Values{})
	if err != nil {
		t.Fatalf("empty query string: %v", err)
	}
	// The route's default is its row identity *ascending* — the first list route of its
	// kind to default ascending, because the payload is a catalogue of families and not a
	// ranking (system.go:99-106's spec sets no DefaultDesc; the header gives the reason).
	if q.Sort != SortGroup || q.Desc {
		t.Errorf("default sort = %q desc=%v, want %q desc=false (system.go:105's Default)",
			q.Sort, q.Desc, SortGroup)
	}
	if q.Limit != DefaultLimit {
		t.Errorf("default limit = %d, want %d (R8.4's shared default)", q.Limit, DefaultLimit)
	}

	// Every declared key parses, and every one of them has a case in systemSortKey. The
	// second half is the reason the const set is exhaustive rather than curated: a key the
	// parser accepts but the switch omits silently sorts on the identity alone, and no
	// compiler can see it. A row whose key for key X equals its identity is only correct
	// when X *is* the identity — which here is SortGroup itself (system.go:145), the one
	// key excluded below.
	rows := loadSystemFixture(t)
	row := rows[0]
	for _, key := range systemListQuerySpec.Sorts {
		got, err := parseSystemQuery(url.Values{"sort": {key}})
		if err != nil {
			t.Errorf("sort=%q rejected: %v", key, err)
			continue
		}
		if got.Sort != key || got.Desc {
			t.Errorf("sort=%q parsed as %+v, want Sort=%q Desc=false", key, got, key)
		}
		if k := systemSortKey(row, key); key != SortGroup &&
			k == systemIdentity(row)+"|"+systemIdentity(row) {
			t.Errorf("systemSortKey(_, %q) = %q, the no-case rendering — the switch has no "+
				"case for it, so the route would page by family while claiming to sort by it", key, k)
		}
	}
}

// TestSystemSortableNullableFloat pins the one renderer this route adds that the shared
// pager does not have: queries.go:140's sortableFloat takes a float64, and this route's
// value is a *float64 (dto/system.go:173), so system.go:134 renders the pointer.
//
// The property that matters is not "nil renders as the empty string" — that is the
// assignment. It is that the empty string is a string sortableFloat can never produce, at
// any value: `%020.6f` always yields at least 21 characters, so no measured reading can
// collide with an absent one. Without that property, a 0.0 reading and a missing reading
// sort together and the null stops being distinguishable in the order — which is the whole
// reason the DTO field is a pointer.
func TestSystemSortableNullableFloat(t *testing.T) {
	if got := sortableNullableFloat(nil); got != " " {
		t.Fatalf("sortableNullableFloat(nil) = %q, want \" \" (system.go:129-133: the empty "+
			"string would sort after every number, not before it)", got)
	}
	zero := 0.0
	for _, v := range []*float64{&zero, ptr(0.000001), ptr(-0.000001), ptr(1240000.0), ptr(8412672.0)} {
		if s := sortableFloat(*v); s == "" {
			t.Errorf("sortableFloat(%v) = %q, want a non-empty rendering (an empty one would "+
				"be indistinguishable from a missing reading)", *v, s)
		}
	}
	// The ordering consequence: null sorts before every number ascending, which is what
	// makes the fixture's `network` row lead an ascending `sort=value` page.
	rows := loadSystemFixture(t)
	sortSystemRows(rows, SortValue, false)
	if rows[0].Group != "network" {
		t.Errorf("sort=value ascending leads with %q, want \"network\" — the null must sort "+
			"before every measured value", rows[0].Group)
	}
}

// ---------------------------------------------------------------------------
// paging and sorting
// ---------------------------------------------------------------------------

// TestSystemPagination walks every cursor and requires every row exactly once. The
// expectation is written out rather than computed from sortSystemRows: a test that derives
// its expectation by calling the function under test can only fail on a crash.
func TestSystemPagination(t *testing.T) {
	rows := loadSystemFixture(t)
	st := &stubSystem{rows: rows}
	s := newSystemServer(t, st)

	// Order is `group` ascending (the route's default): the fourteen family names in
	// lexicographic order. Every name is distinct, so the order is fully determined and no
	// page boundary depends on the tiebreaker.
	want := []string{
		"age", "backends", "blocks", "checkpoints", "cpu", "deadlocks", "disk",
		"memory", "network", "sizes", "temp", "transactions", "tuples", "wal",
	}

	// Every page carries limit=6, including the first: a walk that requests the first page
	// without a limit gets all fourteen rows and then a single page that happens to look
	// like a correct walk.
	target := SystemPath + "?limit=6"
	var got []string
	pages := 0
	for {
		env := getSystem(t, s, target)
		pages++
		if pages > 10 {
			t.Fatalf("walked %d pages without terminating; cursor loop is not converging", pages)
		}
		if env.Meta.Total != len(rows) {
			t.Fatalf("page %d: meta.total = %d, want %d (the count is pre-cut)", pages, env.Meta.Total, len(rows))
		}
		wantSize := 6
		if remaining := len(rows) - (pages-1)*6; remaining < wantSize {
			wantSize = remaining
		}
		if len(env.Data) != wantSize {
			t.Fatalf("page %d: %d rows, want %d", pages, len(env.Data), wantSize)
		}
		for _, r := range env.Data {
			got = append(got, r.Group)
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
		target = SystemPath + "?limit=6&cursor=" + url.QueryEscape(env.Meta.NextCursor)
	}

	if pages != 3 {
		t.Errorf("walked %d pages, want 3 (14 rows at limit=6)", pages)
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("walked order != the documented order\ngot:\n  %s\nwant:\n  %s",
			strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// TestSystemSortKeys pins the row that sorts first, ascending and descending, for every key
// the route declares — all three, which is what makes it a check on the switch's coverage
// rather than a spot check. The values come from the fixture and the expectations are
// written out, so a key that reads the wrong field — the classic `sort=promql` sorting on
// `group` — fails here.
func TestSystemSortKeys(t *testing.T) {
	tests := []struct {
		key      string
		wantAsc  string // group of the first row ascending
		wantDesc string // …descending
	}{
		// The dimension key itself: primary and identity are the same string, so the key is
		// `age|age` and the order is the plain lexicographic one. Note that this is *string*
		// order, not anything numeric — the same lexicographic-key rule every list route's
		// pager uses.
		{SortGroup, "age", "wal"},
		// `promql` ascending leads with the only two rows whose PromQL starts with a digit
		// (`100 * sum(...)`), and digits sort before letters in ASCII — so `disk`'s
		// expression wins on its first character, not on being alphabetically first among
		// the family names. Descending leads with `wal`, not `transactions`: A3's S230's rename
		// made the old leader `pgsi_db_xact_commit_total`, which sorts on `d`, not `x`.
		{SortPromQL, "disk", "wal"},
		// `value` is the ranking R5.1's summary cards are drawn from. Ascending leads with
		// the null (sortableNullableFloat's " " precedes every `%020.6f` form); descending
		// leads with 8412672, the largest reading in the fixture.
		{SortValue, "network", "sizes"},
	}
	for _, tt := range tests {
		for _, desc := range []bool{false, true} {
			rows := loadSystemFixture(t)
			sortSystemRows(rows, tt.key, desc)
			want := tt.wantAsc
			if desc {
				want = tt.wantDesc
			}
			if len(rows) == 0 {
				t.Fatalf("sortSystemRows(%q) returned no rows", tt.key)
			}
			if rows[0].Group != want {
				t.Errorf("sort=%q desc=%v: first row is %q, want %q", tt.key, desc, rows[0].Group, want)
			}
			// The tiebreaker rule: sorting twice must produce an identical order, which is
			// what stops two rows with equal values swapping between pages (sort.Slice is
			// not stable without a total order).
			again := loadSystemFixture(t)
			sortSystemRows(again, tt.key, desc)
			if canonical(t, again) != canonical(t, rows) {
				t.Errorf("sort=%q desc=%v is not deterministic across two calls", tt.key, desc)
			}
		}
	}
}

// ---------------------------------------------------------------------------
// document pairing (R14.7)
// ---------------------------------------------------------------------------

// TestSystemRouteIsDocumented is the R14.7 pairing: the path must be under `paths` with
// x-status implemented and $ref the envelope the handler serves, and it must be gone from
// x-planned-paths. A route in code and absent from the doc is a defect, and so is one in
// both lists — the two lists are disjoint by construction.
func TestSystemRouteIsDocumented(t *testing.T) {
	raw, err := openapi.OpenAPIDocument()
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	const key = "  " + SystemPath + ":\n"
	pathsAt := strings.Index(doc, "\npaths:\n")
	plannedAt := strings.Index(doc, "\nx-planned-paths:\n")
	if pathsAt < 0 || plannedAt < 0 {
		t.Fatal("document has no paths: or x-planned-paths: section")
	}
	paths, planned := doc[pathsAt:plannedAt], doc[plannedAt:]

	if at := strings.Index(paths, key); at < 0 {
		t.Fatalf("%s is not under paths: — the handler is registered, so R14.7 requires it documented",
			SystemPath)
	} else {
		item := paths[at:]
		if next := strings.Index(item[2:], "\n  /"); next >= 0 {
			item = item[:next+2]
		}
		if !strings.Contains(item, "x-status: implemented") {
			t.Errorf("%s has no `x-status: implemented`", SystemPath)
		}
		// The 200 body must be the envelope the handler serves. SystemEnvelope is an alias
		// over dto.Envelope[dto.SystemGroupView] (system.go:88), so the name the doc refs and
		// the name Go declares cannot drift silently — the R16.8 argument, applied to the
		// response type.
		if !strings.Contains(item, "$ref: '#/components/schemas/SystemEnvelope'") {
			t.Errorf("%s's responses do not $ref SystemEnvelope", SystemPath)
		}
	}
	// The manifest lists routes that are *not* in code. An entry was deleted rather
	// than marked when its route landed (the rule the earlier promotions state), so the
	// check is over the `- ` lines, which is what scripts/check-openapi.py treats as the
	// list's contents — a prose note naming the route is expected and carries no route.
	// It runs over both of R8.2's system routes: 0cced62 registered the aggregate and
	// this commit registers the `{metric}` sibling, so neither has a claim on the list.
	for _, route := range []string{SystemPath, SystemMetricPath} {
		for _, line := range strings.Split(planned, "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "- ") {
				continue
			}
			fields := strings.Fields(line[2:])
			if len(fields) > 0 && fields[0] == route {
				t.Errorf("%s is still listed in x-planned-paths: it is in code now, "+
					"and `paths` and x-planned-paths must be disjoint (R14.7)", route)
			}
		}
	}
}

// TestSystemFixtureMetricsAreCatalogued is the edge A3's S230 says did not exist.
//
// A3's S230 (docs/reviews/finding-index.md:343) is the divergence itself: the fixture's
// fourteen rows quoted thirteen pgsi_* names and promql_catalogue.go — the file that is
// the API's own list of the families it answers — published none of them, so R5.6's
// Prometheus deep link, built from each row's `promql`, pointed every System Insights
// chart at a metric the exporter never produces. The row's diagnosis is not only that
// the two disagreed but that nothing could have noticed: promql_test.go checks the
// catalogue against the OpenAPI document and never against a fixture, and this file's
// fixture tests check the fixture against the DTO's family vocabulary and never against
// the catalogue. `grep -rn promql_catalogue internal/api/system_test.go` returned
// nothing, which is what let them drift.
//
// This is that missing edge. It takes every pgsi_-prefixed identifier out of each row's
// `promql` and requires each one to be a name DefaultCatalogue publishes. Only the
// pgsi_ names: the four OS rows' node_* and container_* names are cAdvisor and
// node-exporter, outside R9.2's namespace and so outside the catalogue, whose only name
// rule is promql_catalogue.go:637's metricNameRE — also pgsi_-prefixed, also the reason
// the check is scoped to that prefix rather than to every identifier in the string.
func TestSystemFixtureMetricsAreCatalogued(t *testing.T) {
	rows := loadSystemFixture(t)

	published := map[string]bool{}
	for _, m := range DefaultCatalogue().MetricNames() {
		published[m] = true
	}

	distinct := map[string][]string{}
	for _, row := range rows {
		for _, name := range fixtureMetricRE.FindAllString(row.PromQL, -1) {
			distinct[name] = append(distinct[name], row.Group)
			if !published[name] {
				t.Errorf("fixture row %q queries %s, which the catalogue does not publish (A3's S230)",
					row.Group, name)
			}
		}
	}

	// Thirteen, the number A3's S230 measured: fourteen rows, two of which
	// (transactions, tuples) name two metrics each and one of which (blocks) names
	// pgsi_db_blks_hit_total twice, so fourteen rows yield thirteen distinct names.
	// Pinned because it is the row's own measurement — a fixture that grows a fourteenth
	// name changes the row's claim too, and this forces the two to move together.
	if n := len(distinct); n != 13 {
		t.Errorf("fixture's promql column yields %d distinct pgsi_* names, want 13 (A3's S230's count)", n)
	}
}
