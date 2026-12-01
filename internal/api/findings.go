package api

import (
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/frankellis/pgsql-insights/internal/api/dto"
	"github.com/frankellis/pgsql-insights/internal/collector"
)

// FindingsPath is GET /api/v1/insights/findings.
const FindingsPath = "/api/v1/insights/findings"

// FindingSource returns the findings for one optional (namespace, cluster)
// filter. An empty string means "do not filter on that field".
type FindingSource func(namespace, cluster string) []dto.FindingView

// FindingsFromSamples projects one target's samples into findings.
//
// Only the samples that are themselves a finding are projected:
// sequence_near_max, xmin_holder_age, and statements_setup when the state is
// not ready. The companion gauges (utilization, last value, horizon age) are
// the evidence those rows quote, not extra findings.
func FindingsFromSamples(tgt collector.Target, samples []collector.Sample) []dto.FindingView {
	util := map[string]float64{}
	for _, s := range samples {
		if s.Metric != collector.MetricSequenceUtilization {
			continue
		}
		util[s.Labels["schemaname"]+"."+s.Labels["sequencename"]] = s.Value
	}
	var out []dto.FindingView
	for _, s := range samples {
		switch s.Metric {
		case collector.MetricSequenceNearMax:
			if s.Value != 1 {
				continue
			}
			key := s.Labels["schemaname"] + "." + s.Labels["sequencename"]
			pct := util[key]
			out = append(out, dto.FindingView{
				Namespace:    tgt.Namespace,
				Cluster:      tgt.Cluster,
				Pod:          tgt.Pod,
				InstanceRole: tgt.Role,
				Kind:         "sequence_exhaustion",
				Severity:     "warning",
				Summary: fmt.Sprintf("sequence %s (%s) is at %.0f%% of its maximum",
					key, s.Labels["data_type"], pct*100),
				Evidence: fmt.Sprintf("utilization=%.3f threshold=%.2f", pct, collector.SequenceWarnRatio),
				Action:   "Move the sequence to bigint before nextval fails at the type maximum. A serial or identity column is the sequence's owner.",
			})
		case collector.MetricXminHolder:
			out = append(out, xminFinding(tgt, s))
		case collector.MetricStatementsSetup:
			if s.Labels["state"] == collector.SetupReady || s.Value >= 2 {
				continue
			}
			out = append(out, setupFinding(tgt, s))
		}
	}
	return out
}

func xminFinding(tgt collector.Target, s collector.Sample) dto.FindingView {
	kind := s.Labels["holder_kind"]
	id := s.Labels["holder_id"]
	action := "Inspect the holder. Vacuum cannot advance the xmin horizon past it."
	switch kind {
	case "backend":
		action = "Commit or roll back this backend. An idle-in-transaction session holds the xmin horizon until it ends."
	case "prepared":
		action = "COMMIT PREPARED or ROLLBACK PREPARED for this transaction. A prepared transaction holds xmin until it is finished."
	case "replication_slot":
		action = "Drop the replication slot if nothing is consuming it, or advance the consumer. An inactive slot retains xmin and WAL."
	case "hot_standby_feedback":
		action = "A replica is sending hot_standby_feedback. A long query on that replica holds vacuum on the primary until the query ends."
	}
	return dto.FindingView{
		Namespace:    tgt.Namespace,
		Cluster:      tgt.Cluster,
		Pod:          tgt.Pod,
		InstanceRole: tgt.Role,
		Kind:         "xmin_horizon",
		Severity:     "warning",
		Summary:      fmt.Sprintf("%s %s holds the xmin horizon at age %.0f", kind, id, s.Value),
		Evidence:     fmt.Sprintf("holder_kind=%s holder_id=%s age=%.0f detail=%s", kind, id, s.Value, s.Labels["detail"]),
		Action:       action,
	}
}

func setupFinding(tgt collector.Target, s collector.Sample) dto.FindingView {
	state := s.Labels["state"]
	db := s.Labels["datname"]
	summary := "pg_stat_statements is not queryable"
	if db != "" {
		summary = fmt.Sprintf("pg_stat_statements is not ready in database %s (%s)", db, state)
	} else if state != "" {
		summary = fmt.Sprintf("pg_stat_statements is not queryable (%s)", state)
	}
	return dto.FindingView{
		Namespace:    tgt.Namespace,
		Cluster:      tgt.Cluster,
		Pod:          tgt.Pod,
		InstanceRole: tgt.Role,
		Kind:         "statements_setup",
		Severity:     "warning",
		Database:     db,
		Summary:      summary,
		Evidence:     "state=" + state,
		Action:       collector.SetupAction(state),
	}
}

// TargetFindings builds the FindingSource the server calls. targets is read
// on each request so a cluster that appears after startup is visible without
// a restart. samples is collector.Sink.Samples.
func TargetFindings(targets func() []collector.Target, samples func(collector.Target, string) []collector.Sample) FindingSource {
	return func(namespace, cluster string) []dto.FindingView {
		if targets == nil || samples == nil {
			return nil
		}
		return FindingsForTargets(namespace, cluster, targets(), samples)
	}
}

// FindingsForTargets is the production FindingSource: one pass over the SQL
// targets, reading the four collectors that publish the diagnostic samples.
func FindingsForTargets(namespace, cluster string, targets []collector.Target, samples func(collector.Target, string) []collector.Sample) []dto.FindingView {
	names := []string{
		collector.CollectorSequences,
		collector.CollectorXmin,
		collector.CollectorSettings,
		collector.CollectorStatement,
	}
	var out []dto.FindingView
	for _, t := range targets {
		if t.Source != collector.SourceSQL {
			continue
		}
		if namespace != "" && t.Namespace != namespace {
			continue
		}
		if cluster != "" && t.Cluster != cluster {
			continue
		}
		for _, name := range names {
			out = append(out, FindingsFromSamples(t, samples(t, name))...)
		}
	}
	return DedupeFindings(out)
}

// DedupeFindings drops the statements collector's database-less sample when
// the settings collector has already classified the same pod per database.
// The per-database row is the more specific of the two and names the action.
func DedupeFindings(in []dto.FindingView) []dto.FindingView {
	specific := map[string]bool{}
	for _, f := range in {
		if f.Kind == "statements_setup" && f.Database != "" {
			specific[f.Namespace+"/"+f.Cluster+"/"+f.Pod] = true
		}
	}
	out := make([]dto.FindingView, 0, len(in))
	for _, f := range in {
		if f.Kind == "statements_setup" && f.Database == "" && specific[f.Namespace+"/"+f.Cluster+"/"+f.Pod] {
			continue
		}
		out = append(out, f)
	}
	return out
}

func (s *Server) handleFindings(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if err := rejectUnknownFindingParams(q); err != nil {
		writeErrorBody(w, http.StatusBadRequest, dto.NewError(dto.ErrInvalidRequest, err.Error()))
		return
	}
	if !s.readiness.Ready() {
		writeErrorBody(w, http.StatusServiceUnavailable,
			dto.NewError(dto.ErrNotReady, "discovery has not completed its first sync"))
		return
	}
	var rows []dto.FindingView
	if s.cfg.Findings != nil {
		rows = s.cfg.Findings(q.Get("namespace"), q.Get("cluster"))
	}
	if rows == nil {
		rows = []dto.FindingView{}
	}
	writeJSON(w, http.StatusOK, dto.Envelope[dto.FindingView]{
		Data: rows,
		Meta: dto.Meta{
			Total:       len(rows),
			GeneratedAt: time.Now().UTC(),
		},
	})
}

func rejectUnknownFindingParams(q url.Values) error {
	for key := range q {
		switch key {
		case "namespace", "cluster":
		default:
			return fmt.Errorf("unknown parameter %q", key)
		}
	}
	return nil
}
