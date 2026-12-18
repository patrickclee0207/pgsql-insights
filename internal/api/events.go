// R5.9's events timeline — GET /api/v1/events.
//
// The route R8.2's catalogue at requirements.md:164 lists, the last of its twenty
// that this phase had left to write, and the read half of the requirement at
// requirements.md:133: "Surface events — Cloud SQL's events timeline plus CNPG's
// own signal set (phase transitions from S1, Kubernetes events, fencing changes,
// promotions, backup outcomes) — as one timeline per cluster".
//
// # What existed before this file, and what this file adds
//
// Three artifacts, none written for this commit:
//
//   - internal/collector/sink.go:210's Event — five fields, and the reason
//     dto/events.go exists as a transcription rather than an import (its header
//     gives the argument, and the pairing test in events_test.go is what makes the
//     transcription checkable rather than aspirational);
//   - internal/collector/events.go (A1, this phase) — the S11 watch that produces
//     them, with events_test.go's three recorded fixtures, registered in
//     cmd/pgsi/main.go's newRegistry;
//   - internal/collector/collector.go:495-496's EventPublisher, the write seam the
//     collector publishes into.
//
// `docs/implementation/phases/phase-8.md:41`'s R5.9 row named this file as what stood between the three and a
// served route: "The `/api/v1/events` registration in `internal/api/server.go` —
// A2's file, outside this commit's pathspec — and with it the `EventPublisher` at
// `internal/collector/collector.go:495-496`, which the collector fills a `Result`
// for but which has no consumer until that route exists". That sentence is the
// reason the route is worth landing on its own: the collector has been producing
// events into a Result nobody reads, and the row cannot move off in-progress until
// something answers them over HTTP.
//
// One caveat on that sentence, because it is easy to read too much from here. The
// route is the *read* surface; the EventPublisher's consumer is the store that
// backs it, not this handler — and that method exists now: 987e8cc wrote
// `func (s *Store) Events` (internal/store/events.go:195, asserted at :97).
// The section below is that pre-987e8cc text, kept verbatim because
// internal/store/events.go:8 quotes its :47-51 lines. cmd/pgsi/main.go:620's
// api.Config literal omits it; cmd/pgsi/main.go:932 assigns it from the store.
//
// # Why an interface when the store does not implement it yet
//
// tags.go's header answers this for a store that exists and has the method; the
// answer here is the weaker and more common case. The interface is the shape a
// future store must satisfy, and it is what lets cmd/pgsi start assigning
// Config.Events one line at a time without a handler change — the field is read at
// request time by eventsSource(), so assigning a store after New takes effect
// without rebuilding the server. When A5 writes store.Events, the
// `var _ api.EventsSource = (*Store)(nil)` assertion goes in with it (detail.go:74
// and rollups.go:54 are the two precedents), and until then the interface has no
// implementation outside this package's own test stub — which is the honest state,
// not a gap this file can close.
//
// # Paging, and the row identity the (namespace, cluster) pair bought
//
// R8.10's pager does the work (pageEvents wraps pageRows), and the per-route answer is
// the sort key plus the row's identity as the tiebreaker. clusters.go and queries.go
// compose an identity from fields the row carries; tags.go:56-70 documents the case
// where the row has one field to compose from — and R8.4's third amendment (A3's
// ruling, 2026-12-17) closed it: the stored row is keyed (namespace, cluster, pod,
// collector), so a fleet-wide answer lets every row name the cluster it came from.
//
// EventView still has no id. Its identity is the pair plus the whole payload — class,
// at, reason, subject and detail joined — and the pair is what turns a description of
// one row into a key: two events that agree on the payload and differ only by cluster
// now differ in the key too. Without it, two rows that agreed on all five were
// indistinguishable on the wire and a keyset cursor could place at most one of them
// per page. That was the tags.go weakness; here it was both less likely (a nanosecond
// timestamp is a far narrower collision class than a set of load averages) and
// unfixable in the same place — an `id` on collector.Event is A1's type and A1's call.
// The default sort sidesteps the residue: `-at` orders by the widest-keyed field.
package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/syst-m/pgsql-insights/internal/api/dto"
)

// EventsPath is R8.2's events route, named once so server.go's registration, this
// handler, events_test.go's pairing test, api/openapi.yaml and web/src/routes.ts's
// events entry all spell it identically — the pattern TagsPath, QueriesPath and
// ClusterDetailPath set for their routes.
//
// The string is not chosen here: requirements.md:164's R8.2 catalogue lists
// `/events`, and the api/openapi.yaml path entry this commit adds is generated from
// this const through the go/ast route-table walk (R8.1), which is the mechanism that
// makes a registration and a document unable to disagree about a path (R14.7).
const EventsPath = "/api/v1/events"

// EventsEnvelope is the response body of GET /api/v1/events: an alias over R8.4's
// one generic, named for the same reason and with the same caveat as TagsEnvelope
// and TagsEnvelope's own comment gives — the name exists so the document has
// something to `$ref`, and an alias creates no second envelope for two names to
// disagree about.
type EventsEnvelope = dto.Envelope[dto.EventView]

// Sort keys this route accepts (R8.4), every one of them an EventView json tag —
// the rule tags.go states for its own list ("the JSON-tag spelling is the query
// spelling… so a sort key here cannot name a field the response does not have").
//
// All five of them, with no curation. tags.go is exhaustive for a reason it states
// for a switch: a key the parser accepts but the sort-key function has no case for
// does not fail, it sorts on the identity alone and returns a page ordered by
// something the caller did not ask for. Making the accepted set exactly the field
// list is what makes "every accepted key has a case" checkable by counting, which is
// what events_test.go does. queries.go curates instead (its list omits four of
// QueryView's fields) and pays for it with the test that has to enumerate the
// omissions.
const (
	SortClass   = "class"
	SortAt      = "at"
	SortReason  = "reason"
	SortSubject = "subject"
	SortDetail  = "detail"
)

// eventsListQuerySpec is this route's R8.4 vocabulary, handed to the shared parser.
//
// The default is `at` descending — newest first — because R5.9 asks for a timeline
// and a timeline whose first row is the oldest event answers "what just happened"
// backwards. It is the same reason tags.go defaults to `loadByTotalTime` descending
// for a rollup: the default sort is the one that makes the first page the page the
// requirement is for, not an arbitrary lexicographic choice.
var eventsListQuerySpec = QuerySpec{
	Sorts:       []string{SortAt, SortClass, SortReason, SortSubject, SortDetail},
	Default:     SortAt,
	DefaultDesc: true,
}

// EventsQuery is the parsed query string of GET /api/v1/events: R8.4's parameter
// set plus R8.10's cursor, aliased to ListQuery for the reason every other list
// route aliases it — R8.4 states the parameter set once.
type EventsQuery = ListQuery

// parseEventsQuery validates this route's parameters through the shared parser.
// The route takes all eight shared parameters with none inlined as required: R5.9's
// row says "one timeline per cluster", but the cluster arrives as `?cluster=` like
// every R8.2 list route does, so a fleet-wide request that merges every cluster's
// events into one time-ordered stream is a real answer here — which is what the
// `subject` field exists to preserve (dto/events.go's own comment on it).
func parseEventsQuery(q url.Values) (EventsQuery, error) {
	return parseListQuery(q, eventsListQuerySpec)
}

// eventIdentity is an event row's unique key: R8.4's pair plus the whole payload. The
// two fields the producer's Event does not carry sit ahead of the five it does, and
// the pair is what makes the key unique rather than the payload's summary.
func eventIdentity(v dto.EventView) string {
	return v.Namespace + "|" + v.Cluster + "|" + v.Class + "|" + eventTimeKey(v) + "|" + v.Reason + "|" + v.Subject + "|" + v.Detail
}

// eventTimeKey renders At as the fixed-width integer the shared pager can order
// lexicographically, the way queries.go's sortableFloat and poolers.go's %09d do
// for their own numeric columns.
//
// RFC3339 is not that rendering. time.Time's JSON form drops trailing zeros from the
// fractional seconds, so "…T09:11:42Z" and "…T09:11:42.5Z" differ at the
// sub-second field by a "." (0x2E) against a "Z" (0x5A) — and the later instant
// sorts first. A timestamp that sorts correctly only when the nanoseconds happen to
// be zero is the failure R8.10 names for a float column, and UnixNano in a padded
// decimal is the one rendering that is always numeric.
func eventTimeKey(v dto.EventView) string {
	return fmt.Sprintf("%019d", v.At.UTC().UnixNano())
}

// eventSortKey returns the string an event row sorts on for one key, with the
// identity appended as the tiebreaker.
//
// The default branch is unreachable through the parser — eventsListQuerySpec.Sorts
// is exactly the switch's case list, and parseListQuery rejects anything else — but
// it is written as a default rather than five cases with no fallback so a future
// sixth key cannot silently produce an empty key. It returns the identity, which is
// the correct answer for a key the row has no field for: sort by everything.
func eventSortKey(v dto.EventView, key string) string {
	primary := eventIdentity(v)
	switch key {
	case SortClass:
		primary = v.Class
	case SortAt:
		primary = eventTimeKey(v)
	case SortReason:
		primary = v.Reason
	case SortSubject:
		primary = v.Subject
	case SortDetail:
		primary = v.Detail
	}
	return primary + "|" + eventIdentity(v)
}

// sortEvents orders event rows by one key and direction — the named instantiation of
// the shared sortRowsBy, kept for the reason tags.go and poolers.go keep theirs: a
// test can call it directly per key instead of only through a paged response.
func sortEvents(rows []dto.EventView, key string, desc bool) {
	sortRowsBy(rows, eventSortKey, key, desc)
}

// pageEvents pages a set of event rows into R8.4's envelope.
func pageEvents(rows []dto.EventView, q EventsQuery, now time.Time) EventsEnvelope {
	return pageRows(rows, q, eventSortKey, dto.Meta{GeneratedAt: now})
}

// EventsSource is the read side of the R5.9 timeline as this route needs it: given a
// parsed query, every event in its scope and window.
//
// The contract on an implementation is the one every list source states and
// rollups.go follows: return the rows that match q's scope, not a page, because the
// handler pages them and that is what makes `meta.total` mean R8.4's "matching
// objects before the page was cut". A source that honoured `q.Limit` would be wrong
// here in a way the compiler cannot catch and the shared pager can.
//
// The window question is the one this interface has to answer and tags.go's does not.
// R8.4's `from`/`to` are on ListQuery, so the signature carries them; whether a
// store keeps events long enough to answer a two-year window is R5.9's retention
// question, and the collector's own window (events.go's DefaultEventsWindow of one
// hour, capped at DefaultMaxEvents 500) is the *producer's* freshness window, not
// the store's. The interface deliberately says nothing about it: a source that
// returns "everything matching the scope and window the query names" is correct
// whether it keeps one hour or one year, and the answer belongs to whichever store
// implements it.
type EventsSource interface {
	Events(ctx context.Context, q ListQuery) ([]dto.EventView, error)
}

// emptyEventsSource is the default, and it returns nil rows: pageRows turns that
// into `data: []` with total 0 and truncated false. An empty answer is the true
// answer for a process running without an event store — the argument every list
// route's empty source makes, and the one a 500 would falsify by implying the events
// are unreadable rather than absent.
type emptyEventsSource struct{}

// Events implements EventsSource by reporting no events for any scope. The scope is
// not validated against a fleet here for the reason emptyTagsSource gives: a default
// that knows nothing about the fleet cannot distinguish "no such cluster" from "no
// events", and guessing in a place that has no way to check is more expensive than
// not guessing.
func (emptyEventsSource) Events(context.Context, ListQuery) ([]dto.EventView, error) {
	return nil, nil
}

// eventsSource is cfg.Events with the default applied, so a Config that sets nothing
// still serves the documented route and New needs no change — the tagsSource and
// querySource pattern, including why the accessor exists rather than a default inside
// New: the field is read at request time, so assigning a store after New takes
// effect without rebuilding the server. Their shared typed-nil caveat (2b63f1e)
// applies here in its usual form — `cfg.Events = (*store.Store)(nil)` is not
// == nil, so the accessor hands back the typed nil and the implementation must
// answer on a nil receiver.
func (s *Server) eventsSource() EventsSource {
	if s.cfg.Events == nil {
		return emptyEventsSource{}
	}
	return s.cfg.Events
}

// handleEvents is R8.2's events route, with the same three checks in the same order
// every list route uses: parameters first (a malformed request is malformed whether
// or not the store has data), readiness second (the same Readiness /readyz answers,
// so a server that has not synced cannot answer "no events" for a fleet it has not
// read), then the rows, paged.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	q, err := parseEventsQuery(r.URL.Query())
	if err != nil {
		writeErrorBody(w, http.StatusBadRequest, dto.NewError(dto.ErrInvalidRequest, err.Error()))
		return
	}
	if !s.readiness.Ready() {
		writeErrorBody(w, http.StatusServiceUnavailable,
			dto.NewError(dto.ErrNotReady, "discovery has not completed its first sync"))
		return
	}
	rows, err := s.eventsSource().Events(r.Context(), q)
	if err != nil {
		writeErrorBody(w, http.StatusServiceUnavailable,
			dto.NewError(dto.ErrUnavailable, fmt.Sprintf("events are not readable: %v", err)))
		return
	}
	env := pageEvents(rows, q, time.Now().UTC())
	s.logDebug("events served",
		"route", EventsPath,
		"namespace", q.Namespace,
		"cluster", q.Cluster,
		"db", q.DB,
		"sort", q.Sort,
		"rows", len(env.Data),
		"total", env.Meta.Total,
	)
	writeJSON(w, http.StatusOK, env)
}
