// inventory.go is the S1 collector §3.3's schedule row names `inventory`
// (docs/requirements/architecture.md:82 — "watch + 30 s resync | S1 | Keeps the
// cluster/pod/role map hot; drives every other collector"), and the first of the
// three non-SQL collectors `internal/collector/pooler.go:4-8` promised would
// inherit its shape: "The three remaining non-SQL collectors this file precedes —
// inventory (S1), instance-metrics (S3) and k8s-events (S11) — have no opener and
// no SQLConfig, so the shape this file establishes for 'a collector whose source
// is not a Postgres connection' is the shape they inherit." events.go is the
// second of those three; instance-metrics (S3) is the one that still has no file.
//
// The reason it lands now is R5.9's remaining half, and events.go names that too,
// at `internal/collector/events.go:269-272`: "The other four classes are S1 and
// S4 reads — phase transitions and fencing from the Cluster CR, promotions from
// instancesReportedState, backups from the backup status — which is the inventory
// collector's data, and the inventory collector has no file yet
// (pooler.go:4-8)." This file is that collector, and the four classes are its
// whole output. Result.Samples and Result.Probes stay empty: the inventory's
// metric and probe halves are R1.5's DTO and R9.5's gauge set, both already
// served through other paths, and the timeline half is the half that was
// unproduced.
//
// One GET per round. `internal/collector/events.go:23-26` states the rule for a
// §3.3 row whose interval column reads "watch": "R2.1's Collector interface has a
// Collect per Descriptor.Interval and no watch primitive, so the watch is
// delivered the way every other non-SQL source's read is: one fetch per round
// against the resource's URL, projected into that round's Result." The URL is the
// Cluster CR — <apiBase>/apis/postgresql.cnpg.io/v1/namespaces/<ns>/clusters/<name>,
// the resource `internal/discovery/discovery.go:50`'s ClusterGVR names — and
// docs/research/cloudnativepg.md:162-163 calls that object "the richest single
// source of cluster state available to a Kubernetes-native insights app — no
// metrics needed". The §1.3 field table at
// docs/research/cloudnativepg.md:165-213 is the authority for every json tag in
// clusterCR below.
//
// The four classes map onto the CR exactly the way
// `internal/collector/sink.go:151-157` fixes the class→source mapping — in one
// place, "because a second copy adds only disagreement":
//
//	EventPhaseTransition  status.conditions[]  (§1.5 — the CR's only timestamped phase record)
//	EventFencing          metadata.annotations["cnpg.io/fencedInstances"]  (docs/research/cloudnativepg.md:421)
//	EventPromotion        status.currentPrimary + status.currentPrimaryTimestamp
//	EventBackup           status.lastSuccessfulBackup / status.lastFailedBackup
//
// Three of the four read their At from the field the class names, which is what
// `internal/collector/sink.go:213-219` requires ("At is when the thing happened,
// not when it was observed … a collector that cannot read a real time omits the
// event instead of stamping it"). Fencing is the exception; its timestamp is
// argued on the method that reads it, clusterCR.metadataWriteTime.
//
// Two things the row asks for are deliberately absent, stated here rather than
// left to a reader who assumes they are present:
//
//   - a phase-transition event for status.phase itself. §1.4's 22 values and
//     status.phaseReason are the CR's phase, and v1.30.2 gives them no transition
//     timestamp — the §1.3 table has no phaseTransitionTimes field, and a phase
//     string is not a time, so the not-known rule omits it. status.conditions[] is
//     the CR's own timestamped record of the same transitions, which is why the
//     class is implemented over conditions. The
//     `internal/api/openapi_annotations.go:3528-3532` sample — reason
//     "ClusterHealthy", detail `Cluster pgs-db moved to phase "Cluster in healthy
//     state" from "Cluster is starting up" (phaseReason: InstancesAreUp)` —
//     describes the from→to shape the phase field would produce once it has a
//     time, and it needs a remembered previous value, which the replace semantics
//     at `internal/collector/sink.go:244-252` decline to give a collector until
//     the store grows the append-with-cap design that paragraph defers.
//   - the S4 half of EventBackup. `internal/collector/sink.go:173-175` defines the
//     class as "the Cluster CR's backup status and S4's lastFailedWAL, which
//     together are what the row means by 'backup outcomes'". The CR half is here;
//     lastFailedWAL is the /pg/status payload, which is the instance-metrics
//     collector's data and has no file (`cmd/pgsi/main.go:1371-1373`).
package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

// CollectorInventory is §3.3's name for this collector
// (docs/requirements/architecture.md:82). It is a single word because the row
// spells it that way, and it is the string R2.3's --interval.inventory and
// --disable-collector= flags address; registry.go:97's one-name-one-collector
// rule is why the name is taken from the schedule table rather than derived from
// the type name.
const CollectorInventory = "inventory"

// InventoryInterval is §3.3's interval for the inventory row: "watch + 30 s
// resync".
//
// The column carries a duration here, which is more than the k8s-events row gives
// its collector: that column reads only "watch", and events.go:49-58 has to
// explain why it falls back to DefaultInterval. Here the row states 30 s, so 30 s
// is the constant and R2.3's --interval.inventory overrides a declared default
// instead of an invented one. The "watch" half of the column is delivered the way
// events.go:23-26 delivers it for every watch-shaped row — one fetch per round.
const InventoryInterval = 30 * time.Second

// ClusterStatusFetch performs one HTTP GET against a Cluster CR and reports the
// status line and the body.
//
// It is `internal/collector/pooler.go:74`'s MetricsFetch and
// `internal/collector/events.go:112`'s EventsFetch restated a third time, for the
// reason they were restated twice: the package's convention is one named type per
// collector's read, and the three describe three different endpoints. The
// signature is identical to both, and the production implementation is the same
// method value, kube.Client.GetDirect (`internal/kube/client.go:336`), so wiring
// this in cmd/pgsi is `kc.GetDirect` with no adapter — the third use of that
// method value in newRegistry, and the one that finally gives
// `internal/collector/collector.go:95-98`'s S1 a collector to be declared on.
type ClusterStatusFetch func(ctx context.Context, url string) (status int, body []byte, err error)

// clusterCR is the slice of a Cluster CR this collector reads.
//
// A local struct rather than a Kubernetes API type because the CNPG API types are
// not in go.mod — the same reason events.go decodes corev1.EventList (a type
// k8s.io/api does provide) while internal/discovery builds its Cluster objects as
// unstructured.Unstructured: neither package imports the CNPG schema, so the
// consumer names the fields it reads. The field set is
// docs/research/cloudnativepg.md:165-213, and the deliberate omissions are
// fields this collector has no class for: instances, readyInstances,
// instancesStatus, managedRolesStatus, topology, the five PVC lists, the
// deprecated firstRecoverabilityPoint family and the rest.
type clusterCR struct {
	APIVersion string          `json:"apiVersion"`
	Metadata   clusterMetadata `json:"metadata"`
	Status     clusterStatus   `json:"status"`
}

// clusterMetadata is the metadata subset: the name every Event's cluster
// attribution comes from, the annotation the fencing class reads, and the
// managedFields list that timestamps it.
type clusterMetadata struct {
	Name        string            `json:"name"`
	Annotations map[string]string `json:"annotations"`
	// ManagedFields is the fencing class's timestamp source, argued on
	// clusterCR.metadataWriteTime. Only apiVersion, subresource and time are
	// decoded; the entries' `fieldsType` and `fieldsV1` are dropped because
	// field-management extraction is a different question from "when did this
	// object's metadata last change", and the kube API server's own answer to the
	// second question is the `time` field.
	ManagedFields []clusterManagedField `json:"managedFields"`
}

// clusterManagedField is one metadata.managedFields entry.
type clusterManagedField struct {
	APIVersion  string `json:"apiVersion"`
	Operation   string `json:"operation"`
	Subresource string `json:"subresource"`
	Time        string `json:"time"`
}

// clusterStatus is the status subset, field-for-field from
// docs/research/cloudnativepg.md:165-213. The four string timestamps are strings
// here because the CR serialises metav1.Time as an RFC 3339 string and the
// research doc types them as `string`; parseEventTime is what turns them into the
// time.Time Event.At is.
type clusterStatus struct {
	// Phase and PhaseReason are §1.4's phase and its reason. Decoded, not
	// emitted — see the header's first "absent" bullet for why a phase with no
	// timestamp produces no event — and decoded because a collector that decodes
	// the field it documents is a collector whose next edit can see what it is
	// missing.
	Phase       string `json:"phase"`
	PhaseReason string `json:"phaseReason"`

	// CurrentPrimary and CurrentPrimaryTimestamp are the promotion class: the pod
	// that is the primary now, and when it became the primary.
	// `internal/collector/sink.go:170-172` attributes both to "S4's
	// instancesReportedState.currentPrimaryTimestamp"; §1.3 puts
	// currentPrimaryTimestamp at status.currentPrimaryTimestamp, a sibling of
	// status.instancesReportedState (whose InstanceReportedState values carry
	// only isPrimary, timeLineID and ip —
	// docs/research/cloudnativepg.md:219), and this file reads the field where it
	// is.
	CurrentPrimary          string `json:"currentPrimary"`
	CurrentPrimaryTimestamp string `json:"currentPrimaryTimestamp"`

	// LastSuccessfulBackup and LastFailedBackup are the backup class. Both are
	// marked Deprecated in the §1.3 table (:193, :195) — the current shape is the
	// Backup resource, which discovery does not watch and which is a different
	// source under R2.1's one-collector-one-source rule — and they are still what
	// sink.go:173-175 means by "the Cluster CR's backup status".
	LastSuccessfulBackup string `json:"lastSuccessfulBackup"`
	LastFailedBackup     string `json:"lastFailedBackup"`

	// InstanceNames is what the fencing annotation's "*" expands to.
	InstanceNames []string `json:"instanceNames"`

	// Conditions is the phase-transition class (§1.5's condition types, each with
	// the lastTransitionTime that makes it an event).
	Conditions []clusterCondition `json:"conditions"`
}

// clusterCondition is one status.conditions[] entry (metav1.Condition).
type clusterCondition struct {
	Type               string `json:"type"`
	Status             string `json:"status"`
	Reason             string `json:"reason"`
	Message            string `json:"message"`
	LastTransitionTime string `json:"lastTransitionTime"`
}

// The four Reason values the S1 classes carry.
//
// Event.Reason's docblock (`internal/collector/sink.go:221-222`) fixes the field
// as "the machine-readable name, stable enough to filter on", and the phase-transition
// class needs no const because its name comes from the CR itself —
// status.conditions[].reason is the source's own token, which is the direct
// analogue of the docblock's "a Kubernetes event's `.reason`" example. The other
// three classes have no reason field in the CR, so the value is written here, and
// three of the four values are the ones
// `internal/api/openapi_annotations.go:3510-3530` documents for the API surface
// (BackupSucceeded, Unfence, RoleChanged) plus its symmetric failure partner.
//
// One departure, in EventFencing's favour: the openapi sample's `Unfence`
// describes a fencing *removal*, which needs a remembered previous annotation set
// (see the header's second "absent" bullet), while this file derives the current
// set. `internal/collector/sink.go:204-206` names the vocabulary for the current
// set as `"fenced"/"unfenced"`, so reasonFenced is lowercase where the other
// three are CamelCase — the source's own casing in each case, which is what the
// field is for.
const (
	reasonRoleChanged     = "RoleChanged"
	reasonBackupSucceeded = "BackupSucceeded"
	reasonBackupFailed    = "BackupFailed"
	reasonFenced          = "fenced"
)

// annotationFencedInstances is the CNPG annotation the fencing class reads
// (`internal/collector/sink.go:167-169`, and
// docs/research/cloudnativepg.md:421's `FencedInstanceAnnotation` row).
//
// It is a second const for one annotation: `internal/discovery/build.go:38`
// declares annotationFenced with the same value. The two cannot share one —
// internal/collector does not import internal/discovery and cmd/pgsi/targets.go:16-21
// records that as a deliberate edge rather than an oversight — so each package
// names the string it parses and the docblock says which other copy exists.
const annotationFencedInstances = "cnpg.io/fencedInstances"

// InventoryCollector is R5.9's S1 collector: one Cluster CR in, four event
// classes out.
//
// The two framework rules that only have meaning for a non-SQL collector both
// show up in the Descriptor NewInventoryCollector builds, for the reasons
// pooler.go:118-123 states them: Result.RoundTrips is 0 ("A non-SQL collector
// reports 0"), and Descriptor.ViewGroups is empty ("A non-SQL collector leaves it
// empty, which is how the framework tells 'no transactions' from 'one empty
// one'").
type InventoryCollector struct {
	fetch ClusterStatusFetch
	desc  Descriptor
}

// NewInventoryCollector builds the S1 collector on a fetch func.
//
// There is no config argument, which is the one place this collector departs from
// the pooler.go:129 and events.go:142 shape (a fetch plus a config struct) and it
// is a departure rather than an oversight. Those two structs carry a clock, a
// window and a cap because their sources return sets that need bounding: the
// metrics exposition, and the namespaced events list with its 1 h API-side prune
// (events.go:60-88). A Cluster CR's derivable event set is bounded by the CR's
// own field count — at most §1.5's five condition types, one primary, two backup
// timestamps and the fenced list — so a window here would hide the history R5.9
// asks for and a cap would bound a set that is already bounded. Adding a config
// struct with no fields would only give every caller an
// `collector.InventoryConfig{}` to write.
//
// A nil fetch is an error for pooler.go:132-137's reason, verbatim applicable:
// there is nothing to default it to, and a collector with no way to issue its one
// read is a collector whose every round fails at run time.
func NewInventoryCollector(fetch ClusterStatusFetch) (*InventoryCollector, error) {
	if fetch == nil {
		return nil, fmt.Errorf("collector %s: ClusterStatusFetch is required (an inventory collector with no fetch cannot produce an event)", CollectorInventory)
	}
	return &InventoryCollector{
		fetch: fetch,
		desc: Descriptor{
			Name:     CollectorInventory,
			Interval: InventoryInterval,
			Source:   SourceClusterStatus,
			// CostCheap: collector.go:239-240 enumerates the class's members as "an
			// informer read (S1), an HTTP GET on a metrics or status endpoint (S3,
			// S4, S5), or a watch", and this is the first entry's member — the S1
			// read, done over an HTTP GET rather than through the informer cache
			// because R2.1's Collector interface has no watch primitive
			// (events.go:23-26).
			Cost: CostCheap,
			// AppliesTo nil = AllMajors. A Cluster CR's status does not vary by
			// PostgreSQL major; the Target.PGMajor an S1 target carries is the
			// cluster's, which the read does not consult.
			AppliesTo: nil,
			// Timeout unset: R2.1's 10 s default, per Descriptor's rule that a
			// collector whose work is known to be cheap does not set a shorter one.
			Timeout: 0,
			// Empty by design: no view group, because there is no transaction.
			ViewGroups: nil,
		},
	}, nil
}

// Descriptor returns the collector's R2.1 declaration.
func (c *InventoryCollector) Descriptor() Descriptor { return c.desc }

// Collect fetches the cluster's CR and returns its four event classes.
//
// The three failure paths are events.go:206-228's, restated because they are the
// rules and not that file's: a fetch error and a non-200 are errors rather than
// empty rounds (an API server that answers 401 or 500 has not reported anything,
// and publishing what came back anyway is the R8.7 shape in collector form), and
// an undecodable body is an error naming the URL it failed on rather than a
// partial parse.
func (c *InventoryCollector) Collect(ctx context.Context, tgt Target) (Result, error) {
	status, body, err := c.fetch(ctx, tgt.Address)
	if err != nil {
		return Result{}, fmt.Errorf("collector %s: fetch %s: %w", CollectorInventory, tgt.Address, err)
	}
	if status != http.StatusOK {
		return Result{}, fmt.Errorf("collector %s: fetch %s: status %d, want %d",
			CollectorInventory, tgt.Address, status, http.StatusOK)
	}

	var cr clusterCR
	if err := json.Unmarshal(body, &cr); err != nil {
		return Result{}, fmt.Errorf("collector %s: decode %s: %w", CollectorInventory, tgt.Address, err)
	}

	return Result{
		Events:     clusterEvents(cr),
		RoundTrips: 0,
	}, nil
}

// clusterEvents derives the four S1 event classes from one Cluster CR.
//
// It is a free function rather than a method because it needs nothing from the
// collector — no clock, no window, no config — which is what makes it the whole
// testable surface of this file: Collect is fetch plus decode plus a call, and
// every rule about which field becomes which event is here.
//
// The set it returns is the CR's current derivable set, sorted newest-first. That
// is the pattern `internal/collector/sink.go:244-252` sets for a collector whose
// bucket the store replaces: the collector "owns its window and reports the whole
// of it each round", because a store that replaces cannot accumulate and the
// append-with-cap alternative is explicitly deferred. So an event here is not
// emitted once and forgotten; it is reported every round for as long as the field
// that produced it still carries its value, which is what lets a fencing change,
// a promotion and a backup all stay on the timeline after the round that first
// saw them.
func clusterEvents(cr clusterCR) []Event {
	// make with a capacity rather than a nil slice, the way events.go:242 and
	// logs.go:492 do it: the condition set is the floor and the promotion plus the
	// two backup slots add three more. Fencing events push past that cap whenever
	// the annotation is non-empty, which is what append is for; the exact set size
	// is not knowable here without calling fencedPods first, and the function
	// below returns nil for an empty result rather than the empty slice make
	// builds.
	out := make([]Event, 0, len(cr.Status.Conditions)+3)

	// EventPhaseTransition — one event per status.conditions[] entry.
	//
	// The class's source is S1 and its field is the condition set, for the reason
	// the header gives: status.phase has no timestamp in v1.30.2 and the
	// not-known rule at sink.go:213-219 omits an event whose time cannot be read,
	// while every condition entry carries a lastTransitionTime. Reason is the
	// condition's own machine name, falling back to its type when the operator
	// wrote a reason-less condition; an entry with neither is dropped for the
	// content half of the same rule events.go:256-260 applies to a contentless
	// Kubernetes event.
	for _, cond := range cr.Status.Conditions {
		at, ok := parseEventTime(cond.LastTransitionTime)
		if !ok {
			continue
		}
		reason := cond.Reason
		if reason == "" {
			reason = cond.Type
		}
		if reason == "" {
			continue
		}
		out = append(out, Event{
			Class:  EventPhaseTransition,
			At:     at,
			Reason: reason,
			// Empty Subject = the cluster itself, which sink.go:223-227 names as
			// "the right answer for a cluster-level phase transition and the wrong
			// one for a per-instance event".
			Subject: "",
			Detail: fmt.Sprintf("Cluster %s condition %s is %s: %s",
				cr.Metadata.Name, cond.Type, cond.Status, cond.Message),
		})
	}

	// EventPromotion — the primary and the moment it became the primary.
	//
	// Both halves are required: an Event with a Subject but no At is the shape
	// sink.go:213-219 forbids, and a currentPrimaryTimestamp with no
	// currentPrimary names a time and not an instance, which is the half-answer
	// the Subject field exists to prevent.
	if cr.Status.CurrentPrimary != "" {
		if at, ok := parseEventTime(cr.Status.CurrentPrimaryTimestamp); ok {
			out = append(out, Event{
				Class:   EventPromotion,
				At:      at,
				Reason:  reasonRoleChanged,
				Subject: cr.Status.CurrentPrimary,
				Detail: fmt.Sprintf("%s is now the primary of cluster %s; status.currentPrimaryTimestamp set to %s",
					cr.Status.CurrentPrimary, cr.Metadata.Name, cr.Status.CurrentPrimaryTimestamp),
			})
		}
	}

	// EventBackup — the CR's two backup timestamps, one event each.
	//
	// A table rather than two blocks because the two rows differ only in the field
	// and the reason, and a second copy of the same five-line body is how the two
	// halves start to disagree.
	for _, b := range []struct {
		reason string
		label  string
		value  string
	}{
		{reasonBackupSucceeded, "last successful backup", cr.Status.LastSuccessfulBackup},
		{reasonBackupFailed, "last failed backup", cr.Status.LastFailedBackup},
	} {
		at, ok := parseEventTime(b.value)
		if !ok {
			continue
		}
		out = append(out, Event{
			Class:   EventBackup,
			At:      at,
			Reason:  b.reason,
			Subject: "",
			Detail:  fmt.Sprintf("Cluster %s %s: %s", cr.Metadata.Name, b.label, b.value),
		})
	}

	// EventFencing — one event per fenced instance.
	//
	// The set comes from the annotation (fencedPods) and the time from the
	// object's own metadata record (metadataWriteTime); both are argued on the
	// functions that compute them. No fenced instances is not an error and is not
	// an empty result on its own — it is the normal state of a healthy cluster,
	// and the other three classes still contribute.
	if at, ok := cr.metadataWriteTime(); ok {
		raw := cr.Metadata.Annotations[annotationFencedInstances]
		for _, pod := range fencedPods(raw, cr.Status.InstanceNames) {
			out = append(out, Event{
				Class:   EventFencing,
				At:      at,
				Reason:  reasonFenced,
				Subject: pod,
				Detail: fmt.Sprintf("Cluster %s fences %s (%s = %s)",
					cr.Metadata.Name, pod, annotationFencedInstances, raw),
			})
		}
	}

	// Newest first. Same argument as events.go:287-294: the store's pager sorts on
	// the timestamp, and a set built in field order — conditions, then primary,
	// then backups, then fenced pods — is not a timeline.
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	if len(out) == 0 {
		return nil
	}
	return out
}

// metadataWriteTime is the fencing class's timestamp, and the one place this file
// has to choose a time the CR does not offer it.
//
// The annotation is the fencing state and it carries no timestamp —
// docs/research/cloudnativepg.md:421 says so in the annotation table's own
// parentheses ("fencing state is an annotation, not a status field"), and the
// status table at :165-213 has no fenced-since field to read instead. So there
// are three options and two of them are rejected by rules that already exist:
// omit the events, which is sink.go:217-218's rule for a collector that "cannot
// read a real time" but which leaves EventFencing as dead as the const
// declaration R5.9's row says it is; and stamp them with the round's clock, which
// sink.go:213-215 forbids in the sentence that rule opens with ("At is when the
// thing happened, not when it was observed").
//
// The third is the object's own record: metadata.managedFields, excluding the
// entries whose subresource is "status". The API server keeps one entry per
// (manager, operation, subresource) and stamps it with that writer's last write;
// the fencedInstances annotation lives in the object's metadata, so it belongs to
// the entries with an empty subresource, and including the status-subresource
// ones would move the timestamp on every reconcile that writes status — which is
// every reconcile — making a week-old fence look like it happened this round.
//
// It is a proxy, and the cost is stated rather than hidden: any metadata write
// moves it, so a label change on the Cluster restamps its fencing events. The
// design that removes the cost is the store's append-with-cap half of
// sink.go:244-252, which gives an event an identity and a retention window and is
// not built.
func (cr clusterCR) metadataWriteTime() (time.Time, bool) {
	var best time.Time
	for _, mf := range cr.Metadata.ManagedFields {
		if mf.Subresource == "status" {
			continue
		}
		t, ok := parseEventTime(mf.Time)
		if !ok {
			continue
		}
		if t.After(best) {
			best = t
		}
	}
	if best.IsZero() {
		return time.Time{}, false
	}
	return best, true
}

// fencedPods turns the cnpg.io/fencedInstances annotation into the pod names it
// names, deduplicated and sorted.
//
// Three spellings parse, the same three
// `internal/discovery/build.go:456-478`'s fencedFromCluster handles: the current
// JSON array (["pgs-db-2","pgs-db-3"], docs/research/cloudnativepg.md:421), the
// legacy bare comma-separated list, and the wildcard "*". The bracket-and-quote
// trim is what makes the first two one code path rather than a format sniff.
//
// "*" expands to status.instanceNames where discovery's parser keeps it as a
// literal key — a set keyed by name can ask "is pgs-db-2 fenced?" through the
// wildcard, an Event list cannot, because Event.Subject names one instance. With
// no instanceNames to expand into, the wildcard names nothing this file can put in
// a Subject, so it produces no events.
//
// Sorted, because the result is part of a set the scheduler publishes every round
// and cmd/pgsi/targets_test.go's determinism rule applies to anything a round
// returns: a map's iteration order would reshuffle the timeline's head.
func fencedPods(annotation string, instanceNames []string) []string {
	raw := strings.TrimSpace(annotation)
	if raw == "" {
		return nil
	}
	if raw == "*" {
		out := append([]string(nil), instanceNames...)
		sort.Strings(out)
		return out
	}

	raw = strings.TrimPrefix(raw, "[")
	raw = strings.TrimSuffix(raw, "]")
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		// Two trims, not one: strip the JSON quotes, then whatever whitespace the
		// serialiser left inside them (`["a", " "]` carries a quoted space, which is
		// not a pod name and would otherwise become an Event.Subject of two spaces).
		part = strings.TrimSpace(strings.Trim(strings.TrimSpace(part), `"`))
		if part == "" || seen[part] {
			continue
		}
		seen[part] = true
	}
	out := make([]string, 0, len(seen))
	for pod := range seen {
		out = append(out, pod)
	}
	sort.Strings(out)
	return out
}

// parseEventTime parses an RFC 3339 timestamp field out of the CR, returning
// ok=false for the empty string and for anything unparseable — the two
// conditions sink.go:217-218 makes a collector omit an event for.
//
// It is the string-shaped counterpart of events.go:312-323's eventTime, which
// picks between corev1.Event's three timestamp fields; a CR status field is one
// string, so there is nothing to pick and the only question is whether it parses.
// The UTC conversion matches what dto.EventView marshals (a time.Time rendered as
// canonical UTC), so a value written with an offset keeps its instant instead of
// its local spelling.
func parseEventTime(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}
