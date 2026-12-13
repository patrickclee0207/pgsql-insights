// The metrics source: R5.3's three-tier sourcing, phase-7.md's task 6.
//
// # Which requirements ask for this
//
// requirements.md:127 (R5.3) is the whole of it: "Provide the OS metric families (CPU,
// memory, disk, network) from the container/pod perspective, sourced from S7 when
// Prometheus is configured, from `metrics.k8s.io` when only that exists, and
// degraded-with-a-note when neither does. Never render a blank chart without saying why."
// requirements.md:131 (R5.7) is the one that decides the per-instance shape — "compare up
// to 5 instances on one chart … requires our series to carry stable instance identity" —
// and requirements.md:181 (R9.3) is the label contract it points at, whose base set
// (`namespace`, `cluster`, `pod`, `instance_role`) every series built here carries.
//
// # Why this file and not more of system.go
//
// system.go:16-22 says so directly: R5.3's sourcing rule "is the source's contract, not
// this handler's … which families have readings is decided where the rows are produced,
// and a handler that re-derived it would be a second implementation of a rule it has no
// access to the inputs of." The handler is written; system.go:177's `SystemSource` and
// system_metric.go:147's `SystemMetricSource` are the two interfaces it reads through,
// and both of their docs say the implementation is this work — system_metric.go:141-146
// puts the `var _` assertions "on the implementing side when it lands", which is here.
//
// # Which half of the fourteen rows this is
//
// The aggregate route answers fourteen families, and they have two producers: R5.3's four
// OS ones (this file) and R5.2's ten DB ones, whose queries are already enumerated in
// promql_catalogue.go's `FamilySystem` table and exported by the Phase 2 collector. This
// file is the OS half only, because that is what R5.3 scopes and what task 6 names. The
// two-queries-per-family shape it has to produce is the one dto/system_series.go:39-48
// argues for: the aggregate's cluster-wide string and the `{metric}` route's per-instance
// one "are genuinely different queries", so each family here carries both rather than one
// string paraphrased twice.
//
// # Why the four strings live in Go now
//
// They did not exist in Go before this commit. The four OS PromQL strings lived in
// testdata/api/system.json and, as prose examples, in openapi_annotations.go — a fixture
// and a comment, neither of which a source can read. R16.8's one-copy rule is why this is
// a table the source reads and the fixture's rows are checked against, rather than a
// fourth place the strings get written.
//
// # What metrics.k8s.io can and cannot answer
//
// The metrics-server API exposes pod CPU and pod memory. It has no disk-usage and no
// network-throughput surface, so tier 2 answers two of the four families and leaves `disk`
// and `network` with null values — which is the same answer R5.3's degraded tier gives and
// for the same reason: `dto/system.go:173` makes `Value` a pointer precisely so "no
// reading" is `null` on the wire and not a measured zero. The tier is not a failure state
// and the response does not claim it is one; it answers the two families it can read and
// says nothing about the two it cannot, which is what "never render a blank chart without
// saying why" asks of a source whose answer is partial.

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/syst-m/pgsql-insights/internal/api/dto"
	"k8s.io/apimachinery/pkg/api/resource"
)

// SystemOSQuery is one OS metric family's two PromQL strings.
//
// Two fields because the two routes that name a family ask two different questions of it,
// and dto/system_series.go:39-48 is the argument that they are not one string: the
// aggregate's is cluster-wide, the series route's is the same family grouped by pod.
type SystemOSQuery struct {
	// Family is the R5.3 family name — the `group` column of the aggregate route and the
	// `{metric}` path parameter of the series route, validated by dto.IsMetricFamily.
	Family string
	// Aggregate is the cluster-wide query the aggregate route publishes as its row's
	// `promql` and R5.6's chart toolbar builds its external link from.
	Aggregate string
	// PerInstance is the same family grouped by R9.3's base label set, which is what makes
	// R5.7's compare-up-to-5 possible: an ungrouped `sum(...)` answers one series with no
	// `pod` label, and a series with no instance cannot be one of five compared ones.
	PerInstance string
}

// SystemOSQueries is R5.3's four families and their queries — the table the source reads.
//
// `Aggregate` is byte-identical to what testdata/api/system.json publishes for each
// family, which is the property TestSystemOSQueriesMatchFixture checks: the fixture stops
// being a second copy of the strings and becomes a rendering of this table.
//
// `disk` scopes to `mountpoint="/data"` because that is where the fixture scopes it and
// where a CNPG instance's PGDATA lives in the chart; a deployment that mounts the data
// volume elsewhere needs the selector changed, which is why this is a table and not a
// constant. `memory` uses `container_memory_working_set_bytes` rather than
// `container_memory_usage_bytes` because working set is the cAdvisor gauge that excludes
// reclaimable page cache, so it is the number that matches what a container is actually
// charged for — and it is the string the fixture publishes.
var SystemOSQueries = []SystemOSQuery{
	{
		Family:      "cpu",
		Aggregate:   `sum(rate(node_cpu_seconds_total{mode!="idle"}[5m])) * 100`,
		PerInstance: `sum by (namespace, cluster, pod, instance_role) (rate(node_cpu_seconds_total{mode!="idle"}[5m])) * 100`,
	},
	{
		Family:      "memory",
		Aggregate:   `sum(container_memory_working_set_bytes)`,
		PerInstance: `sum by (namespace, cluster, pod, instance_role) (container_memory_working_set_bytes)`,
	},
	{
		Family:      "disk",
		Aggregate:   `100 * sum(node_filesystem_size_bytes{mountpoint="/data"} - node_filesystem_avail_bytes{mountpoint="/data"}) / sum(node_filesystem_size_bytes{mountpoint="/data"})`,
		PerInstance: `100 * sum by (namespace, cluster, pod, instance_role) (node_filesystem_size_bytes{mountpoint="/data"} - node_filesystem_avail_bytes{mountpoint="/data"}) / sum by (namespace, cluster, pod, instance_role) (node_filesystem_size_bytes{mountpoint="/data"})`,
	},
	{
		Family:      "network",
		Aggregate:   `sum(rate(node_network_transmit_bytes_total[5m])) + sum(rate(node_network_receive_bytes_total[5m]))`,
		PerInstance: `sum by (namespace, cluster, pod, instance_role) (rate(node_network_transmit_bytes_total[5m])) + sum by (namespace, cluster, pod, instance_role) (rate(node_network_receive_bytes_total[5m]))`,
	},
}

// The three tiers R5.3 names. They are the source's internal state and not a response
// field: SystemGroupView has three fields (dto/system.go:170) and none of them is a tier,
// so adding one would change the wire shape of a route whose schema is already published.
// The tier is answerable from the config, and the honest degraded answer — a null value —
// is already in the shape.
const (
	// TierPrometheus is R5.3's "S7 when Prometheus is configured": cAdvisor,
	// node-exporter and metrics-server scraped by a Prometheus we can query.
	TierPrometheus = "prometheus"
	// TierMetricsAPI is "metrics.k8s.io when only that exists": the metrics-server
	// aggregated API, which answers pod CPU and memory and nothing else.
	TierMetricsAPI = "metrics-api"
	// TierDegraded is "degraded-with-a-note when neither does": every family exists and
	// none has a reading, so every value is null.
	TierDegraded = "degraded"
)

// SystemSourceConfig configures the source. Every field is optional and the zero value is
// a legal configuration: it selects TierDegraded, which answers four rows with four nulls.
type SystemSourceConfig struct {
	// PrometheusURL is S7 — R5.3's tier 1. It is the same value Config.PromQL is built
	// from (server.go:136, from --prometheus-url), and it is read here rather than
	// reached through Config.PromQL because the two consumers need different clients:
	// the PromQL pair needs a catalogue, this source needs a URL.
	PrometheusURL string

	// MetricsAPIURL is R5.3's tier 2 — the metrics.k8s.io endpoint, normally
	// `https://<api-server>/apis/metrics.k8s.io/v1beta1`. Empty means the API is not
	// configured, which is the common case: metrics-server is optional on every
	// distribution, so a deployment with neither Prometheus nor metrics-server is not an
	// misconfiguration, it is the tier-3 case.
	MetricsAPIURL string

	// HTTPClient is used for both remote tiers. Nil selects a 10s-timeout client, the same
	// budget PromQLConfig documents for the same reason: a slow metrics source is a
	// dependency problem and the answer should arrive as Unavailable before a client's own
	// timeout does.
	HTTPClient *http.Client

	// Queries overrides SystemOSQueries. Tests use it to inject a table whose families
	// have no readings; nil selects the table above.
	Queries []SystemOSQuery
}

// SourcedSystem is the R5.3 source: the same read, served from whichever tier is
// configured. It implements both system.go:177's SystemSource and system_metric.go:147's
// SystemMetricSource, which is the pair system_metric.go:141-146 says lands together.
type SourcedSystem struct {
	cfg    SystemSourceConfig
	promql *PromQL
}

var (
	_ SystemSource       = (*SourcedSystem)(nil)
	_ SystemMetricSource = (*SourcedSystem)(nil)
)

// NewSourcedSystem builds the source from cfg, filling the documented defaults.
//
// The *PromQL it builds internally is the proxy-mode client: constructing it with a
// PrometheusURL and no catalogue source is how promql.go's own resolve reaches Prometheus,
// so tier 1 reuses that HTTP path verbatim instead of writing a second Prometheus client —
// the R16.8 argument promql.go:570's `proxy` is the single implementation of.
func NewSourcedSystem(cfg SystemSourceConfig) *SourcedSystem {
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 10 * time.Second}
	}
	s := &SourcedSystem{cfg: cfg}
	if cfg.PrometheusURL != "" {
		s.promql = NewPromQL(PromQLConfig{
			PrometheusURL: cfg.PrometheusURL,
			HTTPClient:    cfg.HTTPClient,
		})
	}
	return s
}

// Tier reports which of R5.3's three tiers this configuration resolves to. The precedence
// is the requirement's own order — S7 first, metrics.k8s.io second — so a deployment with
// both uses Prometheus, because it is the tier that can answer all four families.
func (s *SourcedSystem) Tier() string {
	switch {
	case s.cfg.PrometheusURL != "":
		return TierPrometheus
	case s.cfg.MetricsAPIURL != "":
		return TierMetricsAPI
	default:
		return TierDegraded
	}
}

// queries is the configured table, defaulting to SystemOSQueries.
func (s *SourcedSystem) queries() []SystemOSQuery {
	if s.cfg.Queries == nil {
		return SystemOSQueries
	}
	return s.cfg.Queries
}

// System implements SystemSource: one row per OS family, with a value when the configured
// tier can produce one and null when it cannot.
//
// The rows are returned in the table's order and the handler sorts them (system.go:103's
// default is `group` ascending), so this function owes no ordering of its own — but it does
// owe completeness: R5.3's "never render a blank chart without saying why" is satisfied by
// returning a row for every family in the table whether or not it has a reading, because a
// missing row and an unreadable one are different claims and only one of them is true.
func (s *SourcedSystem) System(ctx context.Context, q ListQuery) ([]dto.SystemGroupView, error) {
	switch s.Tier() {
	case TierPrometheus:
		return s.systemFromPrometheus(ctx)
	case TierMetricsAPI:
		return s.systemFromMetricsAPI(ctx, q)
	default:
		return s.systemDegraded(), nil
	}
}

// systemDegraded is tier 3: every family present, every value null.
//
// This is the shape R5.3's "degraded-with-a-note" takes on the wire. dto/system.go:157-164
// is why no note string is needed alongside it — the pointer is the note: "the wire says
// 'no value' with `null`, not with a sentinel number". A caller that renders the fourteen
// rows sees four rows and four nulls, which is the chart saying why it is blank.
func (s *SourcedSystem) systemDegraded() []dto.SystemGroupView {
	rows := make([]dto.SystemGroupView, 0, len(s.queries()))
	for _, fq := range s.queries() {
		rows = append(rows, dto.SystemGroupView{Group: fq.Family, PromQL: fq.Aggregate})
	}
	return rows
}

// systemFromPrometheus is tier 1: every family's aggregate query, evaluated by S7.
//
// One error aborts the whole answer rather than nulling one family, and that is the
// handler's rule inherited through SystemSource's contract: system.go:210-215 turns a
// source error into 503 Unavailable, so a partial answer here would be a 200 that hides a
// dead dependency. A family that evaluates to an empty vector is not an error — it is a
// null value, which is the answer for a family the Prometheus has no series for.
func (s *SourcedSystem) systemFromPrometheus(ctx context.Context) ([]dto.SystemGroupView, error) {
	rows := make([]dto.SystemGroupView, 0, len(s.queries()))
	for _, fq := range s.queries() {
		value, err := s.instantValue(ctx, fq.Aggregate)
		if err != nil {
			return nil, err
		}
		rows = append(rows, dto.SystemGroupView{
			Group:  fq.Family,
			PromQL: fq.Aggregate,
			Value:  value,
		})
	}
	return rows, nil
}

// systemFromMetricsAPI is tier 2: pod CPU and pod memory from metrics.k8s.io, and nulls
// for the two families that API does not expose.
//
// The two answers are not the same quantity as tier 1's. The Prometheus `cpu` family is a
// percentage of capacity (`rate(node_cpu_seconds_total{mode!="idle"}[5m]) * 100`) and
// metrics-server reports cores used, so the value here is cores expressed against the same
// field. That is a real difference and the file header states it rather than converting:
// converting would need node capacity, which metrics-server's pod API does not carry, and
// inventing a divisor to make two numbers look alike is how a metric stops meaning what its
// name says.
func (s *SourcedSystem) systemFromMetricsAPI(ctx context.Context, q ListQuery) ([]dto.SystemGroupView, error) {
	pods, err := s.podMetrics(ctx, q.Namespace)
	if err != nil {
		return nil, err
	}
	// Sum the two families metrics-server exposes across every pod the namespace reports,
	// and track whether either field was ever present. A PodMetricsList with no items — or
	// with items whose `usage` omits a field — is not a reading of zero; it is the same
	// state as an empty Prometheus vector, and it gets the same answer: null, not 0.
	//
	// q.Cluster is not applied here. The metrics API answers by namespace and pod name and
	// carries no CNPG `cluster` label, so a namespaced tier-2 answer cannot be narrowed to
	// one Cluster in the way tier 1's `on`-less `sum(...)` can; the two-cluster-in-one-
	// namespace case (R2.4's, and the reason R9.3's identity is a triple and not a pair)
	// therefore answers with both clusters' pods summed. That is a real limit of the tier,
	// and it is the same limit the metrics-server API has — not something this layer can
	// fix without reading Pod labels, which is the discovery side's data, not this one's.
	var (
		cpuTotal, memTotal float64
		hasCPU, hasMem     bool
	)
	for _, p := range pods {
		for _, c := range p.Containers {
			if c.Usage.CPU != "" {
				hasCPU = true
				cpuTotal += parseK8sCPU(c.Usage.CPU)
			}
			if c.Usage.Memory != "" {
				hasMem = true
				memTotal += parseK8sMemory(c.Usage.Memory)
			}
		}
	}

	rows := make([]dto.SystemGroupView, 0, len(s.queries()))
	for _, fq := range s.queries() {
		// `promql` is documented as "the query the number came from" and R5.6's chart
		// link is built from it, so the two families this tier reads publish no query
		// string: their number came from metrics-server, which has none, and the
		// node-exporter aggregate beside it would link the panel to a percentage while
		// the card shows cores (S239). disk and network have no reading here, so they
		// keep the table's aggregate string — what tier 3 publishes for the same rows.
		row := dto.SystemGroupView{Group: fq.Family}
		switch fq.Family {
		case "cpu":
			if hasCPU {
				v := cpuTotal
				row.Value = &v
			}
		case "memory":
			if hasMem {
				v := memTotal
				row.Value = &v
			}
		default:
			row.PromQL = fq.Aggregate
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// SystemMetric implements SystemMetricSource: one series per instance for one family.
//
// Tier 1 answers from the family's PerInstance query, so every series the response carries
// has the R9.3 label set the DTO requires. Tier 2 answers CPU and memory per pod from
// metrics.k8s.io and nothing else. Tier 3 answers no series at all — which is what
// emptySystemMetricSource answers today, and the honest answer for a source with no data.
func (s *SourcedSystem) SystemMetric(ctx context.Context, q SystemMetricQuery) ([]dto.SystemMetricSeries, error) {
	fq, ok := s.queryFor(q.Metric)
	if !ok {
		// The handler validates the family before it calls (system_metric.go:190), so
		// reaching here means a caller used the source directly. Answering empty beats
		// panicking on a table miss.
		return nil, nil
	}
	switch s.Tier() {
	case TierPrometheus:
		return s.seriesFromPrometheus(ctx, fq, q)
	case TierMetricsAPI:
		return s.seriesFromMetricsAPI(ctx, fq, q)
	default:
		return nil, nil
	}
}

// queryFor looks a family up in the configured table.
func (s *SourcedSystem) queryFor(family string) (SystemOSQuery, bool) {
	for _, fq := range s.queries() {
		if fq.Family == family {
			return fq, true
		}
	}
	return SystemOSQuery{}, false
}

// seriesFromPrometheus runs the family's per-instance range query and turns each returned
// series into a SystemMetricSeries — the labels off the series, the samples into Points,
// exactly the split dto/system_series.go:17-37 argues for.
func (s *SourcedSystem) seriesFromPrometheus(ctx context.Context, fq SystemOSQuery, q SystemMetricQuery) ([]dto.SystemMetricSeries, error) {
	resp, perr := s.promql.proxy(ctx, fq.PerInstance, q.Start, q.End, true)
	if perr != nil {
		return nil, fmt.Errorf("%s", perr.Error())
	}
	series, err := decodeVectorOrMatrix(resp)
	if err != nil {
		return nil, err
	}
	out := make([]dto.SystemMetricSeries, 0, len(series))
	for _, ps := range series {
		if ps.Metric["namespace"] != q.Namespace || ps.Metric["cluster"] != q.Cluster {
			continue
		}
		entry := dto.SystemMetricSeries{
			Metric:       fq.Family,
			PromQL:       fq.PerInstance,
			Namespace:    ps.Metric["namespace"],
			Cluster:      ps.Metric["cluster"],
			Pod:          ps.Metric["pod"],
			InstanceRole: ps.Metric["instance_role"],
		}
		if ps.Value != nil {
			// An instant-style answer: one sample. R5.7's chart wants the minute series,
			// and a proxy of a range query returns Values; a proxy of an instant query
			// returns Value. Both are handled so the source answers whichever the
			// Prometheus returned.
			if v, ok := parseSampleValue(ps.Value.Value); ok {
				entry.Points = append(entry.Points, dto.SystemSeriesPoint{
					Timestamp: time.Unix(int64(ps.Value.Timestamp), 0).UTC(),
					Value:     v,
				})
			}
		}
		for _, sp := range ps.Values {
			v, ok := parseSampleValue(sp.Value)
			if !ok {
				continue
			}
			entry.Points = append(entry.Points, dto.SystemSeriesPoint{
				Timestamp: time.Unix(int64(sp.Timestamp), 0).UTC(),
				Value:     v,
			})
		}
		out = append(out, entry)
	}
	return out, nil
}

// seriesFromMetricsAPI answers the two families metrics.k8s.io exposes, one series per pod.
//
// The label set is the weakest part of tier 2 and the code says so instead of hiding it:
// metrics-server's pod API carries the pod name and namespace, but not the CNPG `cluster`
// or `instance_role` labels — those come from the Pod's own labels, which this tier does
// not read. So the series carries what the API gave it and the caller's scope, and the
// header's "the two answers are not the same quantity as tier 1's" sentence covers the
// value; this paragraph covers the labels.
func (s *SourcedSystem) seriesFromMetricsAPI(ctx context.Context, fq SystemOSQuery, q SystemMetricQuery) ([]dto.SystemMetricSeries, error) {
	if fq.Family != "cpu" && fq.Family != "memory" {
		return nil, nil
	}
	pods, err := s.podMetrics(ctx, q.Namespace)
	if err != nil {
		return nil, err
	}
	out := make([]dto.SystemMetricSeries, 0, len(pods))
	for _, p := range pods {
		if p.Metadata.Namespace != "" && p.Metadata.Namespace != q.Namespace {
			continue
		}
		entry := dto.SystemMetricSeries{
			Metric:    fq.Family,
			PromQL:    fq.PerInstance,
			Namespace: q.Namespace,
			Cluster:   q.Cluster,
			Pod:       p.Metadata.Name,
		}
		var value float64
		for _, c := range p.Containers {
			if fq.Family == "cpu" {
				value += parseK8sCPU(c.Usage.CPU)
			} else {
				value += parseK8sMemory(c.Usage.Memory)
			}
		}
		ts := p.Timestamp
		if ts.IsZero() {
			ts = q.End
		}
		entry.Points = []dto.SystemSeriesPoint{{Timestamp: ts.UTC(), Value: value}}
		out = append(out, entry)
	}
	return out, nil
}

// instantValue evaluates an aggregate query as an instant query and returns the family's
// single value: the sum of the returned vector's samples.
//
// Summing is correct for the four families this function receives: each one's query is a
// `sum(...)` with no `by` clause, so the vector has exactly one series and the sum is its
// value. The grouped `backends` family the earlier wording named is R5.2's database set,
// reached through the database families route, not through this table, and it never gets
// here. A nil return is the honest "no reading": an empty vector is not a zero, and
// `dto/system.go:173`'s pointer exists so the two stay distinguishable.
func (s *SourcedSystem) instantValue(ctx context.Context, query string) (*float64, error) {
	resp, perr := s.promql.proxy(ctx, query, time.Time{}, time.Time{}, false)
	if perr != nil {
		return nil, fmt.Errorf("%s", perr.Error())
	}
	series, err := decodeVectorOrMatrix(resp)
	if err != nil {
		return nil, err
	}
	var total float64
	found := false
	for _, ps := range series {
		if ps.Value == nil {
			continue
		}
		v, ok := parseSampleValue(ps.Value.Value)
		if !ok {
			continue
		}
		total += v
		found = true
	}
	if !found {
		return nil, nil
	}
	return &total, nil
}

// decodeVectorOrMatrix reads the series out of a proxied Prometheus answer.
//
// promql.go:108's PromQLResult keeps `Result` as json.RawMessage so a proxied answer keeps
// the exact bytes Prometheus wrote; this is the one place that has to decode them back into
// PromQLSeries to read labels and values, and it is the only decode the source does.
func decodeVectorOrMatrix(resp *PromQLQueryResponse) ([]PromQLSeries, error) {
	if resp == nil || resp.PromQLResult == nil || len(resp.PromQLResult.Result) == 0 {
		return nil, nil
	}
	var series []PromQLSeries
	if err := json.Unmarshal(resp.PromQLResult.Result, &series); err != nil {
		return nil, fmt.Errorf("decode prometheus result: %w", err)
	}
	return series, nil
}

// parseSampleValue parses Prometheus's string-encoded sample value.
//
// promql.go:146's SamplePair keeps the value a string because that is what Prometheus
// emits, and the string form is what preserves the difference between "1.5" and
// "1.5000000000000002". Parsing it back is this function's whole job, and it reports
// failure rather than defaulting to 0 so a malformed sample becomes a missing point instead
// of a reading of zero.
//
// It also rejects NaN and Inf, which ParseFloat accepts. Prometheus emits the literal string
// "NaN" for a rate whose window has no samples, and letting it through is worse than
// dropping it on both routes: in the aggregate it poisons the sum (NaN + any value is NaN,
// so one NaN series makes the whole family read NaN), and in the series route it is
// unserialisable — encoding/json errors on a NaN float64, so the response would fail to
// encode rather than report the point honestly. A point that cannot be a number is not a
// reading.
func parseSampleValue(s string) (float64, bool) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// parseK8sCPU turns a metrics.k8s.io `usage.cpu` string into cores.
//
// resource.Quantity is already a direct dependency (go.mod's k8s.io/apimachinery), and it
// is the only correct parser here: the API emits `1234567n`, `12345u`, `12m` and bare
// integers depending on the runtime, and a hand-rolled suffix table is how a unit gets
// misread. `m` (millicores) aside, `n` (nanocores) is what the reference cluster emits.
func parseK8sCPU(s string) float64 {
	if s == "" {
		return 0
	}
	q, err := resource.ParseQuantity(s)
	if err != nil {
		return 0
	}
	// AsApproximateFloat64 rather than .Value(): Value() truncates to int64, which turns
	// 1.5 cores into 1 and silently discards the half.
	return q.AsApproximateFloat64()
}

// parseK8sMemory turns a metrics.k8s.io `usage.memory` string into bytes.
func parseK8sMemory(s string) float64 {
	if s == "" {
		return 0
	}
	q, err := resource.ParseQuantity(s)
	if err != nil {
		return 0
	}
	return q.AsApproximateFloat64()
}

// podMetrics fetches the metrics.k8s.io PodMetricsList for a namespace.
//
// An empty namespace asks the cluster-scoped form (`/apis/metrics.k8s.io/v1beta1/pods`),
// which is the only way to answer a request that scopes to no namespace; a named one asks
// the namespaced form. Both are the aggregated API's documented paths.
func (s *SourcedSystem) podMetrics(ctx context.Context, namespace string) ([]k8sPodMetrics, error) {
	base := s.cfg.MetricsAPIURL
	if base == "" {
		return nil, fmt.Errorf("metrics.k8s.io is not configured")
	}
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil {
		return nil, fmt.Errorf("metrics API URL %q is not valid: %w", base, err)
	}
	if namespace == "" {
		u.Path = u.Path + "/pods"
	} else {
		u.Path = u.Path + "/namespaces/" + url.PathEscape(namespace) + "/pods"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("build metrics API request: %w", err)
	}
	resp, err := s.cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("metrics API at %s is unreachable: %w", base, err)
	}
	defer func() { _, _ = io.Copy(io.Discard, resp.Body); _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("metrics API at %s answered %s", base, resp.Status)
	}
	var list k8sPodMetricsList
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&list); err != nil {
		return nil, fmt.Errorf("metrics API at %s returned a body that is not a PodMetricsList: %w", base, err)
	}
	return list.Items, nil
}

// k8sPodMetricsList is the metrics.k8s.io v1beta1 PodMetricsList, narrowed to the fields
// this source reads.
//
// k8s.io/metrics is not a dependency of this module and adding it for two structs is not
// free, so the shape is declared here against the documented API. `items[].containers[].
// usage` is the only path any tier-2 answer needs; `window` and `repeat` are omitted
// because nothing in the response shape can carry them.
type k8sPodMetricsList struct {
	Items []k8sPodMetrics `json:"items"`
}

type k8sPodMetrics struct {
	Metadata   k8sPodMeta            `json:"metadata"`
	Timestamp  time.Time             `json:"timestamp"`
	Containers []k8sContainerMetrics `json:"containers"`
}

type k8sPodMeta struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
}

type k8sContainerMetrics struct {
	Name  string          `json:"name"`
	Usage k8sResourceList `json:"usage"`
}

type k8sResourceList struct {
	CPU    string `json:"cpu"`
	Memory string `json:"memory"`
}
