// R4.3's wait-event analysis — the body of GET /api/v1/insights/wait-events.
//
// Two types, one per thing the requirement asks the API to produce:
//
//   - WaitEventBucketView — one `wait_event_type` × `wait_event` cell of R4.3's
//     rollup, plus the sessions currently in it (R10.9's drill)
//   - WaitEventsResponse  — the route's body: those buckets, the session rows
//     they name, and R8.4's meta
//
// WHY A NAMED STRUCT AND NOT `Envelope[WaitEventBucketView]`. R8.4 states the
// envelope once as `dto.Envelope[T]` (clusters.go:21 is its `Meta`), and the
// reason this route is not the generic is the same one `ActiveQueriesResponse`
// (sessions.go:286) gives for itself: the generic has exactly two keys — `data`
// and `meta` — and R10.9's page needs two payload sections, the buckets and the
// rows the buckets reference. Putting the sessions in `meta` is not an option
// either: R8.4 reserves meta for paging and R10.22's partial-render contract, and
// a per-route payload field in a shared meta is the second-copy mistake in the
// other direction. So this is a named struct with the generic's two keys plus
// R10.9's one, and the document will publish it as such — the third named body
// that is not the generic, after sessions.go:286 and sessions.go:321.
//
// WHY THE FIELD LIST IS NOT INVENTED HERE. Every field is the projection of a
// field on `collector.WaitEventCount` (internal/collector/activity.go:624), the
// type `WaitEventRollup` (activity.go:690) builds from a session set, and whose
// own docblock calls it "one cell of R4.3's `wait_event_type` × `wait_event`
// counts" (activity.go:623). The requirement's rollup is therefore not re-derived
// from the requirement text here; it is read off the struct that was written
// against that requirement, tested against the live clusters, and already sorted
// the way the page sorts it (activity.go:713: count desc, then type, then event).
// That is the difference between importing a contract and restating it — and the
// restatement is what broke the UI's types once already.
//
// THE ROUTE'S STATUS. The path is `fe56084:api/x-planned-paths.yaml:146`'s, listed as
// `R4.3, R10.9 (was: R4, R10.7)`, and it leaves that manifest in the same commit
// as the handler that serves it — the rule the file states for its own entries
// ("so this commit deletes the entry rather than marking it",
// api/x-planned-paths.yaml:120). The handler is A2's `internal/api/wait_events.go`
// and imports this file; the DTO lands first so the handler's import resolves the
// moment it is written, and neither slot commits a reference to a type that does
// not exist yet.
//
// THE CONSUMER TODAY, AND WHY THIS COMMIT EXISTS. The page already renders:
// `web/src/components/WaitEventsChart.tsx` draws R10.9's bars from
// `ActiveQueriesResponse`, and its header (WaitEventsChart.tsx:20-23) records the
// ruling that made it do so — "there is no `/insights/wait-events` DTO and the
// page renders from `ActiveQueriesResponse`". That sentence is what this struct
// reverses, and the reversal removes a second copy of a contract in the process:
// the chart's own docblock says its "grouping rules mirror the Go rollup instead
// of inventing a client-side one", and then mirrors it by hand-copying the
// algorithm — group by the pair, sort count desc → type → event — in TypeScript.
// With this response the chart reads buckets instead of recomputing them.
//
// One divergence between the two is settled here rather than carried. The Go
// rollup skips a session with no wait event (activity.go:697), because a session
// that is not waiting has nothing to roll up; the chart keeps those as their own
// bucket so the bars sum to the header's session count "instead of silently
// falling short of it" (WaitEventsChart.tsx:28). The requirement is on the Go
// side — R4.3's tabs list wait events, and "no wait event" is not one — so the
// response follows activity.go:697 and the header number comes from `meta.total`,
// which is R8.4's pre-cut count and is what lets the page say "12 of 19 backends
// are waiting" instead of making the bars reconcile themselves. The chart's
// bucket is A4's file to change; this file only states which rule wins.
package dto

// WaitEventBucketView is one cell of R4.3's `wait_event_type` × `wait_event`
// rollup — one bar of R10.9's chart, and the row its "Wait events" tab lists.
//
// It is the API projection of collector.WaitEventCount (activity.go:624), field
// for field, with one addition and one change of spelling:
//
//   - the addition is `sessionPids`, because R10.9's third clause ("the sessions
//     currently in each") is a property of the cell, not of the page: the drill
//     belongs to the event, so the event names its sessions.
//   - the spelling is `unknownWaitEvent`, not the collector's `Unknown`/`Unknown`.
//     The concept already has a wire spelling in this package —
//     `SessionView.UnknownWaitEvent`, sessions.go:95 — and a second spelling of
//     one concept in a second file is the second copy R16.8 exists to prevent, the
//     same way sessions.go:122 spells a query id `queryid` to match QueryView
//     rather than `queryId` to match Go's usual camelCase.
type WaitEventBucketView struct {
	// WaitEventType is pg_stat_activity.wait_event_type — the first half of the
	// pair R4.3 groups on, spelled as sessions.go:86 spells it on a session row.
	WaitEventType string `json:"waitEventType"`

	// WaitEvent is pg_stat_activity.wait_event, the second half of the pair.
	WaitEvent string `json:"waitEvent"`

	// Count is the number of backends in this cell — R4.3's "counts", and the
	// value the bar's length and the tab's count column both render.
	//
	// It is carried rather than computed by the UI from `sessionPids` for the
	// reason R4.1 carries ScorecardView.Total (sessions.go:212) beside its own
	// list: the collector counts over the whole session set while the list is
	// capped at collector.MaxSessions (activity.go:111, R4.1's top-50), so a cell
	// can legitimately report 12 and name 9 of them. A count the UI derived from
	// the rows it happened to receive would change when the list was truncated,
	// which is the contradiction activity.go:599 records.
	Count int `json:"count"`

	// UnknownWaitEvent is R4.3's validation verdict for this cell: the pair is
	// absent from the `pg_wait_events` catalogue the collector validated it
	// against. Its meaning is "absent from a catalogue that exists", so it is
	// false on PG13–PG16 by construction — the collector's field doc at
	// activity.go:200 is the argument, and the cell carries it rather than
	// dropping it because a rollup that labels event names has to say which of
	// its labels it could not verify.
	UnknownWaitEvent bool `json:"unknownWaitEvent"`

	// SessionPids are the backends in this cell, by the same integer
	// `SessionView.Pid` (sessions.go:54) carries and R4.5's terminate route
	// addresses.
	//
	// Pids rather than nested SessionViews, for the reason sessions.go:252 gives
	// for BlockingChainView's shape in the opposite direction: a session appears
	// in exactly one cell (a backend has one wait event at a time), so nesting the
	// rows inside the cell would put each row in the response twice — once as a
	// row and once as somebody's bucket-mate — with nothing guaranteeing the two
	// copies agree. The rows live once in `WaitEventsResponse.Sessions` and the
	// cells point at them, which is what makes the fixture's arithmetic test
	// (wait_events_test.go's TestWaitEventBucketArithmeticMatchesRows) a check
	// rather than a formality.
	//
	// Empty array, never null, for the usual dto reason.
	SessionPids []int `json:"sessionPids"`
}

// WaitEventsResponse is the body of GET /api/v1/insights/wait-events: R4.3's
// rollup, the session rows its cells name, and R8.4's envelope metadata.
//
// The three keys are the three things R10.9's page shows — the bars, the rows
// behind them, and the partial-render state — and the reason they are three keys
// rather than one nested tree is on WaitEventBucketView: the buckets reference
// the rows, so the rows appear once.
//
// The source returns this type with `meta` left zero and the handler fills it in,
// which is the division sessions.go:281 documents for the active-queries route:
// `generatedAt` is a property of the response, not of the round that produced the
// rows, and a source that stamped it would be answering "when was this page
// served" from inside the data.
type WaitEventsResponse struct {
	// Buckets is R4.3's rollup in the order the collector produces it: count
	// desc, then type, then event (activity.go:713). Never null — an empty rollup
	// marshals to [], which is the answer for a cluster where every backend is
	// idle and is not the same answer as a missing key.
	Buckets []WaitEventBucketView `json:"buckets"`

	// Sessions is the rows the buckets' pids name, projected from the same
	// session set the rollup was computed over — so a cell's pid always resolves
	// here unless R4.1's top-50 cut removed the row, which is the asymmetry
	// Count documents.
	//
	// It is the same SessionView the active-queries route serves (sessions.go:50),
	// not a wait-events-shaped row: R10.9's drill shows sessions, and a second
	// projection of the same session in the same package is the mistake this
	// package's docblock exists to stop.
	Sessions []SessionView `json:"sessions"`

	// Meta is R8.4's envelope metadata, identical in shape to every other list
	// route's. `total` is `len(sessions)` — the rows served, not the count the
	// rollup was computed over; that count is PreCutSessions, the field below.
	Meta Meta `json:"meta"`

	// PreCutSessions is the session count the rollup in `buckets` was computed
	// over. R4.1's top-50 cut (collector.TopSessions, activity.go:801) caps
	// `sessions` at 50 rows while the buckets count every backend, so above 50
	// backends `meta.total` is not that number and this is. ActiveQueriesResponse
	// answers the same question with `scorecard.total` (active_queries.go:218-221);
	// this route has no scorecard, so the count gets its own field. The projection
	// sets it and the handler passes it through — unlike `meta`, which the source
	// leaves zero for the handler to stamp (the docblock above).
	PreCutSessions int `json:"preCutSessions"`
}
