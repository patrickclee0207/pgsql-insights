package collector

import (
	"context"
	"fmt"
	"sort"
	"time"
)

// CollectorSequences is the sequence-exhaustion collector (R5.11).
const CollectorSequences = "sequences"

// SequencesInterval is how often sequence counters are read. They move when
// the application calls nextval, not on a 15-second cadence, and the cost is
// one catalog query, so the interval sits with bloat's 5 minutes rather than
// with the 60-second counters.
const SequencesInterval = 5 * time.Minute

// SequenceWarnRatio is R5.11's threshold: last_value / seqmax at or above this
// is near exhaustion. 0.8 is below the point where an int4 serial wraps, and
// above the utilisation of a sequence that has simply been used.
const SequenceWarnRatio = 0.8

// SequenceExportCap bounds the per-sequence series a round exports. A schema
// with thousands of sequences must not become thousands of series; the
// sequences under the threshold are summarised by sequence_highest_utilization.
const SequenceExportCap = 50

// sequenceQuery reads every user sequence, including the ones behind serial
// and identity columns (both are pg_class rows of relkind 'S').
//
// pg_sequences is not in R2.4's matrix, and adding a view there regenerates
// matrix_data.go. The query is still schema-qualified (R2.5) and still one
// round-trip (R13.1). seqmax is the sequence's own maximum, which for a
// default serial/identity column is the type maximum — int4's 2147483647 is
// the case this collector exists to catch. Utilization is computed in SQL as
// numeric so the comparison is not a float64 division of a bigint.
const sequenceQuery = `SELECT n.nspname AS schemaname, c.relname AS sequencename, pg_catalog.format_type(s.seqtypid, NULL) AS data_type, pg_catalog.pg_sequence_last_value(c.oid)::float8 AS last_value, s.seqmax::float8 AS max_value, CASE WHEN pg_catalog.pg_sequence_last_value(c.oid) IS NULL THEN NULL WHEN s.seqincrement > 0 AND s.seqmax > 0 THEN (pg_catalog.pg_sequence_last_value(c.oid)::numeric / s.seqmax::numeric)::float8 ELSE NULL END AS utilization, pg_catalog.now() AS pgsi_source_now FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace JOIN pg_catalog.pg_sequence s ON s.seqrelid = c.oid WHERE c.relkind = 'S' AND n.nspname <> 'pg_catalog' AND n.nspname <> 'information_schema'`

var sequenceColumns = []string{
	"schemaname", "sequencename", "data_type", "last_value", "max_value", "utilization", SourceNowColumn,
}

// Metric names, unprefixed. The naming table is the document (R14.7); these
// constants are what the samples and the tests share so a rename is one edit.
const (
	MetricSequenceUtilization = "sequence_utilization"
	MetricSequenceLastValue   = "sequence_last_value"
	MetricSequenceNearMax     = "sequence_near_max"
	MetricSequenceHighest     = "sequence_highest_utilization"
)

// SequencesCollector reads sequence counters on the primary (R2.10).
type SequencesCollector struct {
	opener SQLOpener
	cfg    SQLConfig
	desc   Descriptor
}

// NewSequencesCollector builds the collector. A nil opener is accepted here
// and fails at Collect, which is the constructor shape the other SQL
// collectors use.
func NewSequencesCollector(opener SQLOpener, cfg SQLConfig) *SequencesCollector {
	c := &SequencesCollector{opener: opener, cfg: cfg.withDefaults()}
	c.desc = Descriptor{
		Name:       CollectorSequences,
		Interval:   SequencesInterval,
		Source:     SourceSQL,
		Cost:       CostStandard,
		AppliesTo:  func(major int) bool { return major >= 13 && major <= 18 },
		Scope:      ScopePrimary,
		ViewGroups: []string{"sequences"},
	}
	return c
}

// Descriptor returns the R2.1 declaration.
func (c *SequencesCollector) Descriptor() Descriptor { return c.desc }

// Collect runs the one sequence query and returns the near-exhaustion samples.
func (c *SequencesCollector) Collect(ctx context.Context, tgt Target) (Result, error) {
	if !c.desc.Applies(tgt.PGMajor) {
		return Result{}, fmt.Errorf("collector %s: not applicable on PostgreSQL %d", CollectorSequences, tgt.PGMajor)
	}
	proj := Projection{Query: sequenceQuery, Columns: sequenceColumns}
	if err := ValidateProjection(proj); err != nil {
		return Result{}, err
	}
	tx, err := c.opener.Begin(ctx, tgt, c.cfg)
	if err != nil {
		return Result{}, fmt.Errorf("collector %s: begin read-only transaction: %w", CollectorSequences, err)
	}
	rows, err := tx.Query(ctx, sequenceQuery)
	if err != nil {
		_ = tx.Rollback()
		return Result{RoundTrips: 1}, fmt.Errorf("collector %s: query pg_sequence: %w", CollectorSequences, err)
	}
	if err := tx.Commit(); err != nil {
		_ = tx.Rollback()
		return Result{RoundTrips: 1}, fmt.Errorf("collector %s: commit: %w", CollectorSequences, err)
	}
	return Result{Samples: sequenceSamples(rows, c.cfg.Now()), RoundTrips: 1}, nil
}

type sequenceRow struct {
	schema, name, dataType string
	last, util             float64
	source                 time.Time
	near                   bool
}

func sequenceSamples(rows []Row, now time.Time) []Sample {
	parsed := make([]sequenceRow, 0, len(rows))
	var highest float64
	var have bool
	for _, row := range rows {
		utilRaw, ok := row.Get("utilization")
		if !ok || utilRaw == "" {
			continue
		}
		util, ok := parseValue(utilRaw)
		if !ok {
			continue
		}
		lastRaw, _ := row.Get("last_value")
		last, ok := parseValue(lastRaw)
		if !ok {
			continue
		}
		schema, _ := row.Get("schemaname")
		name, _ := row.Get("sequencename")
		if schema == "" || name == "" {
			continue
		}
		dataType, _ := row.Get("data_type")
		var source time.Time
		if raw, ok := row.Get(SourceNowColumn); ok {
			source, _ = parseTimestamp(raw)
		}
		if !have || util > highest {
			highest = util
			have = true
		}
		parsed = append(parsed, sequenceRow{
			schema: schema, name: name, dataType: dataType,
			last: last, util: util, source: source,
			near: util >= SequenceWarnRatio,
		})
	}

	sort.Slice(parsed, func(i, j int) bool {
		if parsed[i].util != parsed[j].util {
			return parsed[i].util > parsed[j].util
		}
		if parsed[i].schema != parsed[j].schema {
			return parsed[i].schema < parsed[j].schema
		}
		return parsed[i].name < parsed[j].name
	})

	out := make([]Sample, 0, 1+3*SequenceExportCap)
	high := Sample{
		Metric:     MetricSequenceHighest,
		Value:      highest,
		IngestTime: now,
	}
	if len(parsed) > 0 {
		high.SourceTime = parsed[0].source
	}
	out = append(out, high)

	n := 0
	for _, r := range parsed {
		if !r.near {
			continue
		}
		if n >= SequenceExportCap {
			break
		}
		n++
		labels := map[string]string{
			"schemaname":   r.schema,
			"sequencename": r.name,
			"data_type":    r.dataType,
		}
		out = append(out,
			Sample{Metric: MetricSequenceUtilization, Labels: labels, Value: r.util, SourceTime: r.source, IngestTime: now},
			Sample{Metric: MetricSequenceLastValue, Labels: cloneLabels(labels), Value: r.last, SourceTime: r.source, IngestTime: now},
			Sample{Metric: MetricSequenceNearMax, Labels: cloneLabels(labels), Value: 1, SourceTime: r.source, IngestTime: now},
		)
	}
	return out
}

func cloneLabels(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
