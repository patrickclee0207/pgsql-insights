// Package-level note: this is the package's fourth non-SQL collector, and the
// first one the enumeration that lists the others leaves out. pooler.go:4-7
// names the non-SQL set as "inventory (S1), instance-metrics (S3) and
// k8s-events (S11)" — written when those were the three left after pooler.go
// itself, and S10 is not among them. Everything else for S10 shipped long ago:
// collector.go:125-127 declares SourcePodLogs with a docblock naming this
// file's flag and requirement, deploy/plain-yaml/all.yaml:104-107 grants
// pods/log:[get,list] under the comment "R5.10: full Postgres logs. Inert while
// --log-source=off (R12.1)", and requirements.md:134 is the row. The collector
// was the one piece missing.
//
// Two structural choices are stated rather than left implicit, because both are
// places where the spec's drawing and the repo's practice differ and
// architecture.md is A3's file, not one of the documents this commit owns:
//
//   - File name. architecture.md:131 prescribes a `podlogs/` directory for the
//     S10 parser. architecture.md:126 is the same document's record of the
//     alternative — "database.go wal.go replication.go settings.go # shipped as
//     flat files (R2)" — and the package has taken that alternative ever since:
//     every collector here is a flat .go file, and the only directories are the
//     parsers with more than one file (cnpgmetrics, pgbouncer, pgversion,
//     pgxopener, metrictype). This ships as logs.go, the name cmd/pgsi's
//     --log-source flag already implies.
//   - Constant name. collector.go:287-288 says Name is "one of §3.3's collector
//     names; the schedule table is the list", and §3.3's table
//     (architecture.md:80-95) has fourteen rows, none of them S10 — the row
//     exists only in §3.2's source table at architecture.md:63. So there is no
//     §3.3 name to copy and the name comes from §3.5's layout line instead
//     (architecture.md:131, `podlogs`). events.go:40-47 is the precedent for
//     taking a constant from the spec's own string rather than from a file's
//     title case, and for saying so in the docblock.
//
// The requirement's second half — "When off, the card renders `not configured`
// rather than `0`" — is not this file's to implement. It is a rendering rule
// with a named string in requirements.md:201, and the card that renders it is
// A4's; the Go side of that card is A2's. What this file contributes to it is
// that a round with no logs to report produces no Sample at all rather than a
// Sample whose value is 0, which is the same distinction one layer down.
package collector

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// CollectorPodLogs is this collector's name, derived from architecture.md:131's
// `podlogs` for the reason the file header gives.
const CollectorPodLogs = "podlogs"

// PodLogsInterval is this collector's interval.
//
// Neither §3.2's S10 row (architecture.md:63) nor §3.3's table
// (architecture.md:80-95) states one: the source table has no interval column
// and the schedule table has no S10 row. events.go:50-59 meets the same gap on
// the k8s-events row and takes DefaultInterval for the reason it states — the
// framework's own answer for a collector whose schedule row names no duration,
// and the value an R2.3 --interval override falls back to. This does the same,
// and for the same reason states it as a named constant rather than as a
// literal in the Descriptor below.
const PodLogsInterval = DefaultInterval

// LogSource is the value set of cmd/pgsi's --log-source flag (R5.10).
//
// The set lives in the collector package rather than in cmd/pgsi because the
// flag and this collector are two readers of one fact. R5.10's sentence makes
// "off" a configuration state with a rendering attached and `pods-log` the same
// state with a read attached, so a cmd-side string and a collector-side string
// would be two spellings of it, and the only thing a second spelling can add is
// disagreement — sink.go:155-157 makes the identical argument about a per-event
// Source ("a per-event Source would be a second copy of a fact the class already
// fixes"). cmd/pgsi's flag parses through ParseLogSource, so whatever the flag
// accepts is by construction what this package knows.
type LogSource string

const (
	// LogSourceOff is R5.10's default and the state its last sentence is about:
	// no log read happens, and the R5.1 card renders `not configured`.
	LogSourceOff LogSource = "off"
	// LogSourcePodsLog is the only non-off member R5.10 names: read the pod log
	// subresource, which is architecture.md:63's S10 row and what
	// deploy/plain-yaml/all.yaml:104-107 already grants RBAC for.
	LogSourcePodsLog LogSource = "pods-log"
	// DefaultLogSource is R5.10's stated default, in its own words: "(default
	// off)". Named so the flag's default and this package's notion of the unset
	// value cite one place instead of each carrying the literal "off".
	DefaultLogSource = LogSourceOff
)

// ValidLogSource reports whether s is one of the two declared members. Same
// argument as ValidSource's and ValidCostClass's at collector.go:255: an
// unvalidated string becomes a configuration state the spec never declared, and
// R5.10's vocabulary is closed for the same reason R2.1's source list is.
func ValidLogSource(s LogSource) bool {
	switch s {
	case LogSourceOff, LogSourcePodsLog:
		return true
	}
	return false
}

// ParseLogSource turns a flag value into a LogSource, so cmd/pgsi's
// --log-source flag has exactly one place to fail.
//
// An unrecognised value is an error naming both accepted spellings rather than a
// silent fall back to off. A typo'd --log-source=pod_log would otherwise read as
// "logs are off" on a cluster whose operator believes the R5.1 card is
// populated, and R5.10's whole last paragraph is about the difference between an
// unmeasured card and a zero one; defaulting a typo to off is that same
// conflation, moved from the card to the flag.
func ParseLogSource(s string) (LogSource, error) {
	src := LogSource(s)
	if !ValidLogSource(src) {
		return "", fmt.Errorf("collector %s: --log-source %q is not one of %q or %q (R5.10's value set)",
			CollectorPodLogs, s, LogSourceOff, LogSourcePodsLog)
	}
	return src, nil
}

// DefaultLogTailLines is how many lines a round asks the API server for.
//
// Provisional (rule 5): R5.10 names no tail length, so there is no spec value to
// copy, and the number the platform does supply is not one number —
// client.go:304-316's clampTailLines maps 0 to 100 and caps at 10000, and
// client.go:328 caps the response body at 1 MiB regardless of what tailLines
// says. 1000 is this file's own answer: above kube's 100-line default, which is
// sized for a human typing `kubectl logs`, and below the point where the 1 MiB
// read limit truncates the answer on a busy instance so often that the count is
// mostly a measure of the limit. Flagged as provisional rather than invented
// silently; the spec's word replaces it when R5.10 gains one.
const DefaultLogTailLines int64 = 1000

// PodLogsFetch is this collector's read seam, the third instance of the pattern
// pooler.go:74's MetricsFetch and events.go:112's EventsFetch establish: every
// non-SQL collector declares its own named func type for its one read, so the
// production implementation is a method value and every rule in the file is
// testable without a cluster.
//
// The shape differs from those two on purpose. MetricsFetch and EventsFetch are
// both `(ctx, url) (status int, body []byte, err error)` because both wrap
// client.go:300's GetDirect, which returns an HTTP status and a raw body. The
// log read is not that: client.go:318-320's PodLogs goes through the
// authenticated clientset — which is what R5.10's RBAC grant needs, and the
// thing events.go:101-111 names as missing from GetDirect — and returns the log
// text as a string with no status code, because a failed subresource read
// surfaces as an error inside PodLogs (client.go:323-326) rather than as a
// status the caller has to branch on. So the seam mirrors PodLogs, not
// GetDirect.
type PodLogsFetch func(ctx context.Context, namespace, pod string, tailLines int64, previous bool) (string, error)

// LogSeverity is Postgres's log-level vocabulary — the token a log line carries
// before its colon.
//
// The set is Postgres's, not the spec's: R5.10 says "parses Postgres log
// severity lines" and names no enum, so the enum is Postgres's own. The Go
// identifiers are prefixed Sev because the type is four characters and a bare
// `Error` or `Log` at package scope in a package that already has error values
// and a metrics registry is a name worth not minting; the strings are exactly
// what Postgres emits, which is the part R5.10 does fix.
type LogSeverity string

// The LogSeverity constants, one per severity Postgres emits.
const (
	// SevDebug1 … SevDebug5 are Postgres's five DEBUG levels. They are five
	// members because Postgres spells them as five; collapsing them to one would
	// be a smaller enum but not a truer one, and the parser matches the token
	// that is actually on the line.
	SevDebug1 LogSeverity = "DEBUG1"
	SevDebug2 LogSeverity = "DEBUG2"
	SevDebug3 LogSeverity = "DEBUG3"
	SevDebug4 LogSeverity = "DEBUG4"
	SevDebug5 LogSeverity = "DEBUG5"
	// SevInfo, SevNotice and SevWarning are the three levels below an error.
	SevInfo    LogSeverity = "INFO"
	SevNotice  LogSeverity = "NOTICE"
	SevWarning LogSeverity = "WARNING"
	// SevLog is the level an unconfigured cluster emits for everything that is
	// not a statement: "connection received", "checkpoint complete", "database
	// system is ready". It is not an error and the R5.1 card must not count it.
	SevLog LogSeverity = "LOG"
	// SevError, SevFatal and SevPanic are the three the card counts. The
	// distinction between them is Postgres's: an ERROR aborts one statement, a
	// FATAL aborts one session, a PANIC aborts every session. R5.10 names the
	// card "Log errors" without ruling which levels are errors, so all three are
	// counted and the ruling is named in IsErrorSeverity.
	SevError LogSeverity = "ERROR"
	SevFatal LogSeverity = "FATAL"
	SevPanic LogSeverity = "PANIC"
)

// ValidLogSeverity reports whether s is one of the nine declared members. Same
// reason as every other Valid* here: an unvalidated string in a parsed set
// becomes a severity the server never emitted.
func ValidLogSeverity(s LogSeverity) bool {
	switch s {
	case SevDebug1, SevDebug2, SevDebug3, SevDebug4, SevDebug5,
		SevInfo, SevNotice, SevWarning, SevLog, SevError, SevFatal, SevPanic:
		return true
	}
	return false
}

// IsErrorSeverity reports whether a severity counts toward the R5.1 "Log
// errors" card: ERROR, FATAL and PANIC.
//
// Provisional (rule 5): R5.10 names the card "Log errors" and never rules which
// severities are errors, and the three candidates are Postgres's own three
// failure levels. WARNING is excluded because Postgres emits it for conditions
// it considers recoverable and Cloud SQL's card counts error entries, not
// warnings; LOG is excluded because on an unconfigured cluster it carries every
// routine event and counting it would make the card a connection counter. The
// predicate is a function rather than a field on LogSeverity so that when A3
// rules otherwise the change is one switch, not a struct.
func IsErrorSeverity(s LogSeverity) bool {
	switch s {
	case SevError, SevFatal, SevPanic:
		return true
	}
	return false
}

// LogLine is one parsed Postgres log line.
type LogLine struct {
	// At is the line's own timestamp, zero when the line carries no prefix to
	// read one from. Zero means "no source clock", not the Unix epoch —
	// clock.go:55-58 is the field-level statement of that rule and
	// clock.go:76-86 the code that honours it.
	At time.Time
	// Severity is the token the line was matched on.
	Severity LogSeverity
	// Message is the text after the severity token's colon, trimmed.
	Message string
}

// logSeverityRE matches the severity token where a log_line_prefix line puts it
// — the word, then a colon.
//
// The colon is load-bearing. Without it the pattern matches the word "LOG"
// inside a statement body, and the class of log line that most often contains
// the word "ERROR" is the one quoting an error it is reporting: a
// STATEMENT-continuation line carrying "ERROR: duplicate key" would be counted
// as a second error event for the statement that already produced it.
//
// The alternation is ordered longest-first within the DEBUG family only because
// Go's regexp is leftmost-first, not leftmost-longest: with `DEBUG|DEBUG1` the
// pattern would match "DEBUG" inside "DEBUG1:" and report the wrong severity.
// DEBUG[1-5] collapses the five into one branch instead.
var logSeverityRE = regexp.MustCompile(`\b(DEBUG[1-5]|LOG|INFO|NOTICE|WARNING|ERROR|FATAL|PANIC):`)

// logTimeLayouts are the shapes a log_line_prefix timestamp takes.
//
// R5.10 names no log_line_prefix value, so the parser accepts the set Postgres's
// own prefix escapes produce rather than betting on one: %t renders
// "2006-01-02 15:04:05.999 MST" (and the same without milliseconds), %m renders
// the ISO-8601 form with a numeric offset, and a cluster with a hand-written
// prefix uses one of the two with a space-separated offset. A line with no
// prefix at all — the empty default, which is what an unconfigured cluster
// emits — parses with a zero At, which clock.go:55-58 already defines as "no
// source clock to report" rather than as the Unix epoch.
var logTimeLayouts = []string{
	"2006-01-02 15:04:05.999 MST",
	"2006-01-02 15:04:05.999 -0700",
	"2006-01-02 15:04:05 MST",
	"2006-01-02 15:04:05 -0700",
	"2006-01-02T15:04:05.999Z07:00",
	time.RFC3339Nano,
}

// prefixTime reads a timestamp out of the part of a log line before the severity
// token.
//
// The prefix is a run of whatever the cluster's log_line_prefix names — %m, %t,
// %p, %u, %d, %r, %x — and only the timestamp is recoverable without knowing the
// prefix, which R5.10 does not supply. So the two shapes that put the pid in
// brackets are handled by stripping the bracket segment (a leading "[1234] " is
// not a timestamp, and neither is the trailing "UTC [1234]" of the %m [%p] form),
// and everything else is offered to the layouts whole. A prefix that is not a
// timestamp yields a zero At, which is the answer clock.go:55-58 prefers to a
// wrong one.
func prefixTime(prefix string) (time.Time, bool) {
	p := strings.TrimSpace(prefix)
	if i := strings.IndexByte(p, '['); i == 0 {
		if j := strings.IndexByte(p, ']'); j > 0 {
			p = strings.TrimSpace(p[j+1:])
		}
	} else if i > 0 && strings.HasSuffix(p, "]") {
		p = strings.TrimSpace(p[:i])
	}
	for _, layout := range logTimeLayouts {
		if t, err := time.Parse(layout, p); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// parseLogLine parses one line of a pod's log output.
//
// It returns ok=false — not an error — for anything that is not a log event. A
// Postgres log file is not a uniform record format: the lines that follow a
// statement are indented continuations (DETAIL:, CONTEXT:, STATEMENT:, HINT:),
// and a container's log stream also carries lines Postgres never wrote (the
// entrypoint's own output, a postmaster restart banner). All of them are
// "nothing to count", and the caller's job is to count events, so the answer is
// a bool and not an error — the same shape pooler.go's parse uses for a line the
// exposition does not name.
func parseLogLine(line string) (LogLine, bool) {
	line = strings.TrimRight(line, "\r")
	if strings.TrimSpace(line) == "" {
		return LogLine{}, false
	}
	// Postgres indents a statement's continuation lines with a tab, and the
	// container runtime indents what it forwards. Either way the line belongs to
	// the event its parent already counted, and counting it too would report
	// three errors for one failing statement — the R5.1 card inflated by a
	// factor that depends on how verbose the server's logging is.
	if line[0] == ' ' || line[0] == '\t' {
		return LogLine{}, false
	}
	loc := logSeverityRE.FindStringSubmatchIndex(line)
	if loc == nil {
		return LogLine{}, false
	}
	at, _ := prefixTime(line[:loc[0]])
	return LogLine{
		At:       at,
		Severity: LogSeverity(line[loc[2]:loc[3]]),
		// Postgres emits two spaces after the colon ("LOG:  connection
		// received"); TrimSpace collapses that to one and is the only
		// normalisation applied, because the message body is the operator's text
		// and not this parser's to rewrite.
		Message: strings.TrimSpace(line[loc[1]:]),
	}, true
}

// parseLogs splits a log body into the lines it can attribute to an event.
//
// It is a function rather than a loop inside Collect so the parse is testable on
// a fixture string, which is the whole point of the seam above.
func parseLogs(body string) []LogLine {
	var out []LogLine
	// Split on "\n" and trim the "\r" per line rather than using bufio.Scanner,
	// whose 64 KiB default token limit silently drops a long statement line and
	// would make the count depend on a buffer size.
	for _, line := range strings.Split(body, "\n") {
		if l, ok := parseLogLine(line); ok {
			out = append(out, l)
		}
	}
	return out
}

// logErrorsKey is the naming-table key for the value this collector emits.
//
// The name is provisional (rule 5): R9.7's export set does not name it, and
// pooler.go:248-252 is the rule that forces a name anyway — a Sample's Metric
// comes from MetricNameFor and an empty name is rejected, so a collector that
// emits a Sample needs a row in the table. The row is naming.go:721 and its
// `src` field carries the provenance and the provisional marker.
const logErrorsKey = "log_errors"

// LogsConfig is this collector's inputs, the non-SQL counterpart of SQLConfig,
// for the reason pooler.go:76-79 gives for the other two: SQLConfig's fields are
// the SQL half, and a collector that issues no SQL has no business setting an
// application_name.
type LogsConfig struct {
	// Now is the collector's clock — the role SQLConfig.Now, PoolerConfig.Now and
	// EventsConfig.Now each play for their own collector. Here it is the source
	// of Sample.IngestTime, so a test can pin a round without pinning it to a
	// wall clock. Nil means time.Now.
	Now func() time.Time

	// TailLines is how many lines the read asks for. Zero means
	// DefaultLogTailLines; see that constant for why the value is this file's.
	TailLines int64

	// Previous asks for the previous container's logs — the instance pod's output
	// from before its last restart. R5.10 does not name it; it is a parameter of
	// the kube client's own signature (client.go:318-320) and this file's seam
	// mirrors that signature rather than minting a narrower one, so the flag's
	// surface and the client's are not two different questions.
	Previous bool
}

// withDefaults fills the config's nil and zero fields.
func (c LogsConfig) withDefaults() LogsConfig {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.TailLines == 0 {
		c.TailLines = DefaultLogTailLines
	}
	return c
}

// LogsCollector is R5.10's collector: the S10 read, parsed into the count the
// R5.1 "Log errors" card renders.
//
// The two framework rules that only have meaning for a non-SQL collector both
// show up here for the reason pooler.go:116-118 states them: Result.RoundTrips
// is 0 (collector.go:469-476, "A non-SQL collector reports 0"), and
// Descriptor.ViewGroups is empty (collector.go:313-318, "A non-SQL collector
// leaves it empty, which is how the framework tells 'no transactions' from 'one
// empty one'").
type LogsCollector struct {
	fetch PodLogsFetch
	cfg   LogsConfig
	desc  Descriptor
}

// NewLogsCollector builds the S10 collector on top of a fetch func and a config,
// with every unset field resolved by withDefaults.
//
// A nil fetch is an error for pooler.go:137's reason, verbatim applicable: there
// is nothing to default it to, and a collector with no way to issue its one read
// is a collector whose every round fails at run time.
func NewLogsCollector(fetch PodLogsFetch, cfg LogsConfig) (*LogsCollector, error) {
	if fetch == nil {
		return nil, fmt.Errorf("collector %s: PodLogsFetch is required (a logs collector with no fetch cannot read a pod)", CollectorPodLogs)
	}
	c := &LogsCollector{fetch: fetch, cfg: cfg.withDefaults()}
	c.desc = Descriptor{
		Name:     CollectorPodLogs,
		Interval: PodLogsInterval,
		Source:   SourcePodLogs,
		// CostCheap. collector.go:239-241 enumerates the class's members as "an
		// informer read (S1), an HTTP GET on a metrics or status endpoint (S3,
		// S4, S5), or a watch (S11)" and does not name S10 — a gap the enumeration
		// has had since collector.go:125-127 minted the id, and the same gap
		// events.go:163-169 names in its own branch rather than in the shared
		// list. The class is asserted from collector.go:239's rule ("CostCheap
		// costs no SQL round-trip at all"), which a pods/log read satisfies, and
		// from collector.go:228-235's instruction that "every collector ... states
		// its class in its own file" while the vocabulary is still documented as
		// derived. The enumeration itself is not edited here: it is quoted
		// verbatim by events.go:163-165, and changing the quoted text is a cite
		// retarget in a file this commit does not own.
		Cost: CostCheap,
		// AppliesTo nil = AllMajors (collector.go:305-306). The severity tokens
		// are the same on PG 13 and PG 18, so there is no version matrix to
		// consult; the gate on this collector is the flag, not the major.
		AppliesTo: nil,
		// Timeout 0 selects DefaultTimeout, resolved in one place by
		// collector.go:358's EffectiveTimeout, and Validate's rule at
		// collector.go:342-344 is that 0 is legal and negative is not.
		Timeout: 0,
		// Empty by design: no view group, because there is no transaction
		// (collector.go:313-318; Validate's loop at collector.go:345-349 accepts
		// an empty list and rejects an empty entry inside one).
		ViewGroups: nil,
	}
	return c, nil
}

// Descriptor returns the collector's R2.1 declaration.
func (c *LogsCollector) Descriptor() Descriptor { return c.desc }

// Collect reads one pod's log tail and returns the count of error-severity lines
// inside the descriptor's interval as one Sample.
//
// Three steps — fetch, parse, count — and the interesting decision at each is
// what it refuses to emit: the window, the unplaceable line, the empty tail.
func (c *LogsCollector) Collect(ctx context.Context, tgt Target) (Result, error) {
	body, err := c.fetch(ctx, tgt.Namespace, tgt.Pod, c.cfg.TailLines, c.cfg.Previous)
	if err != nil {
		// The error path still returns a Result, and the framework's contract for
		// that shape is collector.go:388-395's: on error the Result must carry the
		// RoundTrips actually issued. This collector issues none, so it returns
		// the zero Result — which is what events.go:206-209 returns for the same
		// reason on the same path.
		return Result{}, fmt.Errorf("collector %s: fetch logs %s/%s: %w",
			CollectorPodLogs, tgt.Namespace, tgt.Pod, err)
	}

	// The name comes from the table, not from a literal, for pooler.go:248-252's
	// reason: an unregistered key yields an empty name, and an empty Metric is
	// the failure collector.go's Validate exists to prevent. Returning no sample
	// is also the only answer that keeps R5.10's off/zero distinction — a Sample
	// with a blank name and a value of 0 would render as a zero card, which is
	// the exact thing the requirement's last sentence forbids.
	name := MetricNameFor(logErrorsKey)
	if name == "" {
		return Result{RoundTrips: 0}, nil
	}

	lines, now := parseLogs(body), c.cfg.Now()
	windowStart := now.Add(-c.desc.Interval)
	var errs, placeable int
	var newest time.Time
	events := make([]Event, 0, len(lines))
	for _, l := range lines {
		if l.At.After(newest) {
			newest = l.At
		}
		if l.At.IsZero() {
			continue
		}
		placeable++
		if IsErrorSeverity(l.Severity) && !l.At.Before(windowStart) && !l.At.After(now) {
			errs++
			events = append(events, Event{Class: EventLogError, At: l.At, Reason: string(l.Severity), Subject: tgt.Pod, Detail: l.Message})
		}
	}

	// The Sample gate is placeable lines, not parsed lines: a body with no
	// placeable line has no clock to window against (collector.go:464-467).
	if placeable == 0 {
		return Result{RoundTrips: 0}, nil
	}

	return Result{
		Samples: []Sample{{
			Metric: name,
			// Labels nil: a log body carries no labels, and the identity labels
			// R9.3 requires (namespace, cluster, pod, instance_role) are the
			// scheduler's to fill from the Target — clock.go:43-49 states that
			// division, and pooler.go:248-252's poolerLabels is the precedent for
			// a non-SQL collector copying only what its source emitted.
			Labels:     nil,
			Value:      float64(errs),
			SourceTime: newest,
			IngestTime: now,
		}},
		RoundTrips: 0,
		// Events: R5.9's timeline half — one EventLogError per in-window
		// error-severity line. The set is now exactly the counted set: a line the
		// window admits is a line with a timestamp, and a line with a timestamp is
		// an event, so the card and the timeline can no longer disagree.
		Events: events,
	}, nil
}
