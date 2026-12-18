// The wire shape of R5.9's events timeline — GET /api/v1/events (R8.2).
//
// This file is the API-side transcription of the collector's own Event
// (internal/collector/sink.go:210), and the last of the R8.2 catalogue's row
// types to be written: clusters.go carries the fleet rows and PoolerView,
// queries.go carries QueryView/TagView/RecommendationView, and events.go carries
// the one row type the requirements.md:164 route list still needed.
//
// # Why a second Event type is not R16.8's second copy
//
// R16.8 forbids authoring a second copy of a contract, and the failure it names is
// the frontend's types.ts being written from spec prose instead of imported from
// the Go DTO. This struct is a copy in a different direction and the rule still
// applies, so the field list is not authored from the requirement's prose — it is
// transcribed from internal/collector/sink.go:210's five fields, in that order,
// with the field docs
// quoting the collector's own where the collector states a rule worth repeating
// (the `At` not-known rule at internal/collector/sink.go:213-220, the
// `Subject` empty-means-the-cluster rule at internal/collector/sink.go:223-228). Nothing else is added: no `id`, no
// `severity`, none of the fields the producer does not emit. The one field the
// producer does not carry and this one now does is the (namespace, cluster)
// pair, and it is an exception with a ruling behind it rather than an
// invention — see the EventView docblock and A3's S398's sibling ruling in
// requirements.md. The
// route's scope comes from the query string like every other R8.2 route, which is
// what tags.go:56-60 records for TagView and what applies here verbatim.
//
// The reason a dto type exists at all when the collector has one is the same
// reason every R8.2 route has one: the API's row types live in this package so the
// OpenAPI generator can read their json tags (R8.1's second input), and importing
// collector types into dto would make the DTO package depend on the collector's
// internals for a struct whose job is to be serialised.
//
// # Why `class` is a string and not dto.EventClass
//
// The collector's EventClass (internal/collector/sink.go:158) is a closed set
// of five with a ValidEventClass companion (internal/collector/sink.go:184). Re-declaring the named type here would
// put a second enum over the same five values, and the two could disagree — which
// is exactly what R16.8's rule is against. So the field is a plain string and the
// five values are named in its own doc comment, which is the one place the
// generator reads them from: api/openapi.yaml's `enum:` for `class` is authored
// from that comment the way PoolerView's `type` field does for `rw | ro`
// (dto/clusters.go:363's PoolerView, whose enum the document renders from the
// field's prose for the same reason).
//
// # Why no field carries omitempty
//
// Every one of the seven is a real answer on every row, including the empty ones.
// `Subject: ""` and a missing `subject` key are different answers here — the first
// means "the cluster itself", which internal/collector/sink.go:223-228 says is the right answer for a
// cluster-level phase transition — and an omitted key would erase that. `Detail` is
// non-empty by the collector's own rule (the S11 watch drops contentless events,
// events.go), so a row with an empty Detail does not exist to be omitted. `Class`,
// `At` and `Reason` are set by construction, and so are `Namespace` and
// `Cluster` — the pair comes from the stored row's key, never from a filter the
// caller may have left empty. The rule every list DTO follows is
// that omitempty is for fields that are legitimately absent; here none are, and
// `EventView` is the case that says so out loud.
package dto

import "time"

// EventView is one entry of R5.9's events timeline — the row type of
// GET /api/v1/events (R8.2), transcribed from collector.Event
// (internal/collector/sink.go:210).
//
// Namespace and Cluster are the one part of this struct that is not part of that
// transcription. collector.Event has no cluster field because the collector's
// own row (event_current) is keyed (namespace, cluster, pod, collector) — the
// producer knows the cluster and never states it — while this route takes
// R8.4's ListQuery, whose namespace and cluster are optional filters, so an
// unfiltered call spans the fleet and every row must name its own. That is
// A3's S398's sibling ruling in requirements.md, and it is the same failure the
// file already argues against for `subject`: an event whose cluster is unnamed
// cannot be placed on a timeline that mixes clusters, and the route's
// single-field cursor identity collapses two clusters' events onto one cursor
// key and drops the second row.
type EventView struct {
	// Namespace and Cluster name the cluster the event came from. The pair sits
	// ahead of the transcribed five because it is the stored row's key and the
	// other five are its payload. Neither carries omitempty.
	Namespace string `json:"namespace"`
	Cluster   string `json:"cluster"`

	// Class is which of R5.9's five signal classes this entry is:
	// `phase-transition` (a cluster or instance moving between phases, from S1),
	// `k8s-event` (one `events` API resource, the S11 payload), `fencing` (a
	// change to the cnpg.io/fencedInstances annotation), `promotion` (an instance
	// becoming primary, from S4's currentPrimaryTimestamp) or `backup` (a
	// backup's outcome). The set is closed and the collector validates it
	// (collector.ValidEventClass, internal/collector/sink.go:184), so a value
	// outside the five
	// cannot reach a response; the string is spelled identically in Go, on the
	// wire and in the document's `enum:`.
	Class string `json:"class"`

	// At is when the thing happened, not when it was observed: a Kubernetes
	// event's eventTime/lastTimestamp, a CR's transition timestamp, a promotion's
	// currentPrimaryTimestamp. It is the field that makes a set of events a
	// timeline, and a zero At sorts the entry to the Unix epoch rather than to
	// "now" — so a collector that cannot read a real time omits the event instead
	// of stamping it, and a response never carries a row whose timestamp is a
	// guess. It is also this route's default sort (`-at`, newest first), for the
	// reason R8.4 gives a list route for having a default sort at all.
	At time.Time `json:"at"`

	// Reason is the machine-readable name, stable enough to filter on —
	// `StartReplica`, `Unfence`, `BackupSucceeded`, a Kubernetes event's
	// `.reason`. R5.9's timeline is the surface that renders it; Detail is the
	// text a human reads. Keeping the two apart is internal/collector/sink.go:203-209's rule:
	// folding the human text into Reason is the bug that makes a filter
	// unwriteable, folding the machine name into Detail is the bug that leaves a
	// UI rendering an empty cell.
	Reason string `json:"reason"`

	// Subject is what the event is about: the pod a fencing change fenced, the new
	// primary on a promotion, the database a backup ran for. Empty means the
	// cluster itself, which is the right answer for a cluster-level phase
	// transition and the wrong one for a per-instance event — the field exists so
	// the two stay distinguishable, and it is the reason this struct carries no
	// omitempty anywhere: `"subject": ""` and no `subject` key are different
	// answers, and the first one is the one the collector means.
	Subject string `json:"subject"`

	// Detail is the human-readable text, rendered and never matched on. The
	// filterable half of R5.9's timeline is Class and Reason; this is the half a
	// dashboard shows and no query keys off — the event's `.message`, a CR's
	// `phaseReason`, a backup's error. The collector drops contentless events, so
	// a row with an empty Detail does not exist.
	Detail string `json:"detail"`
}
