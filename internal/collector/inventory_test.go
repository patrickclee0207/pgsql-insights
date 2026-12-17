package collector

// Tests for the S1 inventory collector — R5.9's four event classes.
//
// The shape of this file follows events_test.go rather than a SQL collector's
// test, because the collector it tests has the same shape: a fetch seam filled
// with a canned body, a pure derivation function, and a Result with no samples.
// The difference is what the derivation is measured against. events_test.go can
// diff its whole output against three recorded API responses
// (events_test.go:44-60's eventsFixtureDir), because the k8s-events collector's
// input is one `events` list per namespace and those bytes were captured from the
// reference environment. Here the input is a Cluster CR and there is no recorded
// CR in the repo to read: internal/discovery builds its CRs as
// unstructured.Unstructured values inside its own tests
// (internal/discovery/build_test.go's clusterCR helper), and testdata/ has no
// `clusters` directory. So the fixture below is authored, and authored from the
// capture where the capture has the field — every value in
// inventoryRealCRBody that testdata/api/clusters.json also carries (the name, the
// phase, the four conditions with their lastTransitionTimes, currentPrimary, the
// instance names) is copied from it, and the four it does not carry
// (currentPrimaryTimestamp, the two backup timestamps, managedFields) is authored
// and named as authored on the const. That is a stated deviation from R16.3's
// "tested against real output rather than a hand-written sample"
// (requirements.md:303), not a claim that this is a capture.
//
// What the tests cover, in order: the constructor's nil-fetch rule, the
// Descriptor, the three Collect failure paths and the address it fetched, the
// golden event set for the reference cluster, the annotation grammar, the
// fencing timestamp rule, the not-known rule applied to each class, and
// determinism.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/syst-m/pgsql-insights/internal/collector/pgversion"
)

// The compile-time half of the contract, as every collector file states it.
var _ Collector = (*InventoryCollector)(nil)

// inventoryRealCRBody is the reference cluster's Cluster CR, as far as the repo
// has one recorded.
//
// Copied from testdata/api/clusters.json's first entry: metadata.name,
// status.phase, status.currentPrimary, status.instanceNames (the instanceList
// names) and all four status.conditions entries with their lastTransitionTimes
// are that capture's values. The four fields the DTO does not carry are authored
// here and are the only invented bytes in this const:
// status.currentPrimaryTimestamp (the DTO has no such field; the value is the
// primary pod's own startedAt from the capture, which is the closest real instant
// to "when this pod became the primary"), status.lastSuccessfulBackup and
// status.lastFailedBackup (both Deprecated in §1.3, so the capture omits them),
// and metadata.managedFields (not in the DTO either).
//
// The fenced annotation is absent, matching the capture's `"fenced": null`, so
// this fixture exercises three of the four classes; the fourth is
// inventoryFencedCRBody.
const inventoryRealCRBody = `{
  "apiVersion": "postgresql.cnpg.io/v1",
  "kind": "Cluster",
  "metadata": {
    "name": "rev-proxy-pg",
    "namespace": "ai-api-gateway",
    "managedFields": [
      {"apiVersion": "postgresql.cnpg.io/v1", "operation": "Update", "subresource": "", "time": "2026-11-17T11:39:42Z"},
      {"apiVersion": "postgresql.cnpg.io/v1", "operation": "Update", "subresource": "status", "time": "2026-12-17T00:00:00Z"}
    ]
  },
  "status": {
    "phase": "Cluster in healthy state",
    "currentPrimary": "rev-proxy-pg-2",
    "currentPrimaryTimestamp": "2026-11-15T07:55:45Z",
    "lastSuccessfulBackup": "2026-12-01T02:00:00Z",
    "lastFailedBackup": "2026-10-04T03:12:00Z",
    "instanceNames": ["rev-proxy-pg-1", "rev-proxy-pg-2"],
    "conditions": [
      {"type": "Initialized", "status": "True", "reason": "BootstrapCompleted",
       "message": "Cluster has been bootstrapped", "lastTransitionTime": "2026-09-23T08:44:51Z"},
      {"type": "ConsistentSystemID", "status": "True", "reason": "Unique",
       "message": "A single, unique system ID was found across reporting instances.",
       "lastTransitionTime": "2026-11-15T07:54:19Z"},
      {"type": "Ready", "status": "True", "reason": "ClusterIsReady",
       "message": "Cluster is Ready", "lastTransitionTime": "2026-11-17T11:39:42Z"},
      {"type": "ContinuousArchiving", "status": "True", "reason": "ContinuousArchivingSuccess",
       "message": "Continuous archiving is working", "lastTransitionTime": "2026-11-17T11:40:43Z"}
    ]
  }
}`

// inventoryFencedCRBody is a two-instance cluster with one instance fenced.
//
// Authored, because the reference capture has `"fenced": null` and R5.9's
// fencing class needs a CR that actually fences something. The annotation is the
// current JSON-array spelling
// (docs/research/cloudnativepg.md:421's `FencedInstanceAnnotation` row); the
// other spellings are covered by TestInventoryFencedPods.
const inventoryFencedCRBody = `{
  "apiVersion": "postgresql.cnpg.io/v1",
  "kind": "Cluster",
  "metadata": {
    "name": "pgs-db",
    "namespace": "database",
    "annotations": {"cnpg.io/fencedInstances": "[\"pgs-db-2\"]"},
    "managedFields": [
      {"apiVersion": "postgresql.cnpg.io/v1", "operation": "Update", "subresource": "", "time": "2026-12-16T18:25:00Z"}
    ]
  },
  "status": {
    "phase": "Cluster in healthy state",
    "currentPrimary": "pgs-db-1",
    "currentPrimaryTimestamp": "2026-12-16T18:24:31Z",
    "instanceNames": ["pgs-db-1", "pgs-db-2", "pgs-db-3"],
    "conditions": [
      {"type": "Ready", "status": "True", "reason": "ClusterIsReady",
       "message": "Cluster is Ready", "lastTransitionTime": "2026-12-16T18:24:31Z"}
    ]
  }
}`

// stubClusterFetch is the ClusterStatusFetch seam filled with a canned response.
//
// A struct with a method rather than a closure, for the reason
// events_test.go:71-76 gives for its own two stubs: "the seam's contract is not
// only what it returns but what it was asked for, and Target.Address is the only
// place a [non-SQL] collector can learn the URL. A collector that fetched a
// hardcoded [endpoint] instead of tgt.Address would pass a return-value-only
// test."
type stubClusterFetch struct {
	status int
	body   string
	err    error

	calls int
	urls  []string
}

func (s *stubClusterFetch) fetch(_ context.Context, url string) (int, []byte, error) {
	s.calls++
	s.urls = append(s.urls, url)
	return s.status, []byte(s.body), s.err
}

// inventoryTarget builds the S1 target whose Address is the reference cluster's
// CR URL — the value cmd/pgsi/targets.go's clusterCRURL builds and Collect fetches.
func inventoryTarget() Target {
	return Target{
		Namespace: "ai-api-gateway",
		Cluster:   "rev-proxy-pg",
		Address:   "https://10.0.0.1:6443/apis/postgresql.cnpg.io/v1/namespaces/ai-api-gateway/clusters/rev-proxy-pg",
		Source:    SourceClusterStatus,
		PGMajor:   17,
	}
}

// mustInventoryCollector builds a collector over a stub and fails instead of
// returning a half-built one, so the tests below never assert against a nil.
func mustInventoryCollector(t *testing.T, s *stubClusterFetch) *InventoryCollector {
	t.Helper()

	c, err := NewInventoryCollector(s.fetch)
	if err != nil {
		t.Fatalf("NewInventoryCollector: %v", err)
	}
	if c == nil {
		t.Fatal("NewInventoryCollector returned a nil collector with a nil error")
	}
	return c
}

// clusterCRBody decodes a fixture body into the collector's own type, so a test
// of clusterEvents can be written against the same JSON Collect is given. The
// decode is the one Collect performs, so a fixture that does not decode fails
// here exactly as it would in a round.
func clusterCRBody(t *testing.T, body string) clusterCR {
	t.Helper()

	var cr clusterCR
	if err := json.Unmarshal([]byte(body), &cr); err != nil {
		t.Fatalf("json.Unmarshal fixture: %v\nbody:\n%s", err, body)
	}
	return cr
}

func TestNewInventoryCollectorRejectsNilFetch(t *testing.T) {
	// The constructor refuses rather than defaulting, for pooler_test.go:119-122's
	// reason, which applies verbatim: there is nothing to default it to, and
	// returning a collector with a nil error would move a start-up failure to a
	// run-time one.
	c, err := NewInventoryCollector(nil)
	if err == nil {
		t.Fatal("NewInventoryCollector(nil) error = nil, want one")
	}
	if c != nil {
		t.Errorf("NewInventoryCollector(nil) = %v, want nil alongside the error", c)
	}
	// The message names the collector, because this error surfaces in a scheduler
	// log line alongside the other constructors' failures.
	if !strings.Contains(err.Error(), CollectorInventory) {
		t.Errorf("error %q does not name collector %q", err, CollectorInventory)
	}
}

func TestInventoryDescriptor(t *testing.T) {
	c := mustInventoryCollector(t, &stubClusterFetch{status: http.StatusOK, body: inventoryRealCRBody})
	d := c.Descriptor()

	if err := d.Validate(); err != nil {
		t.Fatalf("Descriptor.Validate: %v", err)
	}
	if d.Name != CollectorInventory {
		t.Errorf("Name = %q, want %q (§3.3's row name, and the R2.2 `collector` label)", d.Name, CollectorInventory)
	}
	if d.Interval != InventoryInterval {
		t.Errorf("Interval = %s, want %s (§3.3's `watch + 30 s resync` for the inventory row)", d.Interval, InventoryInterval)
	}
	if d.Source != SourceClusterStatus {
		t.Errorf("Source = %s, want %s (§3.2's S1, the Cluster CR — collector.go:95-98)", d.Source, SourceClusterStatus)
	}
	if d.Cost != CostCheap {
		t.Errorf("Cost = %s, want %s (an informer/CR read costs no SQL round-trip, collector.go:239-240)", d.Cost, CostCheap)
	}
	// Empty by design: the rule every non-SQL collector states (pooler_test.go:155-159)
	// is that ViewGroups is empty "which is how the framework tells 'no
	// transactions' from 'one empty one'".
	if len(d.ViewGroups) != 0 {
		t.Errorf("ViewGroups = %v, want empty (no SQL, so no view group to wrap in a transaction)", d.ViewGroups)
	}
	if d.Timeout != 0 {
		t.Errorf("Timeout = %s, want 0 (R2.1's 10 s default; a cheap collector does not set a shorter one)", d.Timeout)
	}
	// nil AppliesTo is the framework's "no opinion about versions": a Cluster CR's
	// status does not vary by PostgreSQL major.
	if d.AppliesTo != nil {
		t.Errorf("AppliesTo = non-nil, want nil (AllMajors: this source does not vary by PG major)")
	}
	for _, major := range append(pgversion.Majors(), 11, 12, 19, 20) {
		if !d.Applies(major) {
			t.Errorf("Applies(%d) = false, want true (nil AppliesTo is AllMajors)", major)
		}
	}
}

func TestInventoryDescriptorIsStable(t *testing.T) {
	// R2.1: the descriptor must be side-effect-free and return the same value every
	// call. It is a stored field, so this is cheap to pin — and with AppliesTo nil
	// there is no func field to work around, so a plain DeepEqual is the whole
	// check (pooler_test.go:190-196's noFunc dance exists only because that
	// descriptor can grow a non-nil AppliesTo).
	c := mustInventoryCollector(t, &stubClusterFetch{status: http.StatusOK})
	first := c.Descriptor()
	second := c.Descriptor()

	if !reflect.DeepEqual(first, second) {
		t.Errorf("Descriptor() differs between calls:\n first  = %+v\n second = %+v", first, second)
	}
}

func TestInventoryCollectWrapsFetchError(t *testing.T) {
	wantErr := errors.New("dial tcp 10.0.0.1:6443: connect: connection refused")
	c := mustInventoryCollector(t, &stubClusterFetch{err: wantErr})

	res, err := c.Collect(context.Background(), inventoryTarget())
	if err == nil {
		t.Fatalf("Collect() error = nil, want the fetch error wrapped")
	}
	if !errors.Is(err, wantErr) {
		t.Errorf("Collect() error = %v, want it to wrap %v", err, wantErr)
	}
	// An error round returns no result. A partial Result alongside an error is the
	// shape the framework has no use for: the scheduler discards it.
	if len(res.Events) != 0 || res.RoundTrips != 0 {
		t.Errorf("Collect() on error = %+v, want the zero Result", res)
	}
	if !strings.Contains(err.Error(), CollectorInventory) {
		t.Errorf("error %q does not name collector %q", err, CollectorInventory)
	}
	if !strings.Contains(err.Error(), inventoryTarget().Address) {
		t.Errorf("error %q does not name the URL it failed on", err)
	}
}

func TestInventoryCollectRejectsNon200(t *testing.T) {
	// A 401 or a 500 has not reported anything about the cluster. Publishing what
	// came back anyway — an error page with no JSON in it — is the R8.7 shape in
	// collector form, so the status code is checked before the body is touched.
	c := mustInventoryCollector(t, &stubClusterFetch{status: http.StatusNotFound, body: `{"kind":"Status"}`})

	res, err := c.Collect(context.Background(), inventoryTarget())
	if err == nil {
		t.Fatal("Collect() with status 404 error = nil, want one")
	}
	if !strings.Contains(err.Error(), "404") {
		t.Errorf("error %q does not report the status code", err)
	}
	if len(res.Events) != 0 {
		t.Errorf("Collect() on 404 returned %d events, want 0", len(res.Events))
	}
}

func TestInventoryCollectRejectsUnparseableBody(t *testing.T) {
	// A 200 whose body is not a Cluster is an error naming the URL, not a partial
	// parse: a collector that decodes half an object reports half a timeline.
	c := mustInventoryCollector(t, &stubClusterFetch{status: http.StatusOK, body: "{not json"})

	res, err := c.Collect(context.Background(), inventoryTarget())
	if err == nil {
		t.Fatal("Collect() with an unparseable body error = nil, want one")
	}
	if !strings.Contains(err.Error(), inventoryTarget().Address) {
		t.Errorf("error %q does not name the URL it failed to decode", err)
	}
	if len(res.Events) != 0 {
		t.Errorf("Collect() on a bad body returned %d events, want 0", len(res.Events))
	}
}

func TestInventoryCollectFetchesTargetAddress(t *testing.T) {
	// The one thing a return-value-only test cannot catch: a collector that fetches
	// a hardcoded URL and returns correct events is a collector that collects one
	// cluster no matter how many targets it is handed.
	tgt := inventoryTarget()
	s := &stubClusterFetch{status: http.StatusOK, body: inventoryRealCRBody}
	if _, err := mustInventoryCollector(t, s).Collect(context.Background(), tgt); err != nil {
		t.Fatalf("Collect: %v", err)
	}

	if s.calls != 1 {
		t.Fatalf("fetch called %d times, want exactly 1 per round", s.calls)
	}
	if len(s.urls) != 1 || s.urls[0] != tgt.Address {
		t.Errorf("fetch urls = %v, want [%s]", s.urls, tgt.Address)
	}
}

// TestInventoryRealClusterEvents is the golden set for the reference cluster:
// every event the capture can produce, in the order the timeline gets them.
//
// Seven events from one CR — four phase transitions (one per recorded condition),
// one promotion, two backups — and the fenced set is empty, matching the capture's
// `"fenced": null`. The order is the assertion as much as the contents are: the
// set is built in field order (conditions, then primary, then backups), and only
// the sort at inventory.go's clusterEvents turns that into a timeline.
func TestInventoryRealClusterEvents(t *testing.T) {
	got := clusterEvents(clusterCRBody(t, inventoryRealCRBody))

	want := []Event{
		{
			Class:  EventBackup,
			At:     time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC),
			Reason: reasonBackupSucceeded,
			Detail: "Cluster rev-proxy-pg last successful backup: 2026-12-01T02:00:00Z",
		},
		{
			Class:  EventPhaseTransition,
			At:     time.Date(2026, 11, 17, 11, 40, 43, 0, time.UTC),
			Reason: "ContinuousArchivingSuccess",
			Detail: "Cluster rev-proxy-pg condition ContinuousArchiving is True: Continuous archiving is working",
		},
		{
			Class:  EventPhaseTransition,
			At:     time.Date(2026, 11, 17, 11, 39, 42, 0, time.UTC),
			Reason: "ClusterIsReady",
			Detail: "Cluster rev-proxy-pg condition Ready is True: Cluster is Ready",
		},
		{
			Class:   EventPromotion,
			At:      time.Date(2026, 11, 15, 7, 55, 45, 0, time.UTC),
			Reason:  reasonRoleChanged,
			Subject: "rev-proxy-pg-2",
			Detail:  "rev-proxy-pg-2 is now the primary of cluster rev-proxy-pg; status.currentPrimaryTimestamp set to 2026-11-15T07:55:45Z",
		},
		{
			Class:  EventPhaseTransition,
			At:     time.Date(2026, 11, 15, 7, 54, 19, 0, time.UTC),
			Reason: "Unique",
			Detail: "Cluster rev-proxy-pg condition ConsistentSystemID is True: A single, unique system ID was found across reporting instances.",
		},
		{
			Class:  EventBackup,
			At:     time.Date(2026, 10, 4, 3, 12, 0, 0, time.UTC),
			Reason: reasonBackupFailed,
			Detail: "Cluster rev-proxy-pg last failed backup: 2026-10-04T03:12:00Z",
		},
		{
			Class:  EventPhaseTransition,
			At:     time.Date(2026, 9, 23, 8, 44, 51, 0, time.UTC),
			Reason: "BootstrapCompleted",
			Detail: "Cluster rev-proxy-pg condition Initialized is True: Cluster has been bootstrapped",
		},
	}

	if len(got) != len(want) {
		t.Fatalf("clusterEvents() = %d events, want %d\ngot  %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d differs:\n got  %+v\n want %+v", i, got[i], want[i])
		}
	}
	// Every event's At descends. Asserted separately from the table so a set that
	// has the right members in the wrong order fails as an ordering failure and
	// not as seven content ones.
	for i := 1; i < len(got); i++ {
		if got[i-1].At.Before(got[i].At) {
			t.Errorf("events[%d].At %s is before events[%d].At %s: the set is not newest-first",
				i-1, got[i-1].At, i, got[i].At)
		}
	}
}

// TestInventoryFencedClusterEvents covers the fourth class: one event per fenced
// instance, all stamped with the object's metadata write time.
func TestInventoryFencedClusterEvents(t *testing.T) {
	got := clusterEvents(clusterCRBody(t, inventoryFencedCRBody))

	// The fixture fences one instance and records four other derivable events
	// (one condition, one promotion); the fenced event shares their sort.
	var fenced []Event
	for _, e := range got {
		if e.Class == EventFencing {
			fenced = append(fenced, e)
		}
	}
	want := []Event{{
		Class:   EventFencing,
		At:      time.Date(2026, 12, 16, 18, 25, 0, 0, time.UTC),
		Reason:  reasonFenced,
		Subject: "pgs-db-2",
		Detail:  `Cluster pgs-db fences pgs-db-2 (cnpg.io/fencedInstances = ["pgs-db-2"])`,
	}}
	if len(fenced) != len(want) {
		t.Fatalf("fencing events = %+v, want %+v", fenced, want)
	}
	for i := range want {
		if fenced[i] != want[i] {
			t.Errorf("fencing event %d differs:\n got  %+v\n want %+v", i, fenced[i], want[i])
		}
	}
}

// TestInventoryFencedPods is the annotation grammar: the three spellings
// inventory.go's fencedPods accepts, plus the cases where it produces nothing.
//
// It tests the free function rather than the events so the wildcard expansion and
// the dedup are assertable without a timestamp fixture per row.
func TestInventoryFencedPods(t *testing.T) {
	instances := []string{"pgs-db-3", "pgs-db-1", "pgs-db-2"}

	tests := []struct {
		name       string
		annotation string
		instances  []string
		want       []string
	}{
		{"empty", "", instances, nil},
		{"whitespace only", "   ", instances, nil},
		{
			// The current CNPG shape (docs/research/cloudnativepg.md:421).
			"json array", `["pgs-db-2","pgs-db-3"]`, instances, []string{"pgs-db-2", "pgs-db-3"},
		},
		{
			// The legacy bare list, which the bracket-and-quote trim handles.
			"comma list", "pgs-db-3, pgs-db-1", instances, []string{"pgs-db-1", "pgs-db-3"},
		},
		{
			// Sorted, not insertion-ordered: the set is published every round and a
			// slice built from a map's iteration order would reshuffle the timeline.
			"unsorted input is sorted", `["pgs-db-3", "pgs-db-1", "pgs-db-2"]`, instances,
			[]string{"pgs-db-1", "pgs-db-2", "pgs-db-3"},
		},
		{"duplicates collapse", `["pgs-db-2","pgs-db-2","pgs-db-1"]`, instances, []string{"pgs-db-1", "pgs-db-2"}},
		{
			// "*" expands to the instance set, because Event.Subject names one
			// instance and a wildcard names all of them.
			"wildcard expands", "*", instances, []string{"pgs-db-1", "pgs-db-2", "pgs-db-3"},
		},
		{"wildcard with no instances", "*", nil, nil},
		{"empty array", "[]", instances, []string{}},
		{"blank entries", `["pgs-db-1", "", "  "]`, instances, []string{"pgs-db-1"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := fencedPods(tc.annotation, tc.instances)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("fencedPods(%q) = %v, want %v", tc.annotation, got, tc.want)
			}
		})
	}
}

// TestInventoryFencingTimestampSkipsStatusSubresource is the rule that keeps a
// week-old fence from looking like it happened this round.
//
// A CR whose only managedFields entry is the status subresource has no metadata
// write time, so the fencing class produces nothing even though the annotation
// fences an instance — the not-known rule at sink.go:213-219, applied to the one
// class whose field carries no timestamp of its own.
func TestInventoryFencingTimestampSkipsStatusSubresource(t *testing.T) {
	body := `{
  "apiVersion": "postgresql.cnpg.io/v1",
  "metadata": {
    "name": "pgs-db",
    "annotations": {"cnpg.io/fencedInstances": "[\"pgs-db-2\"]"},
    "managedFields": [
      {"apiVersion": "postgresql.cnpg.io/v1", "operation": "Update", "subresource": "status", "time": "2026-12-17T00:00:00Z"}
    ]
  },
  "status": {"phase": "Cluster in healthy state"}
}`
	cr := clusterCRBody(t, body)

	if _, ok := cr.metadataWriteTime(); ok {
		t.Fatal("metadataWriteTime() = ok for a status-only managedFields set, want !ok")
	}
	for _, e := range clusterEvents(cr) {
		if e.Class == EventFencing {
			t.Errorf("fencing event %v emitted without a metadata write time", e)
		}
	}
}

// TestInventoryFencingTakesNewestMetadataWrite pins the max-over-entries rule:
// two metadata writers, and the later one's time is the one the events carry.
func TestInventoryFencingTakesNewestMetadataWrite(t *testing.T) {
	body := `{
  "apiVersion": "postgresql.cnpg.io/v1",
  "metadata": {
    "name": "pgs-db",
    "annotations": {"cnpg.io/fencedInstances": "[\"pgs-db-2\"]"},
    "managedFields": [
      {"apiVersion": "postgresql.cnpg.io/v1", "operation": "Update", "subresource": "", "time": "2026-12-17T00:00:00Z"},
      {"apiVersion": "postgresql.cnpg.io/v1", "operation": "Update", "subresource": "", "time": "2026-12-16T09:15:00Z"},
      {"apiVersion": "postgresql.cnpg.io/v1", "operation": "Update", "subresource": "status", "time": "2026-12-17T23:59:59Z"}
    ]
  },
  "status": {"phase": "Cluster in healthy state"}
}`
	cr := clusterCRBody(t, body)

	got, ok := cr.metadataWriteTime()
	if !ok {
		t.Fatal("metadataWriteTime() = !ok, want the newest metadata write")
	}
	if want := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("metadataWriteTime() = %s, want %s (the newest non-status entry; the status entry at 23:59:59 must not win)",
			got, want)
	}
}

// TestInventoryOmitsUndatedEvents is sink.go:213-219's not-known rule applied to
// each class: a value with no readable time produces no event, and the rest of
// the set survives.
func TestInventoryOmitsUndatedEvents(t *testing.T) {
	body := `{
  "apiVersion": "postgresql.cnpg.io/v1",
  "metadata": {"name": "pgs-db"},
  "status": {
    "phase": "Cluster in healthy state",
    "currentPrimary": "pgs-db-1",
    "currentPrimaryTimestamp": "",
    "lastSuccessfulBackup": "not-a-time",
    "lastFailedBackup": "2026-10-04T03:12:00Z",
    "conditions": [
      {"type": "Ready", "status": "True", "reason": "ClusterIsReady", "message": "Cluster is Ready",
       "lastTransitionTime": ""},
      {"type": "PodDisruptionBudget", "status": "True", "reason": "PodDisruptionBudgetAvailable",
       "message": "Pod disruption budget is available", "lastTransitionTime": "2026-12-01T00:00:00Z"}
    ]
  }
}`
	got := clusterEvents(clusterCRBody(t, body))

	// Two events survive: the PDB condition and the failed backup. The three
	// undated values — the Ready condition, the promotion and the successful
	// backup — produce nothing.
	want := []Event{
		{
			Class:  EventPhaseTransition,
			At:     time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
			Reason: "PodDisruptionBudgetAvailable",
			Detail: "Cluster pgs-db condition PodDisruptionBudget is True: Pod disruption budget is available",
		},
		{
			Class:  EventBackup,
			At:     time.Date(2026, 10, 4, 3, 12, 0, 0, time.UTC),
			Reason: reasonBackupFailed,
			Detail: "Cluster pgs-db last failed backup: 2026-10-04T03:12:00Z",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("clusterEvents() =\n %+v\nwant\n %+v", got, want)
	}
}

// TestInventoryConditionReasonFallsBackToType covers the one field the class does
// not have a const for: a condition written without a reason still has a type, and
// an event with neither is dropped for the content rule events.go:256-260 applies
// to a contentless Kubernetes event.
func TestInventoryConditionReasonFallsBackToType(t *testing.T) {
	body := `{
  "apiVersion": "postgresql.cnpg.io/v1",
  "metadata": {"name": "pgs-db"},
  "status": {
    "conditions": [
      {"type": "RollingUpdate", "status": "True", "reason": "", "message": "in progress",
       "lastTransitionTime": "2026-12-02T00:00:00Z"},
      {"type": "", "status": "True", "reason": "", "message": "",
       "lastTransitionTime": "2026-12-03T00:00:00Z"}
    ]
  }
}`
	got := clusterEvents(clusterCRBody(t, body))

	want := []Event{{
		Class:  EventPhaseTransition,
		At:     time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC),
		Reason: "RollingUpdate",
		Detail: "Cluster pgs-db condition RollingUpdate is True: in progress",
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("clusterEvents() =\n %+v\nwant\n %+v", got, want)
	}
}

// TestInventoryEmptyCR: a CR with nothing in it is a successful round with no
// events, not an error. The scheduler publishes only when len(res.Events) > 0
// (scheduler.go:704-706), so an empty set costs nothing; an error would mark the
// target's round failed.
func TestInventoryEmptyCR(t *testing.T) {
	s := &stubClusterFetch{status: http.StatusOK, body: `{"apiVersion":"postgresql.cnpg.io/v1"}`}
	res, err := mustInventoryCollector(t, s).Collect(context.Background(), inventoryTarget())
	if err != nil {
		t.Fatalf("Collect on an empty CR = %v, want no error", err)
	}
	if res.Events != nil {
		t.Errorf("Collect on an empty CR returned %+v, want a nil Events slice", res.Events)
	}
	if res.RoundTrips != 0 {
		t.Errorf("RoundTrips = %d, want 0 (a non-SQL collector reports 0, pooler.go:118-123)", res.RoundTrips)
	}
}

// TestInventoryIsDeterministic: two rounds over the same CR produce byte-identical
// sets. The set is built from a map (the fenced annotation's parsed set) and a
// sort, and Go's map iteration order is randomised, so the sort is the only thing
// keeping the published bucket stable — which is the property this test pins
// rather than one it assumes.
func TestInventoryIsDeterministic(t *testing.T) {
	body := `{
  "apiVersion": "postgresql.cnpg.io/v1",
  "metadata": {
    "name": "pgs-db",
    "annotations": {"cnpg.io/fencedInstances": "[\"pgs-db-5\",\"pgs-db-1\",\"pgs-db-3\",\"pgs-db-2\",\"pgs-db-4\"]"},
    "managedFields": [{"apiVersion":"postgresql.cnpg.io/v1","operation":"Update","subresource":"","time":"2026-12-16T00:00:00Z"}]
  },
  "status": {
    "phase": "Cluster in healthy state",
    "currentPrimary": "pgs-db-1",
    "currentPrimaryTimestamp": "2026-12-15T00:00:00Z",
    "lastSuccessfulBackup": "2026-12-14T00:00:00Z",
    "lastFailedBackup": "2026-12-13T00:00:00Z",
    "conditions": [
      {"type": "Ready", "status": "True", "reason": "ClusterIsReady", "message": "Cluster is Ready",
       "lastTransitionTime": "2026-12-15T00:00:00Z"}
    ]
  }
}`
	cr := clusterCRBody(t, body)

	first := clusterEvents(cr)
	for i := 0; i < 20; i++ {
		if next := clusterEvents(cr); !reflect.DeepEqual(first, next) {
			t.Fatalf("clusterEvents() differs between calls:\n first = %+v\n next  = %+v", first, next)
		}
	}
	// Nine events: five fenced pods, one condition, one promotion, two backups.
	// Counted here because the loop above only proves the calls agree with each
	// other, and an empty set agrees with itself forever.
	if n := len(first); n != 9 {
		t.Errorf("clusterEvents() = %d events, want 9 (5 fenced + 1 condition + 1 promotion + 2 backups)\ngot %+v", n, first)
	}
}

// TestParseEventTime covers the timestamp parser's three answers, including the
// one the CR's own serialisation produces: an offset keeps its instant and loses
// its local spelling, because Event.At is marshalled as canonical UTC.
func TestParseEventTime(t *testing.T) {
	tests := []struct {
		in   string
		want time.Time
		ok   bool
	}{
		{"", time.Time{}, false},
		{"   ", time.Time{}, false},
		{"not-a-time", time.Time{}, false},
		{"2026-11-15 07:54:04", time.Time{}, false},
		{"2026-11-15T07:54:04Z", time.Date(2026, 11, 15, 7, 54, 4, 0, time.UTC), true},
		{"2026-11-15T07:54:04+01:00", time.Date(2026, 11, 15, 6, 54, 4, 0, time.UTC), true},
		{" 2026-11-15T07:54:04Z ", time.Date(2026, 11, 15, 7, 54, 4, 0, time.UTC), true},
	}
	for _, tc := range tests {
		got, ok := parseEventTime(tc.in)
		if ok != tc.ok {
			t.Errorf("parseEventTime(%q) ok = %v, want %v", tc.in, ok, tc.ok)
			continue
		}
		if ok && !got.Equal(tc.want) {
			t.Errorf("parseEventTime(%q) = %s, want %s", tc.in, got, tc.want)
		}
	}
}

// TestInventoryEventClassesAreDistinct is the R5.9 row's own claim, restated as a
// test: the five event kinds it names now have five producers, one per class.
//
// It is a test rather than a comment because the failure mode it guards is the one
// the row describes — a const declared and never emitted — and a const that no
// collector produces is invisible to the compiler. The k8s-events class is
// covered by its own collector's tests; this one asserts the other four all
// appear in one CR's set, which is the exact set the row asks for.
func TestInventoryEventClassesAreDistinct(t *testing.T) {
	seen := map[EventClass]int{}
	for _, e := range clusterEvents(clusterCRBody(t, inventoryRealCRBody)) {
		seen[e.Class]++
	}
	for _, class := range []EventClass{EventPhaseTransition, EventPromotion, EventBackup} {
		if seen[class] == 0 {
			t.Errorf("class %q is declared in sink.go and produced by no CR read", class)
		}
	}
	// EventFencing needs a CR that fences something, so it is checked against the
	// fenced fixture rather than the reference one.
	for _, e := range clusterEvents(clusterCRBody(t, inventoryFencedCRBody)) {
		seen[e.Class]++
	}
	if seen[EventFencing] == 0 {
		t.Errorf("class %q is declared in sink.go and produced by no CR read", EventFencing)
	}
	// And the fifth belongs to the other collector: this file must never emit one,
	// because sink.go:158-160 assigns EventK8sEvent to S11 and this collector's
	// Descriptor says S1.
	if n := seen[EventK8sEvent]; n != 0 {
		t.Errorf("inventory produced %d EventK8sEvent events, want 0 (sink.go:158-160 assigns that class to S11)", n)
	}
}

// TestInventoryCollectMatchesClusterEvents pins the two halves together: what
// Collect returns is exactly what clusterEvents derives from the body it fetched,
// so a Collect that drops, rewrites or re-sorts events cannot pass the golden
// tests by testing the pure function alone.
func TestInventoryCollectMatchesClusterEvents(t *testing.T) {
	s := &stubClusterFetch{status: http.StatusOK, body: inventoryRealCRBody}
	res, err := mustInventoryCollector(t, s).Collect(context.Background(), inventoryTarget())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	want := clusterEvents(clusterCRBody(t, inventoryRealCRBody))

	if !reflect.DeepEqual(res.Events, want) {
		t.Errorf("Collect().Events differs from clusterEvents() of the same body:\n got  %+v\nwant  %+v", res.Events, want)
	}
	if res.Samples != nil || res.Probes != nil {
		t.Errorf("Collect() = %+v, want no samples and no probes (the inventory's metric half is R1.5's DTO, not this Result)", res)
	}
	// The Result's other field, asserted because the framework's rule for a
	// non-SQL collector is a number, not a convention.
	if res.RoundTrips != 0 {
		t.Errorf("RoundTrips = %d, want 0", res.RoundTrips)
	}
	// And the string form, so a change to Event's rendering in the DTO is at least
	// visible here: the timeline the API serves is built from these fields.
	first := fmt.Sprintf("%s/%s@%s", res.Events[0].Class, res.Events[0].Reason, res.Events[0].At.Format(time.RFC3339))
	if want := "backup/BackupSucceeded@2026-12-01T02:00:00Z"; first != want {
		t.Errorf("newest event renders %q, want %q", first, want)
	}
}
