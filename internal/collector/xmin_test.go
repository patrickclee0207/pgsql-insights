package collector

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestXminDescriptorAndSQL(t *testing.T) {
	c := NewXminCollector(nil, SQLConfig{})
	d := c.Descriptor()
	if d.Name != CollectorXmin || d.Scope != ScopePrimary || d.Interval != XminInterval {
		t.Errorf("descriptor = %+v, want xmin / ScopePrimary / %s", d, XminInterval)
	}
	if err := d.Validate(); err != nil {
		t.Errorf("Validate: %v", err)
	}
	q := xminQuery(ApplicationName)
	if err := ValidateProjection(Projection{Query: q, Columns: xminColumns}); err != nil {
		t.Errorf("xmin SQL: %v", err)
	}
	if !strings.Contains(q, "IS DISTINCT FROM 'pgsi-collector'") {
		t.Errorf("query does not exclude our own sessions:\n%s", q)
	}
	for _, frag := range []string{
		"pg_catalog.pg_stat_activity",
		"pg_catalog.pg_prepared_xacts",
		"pg_catalog.pg_replication_slots",
		"pg_catalog.pg_stat_replication",
		"hot_standby_feedback",
	} {
		if !strings.Contains(q, frag) {
			t.Errorf("query missing %s", frag)
		}
	}
}

func TestXminCollectHolders(t *testing.T) {
	q := xminQuery(ApplicationName)
	tx := &fakeTx{rows: map[string][]Row{
		q: {
			{"kind": "backend", "ident": "42", "detail": "idle in transaction app", "age_xmin": "2500000", SourceNowColumn: fixedSourceNow},
			{"kind": "prepared", "ident": "gid1", "detail": "appdb app", "age_xmin": "100", SourceNowColumn: fixedSourceNow},
			{"kind": "replication_slot", "ident": "standby catalog_xmin", "detail": "inactive", "age_xmin": "4000000", SourceNowColumn: fixedSourceNow},
			{"kind": "hot_standby_feedback", "ident": "pg-2", "detail": "10.0.0.8", "age_xmin": "1500000", SourceNowColumn: fixedSourceNow},
		},
	}}
	op := &fakeOpener{tx: tx}
	res, err := NewXminCollector(op, SQLConfig{Now: func() time.Time { return fixedClock }}).Collect(context.Background(), Target{
		Namespace: "db", Cluster: "pg", Pod: "pg-1", Role: "primary", Source: SourceSQL, PGMajor: 16,
	})
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if res.RoundTrips != 1 || tx.commits != 1 || tx.rollbacks != 0 {
		t.Errorf("trips/commit/rollback = %d/%d/%d, want 1/1/0", res.RoundTrips, tx.commits, tx.rollbacks)
	}
	var horizon float64
	holders := map[string]float64{}
	for _, s := range res.Samples {
		switch s.Metric {
		case MetricXminHorizon:
			horizon = s.Value
		case MetricXminHolder:
			holders[s.Labels["holder_kind"]+"/"+s.Labels["holder_id"]] = s.Value
		default:
			t.Errorf("unexpected metric %s", s.Metric)
		}
	}
	if horizon != 4000000 {
		t.Errorf("horizon = %v, want 4000000 (the inactive slot)", horizon)
	}
	if _, ok := holders["prepared/gid1"]; ok {
		t.Errorf("exported a holder under the threshold: %v", holders)
	}
	if holders["replication_slot/standby catalog_xmin"] != 4000000 {
		t.Errorf("slot holder = %v, want 4000000", holders)
	}
	if holders["backend/42"] != 2500000 || holders["hot_standby_feedback/pg-2"] != 1500000 {
		t.Errorf("holders = %v", holders)
	}
	if len(holders) != 3 {
		t.Errorf("holder count = %d, want 3 (prepared is under threshold): %v", len(holders), holders)
	}
}

func TestXminQueryErrorRollsBack(t *testing.T) {
	q := xminQuery(ApplicationName)
	tx := &fakeTx{failOn: q}
	_, err := NewXminCollector(&fakeOpener{tx: tx}, SQLConfig{}).Collect(context.Background(), Target{PGMajor: 16})
	if err == nil {
		t.Fatal("want query error")
	}
	if tx.rollbacks != 1 {
		t.Errorf("rollbacks = %d, want 1", tx.rollbacks)
	}
}
