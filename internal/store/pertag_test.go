// pertag_test.go is the test file for pertag.go: R9.6's per-tag metrics family.
//
// The tests map to the file's contracts rather than to its line count, the way
// rollups_test.go's header puts it. There are four: the exposition body (the six
// members' names, HELP texts, TYPE lines and the order between them); the label set
// (three labels, spelled independently here for the reason ptLine gives); the kind
// filter (the family reads kind='tag' rows and nothing else); and the absence rule
// (a nil store and a store with no tag rows both return "").
//
// The value arithmetic — the millisecond-to-second division on the three duration
// members and the minute-summing on the rollup rows — is pinned inside the golden
// body rather than in its own test, because it is visible there: the exported
// execution time for the tag with two minutes is 2.1 where the minutes hold 1500 and
// 600, so a render that skipped the division prints 2100 and one that read a single
// minute prints 1.5.
package store

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"
)

// ptTagB is the fixture's second tag. fullTag (from rollups_test.go) is the first;
// a second one exists so the family has two series inside one cluster, which is the
// shape that proves the SQL groups by dim_hash instead of by cluster.
var ptTagB = Dimensions{
	Kind:        KindTag,
	Application: "billing", Datname: "appdb", Usename: "appuser",
	Action: "Charge", Route: "/v1/charges", Controller: "ChargeController",
	Framework: "gin", DBDriver: "pgx",
}

// The two tags' hashes. These are the values rollups.go's digest() produces, and
// digest() is rollups_test.go's TestDimensionDigest's contract, not this file's —
// so reusing the method here is not the S59 class. What ptLine spells independently
// is the *format* of the label set, which is this file's contract and has no other
// test.
var (
	ptHashA = fullTag.digest()
	ptHashB = ptTagB.digest()
)

// The six members' HELP texts, written out here rather than read from tagMembers.
// Same rule as pqHelpExec and its siblings: a render that paired the right name with
// the wrong help text, or the right help under a wrong name, has to fail.
const (
	ptHelpExec = "Cumulative execution time attributed to the tag (R9.6 per-tag family)."
	ptHelpRows = "Rows the tag's statements returned (R9.6 per-tag family)."
	ptHelpLock = "Lock wait attributed to the tag (R9.6 per-tag family)."
	ptHelpHit  = "Shared blocks the tag's statements found in the cache (R9.6 per-tag family)."
	ptHelpRead = "Shared blocks the tag's statements read from disk (R9.6 per-tag family)."
	ptHelpIO   = "IO time attributed to the tag (R9.6 per-tag family)."
)

// ptMembers is the family's six names in order, paired with their help text — the
// test's own copy of the table, not tagMembers read back. The order is the one
// pertag.go documents as the contract's (metrics.go:170-175's, with lock_time third
// and io_time last), so a render that sorted the members alphabetically — putting
// io_time second — fails here.
var ptMembers = []struct {
	base, help string
}{
	{"tag_execution_time_seconds_total", ptHelpExec},
	{"tag_rows_total", ptHelpRows},
	{"tag_lock_time_seconds_total", ptHelpLock},
	{"tag_shared_blocks_hit_total", ptHelpHit},
	{"tag_shared_blocks_read_total", ptHelpRead},
	{"tag_io_time_seconds_total", ptHelpIO},
}

// ptSeries is one expected series set: the two cluster labels, the tag's hash, and
// the six members' values in ptMembers' order, as the exposition renders them.
type ptSeries struct {
	cluster, hash string
	values        [6]string
}

// ptTag is one (tag, cluster) pair: the rollup rows the fixture writes for it and the
// six values the render must export for it.
//
// The pair is the unit rather than the tag because the family's GROUP BY is
// (namespace, cluster, dim_hash) — the same tag in two clusters is two series with
// different values, which a per-tag table could not express. fullTag is in both
// clusters for exactly that reason, and its two rows carry different loads so the two
// series cannot be told apart by accident.
type ptTag struct {
	dims    Dimensions
	cluster string
	hash    string
	loads   []DimensionLoad
	values  [6]string
}

// The fixture's three series.
//
// fullTag in prod/pg is two minutes — 1500 + 600 ms of execution, 20 + 12 rows,
// 250 + 100 ms of lock wait, 5 + 2 hits, 3 + 1 reads, 300 + 200 ms of IO — and the
// exported set is their sum, 2.1 s / 32 / 0.35 s / 7 / 4 / 0.4 s. That is the
// GROUP BY's job and the reason the family's SQL has one.
var ptTags = []ptTag{
	{
		dims: fullTag, cluster: "pg", hash: ptHashA,
		loads: []DimensionLoad{
			{
				Calls: 10, TotalExecMs: 1500, CPUMs: 900, IOWaitMs: 300,
				RowsReturned: 20, SharedBlocksHit: 5, SharedBlocksRead: 3, LockWaitMs: 250,
			},
			{
				Calls: 6, TotalExecMs: 600, CPUMs: 400, IOWaitMs: 100,
				RowsReturned: 12, SharedBlocksHit: 2, SharedBlocksRead: 1, LockWaitMs: 100,
			},
		},
		values: [6]string{"2.1", "32", "0.35", "7", "4", "0.4"},
	},
	{
		dims: ptTagB, cluster: "pg", hash: ptHashB,
		loads: []DimensionLoad{
			{
				Calls: 4, TotalExecMs: 400, CPUMs: 250, IOWaitMs: 50,
				RowsReturned: 8, SharedBlocksHit: 1, SharedBlocksRead: 0, LockWaitMs: 0,
			},
		},
		values: [6]string{"0.4", "8", "0", "1", "0", "0.05"},
	},
	{
		dims: fullTag, cluster: "pg2", hash: ptHashA,
		loads: []DimensionLoad{
			{
				Calls: 2, TotalExecMs: 250, CPUMs: 150, IOWaitMs: 200,
				RowsReturned: 4, SharedBlocksHit: 0, SharedBlocksRead: 7, LockWaitMs: 50,
			},
		},
		values: [6]string{"0.25", "4", "0.05", "0", "7", "0.2"},
	},
}

// ptLine is a sample line's format, spelled a second time.
//
// pertag.go's tagSeries.labelString builds the braces by walking a [3][2]string and
// %q-formatting each value; this writes the same shape in one format string. Two
// independent spellings is what makes the comparison able to fail — the rule
// perquery_test.go's pqLine states and the S59 finding behind it.
func ptLine(metric, cluster, ns, hash, value string) string {
	return fmt.Sprintf("%s{cluster=%q,namespace=%q,tag_hash=%q} %s", metric, cluster, ns, hash, value)
}

// ptFamily is one family's block: HELP line, TYPE line, sample lines.
func ptFamily(name, help string, lines ...string) string {
	out := "# HELP " + name + " " + help + "\n# TYPE " + name + " counter\n"
	for _, l := range lines {
		out += l + "\n"
	}
	return out
}

// ptBody is the whole expected exposition for a set of series under any prefix.
//
// It walks ptMembers and emits one family per member with one line per series, which
// is the shape the exposition format requires (all of a family's samples under one
// HELP/TYPE pair) and the shape a per-series loop would get wrong: emitting series
// outermost would repeat the six HELP lines once per series, which promtool reports
// as duplicate HELP and TYPE lines.
func ptBody(prefix string, series ...ptSeries) string {
	var b strings.Builder
	for i, m := range ptMembers {
		name := prefix + m.base
		lines := make([]string, 0, len(series))
		for _, s := range series {
			lines = append(lines, ptLine(name, s.cluster, "prod", s.hash, s.values[i]))
		}
		b.WriteString(ptFamily(name, m.help, lines...))
	}
	return b.String()
}

// ptFixture writes the rows and returns the store with the series the render is
// expected to produce, in the order the SQL's ORDER BY puts them.
//
// The shape is the one the family's GROUP BY is specified by — (namespace, cluster,
// dim_hash) — and it is the only shape that distinguishes it from a group by
// (namespace, cluster), which would export one series per cluster and merge the two
// pg tags into one.
func ptFixture(t *testing.T) (*Store, []ptSeries) {
	t.Helper()
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	s := openMem(t, now)

	rows := make([]DimensionRollup, 0, len(ptTags)+1)
	series := make([]ptSeries, 0, len(ptTags))
	for _, tg := range ptTags {
		for i, load := range tg.loads {
			// Newest-last minute for the last row, and one minute earlier for each
			// row before it, so the two fullTag/pg minutes are distinct PK rows.
			rows = append(rows, DimensionRollup{
				Dimensions: tg.dims, Namespace: "prod", Cluster: tg.cluster,
				Bucket: now.Add(-time.Duration(len(tg.loads)-i) * time.Minute),
				Load:   load,
			})
		}
		series = append(series, ptSeries{cluster: tg.cluster, hash: tg.hash, values: tg.values})
	}

	// The SQL's ORDER BY is namespace, cluster, dim_hash. Sorting the expected set
	// the same way is the test's own reading of that ORDER BY — the same way
	// pqBody's order is the ranking perQuerySQL computes rather than a guess at a
	// string order — and it is what lets ptTags list the pg pair in either order.
	sort.Slice(series, func(i, j int) bool {
		if series[i].cluster != series[j].cluster {
			return series[i].cluster < series[j].cluster
		}
		return series[i].hash < series[j].hash
	})

	if err := s.PutDimensionRollups(context.Background(), rows); err != nil {
		t.Fatalf("PutDimensionRollups: %v", err)
	}
	return s, series
}

func TestRenderTagsExact(t *testing.T) {
	s, series := ptFixture(t)

	got, err := s.RenderTags(context.Background(), "")
	if err != nil {
		t.Fatalf("RenderTags: %v", err)
	}
	if want := ptBody("pgsi_", series...); got != want {
		t.Errorf("RenderTags body:\n got:\n%s\nwant:\n%s", got, want)
	}
	// Stated apart from the string so a future edit that makes the golden agree with
	// the render by copying it still has to pass: six families, three series each,
	// so six HELP lines and eighteen sample lines.
	if n := strings.Count(got, "# HELP "); n != 6 {
		t.Errorf("%d HELP lines, want 6 (one per member, not one per series)", n)
	}
	if n := strings.Count(got, "tag_hash="); n != 18 {
		t.Errorf("%d sample lines, want 18 (six members x three series)", n)
	}
}

func TestRenderTagsPrefix(t *testing.T) {
	s, series := ptFixture(t)

	got, err := s.RenderTags(context.Background(), "metrics_")
	if err != nil {
		t.Fatalf("RenderTags(metrics_): %v", err)
	}
	if want := ptBody("metrics_", series...); got != want {
		t.Errorf("RenderTags(\"metrics_\") body:\n got:\n%s\nwant:\n%s", got, want)
	}
}

// TestRenderTagsKindFilter is the WHERE clause's half: the family reads kind='tag'
// rows and no other kind, even though every kind lives in the same table.
//
// A database-kind row is the one the store always has — R3.7's database dimension has
// no Cloud SQL switch turning it off — so a render that dropped the predicate would
// export a database's load under the tag family's names and attribute a whole
// database's execution time to a single tag.
func TestRenderTagsKindFilter(t *testing.T) {
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	s := openMem(t, now)

	err := s.PutDimensionRollups(context.Background(), []DimensionRollup{
		{
			Dimensions: Dimensions{Kind: KindDatabase, Datname: tagDB},
			Namespace:  "prod", Cluster: "pg", Bucket: now.Add(-time.Minute),
			Load: ptTags[0].loads[0],
		},
	})
	if err != nil {
		t.Fatalf("PutDimensionRollups: %v", err)
	}

	got, err := s.RenderTags(context.Background(), "")
	if err != nil {
		t.Fatalf("RenderTags: %v", err)
	}
	if got != "" {
		t.Errorf("RenderTags on a store with only a database-kind row =\n%s\nwant \"\" (the family reads kind='tag' only)", got)
	}
}

// TestRenderTagsEmptyStore is the absence rule: no rows, no family. A HELP/TYPE pair
// with no samples under it is what promtool reports as an empty metric, not what it
// calls an absent one, so the answer to "no tags" is the empty string.
func TestRenderTagsEmptyStore(t *testing.T) {
	s := openMem(t, time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC))

	got, err := s.RenderTags(context.Background(), "")
	if err != nil {
		t.Fatalf("RenderTags: %v", err)
	}
	if got != "" {
		t.Errorf("RenderTags on an empty store = %q, want \"\"", got)
	}
}

// TestRenderTagsNilStore covers the typed-nil case metrics.WithTags creates: the
// hub's nil check is on the interface value, and a typed nil stored in it is not nil
// as an interface, so the call reaches this method.
func TestRenderTagsNilStore(t *testing.T) {
	var s *Store

	got, err := s.RenderTags(context.Background(), "")
	if err != nil {
		t.Fatalf("RenderTags on a nil store: %v", err)
	}
	if got != "" {
		t.Errorf("RenderTags on a nil store = %q, want \"\"", got)
	}
}
