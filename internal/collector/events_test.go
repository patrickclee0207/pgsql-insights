package collector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/syst-m/pgsql-insights/internal/collector/pgversion"
)

// The compile-time half of the contract: the events collector is a Collector,
// checked by the compiler rather than by a test that has to remember to call it.
var _ Collector = (*EventsCollector)(nil)

// eventsNow is the clock every events assertion here is measured against.
//
// It is a file-local clock rather than the package's shared fixedClock
// (database_test.go:77, 2026-11-22T12:30Z) for a reason specific to this
// collector. fixedClock exists so Sample.IngestTime — a field the collector
// *fills* — is a constant the golden assertions can name. Here Now is not a
// stamp, it is the origin the window is measured back from, so it is coupled to
// the fixture's own dates in a way IngestTime never is: the capture below is
// dated 2026-12-10, eighteen days after fixedClock, and a window measured from
// fixedClock would put every captured event in the future. Pinning a clock that
// is one hour after the newest captured event makes "in window" and "out of
// window" both assertable from one fixture.
var eventsNow = time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

// eventsCfg is the config every events test uses: the clock above, and the
// shipped defaults for everything else, so the tests exercise the defaults
// rather than a config of their own.
var eventsCfg = EventsConfig{Now: func() time.Time { return eventsNow }}

// eventsFixtureDir holds the recorded `events` API responses the collector is
// measured against, one file per namespace.
//
// The path is relative to this package and mirrors pooler_test.go:29's
// poolerFixture const. The fixtures live at the repo root so one copy serves
// every package, and the set follows R16.3's rule for this class of artefact
// (requirements.md:303): "The parser is tested against real output rather than a
// hand-written sample, and regressions are detectable offline." These three are
// captured from the reference environment with
// `kubectl get --raw /api/v1/namespaces/<ns>/events`, one per reference
// namespace, and the file is the API's own bytes — not a prettified or reordered
// copy — because the thing under test is this package's decode of that body.
const eventsFixtureDir = "../../testdata/k8s-events"

// eventsFixtureNamespaces is the set the fixture test iterates. It is a list
// rather than an os.ReadDir so a fourth capture has to be added to the test on
// purpose: a directory-scan test silently widens its own coverage, and the
// count of fixtures is then a fact about the filesystem that no assertion owns.
var eventsFixtureNamespaces = []struct {
	ns      string
	cluster string
}{
	{"ai-api-gateway", "rev-proxy-pg"},
	{"cookbook", "cookbook-pg"},
	{"open-webui", "open-webui-pg"},
}

// stubEventsFetch is the EventsFetch seam filled with a canned response.
//
// A struct with a method rather than a closure so the calls it received are
// assertable, for pooler_test.go:53-57's reason: "the seam's contract is not
// only what it returns but what it was asked for, and Target.Address is the only
// place a [non-SQL] collector can learn the URL. A collector that fetched a
// hardcoded [endpoint] instead of tgt.Address would pass a return-value-only
// test."
type stubEventsFetch struct {
	status int
	body   string
	err    error

	calls int
	urls  []string
}

func (s *stubEventsFetch) fetch(_ context.Context, url string) (int, []byte, error) {
	s.calls++
	s.urls = append(s.urls, url)
	return s.status, []byte(s.body), s.err
}

// eventsFixtureBody reads one namespace's recorded response and fails loudly
// rather than skipping: a missing fixture means the collector has no measured
// input, which is the failure the test exists to notice.
func eventsFixtureBody(t *testing.T, ns string) string {
	t.Helper()
	b, err := os.ReadFile(eventsFixtureDir + "/" + ns + ".json")
	if err != nil {
		t.Fatalf("read fixture %s/%s.json: %v", eventsFixtureDir, ns, err)
	}
	return string(b)
}

// eventsTarget builds the S11 target whose Address is the API-server URL for one
// namespace's events — the value collectTargets builds and Collect fetches.
func eventsTarget(ns, cluster string) Target {
	return Target{
		Namespace: ns,
		Cluster:   cluster,
		Address:   "https://10.0.0.1:6443/api/v1/namespaces/" + ns + "/events",
		Source:    SourceK8sEvents,
		PGMajor:   16,
	}
}

// mustEventsCollector builds a collector over a stub and fails instead of
// returning a half-built one, so the tests below never assert against a nil.
func mustEventsCollector(t *testing.T, s *stubEventsFetch, cfg EventsConfig) *EventsCollector {
	t.Helper()
	c, err := NewEventsCollector(s.fetch, cfg)
	if err != nil {
		t.Fatalf("NewEventsCollector: %v", err)
	}
	if c == nil {
		t.Fatal("NewEventsCollector returned a nil collector with a nil error")
	}
	return c
}

func TestNewEventsCollectorRejectsNilFetch(t *testing.T) {
	// The constructor refuses rather than defaulting, for events.go:151-153's
	// reason: there is nothing to default it to, and returning a collector with a
	// nil error would move a start-up failure to a run-time one.
	c, err := NewEventsCollector(nil, eventsCfg)
	if err == nil {
		t.Fatal("NewEventsCollector(nil, ...) error = nil, want one")
	}
	if c != nil {
		t.Errorf("NewEventsCollector(nil, ...) = %v, want nil alongside the error", c)
	}
	// The message names the collector, because this error surfaces in a scheduler
	// log line alongside thirteen other constructors' failures.
	if !strings.Contains(err.Error(), CollectorK8sEvents) {
		t.Errorf("error %q does not name collector %q", err, CollectorK8sEvents)
	}
}

func TestEventsDescriptor(t *testing.T) {
	c := mustEventsCollector(t, &stubEventsFetch{status: http.StatusOK, body: `{"items":[]}`}, EventsConfig{})
	d := c.Descriptor()

	if err := d.Validate(); err != nil {
		t.Fatalf("Descriptor.Validate: %v", err)
	}
	// S243: this test's seven field checks were `d.Name != CollectorK8sEvents`
	// and six more of the same shape, each comparing a field to the very constant
	// the constructor literal copies it from -- an assignment the compiler
	// already guarantees, so the check could only fail by the constant changing,
	// which the check then follows. The table states the values as literals, so
	// it grades the constants against §3.3 and R2.1 instead of against
	// themselves: rename CollectorK8sEvents to "k8s_events" and this fails where
	// the old one silently passed.
	for _, f := range []struct {
		field string
		got   string
		want  string
	}{
		{"Name", d.Name, "k8s-events"},
		{"Interval", d.Interval.String(), "1m0s"},
		{"Source", string(d.Source), "S11"},
		{"Cost", string(d.Cost), "cheap"},
		{"Timeout", d.Timeout.String(), "0s"},
		{"ViewGroups", fmt.Sprint(len(d.ViewGroups)), "0"},
		{"AppliesTo", fmt.Sprint(d.AppliesTo == nil), "true"},
	} {
		if f.got != f.want {
			t.Errorf("Descriptor.%s = %q, want %q", f.field, f.got, f.want)
		}
	}
	for _, major := range pgversion.Majors() {
		if !d.Applies(major) {
			t.Errorf("Applies(%d) = false, want true (nil AppliesTo is AllMajors)", major)
		}
	}
}

func TestEventsDescriptorIsStable(t *testing.T) {
	// R2.1: "It must be side-effect-free and return the same value every call."
	// S243: the old body ran pooler_test.go:190-196's noFunc dance, which exists
	// because pooler's Descriptor carries a non-nil Func and reflect.DeepEqual
	// says two Func values are never equal. This Descriptor has no func field, so
	// noFunc cleared a field that was already nil and both sides were the same
	// value built twice; the Applies loop below it compared first.Applies(m) to
	// second.Applies(m), the same tautology one level down. Compared directly
	// here, with a Collect between the two calls, so the half R2.1 names
	// "side-effect-free" is what's under test rather than the second half.
	c := mustEventsCollector(t, &stubEventsFetch{status: http.StatusOK, body: `{"items":[]}`}, eventsCfg)
	first := c.Descriptor()
	if _, err := c.Collect(context.Background(), eventsTarget("cookbook", "cookbook-pg")); err != nil {
		t.Fatalf("Collect between the two Descriptor calls: %v", err)
	}

	second := c.Descriptor()
	if !reflect.DeepEqual(first, second) {
		t.Errorf("Descriptor() differs across a Collect:\n first  = %+v\n second = %+v", first, second)
	}
}

func TestEventsConfigWithDefaults(t *testing.T) {
	// S243: `got.Window != DefaultEventsWindow` and `got.MaxEvents !=
	// DefaultMaxEvents` restated the two constants withDefaults copies them from
	// (`internal/collector/events.go:77` and `internal/collector/events.go:88`),
	// which is the same tautology the descriptor test had. Stated as literals
	// here so the test grades the defaults against the values R2.1 fixes rather
	// than against the identifiers that carry them.
	got := EventsConfig{}.withDefaults()
	if got.Now == nil {
		t.Fatal("withDefaults left Now nil, want time.Now")
	}
	if got.Now().IsZero() {
		t.Error("withDefaults produced a Now that returns the zero time")
	}
	if got.Window != time.Hour {
		t.Errorf("Window = %s, want 1h0m0s", got.Window)
	}
	if got.MaxEvents != 500 {
		t.Errorf("MaxEvents = %d, want 500", got.MaxEvents)
	}

	// Set values survive: the defaults are a floor, not an override.
	set := EventsConfig{Now: eventsCfg.Now, Window: 90 * time.Minute, MaxEvents: 7}
	if got := set.withDefaults(); got.Window != 90*time.Minute || got.MaxEvents != 7 {
		t.Errorf("withDefaults overrode set values: %+v", got)
	}
	// A negative is treated as unset, not as "no window" or "no cap": both fields
	// are durations/counts with no meaningful negative, and the alternative is a
	// negative window that admits nothing and a negative cap that slices to a
	// panic.
	neg := EventsConfig{Now: eventsCfg.Now, Window: -time.Minute, MaxEvents: -1}
	if got := neg.withDefaults(); got.Window != DefaultEventsWindow || got.MaxEvents != DefaultMaxEvents {
		t.Errorf("withDefaults kept negative values: %+v", got)
	}
}

func TestEventsCollectWrapsFetchError(t *testing.T) {
	// S243: the test's name promises %w wrapping and its body only did
	// strings.Contains on the message, so a production line that formatted the
	// fetch error with %v passed here -- the text is there either way. The
	// sentinel is now the value the stub returns and errors.Is is what proves the
	// wrap exists. The `got.RoundTrips != 0` clause is gone for the same reason
	// it is gone from the fixture test: the error path returns a literal
	// Result{}, so RoundTrips is 0 by construction and cannot be otherwise.
	wantErr := errors.New("dial tcp: connection refused")
	s := &stubEventsFetch{err: wantErr}
	c := mustEventsCollector(t, s, eventsCfg)

	got, err := c.Collect(context.Background(), eventsTarget("cookbook", "cookbook-pg"))
	if err == nil {
		t.Fatalf("Collect error = nil, want one (a fetch that failed is not an empty round)")
	}
	if !errors.Is(err, wantErr) {
		t.Errorf("error %q does not wrap the fetch failure %v", err, wantErr)
	}
	if got.Events != nil {
		t.Errorf("Collect returned %+v alongside an error, want the zero Result", got)
	}
	// The message names the collector and the URL fetched, because this is the
	// line a scheduler log carries and it has to say which target failed.
	msg := err.Error()
	if !strings.Contains(msg, CollectorK8sEvents) || !strings.Contains(msg, s.urls[0]) {
		t.Errorf("error %q does not name both the collector and the fetched URL %q", msg, s.urls[0])
	}
}

func TestEventsCollectRejectsNon200(t *testing.T) {
	// A 401 is the shape this collector will actually meet in a cluster until
	// kube's authenticated GET exists (events.go:101-111), and it is the shape
	// pooler.go:195-198 refuses to turn into an empty round.
	// S243: the expectation used to be rebuilt with
	// fmt.Sprintf("status %d, want %d", status, http.StatusOK) -- the same
	// expression the production line uses -- and matched with Contains, so the
	// test could not notice a collector that checked the status and reported the
	// wrong expectation, nor one that dropped the collector name or the URL. The
	// full strings are literals now and compared with ==. The number, not
	// http.StatusText(status): the production line formats the status with %d, and
	// asserting the reason phrase would fail on a correct error.
	const url = "https://10.0.0.1:6443/api/v1/namespaces/cookbook/events"
	for _, tc := range []struct {
		status int
		want   string
	}{
		{http.StatusUnauthorized, "collector k8s-events: fetch " + url + ": status 401, want 200"},
		{http.StatusInternalServerError, "collector k8s-events: fetch " + url + ": status 500, want 200"},
		{http.StatusNotFound, "collector k8s-events: fetch " + url + ": status 404, want 200"},
	} {
		s := &stubEventsFetch{status: tc.status, body: `{"items":[]}`}
		c := mustEventsCollector(t, s, eventsCfg)

		got, err := c.Collect(context.Background(), eventsTarget("cookbook", "cookbook-pg"))
		if err == nil {
			t.Fatalf("Collect status %d error = nil, want one", tc.status)
		}
		if got.Events != nil {
			t.Errorf("Collect status %d returned %+v alongside an error, want the zero Result", tc.status, got)
		}
		if err.Error() != tc.want {
			t.Errorf("error = %q, want %q", err.Error(), tc.want)
		}
	}
}

func TestEventsCollectRejectsUnparseableBody(t *testing.T) {
	// A 200 whose body is not an EventList is an error, not an empty timeline:
	// the alternative is a gateway's HTML error page decoding into "no events".
	s := &stubEventsFetch{status: http.StatusOK, body: "<html>not json</html>"}
	c := mustEventsCollector(t, s, eventsCfg)

	if _, err := c.Collect(context.Background(), eventsTarget("cookbook", "cookbook-pg")); err == nil {
		t.Fatal("Collect error = nil for an unparseable body, want one")
	} else if !strings.Contains(err.Error(), "decode") {
		t.Errorf("error %q does not name the decode step", err)
	}
}

// TestEventsCollectFixtures is the golden test: for each recorded namespace
// response, the exact Event set Collect must produce.
//
// The expectations are written out rather than derived from the JSON, for
// pooler_test.go:33-38's reason — "a derived assertion is a tautology: a test
// that compares [the output] against whatever the [decoder] returned still passes
// if the [decoder] loses a field. The absolute count is the one that notices."
func TestEventsCollectFixtures(t *testing.T) {
	ts := time.Date // shorthand for the fixture timestamps below

	tests := []struct {
		ns      string
		cluster string
		want    []Event
	}{
		{
			ns:      "ai-api-gateway",
			cluster: "rev-proxy-pg",
			want: []Event{
				{
					Class:   EventK8sEvent,
					At:      ts(2026, 12, 10, 8, 20, 35, 0, time.UTC),
					Reason:  "FailedGetResourceMetric",
					Subject: "apikey-mgr-deployment",
					Detail:  "failed to get cpu utilization: missing request for cpu in container apikey-mgr of Pod apikey-mgr-deployment-59b4fd5985-8dcrr",
				},
				{
					Class:   EventK8sEvent,
					At:      ts(2026, 12, 10, 8, 17, 54, 0, time.UTC),
					Reason:  "nodeAssigned",
					Subject: "apikey-mgr-service",
					Detail:  `announcing from node "um760-1" with protocol "layer2"`,
				},
				{
					Class:   EventK8sEvent,
					At:      ts(2026, 12, 10, 8, 0, 31, 0, time.UTC),
					Reason:  "FailedGetResourceMetric",
					Subject: "apikey-mgr-deployment",
					Detail:  "failed to get cpu utilization: missing request for cpu in container apikey-mgr of Pod apikey-mgr-deployment-59b4fd5985-kf9v7",
				},
			},
		},
		{
			// The empty namespace. An EventList with no items is a valid answer and
			// must produce a nil Events slice, not an error and not a zero-length
			// non-nil one.
			ns:      "cookbook",
			cluster: "cookbook-pg",
			want:    nil,
		},
		{
			ns:      "open-webui",
			cluster: "open-webui-pg",
			want: []Event{
				{
					Class:   EventK8sEvent,
					At:      ts(2026, 12, 10, 8, 17, 54, 0, time.UTC),
					Reason:  "nodeAssigned",
					Subject: "searxng",
					Detail:  `announcing from node "um760-1" with protocol "layer2"`,
				},
			},
		},
	}

	// S243: eventsFixtureNamespaces was declared and never read -- this table
	// repeated its three namespaces without consulting it, so the list existed
	// only as a comment. The table is now checked against it, which is the
	// pairing the var's own docblock says it exists to make explicit: a fourth
	// capture added to one side and not the other fails here.
	var table, declared []string
	for _, tc := range tests {
		table = append(table, tc.ns)
	}
	for _, f := range eventsFixtureNamespaces {
		declared = append(declared, f.ns)
	}
	if !reflect.DeepEqual(table, declared) {
		t.Errorf("fixture table %v, want the namespaces declared in eventsFixtureNamespaces %v", table, declared)
	}

	for _, tc := range tests {
		t.Run(tc.ns, func(t *testing.T) {
			tgt := eventsTarget(tc.ns, tc.cluster)
			s := &stubEventsFetch{status: http.StatusOK, body: eventsFixtureBody(t, tc.ns)}
			c := mustEventsCollector(t, s, eventsCfg)

			got, err := c.Collect(context.Background(), tgt)
			if err != nil {
				t.Fatalf("Collect: %v", err)
			}
			// The one and only fetch went to the target's Address. Everything the
			// projection knows comes from that URL, so a collector that fetched a
			// hardcoded endpoint would pass every other assertion here and fail
			// this one. S243: the old check also asserted len(s.urls) != 1, which
			// the fake guarantees -- stubEventsFetch.fetch increments calls and
			// appends to urls in the same three lines, so the two are equal by
			// construction. And the `got.RoundTrips != 0` clause is gone: the
			// production return sets it to a literal 0, so the assertion restated
			// the code rather than grading it.
			if s.calls != 1 {
				t.Fatalf("fetch calls = %d, want 1", s.calls)
			}
			if s.urls[0] != tgt.Address {
				t.Errorf("fetched %q, want the target's Address %q", s.urls[0], tgt.Address)
			}
			if !eventsEqual(got.Events, tc.want) {
				t.Errorf("Events =\n %+v\nwant\n %+v", got.Events, tc.want)
			}
		})
	}
}

func TestEventTimePrecedence(t *testing.T) {
	// The three-field fallback events.go:301-323 implements, asserted on
	// hand-built events because no single fixture carries all four shapes: the
	// captured ones all have eventTime null and a lastTimestamp, which is the
	// second row of this table.
	a := time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)
	b := time.Date(2026, 12, 2, 2, 0, 0, 0, time.UTC)
	d := time.Date(2026, 12, 3, 3, 0, 0, 0, time.UTC)

	micro := func(t time.Time) metav1.MicroTime { return metav1.MicroTime{Time: t} }
	plain := func(t time.Time) metav1.Time { return metav1.Time{Time: t} }

	tests := []struct {
		name string
		ev   corev1.Event
		want time.Time
		ok   bool
	}{
		{
			name: "eventTime wins when set",
			ev:   corev1.Event{EventTime: micro(a), LastTimestamp: plain(b), FirstTimestamp: plain(d)},
			want: a, ok: true,
		},
		{
			name: "lastTimestamp when eventTime is empty (the captured shape)",
			ev:   corev1.Event{LastTimestamp: plain(b), FirstTimestamp: plain(d)},
			want: b, ok: true,
		},
		{
			name: "firstTimestamp when both above are empty",
			ev:   corev1.Event{FirstTimestamp: plain(d)},
			want: d, ok: true,
		},
		{
			// sink.go:217-219's rule: a zero At sorts the entry to the Unix epoch
			// rather than to now, so the collector omits the event instead of
			// stamping it. ok=false is how it learns to.
			name: "all three empty is not ok",
			ev:   corev1.Event{Reason: "Whatever", Message: "text"},
			want: time.Time{}, ok: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := eventTime(tc.ev)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v", ok, tc.ok)
			}
			if !got.Equal(tc.want) {
				t.Errorf("time = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestEventsWindowFiltersOldEvents(t *testing.T) {
	// One event per side of the cutoff, plus one exactly on it. The boundary is
	// inclusive: cutoff is Now().Add(-Window) and the filter is
	// !at.Before(cutoff), so an event exactly one window old is in. An exclusive
	// comparison would drop it, and the difference is invisible until a fixture
	// puts an event on the line — which is what the 08:00:31 one does for the
	// default window and a 09:00:31 clock.
	cutoff := eventsNow.Add(-time.Hour)
	tests := []struct {
		name string
		at   time.Time
		want bool
	}{
		{"one second inside the window", cutoff.Add(time.Second), true},
		{"exactly on the cutoff", cutoff, true},
		{"one second outside the window", cutoff.Add(-time.Second), false},
		{"a day outside the window", cutoff.Add(-24 * time.Hour), false},
		{"in the future", eventsNow.Add(time.Minute), true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body := eventListJSON(t, corev1.Event{
				ObjectMeta:    metav1.ObjectMeta{Name: "x.1", Namespace: "cookbook"},
				Reason:        "TestEvent",
				Message:       "one event",
				LastTimestamp: metav1.Time{Time: tc.at},
			})
			s := &stubEventsFetch{status: http.StatusOK, body: body}
			c := mustEventsCollector(t, s, eventsCfg)

			got, err := c.Collect(context.Background(), eventsTarget("cookbook", "cookbook-pg"))
			if err != nil {
				t.Fatalf("Collect: %v", err)
			}
			if tc.want && len(got.Events) != 1 {
				t.Errorf("Events = %+v, want the one in-window event", got.Events)
			}
			if !tc.want && len(got.Events) != 0 {
				t.Errorf("Events = %+v, want none (the event is outside the window)", got.Events)
			}
		})
	}
}

func TestEventsCapKeepsNewest(t *testing.T) {
	// Five in-window events, MaxEvents 2. The two kept must be the two newest —
	// which is only true if the sort happens before the cap (events.go:287-294).
	// Capping an unsorted slice and sorting the survivors keeps an arbitrary two.
	base := eventsNow.Add(-30 * time.Minute)
	var items []corev1.Event
	for i := 0; i < 5; i++ {
		items = append(items, corev1.Event{
			ObjectMeta:    metav1.ObjectMeta{Name: "pod." + string(rune('a'+i)), Namespace: "cookbook"},
			Reason:        "E" + string(rune('0'+i)),
			Message:       "event",
			LastTimestamp: metav1.Time{Time: base.Add(time.Duration(i) * time.Minute)},
		})
	}

	s := &stubEventsFetch{status: http.StatusOK, body: eventListJSON(t, items...)}
	c := mustEventsCollector(t, s, EventsConfig{Now: eventsCfg.Now, MaxEvents: 2})

	got, err := c.Collect(context.Background(), eventsTarget("cookbook", "cookbook-pg"))
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(got.Events) != 2 {
		t.Fatalf("len(Events) = %d, want 2 (MaxEvents)", len(got.Events))
	}
	// The newest two are E4 (base+4m) and E3 (base+3m), newest first.
	want := []string{"E4", "E3"}
	for i, reason := range want {
		if got.Events[i].Reason != reason {
			t.Errorf("Events[%d].Reason = %q, want %q (the cap must cost the oldest, not an arbitrary subset)",
				i, got.Events[i].Reason, reason)
		}
	}
}

func TestEventsSkipsEventWithNoContent(t *testing.T) {
	// An event with neither a reason nor a message has nothing to render and
	// nothing to filter on — the two fields Event exists to carry (sink.go:205-212).
	// The not-known rule the same block states for At applies to the content.
	s := &stubEventsFetch{status: http.StatusOK, body: eventListJSON(t,
		corev1.Event{
			ObjectMeta:    metav1.ObjectMeta{Name: "empty.1", Namespace: "cookbook"},
			LastTimestamp: metav1.Time{Time: eventsNow.Add(-time.Minute)},
		},
		corev1.Event{
			ObjectMeta:    metav1.ObjectMeta{Name: "real.1", Namespace: "cookbook"},
			Reason:        "Real",
			Message:       "a real event",
			LastTimestamp: metav1.Time{Time: eventsNow.Add(-2 * time.Minute)},
		},
	)}
	c := mustEventsCollector(t, s, eventsCfg)

	got, err := c.Collect(context.Background(), eventsTarget("cookbook", "cookbook-pg"))
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(got.Events) != 1 {
		t.Fatalf("len(Events) = %d, want 1 (the contentless event is dropped, not published with an empty Reason)",
			len(got.Events))
	}
	if got.Events[0].Reason != "Real" {
		t.Errorf("Events[0].Reason = %q, want %q", got.Events[0].Reason, "Real")
	}
}

func TestEventsCollectDropsUndatedEvent(t *testing.T) {
	// S243: the `if !ok {` at `internal/collector/events.go:245` -- the branch
	// the eventTime failure path feeds -- was the one branch of window no test
	// reached end-to-end, and the reason window was the only function in the file
	// not at 100.0%. TestEventTimePrecedence covers eventTime itself and
	// TestEventsSkipsEventWithNoContent covers the content branch, but every
	// fixture event carries a lastTimestamp, so the !ok continue never ran
	// through Collect. Here it does: an event with a reason and a message but all
	// three timestamps zero must be dropped, not stamped to the Unix epoch.
	s := &stubEventsFetch{status: http.StatusOK, body: eventListJSON(t,
		corev1.Event{
			ObjectMeta: metav1.ObjectMeta{Name: "undated.1", Namespace: "cookbook"},
			Reason:     "NoTimestamps",
			Message:    "an event the collector cannot date",
		},
		corev1.Event{
			ObjectMeta:    metav1.ObjectMeta{Name: "dated.1", Namespace: "cookbook"},
			Reason:        "Dated",
			Message:       "an event with a lastTimestamp",
			LastTimestamp: metav1.Time{Time: eventsNow.Add(-time.Minute)},
		},
	)}
	c := mustEventsCollector(t, s, eventsCfg)

	got, err := c.Collect(context.Background(), eventsTarget("cookbook", "cookbook-pg"))
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(got.Events) != 1 {
		t.Fatalf("len(Events) = %d, want 1 (the undated event is dropped, not stamped to the epoch)", len(got.Events))
	}
	if got.Events[0].Reason != "Dated" {
		t.Errorf("Events[0].Reason = %q, want %q", got.Events[0].Reason, "Dated")
	}
}

func TestEventsCollectUsesInjectedClock(t *testing.T) {
	// The fixture's newest event is 2026-12-10T08:20:35Z. A clock one hour later
	// has it inside the default window; a clock two hours later does not. Same
	// bytes, same collector shape, different clock, different answer — which is
	// the only way to prove the clock is read at all.
	body := eventsFixtureBody(t, "open-webui")

	inWindow := mustEventsCollector(t, &stubEventsFetch{status: http.StatusOK, body: body},
		EventsConfig{Now: func() time.Time { return eventsNow }})
	got, err := inWindow.Collect(context.Background(), eventsTarget("open-webui", "open-webui-pg"))
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(got.Events) != 1 {
		t.Fatalf("len(Events) = %d with a clock 1 h after the event, want 1", len(got.Events))
	}

	outOfWork := mustEventsCollector(t, &stubEventsFetch{status: http.StatusOK, body: body},
		EventsConfig{Now: func() time.Time { return eventsNow.Add(time.Hour) }})
	got, err = outOfWork.Collect(context.Background(), eventsTarget("open-webui", "open-webui-pg"))
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(got.Events) != 0 {
		t.Errorf("len(Events) = %d with a clock 2 h after the event, want 0 (the window is measured from Now)",
			len(got.Events))
	}
}

// eventsEqual compares two Event sets element by element.
//
// reflect.DeepEqual is the wrong instrument for an Event because of At. A
// time.Time carries a location, and the one metav1.Time's UnmarshalJSON produces
// from a "…Z" string is not the one time.Date(…, time.UTC) produces — same
// instant, different *Location, and DeepEqual compares the pointer. The fixture
// run failed on exactly that before this helper existed: `At:2026-12-10
// 00:20:35 -0800 PST` versus the expected `At:2026-12-10 08:20:35 +0000 UTC`,
// which are the same moment. pooler_test.go:372 is the package's existing answer
// (`if !sm.IngestTime.Equal(fixedClock)`); this is that rule lifted to a slice.
func eventsEqual(got, want []Event) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i].Class != want[i].Class || got[i].Reason != want[i].Reason ||
			got[i].Subject != want[i].Subject || got[i].Detail != want[i].Detail {
			return false
		}
		if !got[i].At.Equal(want[i].At) {
			return false
		}
	}
	return true
}

// eventListJSON marshals items into a minimal EventList body.
//
// It goes through encoding/json rather than a hand-written string so the bytes
// the collector decodes are the bytes the API's own shape produces — the same
// reason the fixtures are captured rather than typed (R16.3's rule at
// requirements.md:303).
func eventListJSON(t *testing.T, items ...corev1.Event) string {
	t.Helper()
	b, err := json.Marshal(corev1.EventList{
		TypeMeta: metav1.TypeMeta{Kind: "EventList", APIVersion: "v1"},
		Items:    items,
	})
	if err != nil {
		t.Fatalf("marshal EventList: %v", err)
	}
	return string(b)
}
