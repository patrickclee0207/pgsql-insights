// R16.6 — the ground-truth correctness test.
//
// requirements.md:310 says the problem in one sentence: "8 of §8's 10 checks are
// presence checks — a deployment where every TPS gauge reads 0 passes them all."
// The other files in this package test the collector's *plumbing* — that every
// column becomes a sample, that the labels are the R9.3 set, that both R13.11
// timestamps are filled. database_test.go's own fixture is a uniform "7" in
// every metric column (rowFor at database_test.go:91), which is exactly the
// generalisation of R16.6's complaint: with every column holding the same number,
// a collector that reads tup_inserted and exports it as db_tuples_fetched_total
// passes every assertion in that file, because the number it emits is still 7.
//
// This file is the part R16.6 asks for and that no presence test can do: it seeds
// a Postgres with a stated workload (4096 rows inserted, 67890 selects, 1111
// updates, 222 deletes, 69225 commits, 12 rollbacks), gives the collector the row
// set that workload produces, and asserts each computed value equals the seeded
// ground truth. The fixture is testdata/seeded-workload/seeded-workload.json;
// the relative-path idiom is the one cnpgmetrics/parse_test.go:16 uses.
package collector

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/frankellis/pgsql-insights/internal/collector/pgversion"
)

// seededFixturePath is R16.6's fixture, reached the way every other fixture test
// in this repo reaches its own: a path relative to the test's package directory,
// not one resolved at runtime.
const seededFixturePath = "../../testdata/seeded-workload/seeded-workload.json"

// seededTargetFile mirrors the fixture's target block so the Target the test
// collects against comes from the fixture rather than from a literal the fixture
// could disagree with.
type seededTargetFile struct {
	Namespace string `json:"namespace"`
	Cluster   string `json:"cluster"`
	Pod       string `json:"pod"`
	Role      string `json:"role"`
	Source    string `json:"source"`
}

// seededFact is one row of the fixture's ground-truth table: a metric, the
// database it belongs to, the value the seeded workload makes it, and why.
type seededFact struct {
	Metric  string  `json:"metric"`
	Datname string  `json:"datname"`
	Value   float64 `json:"value"`
	Because string  `json:"because"`
}

type seededSeed struct {
	Workload  string       `json:"workload"`
	Rows      float64      `json:"rows"`
	Inserts   float64      `json:"inserts"`
	Selects   float64      `json:"selects"`
	Updates   float64      `json:"updates"`
	Deletes   float64      `json:"deletes"`
	Commits   float64      `json:"commits"`
	Rollbacks float64      `json:"rollbacks"`
	Facts     []seededFact `json:"facts"`
}

type seededViewRows struct {
	Rows []map[string]string `json:"rows"`
}

// seededFixtureFile is the whole fixture.
type seededFixtureFile struct {
	Schema  string                    `json:"schema"`
	PGMajor int                       `json:"pgmajor"`
	Target  seededTargetFile          `json:"target"`
	Seed    seededSeed                `json:"seed"`
	Views   map[string]seededViewRows `json:"views"`
}

// loadSeededFixture reads the fixture. A missing file is a failure rather than a
// skip: R16.6's deliverable is this file, and a test that skips when its own
// fixture is gone is a test that reports green while measuring nothing.
func loadSeededFixture(t *testing.T) seededFixtureFile {
	t.Helper()
	raw, err := os.ReadFile(seededFixturePath)
	if err != nil {
		t.Fatalf("read %s: %v", seededFixturePath, err)
	}
	var fx seededFixtureFile
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatalf("parse %s: %v", seededFixturePath, err)
	}
	if fx.Schema != "pgsi-seeded-workload/v1" {
		t.Errorf("fixture schema = %q, want %q", fx.Schema, "pgsi-seeded-workload/v1")
	}
	return fx
}

// seededTarget builds the Target the fixture describes.
func seededTarget(fx seededFixtureFile) Target {
	return Target{
		Namespace: fx.Target.Namespace,
		Cluster:   fx.Target.Cluster,
		Pod:       fx.Target.Pod,
		Role:      fx.Target.Role,
		Source:    SourceID(fx.Target.Source),
		PGMajor:   fx.PGMajor,
	}
}

// sampleKey addresses one emitted series: a family plus the one label the
// collectors are allowed to add themselves (R9.3's identity half is the
// scheduler's job, so a bare collector emits only datname).
type sampleKey struct {
	metric  string
	datname string
}

// TestSeededWorkloadGroundTruth is R16.6's assertion.
//
// It is exhaustive on purpose. Rather than spot-checking the ten metrics the
// fixture's facts table names, it walks every metric column of every projection
// the collector issues and requires a sample with exactly the fixture's value for
// it — which makes the fixture's completeness part of the test: a projection that
// gains a column the fixture does not supply fails here, the same way
// cnpgmetrics/parse_test.go:120 makes a missing fixture file a failure.
func TestSeededWorkloadGroundTruth(t *testing.T) {
	fx := loadSeededFixture(t)
	tgt := seededTarget(fx)

	projections, err := NewDatabaseCollector(nil, SQLConfig{}).projections(tgt)
	if err != nil {
		t.Fatalf("projections: %v", err)
	}

	// The fixture's view set and the collector's projection set have to be the
	// same set, in both directions. Checked before anything else because every
	// later assertion indexes the fixture by projection, and a view the fixture
	// forgot would otherwise look like an empty row set rather than a missing one.
	for _, pv := range projections {
		if _, ok := fx.Views[string(pv.view)]; !ok {
			t.Errorf("fixture has no %q view, so the collector's %s projection is untested", pv.view, pv.view)
		}
	}
	for name := range fx.Views {
		found := false
		for _, pv := range projections {
			if string(pv.view) == name {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("fixture declares view %q, which this target's collector does not project", name)
		}
	}
	if t.Failed() {
		t.FailNow()
	}

	// Serve the fixture's rows on the queries the collector will issue, then run
	// it on the fixed ingest clock database_test.go uses, so Sample.IngestTime is
	// a constant rather than a time.Now this test would have to bound.
	tx := &fakeTx{rows: map[string][]Row{}}
	for _, pv := range projections {
		for _, r := range fx.Views[string(pv.view)].Rows {
			tx.rows[pv.Query] = append(tx.rows[pv.Query], Row(r))
		}
	}
	c := NewDatabaseCollector(&fakeOpener{tx: tx}, SQLConfig{Now: func() time.Time { return fixedClock }})

	res, err := c.Collect(context.Background(), tgt)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}

	// Index what the collector produced. A duplicate family+datname is itself a
	// failure: two samples for one series is what a collector that read the same
	// column twice, or that labelled a row off the wrong database, looks like.
	got := map[sampleKey]Sample{}
	for _, s := range res.Samples {
		k := sampleKey{s.Metric, s.Labels["datname"]}
		if _, dup := got[k]; dup {
			t.Errorf("duplicate sample %s for datname %q", k.metric, k.datname)
		}
		got[k] = s
	}

	wanted := 0
	dropped := 0
	for _, pv := range projections {
		// Does this projection name its rows at all? All three do, which is what
		// makes the next check reachable.
		hasName := false
		for _, col := range pv.Columns {
			if kindOf(pv.view, col) == kindName {
				hasName = true
				break
			}
		}
		for _, row := range fx.Views[string(pv.view)].Rows {
			// D20's S8: the shared-objects row (datid 0, datname NULL) is real data
			// that R9.3's closed label set cannot name, so samplesFromRows drops the
			// row instead of minting a datname="" series. The fixture carries that row
			// so this test grades the drop — and the "unexpected sample" sweep below is
			// what catches the collector emitting the series anyway.
			if hasName && row["datname"] == "" {
				dropped++
				continue
			}
			// The row's own timestamps, parsed the way the collector parses them, so
			// an assertion on Sample.SourceTime compares two parses of the fixture
			// rather than a fixture string and a formatted guess.
			wantSource, okSource := parseTimestamp(row[SourceNowColumn])
			wantEpoch := time.Time{}
			if epoch, ok := row["stats_reset"]; ok {
				wantEpoch, _ = parseTimestamp(epoch)
			}

			for _, col := range pv.Columns {
				if kindOf(pv.view, col) != kindMetric {
					continue
				}
				raw, ok := row[col]
				if !ok {
					t.Errorf("fixture row for %s datname %q has no value for metric column %s",
						pv.view, row["datname"], col)
					continue
				}
				want, ok := parseValue(raw)
				if !ok {
					t.Errorf("fixture value %q for %s.%s is not a value", raw, pv.view, col)
					continue
				}
				metric := MetricName(pv.view, col)
				k := sampleKey{metric, row["datname"]}
				have, ok := got[k]
				if !ok {
					t.Errorf("no sample for %s (datname %q): the fixture seeds %s.%s = %q and the collector emitted nothing",
						metric, row["datname"], pv.view, col, raw)
					continue
				}
				if have.Value != want {
					t.Errorf("%s[datname=%q] = %v, want %v (fixture %s.%s = %q)",
						metric, row["datname"], have.Value, want, pv.view, col, raw)
				}
				// The value is half of R16.6's "computed value"; R13.11's two
				// timestamps are the other half, and a sample carrying the right
				// number off the wrong clock is a wrong sample.
				if okSource && !have.SourceTime.Equal(wantSource) {
					t.Errorf("%s[datname=%q] SourceTime = %s, want %s",
						metric, row["datname"], have.SourceTime.Format(time.RFC3339), row[SourceNowColumn])
				}
				if _, hasEpoch := row["stats_reset"]; hasEpoch && !have.StatsReset.Equal(wantEpoch) {
					t.Errorf("%s[datname=%q] StatsReset = %s, want %s",
						metric, row["datname"], have.StatsReset.Format(time.RFC3339), row["stats_reset"])
				}
				if len(have.Labels) != 1 || have.Labels["datname"] != row["datname"] {
					t.Errorf("%s labels = %v, want only {datname: %q}", metric, have.Labels, row["datname"])
				}
				delete(got, k)
				wanted++
			}
		}
	}

	// Anything left in `got` is a series the fixture never seeded.
	for k := range got {
		t.Errorf("unexpected sample %s (datname %q): no fixture row produces it", k.metric, k.datname)
	}
	if len(res.Samples) != wanted {
		t.Errorf("%d samples, want %d", len(res.Samples), wanted)
	}
	// The S8 row has to actually be in the fixture for the drop above to be a
	// tested path rather than a branch that never runs.
	if dropped == 0 {
		t.Error("fixture seeds no shared-objects row (datname \"\"), so D20's S8 drop is untested here")
	}
}

// TestSeededWorkloadFactsAgreeWithRows checks the fixture against itself.
//
// The facts table is the human-readable half of R16.6 — "N inserts, M selects,
// known rows" — and the rows are the machine-readable half. If they drift, the
// test above silently grades the collector against the rows while the documented
// workload says something else, which is the failure mode R16.6 exists to close
// wearing a smaller hat. So every fact is checked against the row column it names,
// and every scalar in the seed block is checked against its column too.
func TestSeededWorkloadFactsAgreeWithRows(t *testing.T) {
	fx := loadSeededFixture(t)
	tgt := seededTarget(fx)
	projections, err := NewDatabaseCollector(nil, SQLConfig{}).projections(tgt)
	if err != nil {
		t.Fatalf("projections: %v", err)
	}

	// metric -> the column that produces it, and the fixture rows that carry it.
	owner := map[string]struct {
		view pgversion.View
		col  string
	}{}
	for _, pv := range projections {
		for _, col := range pv.Columns {
			if kindOf(pv.view, col) != kindMetric {
				continue
			}
			owner[MetricName(pv.view, col)] = struct {
				view pgversion.View
				col  string
			}{pv.view, col}
		}
	}

	for _, fact := range fx.Seed.Facts {
		src, ok := owner[fact.Metric]
		if !ok {
			t.Errorf("fact %s (datname %q): no projection produces that metric", fact.Metric, fact.Datname)
			continue
		}
		var found bool
		for _, row := range fx.Views[string(src.view)].Rows {
			if row["datname"] != fact.Datname {
				continue
			}
			found = true
			have, ok := parseValue(row[src.col])
			if !ok {
				t.Errorf("fact %s: %s.%s for datname %q is %q, which is not a value",
					fact.Metric, src.view, src.col, fact.Datname, row[src.col])
				break
			}
			if have != fact.Value {
				t.Errorf("fact %s for datname %q claims %v, but the fixture's %s.%s says %v (%q)",
					fact.Metric, fact.Datname, fact.Value, src.view, src.col, have, row[src.col])
			}
			break
		}
		if !found {
			t.Errorf("fact %s names datname %q, which the fixture's %s rows do not include",
				fact.Metric, fact.Datname, src.view)
		}
	}

	// The seed block's scalars, against the columns they describe.
	scalars := []struct {
		field string
		got   float64
		view  string
		col   string
	}{
		{"inserts", fx.Seed.Inserts, "pg_stat_database", "tup_inserted"},
		{"selects", fx.Seed.Selects, "pg_stat_database", "tup_fetched"},
		{"updates", fx.Seed.Updates, "pg_stat_database", "tup_updated"},
		{"deletes", fx.Seed.Deletes, "pg_stat_database", "tup_deleted"},
		{"commits", fx.Seed.Commits, "pg_stat_database", "xact_commit"},
		{"rollbacks", fx.Seed.Rollbacks, "pg_stat_database", "xact_rollback"},
		{"rows", fx.Seed.Rows, "pg_stat_database", "tup_inserted"},
	}
	for _, s := range scalars {
		var found bool
		for _, row := range fx.Views[s.view].Rows {
			if row["datname"] != "app" {
				continue
			}
			found = true
			have, _ := parseValue(row[s.col])
			if have != s.got {
				t.Errorf("seed.%s = %v, but the fixture's %s.%s for app says %v",
					s.field, s.got, s.view, s.col, have)
			}
			break
		}
		if !found {
			t.Errorf("seed.%s describes datname %q, which the fixture's %s rows do not include",
				s.field, "app", s.view)
		}
	}
}

// TestSeededWorkloadFixtureIsDiscriminating asserts the property R16.6's whole
// argument rests on: the seeded values are distinct, so a column mixup changes a
// number rather than leaving it alone.
//
// Scoped to the seeded database's rows. The shared-objects row (datid 0, datname
// "") legitimately carries zeros — it has no inserted, updated or deleted tuples —
// and a boolean column can only ever carry 0 or 1, so two false columns collide by
// construction. Both are exempted by the fixture's own text: a column whose raw
// value is t/f/true/false is a boolean, and that is read from the data rather
// than from a second classification table the fixture could fall out of.
func TestSeededWorkloadFixtureIsDiscriminating(t *testing.T) {
	fx := loadSeededFixture(t)
	tgt := seededTarget(fx)
	projections, err := NewDatabaseCollector(nil, SQLConfig{}).projections(tgt)
	if err != nil {
		t.Fatalf("projections: %v", err)
	}

	for _, pv := range projections {
		for _, row := range fx.Views[string(pv.view)].Rows {
			if row["datname"] != "app" {
				continue
			}
			seen := map[float64]string{}
			for _, col := range pv.Columns {
				if kindOf(pv.view, col) != kindMetric {
					continue
				}
				raw := row[col]
				switch raw {
				case "t", "f", "true", "false", "TRUE", "FALSE":
					continue // booleans: only 0 and 1 exist, so they cannot be distinct
				}
				v, ok := parseValue(raw)
				if !ok {
					continue
				}
				if prior, dup := seen[v]; dup {
					t.Errorf("%s datname %q: metric columns %s and %s both hold %q, so a swap between them is invisible (R16.6)",
						pv.view, row["datname"], prior, col, raw)
				}
				seen[v] = col
			}
		}
	}
}
