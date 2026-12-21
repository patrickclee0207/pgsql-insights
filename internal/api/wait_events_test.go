// Tests for R4.3's wait-event analysis — GET /api/v1/insights/wait-events.
//
// Two risks in this route, and the file is built around them rather than around
// line coverage:
//
//   - the *doc pairing*. R14.7 forbids a route in code the document does not list
//     and a documented route that 404s, and this path spent its life in
//     api/x-planned-paths.yaml under r8.2-catalogue. TestWaitEventsRouteIsDocumented
//     requires the path under `paths` with the WaitEventsResponse $ref *and*
//     requires it gone from the manifest, so the handler and the document cannot be
//     moved apart in different commits — which, for this route, is not a
//     hypothetical: the generator embeds the manifest's text into api/openapi.yaml,
//     so the deletion and the new entry are the same `make openapi` output.
//   - the *Action column on rows the route does not own*. R4.3's payload is the
//     rollup, and the rollup's cells carry pids; the rows those pids name are
//     `dto.SessionView`, the same struct R4.1 serves, and it has an `action` field
//     whose value comes from R12.8's gate on *this* server. The projection leaves
//     it empty (activity_source.go:616-623 says so for both projections it writes),
//     so a wait-events handler that forwarded its source verbatim would serve
//     `"action": ""` for a column the fixture spells "disabled".
//     TestWaitEventsActionColumnIsFilled is the only thing that catches it.
//
// The rest covers the four answers handleWaitEvents can give: 200 from a source
// with rows, 200 from the default empty source, 400 for each parameter failure
// (checked before readiness), and 503 for not-ready and for a source that errors.
// There is no 404 here — a cluster with nothing waiting is a cluster that exists —
// and the absence of a 404 row is itself the assertion, the way the sibling file
// documents its own.
//
// There is no fixture-canonicality test here for the same reason
// active_queries_test.go has none: dto/wait_events_test.go decodes
// testdata/api/wait-events.json, byte-compares it, and checks the bucket
// arithmetic against the rows (TestWaitEventBucketArithmeticMatchesRows); a second
// copy here would be R16.8's failure inside the test suite. What this file checks
// is that the *served* body is the fixture — the handler forwarding its source
// rather than re-spelling it.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	openapi "github.com/syst-m/pgsql-insights/api"
	"github.com/syst-m/pgsql-insights/internal/api/dto"
)

// waitEventsFixturePath is R4.3's fixture at the location R16.8 fixes
// (repo-root testdata/api/), reached from this package's directory the way
// activeQueriesFixturePath and queryPlansFixturePath are.
const waitEventsFixturePath = "../../testdata/api/wait-events.json"

// loadWaitEventsFixture reads the fixture as the response type the route serves.
// The handler overwrites `meta` on every request, so the fixture's meta is not
// asserted here — TestWaitEventsHandlerOwnsMeta covers it — but the buckets and
// the rows are, because those are what the handler forwards.
func loadWaitEventsFixture(t *testing.T) dto.WaitEventsResponse {
	t.Helper()
	raw, err := os.ReadFile(waitEventsFixturePath)
	if err != nil {
		t.Fatalf("read %s: %v", waitEventsFixturePath, err)
	}
	var v dto.WaitEventsResponse
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("parse %s: %v\n%s", waitEventsFixturePath, err, raw)
	}
	if len(v.Buckets) == 0 || len(v.Sessions) == 0 {
		t.Fatalf("%s has no buckets or no sessions", waitEventsFixturePath)
	}
	return v
}

// stubWaitEvents is a WaitEventsSource with a fixed answer, recording the pair it
// was asked for so the tests can assert the handler read both halves out of the
// query string rather than re-deriving them (the stubActiveQueries pattern).
type stubWaitEvents struct {
	resp dto.WaitEventsResponse
	err  error

	called        int
	lastNamespace string
	lastCluster   string
	lastQuery     ListQuery
}

func (st *stubWaitEvents) WaitEvents(_ context.Context, namespace, cluster string, q ListQuery) (dto.WaitEventsResponse, error) {
	st.called++
	st.lastNamespace, st.lastCluster = namespace, cluster
	st.lastQuery = q
	return st.resp, st.err
}

// newWaitEventsServer builds a ready Server whose only subsystem is the wait-event
// source, with R12.8's action set set explicitly rather than defaulted so a test
// can exercise both sides of the gate. A process with no Fleet is ready once it is
// listening (R8.7(ii)), which is what makes the 200 paths reachable without a
// discovery stub.
func newWaitEventsServer(t *testing.T, src WaitEventsSource, actions []string) *Server {
	t.Helper()
	s := New(Config{Listen: "127.0.0.1:0", WaitEvents: src, Actions: actions})
	s.readiness.SetListening(true)
	return s
}

// waitEventsTarget returns the request target for the route, using the
// namespace/name pair from the clusters fixture rather than a literal, so a cluster
// name in a test and a cluster name in the contract cannot disagree.
func waitEventsTarget(t *testing.T) string {
	t.Helper()
	env, _ := loadFixture(t)
	if len(env.Data) == 0 {
		t.Fatalf("%s has no clusters", fixturePath)
	}
	c := env.Data[0]
	return WaitEventsPath + "?namespace=" + c.Namespace + "&cluster=" + c.Name
}

// getWaitEvents performs the request and returns the body, failing on a non-200.
// Every 200-path assertion goes through it so a body that stops being valid JSON
// fails once, with the body quoted, rather than in several places.
func getWaitEvents(t *testing.T, s *Server, target string) string {
	t.Helper()
	rec := do(t, s, http.MethodGet, target)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200\nbody: %s", target, rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

// ---------------------------------------------------------------------------
// route
// ---------------------------------------------------------------------------

func TestWaitEventsRouteRegistered(t *testing.T) {
	// The registration itself: server_test.go asserts the URL answers something;
	// this asserts it is *this* handler, by decoding the body as
	// dto.WaitEventsResponse — a shape only this route serves. `buckets` is the
	// giveaway: every other list route answers Envelope[T], which has two keys, and
	// active-queries answers a four-key type with no `buckets` in it.
	fixture := loadWaitEventsFixture(t)
	st := &stubWaitEvents{resp: fixture}
	s := newWaitEventsServer(t, st, nil)

	target := waitEventsTarget(t)
	body := getWaitEvents(t, s, target)
	if !json.Valid([]byte(body)) {
		t.Fatalf("body is not valid JSON: %s", body)
	}
	var got dto.WaitEventsResponse
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode WaitEventsResponse: %v\nbody: %s", err, body)
	}

	// Both halves of the pair must reach the source from the query string. A
	// handler that dropped one, or read the cluster out of the path, would still
	// answer 200 here if it were written to ignore its arguments.
	if st.called != 1 {
		t.Fatalf("source called %d times, want 1", st.called)
	}
	env, _ := loadFixture(t)
	if st.lastNamespace != env.Data[0].Namespace || st.lastCluster != env.Data[0].Name {
		t.Errorf("source asked for %s/%s, want %s/%s",
			st.lastNamespace, st.lastCluster, env.Data[0].Namespace, env.Data[0].Name)
	}
}

func TestWaitEventsBodyIsTheFixture(t *testing.T) {
	// The handler forwards its source's buckets and rows rather than rebuilding
	// them. The comparison is on the encoded JSON of each section, not on the
	// structs, because the sections are what the UI imports: a field the handler
	// recomputed differently would encode differently, and a field it dropped would
	// too. `meta` is excluded — the handler owns it (TestWaitEventsHandlerOwnsMeta).
	fixture := loadWaitEventsFixture(t)
	st := &stubWaitEvents{resp: fixture}
	s := newWaitEventsServer(t, st, nil)

	body := getWaitEvents(t, s, waitEventsTarget(t))
	var got dto.WaitEventsResponse
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode: %v\nbody: %s", err, body)
	}

	bucketJSON, err := json.Marshal(got.Buckets)
	if err != nil {
		t.Fatal(err)
	}
	wantBuckets, err := json.Marshal(fixture.Buckets)
	if err != nil {
		t.Fatal(err)
	}
	if string(bucketJSON) != string(wantBuckets) {
		t.Errorf("served `buckets` is not the fixture's\n got %s\nwant %s", bucketJSON, wantBuckets)
	}

	sessJSON, err := json.Marshal(got.Sessions)
	if err != nil {
		t.Fatal(err)
	}
	wantSess, err := json.Marshal(fixture.Sessions)
	if err != nil {
		t.Fatal(err)
	}
	if string(sessJSON) != string(wantSess) {
		t.Errorf("served `sessions` is not the fixture's\n got %s\nwant %s", sessJSON, wantSess)
	}
}

func TestWaitEventsDefaultSourceIsAnEmptyList(t *testing.T) {
	// The route follows the list routes (emptyActiveQueriesSource, emptyQuerySource),
	// not the keyed ones, and the assertion is that the two list keys are `[]` and
	// not `null` — dto/wait_events.go:142-145 and :156 make that a contract, and
	// encoding/json renders a nil slice as `null`, so the default has to initialise
	// both. A zero-value return would pass a struct-level check and fail this one.
	s := New(Config{Listen: "127.0.0.1:0"})
	s.readiness.SetListening(true)

	target := WaitEventsPath + "?namespace=open-webui&cluster=open-webui-pg"
	body := getWaitEvents(t, s, target)
	if strings.Contains(body, `"buckets":null`) || strings.Contains(body, `"sessions":null`) {
		t.Errorf("empty source served a null list, want []\nbody: %s", body)
	}
	var got dto.WaitEventsResponse
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode: %v\nbody: %s", err, body)
	}
	if got.Buckets == nil || got.Sessions == nil {
		t.Errorf("decoded buckets/sessions are nil: %s", body)
	}
	if got.Meta.Total != 0 {
		t.Errorf("meta.total = %d, want 0 for the empty source\nbody: %s", got.Meta.Total, body)
	}
}

func TestWaitEventsParameterValidation(t *testing.T) {
	// The two parameter failures, both checked before readiness so a malformed
	// request never gets the "try again later" answer for something that will never
	// succeed. The server is not ready in this test on purpose: a 503 here would
	// mean the checks were reordered, which is the bug the test exists for.
	//
	// Both parameters are required here and optional in the shared components — the
	// rollup is computed over one cluster's pg_stat_activity read, so there is no
	// fleet-wide answer to fall back to. That asymmetry is why the document declares
	// them inline, and this test is the code-side half of that claim.
	st := &stubWaitEvents{err: errors.New("must not be called")}
	s := New(Config{Listen: "127.0.0.1:0", WaitEvents: st})

	cases := []struct {
		target string
		want   string
	}{
		{WaitEventsPath, "namespace and cluster are required"},
		{WaitEventsPath + "?namespace=open-webui", "namespace and cluster are required"},
		{WaitEventsPath + "?cluster=open-webui-pg", "namespace and cluster are required"},
		{WaitEventsPath + "?namespace=%20&cluster=open-webui-pg", "namespace and cluster are required"},
		{WaitEventsPath + "?namespace=open-webui&cluster=%20", "namespace and cluster are required"},
	}
	for _, tc := range cases {
		rec := do(t, s, http.MethodGet, tc.target)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s = %d, want 400\nbody: %s", tc.target, rec.Code, rec.Body.String())
			continue
		}
		var body dto.ErrorBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Errorf("GET %s: decode ErrorBody: %v\nbody: %s", tc.target, err, rec.Body.String())
			continue
		}
		if body.Error.Code != dto.ErrInvalidRequest {
			t.Errorf("GET %s: code = %q, want %q", tc.target, body.Error.Code, dto.ErrInvalidRequest)
		}
		if !strings.Contains(body.Error.Message, tc.want) {
			t.Errorf("GET %s: message %q does not say %q", tc.target, body.Error.Message, tc.want)
		}
	}
	if st.called != 0 {
		t.Errorf("source called %d times for malformed requests, want 0", st.called)
	}
}

func TestWaitEventsNotReady(t *testing.T) {
	// The readiness half: a server that has not completed its first sync cannot
	// answer "nothing is waiting" for a cluster it has not read, so it answers
	// NotReady rather than an empty rollup. The same Readiness object /readyz
	// answers, which is the point — the two endpoints cannot disagree.
	st := &stubWaitEvents{err: errors.New("must not be called")}
	s := New(Config{Listen: "127.0.0.1:0", WaitEvents: st})

	rec := do(t, s, http.MethodGet, WaitEventsPath+"?namespace=open-webui&cluster=open-webui-pg")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET = %d, want 503\nbody: %s", rec.Code, rec.Body.String())
	}
	var body dto.ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode ErrorBody: %v\nbody: %s", err, rec.Body.String())
	}
	if body.Error.Code != dto.ErrNotReady {
		t.Errorf("code = %q, want %q", body.Error.Code, dto.ErrNotReady)
	}
	if st.called != 0 {
		t.Errorf("source called %d times while not ready, want 0", st.called)
	}
}

func TestWaitEventsSourceErrors(t *testing.T) {
	// The second of the route's two 503 bodies. OpenAPI documents one 503 response
	// key and the code has two — the limitation every entry in the document spells
	// out — and this is the Unavailable half of that pair.
	st := &stubWaitEvents{err: errors.New("pg_stat_activity unreachable")}
	s := newWaitEventsServer(t, st, nil)

	rec := do(t, s, http.MethodGet, WaitEventsPath+"?namespace=open-webui&cluster=open-webui-pg")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET = %d, want 503\nbody: %s", rec.Code, rec.Body.String())
	}
	var body dto.ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode ErrorBody: %v\nbody: %s", err, rec.Body.String())
	}
	if body.Error.Code != dto.ErrUnavailable {
		t.Errorf("code = %q, want %q", body.Error.Code, dto.ErrUnavailable)
	}
	if !strings.Contains(body.Error.Message, "pg_stat_activity unreachable") {
		t.Errorf("message %q does not carry the source's error", body.Error.Message)
	}
}

// ---------------------------------------------------------------------------
// meta and the Action column
// ---------------------------------------------------------------------------

func TestWaitEventsHandlerOwnsMeta(t *testing.T) {
	// The division every list route makes: the source returns the payload and the
	// handler fills `meta`, because generatedAt is a property of the response, not
	// of the round that produced the rows (dto/wait_events.go:135-139 states it for
	// this type). A source that set meta and a handler that forwarded it would serve
	// a timestamp from whenever the source cached the value — and on this route
	// `total` would be the source's, which for a route that does not page must equal
	// len(sessions).
	fixture := loadWaitEventsFixture(t)
	stale := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second)
	resp := fixture
	resp.Meta = dto.Meta{Total: 999, Truncated: true, NextCursor: "should-not-appear", GeneratedAt: stale}
	st := &stubWaitEvents{resp: resp}
	s := newWaitEventsServer(t, st, nil)

	body := getWaitEvents(t, s, waitEventsTarget(t))
	var got dto.WaitEventsResponse
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode: %v\nbody: %s", err, body)
	}

	if got.Meta.Total != len(fixture.Sessions) {
		t.Errorf("meta.total = %d, want %d (len(sessions)); the source's 999 was forwarded",
			got.Meta.Total, len(fixture.Sessions))
	}
	if got.Meta.Truncated {
		t.Error("meta.truncated = true, want false: the route does not page, so the flag is false by construction")
	}
	if got.Meta.NextCursor != "" {
		t.Errorf("meta.nextCursor = %q, want empty for a route that does not page", got.Meta.NextCursor)
	}
	if got.Meta.GeneratedAt.Equal(stale) {
		t.Errorf("meta.generatedAt = %s, the source's value: the handler must stamp the response it is serving", stale)
	}
	if time.Since(got.Meta.GeneratedAt) > time.Minute {
		t.Errorf("meta.generatedAt = %s, more than a minute old", got.Meta.GeneratedAt)
	}
}

func TestWaitEventsActionColumnIsFilled(t *testing.T) {
	// The field R4.3's route inherits from R4.1's row type and cannot ignore.
	// dto.SessionView.Action is filled by the API server, not the projection
	// (activity_source.go:616-623), because its value is R12.8's gate — a runtime
	// flag on this process — and not a fact about the session. The fixture spells
	// every row "disabled"; a handler that forwarded the projection's empty string
	// would serve `""` here and the fixture comparison would fail on the sessions
	// half. Both gate states are checked because actionFor is a membership test and
	// a one-sided test cannot tell "always disabled" from "reads the flag".
	fixture := loadWaitEventsFixture(t)

	cases := []struct {
		name    string
		actions []string
		want    string
	}{
		{"gate closed", nil, ActionDisabled},
		{"gate open", []string{ActionNameTerminate}, ActionNameTerminate},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &stubWaitEvents{resp: fixture}
			s := newWaitEventsServer(t, st, tc.actions)

			body := getWaitEvents(t, s, waitEventsTarget(t))
			var got dto.WaitEventsResponse
			if err := json.Unmarshal([]byte(body), &got); err != nil {
				t.Fatalf("decode: %v\nbody: %s", err, body)
			}
			if len(got.Sessions) != len(fixture.Sessions) {
				t.Fatalf("served %d sessions, fixture has %d", len(got.Sessions), len(fixture.Sessions))
			}
			for i, sv := range got.Sessions {
				if sv.Action != tc.want {
					t.Errorf("sessions[%d].action = %q, want %q", i, sv.Action, tc.want)
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// doc pairing (R14.7)
// ---------------------------------------------------------------------------

func TestWaitEventsRouteIsDocumented(t *testing.T) {
	// The test this route exists for. Until this commit the path's only home was
	// api/x-planned-paths.yaml's r8.2-catalogue list, and a planned path can sit
	// there forever because nothing requires it to be implemented. Now the route is
	// in code, so R14.7 requires it under `paths`, and the disjointness rule requires
	// it *gone* from the manifest: a planned path that is implemented is a second
	// name for a route that exists, and R14.7 counts one.
	raw, err := openapi.OpenAPIDocument()
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	const key = "  " + WaitEventsPath + ":\n"
	pathsAt := strings.Index(doc, "\npaths:\n")
	plannedAt := strings.Index(doc, "\nx-planned-paths:\n")
	if pathsAt < 0 || plannedAt < 0 {
		t.Fatal("document has no paths: or x-planned-paths: section")
	}
	paths, planned := doc[pathsAt:plannedAt], doc[plannedAt:]

	if at := strings.Index(paths, key); at < 0 {
		t.Fatalf("%s is not under paths: — the handler is registered, so R14.7 requires it documented",
			WaitEventsPath)
	} else {
		item := paths[at:]
		if next := strings.Index(item[2:], "\n  /"); next >= 0 {
			item = item[:next+2]
		}
		if !strings.Contains(item, "x-status: implemented") {
			t.Errorf("%s has no `x-status: implemented`", WaitEventsPath)
		}
		// The 200 body must be the type the handler serves. handleWaitEvents
		// encodes a dto.WaitEventsResponse and the doc must $ref exactly that name —
		// the R16.8 argument applied to the response type, the way the active-queries
		// test pins ActiveQueriesResponse.
		if !strings.Contains(item, "$ref: '#/components/schemas/WaitEventsResponse'") {
			t.Errorf("%s's responses do not $ref WaitEventsResponse", WaitEventsPath)
		}
		// Both parameters are inline, not $refs: the shared Namespace and Cluster
		// components say required: false and this route requires both, so a $ref
		// here would document an optional parameter the handler rejects.
		for _, p := range []string{"name: namespace", "name: cluster"} {
			if !strings.Contains(item, p) {
				t.Errorf("%s's parameters do not include an inline %q", WaitEventsPath, p)
			}
		}
		if strings.Contains(item, "$ref: '#/components/parameters/Namespace'") ||
			strings.Contains(item, "$ref: '#/components/parameters/Cluster'") {
			t.Errorf("%s $refs the shared Namespace/Cluster parameters, which are optional; this route requires both",
				WaitEventsPath)
		}
		// No 404: the route has no not-found answer to give (see
		// TestWaitEventsDefaultSourceIsAnEmptyList), so a documented 404 here would
		// be a response the code cannot produce.
		if strings.Contains(item, "404:") {
			t.Errorf("%s documents a 404, which this route cannot answer: an empty cluster is a 200 with empty buckets",
				WaitEventsPath)
		}
	}

	// The manifest half: gone, not marked. The retirement note this commit writes
	// names the route in prose, so the check is over the `- ` entry lines only — a
	// substring check would fail on that prose forever, which is the warning
	// query_detail_test.go's version spells out.
	for _, line := range strings.Split(planned, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		fields := strings.Fields(line[2:])
		if len(fields) == 0 {
			continue
		}
		if fields[0] == WaitEventsPath {
			t.Errorf("%s is still a `- ` entry in x-planned-paths: %s", WaitEventsPath, line)
		}
	}
}
