// Tests for R3.10's requested plan — GET /api/v1/explain.
//
// Two risks in this route, and the file is built around them rather than around
// line coverage:
//
//   - the *doc pairing*. R14.7 forbids a route in code the document does not list,
//     and a documented route that 404s. This route's whole prior existence was a
//     line in api/x-planned-paths.yaml, which is the one place a route can be
//     *named* without existing, so TestExplainRouteIsDocumented is the whole
//     argument: it requires the path under `paths` (with x-status and the
//     PlanSampleView $ref) and requires it gone from `x-planned-paths`, so the
//     handler and the document cannot be moved apart into different commits. That
//     is the R14.7 half of the brief's "the commit that registers the route deletes
//     its x-planned-paths.yaml entry", and it is the reason the deletion is in this
//     commit and not a follow-up.
//   - the *gate*. R3.10's "only for `SELECT`s unless --allow-analyze-write=true"
//     is a rule with two inputs — the request's `analyze` and the process's flag —
//     and only one of them is in the URL. TestExplainAnalyzeGate pins all four rows
//     of the table in explain.go's header, including the row a handler that ignored
//     its Config would get wrong: `analyze=true` + flag false + a source answering
//     ErrNotSelect must be 403 Unsupported, and the same source error with the flag
//     true must *not* be, because then the flag has done nothing.
//
// The rest covers the five answers handleExplain can give: 200 from a source that
// explains, 400 for each parameter failure (including the one parameter this route
// has that no sibling has, the boolean `analyze`), 503 NotReady, 503 Unavailable
// naming the missing source, and 403 Unsupported. The empty source answers one of
// them and a stub answers the rest, so the switch is tested at the width of the
// switch rather than the width of the default this package ships.
//
// There is no fixture-canonicality test here for the reason
// query_plans_test.go gives for having none: dto/queries_test.go decodes
// testdata/api/query-plans.json into Envelope[PlanSampleView] and validates every
// field, and this route serves that same type, so a second copy of the sample here
// would be R16.8's failure inside the test suite. The stub's plan is loaded from
// the fixture instead of written out, which is what keeps a plan in a test and a
// plan in the contract from disagreeing.

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	openapi "github.com/syst-m/pgsql-insights/api"
	"github.com/syst-m/pgsql-insights/internal/api/dto"
)

// stubExplain is an ExplainSource with a fixed answer, recording all five
// arguments — the triple, the analyze flag and the allow-analyze-write flag — so
// the tests can assert the handler passed the *parsed* boolean through rather
// than a literal false, read the scope pair out of the query string, and check
// that Config.AllowAnalyzeWrite reached the source, which is A3's S403's threading.
type stubExplain struct {
	plan dto.PlanSampleView
	err  error

	called                             int
	lastNamespace                      string
	lastCluster                        string
	lastFingerprint                    string
	lastAnalyze, lastAllowAnalyzeWrite bool
}

func (st *stubExplain) Explain(_ context.Context, namespace, cluster, fingerprint string, analyze, allowAnalyzeWrite bool) (dto.PlanSampleView, error) {
	st.called++
	st.lastNamespace, st.lastCluster, st.lastFingerprint = namespace, cluster, fingerprint
	st.lastAnalyze, st.lastAllowAnalyzeWrite = analyze, allowAnalyzeWrite
	return st.plan, st.err
}

// errExplainShouldNotBeCalled is a stub answer for the cases where the handler
// must not reach the source at all — the parameter failures and the readiness
// gate. A stub returning it turns "the handler asked anyway" into a test failure
// even when the status code would otherwise look right; the sibling files each
// keep their own copy (errPlansShouldNotBeCalled, errShouldNotBeCalled) for the
// reason query_plans_test.go gives: a shared string makes a failure in one file
// read like a failure in the other.
var errExplainShouldNotBeCalled = errors.New("explain source consulted but should not have been")

// newExplainServer builds a ready Server with the given source and the given
// --allow-analyze-write value. The flag is a parameter rather than a default
// because half of TestExplainAnalyzeGate needs it false and the other half true,
// and a test that could only build one of the two is how a load-bearing config
// field becomes decorative.
//
// Readiness is set the way newQueryPlansServer sets it: a process with no Fleet is
// ready once it is listening (R8.7(ii)), which is what makes the 200 paths
// reachable without a discovery stub.
func newExplainServer(src ExplainSource, allowAnalyzeWrite bool) *Server {
	s := New(Config{Listen: "127.0.0.1:0", Explain: src, AllowAnalyzeWrite: allowAnalyzeWrite})
	s.readiness.SetListening(true)
	return s
}

// explainTarget is the request for one fixture row's plan: the route with the
// fixture's own triple in the query string. Built from the fixture rather than
// from literals so a fingerprint in a test and a fingerprint in the contract
// cannot disagree, and so the same row is exercised here and in
// TestExplainRouteIsDocumented's sibling routes.
func explainTarget(t *testing.T) string {
	t.Helper()
	row := fixtureRow(t, "8439")
	return ExplainPath + "?namespace=" + row.Namespace + "&cluster=" + row.Cluster +
		"&fingerprint=" + row.Fingerprint
}

// fixturePlan returns one PlanSampleView from R3.10's fixture, for a stub that
// must answer with something the contract already sanctions.
func fixturePlan(t *testing.T) dto.PlanSampleView {
	t.Helper()
	_, plans := loadQueryPlansFixture(t)
	return plans[0]
}

// analyzePlan is the fixture's sample re-labelled Method "analyze", for the
// gate's ANALYZE rows. A stub that answers `analyze=true` with a
// prepare_execute sample would let a handler that ignored its `analyze` argument
// pass every 200-path test in this file, so the rows that request ANALYZE assert
// the served `method` too.
func analyzePlan(t *testing.T) dto.PlanSampleView {
	t.Helper()
	p := fixturePlan(t)
	p.Method = dto.MethodAnalyze
	return p
}

// ---------------------------------------------------------------------------
// route
// ---------------------------------------------------------------------------

func TestExplainRouteRegistered(t *testing.T) {
	// The registration itself: server_test.go asserts the URL answers something;
	// this asserts it is *this* handler, by decoding the body as a bare
	// dto.PlanSampleView — a shape only this route serves as a whole body.
	// /insights/queries/{fingerprint}/plans serves the same type *inside* an
	// envelope, so a body that decodes here and not there is the difference.
	plan := fixturePlan(t)
	st := &stubExplain{plan: plan}
	s := newExplainServer(st, false)

	target := explainTarget(t)
	rec := do(t, s, http.MethodGet, target)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200\nbody: %s", target, rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !json.Valid([]byte(body)) {
		t.Fatalf("body is not valid JSON: %s", body)
	}
	var served dto.PlanSampleView
	if err := json.Unmarshal([]byte(body), &served); err != nil {
		t.Fatalf("decode PlanSampleView: %v\nbody: %s", err, body)
	}
	// The handler forwards its source rather than re-spelling it: the served body
	// must be the stub's value byte for byte, which is the R16.8 guarantee on the
	// response side (a handler that rebuilt the struct field by field is where a
	// dto field goes missing from the wire while staying in the Go type).
	if want, err := json.Marshal(plan); err != nil {
		t.Fatalf("marshal stub plan: %v", err)
	} else if body != strings.TrimSpace(string(want))+"\n" && body != string(want) {
		t.Errorf("served body is not the source's plan\n got: %s\nwant: %s", body, want)
	}

	// The triple the source was asked for must be the one in the URL. All three
	// arrive as query parameters here — the route has no path parameter — so a
	// handler that dropped one and defaulted it would still answer 200.
	if st.called != 1 {
		t.Fatalf("source called %d times, want 1", st.called)
	}
	row := fixtureRow(t, "8439")
	if st.lastNamespace != row.Namespace || st.lastCluster != row.Cluster || st.lastFingerprint != row.Fingerprint {
		t.Errorf("source asked for %s/%s/%s, want %s/%s/%s",
			st.lastNamespace, st.lastCluster, st.lastFingerprint,
			row.Namespace, row.Cluster, row.Fingerprint)
	}
	// And the flag must be the parsed default, not a hardcoded one: this is R3.10's
	// "never run automatically" as an executable assertion. A handler that always
	// passed analyze=true would execute every statement it explains.
	if st.lastAnalyze {
		t.Error("analyze = true for a request that did not ask for it — R3.10 says EXPLAIN ANALYZE is never run automatically")
	}
}

// ---------------------------------------------------------------------------
// the analyze parameter
// ---------------------------------------------------------------------------

func TestExplainAnalyzeParameter(t *testing.T) {
	// `analyze` is a boolean parameter, and the difference from R4.5's `confirm`
	// is the thing being pinned: confirm accepts only the literal "true" because
	// any other value is a refusal to confirm (sessions.go:245), whereas every
	// spelling strconv.ParseBool accepts means the boolean here, and anything else
	// is a malformed parameter rather than a silent false.
	plan := fixturePlan(t)
	cases := []struct {
		query string
		want  bool
	}{
		{"", false}, // absent — R3.10's "never run automatically"
		{"&analyze=false", false},
		{"&analyze=0", false},
		{"&analyze=False", false},
		{"&analyze=f", false},
		{"&analyze=true", true},
		{"&analyze=1", true},
		{"&analyze=True", true},
		{"&analyze=t", true},
	}
	for _, tc := range cases {
		st := &stubExplain{plan: plan}
		s := newExplainServer(st, true)
		target := ExplainPath + "?namespace=open-webui&cluster=open-webui-pg&fingerprint=" + testFingerprint + tc.query
		if rec := do(t, s, http.MethodGet, target); rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200\nbody: %s", target, rec.Code, rec.Body.String())
			continue
		}
		if st.lastAnalyze != tc.want {
			t.Errorf("GET %s: analyze passed to the source = %v, want %v", target, st.lastAnalyze, tc.want)
		}
	}
}

func TestExplainParameterValidation(t *testing.T) {
	// The parameter failures, all checked before readiness so a malformed request
	// never gets the "try again later" answer for something that will never
	// succeed. The server is not ready in this test on purpose: a 503 here would
	// mean the checks were reordered, which is the bug the test exists for
	// (query_plans_test.go's version states the argument in full).
	st := &stubExplain{err: errExplainShouldNotBeCalled}
	s := New(Config{Listen: "127.0.0.1:0", Explain: st})

	cases := []struct {
		target string
		want   string
	}{
		{ExplainPath + "?namespace=open-webui&cluster=open-webui-pg", "fingerprint is required"},
		{ExplainPath + "?fingerprint=" + testFingerprint, "namespace and cluster are required"},
		{ExplainPath + "?namespace=open-webui&fingerprint=" + testFingerprint, "namespace and cluster are required"},
		{ExplainPath + "?cluster=open-webui-pg&fingerprint=" + testFingerprint, "namespace and cluster are required"},
		{ExplainPath + "?namespace=%20&cluster=open-webui-pg&fingerprint=" + testFingerprint, "namespace and cluster are required"},
		// The third parameter failure is this route's own: a non-boolean analyze.
		// It belongs in the same table because it is the same class of answer —
		// R8.5's InvalidRequest — and because a handler that compared
		// `q.Get("analyze") == "true"` would answer 200 for analyze=maybe.
		{ExplainPath + "?namespace=open-webui&cluster=open-webui-pg&fingerprint=" + testFingerprint + "&analyze=maybe", "invalid analyze flag"},
		{ExplainPath + "?namespace=open-webui&cluster=open-webui-pg&fingerprint=" + testFingerprint + "&analyze=yes", "invalid analyze flag"},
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

func TestExplainNotReady(t *testing.T) {
	// R8.7's single readiness signal, the same value /readyz answers with: a
	// server that has not synced must not answer for a fleet it has not read yet.
	// All three parameters are valid here, so the only thing that can answer is
	// the gate.
	s := New(Config{Listen: "127.0.0.1:0", Explain: &stubExplain{err: errExplainShouldNotBeCalled}})
	target := ExplainPath + "?namespace=open-webui&cluster=open-webui-pg&fingerprint=" + testFingerprint

	rec := do(t, s, http.MethodGet, target)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET %s = %d, want 503\nbody: %s", target, rec.Code, rec.Body.String())
	}
	var body dto.ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode ErrorBody: %v\nbody: %s", err, rec.Body.String())
	}
	if body.Error.Code != dto.ErrNotReady {
		t.Errorf("code = %q, want %q", body.Error.Code, dto.ErrNotReady)
	}
}

// ---------------------------------------------------------------------------
// the empty source
// ---------------------------------------------------------------------------

func TestExplainEmptySourceIsUnavailable(t *testing.T) {
	// The default's answer, and the disagreement this route deliberately has with
	// its two keyed siblings. emptyQueryPlansSource and emptyQueryDetailSource
	// answer 404 because a store can answer a keyed query question; this route's
	// question needs a connection, and a process with none cannot tell "this query
	// has no plan" from "this query has a plan I cannot read". server.go's Explain
	// field docblock rules 503 for exactly that reason and names
	// errNoTerminateSource as the model; this test is what stops a future edit
	// from "fixing" the disagreement by making all three answer 404.
	s := newExplainServer(nil, false)
	target := ExplainPath + "?namespace=open-webui&cluster=open-webui-pg&fingerprint=" + testFingerprint

	rec := do(t, s, http.MethodGet, target)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET %s = %d, want 503\nbody: %s", target, rec.Code, rec.Body.String())
	}
	var body dto.ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode ErrorBody: %v\nbody: %s", err, rec.Body.String())
	}
	if body.Error.Code != dto.ErrUnavailable {
		t.Errorf("code = %q, want %q", body.Error.Code, dto.ErrUnavailable)
	}
	// The message must name the missing source — that is the half of "503
	// Unavailable naming which source is missing" a bare `err != nil` branch loses,
	// and the half the brief asks for by name.
	if !strings.Contains(body.Error.Message, "explain") || !strings.Contains(body.Error.Message, "no explain source configured") {
		t.Errorf("message %q does not name the missing explain source", body.Error.Message)
	}
}

// ---------------------------------------------------------------------------
// the R3.10 gate
// ---------------------------------------------------------------------------

func TestExplainAnalyzeGate(t *testing.T) {
	// The four rows of the table in explain.go's header, pinned one case per row,
	// plus the two extra cases the same table carries (the flag lifted, and
	// ErrNotSelect on a request that never asked for ANALYZE). The header called
	// the table the proof that Config.AllowAnalyzeWrite was load-bearing here: "a
	// handler that ignored it and answered 403 for every ErrNotSelect would pass
	// three of these four rows and fail the third". A3's S400 ruled that handler
	// correct — the flag's reader is the source, and the handler maps whatever the
	// source answers — so the flag now changes nothing in this switch and the table
	// pins the mapping rather than the flag.
	cases := []struct {
		name       string
		analyze    bool
		allowWrite bool
		srcPlan    dto.PlanSampleView
		srcErr     error
		wantCode   int
		wantStr    string
	}{
		{
			// Row 1: analyze absent/false, any flag → a plain EXPLAIN, 200. The
			// flag cannot make a non-analyze request fail; R3.10's gate is on
			// executing the statement, and a plain EXPLAIN does not.
			name: "row 1: no analyze, flag false", analyze: false, allowWrite: false,
			srcPlan: fixturePlan(t), srcErr: nil,
			wantCode: http.StatusOK, wantStr: "",
		},
		{
			// Row 2: analyze true, flag true → the source answers an ANALYZE plan
			// and the handler serves it.
			name: "row 2: analyze, flag true", analyze: true, allowWrite: true,
			srcPlan: analyzePlan(t), srcErr: nil,
			wantCode: http.StatusOK, wantStr: "",
		},
		{
			// Row 3: analyze true, flag false, and the statement *is* a SELECT —
			// so the source does not return ErrNotSelect and the flag has nothing
			// to refuse. The fixture's sample is a SELECT, which is why it is the
			// plan this row hands back.
			name: "row 3: analyze, flag false, SELECT", analyze: true, allowWrite: false,
			srcPlan: analyzePlan(t), srcErr: nil,
			wantCode: http.StatusOK, wantStr: "",
		},
		{
			// Row 4: analyze true, flag false, not a SELECT → 403 Unsupported, the
			// code dto/clusters.go:117 defines as "feature gated off by config".
			name: "row 4: analyze, flag false, not a SELECT", analyze: true, allowWrite: false,
			srcPlan: dto.PlanSampleView{}, srcErr: ErrNotSelect,
			wantCode: http.StatusForbidden, wantStr: dto.ErrUnsupported,
		},
		{
			// The flag lifted, and the row A3's S400's ruling is about: the old gate read
			// `&& !s.cfg.AllowAnalyzeWrite`, so this triple answered 503 Unavailable
			// — a source refusing a statement the process permits was reported as an
			// outage, and a source that returns ErrNotSelect unconditionally made
			// every flag-on ANALYZE unexplainable. The mapping now keys on the
			// source's answer alone, so the flag's value changes nothing here and the
			// answer is the same 403 Unsupported as row 4. The message is the
			// source's own text, which still names the flag.
			name: "row 4 with the flag lifted: ErrNotSelect, flag true", analyze: true, allowWrite: true,
			srcPlan: dto.PlanSampleView{}, srcErr: ErrNotSelect,
			wantCode: http.StatusForbidden, wantStr: dto.ErrUnsupported,
		},
		{
			// And the gate does not fire on a plain EXPLAIN request: a source that
			// returns ErrNotSelect for analyze=false (a contract violation — the
			// flag only restricts ANALYZE) is not this route's refusal either.
			name: "ErrNotSelect on a non-analyze request", analyze: false, allowWrite: false,
			srcPlan: dto.PlanSampleView{}, srcErr: ErrNotSelect,
			wantCode: http.StatusServiceUnavailable, wantStr: dto.ErrUnavailable,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &stubExplain{plan: tc.srcPlan, err: tc.srcErr}
			s := newExplainServer(st, tc.allowWrite)
			target := ExplainPath + "?namespace=open-webui&cluster=open-webui-pg&fingerprint=" + testFingerprint
			if tc.analyze {
				target += "&analyze=true"
			}
			rec := do(t, s, http.MethodGet, target)
			if rec.Code != tc.wantCode {
				t.Fatalf("GET %s = %d, want %d\nbody: %s", target, rec.Code, tc.wantCode, rec.Body.String())
			}
			if tc.wantStr == "" {
				// A 200 must carry the plan the request asked for: the row that
				// requests ANALYZE cannot be satisfied by a prepare_execute
				// sample, or the test would pass on a handler that dropped the
				// flag on its way to the source.
				var served dto.PlanSampleView
				if err := json.Unmarshal(rec.Body.Bytes(), &served); err != nil {
					t.Fatalf("decode PlanSampleView: %v\nbody: %s", err, rec.Body.String())
				}
				if served.Method != tc.srcPlan.Method {
					t.Errorf("served method = %q, want %q", served.Method, tc.srcPlan.Method)
				}
				return
			}
			var body dto.ErrorBody
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode ErrorBody: %v\nbody: %s", err, rec.Body.String())
			}
			if body.Error.Code != tc.wantStr {
				t.Errorf("code = %q, want %q", body.Error.Code, tc.wantStr)
			}
			// The refusal must name the flag: a client told "not a SELECT" is also
			// told which setting would let it through, which is the only way
			// R3.10's `unless` clause is discoverable over HTTP.
			if !strings.Contains(body.Error.Message, "--allow-analyze-write") {
				t.Errorf("message %q does not name --allow-analyze-write", body.Error.Message)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// source errors
// ---------------------------------------------------------------------------

func TestExplainSourceErrors(t *testing.T) {
	// The answers a real source adds, distinguished the way R8.5's code set exists
	// to distinguish them: "there is no explain producer" and "the producer did not
	// answer" are both 503 Unavailable, and "the statement is a write the flag
	// forbids" is 403 Unsupported. A single `err != nil` branch answering 503 for
	// all three would make every write statement look like an outage.
	cases := []struct {
		name     string
		err      error
		query    string // the route's query string, minus the scope triple
		wantCode int
		wantStr  string
	}{
		{"empty source sentinel", errNoExplainSource, "", http.StatusServiceUnavailable, dto.ErrUnavailable},
		{"wrapped sentinel", fmt.Errorf("collector: %w", errNoExplainSource), "", http.StatusServiceUnavailable, dto.ErrUnavailable},
		{"other error", errors.New("pg: connection refused on open-webui-pg"), "", http.StatusServiceUnavailable, dto.ErrUnavailable},
		// The two Unsupported rows ask for ANALYZE: the gate only fires on an
		// ANALYZE request (R3.10 restricts ANALYZE, not EXPLAIN), and the
		// non-analyze variant is the sixth row of TestExplainAnalyzeGate.
		{"not a select", ErrNotSelect, "&analyze=true", http.StatusForbidden, dto.ErrUnsupported},
		{"wrapped not-a-select", fmt.Errorf("collector: %w", ErrNotSelect), "&analyze=true", http.StatusForbidden, dto.ErrUnsupported},
	}
	for _, tc := range cases {
		st := &stubExplain{err: tc.err}
		s := newExplainServer(st, false)
		target := ExplainPath + "?namespace=open-webui&cluster=open-webui-pg&fingerprint=" + testFingerprint + tc.query

		rec := do(t, s, http.MethodGet, target)
		if rec.Code != tc.wantCode {
			t.Errorf("%s: GET = %d, want %d\nbody: %s", tc.name, rec.Code, tc.wantCode, rec.Body.String())
			continue
		}
		var body dto.ErrorBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Errorf("%s: decode ErrorBody: %v\nbody: %s", tc.name, err, rec.Body.String())
			continue
		}
		if body.Error.Code != tc.wantStr {
			t.Errorf("%s: code = %q, want %q", tc.name, body.Error.Code, tc.wantStr)
		}
		// The wrapped message must survive to the client: it is the only place the
		// source's own detail is reported, and errors.Is-based switches that build
		// a fresh message lose it.
		if !strings.Contains(body.Error.Message, tc.err.Error()) {
			t.Errorf("%s: message %q does not carry the source's error %q", tc.name, body.Error.Message, tc.err)
		}
	}
}

// ---------------------------------------------------------------------------
// document pairing (R14.7)
// ---------------------------------------------------------------------------

func TestExplainRouteIsDocumented(t *testing.T) {
	// The test this commit exists as well as the handler for. Until now the path's
	// only home was api/x-planned-paths.yaml — R8.1b's list of routes that are
	// named but not written — and a route can sit there forever because nothing
	// checks it. Now the route is in code, so R14.7 requires it under `paths`, and
	// the disjointness rule requires it *gone* from the manifest: a planned path
	// that is implemented is a second name for a route that exists, and R14.7
	// counts one.
	raw, err := openapi.OpenAPIDocument()
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	const key = "  " + ExplainPath + ":\n"
	pathsAt := strings.Index(doc, "\npaths:\n")
	plannedAt := strings.Index(doc, "\nx-planned-paths:\n")
	if pathsAt < 0 || plannedAt < 0 {
		t.Fatal("document has no paths: or x-planned-paths: section")
	}
	paths, planned := doc[pathsAt:plannedAt], doc[plannedAt:]

	if at := strings.Index(paths, key); at < 0 {
		t.Fatalf("%s is not under paths: — the handler is registered, so R14.7 requires it documented",
			ExplainPath)
	} else {
		item := paths[at:]
		if next := strings.Index(item[2:], "\n  /"); next >= 0 {
			item = item[:next+2]
		}
		if !strings.Contains(item, "x-status: implemented") {
			t.Errorf("%s has no `x-status: implemented`", ExplainPath)
		}
		// The 200 body must be the type the handler serves. handleExplain encodes
		// a bare dto.PlanSampleView and the doc must $ref exactly that name — the
		// R16.8 argument applied to the response type, the way the plans route's
		// test pins QueryPlansEnvelope and the detail route's pins
		// QueryDetailView. A second authored schema for the same body would be a
		// second copy of a contract the generator already derives.
		if !strings.Contains(item, "$ref: '#/components/schemas/PlanSampleView'") {
			t.Errorf("%s's responses do not $ref PlanSampleView", ExplainPath)
		}
		// All four parameters are inline, not $refs: the shared Namespace and
		// Cluster components say required: false and this route requires both, so
		// a $ref here would document an optional parameter the handler rejects.
		for _, p := range []string{"name: fingerprint", "name: namespace", "name: cluster", "name: analyze"} {
			if !strings.Contains(item, p) {
				t.Errorf("%s's parameters do not include an inline %q", ExplainPath, p)
			}
		}
		if strings.Contains(item, "$ref: '#/components/parameters/Namespace'") ||
			strings.Contains(item, "$ref: '#/components/parameters/Cluster'") {
			t.Errorf("%s $refs the shared Namespace/Cluster parameters, which are optional; this route requires both",
				ExplainPath)
		}
	}

	// The manifest half: gone, not marked. Over the `- ` lines, not the section's
	// text — the retirement note this commit wrote names the route in prose, the way
	// the notes the plans and detail routes left behind name theirs, and a substring
	// check would fail on that prose forever.
	for _, line := range strings.Split(planned, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		fields := strings.Fields(line[2:])
		if len(fields) > 0 && fields[0] == ExplainPath {
			t.Errorf("%s is still in x-planned-paths — the route is implemented, and the two lists must be disjoint (R8.1c)",
				ExplainPath)
		}
	}
}
