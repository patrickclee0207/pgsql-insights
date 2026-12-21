// collectTargets is the producer for the argument Scheduler.Run takes.
//
// Run(ctx, targets func() []Target) asks for the target set once per round, and
// before this file the answer existed only as a test literal: the only
// []collector.Target value ever constructed in the repository was
// internal/metrics/metrics_test.go:127's one-element literal. So the scheduler
// had a parameter with no caller, which is the same half of the Phase 2 wiring
// gap that the missing Registry is the other half of — constructing a scheduler
// without a target set produces a scheduler that runs nothing, and Run's own
// docblock makes that a hard error rather than a silent one ("A nil targets func
// is an error rather than a silent forever-sleep, because a caller that forgot to
// pass one would otherwise start a goroutine that does nothing and looks
// healthy").
//
// It lives here, in the composition root, rather than in either package it joins.
// internal/collector does not import internal/discovery and internal/discovery
// does not import internal/collector; putting this function in either one creates
// an edge that did not exist, and the metrictype extraction
// (internal/collector/metrictype) is the recent proof that a new cross-package
// edge is a permanent constraint rather than a temporary one — that file exists
// only because cnpgmetrics needed one field from internal/collector.
// cmd/pgsi already imports both packages, so the mapping costs no edge, and
// "which discovered objects does this process collect from" is a per-process
// decision: D9's role split's whole point is that a future `pgsi api` process
// answers that question differently from a `pgsi collect` one, which is an
// argument for the answer living in the binary that has a role, not in the
// library that has a type.
//
// The addresses come from internal/kube, which is what collector.go:306-308
// promises in Target's own docblock: "internal/kube builds these:
// kube.PostgresAddress(host) fills Address for an S2 target,
// kube.MetricsURL/StatusURL/PoolerMetricsURL fill it for S3/S4/S5, and kube.Ports
// says which ports exist at all." This is the caller that promise was written for.
package main

import (
	"strings"

	"github.com/syst-m/pgsql-insights/internal/collector"
	"github.com/syst-m/pgsql-insights/internal/discovery"
	"github.com/syst-m/pgsql-insights/internal/kube"
)

// collectTargets returns every addressable target in one inventory snapshot.
//
// Four of §3.2's eleven sources are produced, and the choice is by constructibility
// rather than by preference:
//
//   - S2 (SourceSQL) from each instance pod, primary and replica. The address
//     is kube.PostgresAddress over InstanceView.PodIP (R1.10). The role travels
//     with the target (R2.10). The -ro/-r Services are load-balanced and are
//     not a second address; a collector that must not run on a replica sets
//     Descriptor.Scope to ScopePrimary.
//
//   - S5 (SourcePoolerMetrics) from each pooler pod, via
//     kube.PoolerMetricsURL over PoolerPodView.IP, falling back to the
//     pooler-level PoolerView.MetricsURL when a Pooler reports an endpoint but
//     lists no pods (R1.4 discovers Poolers separately from Clusters, so the two
//     lists are not guaranteed to be populated together).
//
//   - S6 (SourcePoolerRuntime) from the same pooler pods, on the pooler table's
//     5432 row (kube.URLFor(kube.OwnerPooler, 5432, ip, false) → "10.42.1.21:5432",
//     the pgbouncer admin console pooler_clients.go reads SHOW CLIENTS through for
//     R6.4's attribution). One pod therefore yields two targets — the exporter
//     scrape and the psql round-trip — which is what A3's ruling that split §3.3's
//     single pooler row into two collectors requires of a target producer: two
//     schedulable units means two addresses.
//
//     It has no pooler-level fallback, and the reason is the DTO's rather than
//     this function's: PoolerView carries MetricsURL (the S5 address) and no
//     address field for the 5432 half, so a Pooler that reports an endpoint and
//     lists no pods yields an S5 target and no S6 one. Building "svc:5432" from
//     PoolerView.Service would be inventing an address shape the S5 fallback does
//     not have to invent, because there the URL is a discovered field.
//
//   - S11 (SourceK8sEvents) once per cluster, at the namespace's events URL that
//     the apiBase parameter builds. It is the one target here whose address is not
//     a pod address: §3.2's S11 row (docs/requirements/architecture.md:64) puts
//     the read on "the `events` API resource in the cluster's namespace", so the
//     URL is the API server's and one namespace's events are one set — a
//     two-cluster namespace yields two targets with two identical addresses and two
//     different R9.3 attributions, which is what R5.9's per-cluster timeline asks
//     for.
//
// S3 and S4 are deliberately not produced, and the reason is a missing DTO field
// rather than a missing collector: kube.MetricsURL's second parameter is
// spec.monitoring.tls.enabled — R1.10's one conditional, 9187 is HTTP and HTTPS
// only when the CR enables monitoring TLS — and dto.ClusterView does not carry
// that field. An S3 target built here would have to hardcode false and would
// therefore produce a wrong http:// address for every cluster with monitoring TLS
// on: a silent failure in the address column rather than a loud one. Both
// collectors this paragraph used to dismiss as not existing are now accounted
// for: the instance-metrics (S3) one still has no file, and the k8s-events one
// does — it is S11, not the S4 this paragraph called it until R5.9's collector
// landed, and its target is the eventsURL below rather than S4's StatusURL,
// which stays unbuilt because SourceInstanceStatus has no file either.
//
// S1 now yields one target per cluster (clusterCRURL below): R5.9's inventory
// collector reads the Cluster CR, and scheduler.go:855 pairs a collector with a
// target only when both name the same Source. S7 is optional per §3.2, S8 is
// native (collector.go:93-95), S9 is off by default; S10 is gated (R5.10).
func collectTargets(inv discovery.Inventory, apiBase string, logSource collector.LogSource) []collector.Target {
	var out []collector.Target

	// add appends t if it is collectable. Validation lives here, on the completed
	// target, and the order is not a style choice: Target.Valid's three clauses
	// are `t.Cluster != "" && t.Namespace != "" && ValidSource(t.Source)`
	// (collector.go:350-352) and ValidSource("") is false, so a target validated
	// before its Source is assigned is invalid no matter how good its identity is.
	// The pre-commit draft of 74485a4 built a namespace+cluster "base" and called
	// Valid() on it before the per-source fields were set; it returned zero targets
	// for a well-formed two-instance cluster, and only the test caught it. "The
	// first version" would name a state that exists in no commit — this file has one
	// committed version, and the buggy shape was never among its revisions.
	// The general rule is the one the type already states: Valid is a predicate on
	// a whole Target, so it runs on a whole Target.
	add := func(t collector.Target) {
		// Address is checked alongside Valid rather than inside it. Valid does not
		// check Address — the type's docblock says the address is "host:port for an
		// S2 target and a full URL for an HTTP source" but leaves it out of the
		// predicate — and an empty address is the failure shape that produces a
		// series with a blank host. kube's own builders return "" for a host they
		// cannot render (transport.go:168's `if !ok || host == "" { return "",
		// false }`, whose bool PostgresAddress discards), so this catches both an
		// empty PodIP and a port that does not exist for the owner.
		if t.Address == "" || !t.Valid() {
			return
		}
		out = append(out, t)
	}

	for _, c := range inv.Clusters {
		// S2: one target per instance pod.
		for _, inst := range c.InstanceList {
			// R1.5's fenced set: a pod CNPG is deliberately keeping out of the
			// topology. Collecting SQL from it costs a connection and produces a
			// series for an instance the Cluster says is not in play, so the
			// fence — which the UI must not render as healthy either — gates the
			// target too. Checked before the add so the reason is attributable to
			// the fence rather than to Valid().
			if inst.Fenced {
				continue
			}
			// R1.2's Serving flag is deliberately NOT a gate. A pod that is
			// Running with postgres in CrashLoopBackOff (freeidp-pg-1) still has
			// an address, and letting the scheduler attempt it and fail is what
			// puts a line in pgsi_collector_errors_total for the instance that is
			// actually broken; gating on Serving would make a dead instance stop
			// reporting rather than report as failing, which is R8.7's failure
			// shape restated one layer down.
			add(collector.Target{
				Namespace: c.Namespace,
				Cluster:   c.Name,
				Pod:       inst.Name,
				Role:      inst.Role,
				Address:   kube.PostgresAddress(inst.PodIP),
				Source:    collector.SourceSQL,
				PGMajor:   pgMajor(c.PGMajor),
			})

			// R5.10's S10 target, gated on the same value that gates the collector's
			// registration in newRegistry. The gate is not decoration:
			// scheduler.go:858 skips an entry whose Descriptor.Source differs from
			// the target's, so an S10 collector with no S10 target never runs, and an
			// S10 target with no registered collector is a target nothing is paired
			// with. Both halves read the same collector.LogSource, which is why the
			// flag is threaded into this signature instead of defaulted here.
			//
			// It inherits the Fenced gate above rather than re-testing it. A fenced
			// pod is one CNPG is deliberately keeping out of the topology, and R5.10
			// feeds the R5.1 card for the cluster — a log stream from an instance the
			// Cluster says is not in play would count errors the topology excludes.
			if logSource == collector.LogSourcePodsLog {
				add(collector.Target{
					Namespace: c.Namespace,
					Cluster:   c.Name,
					Pod:       inst.Name,
					Role:      inst.Role,
					Address:   podLogsURL(apiBase, c.Namespace, inst.Name),
					Source:    collector.SourcePodLogs,
					PGMajor:   pgMajor(c.PGMajor),
				})
			}
		}

		// S1: one target per cluster, at the Cluster CR itself. The address is a
		// URL on the API server rather than a pod address for the same reason the
		// S11 target below is the namespace's events URL — the read is one
		// namespaced path per cluster — and it is what makes the inventory
		// collector schedulable at all: scheduler.go:855's applicable() requires
		// e.Desc.Source == tgt.Source, so an S1 collector with no S1 target is a
		// collector buildSet never hands a round.
		add(collector.Target{
			Namespace: c.Namespace,
			Cluster:   c.Name,
			Address:   clusterCRURL(apiBase, c.Namespace, c.Name),
			Source:    collector.SourceClusterStatus,
			PGMajor:   pgMajor(c.PGMajor),
		})

		// S11: one target per cluster at the namespace's events URL. The address
		// comes from apiBase and not from any pod IP — §3.2's S11 row puts the read
		// on the namespaced `events` resource, so a three-instance cluster has one
		// set of events, not three, and the target is per cluster for the same
		// reason the S5 pooler-level endpoint is per pooler. PGMajor carries the
		// cluster's: the events read does not consult it (events.go's AppliesTo is
		// nil), but the field is known here and leaving it 0 would say "unknown"
		// about a cluster whose major the DTO just supplied.
		add(collector.Target{
			Namespace: c.Namespace,
			Cluster:   c.Name,
			Address:   eventsURL(apiBase, c.Namespace),
			Source:    collector.SourceK8sEvents,
			PGMajor:   pgMajor(c.PGMajor),
		})

		// S5: one target per pooler pod, plus the pooler-level endpoint when the
		// Pooler reports one and lists no pods.
		for _, p := range c.Poolers {
			ns, clusterName := p.Namespace, p.Cluster
			if ns == "" {
				ns = c.Namespace
			}
			if clusterName == "" {
				// R1.4's association rule puts spec.cluster.name on the Pooler;
				// a Pooler discovered without one still belongs to the cluster
				// its entry was attached to, and that is the attribution R9.3
				// needs on the pooler series.
				clusterName = c.Name
			}
			for _, pod := range p.Pods {
				// Role stays empty. R9.3's instance_role is primary|replica and a
				// pgbouncer pod is neither; pooler_test.go's target leaves it empty
				// for the same reason, and inventing "pooler" here would put a
				// value in a field whose vocabulary R9.3 fixes.
				//
				// PGMajor stays 0. A pooler's Postgres major is not the pgbouncer
				// pod's property, and 0 means unknown — which admits only
				// AllMajors collectors, and pooler.go's AppliesTo is nil, so 0 is
				// the value that keeps the version question unanswered rather than
				// answered wrongly.
				add(collector.Target{
					Namespace: ns,
					Cluster:   clusterName,
					Pod:       pod.Name,
					Address:   kube.PoolerMetricsURL(pod.IP),
					Source:    collector.SourcePoolerMetrics,
				})
				// S6: the same pod's pgbouncer console on 5432, for the
				// pooler-clients collector. The address comes from URLFor rather
				// than from a named helper because kube has one (PoolerMetricsURL,
				// two lines above) for the 9127 row and none for this one — and
				// URLFor is the layer all four named helpers in that file
				// (:195-217) delegate to, so calling it here uses the port table
				// rather than routing around it. The bool is dropped for the reason
				// PostgresAddress drops it at :196: a false return is an empty
				// string, and add() rejects an empty address. monitoringTLS is false because the 5432
				// row has no TLSFrom field — the protocol is fixed (transport.go:180,
				// "host:port" with no scheme), so there is nothing for the CR's
				// monitoring flag to flip.
				addr, _ := kube.URLFor(kube.OwnerPooler, 5432, pod.IP, false)
				add(collector.Target{
					Namespace: ns,
					Cluster:   clusterName,
					Pod:       pod.Name,
					Address:   addr,
					Source:    collector.SourcePoolerRuntime,
				})
			}
			// The pooler-level endpoint, gated on there being no pods. Without the
			// gate a Pooler with both a MetricsURL and a pod list would emit the
			// service URL and every pod URL, and the scheduler would scrape the
			// same exporter N+1 times per round.
			if len(p.Pods) == 0 && p.MetricsURL != "" {
				add(collector.Target{
					Namespace: ns,
					Cluster:   clusterName,
					Address:   p.MetricsURL,
					Source:    collector.SourcePoolerMetrics,
				})
			}
		}
	}

	// The Failed and Loading namespace lists are not consulted. They are R8.4's
	// reporting fields — a namespace whose informer has not synced yet has no
	// clusters in Clusters, so it contributes no targets and the absence is
	// already expressed by the empty cluster list. Reading them here would be a
	// second answer to "is this namespace ready", which is R8.7's single-signal
	// argument applied one layer down.
	return out
}

// pgMajor dereferences dto.ClusterView.PGMajor, which is a *int precisely because
// R1.5's field is optional: an unknown version must stay 0, and collector.go's
// rule for 0 is "an unknown major admits only collectors whose AppliesTo is
// AllMajors — a SQL collector cannot know whether its view exists". Coercing an
// unknown to a plausible 16 would let a SQL collector run against an instance
// whose view set the matrix has not been consulted for.
func pgMajor(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// eventsURL builds the S11 address for one namespace: the API server's namespaced
// events collection, `<apiBase>/api/v1/namespaces/<ns>/events`.
//
// It is a local helper rather than a kube one because kube has no function that
// produces it. The four named URL builders in internal/kube (transport.go:195-217)
// all take a pod host and a port from the port table, and the events resource has
// neither — it is a path on the API server, which is a fact about the kubeconfig,
// not about a discovered object. The apiBase parameter is where that fact enters
// this file: cmd/pgsi passes kube.Client.RestConfig().Host (client.go:209), the
// same server the informer list came from.
//
// An empty apiBase or namespace returns an empty string so add() rejects the
// target rather than emitting a relative URL. The TrimRight is for the kubeconfig
// shape that carries a trailing slash (`server: https://host:6443/` renders with
// one), which would otherwise produce a `//api/v1` path.
func eventsURL(apiBase, namespace string) string {
	if apiBase == "" || namespace == "" {
		return ""
	}
	return strings.TrimRight(apiBase, "/") + "/api/v1/namespaces/" + namespace + "/events"
}

// clusterCRURL builds the S1 address for one cluster: the Cluster CR's own URL,
// `<apiBase>/apis/postgresql.cnpg.io/v1/namespaces/<ns>/clusters/<name>` — the
// resource `internal/discovery/discovery.go:50`'s ClusterGVR names, spelled out
// here because kube's five URL builders (transport.go:195-217) all render a
// host:port URL from the port table and a custom resource has no port.
//
// The empty rule is eventsURL's, restated because it is the reason every
// apiBase-less test call in targets_test.go keeps returning exactly the S2/S5 set
// it asserts: an empty apiBase, namespace or name returns "" and add() rejects the
// target. The TrimRight is for the kubeconfig shape that carries a trailing slash.
func clusterCRURL(apiBase, namespace, name string) string {
	if apiBase == "" || namespace == "" || name == "" {
		return ""
	}
	return strings.TrimRight(apiBase, "/") + "/apis/postgresql.cnpg.io/v1/namespaces/" + namespace + "/clusters/" + name
}

// podLogsURL builds the S10 address for one pod: the API server's pod log
// subresource, `<apiBase>/api/v1/namespaces/<ns>/pods/<pod>/log` (R5.10).
//
// Local for the same reason eventsURL is: kube's five URL builders all render a
// host:port URL from the port table (transport.go:195-217), and a pod's logs are
// a subresource path on the API server, not a port. The distinction matters
// because the collector does not use this string to make its request —
// kube.PodLogs (client.go:320) builds the request from the clientset's
// namespace+pod arguments — so Address here is the target's identity, which is
// what add() requires and what R9.1's per-target bookkeeping keys on, not the
// URL the fetch reads.
//
// Empty apiBase or pod returns "" so add() rejects the target, and the TrimRight
// handles the trailing-slash kubeconfig shape eventsURL documents.
func podLogsURL(apiBase, namespace, pod string) string {
	if apiBase == "" || namespace == "" || pod == "" {
		return ""
	}
	return strings.TrimRight(apiBase, "/") + "/api/v1/namespaces/" + namespace +
		"/pods/" + pod + "/log"
}
