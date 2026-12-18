// events.go is the SQLite half of R5.9's events timeline, and it is one file with
// two jobs because the two jobs are the same table read from two directions:
// api.EventsSource (the read GET /api/v1/events serves from) and
// collector.EventPublisher (the write the k8s-events collector publishes into).
//
// # The two interfaces this file closes
//
// api/events.go:47-51 promised this file by name: "When A5 writes store.Events,
// the `var _ api.EventsSource = (*Store)(nil)` assertion goes in with it
// (detail.go:74 and rollups.go:54 are the two precedents), and until then the
// interface has no implementation outside this package's own test stub — which is
// the honest state, not a gap this file can close." The stub is
// emptyEventsSource at api/events.go:234, whose Events answers `nil, nil`, and
// api/events.go:34-38 records the measurement that made it necessary
// (`grep -rn 'func (s \*Store) Events' internal/store/` returning nothing). This
// file is the method that makes that grep non-empty. The one line in cmd/pgsi
// that stops api.Config's accessor choosing the stub — assigning Config.Events —
// is A1's file and is reported rather than edited here.
//
// The write half is collector/sink.go:258's EventPublisher, which had no
// implementation either. sink.go:241-244 gives the reason it is a separate
// interface rather than a fourth Sink method: "adding it to Sink would force every
// implementation, including the Phase 3 SQLite store, to grow a method it has no
// table to answer from". The table is schema.go's eventTable, and this file is the
// method.
//
// # Why a blob keyed like sink_current, and not a normalised events table
//
// The interface's word is *replace*: "PublishEvents replaces the stored events for
// (tgt, collectorName), leaving that bucket's samples and probes intact." A
// normalised table — one row per event, PK over (class, at, reason, subject) —
// cannot honour a replace without minting an event id, and sink.go:245-252 says
// the id is not this phase's to mint: "The alternative — the store appending, with
// a cap and an identity to dedup on — needs an event id and a retention window
// that R5.9's row does not name and that the ruling did not rule, so it is Phase
// 8's decision to make... Until then the k8s-events collector owns its own window
// and reports the whole of it each round... and the store serves the last-good
// window."
//
// "The store serves the last-good window" is exactly sink_current's shape: one
// blob per (namespace, cluster, pod, collector), replaced whole. So event_current
// is sink_current's twin rather than a new shape — same key, same INSERT OR
// REPLACE, same gob encoding. sink.go:13-33 carries the gob argument and it
// applies verbatim here, with one field making it sharper rather than merely
// cheaper: collector.Event.At is the value the whole timeline orders on
// (api/events.go:166-168 renders it as `%019d` of UnixNano precisely because
// RFC3339 does not sort), and it is the one field a JSON round-trip would round
// away and gob's time.Time encoder keeps.
//
// # What the read can scope by, and what it cannot
//
// api.ListQuery carries six fields; two of them are usable here as filters, and
// both are now on the row as well: namespace and cluster are columns of the table,
// and A3's S398's sibling ruling in requirements.md moved them onto dto.EventView
// as the row's key — which is what the read below copies onto every view it
// returns, from the row's own columns and not from q. q.DB is not usable and cannot
// be: the row has no database to compare against, so a cluster whose pods serve two
// databases stores one blob per (pod, collector) and no filter can separate the two
// databases' events. That is the DTO's gap and not this method's — the ruling gave
// the row its scope pair and left the database axis where the collector left it, on
// the query rows, because collector.Event carries no datname to filter on. q.Limit
// is unused for the reason QueryList and Tags give it — R8.10's paging is the
// handler's, and a source that returned a page makes meta.total report the page.
//
// The window filter runs in Go rather than SQL for the same reason the blob forces
// everything else to: At lives inside the payload, not in a column. s.window
// resolves the pair the way every other read does, and each decoded event is
// tested against it.
//
// # The nil receiver
//
// api/events.go:249-252 carries the typed-nil caveat (2b63f1e): "cfg.Events =
// (*store.Store)(nil) is not == nil, so the accessor hands back the typed nil and
// the implementation must answer on a nil receiver." Events answers an empty slice
// with no error — the same answer emptyEventsSource gives, which is the point. A
// store that is not open has no events, and a 500 would describe the store as
// unreadable when the accessor already knew it was absent.
package store

import (
	"bytes"
	"context"
	"encoding/gob"
	"fmt"

	"github.com/syst-m/pgsql-insights/internal/api"
	"github.com/syst-m/pgsql-insights/internal/api/dto"
	"github.com/syst-m/pgsql-insights/internal/collector"
)

// The two contracts this file exists to satisfy, asserted rather than implied.
// api/events.go:48 names the first as the line that has to accompany the method;
// the second is collector/sink.go:258's, and sink.go:239-244 is the reason it
// needs its own assertion rather than riding on sink.go:60's.
var (
	_ collector.EventPublisher = (*Store)(nil)
	_ api.EventsSource         = (*Store)(nil)
)

// eventPayload is what one event_current row's blob holds.
//
// The wrapper repeats sink.go:62-70's argument verbatim and for the same reason:
// encoding []collector.Event directly would work today and would need every reader
// to guess whether a given blob is a slice or a struct the first time a second
// field is added to it. A named shape is what lets the row grow (a captured_at
// alongside the events, say) without a reader having to know which generation it is
// reading.
type eventPayload struct {
	Events []collector.Event
}

// upsertEventSQL writes one (namespace, cluster, pod, collector) row, replacing
// whatever was there. It is upsertSinkSQL's shape with the table name changed, and
// that is the point: the two tables hold two payload classes behind one key, and
// two statements that differ only in the table name cannot drift in their column
// list the way two hand-written INSERTs can.
const upsertEventSQL = `
	INSERT OR REPLACE INTO event_current
		(namespace, cluster, pod, collector, payload, ingested_at)
	VALUES (?, ?, ?, ?, ?, ?)`

// selectEventBucketsSQL reads the stored blobs in q's scope.
//
// The four key columns are selected alongside the payload so a blob that fails to
// decode can be named in the error — "events for prod/pg/pg-1/k8s-events" is a
// diagnosable failure and "row 3" is not. The read path's error return is why this
// differs from selectSinkSQL's caller: Samples has no error in its signature and
// has to answer empty for a bad blob, and Events does have one.
const selectEventBucketsSQL = `
	SELECT namespace, cluster, pod, collector, payload FROM event_current
`

// PublishEvents implements collector.EventPublisher: it replaces the stored event
// set for (tgt, collectorName), leaving that bucket's samples and probes intact
// because it writes a different table.
//
// The interface names its second parameter `collectorName` rather than
// `collector`, which is the shadowing sink.go:93-96 documents for Publish (whose
// parameter is `name` for that reason). Here the two spellings agree: the
// interface's name is the one that does not shadow the package the first
// parameter's type comes from, so it is used as-is.
//
// The class gate is not Publish's shape — Publish validates its target and name
// and nothing about the samples — and it is here because the two payloads are
// checked in different places. A Sample's metric name is unconstrained by the
// spec; an Event's Class is a closed five-member enum that collector.ValidEventClass
// defines and that dto/events.go:12-16 promises the document's `enum:` renders.
// The API's read path validates nothing, so the write is the only place a class
// outside the five can be caught before it reaches a response — and once it is in
// the blob it is in every response until the row is replaced.
//
// An empty event set is stored, not skipped, for sink.go:98-102's reason applied
// to this table: the scheduler does not call Publish on a failed round, so an
// empty set means a collector that succeeded and genuinely saw nothing, which is
// the answer-not-available-vs-empty distinction R3.14's rule is about.
func (s *Store) PublishEvents(tgt collector.Target, collectorName string, events []collector.Event) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("store: publish events: store is not open")
	}
	switch {
	case collectorName == "":
		return fmt.Errorf("store: publish events: empty collector name for %s", tgt.Key())
	case tgt.Namespace == "" || tgt.Cluster == "":
		// The same either-one-gate sink.go:107-116 records for A3's S47: the message
		// names both fields, so it has to fire when either is missing. An empty Pod is
		// allowed (a cluster-scoped source), and Role/Address/PGMajor are not columns.
		return fmt.Errorf("store: publish events %s: target has no namespace or cluster", collectorName)
	}
	for i, e := range events {
		if !collector.ValidEventClass(e.Class) {
			return fmt.Errorf("store: publish events %s for %s: event %d has unknown class %q",
				collectorName, tgt.Key(), i, e.Class)
		}
	}

	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(eventPayload{Events: events}); err != nil {
		return fmt.Errorf("store: encode %s events for %s: %w", collectorName, tgt.Key(), err)
	}

	if _, err := s.db.Exec(upsertEventSQL,
		tgt.Namespace, tgt.Cluster, tgt.Pod, collectorName, buf.Bytes(), unix(s.now())); err != nil {
		return fmt.Errorf("store: publish events %s for %s: %w", collectorName, tgt.Key(), err)
	}
	return nil
}

// Events implements api.EventsSource: every stored event in q's scope and window,
// unpaged, in whatever order the rows come back in — api/events.go's pageEvents
// sorts and cuts, and a source that ordered them itself would be a second sort the
// handler cannot undo.
//
// The return is always non-nil, so a caller's `len(x)` and `x != nil` agree (the
// rule sink.go:165-169 states for Samples and every list read follows).
func (s *Store) Events(ctx context.Context, q api.ListQuery) ([]dto.EventView, error) {
	if s == nil || s.db == nil {
		// The typed-nil answer api/events.go:249-252 requires; see the header.
		return []dto.EventView{}, nil
	}
	from, to := s.window(q.From, q.To)

	w := newWhere()
	if q.Namespace != "" {
		w.eq("namespace", q.Namespace)
	}
	if q.Cluster != "" {
		w.eq("cluster", q.Cluster)
	}
	// q.DB is deliberately not a condition. The header's scoping section gives the
	// reason: the row has no database to compare against, and a condition on a
	// column that does not exist is a SQL error while a condition on the wrong
	// column is a silently empty timeline.

	rows, err := s.db.QueryContext(ctx, selectEventBucketsSQL+w.String(), w.Args()...)
	if err != nil {
		return nil, fmt.Errorf("store: events: %w", err)
	}
	defer rows.Close()

	out := []dto.EventView{}
	for rows.Next() {
		var namespace, cluster, pod, name string
		var blob []byte
		if err := rows.Scan(&namespace, &cluster, &pod, &name, &blob); err != nil {
			return nil, fmt.Errorf("store: events scan: %w", err)
		}
		var p eventPayload
		if err := gob.NewDecoder(bytes.NewReader(blob)).Decode(&p); err != nil {
			// Unlike Samples, this signature has somewhere to put the failure, so an
			// undecodable blob is an error here rather than a silent empty answer — the
			// distinction sink.go:140-145 says its own signature cannot make.
			return nil, fmt.Errorf("store: decode %s events for %s/%s/%s: %w",
				name, namespace, cluster, pod, err)
		}
		for _, e := range p.Events {
			at := e.At.UTC()
			if at.Before(from) || at.After(to) {
				continue
			}
			out = append(out, dto.EventView{
				Namespace: namespace,
				Cluster:   cluster,
				Class:     string(e.Class),
				At:        at,
				Reason:    e.Reason,
				Subject:   e.Subject,
				Detail:    e.Detail,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: events rows: %w", err)
	}
	return out, nil
}
