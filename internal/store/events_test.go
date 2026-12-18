// events_test.go is the test half of events.go, and it is organised the way
// sink_test.go organises its three contracts: what the write gate rejects, what
// the blob preserves, and what the read answers for the rows that are not there.
//
// The gate gets a table rather than one test because it has four members with
// three different shapes: an empty collector name, a target missing its namespace,
// a target missing its cluster (A3's S47 pair, which must fire on either half), and
// an event whose class is outside the five. The last one has no analogue in
// sink_test.go — Publish validates nothing about its samples — and it is the one
// that exists only because the API's read path validates nothing either, so a class
// written is a class served forever.
//
// The blob's contract is the same one TestSampleRoundTrip makes for samples, with
// one field that matters more here than there: Event.At is what the whole timeline
// orders on (api/events.go:166-168 renders it as `%019d` of UnixNano because
// RFC3339 does not sort), so the round-trip test uses a sub-second instant in a
// non-UTC location and compares the returned instant's UnixNano, not its string.
//
// What is not tested here is paging. pageEvents and sortEvents are api's, and
// api/events_test.go covers them; a store that returned a page would be the bug
// their tests would catch, and this file's job is to not be that bug.
package store

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/syst-m/pgsql-insights/internal/api"
	"github.com/syst-m/pgsql-insights/internal/api/dto"
	"github.com/syst-m/pgsql-insights/internal/collector"
)

// eventTarget is sinkTarget's twin for the second write seam: the same
// (prod, pg, pg-1) bucket, so a test can put a sample and an event set in one
// bucket through the two interfaces and check neither table moved the other's rows.
var eventTarget = sinkTarget

// eventTarget2 is a second bucket that differs from eventTarget in *both* scope
// columns the read can filter on: a different namespace and a different cluster. One
// column differing would let a query that ignores the other still look correct, and
// the table below has a case for exactly that (a namespace and a cluster that never
// co-occur must return nothing).
var eventTarget2 = collector.Target{
	Namespace: "dev",
	Cluster:   "db",
	Pod:       "pg-1",
	Source:    collector.SourceK8sEvents,
}

// ev builds one Event with every field set. The class is a parameter because the
// class gate is one of the things under test.
func ev(class collector.EventClass, at time.Time, reason, subject, detail string) collector.Event {
	return collector.Event{Class: class, At: at, Reason: reason, Subject: subject, Detail: detail}
}

// viewKey is a dto.EventView's identity in the test's own words. api.eventIdentity
// is unexported and this package must not reach into it through a test-only export
// file; the fields are the whole struct, so spelling them out is the same function —
// and since A3's S398's sibling ruling the struct is seven fields, with the
// (namespace, cluster) pair leading it there and leading the key here. Dropping the
// pair from this key is what let a read return the empty pair and still pass.
func viewKey(v dto.EventView) string {
	return fmt.Sprintf("%s|%s|%s|%d|%s|%s|%s",
		v.Namespace, v.Cluster, v.Class, v.At.UTC().UnixNano(), v.Reason, v.Subject, v.Detail)
}

// keySet turns a read into a multiset so a multi-bucket expectation can be compared
// without depending on row order. The store returns rows in PK order and the handler
// re-sorts them; a test that pinned this package's row order would be testing SQLite.
func keySet(rows []dto.EventView) map[string]int {
	m := map[string]int{}
	for _, v := range rows {
		m[viewKey(v)]++
	}
	return m
}

// viewsOf converts one bucket's published set into the rows the read is expected to
// return: the same five payload fields, with At normalised to UTC the way Events
// normalises it, plus the (namespace, cluster) pair the set was published under.
//
// The target is a parameter because the events cannot supply it: collector.Event has
// no cluster field, which is exactly the gap A3's S398's sibling ruling closed on the
// dto side. An expectation built from the payload alone would match the empty pair
// the store used to emit, so every call site names the bucket it published into and
// the pair is asserted rather than merely present.
func viewsOf(tgt collector.Target, events []collector.Event) []dto.EventView {
	out := make([]dto.EventView, 0, len(events))
	for _, e := range events {
		out = append(out, dto.EventView{
			Namespace: tgt.Namespace,
			Cluster:   tgt.Cluster,
			Class:     string(e.Class),
			At:        e.At.UTC(),
			Reason:    e.Reason,
			Subject:   e.Subject,
			Detail:    e.Detail,
		})
	}
	return out
}

// TestStoreImplementsEventSources is the compile-time half of events.go's two
// assertions. sink_test.go:49 makes the argument for doing it from the test side as
// well as the source side (a signature that drifts fails the test build, and the
// old `if s == nil` shape was staticcheck's SA4023 "comparison is never true");
// this file has two interfaces to assert and asserts both, including the one
// collector/sink.go:239-244 says cannot ride on Sink's own.
func TestStoreImplementsEventSources(t *testing.T) {
	var _ collector.EventPublisher = openMem(t, seriesNow)
	var _ api.EventsSource = openMem(t, seriesNow)
}

// TestEventTableColumns pins the table the schema promises: the four key columns and
// the payload, in declaration order. It is the check that the const in schema.go and
// the column list in upsertEventSQL agree — the two are one edit apart and a
// mismatch is a runtime "no such column", not a compile error.
func TestEventTableColumns(t *testing.T) {
	s := openMem(t, seriesNow)
	want := []string{"namespace", "cluster", "pod", "collector", "payload", "ingested_at"}
	if got := columns(t, s, "event_current"); !reflect.DeepEqual(got, want) {
		t.Errorf("event_current columns = %v, want %v", got, want)
	}
}

// TestPublishEventsValidates covers the write gate: the name and target checks
// sink.go's S47 pair established, plus the class check that only this seam has.
func TestPublishEventsValidates(t *testing.T) {
	one := []collector.Event{ev(collector.EventK8sEvent, seriesNow, "Pulling", "pod/pg-1", "pulled image")}
	five := []collector.Event{
		ev(collector.EventPhaseTransition, seriesNow, "StartPrimary", "cluster/pg", "started"),
		ev(collector.EventK8sEvent, seriesNow, "Pulling", "pod/pg-1", "pulled image"),
		ev(collector.EventFencing, seriesNow, "Fenced", "cluster/pg", "fenced pg-1"),
		ev(collector.EventPromotion, seriesNow, "Promoted", "pod/pg-2", "now primary"),
		ev(collector.EventBackup, seriesNow, "BackupSucceeded", "cluster/pg", "2026-11-23T00:00:00Z"),
	}

	tests := []struct {
		name    string
		tgt     collector.Target
		col     string
		events  []collector.Event
		wantErr string // "" means the publish succeeds
		wantRow bool   // whether an event_current row must exist afterwards
	}{
		{
			name:    "a full target, one event",
			tgt:     eventTarget,
			col:     "k8s_events",
			events:  one,
			wantRow: true,
		},
		{
			name:    "every valid class in one set",
			tgt:     eventTarget,
			col:     "k8s_events",
			events:  five,
			wantRow: true,
		},
		{
			// The empty set is stored, not skipped: the scheduler does not call the
			// publisher on a failed round, so an empty set is a collector that succeeded
			// and saw nothing. sink.go:98-102's argument, applied to this table.
			name:    "an empty event set",
			tgt:     eventTarget,
			col:     "k8s_events",
			events:  nil,
			wantRow: true,
		},
		{
			// A cluster-scoped source with no pod, allowed for the same reason sink.go
			// allows it: the PK's pod column is NOT NULL, not non-empty.
			name:    "a target with no pod",
			tgt:     collector.Target{Namespace: "prod", Cluster: "pg", Source: collector.SourceClusterStatus},
			col:     "cr_status",
			events:  one,
			wantRow: true,
		},
		{
			name:    "empty collector name",
			tgt:     eventTarget,
			col:     "",
			events:  one,
			wantErr: "store: publish events: empty collector name for",
		},
		{
			// The S47 pair: the message names both fields, so each half has to fire on
			// its own. A table with only one of the two cases passes when the code
			// requires both.
			name:    "target with no namespace",
			tgt:     collector.Target{Cluster: "pg", Pod: "pg-1", Source: collector.SourceK8sEvents},
			col:     "k8s_events",
			events:  one,
			wantErr: "target has no namespace or cluster",
		},
		{
			name:    "target with no cluster",
			tgt:     collector.Target{Namespace: "prod", Pod: "pg-1", Source: collector.SourceK8sEvents},
			col:     "k8s_events",
			events:  one,
			wantErr: "target has no namespace or cluster",
		},
		{
			// The class gate. Ruled in requirements.md:133 as six members and minted in
			// collector/sink.go as five, so the sixth (the logs class) is rejected today
			// and this is the test that fails when it is minted -- which is the point of
			// asserting the gate rather than trusting the enum.
			name:    "unknown class",
			tgt:     eventTarget,
			col:     "k8s_events",
			events:  []collector.Event{ev("nonsense", seriesNow, "R", "S", "D")},
			wantErr: `event 0 has unknown class "nonsense"`,
		},
		{
			// The gate runs over the whole slice, not just the first element: a bad class
			// at index 1 of a valid set is the same bug as at index 0, and the message
			// has to name the index to be diagnosable.
			name:    "unknown class at index 1 of a valid set",
			tgt:     eventTarget,
			col:     "k8s_events",
			events:  []collector.Event{one[0], ev("nonsense", seriesNow, "R", "S", "D")},
			wantErr: `event 1 has unknown class "nonsense"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := openMem(t, seriesNow)
			err := s.PublishEvents(tt.tgt, tt.col, tt.events)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("PublishEvents: %v", err)
			case tt.wantErr != "" && err == nil:
				t.Fatalf("PublishEvents = nil, want %q", tt.wantErr)
			case tt.wantErr != "" && !contains(err.Error(), tt.wantErr):
				t.Fatalf("PublishEvents error = %q, want it to contain %q", err, tt.wantErr)
			}
			if got := countRows(t, s, "event_current"); (got > 0) != tt.wantRow {
				t.Errorf("event_current rows = %d, want a row: %v", got, tt.wantRow)
			}
			// A rejected publish must not have touched sink_current either: the two
			// write seams share the store and nothing else.
			if got := countRows(t, s, "sink_current"); got != 0 {
				t.Errorf("sink_current rows = %d after a %s publish, want 0", got, map[bool]string{true: "successful", false: "rejected"}[tt.wantErr == ""])
			}
		})
	}
}

// TestPublishEventsRoundTrip is the blob's contract: what goes in comes back, field
// for field, in order, with the timestamps intact to the nanosecond. The instants are
// in a +02:00 zone so a store that stored a local-time string and read it back as
// UTC (a one-off two-hour error) fails here, and one that truncated the fraction
// fails on the .123456789.
func TestPublishEventsRoundTrip(t *testing.T) {
	zone := time.FixedZone("CET", 2*60*60)
	want := []collector.Event{
		ev(collector.EventPhaseTransition, time.Date(2026, 11, 23, 9, 11, 42, 123456789, zone), "StartPrimary", "cluster/pg", "started primary"),
		ev(collector.EventK8sEvent, time.Date(2026, 11, 23, 9, 12, 7, 5, zone), "Pulling", "pod/pg-1", `Successfully pulled image "postgres:16.4"`),
		ev(collector.EventPromotion, time.Date(2026, 11, 23, 9, 12, 7, 6, zone), "Promoted", "pod/pg-1", "promoted to primary"),
	}
	s := openMem(t, seriesNow)
	if err := s.PublishEvents(eventTarget, "k8s_events", want); err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}

	got, err := s.Events(context.Background(), api.ListQuery{})
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("Events returned %d rows, want %d", len(got), len(want))
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.Class != string(w.Class) || g.Reason != w.Reason || g.Subject != w.Subject || g.Detail != w.Detail {
			t.Errorf("event %d = %+v, want %+v", i, g, w)
		}
		// The pair is the one part of the view that does not come from the blob: the
		// payload has no cluster to carry, so the read copies the row's two key
		// columns. Every assertion above passed while both were empty strings.
		if g.Namespace != eventTarget.Namespace || g.Cluster != eventTarget.Cluster {
			t.Errorf("event %d namespace/cluster = %q/%q, want %q/%q",
				i, g.Namespace, g.Cluster, eventTarget.Namespace, eventTarget.Cluster)
		}
		// Compared as an instant, not a rendering: the whole reason api/events.go:166
		// exists is that a rendering is not an ordering.
		if g.At.UTC().UnixNano() != w.At.UTC().UnixNano() {
			t.Errorf("event %d At = %v (%d), want %v (%d)",
				i, g.At, g.At.UTC().UnixNano(), w.At.UTC(), w.At.UTC().UnixNano())
		}
		if g.At.Location() != time.UTC {
			t.Errorf("event %d At location = %v, want UTC (the DTO renders UTC and the "+
				"store normalises so a caller never has to)", i, g.At.Location())
		}
	}
}

// TestEventsScopes checks the two columns the read can filter on, and the one it
// cannot. The third case (q.DB) is the documented gap rather than a bug: dto.EventView
// has no database field, so the row does not know which database it is about and a
// filter on it would be a filter on a column that does not exist.
func TestEventsScopes(t *testing.T) {
	s := openMem(t, seriesNow)
	prod := []collector.Event{
		ev(collector.EventK8sEvent, seriesNow.Add(-time.Hour), "Pulling", "pod/pg-1", "a"),
		ev(collector.EventFencing, seriesNow.Add(-2*time.Hour), "Fenced", "cluster/pg", "b"),
	}
	dev := []collector.Event{
		ev(collector.EventBackup, seriesNow.Add(-3*time.Hour), "BackupSucceeded", "cluster/pg", "c"),
	}
	if err := s.PublishEvents(eventTarget, "k8s_events", prod); err != nil {
		t.Fatalf("PublishEvents(prod): %v", err)
	}
	if err := s.PublishEvents(eventTarget2, "k8s_events", dev); err != nil {
		t.Fatalf("PublishEvents(dev): %v", err)
	}

	tests := []struct {
		name string
		q    api.ListQuery
		want []dto.EventView
	}{
		{"unscoped", api.ListQuery{}, append(viewsOf(eventTarget, prod), viewsOf(eventTarget2, dev)...)},
		{
			name: "namespace only",
			q:    api.ListQuery{Namespace: "prod"},
			want: viewsOf(eventTarget, prod),
		},
		{
			name: "cluster only",
			q:    api.ListQuery{Cluster: "db"},
			want: viewsOf(eventTarget2, dev),
		},
		{
			name: "namespace and cluster, matching",
			q:    api.ListQuery{Namespace: "prod", Cluster: "pg"},
			want: viewsOf(eventTarget, prod),
		},
		{
			// The pair case. Each half alone returns rows; together they must not. This
			// is what catches a builder that appends one condition and drops the other --
			// with only the two single-column cases above, dropping either half still
			// passes.
			name: "namespace and cluster, not co-occurring",
			q:    api.ListQuery{Namespace: "prod", Cluster: "db"},
			want: nil,
		},
		{
			name: "a namespace with no rows",
			q:    api.ListQuery{Namespace: "absent"},
			want: nil,
		},
		{
			// q.DB is not a column of event_current and cannot be: see the header's
			// scoping section. The expectation is "everything", which is the gap written
			// down as a test so it is a known gap and not an untested one.
			name: "db filter is not a scope here",
			q:    api.ListQuery{DB: "app"},
			want: append(viewsOf(eventTarget, prod), viewsOf(eventTarget2, dev)...),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.Events(context.Background(), tt.q)
			if err != nil {
				t.Fatalf("Events(%+v): %v", tt.q, err)
			}
			if got == nil {
				t.Fatalf("Events(%+v) = nil, want a non-nil slice", tt.q)
			}
			if !reflect.DeepEqual(keySet(got), keySet(tt.want)) {
				t.Errorf("Events(%+v) = %v, want %v", tt.q, got, tt.want)
			}
		})
	}
}

// TestEventsWindowFilter checks the Go-side window: At lives inside the blob, so the
// window s.window resolves is applied per decoded event rather than in SQL.
func TestEventsWindowFilter(t *testing.T) {
	fresh := ev(collector.EventK8sEvent, seriesNow.Add(-time.Hour), "Fresh", "pod/pg-1", "inside")
	old := ev(collector.EventK8sEvent, seriesNow.Add(-30*24*time.Hour), "Old", "pod/pg-1", "outside")

	s := openMem(t, seriesNow)
	if err := s.PublishEvents(eventTarget, "k8s_events", []collector.Event{fresh, old}); err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}

	tests := []struct {
		name string
		q    api.ListQuery
		want []dto.EventView
	}{
		// The default window is the store's own 24 h (topn.go:354's window), so the
		// 30-day-old event is not in the answer even though it is in the table.
		{"default window", api.ListQuery{}, viewsOf(eventTarget, []collector.Event{fresh})},
		{
			name: "a window that covers both",
			q:    api.ListQuery{From: seriesNow.Add(-60 * 24 * time.Hour), To: seriesNow},
			want: viewsOf(eventTarget, []collector.Event{fresh, old}),
		},
		{
			name: "a window that covers only the old one",
			q:    api.ListQuery{From: seriesNow.Add(-31 * 24 * time.Hour), To: seriesNow.Add(-29 * 24 * time.Hour)},
			want: viewsOf(eventTarget, []collector.Event{old}),
		},
		{
			// A reversed pair is passed through by window() (A3's S49) and produces the
			// empty answer here, which is the honest one.
			name: "a reversed window",
			q:    api.ListQuery{From: seriesNow, To: seriesNow.Add(-24 * time.Hour)},
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.Events(context.Background(), tt.q)
			if err != nil {
				t.Fatalf("Events(%+v): %v", tt.q, err)
			}
			if !reflect.DeepEqual(keySet(got), keySet(tt.want)) {
				t.Errorf("Events(%+v) = %v, want %v", tt.q, got, tt.want)
			}
		})
	}
}

// TestPublishEventsReplaces is the interface's actual verb: "PublishEvents replaces
// the stored events for (tgt, collectorName), leaving that bucket's samples and
// probes intact." The second half of that sentence is a cross-table claim, so the
// test publishes through all three seams and checks the two it did not write.
func TestPublishEventsReplaces(t *testing.T) {
	s := openMem(t, seriesNow)
	first := []collector.Event{ev(collector.EventK8sEvent, seriesNow.Add(-time.Hour), "First", "pod/pg-1", "one")}
	second := []collector.Event{ev(collector.EventK8sEvent, seriesNow, "Second", "pod/pg-1", "two")}

	sample := sinkSample("pg_stat_statements_mean_exec_time", 1.5, seriesNow.Add(-time.Minute), seriesNow)
	if err := s.Publish(eventTarget, "pg_stat_statements", []collector.Sample{sample}); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if err := s.PublishEvents(eventTarget, "k8s_events", first); err != nil {
		t.Fatalf("PublishEvents(first): %v", err)
	}
	if err := s.PublishEvents(eventTarget, "k8s_events", second); err != nil {
		t.Fatalf("PublishEvents(second): %v", err)
	}

	if got := countRows(t, s, "event_current"); got != 1 {
		t.Errorf("event_current rows = %d, want 1 (a replace, not an append)", got)
	}
	got, err := s.Events(context.Background(), api.ListQuery{})
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	if !reflect.DeepEqual(keySet(got), keySet(viewsOf(eventTarget, second))) {
		t.Errorf("Events = %v, want only the second set (the first is replaced)", got)
	}
	// The other seam's rows, in the other table, unchanged.
	if samples := s.Samples(eventTarget, "pg_stat_statements"); len(samples) != 1 {
		t.Errorf("Samples = %d rows after two event publishes, want the 1 sample still there", len(samples))
	}
}

// TestPurgeEvents is retention.go's count for this table: the rows past the store's
// window go and the current one stays. The old row is inserted directly because
// PublishEvents stamps ingested_at with the store's clock, so the only way to have a
// row from 48 h ago in a 24 h store is to write its timestamp by hand -- the same way
// retention_test.go:386 gets one for sink_current.
func TestPurgeEvents(t *testing.T) {
	s := openMem(t, seriesNow)
	fresh := ev(collector.EventK8sEvent, seriesNow.Add(-time.Hour), "Fresh", "pod/pg-1", "inside")
	if err := s.PublishEvents(eventTarget, "k8s_events", []collector.Event{fresh}); err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}
	if _, err := s.DB().Exec(
		`INSERT OR REPLACE INTO event_current (namespace, cluster, pod, collector, payload, ingested_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		"prod", "pg", "pg-2", "k8s_events", []byte("x"), unix(seriesNow.Add(-48*time.Hour)),
	); err != nil {
		t.Fatalf("insert old row: %v", err)
	}

	report, err := s.Purge(context.Background())
	if err != nil {
		t.Fatalf("Purge: %v", err)
	}
	if report.EventsDeleted != 1 {
		t.Errorf("EventsDeleted = %d, want 1 (the 48 h old row; the current one stays)", report.EventsDeleted)
	}
	if got := countRows(t, s, "event_current"); got != 1 {
		t.Errorf("event_current rows after Purge = %d, want 1", got)
	}
	// The surviving row is still readable, so the delete removed a bucket and not the
	// table's contents.
	rows, err := s.Events(context.Background(), api.ListQuery{})
	if err != nil {
		t.Fatalf("Events after Purge: %v", err)
	}
	if !reflect.DeepEqual(keySet(rows), keySet(viewsOf(eventTarget, []collector.Event{fresh}))) {
		t.Errorf("Events after Purge = %v, want the fresh bucket's rows", rows)
	}
}

// TestEventsUndecodableBlob is the failure mode sink.go:140-145 says its own
// signature cannot express: Samples has no error return, so a bad blob there is a
// silent empty answer. Events has an error, so the test pins that a bad blob is
// named -- the bucket, not "row 3".
func TestEventsUndecodableBlob(t *testing.T) {
	s := openMem(t, seriesNow)
	_, err := s.DB().Exec(
		`INSERT OR REPLACE INTO event_current (namespace, cluster, pod, collector, payload, ingested_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		"prod", "pg", "pg-1", "k8s_events", []byte("not a gob stream"), unix(seriesNow),
	)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	got, err := s.Events(context.Background(), api.ListQuery{})
	if err == nil {
		t.Fatalf("Events = %v, nil; want an error for an undecodable blob", got)
	}
	if want := "store: decode k8s_events events for prod/pg/pg-1"; !contains(err.Error(), want) {
		t.Errorf("Events error = %q, want it to contain %q", err, want)
	}
	if got != nil {
		t.Errorf("Events returned %v alongside an error, want nil", got)
	}
}

// TestEventsNilReceiver is the 2b63f1e typed-nil contract api/events.go:249-252
// states and that every store method has to honour: cfg.Events = (*store.Store)(nil)
// is not == nil, so the accessor hands back the typed nil and the method answers on
// it. The answer is emptyEventsSource's own -- empty, no error -- which is the point:
// a store that is not open has no events, and a 500 would describe it as unreadable.
func TestEventsNilReceiver(t *testing.T) {
	var s *Store
	got, err := s.Events(context.Background(), api.ListQuery{})
	if err != nil {
		t.Fatalf("Events on a nil store: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Errorf("Events on a nil store = %v, want an empty non-nil slice", got)
	}
	// The write half cannot answer without a db, and says so rather than panicking.
	if err := s.PublishEvents(eventTarget, "k8s_events", nil); err == nil {
		t.Error("PublishEvents on a nil store = nil, want an error")
	}
}
