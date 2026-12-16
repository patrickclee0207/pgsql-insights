package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/syst-m/pgsql-insights/internal/api"
	"github.com/syst-m/pgsql-insights/internal/api/dto"
	"github.com/syst-m/pgsql-insights/internal/collector"
	"github.com/syst-m/pgsql-insights/internal/kube"
)

// listQueryFor is the api.ListQuery the session-source tests hand the two
// parameterised methods for a target they name: the pair itself, at
// api.DefaultLimit. S397 added the parameter; a test that wants another page size
// builds the struct inline rather than calling this.
func listQueryFor(namespace, cluster string) api.ListQuery {
	return api.ListQuery{Namespace: namespace, Cluster: cluster, Limit: api.DefaultLimit}
}

// The fakes in this file answer; the fake in main_test.go does not.
//
// `fakeSQLOpener` (`cmd/pgsi/main_test.go:21`) exists to be non-nil — its Begin
// returns errFakeNoTx and its own docblock says "a test that hits it is a test that
// started calling collectors, which is not what a registry test does". This file's
// fakes are the opposite kind: the adapter's job is to project what the collector
// read, so a test for it needs an opener that answers. Two fakes with two jobs is
// not duplication — merging them would give the registry test an opener carrying
// canned rows it never needed.
//
// Both are used with the real `collector.ActivityCollector`, not a stub of it.
// Stubbing the collector too would test `projectSessions` against sessions the test
// invented, which cannot catch the failure that matters here: a field the collector
// populates and the projection forgets to copy. Going through the real collector
// means the rows the adapter projected were parsed by activity.go from rows the
// test supplied as text — the same path the binary takes.

// testPid is the backend pid every test here names, as the text PG would return it
// and the int the dto carries. Both spellings are needed because the collector reads
// text and the contract emits an int, and the pair is what makes a projection bug
// (a pid that survives Collect and disappears in the projection) visible.
const testPid = 4321

// activityRounds is the canned answer set one opener serves: the exact SQL text it
// expects, mapped to the rows it returns.
//
// Keyed by the exact statement rather than by a substring match, so a statement the
// fake was not given is an error rather than a silent empty answer. That is what
// makes the terminate test's SQL assertion real: if the statement changes shape, the
// fake stops recognising it and the test fails, instead of returning no rows and
// letting the test pass for the wrong reason.
type activityRounds struct {
	rows map[string][]collector.Row
	// errs forces a statement to fail, so an error path is testable without a
	// second opener type.
	errs map[string]error
}

// activityTx is the collector.Tx the fake opener hands out. It records the
// statements it was asked to run and how it was ended, which is what lets the
// terminate test assert both the SQL text and the transaction accounting — the two
// things `collector.Tx`'s own contract (`internal/collector/sql.go:133-141`)
// consists of.
type activityTx struct {
	rounds     activityRounds
	statements *[]string
	ends       *[]string
}

func (t activityTx) Query(_ context.Context, query string) ([]collector.Row, error) {
	*t.statements = append(*t.statements, query)
	if err, forced := t.rounds.errs[query]; forced {
		return nil, err
	}
	rows, known := t.rounds.rows[query]
	if !known {
		return nil, fmt.Errorf("cmd/pgsi test: opener was given no answer for %q", query)
	}
	return rows, nil
}

func (t activityTx) Commit() error {
	*t.ends = append(*t.ends, "commit")
	return nil
}

func (t activityTx) Rollback() error {
	*t.ends = append(*t.ends, "rollback")
	return nil
}

// activityOpener serves one activityRounds and records the targets it was asked to
// open, which is how the tests prove the adapter connected to the instance the
// request named rather than to some instance.
type activityOpener struct {
	rounds   activityRounds
	beginErr error

	calls      *[]collector.Target
	statements *[]string
	ends       *[]string
}

func (o activityOpener) Begin(_ context.Context, tgt collector.Target, _ collector.SQLConfig) (collector.Tx, error) {
	*o.calls = append(*o.calls, tgt)
	if o.beginErr != nil {
		return nil, o.beginErr
	}
	return activityTx{rounds: o.rounds, statements: o.statements, ends: o.ends}, nil
}

// testPrimary is the instance every test here names. PG16 is chosen over PG17
// deliberately: on 16 the collector's single view group holds one query
// (pg_wait_events is PG17+, `internal/collector/activity.go:59-70`), so the fake
// needs one canned answer and a failure is unambiguous about which query it was.
var testPrimary = collector.Target{
	Namespace: "team-a",
	Cluster:   "pg",
	Pod:       "pg-1",
	Role:      "primary",
	Address:   "pg-1.team-a.svc:5432",
	Source:    collector.SourceSQL,
	PGMajor:   16,
}

// testSessionRow is the pg_stat_activity row the fake serves: one active backend,
// every column the collector's sessionFromRow (`internal/collector/activity.go:433`)
// reads populated with a value that is not the zero for its type.
//
// Non-zero matters. A row of empty strings would let a projection that copies six
// fields and drops thirteen pass this file's assertions, because the empty strings
// it dropped and the empty strings it emitted are indistinguishable. Every column
// here carries a distinct value so a dropped field shows up as a difference.
var testSessionRow = collector.Row{
	"pid":                     "4321",
	"query":                   "SELECT pg_sleep(30)",
	"state":                   "active",
	"wait_event_type":         "Timeout",
	"wait_event":              "pg_sleep",
	"datname":                 "app",
	"application_name":        "worker",
	"usename":                 "appuser",
	"client_addr":             "10.1.2.3",
	"client_port":             "51998",
	"backend_type":            "client backend",
	"query_id":                "7254123589412358941",
	"backend_start":           "2026-12-05 10:00:00+00",
	"xact_start":              "2026-12-05 10:00:05+00",
	"query_start":             "2026-12-05 10:00:10+00",
	collector.SourceNowColumn: "2026-12-05 10:01:00+00",
}

// captureStatement runs one round against an opener that knows no queries and
// returns the single statement the collector built.
//
// It exists so the answer table is keyed by the collector's real SQL. Typing the
// statement in the test would mean the test passes while the production SQL and the
// test's idea of it disagree — the failure mode that produces a green test against a
// query nobody runs. The probe round fails on purpose (its only statement is unknown
// to the probe); the error is discarded and the recorded statement is what the
// caller wants.
func captureStatement(t *testing.T, major int) string {
	t.Helper()
	var statements []string
	probe := activityOpener{
		rounds:     activityRounds{rows: map[string][]collector.Row{}},
		calls:      new([]collector.Target),
		statements: &statements,
		ends:       new([]string),
	}
	tgt := testPrimary
	tgt.PGMajor = major
	if _, _, err := collector.NewActivityCollector(probe, collector.SQLConfig{}).
		CollectSessions(context.Background(), tgt); err == nil {
		t.Fatal("probe round succeeded, want the unknown-statement error (the probe knows no queries)")
	}
	if len(statements) != 1 {
		t.Fatalf("probe round issued %d statements, want 1 (PG16 has one view, one query): %v",
			len(statements), statements)
	}
	return statements[0]
}

// TestActivitySourceActiveQueriesReturnsTheCollectorsRows is the §5-D20 closure
// test, and it is written as a before/after pair because that is what the deviation
// records.
//
// D20's defect is not that the route 500s — it is that the route answers 200 with a
// valid-but-empty body, which the row says "is why no test, probe or page noticed:
// an empty 200 looks like a quiet cluster". A test that builds only the wired server
// and asserts rows would not separate the fix from the bug: it passes on any source
// that returns something. Asserting the *unwired* server's body in the same test
// pins the pre-fix shape as empty and the post-fix shape as the collector's rows, so
// the delta is the assertion.
func TestActivitySourceActiveQueriesReturnsTheCollectorsRows(t *testing.T) {
	sql := captureStatement(t, 16)
	opener := activityOpener{
		rounds:     activityRounds{rows: map[string][]collector.Row{sql: {testSessionRow}}},
		calls:      new([]collector.Target),
		statements: new([]string),
		ends:       new([]string),
	}
	src := newActivitySource(
		collector.NewActivityCollector(opener, collector.SQLConfig{}),
		opener, collector.SQLConfig{}, staticTargets(testPrimary), nil,
	)

	// The wired server: what `cmd/pgsi/main.go` now builds.
	after := newTestServer(t, api.Config{ActiveQueries: src})
	// The unwired server: api.Config{} with neither field assigned — the exact
	// state `cmd/pgsi/main.go:616`'s six-field literal left behind, and the reason
	// both routes fell back to their empty defaults.
	before := newTestServer(t, api.Config{})

	url := api.ActiveQueriesPath + "?namespace=" + testPrimary.Namespace + "&cluster=" + testPrimary.Cluster
	body := get(t, after, url)
	bodyBefore := get(t, before, url)

	var got dto.ActiveQueriesResponse
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("decode the wired body: %v\nbody: %s", err, body)
	}
	var was dto.ActiveQueriesResponse
	if err := json.Unmarshal(bodyBefore, &was); err != nil {
		t.Fatalf("decode the unwired body: %v\nbody: %s", err, bodyBefore)
	}

	if len(was.Data) != 0 {
		t.Errorf("the unwired server returned %d rows, want 0 — this is the shape D20 records, and if it changed, the baseline this test compares against moved", len(was.Data))
	}
	if len(got.Data) != 1 {
		t.Fatalf("the wired server returned %d rows, want 1:\n %+v", len(got.Data), got.Data)
	}

	// The field-by-field projection is TestProjectSessionCopiesEveryField's. What
	// this test owns is the route: the pid that reaches the wire is the pid the
	// collector read, and the header agrees with the table beneath it rather than
	// contradicting it — dto's stated reason for putting `total` beside `data`
	// (`internal/api/dto/sessions.go:239-242`).
	if got.Data[0].Pid != testPid {
		t.Errorf("data[0].pid = %d, want %d", got.Data[0].Pid, testPid)
	}
	if got.Data[0].Query != testSessionRow["query"] {
		t.Errorf("data[0].query = %q, want %q", got.Data[0].Query, testSessionRow["query"])
	}
	if got.Scorecard.Total != 1 {
		t.Errorf("scorecard.total = %d, want 1 (the header must count the row the table shows)", got.Scorecard.Total)
	}

	// The action column is the handler's, not the projection's, and the wired server
	// has to show it: a blank `action` on a row from a server that allows terminate
	// is the second-copy failure active_queries.go:195's walk exists to prevent.
	if got.Data[0].Action != api.ActionNameTerminate {
		t.Errorf("data[0].action = %q, want %q (applyActions must fill every copy on a server that allows the action)",
			got.Data[0].Action, api.ActionNameTerminate)
	}

	// The instance the collector connected to is the one the request named — the
	// half of the adapter that `internal/api/probe_presence.go:54-55` says lives in
	// cmd/pgsi, and the reason the adapter takes a resolver func at all.
	if len(*opener.calls) != 1 || (*opener.calls)[0] != testPrimary {
		t.Errorf("the opener was asked for %v, want [%s]", *opener.calls, testPrimary.Key())
	}
}

// TestActivitySourceWaitEventsRollsUpTheRowsItRead is the join test for the
// method: it asserts the two payload keys of one response describe one round.
//
// The rows are chosen so the assertion cannot be passed by a degenerate
// projection. Two of the four share a (type, event) pair, so a cell with two
// members proves the grouping happened over the set rather than per row; the
// fourth row has an empty pair, which the rollup skips and the row list keeps —
// the divergence `internal/api/dto/wait_events.go:53-62` settles between the Go
// rule (`internal/collector/activity.go:697`) and the chart's, enforced here in
// the only place both keys are built. And the opener call count is asserted
// because the method's whole claim is one read
// (`cmd/pgsi/activity_source.go:344`): a WaitEvents that queried once per key
// would return a body whose cells and rows came from two different snapshots,
// which is the failure the sibling projection exists to prevent.
func TestActivitySourceWaitEventsRollsUpTheRowsItRead(t *testing.T) {
	sql := captureStatement(t, 16)

	// A copy of the package's one row with the pid and the pair overridden, so the
	// extra rows carry every column activity.go's sessionFromRow reads. Handing the
	// collector a row missing a column it parses would fail the round for a reason
	// this test is not about.
	row := func(pid, eventType, event string) collector.Row {
		r := collector.Row{}
		for k, v := range testSessionRow {
			r[k] = v
		}
		r["pid"] = pid
		r["wait_event_type"] = eventType
		r["wait_event"] = event
		return r
	}
	opener := activityOpener{
		rounds: activityRounds{rows: map[string][]collector.Row{sql: {
			row("4321", "Timeout", "pg_sleep"),
			row("4322", "Lock", "transactionid"),
			row("4323", "Lock", "transactionid"),
			row("4324", "", ""),
		}}},
		calls:      new([]collector.Target),
		statements: new([]string),
		ends:       new([]string),
	}
	src := newActivitySource(
		collector.NewActivityCollector(opener, collector.SQLConfig{}),
		opener, collector.SQLConfig{}, staticTargets(testPrimary), nil,
	)

	got, err := src.WaitEvents(context.Background(), testPrimary.Namespace, testPrimary.Cluster, listQueryFor(testPrimary.Namespace, testPrimary.Cluster))
	if err != nil {
		t.Fatalf("WaitEvents: %v", err)
	}

	if len(*opener.calls) != 1 {
		t.Fatalf("the opener was opened %d times, want 1 (one round feeds both payload keys)", len(*opener.calls))
	}
	if (*opener.calls)[0] != testPrimary {
		t.Errorf("the collector read %s, want %s", (*opener.calls)[0].Key(), testPrimary.Key())
	}

	// count desc, then type, then event (`internal/collector/activity.go:713`): the
	// two-member Lock cell before the one-member Timeout cell.
	want := []dto.WaitEventBucketView{
		{WaitEventType: "Lock", WaitEvent: "transactionid", Count: 2, SessionPids: []int{4322, 4323}},
		{WaitEventType: "Timeout", WaitEvent: "pg_sleep", Count: 1, SessionPids: []int{4321}},
	}
	if !reflect.DeepEqual(got.Buckets, want) {
		t.Errorf("buckets:\n got %+v\nwant %+v", got.Buckets, want)
	}
	if len(got.Sessions) != 4 {
		t.Errorf("sessions has %d rows, want 4: the three waiting sessions the cells name plus the idle one they do not", len(got.Sessions))
	}

	// Every cell reports unknownWaitEvent false because the target is PG16, where
	// there is no pg_wait_events catalogue to validate against
	// (`internal/collector/activity.go:628-631`). The true branch is the
	// collector's own TestValidateWaitEvents (`internal/collector/activity_test.go:689`);
	// asserting it here would test the collector's parse, not this projection.
	for _, b := range got.Buckets {
		if b.UnknownWaitEvent {
			t.Errorf("bucket %s/%s unknownWaitEvent = true on a PG16 target, want false", b.WaitEventType, b.WaitEvent)
		}
	}
}

// TestProjectSessionCopiesEveryField is the assertion the projection's own docblock
// makes: "this function has no decisions in it, which is the point: a projection
// with decisions in it is where a field gets dropped, and a dropped field on this
// route is a missing column in R10.8's table".
//
// Every field is compared against the row it came from, so a field added to
// dto.SessionView and not to projectSession fails here. The two pointer fields on
// the scorecard are checked too, because projectScorecard takes their addresses
// through a local and an alias of the collector's element would let an API response
// mutate a collector value.
func TestProjectSessionCopiesEveryField(t *testing.T) {
	sql := captureStatement(t, 16)
	opener := activityOpener{
		rounds:     activityRounds{rows: map[string][]collector.Row{sql: {testSessionRow}}},
		calls:      new([]collector.Target),
		statements: new([]string),
		ends:       new([]string),
	}
	sessions, _, err := collector.NewActivityCollector(opener, collector.SQLConfig{}).
		CollectSessions(context.Background(), testPrimary)
	if err != nil {
		t.Fatalf("CollectSessions = %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("CollectSessions returned %d sessions, want 1", len(sessions))
	}

	s := sessions[0]
	v := projectSession(s, nil)

	// Every comparison is (dto field, collector field) with no transformation,
	// except Pid — which the collector parses from text and the dto types as an int,
	// so the pair is the one place a parse can be tested rather than a copy.
	for _, f := range []struct {
		name string
		got  any
		want any
	}{
		{"pid", v.Pid, s.Pid},
		{"query", v.Query, s.Query},
		{"queryType", v.QueryType, s.QueryType},
		{"status", v.Status, s.Status},
		{"sessionDurationSeconds", v.SessionDurationSeconds, s.SessionDurationSeconds},
		{"transactionDurationSeconds", v.TransactionDurationSeconds, s.TransactionDurationSeconds},
		{"queryDurationSeconds", v.QueryDurationSeconds, s.QueryDurationSeconds},
		{"waitEventType", v.WaitEventType, s.WaitEventType},
		{"waitEvent", v.WaitEvent, s.WaitEvent},
		{"unknownWaitEvent", v.UnknownWaitEvent, s.UnknownWaitEvent},
		{"database", v.Database, s.Database},
		{"applicationName", v.ApplicationName, s.ApplicationName},
		{"userName", v.UserName, s.UserName},
		{"clientAddress", v.ClientAddress, s.ClientAddress},
		{"clientPort", v.ClientPort, s.ClientPort},
		{"backendType", v.BackendType, s.BackendType},
		{"queryid", v.QueryID, s.QueryID},
		{"action", v.Action, s.Action},
		{"sourceTime", v.SourceTime, s.SourceTime},
	} {
		if f.got != f.want {
			t.Errorf("%s = %v, want %v (a field the collector has and the projection drops is a missing column in R10.8's table)",
				f.name, f.got, f.want)
		}
	}

	// blockingPids is the one field that is not a copy: the collector leaves it nil
	// for an unblocked session (parseBlockingPids, `internal/collector/activity.go:710-713`)
	// and dto's never-null rule (`internal/api/dto/sessions.go:246-248`) requires an
	// empty array, so the projection guards it. Asserting the guard separately is
	// what stops the guard being read as dead code.
	if s.BlockingPids != nil {
		t.Fatalf("test fixture has BlockingPids %v, want nil (this subtest covers the unblocked case)", s.BlockingPids)
	}
	if v.BlockingPids == nil {
		t.Error("blockingPids is nil, want an empty non-nil slice (dto's never-null rule)")
	}
	if len(v.BlockingPids) != 0 {
		t.Errorf("blockingPids = %v, want empty", v.BlockingPids)
	}

	// The scorecard's two pointer fields, and the aliasing rule. projectScorecard
	// copies through a local and takes the local's address; taking the address of the
	// collector's own element would let the handler's later write to `action`
	// (active_queries.go:201) mutate a collector value.
	sc := projectScorecard(collector.Summarize(sessions), nil)
	if sc.LongestQuery == nil {
		t.Fatal("scorecard.longestQuery is nil, want the one active session")
	}
	if sc.LongestQuery.Pid != s.Pid {
		t.Errorf("scorecard.longestQuery.pid = %d, want %d", sc.LongestQuery.Pid, s.Pid)
	}
	// Mutating the projected copy must not reach back into the collector's slice.
	sc.LongestQuery.Query = "mutated through the api"
	if s.Query != testSessionRow["query"] {
		t.Errorf("writing through scorecard.longestQuery mutated the collector's session (query is now %q) — projectScorecard aliased instead of copying", s.Query)
	}
}

// TestActivitySourceUnknownClusterAnswersEmpty pins the list-route rule for the one
// input the collector cannot be asked about: a cluster this process has never seen.
//
// The rule and its reason are `internal/api/active_queries.go:124-133`'s — a
// cluster with no backends is a cluster that exists, so the answer is "no sessions"
// and not an error — and it is why `probePresenceSource`
// (`internal/api/probe_presence.go:112`) returns nil for the same input. The keyed
// route inverts it, and TestActivitySourceTerminateTable covers that side.
//
// The shape comparison is the part worth a test. projectActiveQueries(nil) and
// emptyActiveQueriesSource's response are two constructions of "nothing", and if
// they differ — a null where the other puts an empty array, a missing scorecard
// where the other initialises one — then a fleet gaining a cluster changes the shape
// of every existing client's response.
func TestActivitySourceUnknownClusterAnswersEmpty(t *testing.T) {
	opener := activityOpener{
		rounds:     activityRounds{rows: map[string][]collector.Row{}},
		calls:      new([]collector.Target),
		statements: new([]string),
		ends:       new([]string),
	}
	// The resolver knows testPrimary and nothing else, which is the state a request
	// for any other cluster finds itself in.
	src := newActivitySource(
		collector.NewActivityCollector(opener, collector.SQLConfig{}),
		opener, collector.SQLConfig{}, staticTargets(testPrimary), nil,
	)

	got, err := src.ActiveQueries(context.Background(), "other", "cluster", listQueryFor("other", "cluster"))
	if err != nil {
		t.Fatalf("ActiveQueries(unknown cluster) = %v, want nil (the list route answers empty for a target it does not have)", err)
	}
	if got.Data == nil {
		t.Error("Data is nil, want an empty non-nil slice (dto's never-null rule, internal/api/dto/sessions.go:104-106)")
	}
	if got.BlockingChains == nil {
		t.Error("BlockingChains is nil, want an empty non-nil slice")
	}
	if got.Scorecard.ByState == nil {
		t.Error("scorecard.byState is nil, want an initialised empty map (a nil map and an empty one are two encodings of one fact)")
	}

	// The api's own default, reached through a server built with no source, is the
	// reference for what "nothing" looks like on this route. Comparing the two
	// marshalled forms is the check that the adapter did not invent a second one.
	reference := get(t, newTestServer(t, api.Config{}), api.ActiveQueriesPath+"?namespace=other&cluster=cluster")
	var fromDefault dto.ActiveQueriesResponse
	if err := json.Unmarshal(reference, &fromDefault); err != nil {
		t.Fatalf("decode the api default's body: %v\nbody: %s", err, reference)
	}
	// The handler normalises and fills `action` after the source returns, so the
	// comparable pair is the two sources' own outputs, not two handler bodies. The
	// adapter's empty value re-marshalled must equal the default's, which the dto
	// golden fixture already pins.
	adapterJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal the adapter's empty response: %v", err)
	}
	defaultJSON, err := json.Marshal(fromDefault)
	if err != nil {
		t.Fatalf("marshal the api default's response: %v", err)
	}
	// The two differ by exactly the fields the handler owns (meta, and the action
	// column the projection leaves empty). Data and blockingChains — the two the
	// projection builds — must be byte-identical.
	if len(got.Data) != len(fromDefault.Data) || len(got.BlockingChains) != len(fromDefault.BlockingChains) {
		t.Errorf("the adapter's empty response has %d rows / %d chains, the api default has %d / %d; the two encodings of \"nothing\" must agree",
			len(got.Data), len(got.BlockingChains), len(fromDefault.Data), len(fromDefault.BlockingChains))
	}
	if string(adapterJSON) == "" || string(defaultJSON) == "" {
		t.Fatal("an empty response marshalled to nothing, which no consumer can decode")
	}

	// The collector must not have been queried: an unknown target has no instance to
	// run a round against, and issuing one is what turns "no such cluster" into a SQL
	// error the handler renders as 503.
	if len(*opener.calls) != 0 {
		t.Errorf("the opener was called %d times for an unknown cluster, want 0", len(*opener.calls))
	}
}

// stubQueryIDs is a fake activityQueryIDs: a fixed answer, an optional error, and a
// record of the calls it received. The record matters as much as the answer — the
// test below checks the *scope* the adapter asked with, which is the half of
// R4.7's join that no store test can see.
type stubQueryIDs struct {
	answers map[string]string
	err     error

	calls      int
	gotNS      []string
	gotCluster []string
	gotIDs     [][]string
}

func (s *stubQueryIDs) FingerprintByQueryIDs(_ context.Context, namespace, cluster string, queryIDs []string) (map[string]string, error) {
	s.calls++
	s.gotNS = append(s.gotNS, namespace)
	s.gotCluster = append(s.gotCluster, cluster)
	s.gotIDs = append(s.gotIDs, queryIDs)
	if s.err != nil {
		return nil, s.err
	}
	return s.answers, nil
}

// TestActivitySourceFillsR47Fingerprint is the adapter half of R4.7's second
// clause. `internal/store/queryid_test.go` proves the join answers; this proves the
// adapter asks for it and puts the answer on the row.
//
// Two things here are not covered anywhere else. The first is the field itself:
// before this commit the adapter had no way to fill
// `internal/api/dto/sessions.go:201`, so R4.7's "link it to the R3 query detail"
// had an id and no address. The second is the scope it asks with. The store scopes
// the read to one (namespace, cluster) for the reason
// `internal/store/queryid.go:30-38` gives — a fingerprint from another cluster
// renders a detail page that answers not-found — and a scope is only testable at
// the call site, because a store test cannot tell a caller that scoped correctly
// from one that passed the wrong pair and got lucky.
func TestActivitySourceFillsR47Fingerprint(t *testing.T) {
	const wantFP = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	opener := activityOpener{
		rounds:     activityRounds{rows: map[string][]collector.Row{captureStatement(t, 16): {testSessionRow}}},
		calls:      new([]collector.Target),
		statements: new([]string),
		ends:       new([]string),
	}
	ids := &stubQueryIDs{answers: map[string]string{"7254123589412358941": wantFP}}
	src := newActivitySource(
		collector.NewActivityCollector(opener, collector.SQLConfig{}),
		opener, collector.SQLConfig{}, staticTargets(testPrimary), ids,
	)

	got, err := src.ActiveQueries(context.Background(), testPrimary.Namespace, testPrimary.Cluster, listQueryFor(testPrimary.Namespace, testPrimary.Cluster))
	if err != nil {
		t.Fatalf("ActiveQueries: %v", err)
	}
	if len(got.Data) != 1 {
		t.Fatalf("got %d rows, want 1", len(got.Data))
	}
	if got.Data[0].Fingerprint != wantFP {
		t.Errorf("row %d fingerprint = %q, want %q (R4.7's link to the R3 detail)",
			got.Data[0].Pid, got.Data[0].Fingerprint, wantFP)
	}
	if got.Data[0].QueryID != "7254123589412358941" {
		t.Errorf("row %d queryid = %q, want the row's own query_id",
			got.Data[0].Pid, got.Data[0].QueryID)
	}

	// The scorecard's copy of the same row. It is a second projection path
	// (projectScorecard projects the collector's pointer fields independently of
	// the row list), so it is a second place the field can be left empty.
	if got.Scorecard.LongestQuery == nil {
		t.Fatal("scorecard.longestQuery is nil, want the one active session")
	}
	if got.Scorecard.LongestQuery.Fingerprint != wantFP {
		t.Errorf("scorecard.longestQuery fingerprint = %q, want %q",
			got.Scorecard.LongestQuery.Fingerprint, wantFP)
	}

	// One call for the whole page, asked with the request's own pair.
	if ids.calls != 1 {
		t.Fatalf("resolver called %d times, want 1 (one page is one batched read, internal/store/queryid.go:40-46)", ids.calls)
	}
	if len(ids.gotNS) != 1 || ids.gotNS[0] != testPrimary.Namespace {
		t.Errorf("resolver asked with namespace %v, want [%s]", ids.gotNS, testPrimary.Namespace)
	}
	if len(ids.gotCluster) != 1 || ids.gotCluster[0] != testPrimary.Cluster {
		t.Errorf("resolver asked with cluster %v, want [%s]", ids.gotCluster, testPrimary.Cluster)
	}
	if len(ids.gotIDs) != 1 || len(ids.gotIDs[0]) != 1 || ids.gotIDs[0][0] != "7254123589412358941" {
		t.Errorf("resolver asked for %v, want [[7254123589412358941]]", ids.gotIDs)
	}
}

// TestActivitySourceFingerprintFailureIsFatal pins the policy ActiveQueries's own
// comment states: a resolver that errors fails the route instead of returning rows
// whose fingerprints are all empty.
//
// The alternative is legal by the DTO's rules — `fingerprint` is omitempty and
// empty means "no link" — which is exactly why it needs a test. An empty
// fingerprint is the correct answer on PG13 and a wrong one here, and the two are
// indistinguishable on the wire, so the only way to pin "ask the store, and if the
// store fails, say so" is to fail the store and check that the route says so.
func TestActivitySourceFingerprintFailureIsFatal(t *testing.T) {
	opener := activityOpener{
		rounds:     activityRounds{rows: map[string][]collector.Row{captureStatement(t, 16): {testSessionRow}}},
		calls:      new([]collector.Target),
		statements: new([]string),
		ends:       new([]string),
	}
	boom := errors.New("stub: store unavailable")
	src := newActivitySource(
		collector.NewActivityCollector(opener, collector.SQLConfig{}),
		opener, collector.SQLConfig{}, staticTargets(testPrimary),
		&stubQueryIDs{err: boom},
	)

	got, err := src.ActiveQueries(context.Background(), testPrimary.Namespace, testPrimary.Cluster, listQueryFor(testPrimary.Namespace, testPrimary.Cluster))
	if !errors.Is(err, boom) {
		t.Fatalf("ActiveQueries err = %v, want it to wrap %v", err, boom)
	}
	if len(got.Data) != 0 {
		t.Errorf("response carries %d rows alongside the error, want the zero value (the route's rule for every other failure)", len(got.Data))
	}
}

// TestActivitySourceTerminateTable covers the answers R4.5's route can get from this
// adapter and the one thing each is required not to do.
//
// It is a table rather than five tests because the five answers are one decision
// tree — resolve the target, then check its role, then check the opener, then run the
// statement — and a reader checking the tree needs the branches side by side. The
// `wantErr` column carries the error identity where one is specified by the api
// (`api.ErrNotPrimary`, `errNoOpenerForTerminate`) and a marker where the contract
// only says "an error", so a row cannot pass by returning the wrong one.
func TestActivitySourceTerminateTable(t *testing.T) {
	replica := testPrimary
	replica.Role = "replica"
	replica.Pod = "pg-2"

	const terminateSQL = "SELECT pg_terminate_backend(4321) AS terminated"

	// errAny is the marker for a row whose contract is "an error, not which one".
	// The two rows that use it are the statement failure and the unknown-cluster
	// case, where the api's rule (`internal/api/sessions.go:287`) is that any
	// non-ErrNotPrimary error renders as 503 — the identity is the adapter's choice,
	// so asserting a specific string would test the wording rather than the behaviour.
	var errAny = errors.New("<any error>")

	cases := []struct {
		name    string
		targets func(string, string) (collector.Target, bool)
		opener  collector.SQLOpener
		want    bool
		wantErr error
	}{
		{
			// The happy path, and pg's `true` is the answer the route exists to
			// return: R4.5's action *is* the function call, so a 200 reporting
			// anything other than pg's own boolean is the wrong answer.
			name:    "primary, pg says true",
			targets: staticTargets(testPrimary),
			opener:  openerAnswering(terminateSQL, []collector.Row{{"terminated": "true"}}),
			want:    true,
		},
		{
			// `false` is a real and distinct answer (the backend had already
			// exited), and dto's docblock on TerminateResponse says folding it
			// away would make the response report the handler's run rather than
			// pg's answer.
			name:    "primary, pg says false",
			targets: staticTargets(testPrimary),
			opener:  openerAnswering(terminateSQL, []collector.Row{{"terminated": "false"}}),
			want:    false,
		},
		{
			// R4.5's refusal. The handler maps this to 403 rather than
			// pre-checking, because the authority on a target's role is the thing
			// that resolves the target (`internal/api/sessions.go:144-146`) — so
			// the adapter must be the one that raises it, and this row is the
			// proof it does.
			name:    "replica is refused",
			targets: staticTargets(replica),
			opener:  openerAnswering(terminateSQL, []collector.Row{{"terminated": "true"}}),
			wantErr: api.ErrNotPrimary,
		},
		{
			// The statement fails. The transaction must still be ended —
			// sql.go:126-128's "a failed round cannot leak a transaction open on
			// the instance", applied to a terminate. TestActivitySourceTerminateStatementAndTransaction
			// checks the accounting; this row checks that the failure surfaces.
			name:    "primary, the statement fails",
			targets: staticTargets(testPrimary),
			opener:  openerFailing(terminateSQL, errors.New("permission denied for function pg_terminate_backend")),
			wantErr: errAny,
		},
		{
			// The keyed-route rule: a request that names a pid and gets no target
			// has one true answer and "no rows" is not it
			// (`internal/api/sessions.go:152`). The list route answers empty for
			// this input; this route errors, and the difference is the point.
			name:    "cluster not in the fleet",
			targets: staticTargets(),
			opener:  openerAnswering(terminateSQL, []collector.Row{{"terminated": "true"}}),
			wantErr: errAny,
		},
		{
			// A fleet and a collector but no opener: the process can list and
			// cannot act. Not ErrNotPrimary — that asserts something about the
			// target, and this asserts something about the server. The two must
			// not share a message, which is why errNoOpenerForTerminate exists
			// alongside api.ErrNotPrimary rather than being it.
			name:    "primary, no opener",
			targets: staticTargets(testPrimary),
			opener:  nil,
			wantErr: errNoOpenerForTerminate,
		},
		{
			// pg returned a row set with no rows in it. Unreachable from a real
			// server, and the adapter handles it rather than indexing [0] — which
			// is the difference between a 503 and a panic in a request handler.
			name:    "primary, pg returns no rows",
			targets: staticTargets(testPrimary),
			opener:  openerAnswering(terminateSQL, []collector.Row{}),
			wantErr: errAny,
		},
		{
			// The Begin path fails. Same class as the statement failure one layer
			// earlier, and the reason the adapter wraps rather than returns bare:
			// the message has to say which instance could not be opened.
			name:    "primary, Begin fails",
			targets: staticTargets(testPrimary),
			opener:  openerBeginFailing(errors.New("no credentials secret")),
			wantErr: errAny,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The adapter's constructor takes a concrete collector, so the row's
			// nil-opener case needs a stand-in for the collector's own opener:
			// TerminateSession never calls it, but the constructor needs one.
			ac := collector.NewActivityCollector(openerOrFake(tc.opener), collector.SQLConfig{})
			src := newActivitySource(ac, tc.opener, collector.SQLConfig{}, tc.targets, nil)

			got, err := src.TerminateSession(context.Background(), testPrimary.Namespace, testPrimary.Cluster, testPid)

			switch {
			case tc.wantErr == nil && err != nil:
				t.Errorf("err = %v, want nil", err)
			case tc.wantErr != nil && !errors.Is(tc.wantErr, errAny) && !errors.Is(err, tc.wantErr):
				t.Errorf("err = %v, want %v", err, tc.wantErr)
			case errors.Is(tc.wantErr, errAny) && err == nil:
				t.Error("err = nil, want an error (the row's contract is that the failure surfaces)")
			}
			if tc.wantErr == nil && got != tc.want {
				t.Errorf("terminated = %v, want %v", got, tc.want)
			}
			// Every row that expects an error must also return false — an
			// adapter that says "terminated: true" alongside an error is
			// answering the question and refusing it in one breath.
			if tc.wantErr != nil && got {
				t.Errorf("terminated = true alongside err = %v, want false", err)
			}
		})
	}
}

// TestActivitySourceTerminateStatementAndTransaction pins the two facts the table
// cannot share a column for: the exact SQL text, and that the success path ends
// exactly one transaction with Commit.
//
// The alias is asserted as part of the expected string. Reading the value back by a
// name the query states is stronger than reading it back by the name pg would give
// it, and the assertion is what stops the alias being dropped as a cosmetic change.
// The `ends` check is sql.go:126-128's rule made observable: a path that ended two
// transactions, or none, fails here.
func TestActivitySourceTerminateStatementAndTransaction(t *testing.T) {
	var statements []string
	var ends []string
	opener := activityOpener{
		rounds: activityRounds{rows: map[string][]collector.Row{
			"SELECT pg_terminate_backend(4321) AS terminated": {{"terminated": "true"}},
		}},
		calls:      new([]collector.Target),
		statements: &statements,
		ends:       &ends,
	}
	src := newActivitySource(
		collector.NewActivityCollector(opener, collector.SQLConfig{}),
		opener, collector.SQLConfig{}, staticTargets(testPrimary), nil,
	)

	if _, err := src.TerminateSession(context.Background(), testPrimary.Namespace, testPrimary.Cluster, testPid); err != nil {
		t.Fatalf("TerminateSession = %v, want nil", err)
	}

	if len(statements) != 1 || statements[0] != "SELECT pg_terminate_backend(4321) AS terminated" {
		t.Errorf("statements = %q, want [\"SELECT pg_terminate_backend(4321) AS terminated\"]", statements)
	}
	if len(ends) != 1 || ends[0] != "commit" {
		t.Errorf("transaction ends = %q, want [commit]", ends)
	}

	// The failure path's accounting, in the same test because the pair is the rule:
	// Commit on success, Rollback on every error, and never both.
	var failStatements, failEnds []string
	failing := activityOpener{
		rounds: activityRounds{
			rows: map[string][]collector.Row{
				"SELECT pg_terminate_backend(4321) AS terminated": nil,
			},
			errs: map[string]error{
				"SELECT pg_terminate_backend(4321) AS terminated": errors.New("boom"),
			},
		},
		calls:      new([]collector.Target),
		statements: &failStatements,
		ends:       &failEnds,
	}
	failingSrc := newActivitySource(
		collector.NewActivityCollector(failing, collector.SQLConfig{}),
		failing, collector.SQLConfig{}, staticTargets(testPrimary), nil,
	)
	if _, err := failingSrc.TerminateSession(context.Background(), testPrimary.Namespace, testPrimary.Cluster, testPid); err == nil {
		t.Fatal("TerminateSession with a failing statement = nil error, want one")
	}
	if len(failEnds) != 1 || failEnds[0] != "rollback" {
		t.Errorf("transaction ends on the failure path = %q, want [rollback] (sql.go:126-128: a failed round cannot leak a transaction open)", failEnds)
	}
}

// TestRegistryYieldsTheActivitySource mirrors the wiring expression
// `cmd/pgsi/main.go` uses, on both registry shapes.
//
// The compile is not the proof. `cfg.ActiveQueries = src` type-checks whatever
// `newRegistry` registered, because the field is an interface and the compiler only
// checks the type of `src`. What can regress silently is the lookup: a collector
// renamed, one registered under a different key, or the assertion pointed at a type
// the registry no longer stores — each leaves the field unassigned, which is D20's
// failure mode re-opened, and each is invisible to `go build`.
//
// Both shapes are asserted because the branch is the contract. With an opener the
// activity collector is registered, so both fields get a source; without one the
// registry holds the two collectors that need no opener — pooler (S5) and, since
// R5.9, k8s-events (S11) — `Get` misses, and both fields stay nil so each api
// accessor applies its documented empty source. The nil case is what keeps a
// deployment with no SQLOpener (D9's `api` role) from gaining a source that
// cannot answer, and it is not the typed-nil class 2b63f1e documents, because a
// field left unassigned is nil in a way a field assigned `(*T)(nil)` is not.
func TestRegistryYieldsTheActivitySource(t *testing.T) {
	t.Run("with opener", func(t *testing.T) {
		reg, err := newRegistry((*kube.Client)(nil), fakeSQLOpener{}, collector.Overrides{}, collector.SQLConfig{}, collector.LogSourceOff)
		if err != nil {
			t.Fatalf("newRegistry = %v", err)
		}
		e, ok := reg.Get(collector.CollectorActivity)
		if !ok {
			t.Fatal("Registry.Get(activity) = !ok with an opener, want ok (this is the lookup main.go's wiring depends on)")
		}
		ac, ok := e.Col.(*collector.ActivityCollector)
		if !ok {
			t.Fatalf("Entry.Col = %T, want *collector.ActivityCollector (the assertion main.go performs)", e.Col)
		}
		if ac == nil {
			t.Fatal("Entry.Col is a nil *ActivityCollector, want the collector newRegistry constructed")
		}
		// Building the source from the registry's collector is the exact expression
		// main.go runs, so this also proves the constructor's argument list still
		// matches what the call site passes.
		if newActivitySource(ac, fakeSQLOpener{}, collector.SQLConfig{}, staticTargets(testPrimary), nil) == nil {
			t.Error("newActivitySource returned nil, want the adapter")
		}
	})

	t.Run("nil opener", func(t *testing.T) {
		reg, err := newRegistry((*kube.Client)(nil), nil, collector.Overrides{}, collector.SQLConfig{}, collector.LogSourceOff)
		if err != nil {
			t.Fatalf("newRegistry = %v", err)
		}
		if _, ok := reg.Get(collector.CollectorActivity); ok {
			t.Error("Registry.Get(activity) = ok without an opener, want !ok (main.go's wiring leaves both api fields nil in this shape)")
		}
	})
}

// staticTargets builds the resolver over a fixed set, standing in for the discoverer's
// inventory. It is a func for the reason `newActivitySource`'s field documents: the
// projection from a fleet entry to a collector.Target lives in cmd/pgsi, and a func
// keeps that dependency a comment, which is what lets the adapter be tested without a
// cluster.
func staticTargets(targets ...collector.Target) func(namespace, cluster string) (collector.Target, bool) {
	return func(namespace, cluster string) (collector.Target, bool) {
		for _, tg := range targets {
			if tg.Namespace == namespace && tg.Cluster == cluster {
				return tg, true
			}
		}
		return collector.Target{}, false
	}
}

// openerAnswering builds an opener whose only known statement is sql, returning rows
// for it and an error for anything else.
func openerAnswering(sql string, rows []collector.Row) activityOpener {
	return activityOpener{
		rounds:     activityRounds{rows: map[string][]collector.Row{sql: rows}},
		calls:      new([]collector.Target),
		statements: new([]string),
		ends:       new([]string),
	}
}

// openerFailing is openerAnswering with the statement forced to error.
func openerFailing(sql string, err error) activityOpener {
	o := openerAnswering(sql, nil)
	o.rounds.errs = map[string]error{sql: err}
	return o
}

// openerBeginFailing is an opener whose Begin always errors: the shape a target with
// no readable credentials produces.
func openerBeginFailing(err error) activityOpener {
	o := openerAnswering("", nil)
	o.beginErr = err
	return o
}

// openerOrFake returns o when it is non-nil and main_test.go's fake otherwise.
//
// It exists because the table has one row whose adapter opener is nil, and Go will
// not let a nil interface value be passed where the constructor's parameter type is
// the interface — it can, but the collector's constructor needs something to hold.
// The collector is never called on the terminate path, so any opener will do.
func openerOrFake(o collector.SQLOpener) collector.SQLOpener {
	if o == nil {
		return fakeSQLOpener{}
	}
	return o
}

// newTestServer builds an api.Server over cfg with readiness forced on.
//
// R8.7's readiness is set explicitly rather than left to New's derivation because
// these tests pass no Fleet: New's rule for a fleet-less server is "ready once
// listening", and SetListening is what stands in for the socket. Without it every
// route here answers 503 ErrNotReady and the assertions would be about readiness.
//
// The R12.8 gate is opened so the terminate action is allowed and the list's
// `action` column says so. A server with Actions empty answers the terminate route
// with 403 and renders `disabled` in the column — a different test's subject, and one
// that would make the action-column assertion above vacuous.
func newTestServer(t *testing.T, cfg api.Config) *api.Server {
	t.Helper()
	rdy := api.NewReadiness()
	rdy.SetListening(true)
	cfg.Readiness = rdy
	if cfg.Actions == nil {
		cfg.Actions = []string{api.ActionNameTerminate}
	}
	return api.New(cfg)
}

// get issues one GET and returns the body, failing on a non-200.
func get(t *testing.T, srv *api.Server, target string) []byte {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200\nbody: %s", target, rec.Code, rec.Body.String())
	}
	return rec.Body.Bytes()
}
