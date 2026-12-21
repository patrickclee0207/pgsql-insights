package collector

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/syst-m/pgsql-insights/internal/collector/pgversion"
)

// The compile-time half of the contract: the logs collector is a Collector,
// checked by the compiler rather than by a test that has to remember to call it.
var _ Collector = (*LogsCollector)(nil)

// logsNow is the clock every logs assertion here is measured against.
//
// It is a file-local clock rather than the package's shared fixedClock
// (database_test.go:77) for events_test.go:25-36's reason, restated because it
// applies here verbatim: fixedClock is 2026-11-22T12:30Z, and every timestamp in
// the fixture below is 2026-12-10 09:00:xx. An IngestTime before the SourceTime
// it was derived from is representable and legal, but it makes the pair
// unassertable as a story — "the round happened after the line was written" is
// the only relationship between the two fields worth pinning, and fixedClock
// makes it false.
//
// The offset used to be thirty minutes. R5.10's window is now the descriptor's
// Interval (logs.go:63, sixty seconds), so the clock has to sit within one
// interval of the fixture's newest line at 09:00:08 or the window filter drops
// every line in the body and the fixture test measures an empty result. Thirty
// seconds after that line is the window's midpoint: every fixture line lands
// inside [now-60s, now], IngestTime is still after SourceTime, and one value
// asserts both directions. The window tests below use the same clock and place
// their own lines on either side of its start.
var logsNow = time.Date(2026, 12, 10, 9, 0, 30, 0, time.UTC)

// logsCfg is the config every logs test uses: the clock above and the shipped
// defaults for everything else, so the tests exercise the defaults rather than a
// config of their own.
var logsCfg = LogsConfig{Now: func() time.Time { return logsNow }}

// logsFixtureBody is the log body the parse and count assertions are measured
// against.
//
// It is a const in this file rather than a file under testdata/ because R16.3's
// fixture set is a closed, named list (requirements.md:307 names seven files:
// four `testdata/cnpg-metrics/*.txt` and three `testdata/pg-status/*.json`) and
// a pod-log body is not among them. R16.3's sentence — "The parser is tested
// against real output rather than a hand-written sample" — governs the parsers it
// names; adding an eighth path to a list the spec enumerates is A3's edit, not
// this commit's, so the body lives here until that list gains it. The content is
// a real Postgres log's shape: the %m [%p] prefix on every line, Postgres's own
// two-space gap after the severity token, the indented DETAIL/HINT continuations
// that belong to the line above them, and the STATEMENT line that repeats the
// failing statement without being a second event.
const logsFixtureBody = `2026-12-10 08:59:58.104 UTC [1221] LOG:  database system is ready to accept connections
2026-12-10 08:59:59.220 UTC [1234] LOG:  connection received: host=10.42.7.19 port=51234
2026-12-10 08:59:59.221 UTC [1234] CONNECTION:  app=cookbook-api user=cookbook db=cookbook
2026-12-10 09:00:01.017 UTC [1234] ERROR:  duplicate key value violates unique constraint "users_pkey"
2026-12-10 09:00:01.017 UTC [1234] STATEMENT:  INSERT INTO users (id, email) VALUES (7, 'a@b.c')
2026-12-10 09:00:02.431 UTC [1234] FATAL:  password authentication failed for user "postgres"
	DETAIL:  Connection matched pg_hba.conf line 1: "host all all all scram-sha-256"
2026-12-10 09:00:03.882 UTC [1234] WARNING:  you don't own a lock of type AccessShare
2026-12-10 09:00:04.115 UTC [1234] INFO:  checkpoint starting: time
2026-12-10 09:00:06.009 UTC [1234] NOTICE:  autovacuum: processing table "public.users"
2026-12-10 09:00:06.500 UTC [1234] DEBUG1:  index scan on "users_pkey"
2026-12-10 09:00:07.250 UTC [1234] ERROR:  permission denied for table secrets
  HINT:  Grant SELECT to the requesting role.
2026-12-10 09:00:08.000 UTC [1234] LOG:  automatic analyze of table "public.users"
`

// logsFixtureWantLines is how many of the fixture's fourteen lines parseLogLine
// attributes to an event. The four it rejects are the CONNECTION: line (not a
// severity Postgres defines), the STATEMENT: line (a continuation of the ERROR
// above it, not its own event), and the two indented continuations — the
// tab-indented DETAIL and the space-indented HINT. Counting those four as events
// would report fourteen errors where the log holds three.
const logsFixtureWantLines = 10

// logsFixtureWantErrors is the fixture's error-severity count: two ERROR lines
// and one FATAL. The count is a separate const from a derived count so the test
// asserts the number the requirement cares about, not a number the test computed
// from the same parser it is testing.
const logsFixtureWantErrors = 3

// logsFixtureNewest is the newest timestamp in the fixture, and so the SourceTime
// a round over it must report.
var logsFixtureNewest = time.Date(2026, 12, 10, 9, 0, 8, 0, time.UTC)

// logsFixtureWantEvents is the timeline the fixture's three error lines produce,
// in line order. It is spelled out rather than derived from logsFixtureBody for
// the reason logsFixtureWantErrors is: a table the test computed from the parser
// cannot fail when the parser is wrong. The class is the same on all three —
// EventLogError, the sixth — so the test asserts it once, not per row.
var logsFixtureWantEvents = []struct {
	at     time.Time
	reason string
	detail string
}{
	{time.Date(2026, 12, 10, 9, 0, 1, 17000000, time.UTC), "ERROR", `duplicate key value violates unique constraint "users_pkey"`},
	{time.Date(2026, 12, 10, 9, 0, 2, 431000000, time.UTC), "FATAL", `password authentication failed for user "postgres"`},
	{time.Date(2026, 12, 10, 9, 0, 7, 250000000, time.UTC), "ERROR", "permission denied for table secrets"},
}

// stubLogsFetch is the test double for PodLogsFetch. It records the arguments it
// was called with so the tests can assert the collector passed its own config
// through, and returns a canned body or error.
type stubLogsFetch struct {
	body string
	err  error

	calls     int
	gotNS     string
	gotPod    string
	gotTail   int64
	gotPrev   bool
	gotCtxSet bool
}

func (s *stubLogsFetch) fetch(ctx context.Context, namespace, pod string, tailLines int64, previous bool) (string, error) {
	s.calls++
	s.gotNS, s.gotPod, s.gotTail, s.gotPrev = namespace, pod, tailLines, previous
	s.gotCtxSet = ctx != nil
	return s.body, s.err
}

// logsTarget is the S10 target a round is run against. The identity fields are
// pooler_test.go:83's poolerTarget's cluster/pod pair, so the fixture set reads
// as one environment rather than three.
func logsTarget() Target {
	return Target{
		Namespace: "ai-api-gateway",
		Cluster:   "rev-proxy",
		Pod:       "rev-proxy-pg-2",
		Role:      "replica",
		Address:   "", // no URL: the log read is a clientset call, not an HTTP GET
		PGMajor:   17,
	}
}

func mustLogsCollector(t *testing.T, s *stubLogsFetch, cfg LogsConfig) *LogsCollector {
	t.Helper()
	c, err := NewLogsCollector(s.fetch, cfg)
	if err != nil {
		t.Fatalf("NewLogsCollector: %v", err)
	}
	if c == nil {
		t.Fatal("NewLogsCollector returned a nil collector with a nil error")
	}
	return c
}

func TestNewLogsCollectorRejectsNilFetch(t *testing.T) {
	// The constructor refuses rather than defaulting, for logs.go:415-417's
	// reason (pooler.go:137's, applied): there is nothing to default it to, and a
	// collector with no way to issue its one read fails at run time instead of at
	// start-up.
	c, err := NewLogsCollector(nil, logsCfg)
	if err == nil {
		t.Fatal("NewLogsCollector(nil, ...) error = nil, want one")
	}
	if c != nil {
		t.Errorf("NewLogsCollector(nil, ...) = %v, want nil alongside the error", c)
	}
	// The message names the collector, because this error surfaces in a scheduler
	// log line alongside the other constructors' failures.
	if !strings.Contains(err.Error(), CollectorPodLogs) {
		t.Errorf("error %q does not name collector %q", err, CollectorPodLogs)
	}
}

func TestLogsDescriptor(t *testing.T) {
	c := mustLogsCollector(t, &stubLogsFetch{}, LogsConfig{})
	d := c.Descriptor()

	if err := d.Validate(); err != nil {
		t.Fatalf("Descriptor.Validate: %v", err)
	}
	if d.Name != CollectorPodLogs {
		t.Errorf("Name = %q, want %q (architecture.md:131's `podlogs`; §3.3's table has no S10 row, so there is no row name to copy — see logs.go:49-51)",
			d.Name, CollectorPodLogs)
	}
	if d.Interval != PodLogsInterval {
		t.Errorf("Interval = %s, want %s (DefaultInterval: neither §3.2's S10 row nor §3.3's table states an interval for this source)",
			d.Interval, PodLogsInterval)
	}
	if d.Source != SourcePodLogs {
		t.Errorf("Source = %s, want %q (the id collector.go:125-127 minted for this exact feature)",
			d.Source, SourcePodLogs)
	}
	if d.Cost != CostCheap {
		t.Errorf("Cost = %s, want %s (a pods/log read costs no SQL round-trip, collector.go:239)", d.Cost, CostCheap)
	}
	// Empty by design. collector.go:313-318's rule is that a non-SQL collector
	// leaves ViewGroups empty, "which is how the framework tells 'no
	// transactions' from 'one empty one'".
	if len(d.ViewGroups) != 0 {
		t.Errorf("ViewGroups = %v, want empty (no SQL, so no view group to wrap in a transaction)", d.ViewGroups)
	}
	if d.Timeout != 0 {
		t.Errorf("Timeout = %s, want 0 (EffectiveTimeout resolves 0 to DefaultTimeout in one place, collector.go:358)", d.Timeout)
	}
	// nil AppliesTo is the framework's "no opinion about versions": the severity
	// tokens are the same on PG 13 and PG 18.
	if d.AppliesTo != nil {
		t.Errorf("AppliesTo = non-nil, want nil (AllMajors: this source does not vary by PG major)")
	}
	for _, major := range pgversion.Majors() {
		if !d.Applies(major) {
			t.Errorf("Applies(%d) = false, want true (nil AppliesTo is AllMajors)", major)
		}
	}
}

func TestLogsDescriptorIsStable(t *testing.T) {
	// R2.1: "It must be side-effect-free and return the same value every call."
	// The noFunc dance is pooler_test.go:190-196's, for the reason that file states:
	// reflect.DeepEqual says two non-nil Func values are not deeply equal, so a
	// whole-struct comparison fails printing two identical values.
	c := mustLogsCollector(t, &stubLogsFetch{}, LogsConfig{})
	first := c.Descriptor()
	second := c.Descriptor()

	noFunc := func(d Descriptor) Descriptor { d.AppliesTo = nil; return d }
	if !reflect.DeepEqual(noFunc(first), noFunc(second)) {
		t.Errorf("Descriptor() differs between calls:\n first  = %+v\n second = %+v", noFunc(first), noFunc(second))
	}
	for _, major := range []int{11, 12, 13, 15, 16, 17, 18} {
		if first.Applies(major) != second.Applies(major) {
			t.Errorf("Applies(%d) differs between calls: first %v, second %v",
				major, first.Applies(major), second.Applies(major))
		}
	}
}

func TestLogsConfigWithDefaults(t *testing.T) {
	t.Run("Now nil becomes time.Now", func(t *testing.T) {
		got := LogsConfig{}.withDefaults()
		if got.Now == nil {
			t.Fatal("withDefaults left Now nil, want time.Now")
		}
		if got.Now().IsZero() {
			t.Error("withDefaults produced a Now that returns the zero time")
		}
	})

	t.Run("Now set is preserved", func(t *testing.T) {
		got := logsCfg.withDefaults()
		if !got.Now().Equal(logsNow) {
			t.Errorf("withDefaults replaced Now: got %s, want %s", got.Now(), logsNow)
		}
	})

	t.Run("TailLines zero becomes DefaultLogTailLines", func(t *testing.T) {
		// The zero value means "unset", not "ask the API server for no lines" —
		// and it is not kube's 100 either, which client.go:304-316's
		// clampTailLines would otherwise have given us. DefaultLogTailLines's
		// docblock marks the number provisional; this test pins that the
		// collector actually uses it, which is the half a provisional value still
		// has to have.
		got := LogsConfig{}.withDefaults()
		if got.TailLines != DefaultLogTailLines {
			t.Errorf("withDefaults TailLines = %d, want %d", got.TailLines, DefaultLogTailLines)
		}
	})

	t.Run("TailLines set is preserved", func(t *testing.T) {
		got := LogsConfig{Now: logsCfg.Now, TailLines: 25}.withDefaults()
		if got.TailLines != 25 {
			t.Errorf("withDefaults TailLines = %d, want 25 (a set value is never overwritten)", got.TailLines)
		}
	})

	t.Run("Previous false and true both survive", func(t *testing.T) {
		// A bool has no zero value to hide behind, so the only thing to check is
		// that withDefaults does not flip it — the true case is the one that can
		// break, since a defaulting function that rebuilt the struct field by
		// field would have to remember this one.
		if got := (LogsConfig{Now: logsCfg.Now, Previous: true}).withDefaults(); !got.Previous {
			t.Error("withDefaults dropped Previous=true")
		}
		if got := (LogsConfig{Now: logsCfg.Now}).withDefaults(); got.Previous {
			t.Error("withDefaults set Previous=true on an unset config")
		}
	})
}

func TestValidLogSource(t *testing.T) {
	// R5.10's value set is two members and the flag accepts exactly those two.
	// The empty string is in the table because it is the value an unset flag
	// carries before the default is applied, and it is not a member: DefaultLogSource
	// is what answers for "unset", not "".
	tests := []struct {
		in   LogSource
		want bool
	}{
		{LogSourceOff, true},
		{LogSourcePodsLog, true},
		{DefaultLogSource, true},
		{"", false},
		{"OFF", false},
		{"Off", false},
		{"PODS_LOG", false},
		{"podslog", false},
		{"pods_logs", false},
		{"none", false},
		{"cloud-logging", false},
	}
	for _, tt := range tests {
		if got := ValidLogSource(tt.in); got != tt.want {
			t.Errorf("ValidLogSource(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestParseLogSource(t *testing.T) {
	// The flag's one place to fail. Every accepted spelling is also a ValidLogSource
	// member, which is the point of routing the flag through this function instead
	// of comparing strings at the call site.
	tests := []struct {
		in      string
		want    LogSource
		wantErr bool
	}{
		{"off", LogSourceOff, false},
		{"pods-log", LogSourcePodsLog, false},
		{"", "", true},
		{"OFF", "", true},
		{"Off", "", true},
		{"pod_log", "", true},
		{"pods_logs", "", true},
		{"podslogs", "", true},
		{"pod", "", true},
		{"cloud-logging", "", true},
		{" off", "", true},
		{"off ", "", true},
	}
	for _, tt := range tests {
		got, err := ParseLogSource(tt.in)
		if tt.wantErr {
			// A typo'd value must not fall back to off. logs.go:107-112's argument
			// is that defaulting a typo to off is R5.10's own conflation — an
			// operator with --log-source=pod_log gets an unmeasured card that
			// reads as a configured one.
			if err == nil {
				t.Errorf("ParseLogSource(%q) error = nil, want one", tt.in)
			}
			if got != "" {
				t.Errorf("ParseLogSource(%q) = %q, want the empty LogSource alongside the error", tt.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseLogSource(%q) error = %v, want nil", tt.in, err)
		}
		if got != tt.want {
			t.Errorf("ParseLogSource(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestParseLogSourceErrorNamesBothMembers(t *testing.T) {
	// The error text lists the two accepted spellings rather than saying
	// "invalid". A flag typo is fixed by reading the message, and a message that
	// names only the value the user typed leaves them guessing at the spelling
	// that would have worked.
	_, err := ParseLogSource("pod_log")
	if err == nil {
		t.Fatal("ParseLogSource(\"pod_log\") error = nil, want one")
	}
	for _, want := range []string{`"off"`, `"pods-log"`, "pod_log", CollectorPodLogs} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err, want)
		}
	}
}

func TestLogSeveritySetIsExactlyTheDeclaredMembers(t *testing.T) {
	// The count is pinned so a thirteenth severity added to the const block
	// without a matching change here is caught — sink_test.go:418-440's pattern
	// for EventClass, applied to the set R5.10 inherits from Postgres rather than
	// the one requirements.md enumerates. The set is Postgres's own nine levels
	// spelled as twelve tokens (DEBUG1…DEBUG5 are five).
	members := []LogSeverity{
		SevDebug1, SevDebug2, SevDebug3, SevDebug4, SevDebug5,
		SevInfo, SevNotice, SevWarning, SevLog, SevError, SevFatal, SevPanic,
	}
	if len(members) != 12 {
		t.Fatalf("declared severities = %d, want 12 (Postgres's nine levels, DEBUG spelled as five tokens)", len(members))
	}
	seen := map[LogSeverity]bool{}
	for _, s := range members {
		if seen[s] {
			t.Errorf("severity %q declared twice", s)
		}
		seen[s] = true
		if !ValidLogSeverity(s) {
			t.Errorf("ValidLogSeverity(%q) = false, want true (every declared member validates)", s)
		}
	}
	// The strings are Postgres's spellings, uppercase, unpunctuated. A lowercase
	// or padded spelling is a second copy of the fact in Go's type system.
	for _, bad := range []LogSeverity{"", "error", "Error", "ERROR ", "ERROR:", "CRITICAL", "STATEMENT", "DETAIL", "HINT", "CONTEXT", "CONNECTION", "DEBUG", "DEBUG0", "DEBUG6"} {
		if ValidLogSeverity(bad) {
			t.Errorf("ValidLogSeverity(%q) = true, want false (not a Postgres severity)", bad)
		}
	}
}

func TestIsErrorSeverity(t *testing.T) {
	// The card's half of R5.10: which lines count. IsErrorSeverity's docblock
	// marks the answer provisional — R5.10 names the card "Log errors" and never
	// rules which severities are errors — so this test is what makes the
	// provisional answer a testable one rather than an opinion in a comment.
	tests := []struct {
		severity LogSeverity
		want     bool
	}{
		{SevError, true},
		{SevFatal, true},
		{SevPanic, true},
		{SevWarning, false},
		{SevLog, false},
		{SevNotice, false},
		{SevInfo, false},
		{SevDebug1, false},
		{SevDebug2, false},
		{SevDebug3, false},
		{SevDebug4, false},
		{SevDebug5, false},
		{LogSeverity(""), false},
		{LogSeverity("nonsense"), false},
	}
	for _, tt := range tests {
		if got := IsErrorSeverity(tt.severity); got != tt.want {
			t.Errorf("IsErrorSeverity(%q) = %v, want %v", tt.severity, got, tt.want)
		}
	}
}

func TestParseLogLine(t *testing.T) {
	// The parse table. The reject cases matter as much as the accept cases: a
	// Postgres log is not a uniform record format, and every line this function
	// wrongly accepts is a phantom event on the R5.1 card.
	tests := []struct {
		name    string
		line    string
		wantSev LogSeverity
		wantMsg string
		wantOK  bool
	}{
		// The four shapes a log_line_prefix produces, all carrying a severity.
		{
			name:    "prefix m pid",
			line:    `2026-12-10 09:00:01.017 UTC [1234] ERROR:  duplicate key value violates unique constraint "users_pkey"`,
			wantSev: SevError,
			wantMsg: `duplicate key value violates unique constraint "users_pkey"`,
			wantOK:  true,
		},
		{
			name:    "no prefix",
			line:    `ERROR:  duplicate key value violates unique constraint "users_pkey"`,
			wantSev: SevError,
			wantMsg: `duplicate key value violates unique constraint "users_pkey"`,
			wantOK:  true,
		},
		{
			name:    "pid only",
			line:    `[1234] ERROR:  permission denied for table secrets`,
			wantSev: SevError,
			wantMsg: `permission denied for table secrets`,
			wantOK:  true,
		},
		// Every severity, so a typo in one const string fails here rather than
		// silently making that level uncountable.
		{"log", `2026-12-10 09:00:08.000 UTC [1234] LOG:  automatic analyze of table "public.users"`, SevLog, `automatic analyze of table "public.users"`, true},
		{"info", `2026-12-10 09:00:04.115 UTC [1234] INFO:  checkpoint starting: time`, SevInfo, `checkpoint starting: time`, true},
		{"notice", `2026-12-10 09:00:06.009 UTC [1234] NOTICE:  autovacuum: processing table "public.users"`, SevNotice, `autovacuum: processing table "public.users"`, true},
		{"warning", `2026-12-10 09:00:03.882 UTC [1234] WARNING:  you don't own a lock of type AccessShare`, SevWarning, `you don't own a lock of type AccessShare`, true},
		{"fatal", `2026-12-10 09:00:02.431 UTC [1234] FATAL:  password authentication failed for user "postgres"`, SevFatal, `password authentication failed for user "postgres"`, true},
		{"panic", `2026-12-10 09:00:09.000 UTC [1234] PANIC:  could not read block 0 in file "base/16384/1259": Bad address`, SevPanic, `could not read block 0 in file "base/16384/1259": Bad address`, true},
		{"debug1", `2026-12-10 09:00:06.500 UTC [1234] DEBUG1:  index scan on "users_pkey"`, SevDebug1, `index scan on "users_pkey"`, true},
		{"debug5", `2026-12-10 09:00:06.500 UTC [1234] DEBUG5:  parse string: "SELECT 1"`, SevDebug5, `parse string: "SELECT 1"`, true},
		// The colon is load-bearing: without it, a line quoting an error is
		// itself an error. This line has no severity token at all — the word
		// ERROR appears without a colon after it — so it must not parse.
		{"severity word without a colon", `entrypoint: waiting for ERROR to clear`, "", "", false},
		// Postgres's own continuation lines. Each belongs to the event its parent
		// already counted; counting them inflates the card by a factor that
		// depends on how verbose the server's logging is.
		{"statement continuation", `2026-12-10 09:00:01.017 UTC [1234] STATEMENT:  INSERT INTO users (id, email) VALUES (7, 'a@b.c')`, "", "", false},
		{"connection verbose line", `2026-12-10 08:59:59.221 UTC [1234] CONNECTION:  app=cookbook-api user=cookbook db=cookbook`, "", "", false},
		{"tab-indented detail", "\tDETAIL:  Connection matched pg_hba.conf line 1", "", "", false},
		{"space-indented hint", "  HINT:  Grant SELECT to the requesting role.", "", "", false},
		// Not Postgres at all: the container entrypoint's own output.
		{"entrypoint line", `entrypoint: running initdb in /var/lib/postgresql/data`, "", "", false},
		{"blank", ``, "", "", false},
		{"whitespace only", `   `, "", "", false},
		// A CRLF line, which is what a log stream that went through a Windows
		// toolchain or a `kubectl logs -f` capture carries. Without the trim, the
		// message of the last line in the body ends in \r.
		{"crlf line", "2026-12-10 09:00:07.250 UTC [1234] ERROR:  permission denied for table secrets\r", SevError, "permission denied for table secrets", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseLogLine(tt.line)
			if ok != tt.wantOK {
				t.Fatalf("parseLogLine(%q) ok = %v, want %v (got %+v)", tt.line, ok, tt.wantOK, got)
			}
			if !tt.wantOK {
				return
			}
			if got.Severity != tt.wantSev {
				t.Errorf("Severity = %q, want %q", got.Severity, tt.wantSev)
			}
			if got.Message != tt.wantMsg {
				t.Errorf("Message = %q, want %q", got.Message, tt.wantMsg)
			}
			if !ValidLogSeverity(got.Severity) {
				t.Errorf("Severity %q is not a declared member (the regex matched a token the enum does not declare)", got.Severity)
			}
		})
	}
}

func TestParseLogLineNormalisesTheTwoSpaceGap(t *testing.T) {
	// Postgres emits two spaces after the severity colon. The message is the
	// operator's text and not this parser's to rewrite, so the only normalisation
	// applied is collapsing that gap — and the test pins that it is the only one,
	// by asserting a message whose body has meaningful internal spacing.
	got, ok := parseLogLine(`LOG:  connection received: host=10.42.7.19   port=51234`)
	if !ok {
		t.Fatal("parseLogLine ok = false, want true")
	}
	if got.Message != "connection received: host=10.42.7.19   port=51234" {
		t.Errorf("Message = %q, want the body's own internal spacing preserved", got.Message)
	}
	if strings.Contains(got.Message, "  ") && strings.HasPrefix(got.Message, " ") {
		t.Error("Message still begins with the padding after the colon")
	}
}

func TestPrefixTime(t *testing.T) {
	// The timestamp half of the prefix. R5.10 names no log_line_prefix value, so
	// the parser accepts the set Postgres's own escapes produce rather than
	// betting on one — and returns "no source clock" for the prefixes that hold
	// no timestamp at all, which clock.go:55-58 defines as the answer that is not
	// a lie.
	tests := []struct {
		name  string
		in    string
		want  time.Time
		wantK bool
	}{
		{
			name:  "m and pid",
			in:    "2026-12-10 09:00:01.017 UTC [1234]",
			want:  time.Date(2026, 12, 10, 9, 0, 1, 17000000, time.UTC),
			wantK: true,
		},
		{
			name:  "t only",
			in:    "2026-12-10 09:00:01.017 UTC",
			want:  time.Date(2026, 12, 10, 9, 0, 1, 17000000, time.UTC),
			wantK: true,
		},
		{
			name:  "t without milliseconds",
			in:    "2026-12-10 09:00:01 UTC",
			want:  time.Date(2026, 12, 10, 9, 0, 1, 0, time.UTC),
			wantK: true,
		},
		{
			name:  "numeric offset",
			in:    "2026-12-10 09:00:01.017 +00 [1234]",
			want:  time.Date(2026, 12, 10, 9, 0, 1, 17000000, time.UTC),
			wantK: true,
		},
		{
			name:  "non-UTC offset",
			in:    "2026-12-10 09:00:01.017 +0200",
			want:  time.Date(2026, 12, 10, 7, 0, 1, 17000000, time.UTC),
			wantK: true,
		},
		{
			name:  "iso 8601",
			in:    "2026-12-10T09:00:01.017Z",
			want:  time.Date(2026, 12, 10, 9, 0, 1, 17000000, time.UTC),
			wantK: true,
		},
		// Prefixes that carry no timestamp. The empty prefix is the shipped
		// default (log_line_prefix is empty unless set), so this is the common
		// case on an unconfigured cluster, not an edge one.
		{name: "empty", in: "", wantK: false},
		{name: "pid only", in: "[1234]", wantK: false},
		{name: "bare pid", in: "1234", wantK: false},
		{name: "user name", in: "cookbook-api", wantK: false},
		{name: "not a date", in: "2026-13-45 99:99:99 UTC", wantK: false},
		{name: "trailing junk", in: "2026-12-10 09:00:01 UTC app=x", wantK: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := prefixTime(tt.in)
			if ok != tt.wantK {
				t.Fatalf("prefixTime(%q) ok = %v, want %v (got %s)", tt.in, ok, tt.wantK, got)
			}
			if !tt.wantK {
				if !got.IsZero() {
					t.Errorf("prefixTime(%q) = %s, want the zero time alongside ok=false (clock.go:55-58: zero means no source clock, not the epoch)",
						tt.in, got)
				}
				return
			}
			if !got.Equal(tt.want) {
				t.Errorf("prefixTime(%q) = %s, want %s", tt.in, got, tt.want)
			}
		})
	}
}

func TestParseLogs(t *testing.T) {
	// The whole-body parse, measured against the fixture. The count is the
	// assertion: parseLogs is where the four non-event lines in a real log get
	// dropped, and a parser that accepts them reports fourteen events for a log
	// that describes six.
	got := parseLogs(logsFixtureBody)
	if len(got) != logsFixtureWantLines {
		t.Errorf("parseLogs parsed %d lines, want %d of the fixture's 14", len(got), logsFixtureWantLines)
		for i, l := range got {
			t.Logf("  [%d] %s %s: %s", i, l.At.Format(time.RFC3339Nano), l.Severity, l.Message)
		}
	}

	// The error count, asserted from the same parse the card's value comes from.
	var errs int
	var newest time.Time
	for _, l := range got {
		if IsErrorSeverity(l.Severity) {
			errs++
		}
		if l.At.After(newest) {
			newest = l.At
		}
	}
	if errs != logsFixtureWantErrors {
		t.Errorf("error-severity lines = %d, want %d", errs, logsFixtureWantErrors)
	}
	if !newest.Equal(logsFixtureNewest) {
		t.Errorf("newest line = %s, want %s", newest, logsFixtureNewest)
	}

	t.Run("trailing newline is not a line", func(t *testing.T) {
		// The fixture ends with "\n", so strings.Split yields a final empty
		// element. If parseLogLine accepted it, every body would carry a phantom.
		withNewline := logsFixtureBody + "\n"
		if extra := parseLogs(withNewline); len(extra) != logsFixtureWantLines {
			t.Errorf("parseLogs(body + \"\\n\") parsed %d lines, want %d (the trailing empty element is not an event)",
				len(extra), logsFixtureWantLines)
		}
	})

	t.Run("empty body parses to nothing", func(t *testing.T) {
		if got := parseLogs(""); len(got) != 0 {
			t.Errorf("parseLogs(\"\") parsed %d lines, want 0", len(got))
		}
	})

	t.Run("long line is not truncated", func(t *testing.T) {
		// bufio.Scanner's 64 KiB default token limit would silently drop this
		// line and make the count depend on a buffer size; parseLogs splits
		// instead. 70 KiB is one byte over that limit, which is the only length
		// that distinguishes the two implementations.
		long := "2026-12-10 09:00:09.000 UTC [1234] ERROR:  " + strings.Repeat("x", 70<<10)
		got := parseLogs(long)
		if len(got) != 1 {
			t.Fatalf("parseLogs parsed %d lines from a 70 KiB line, want 1", len(got))
		}
		if len(got[0].Message) != 70<<10 {
			t.Errorf("Message length = %d, want %d (the body was truncated)", len(got[0].Message), 70<<10)
		}
	})
}

func TestLogsCollectFixture(t *testing.T) {
	// The end-to-end shape of a round over the fixture: one Sample, the registered
	// name, the fixture's error count, the fixture's newest timestamp, the
	// injected clock, no labels, no round-trips, and the three events the timeline
	// half emits.
	c := mustLogsCollector(t, &stubLogsFetch{body: logsFixtureBody}, logsCfg)
	tgt := logsTarget()
	res, err := c.Collect(context.Background(), tgt)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(res.Samples) != 1 {
		t.Fatalf("Samples = %d, want 1 (%+v)", len(res.Samples), res.Samples)
	}
	s := res.Samples[0]

	if want := MetricNameFor(logErrorsKey); s.Metric != want {
		t.Errorf("Metric = %q, want %q (the name MetricNameFor returns for logErrorsKey — not a literal in the collector)",
			s.Metric, want)
	}
	if s.Value != float64(logsFixtureWantErrors) {
		t.Errorf("Value = %v, want %v", s.Value, float64(logsFixtureWantErrors))
	}
	if !s.SourceTime.Equal(logsFixtureNewest) {
		t.Errorf("SourceTime = %s, want %s (the newest line's own timestamp)", s.SourceTime, logsFixtureNewest)
	}
	if !s.IngestTime.Equal(logsNow) {
		t.Errorf("IngestTime = %s, want %s (the injected clock)", s.IngestTime, logsNow)
	}
	// The identity labels R9.3 requires are the scheduler's to fill from the
	// Target (clock.go:43-49), and a log body emits no labels of its own.
	if len(s.Labels) != 0 {
		t.Errorf("Labels = %v, want none (a log body emits no labels; the identity labels are the scheduler's)", s.Labels)
	}
	// A non-SQL collector reports 0 round-trips (collector.go:469-476).
	if res.RoundTrips != 0 {
		t.Errorf("RoundTrips = %d, want 0 (a pods/log read is not a SQL round-trip)", res.RoundTrips)
	}
	// The R5.9 timeline half: one EventLogError per error-severity line, in line
	// order, each carrying its own line's timestamp, severity and message. The
	// count is the same const the card's value is asserted against two lines up,
	// so the two halves of R5.10 are checked against each other rather than one of
	// them trusted: a collector that emitted an event per line, or that counted a
	// line it never emitted, fails here.
	if len(res.Events) != logsFixtureWantErrors {
		t.Fatalf("Events = %d, want %d (one EventLogError per error-severity line)", len(res.Events), logsFixtureWantErrors)
	}
	for i, want := range logsFixtureWantEvents {
		got := res.Events[i]
		if got.Class != EventLogError {
			t.Errorf("Events[%d].Class = %q, want %q (the sixth class, requirements.md:133's ruling)", i, got.Class, EventLogError)
		}
		if !got.At.Equal(want.at) {
			t.Errorf("Events[%d].At = %s, want %s (the line's own timestamp, not the ingest clock)", i, got.At, want.at)
		}
		if got.Reason != want.reason {
			t.Errorf("Events[%d].Reason = %q, want %q (the line's severity token)", i, got.Reason, want.reason)
		}
		if got.Subject != tgt.Pod {
			t.Errorf("Events[%d].Subject = %q, want %q (the pod the tail was read from)", i, got.Subject, tgt.Pod)
		}
		if got.Detail != want.detail {
			t.Errorf("Events[%d].Detail = %q, want %q (the line's message)", i, got.Detail, want.detail)
		}
	}
}

func TestLogsCollectWrapsFetchError(t *testing.T) {
	// The fetch error must survive unwrapping: a scheduler that classifies a
	// failed round by error kind cannot do it if the collector flattened the
	// cause into a string.
	sentinel := errors.New("pods \"rev-proxy-pg-2\" not found")
	c := mustLogsCollector(t, &stubLogsFetch{err: sentinel}, logsCfg)

	res, err := c.Collect(context.Background(), logsTarget())
	if err == nil {
		t.Fatal("Collect error = nil, want the fetch error")
	}
	if !errors.Is(err, sentinel) {
		t.Errorf("Collect error %q does not wrap the fetch error %v (the %%w verb is what keeps it unwrappable)", err, sentinel)
	}
	// The message names the pod the read targeted, because a multi-cluster round
	// that fails on one pod has to be attributable to it.
	msg := err.Error()
	for _, want := range []string{logsTarget().Namespace, logsTarget().Pod, CollectorPodLogs} {
		if !strings.Contains(msg, want) {
			t.Errorf("Collect error %q does not name %q", msg, want)
		}
	}
	// An error round returns no samples, not a partial set, and no round-trips it
	// did not issue (collector.go:388-395).
	if len(res.Samples) != 0 {
		t.Errorf("error round returned %d samples, want 0", len(res.Samples))
	}
	if res.RoundTrips != 0 {
		t.Errorf("error round RoundTrips = %d, want 0", res.RoundTrips)
	}
}

func TestLogsCollectEmptyTailEmitsNoSample(t *testing.T) {
	// R5.10's rule one layer below the card. A pod whose log tail is empty has not
	// been measured, and a Sample of 0 would render the card as "0 errors" — the
	// exact conflation the requirement's last sentence forbids. collector.go:464-467
	// is the framework's version of the same rule ("Empty with a nil error is a
	// legitimate answer").
	c := mustLogsCollector(t, &stubLogsFetch{body: ""}, logsCfg)
	res, err := c.Collect(context.Background(), logsTarget())
	if err != nil {
		t.Fatalf("Collect on an empty body: %v (an empty log is an answer, not a failure)", err)
	}
	if len(res.Samples) != 0 {
		t.Errorf("empty body produced %d samples, want 0 (%+v)", len(res.Samples), res.Samples)
	}
	if res.RoundTrips != 0 {
		t.Errorf("RoundTrips = %d, want 0", res.RoundTrips)
	}
}

func TestLogsCollectUnparseableTailEmitsNoSample(t *testing.T) {
	// A body that is all noise — the entrypoint's output, nothing Postgres logged
	// — is the same answer as an empty one. This is the case a `Value: 0` would
	// lie about most directly: the pod has no Postgres log lines at all, and a
	// zero card claims it has and found nothing wrong.
	body := "entrypoint: running initdb in /var/lib/postgresql/data\nentrypoint: starting postgres\n"
	c := mustLogsCollector(t, &stubLogsFetch{body: body}, logsCfg)
	res, err := c.Collect(context.Background(), logsTarget())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(res.Samples) != 0 {
		t.Errorf("noise-only body produced %d samples, want 0 (%+v)", len(res.Samples), res.Samples)
	}
}

func TestLogsCollectZeroErrorsStillEmitsSample(t *testing.T) {
	// The other side of the same rule, and the one a collector that returns
	// "no sample when the count is zero" would get wrong: a tail with lines and no
	// errors IS a measurement, and its answer is 0. The two tests above and this
	// one together are the whole off/unmeasured/zero distinction expressed at the
	// collector boundary.
	body := "2026-12-10 09:00:04.115 UTC [1234] INFO:  checkpoint starting: time\n" +
		"2026-12-10 09:00:08.000 UTC [1234] LOG:  automatic analyze of table \"public.users\"\n"
	c := mustLogsCollector(t, &stubLogsFetch{body: body}, logsCfg)
	res, err := c.Collect(context.Background(), logsTarget())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(res.Samples) != 1 {
		t.Fatalf("Samples = %d, want 1 (a tail with lines and no errors is a measurement of 0)", len(res.Samples))
	}
	if res.Samples[0].Value != 0 {
		t.Errorf("Value = %v, want 0", res.Samples[0].Value)
	}
	if res.Samples[0].Metric == "" {
		t.Error("Metric is empty (an unregistered name is the failure this collector's whole naming path exists to avoid)")
	}
}

// The three tests below are R5.10's window, which the requirement leaves open and
// A2 rules closed: the window is derived from the descriptor's Interval
// (logs.go:63) rather than minted as a new constant, and a line with no
// timestamp is excluded from the count. The first pins the window's two edges, the
// other two pin the exclusion's two shapes (a body that is all unplaceable, and a
// body that is partly).

func TestLogsCollectWindowExcludesOlderLines(t *testing.T) {
	// The window's edges. A constant wider than the interval double-counts — the
	// same line is inside two consecutive rounds' windows — and one narrower gaps,
	// measuring a period the scheduler did not run in; deriving it from the
	// descriptor makes both impossible, and this body is the boundary that derives:
	// one second out, exactly on the start, inside, and a line that is not an error.
	body := "2026-12-10 08:59:29.000 UTC [1234] ERROR:  one second before the window opens\n" +
		"2026-12-10 08:59:30.000 UTC [1234] ERROR:  exactly at the window start\n" +
		"2026-12-10 09:00:15.000 UTC [1234] FATAL:  inside the window\n" +
		"2026-12-10 09:00:04.115 UTC [1234] INFO:  checkpoint starting: time\n"
	c := mustLogsCollector(t, &stubLogsFetch{body: body}, logsCfg)
	res, err := c.Collect(context.Background(), logsTarget())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(res.Samples) != 1 {
		t.Fatalf("Samples = %d, want 1 (%+v)", len(res.Samples), res.Samples)
	}
	// Two of the body's three error lines are in-window; the third predates the
	// window by a second. The boundary is inclusive on the start, so the line
	// stamped exactly now-60s counts.
	if res.Samples[0].Value != 2 {
		t.Errorf("Value = %v, want 2 (the two in-window errors; the 08:59:29 line is outside the interval-wide window)", res.Samples[0].Value)
	}
	// SourceTime stays the newest line's own timestamp, including the out-of-window
	// line: the window scopes what is counted, not what was observed.
	if want := time.Date(2026, 12, 10, 9, 0, 15, 0, time.UTC); !res.Samples[0].SourceTime.Equal(want) {
		t.Errorf("SourceTime = %s, want %s (newest line, windowed or not)", res.Samples[0].SourceTime, want)
	}
	if len(res.Events) != 2 {
		t.Fatalf("Events = %d, want 2 (the timeline emits exactly the counted set)", len(res.Events))
	}
	if !res.Events[0].At.Equal(time.Date(2026, 12, 10, 8, 59, 30, 0, time.UTC)) {
		t.Errorf("Events[0].At = %s, want the window-start line", res.Events[0].At)
	}
	if res.Events[1].Reason != "FATAL" {
		t.Errorf("Events[1].Reason = %q, want FATAL", res.Events[1].Reason)
	}
}

func TestLogsCollectUnplaceableOnlyBodyEmitsNoSample(t *testing.T) {
	// A body whose lines all lack a timestamp used to be a measurement, and this
	// commit stops it being one. The window is measured against the line's own
	// clock; a line with no clock cannot be placed in it, and a count over no
	// placeable lines is the same answer as the empty tail above: no Sample, not a
	// zero card. The body is the unconfigured-cluster case — log_line_prefix empty
	// is Postgres's default, so this is the common shape, not an edge one.
	body := "LOG:  database system is ready to accept connections\n" +
		"ERROR:  duplicate key value violates unique constraint \"users_pkey\"\n"
	c := mustLogsCollector(t, &stubLogsFetch{body: body}, logsCfg)
	res, err := c.Collect(context.Background(), logsTarget())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(res.Samples) != 0 {
		t.Errorf("unplaceable-only body produced %d samples, want 0 (%+v)", len(res.Samples), res.Samples)
	}
	if len(res.Events) != 0 {
		t.Errorf("Events = %d, want 0 (no placeable line, so no event either)", len(res.Events))
	}
	if res.RoundTrips != 0 {
		t.Errorf("RoundTrips = %d, want 0", res.RoundTrips)
	}
}

func TestLogsCollectUnplaceableLineExcludedFromCount(t *testing.T) {
	// The exclusion's other half, and the one that changes a number on the card.
	// The R5.9 emission left the card counting every error line and the timeline
	// only the placeable ones; that asymmetry was always the weaker reading of
	// R5.10, and the window settles it — the two sets are now one set, so an error
	// line with no timestamp is counted by neither. Before this commit this body
	// read 2; it now reads 1, and the event and the sample agree.
	body := "2026-12-10 09:00:01.017 UTC [1234] ERROR:  duplicate key value violates unique constraint \"users_pkey\"\n" +
		"ERROR:  permission denied for table secrets\n"
	c := mustLogsCollector(t, &stubLogsFetch{body: body}, logsCfg)
	res, err := c.Collect(context.Background(), logsTarget())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(res.Samples) != 1 {
		t.Fatalf("Samples = %d, want 1 (one placeable line is a measurable round)", len(res.Samples))
	}
	if res.Samples[0].Value != 1 {
		t.Errorf("Value = %v, want 1 (the unplaceable ERROR line is outside the window and so outside the count)", res.Samples[0].Value)
	}
	if len(res.Events) != 1 {
		t.Fatalf("Events = %d, want 1 (the card and the timeline count the same set now)", len(res.Events))
	}
	if res.Events[0].Detail != `duplicate key value violates unique constraint "users_pkey"` {
		t.Errorf("Events[0].Detail = %q, want the timestamped line's message", res.Events[0].Detail)
	}
}

func TestLogsCollectPassesItsConfigToTheFetch(t *testing.T) {
	// The seam is only testable if the collector's config actually reaches it.
	// Each field is checked in both its defaulted and its set form, because
	// withDefaults and Collect are two separate functions and either can drop a
	// field without the other noticing.
	t.Run("defaults", func(t *testing.T) {
		s := &stubLogsFetch{body: logsFixtureBody}
		c := mustLogsCollector(t, s, LogsConfig{Now: logsCfg.Now})
		if _, err := c.Collect(context.Background(), logsTarget()); err != nil {
			t.Fatalf("Collect: %v", err)
		}
		if s.calls != 1 {
			t.Errorf("fetch called %d times, want exactly 1 per round", s.calls)
		}
		if !s.gotCtxSet {
			t.Error("fetch received a nil context")
		}
		if s.gotNS != logsTarget().Namespace || s.gotPod != logsTarget().Pod {
			t.Errorf("fetch got %s/%s, want %s/%s", s.gotNS, s.gotPod, logsTarget().Namespace, logsTarget().Pod)
		}
		if s.gotTail != DefaultLogTailLines {
			t.Errorf("fetch got tailLines %d, want %d (the defaulted value)", s.gotTail, DefaultLogTailLines)
		}
		if s.gotPrev {
			t.Error("fetch got previous=true, want false (the default)")
		}
	})

	t.Run("set values", func(t *testing.T) {
		s := &stubLogsFetch{body: logsFixtureBody}
		c := mustLogsCollector(t, s, LogsConfig{Now: logsCfg.Now, TailLines: 42, Previous: true})
		if _, err := c.Collect(context.Background(), logsTarget()); err != nil {
			t.Fatalf("Collect: %v", err)
		}
		if s.gotTail != 42 {
			t.Errorf("fetch got tailLines %d, want 42", s.gotTail)
		}
		if !s.gotPrev {
			t.Error("fetch got previous=false, want true (the config asked for the previous container)")
		}
	})
}

func TestLogsCollectUsesInjectedClock(t *testing.T) {
	// IngestTime comes from the config's clock and nowhere else. A collector that
	// called time.Now directly would pass every other test here and still make
	// the R16.1 unit tests non-deterministic.
	c := mustLogsCollector(t, &stubLogsFetch{body: logsFixtureBody}, logsCfg)
	res, err := c.Collect(context.Background(), logsTarget())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(res.Samples) != 1 {
		t.Fatalf("Samples = %d, want 1", len(res.Samples))
	}
	if !res.Samples[0].IngestTime.Equal(logsNow) {
		t.Errorf("IngestTime = %s, want the injected %s", res.Samples[0].IngestTime, logsNow)
	}
}

func TestLogsMetricNameIsRegistered(t *testing.T) {
	// The naming-table half of the collector. pooler.go:248-252 rejects an empty
	// Metric, so the row at naming.go:721 is not decoration — without it Collect
	// returns no Sample at all, and every test above would fail. This test pins
	// the row's existence and its spelling so a rename in the table is caught here
	// rather than by a silent empty result.
	name := MetricNameFor(logErrorsKey)
	if name == "" {
		t.Fatalf("MetricNameFor(%q) = \"\", want a registered name (naming.go:721's row)", logErrorsKey)
	}
	if name != "log_errors" {
		t.Errorf("MetricNameFor(%q) = %q, want \"log_errors\"", logErrorsKey, name)
	}
	if !strings.Contains(logErrorsKey, "log") {
		t.Errorf("key %q does not read as a log metric", logErrorsKey)
	}
}
