// events.go is the S11 collector R5.9's ruling created the source id for: the
// `events` API resource in a cluster's namespace, read as the events timeline's
// non-S1 half.
//
// It is the third and last of the three non-SQL collectors pooler.go:4-8 said
// would inherit its shape — "The three remaining non-SQL collectors this file
// precedes — inventory (S1), instance-metrics (S3) and k8s-events (S11) — have
// no opener and no SQLConfig, so the shape this file establishes for 'a
// collector whose source is not a Postgres connection' is the shape they
// inherit." That list read "k8s-events (S4)" until this file landed and now
// reads (S11), the id the ruling at requirements.md:349 settled and that
// collector.go:150 mints: the same widening pooler.go:152-156 records for its
// own cost-class parenthetical, because a comment that names a collector by a
// superseded id is the stale-prose class that note already tracks. The
// fetch-seam shape it inherits is pooler.go:74's MetricsFetch: a function type,
// whose production implementation is a method value, so that "every rule in this
// file [is] testable without a cluster" (pooler.go:72-73).
//
// §3.2's S11 row (docs/requirements/architecture.md:64) states the read as
// "`watch` on the `events` API resource in the cluster's namespace" and names
// what comes back as "the R5.9 timeline's non-S1 half: pod-event records —
// fencing (`cnpg.io/fencedInstances`), promotions (`currentPrimaryTimestamp`),
// image pulls, OOM kills". R2.1's Collector interface has a Collect per
// Descriptor.Interval and no watch primitive, so the watch is delivered the way
// every other non-SQL source's read is: one fetch per round against the
// resource's URL, projected into that round's Result.
package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"time"

	corev1 "k8s.io/api/core/v1"
)

// CollectorK8sEvents is §3.3's name for this collector.
//
// The name is hyphenated for the reason pooler.go:41-44 gives for the set's
// other multi-word name: registry.go:97 forbids two collectors registering one
// name, and §3.3's schedule rows are the naming authority — its k8s-events row
// (docs/requirements/architecture.md:94) reads `k8s-events`, so that is the
// string, not "k8s_events" and not "events".
const CollectorK8sEvents = "k8s-events"

// K8sEventsInterval is §3.3's interval for the k8s-events row.
//
// §3.3's interval column for this row does not hold a duration — it reads
// "watch" (docs/requirements/architecture.md:94) — because the row was written
// for a watch primitive the framework does not have. So there is no §3.3 value
// to copy, and the alternative to stating one is a literal in a struct literal.
// DefaultInterval is the framework's own answer for a row that names no
// duration: collector.go:46 defines it as 60 s, and R2.3's --interval.k8s-events
// override now has a declared default to override rather than an invented one.
const K8sEventsInterval = DefaultInterval

// DefaultEventsWindow is how far back a round reports.
//
// sink.go:244-252 makes this value this file's to set. It rules that the store
// cannot append (that needs "an event id and a retention window that R5.9's row
// does not name and that the ruling did not rule"), and that therefore "the
// k8s-events collector owns its own window and reports the whole of it each
// round" — a decision it explicitly leaves to "Phase 8's decision to make
// alongside the collector that produces the events". This is that collector, in
// Phase 8, so this constant is that decision.
//
// One hour, because it is the width the source itself has. The `events` API
// resource is pruned by the API server's --event-ttl-duration, whose default is
// 1 h: a window wider than that reports everything the API holds and is limited
// by the API rather than by this file, and a narrower one drops events the
// source is still serving. The alternative — Cloud SQL's 7-day timeline — is
// unreachable from one fetch of one namespace and belongs to the store's
// append-with-cap design, which sink.go:240-247 defers.
const DefaultEventsWindow = time.Hour

// DefaultMaxEvents caps the set one round publishes.
//
// The cap is not R5.9's — the row asks for a timeline, which has no length — it
// is the R13.5 class of bound: a namespace with a crash-looping pod produces one
// event per restart, and a namespaced events list carries every one of them
// inside the window. MemSink evicts by size, so an unbounded set here does not
// grow forever, but it does mean one chatty namespace decides how much of every
// other bucket survives. Newest-first, so the cap costs the oldest events and
// the timeline's head is never what gets dropped.
const DefaultMaxEvents = 500

// EventsFetch performs one HTTP GET against an events endpoint and reports the
// status line and the body.
//
// It is pooler.go:74's MetricsFetch shape restated rather than reused because
// the two names describe two different endpoints and the package's convention is
// one named type per collector's read (pooler.go:74, conn.go:85's SecretExists).
// The signature is identical — same parameters, same three return values — and
// the production implementation is the same method value, kube.Client.GetDirect
// (client.go:300), so wiring this in cmd/pgsi is also `kc.GetDirect` with no
// adapter.
//
// The credential is not this call site's business: it rides the transport.
// GetDirect's request goes through kube's `direct` http.Client, which since
// S244 attaches the rest.Config's bearer token as well as its TLS material.
// That matters here because §3.2's S11 row requires "RBAC read on `events`
// (R12.1's default Role already grants it)" and a Role can only match an
// authenticated subject: before that fix every production round this
// collector made answered 401, and it surfaced that as the fetch error it is
// rather than as an empty round. The endpoints whose §3.2 auth rows say
// "none" (S3 on 9187, S4, S5) ignore the header, so attaching it costs them
// nothing. The header belongs to the transport, not to this call site: see
// bearerRoundTripper in internal/kube/client.go.
type EventsFetch func(ctx context.Context, url string) (status int, body []byte, err error)

// EventsConfig is this collector's inputs, the non-SQL counterpart of
// SQLConfig, for the same reason pooler.go:76-79 gives: SQLConfig's fields are
// the SQL half, and a collector that issues no SQL has no business setting an
// application_name.
type EventsConfig struct {
	// Now is R13.11's clock, the role SQLConfig.Now and PoolerConfig.Now each
	// play for their own collectors. Here it is not a timestamp filler — Event.At
	// comes from the event — it is the origin the window is measured back from, so
	// a test can pin a window without pinning a fixture's dates to a wall clock.
	// Nil means time.Now.
	Now func() time.Time

	// Window is how far back a round reports. Zero means DefaultEventsWindow;
	// see that constant for why the value is this file's to own.
	Window time.Duration

	// MaxEvents caps the published set. Zero means DefaultMaxEvents.
	MaxEvents int
}

// EventsCollector is R5.9's collector: the S11 read, projected into the Event
// set the timeline is built from.
//
// The two framework rules that only have meaning for a non-SQL collector both
// show up here for the reason pooler.go:118-123 states them: Result.RoundTrips
// is 0 ("A non-SQL collector reports 0"), and Descriptor.ViewGroups is empty
// ("A non-SQL collector leaves it empty, which is how the framework tells 'no
// transactions' from 'one empty one'").
type EventsCollector struct {
	fetch EventsFetch
	cfg   EventsConfig
	desc  Descriptor
}

// NewEventsCollector builds the S11 collector on top of a fetch func and a
// config, with every unset field resolved by withDefaults.
//
// A nil fetch is an error for pooler.go:132-137's reason, verbatim applicable:
// there is nothing to default it to, and a collector with no way to issue its one
// read is a collector whose every round fails at run time.
func NewEventsCollector(fetch EventsFetch, cfg EventsConfig) (*EventsCollector, error) {
	if fetch == nil {
		return nil, fmt.Errorf("collector %s: EventsFetch is required (an events collector with no fetch cannot produce an event)", CollectorK8sEvents)
	}
	c := &EventsCollector{fetch: fetch, cfg: cfg.withDefaults()}
	c.desc = Descriptor{
		Name:     CollectorK8sEvents,
		Interval: K8sEventsInterval,
		Source:   SourceK8sEvents,
		// CostCheap, whose comment at collector.go:239-240 enumerates the class's
		// members as "an informer read (S1), an HTTP GET on a metrics or status
		// endpoint (S3, S4, S5), or a watch". The watch clause has had no member
		// since collector.go:150 minted S11 until this file gave it one, and the
		// clause now reads "or a watch (S11)" — named in the branch it belongs to
		// rather than in the HTTP-GET parenthetical, which enumerates pod
		// endpoints and does not include the API server.
		Cost: CostCheap,
		// AppliesTo nil = AllMajors. Kubernetes events do not vary by PostgreSQL
		// major, and the Target.PGMajor an S11 target carries is the cluster's,
		// which the events read does not consult.
		AppliesTo: nil,
		// Timeout unset: R2.1's 10 s default, per Descriptor's rule that a
		// collector whose work is known to be cheap does not set a shorter one.
		Timeout: 0,
		// Empty by design: no view group, because there is no transaction.
		ViewGroups: nil,
	}
	return c, nil
}

// withDefaults fills the config's nil and zero fields.
func (c EventsConfig) withDefaults() EventsConfig {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Window <= 0 {
		c.Window = DefaultEventsWindow
	}
	if c.MaxEvents <= 0 {
		c.MaxEvents = DefaultMaxEvents
	}
	return c
}

// Descriptor returns the collector's R2.1 declaration.
func (c *EventsCollector) Descriptor() Descriptor { return c.desc }

// Collect fetches the namespace's `events` resource and returns the window's
// worth of Events.
//
// Four steps — fetch, decode, project, bound — and the interesting part at each
// one is what it refuses to invent.
func (c *EventsCollector) Collect(ctx context.Context, tgt Target) (Result, error) {
	status, body, err := c.fetch(ctx, tgt.Address)
	if err != nil {
		return Result{}, fmt.Errorf("collector %s: fetch %s: %w", CollectorK8sEvents, tgt.Address, err)
	}
	// A non-200 is an error, not an empty round, for pooler.go:195-198's reason
	// applied to a timeline: an API server that answers 401 or 500 has not
	// reported anything, and publishing what came back anyway is the R8.7 shape
	// in collector form — a round that succeeds and is empty.
	if status != http.StatusOK {
		return Result{}, fmt.Errorf("collector %s: fetch %s: status %d, want %d",
			CollectorK8sEvents, tgt.Address, status, http.StatusOK)
	}

	var list corev1.EventList
	if err := json.Unmarshal(body, &list); err != nil {
		return Result{}, fmt.Errorf("collector %s: decode %s: %w", CollectorK8sEvents, tgt.Address, err)
	}

	return Result{
		Events:     c.window(list),
		RoundTrips: 0,
	}, nil
}

// window projects an EventList into the Event set this round reports: classify,
// drop what has no time or no content, filter to the window, cap to the newest
// MaxEvents.
//
// It returns nil, not an empty slice, for a list with nothing in it. The
// framework's rule for an empty set is pooler.go's: an empty Result is a valid
// answer, and a nil slice is how a Go API says "nothing" without asserting a
// length of zero through a non-nil pointer.
func (c *EventsCollector) window(list corev1.EventList) []Event {
	cutoff := c.cfg.Now().Add(-c.cfg.Window)

	events := make([]Event, 0, len(list.Items))
	for _, item := range list.Items {
		at, ok := eventTime(item)
		if !ok {
			// sink.go:216-219's rule, stated for the field and binding on the
			// collector that fills it: "a collector that cannot read a real time
			// omits the event instead of stamping it", because a zero At sorts the
			// entry to the Unix epoch rather than to now.
			continue
		}
		if at.Before(cutoff) {
			continue
		}
		// An event with neither a reason nor a message has nothing to render and
		// nothing to filter on — the two fields Event exists to carry. Same
		// not-known rule as the time above, applied to the content.
		if item.Reason == "" && item.Message == "" {
			continue
		}
		events = append(events, Event{
			// EventK8sEvent, always, and that is the whole answer this collector
			// can give. sink.go:153-157 fixes the class→source mapping in one
			// place ("a per-event Source would be a second copy of a fact the
			// class already fixes, and the only thing a second copy can add is
			// disagreement"), and sink.go:158-160 assigns this source exactly one
			// class: "EventK8sEvent is one `events` API resource in a cluster's
			// namespace: the S11 (SourceK8sEvents) payload, and the reason that id
			// exists at all." The other four classes are S1 and S4 reads — phase
			// transitions and fencing from the Cluster CR, promotions from
			// instancesReportedState, backups from the backup status — and they are
			// the inventory collector's, in inventory.go, the file this comment used
			// to name as missing. A reason→class table here would
			// put fencing and promotion events in classes sink.go attributes to
			// another source, and the repo has no authority for the operator's
			// Event.reason strings to build one from: docs/research/cloudnativepg.md
			// enumerates the CR's phases (§1.4) and condition reasons (§1.5), not
			// the event recorder's.
			Class:   EventK8sEvent,
			At:      at,
			Reason:  item.Reason,
			Subject: item.InvolvedObject.Name,
			Detail:  item.Message,
		})
	}

	// Newest first, then capped. Sorting before the cap is what makes the cap
	// cost the oldest events; sorting after it would cap an unordered set and
	// then order whatever survived, which keeps an arbitrary 500 of the
	// namespace's events and calls them the newest.
	sort.SliceStable(events, func(i, j int) bool { return events[i].At.After(events[j].At) })
	if len(events) > c.cfg.MaxEvents {
		events = events[:c.cfg.MaxEvents]
	}
	if len(events) == 0 {
		return nil
	}
	return events
}

// eventTime picks the timestamp for one Kubernetes event.
//
// The order is the one sink.go:216 names for the field it fills — "a Kubernetes
// event's eventTime/lastTimestamp" — with firstTimestamp as the third because
// corev1.Event carries three time fields and the two named ones are both empty
// on the aggregated events the API server writes for a burst (those carry
// eventTime and firstTimestamp, and the older shape carries only the pair this
// function reads second and third).
//
// It returns ok=false when all three are zero, which is the condition
// sink.go:217-219 makes the collector omit the event for.
func eventTime(e corev1.Event) (time.Time, bool) {
	if !e.EventTime.Time.IsZero() {
		return e.EventTime.Time, true
	}
	if !e.LastTimestamp.IsZero() {
		return e.LastTimestamp.Time, true
	}
	if !e.FirstTimestamp.IsZero() {
		return e.FirstTimestamp.Time, true
	}
	return time.Time{}, false
}
