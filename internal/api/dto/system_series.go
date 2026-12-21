// R8.2's `{metric}` response types (GET /api/v1/insights/system/{metric}) — the series
// half of the System Insights page's data contract, and the DTO whose absence is what kept
// that route unregistered until this commit.
//
// # Which requirements ask for this
//
// requirements.md:164 (R8.2) lists `/insights/system/{metric}` beside `/insights/system`
// in the core catalogue, and requirements.md:207 (R10.10) is the ruling that names it as
// the second half of the page's contract: "the page renders from `/api/v1/insights/system`
// for the group aggregate and `/api/v1/insights/system/{metric}` for each tab's series —
// R8.2's two routes — and not from R8.3's `/api/v1/metrics/system`". requirements.md:131
// (R5.7) is the one that decides the shape, because "compare up to 5 instances on one
// chart … requires our series to carry stable instance identity — see the label contract
// in R9.3", and R9.3's base set (requirements.md:181: "every series carries `namespace`,
// `cluster`, `pod` (instance), and `instance_role`") is closed — "no family may drop it".
//
// # Why the labels sit on the series and not on the point
//
// Two sentences in the existing code point at this file from opposite directions and only
// one of them is normative.
//
//   - dto/system.go:166-169 — the aggregate row's own comment — says the pair is omitted
//     there because "R5.7's compare-up-to-5 needs per-instance identity and that lives in
//     the `{metric}` route's series points, not here". Read literally that puts the labels
//     inside each point.
//   - requirements.md:181 (R9.3) says "every **series** carries `namespace`, `cluster`,
//     `pod` (instance), and `instance_role`", and A3's ruling on that cell calls that
//     clause "closed — it is the required base set and no family may drop it", while
//     calling the per-family additions a mapping rather than a ceiling.
//
// The spec's sentence wins over a sibling file's prose, and the shipped precedent agrees
// with the spec: dto/series.go:96's QuerySeries carries the whole label set on the series
// object and leaves its Points as `{timestamp, value}` pairs. That is also the shape
// Prometheus itself has — a series is a label set plus its samples, and the labels are not
// repeated per sample — so R5.7's "stable instance identity" is one label set per series,
// not one per minute. So `SystemMetricSeries` carries the labels and `SystemSeriesPoint`
// carries two fields.
//
// # Why `promql` is here too, unlike QuerySeries
//
// R5.6's chart toolbar offers an external link "built from the panel's PromQL", and the
// panel R10.10 renders per tab is this route's answer, not the aggregate row's. The two
// queries are genuinely different strings: the aggregate's `promql` (the fixture quotes
// `sum(rate(node_cpu_seconds_total{mode!="idle"}[5m])) * 100` for `cpu`) is cluster-wide,
// while a per-instance series is the same family grouped by pod. So this is not the second
// copy of a string R16.8 exists to prevent — it is the second of two different queries the
// page needs, one per chart. `QuerySeries` carries no `promql` because R5.6's toolbar on
// the Queries page builds its link from the query the row already names.
//
// # Why `value` is a plain float64 here and a pointer in both siblings
//
// R8.3's ruling at 7cecc49 — the one dto/series.go:53-64 recites — makes a value a pointer
// when its *source* can be absent, so the wire says "no value" with `null` instead of
// minting a sentinel number. That is why `SystemGroupView.Value` is `*float64` (a family
// can exist with no reading: R5.3's degraded-with-a-note state) and why
// `QuerySeriesPoint.LockTimeSeconds` is one. A point in this family has no such case: a
// minute with no reading produces no point rather than a point with no value, and a family
// with no readings at all produces no series (the route answers `data: []`), which is the
// same honesty rule system.go:181-186 applies to the aggregate. The one value a point has
// is therefore always present, and R9.3's sample value is a float64 — a per-minute rate
// derived from a counter is not integral even when the underlying count is.
//
// # Why this is a new file and not more types in system.go
//
// One file per shape-pair, the way dto/series.go is R8.11's pair and dto/system.go is the
// aggregate's. The two routes read two different sources (system.go:41-45 says so, and it
// is the reason the pair could not be staged apart), so their types have no more reason to
// share a file than `clusters.go` and `poolers.go` do.

package dto

import "time"

// SystemSeriesPoint is one minute of one instance's metric-family series.
//
// Two fields, because a Prometheus sample is a timestamp and a value and the third thing a
// sample can carry (the labels) live on the series — the file header gives the reason and
// R9.3's wording is what closes it.
//
// The timestamp is the start of the minute, RFC 3339 UTC, for the same reason
// QuerySeriesPoint.Timestamp is (R10.21: every timestamp the API emits is RFC 3339 UTC)
// and because R5.8's retention contract ("30 days of system metrics … with a 1-minute
// auto-refresh") fixes the bucket at one minute — the same bucket R8.11 fixes for the
// query series, so the two routes' points are comparable on one chart.
type SystemSeriesPoint struct {
	Timestamp time.Time `json:"timestamp"`

	// Value is the family's reading for that minute. Plain float64 — see the header's
	// "Why `value` is a plain float64 here and a pointer in both siblings".
	Value float64 `json:"value"`
}

// SystemMetricSeries is one instance's series for one metric family — one entry of
// GET /api/v1/insights/system/{metric}'s `data`, and one line on R10.10's per-tab chart.
//
// The field order mirrors both siblings at once: `metric` then `promql`, the way
// SystemGroupView orders its own identity (dto/system.go:171-172: group, promql), then
// R9.3's base label set in R9.3's order (namespace, cluster, pod, instance_role), then the
// points, the way QuerySeries ends with its own.
//
// `metric` is the axis key, the counterpart of QuerySeries.Fingerprint: the path parameter
// names one family, so every entry in one response carries the same value, and it is there
// for the same reason the fingerprint is — the `data` array needs a key to be joinable
// against, and R10.10's page joins a tab's chart to the family it is a tab of.
//
// `pod` and `instanceRole` are `omitempty` following QuerySeries:101-102. On this route
// they are always populated in practice — a per-instance series without its instance is not
// an answer — and the tag costs nothing while keeping the two series DTOs shaped alike.
// R9.3's pooler/database/user additions (`pooler`, `datname`, `usename`) are not here: its
// ruling maps each one to the family kind that needs it, and the system family is scoped by
// (namespace, cluster, pod), not by database or user.
type SystemMetricSeries struct {
	Metric string `json:"metric"`
	PromQL string `json:"promql"`

	Namespace    string `json:"namespace"`
	Cluster      string `json:"cluster"`
	Pod          string `json:"pod,omitempty"`
	InstanceRole string `json:"instanceRole,omitempty"`

	// Points is `[]`, never null, for an instance the source has no minutes for — the
	// house rule both siblings state (dto/series.go:92-95, and FleetEnvelope's array
	// before it): an absent array and an empty one mean the same thing to the UI, and the
	// API says "none" with `[]`.
	Points []SystemSeriesPoint `json:"points"`
}
