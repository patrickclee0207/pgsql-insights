// pertag.go is R9.6's per-tag metrics family: the exposition body for the six
// members Cloud SQL's `insights/pertag` list has, rendered from the tag rows the
// store keeps.
//
// requirements.md:185 is the whole requirement — "Export the **per-tag** family
// (Cloud SQL's `insights/pertag`) when R3.12 tags are enabled, keyed by
// `tag_hash`" — and docs/implementation/phases/phase-4.md:92 is the row that kept
// it open: the consumer half shipped in internal/metrics (TagFamily, WithTags, the
// hub's `tags` field and its RenderContext render), and "the render body
// internal/store/pertag.go is A5's row and is not written". This file is that body.
//
// # Where the names come from
//
// R9.6 names a family and no metric, which is R9.11's provisional-naming case, and
// the consumer already ruled on it: metrics.go:162-186 carries the six names dated
// 2026-11-28 with the derivation (five of them are R9.4's aggregate list at
// api/promql_catalogue.go:129-133 with `query` → `tag`, the sixth is Cloud SQL's
// pertag io_time) and the blast radius ("if the provider chooses different names,
// this header and the provider change and nothing else in this package does").
// metrics_test.go:366-369 then says the provider-side assertion "lands with the
// provider". This is the provider, so the names below are that list transcribed —
// prefix-less, with R9.2's prefix applied at render time — and the compile-time
// assertion is the `var _ metrics.TagFamily` line.
//
// The names are a const table here rather than a collector.MetricName call because
// there is no naming-table home to ask. MetricName (naming.go:60) takes
// (pgversion.View, column), which naming.go:71-73 says "a pgbouncer pooler family or
// a cnpg exporter family has no ... identity" for, and MetricNameFor (naming.go:79)
// takes a bare export key, which naming.go:74 says is the shape only "those rows" —
// the pooler and cnpg ones — are held under. R9.6's members are neither a catalog
// column nor an exporter's family member; they are an application-level rollup, so
// neither key shape is available and the table is spelled here. metrics.go:170-175 is
// the contract and this table is its implementation; if A3 renames one, both change
// together and nothing else in either package does.
//
// # The label set, and the two labels the table does not have
//
// cardinality.md:18 gives the per-tag row's Labels cell as `…,tag_hash`, and the
// `…` there is the R9.3 set the other rows spell out in full: namespace, cluster,
// pod, instance_role. The table has two of the four. dimension_rollup's PK is
// (kind, namespace, cluster, dim_hash, bucket_kind, bucket) — schema.go:473, the
// `dimensionTable` const running from :439 — and the rollup is a per-cluster
// aggregate folded across pods: a minute's load for one
// tag in one cluster is one row, with no column to say which pod's statements
// contributed. So this family exports three labels — namespace, cluster, tag_hash —
// and not five.
//
// The consequence is the one R9.5's label-set section states for its own family
// (perquery.go:44-49: dropping pod "would merge a primary's counters with a
// replica's"): here the merge is not a choice the render makes, it is what the
// stored row says. A per-pod tag family needs a schema change — a pod column on
// dimension_rollup, which is R3.7's table and not this file's to widen — and until
// then the honest exposition is the one with the labels the data has. Cloud SQL's
// own pertag label list
// (docs/research/cloud-sql-insights.md:334-339: action, application, controller,
// db_driver, framework, route, tag_hash, user, client_addr) has no pod either,
// which is the second reason the three-label set is not a regression from the
// product being cloned.
//
// # The source, and why this family is not a cumulative counter
//
// perquery.go:23-32 states the rule for the family next door: a `_total` counter
// must not decrease except at a reset, so the per-query exposition reads
// `query_source` (cumulative since stats_reset) and never `query_rollup` (per-minute
// deltas with a retention window, where the sum falls as the oldest buckets age
// out). That fix is available for R9.5 because pg_stat_statements itself is
// cumulative. There is no equivalent at the tag level: the store has eight tables
// (schema.go:76-491) and `dimension_rollup` is the only one that holds tags — there
// is no `dimension_source`.
//
// So the value this family exports is the retention window's total, not the
// since-inception total, and it is stated rather than hidden: the number grows while
// the window fills and thereafter moves with the minutes that expire, so a reader
// applying rate() to it gets the window's rate rather than the counter's. The
// alternatives were to withhold the family (which is what phase-4.md:92 was
// implicitly accepting) or to widen R3.7's table with a cumulative companion, and
// neither is a change this file can make for itself.
//
// # The gate
//
// cardinality.md:18's Control cell is "Off unless R3.12 enabled", and the gate is
// the wiring's, not the provider's: metrics.go:246's WithTags option is what turns
// the family on, and metrics.go:157-160 says so in as many words ("cardinality.md:18's
// Control cell for per-tag is the R3.12 gate ..., not a cap"). A store with tags
// disabled has no kind='tag' rows to read, and it answers the same way an empty
// store does: the empty string.
//
// A nil *Store, a store with no tag rows, and a store whose only dimensions are
// database-kind all return "" — the absence rule every family the hub composes
// follows, and what `promtool check metrics` enforces (a HELP/TYPE pair beside no
// samples is a duplicate-or-empty error, not an absent family).
package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/frankellis/pgsql-insights/internal/collector"
	"github.com/frankellis/pgsql-insights/internal/metrics"
)

// The compile-time proof that *Store is what metrics.WithTags accepts. It mirrors
// rollups.go:54's `var _ api.TagsSource = (*Store)(nil)` — the same pattern, for
// the same reason: the interface lives in a package that cannot import this one, so
// the conformance assertion has to be written on the implementing side.
// metrics_test.go:366-369 names this line as the one that "lands with the provider",
// and this is the provider.
var _ metrics.TagFamily = (*Store)(nil)

// tagFamilySQL is the family's row set: every tag the store has rows for, with its
// load columns summed across every minute the table holds.
//
// It is not tagSelectSQL (rollups.go:412). That one exists for R8.2's /insights/tags
// route and selects the twelve label columns the DTO renders plus a window
// predicate the handler supplies, because the route has a from/to and a denominator;
// the exposition has neither. Grouping by the family's three labels and no window is
// the same divergence perQuerySQL has from queryListSQL, for the same reason: a
// render that reused a route's query inherits the route's paging and window, and
// /metrics has no page.
//
// bucket_kind = 'minute' is the guard both existing reads carry (rollups.go:507 and
// :679). schema.go:209 says 'minute' is the only kind anything writes today and the
// column exists for the kinds §4's ruling (b) has not defined yet, so the predicate
// costs nothing now and stops a future hour-kind row from double-counting every
// series in this family.
const tagFamilySQL = `
SELECT namespace, cluster, dim_hash,
       SUM(total_exec_ms)    AS total_exec_ms,
       SUM(rows_returned)    AS rows_returned,
       SUM(lock_wait_ms)     AS lock_wait_ms,
       SUM(shared_blks_hit)  AS shared_blks_hit,
       SUM(shared_blks_read) AS shared_blks_read,
       SUM(io_wait_ms)       AS io_wait_ms
FROM dimension_rollup
WHERE kind = ? AND bucket_kind = 'minute'
GROUP BY namespace, cluster, dim_hash
ORDER BY namespace, cluster, dim_hash
`

// tagSeries is one exported series set: the three labels the family groups by and
// the six members' values, in seconds where the member is a duration.
type tagSeries struct {
	namespace, cluster, tagHash string

	executionSec float64
	rows         float64
	lockSec      float64
	sharedHit    float64
	sharedRead   float64
	ioSec        float64
}

// labelString renders the series' label set in the exposition's braces.
//
// Sorted by key, %q for the values, and a fixed array walked rather than a map.
// perquery.go:218-221 is the argument, written for the six-label per-query set: "for
// a fixed six-label set a map is how a missing label becomes possible at runtime
// instead of at compile time". The same holds for three, and the array here is built
// from three named struct fields for the same reason.
func (s tagSeries) labelString() string {
	pairs := [3][2]string{
		{"cluster", s.cluster},
		{"namespace", s.namespace},
		{"tag_hash", s.tagHash},
	}
	var b strings.Builder
	b.WriteString("{")
	for i, p := range pairs {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, "%s=%q", p[0], p[1])
	}
	b.WriteString("}")
	return b.String()
}

// tagMember is one member of R9.6's family: the name, the HELP text, and the value.
//
// `name` is prefix-less, the way collector.MetricName returns prefix-less names so
// R9.2's metrics.prefix can be applied at render time (naming.go:55's "The prefix
// stays out" rule). The value functions do the ms→s division the naming implies, with
// store/series.go:116's const — the same division and the same stated failure mode
// perquery.go:269-272 has for its own execution-time member ("A metric named
// execution_time_*seconds* rendered from a *_ms* column without the division exports
// a 1.5 s query as 1500").
type tagMember struct {
	name  string
	help  string
	value func(tagSeries) float64
}

// tagMembers is the family in the order metrics.go:170-175 lists it: the five
// aggregate-derived names in that header's order, with Cloud SQL's pertag io_time
// last.
//
// The order is the contract's, not a sort — and it is not the catalogue's order
// either. promql_catalogue.go:129-133 puts lock_time fifth; metrics.go:172 puts it
// third. Two orders exist for the same five names, and this table follows the one it
// takes its names from. An alphabetical render would put io_time second and make a
// reader diff the two lists by hand to find out why.
var tagMembers = []tagMember{
	{
		name:  "tag_execution_time_seconds_total",
		help:  "Cumulative execution time attributed to the tag (R9.6 per-tag family).",
		value: func(s tagSeries) float64 { return s.executionSec },
	},
	{
		name:  "tag_rows_total",
		help:  "Rows the tag's statements returned (R9.6 per-tag family).",
		value: func(s tagSeries) float64 { return s.rows },
	},
	{
		name:  "tag_lock_time_seconds_total",
		help:  "Lock wait attributed to the tag (R9.6 per-tag family).",
		value: func(s tagSeries) float64 { return s.lockSec },
	},
	{
		name:  "tag_shared_blocks_hit_total",
		help:  "Shared blocks the tag's statements found in the cache (R9.6 per-tag family).",
		value: func(s tagSeries) float64 { return s.sharedHit },
	},
	{
		name:  "tag_shared_blocks_read_total",
		help:  "Shared blocks the tag's statements read from disk (R9.6 per-tag family).",
		value: func(s tagSeries) float64 { return s.sharedRead },
	},
	{
		name:  "tag_io_time_seconds_total",
		help:  "IO time attributed to the tag (R9.6 per-tag family).",
		value: func(s tagSeries) float64 { return s.ioSec },
	},
}

// RenderTags returns R9.6's per-tag family's exposition body for every tag the
// store has rows for.
//
// prefix is R9.2's `metrics.prefix`; "" selects collector.DefaultPrefix, the same
// spelling RenderPerQuery and UpTracker.Render use.
//
// The return is "" — no HELP, no TYPE — for a nil *Store and for a store with no
// kind='tag' rows, which covers R3.12 disabled (no tag rows exist to read) without
// this method consulting a config flag the store does not own. The nil-receiver
// guard is the typed-nil rule RenderPerQuery's doc gives: the hub's check is on the
// interface, so `metrics.WithTags((*store.Store)(nil))` reaches this method rather
// than being skipped by the hub.
func (s *Store) RenderTags(ctx context.Context, prefix string) (string, error) {
	if s == nil {
		return "", nil
	}
	if prefix == "" {
		prefix = collector.DefaultPrefix
	}

	rows, err := s.db.QueryContext(ctx, tagFamilySQL, KindTag)
	if err != nil {
		return "", fmt.Errorf("store: per-tag family: %w", err)
	}
	defer rows.Close()

	var series []tagSeries
	for rows.Next() {
		var t tagSeries
		var totalExecMs, lockWaitMs, ioWaitMs float64
		if err := rows.Scan(
			&t.namespace, &t.cluster, &t.tagHash,
			&totalExecMs, &t.rows, &lockWaitMs, &t.sharedHit, &t.sharedRead, &ioWaitMs,
		); err != nil {
			return "", fmt.Errorf("store: per-tag family scan: %w", err)
		}
		// The three durations are divided here rather than in the member closures so
		// the division happens once per row and not once per member that reads it, and
		// so the columns the family exports as seconds are converted at the boundary
		// where their unit is known.
		t.executionSec = totalExecMs / msPerSecond
		t.lockSec = lockWaitMs / msPerSecond
		t.ioSec = ioWaitMs / msPerSecond
		series = append(series, t)
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("store: per-tag family rows: %w", err)
	}
	if len(series) == 0 {
		return "", nil
	}

	var b strings.Builder
	for _, m := range tagMembers {
		name := prefix + m.name
		fmt.Fprintf(&b, "# HELP %s %s\n", name, m.help)
		fmt.Fprintf(&b, "# TYPE %s %s\n", name, collector.TypeCounter)
		for _, t := range series {
			fmt.Fprintf(&b, "%s%s %s\n", name, t.labelString(), collector.FormatFloat(m.value(t)))
		}
	}
	return b.String(), nil
}
