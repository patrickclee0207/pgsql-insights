package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/frankellis/pgsql-insights/internal/api/dto"
	"github.com/frankellis/pgsql-insights/internal/collector"
)

func TestFindingsFromSamples(t *testing.T) {
	tgt := collector.Target{Namespace: "db", Cluster: "pg", Pod: "pg-1", Role: "primary"}
	samples := []collector.Sample{
		{Metric: collector.MetricSequenceUtilization, Labels: map[string]string{"schemaname": "public", "sequencename": "orders_id_seq", "data_type": "integer"}, Value: 0.93},
		{Metric: collector.MetricSequenceNearMax, Labels: map[string]string{"schemaname": "public", "sequencename": "orders_id_seq", "data_type": "integer"}, Value: 1},
		{Metric: collector.MetricSequenceHighest, Value: 0.93},
		{Metric: collector.MetricXminHorizon, Value: 4000000},
		{Metric: collector.MetricXminHolder, Labels: map[string]string{"holder_kind": "replication_slot", "holder_id": "standby", "detail": "inactive"}, Value: 4000000},
		{Metric: collector.MetricStatementsSetup, Labels: map[string]string{"datname": "app", "state": collector.SetupNotPreloaded}, Value: 0},
		{Metric: collector.MetricStatementsSetup, Labels: map[string]string{"datname": "postgres", "state": collector.SetupReady}, Value: 2},
	}
	got := FindingsFromSamples(tgt, samples)
	if len(got) != 3 {
		t.Fatalf("findings = %d, want 3 (ready setup is not a finding)\n%+v", len(got), got)
	}
	byKind := map[string]dto.FindingView{}
	for _, f := range got {
		byKind[f.Kind+"/"+f.Database] = f
	}
	seq := byKind["sequence_exhaustion/"]
	if !strings.Contains(seq.Summary, "orders_id_seq") || !strings.Contains(seq.Summary, "93%") || seq.Action == "" {
		t.Errorf("sequence finding = %+v", seq)
	}
	xmin := byKind["xmin_horizon/"]
	if !strings.Contains(xmin.Summary, "replication_slot") || !strings.Contains(xmin.Action, "slot") {
		t.Errorf("xmin finding = %+v", xmin)
	}
	setup := byKind["statements_setup/app"]
	if setup.Database != "app" || !strings.Contains(setup.Action, "shared_preload_libraries") {
		t.Errorf("setup finding = %+v", setup)
	}
}

func TestDedupeFindingsPrefersPerDatabaseSetup(t *testing.T) {
	in := []dto.FindingView{
		{Namespace: "db", Cluster: "pg", Pod: "pg-1", Kind: "statements_setup", Database: "app", Summary: "specific"},
		{Namespace: "db", Cluster: "pg", Pod: "pg-1", Kind: "statements_setup", Summary: "generic"},
		{Namespace: "db", Cluster: "pg", Pod: "pg-2", Kind: "statements_setup", Summary: "only generic"},
	}
	got := DedupeFindings(in)
	if len(got) != 2 {
		t.Fatalf("deduped = %d, want 2: %+v", len(got), got)
	}
	for _, f := range got {
		if f.Pod == "pg-1" && f.Database == "" {
			t.Errorf("kept the generic finding for a pod that has a specific one: %+v", f)
		}
	}
}

func TestFindingsRoute(t *testing.T) {
	s := New(Config{
		Listen: "127.0.0.1:0",
		Findings: func(namespace, cluster string) []dto.FindingView {
			if namespace != "db" || cluster != "pg" {
				t.Errorf("filter = %s/%s, want db/pg", namespace, cluster)
			}
			return []dto.FindingView{{
				Namespace: "db", Cluster: "pg", Pod: "pg-1", Kind: "sequence_exhaustion",
				Severity: "warning", Summary: "sequence public.orders_id_seq is at 93% of its maximum",
				Action: "move to bigint",
			}}
		},
	})
	s.readiness.SetListening(true)

	rec := do(t, s, http.MethodGet, FindingsPath+"?namespace=db&cluster=pg")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET findings = %d, body %s", rec.Code, rec.Body.String())
	}
	var env dto.Envelope[dto.FindingView]
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if env.Meta.Total != 1 || len(env.Data) != 1 || env.Data[0].Kind != "sequence_exhaustion" {
		t.Fatalf("envelope = %+v", env)
	}

	bad := do(t, s, http.MethodGet, FindingsPath+"?sort=kind")
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("unknown param = %d, want 400", bad.Code)
	}
}
