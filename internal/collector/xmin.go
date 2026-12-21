package collector

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// xminQuote quotes a value for a SQL literal. Main's sql.go does not export a
// helper, and this query is the one place a collector on this branch embeds an
// operator-supplied string.
func xminQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// CollectorXmin is the xmin-horizon collector (R5.12).
const CollectorXmin = "xmin"

// XminInterval matches the 60 s database collector: the horizon moves with
// transactions, and the query is one round-trip.
const XminInterval = 60 * time.Second

// XminWarnAge is the xid-age at which a holder is reported as holding the
// horizon back. One million is far below R7.5's 300 M datfrozenxid warning
// and far above the age of the snapshot a short transaction holds, so a
// finding means vacuum has something stuck in front of it.
const XminWarnAge = 1_000_000

// XminExportCap bounds per-holder series. The horizon gauge is always one
// series; holders under the threshold are not exported individually.
const XminExportCap = 20

// Metric names, unprefixed (R9.2's prefix is applied at render time).
const (
	MetricXminHorizon = "xmin_horizon_age"
	MetricXminHolder  = "xmin_holder_age"
)

// xminQuery is one statement: every class of xmin holder the primary can see.
//
// Backends exclude our own application_name (R2.8). The collector's read-only
// transaction holds a snapshot, so without that filter every round would
// report pgsi itself as the thing blocking vacuum. The branch is also
// restricted to backend_type = 'client backend' (PG 10+): walsenders carry
// the replica's hot_standby_feedback xmin and would double-report a standby
// already covered by the pg_stat_replication branch, and autovacuum workers
// would surface as noise. Prepared transactions,
// replication slots (xmin and catalog_xmin) and hot_standby_feedback
// (pg_stat_replication.backend_xmin) are the other holders, and none of them
// is our session. The first FROM is pg_catalog.pg_stat_activity so
// ValidateProjection's schema check sees a known schema.
func xminQuery(app string) string {
	lit := xminQuote(app)
	return `SELECT 'backend' AS kind, a.pid::text AS ident, COALESCE(a.state, '') || ' ' || COALESCE(a.usename::text, '') AS detail, pg_catalog.age(a.backend_xmin)::float8 AS age_xmin, pg_catalog.now() AS pgsi_source_now FROM pg_catalog.pg_stat_activity a WHERE a.backend_xmin IS NOT NULL AND a.backend_type = 'client backend' AND a.application_name IS DISTINCT FROM ` + lit +
		` UNION ALL SELECT 'prepared', p.gid, COALESCE(p.database::text, '') || ' ' || COALESCE(p.owner::text, ''), pg_catalog.age(p.transaction)::float8, pg_catalog.now() FROM pg_catalog.pg_prepared_xacts p` +
		` UNION ALL SELECT 'replication_slot', s.slot_name, CASE WHEN s.active THEN 'active' ELSE 'inactive' END, pg_catalog.age(s.xmin)::float8, pg_catalog.now() FROM pg_catalog.pg_replication_slots s WHERE s.xmin IS NOT NULL` +
		` UNION ALL SELECT 'replication_slot', s.slot_name || ' catalog_xmin', CASE WHEN s.active THEN 'active' ELSE 'inactive' END, pg_catalog.age(s.catalog_xmin)::float8, pg_catalog.now() FROM pg_catalog.pg_replication_slots s WHERE s.catalog_xmin IS NOT NULL` +
		` UNION ALL SELECT 'hot_standby_feedback', COALESCE(r.application_name, ''), COALESCE(r.client_addr::text, ''), pg_catalog.age(r.backend_xmin)::float8, pg_catalog.now() FROM pg_catalog.pg_stat_replication r WHERE r.backend_xmin IS NOT NULL`
}

var xminColumns = []string{"kind", "ident", "detail", "age_xmin", SourceNowColumn}

// XminCollector reads what is holding the primary's xmin horizon (R5.12).
type XminCollector struct {
	opener SQLOpener
	cfg    SQLConfig
	desc   Descriptor
	// hasWarn reports that warnAge was set by a test. Zero is a real threshold
	// (every holder), which is why a separate flag exists: the zero value of
	// the struct must keep the production default.
	hasWarn bool
	warnAge float64
}

// NewXminCollector builds the collector. ScopePrimary: the horizon that blocks
// autovacuum on the primary is visible from the primary, including replica
// feedback, which shows up in pg_stat_replication there.
func NewXminCollector(opener SQLOpener, cfg SQLConfig) *XminCollector {
	c := &XminCollector{opener: opener, cfg: cfg.withDefaults()}
	c.desc = Descriptor{
		Name:       CollectorXmin,
		Interval:   XminInterval,
		Source:     SourceSQL,
		Cost:       CostStandard,
		AppliesTo:  func(major int) bool { return major >= 13 && major <= 18 },
		Scope:      ScopePrimary,
		ViewGroups: []string{"xmin"},
	}
	return c
}

// Descriptor returns the R2.1 declaration.
func (c *XminCollector) Descriptor() Descriptor { return c.desc }

// warnThreshold is XminWarnAge unless a test has lowered it. Production
// callers leave warnAge at zero.
func (c *XminCollector) warnThreshold() float64 {
	if c.hasWarn {
		return c.warnAge
	}
	return XminWarnAge
}

// Collect runs the holder query.
func (c *XminCollector) Collect(ctx context.Context, tgt Target) (Result, error) {
	if !c.desc.Applies(tgt.PGMajor) {
		return Result{}, fmt.Errorf("collector %s: not applicable on PostgreSQL %d", CollectorXmin, tgt.PGMajor)
	}
	q := xminQuery(c.cfg.ApplicationName)
	proj := Projection{Query: q, Columns: xminColumns}
	if err := ValidateProjection(proj); err != nil {
		return Result{}, err
	}
	tx, err := c.opener.Begin(ctx, tgt, c.cfg)
	if err != nil {
		return Result{}, fmt.Errorf("collector %s: begin read-only transaction: %w", CollectorXmin, err)
	}
	rows, err := tx.Query(ctx, q)
	if err != nil {
		_ = tx.Rollback()
		return Result{RoundTrips: 1}, fmt.Errorf("collector %s: query xmin holders: %w", CollectorXmin, err)
	}
	if err := tx.Commit(); err != nil {
		_ = tx.Rollback()
		return Result{RoundTrips: 1}, fmt.Errorf("collector %s: commit: %w", CollectorXmin, err)
	}
	return Result{Samples: xminSamples(rows, c.cfg.Now(), c.warnThreshold()), RoundTrips: 1}, nil
}

type xminHolder struct {
	kind, id, detail string
	age              float64
	source           time.Time
}

func xminSamples(rows []Row, now time.Time, warn float64) []Sample {
	holders := make([]xminHolder, 0, len(rows))
	var horizon float64
	var source time.Time
	for _, row := range rows {
		raw, ok := row.Get("age_xmin")
		if !ok || raw == "" {
			continue
		}
		age, ok := parseValue(raw)
		if !ok || age < 0 {
			continue
		}
		kind, _ := row.Get("kind")
		id, _ := row.Get("ident")
		if kind == "" || id == "" {
			continue
		}
		detail, _ := row.Get("detail")
		if len(detail) > 80 {
			detail = detail[:80]
		}
		var st time.Time
		if ts, ok := row.Get(SourceNowColumn); ok {
			st, _ = parseTimestamp(ts)
		}
		if age > horizon {
			horizon = age
			source = st
		}
		holders = append(holders, xminHolder{kind: kind, id: id, detail: detail, age: age, source: st})
	}
	sort.Slice(holders, func(i, j int) bool {
		if holders[i].age != holders[j].age {
			return holders[i].age > holders[j].age
		}
		if holders[i].kind != holders[j].kind {
			return holders[i].kind < holders[j].kind
		}
		return holders[i].id < holders[j].id
	})

	out := []Sample{{
		Metric:     MetricXminHorizon,
		Value:      horizon,
		SourceTime: source,
		IngestTime: now,
	}}
	n := 0
	for _, h := range holders {
		if h.age < warn {
			continue
		}
		if n >= XminExportCap {
			break
		}
		n++
		out = append(out, Sample{
			Metric: MetricXminHolder,
			Labels: map[string]string{
				"holder_kind": h.kind,
				"holder_id":   h.id,
				"detail":      h.detail,
			},
			Value:      h.age,
			SourceTime: h.source,
			IngestTime: now,
		})
	}
	return out
}
