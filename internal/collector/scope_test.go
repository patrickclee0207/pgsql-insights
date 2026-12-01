package collector

import (
	"strings"
	"testing"
)

func TestTargetScopeRunsOn(t *testing.T) {
	tests := []struct {
		scope TargetScope
		role  string
		want  bool
	}{
		{ScopeAny, "primary", true},
		{ScopeAny, "replica", true},
		{ScopeAny, "", true},
		{ScopeAny, "unhealthy", true},
		{ScopePrimary, "primary", true},
		{ScopePrimary, "replica", false},
		{ScopePrimary, "", true},
		{ScopePrimary, "unhealthy", true},
		{TargetScope(9), "replica", true},
	}
	for _, tt := range tests {
		if got := tt.scope.RunsOn(tt.role); got != tt.want {
			t.Errorf("scope %d role %q: RunsOn = %v, want %v", tt.scope, tt.role, got, tt.want)
		}
	}
}

// TestApplicableHonoursPrimaryScope is R2.10's scheduler half: a ScopePrimary
// collector is paired with the primary and not with the replica, while a
// ScopeAny collector of the same source is paired with both. The version filter
// is not what drops the replica — both targets are PG16.
func TestApplicableHonoursPrimaryScope(t *testing.T) {
	anyDesc := Descriptor{
		Name: "database", Interval: DefaultInterval, Source: SourceSQL, Cost: CostStandard,
	}
	primaryDesc := Descriptor{
		Name: "sequences", Interval: DefaultInterval, Source: SourceSQL, Cost: CostStandard,
		Scope: ScopePrimary,
	}
	entries := []Entry{
		{Desc: anyDesc, Interval: DefaultInterval},
		{Desc: primaryDesc, Interval: DefaultInterval},
	}
	primary := Target{Namespace: "db", Cluster: "pg", Pod: "pg-1", Role: "primary", Source: SourceSQL, PGMajor: 16}
	replica := Target{Namespace: "db", Cluster: "pg", Pod: "pg-2", Role: "replica", Source: SourceSQL, PGMajor: 16}

	var gotPrimary, gotReplica []string
	for _, e := range applicable(primary, entries) {
		gotPrimary = append(gotPrimary, e.Desc.Name)
	}
	for _, e := range applicable(replica, entries) {
		gotReplica = append(gotReplica, e.Desc.Name)
	}
	if join := strings.Join(gotPrimary, ","); join != "database,sequences" {
		t.Errorf("primary applicable = %s, want database,sequences", join)
	}
	if join := strings.Join(gotReplica, ","); join != "database" {
		t.Errorf("replica applicable = %s, want database (ScopePrimary must not run on a replica)", join)
	}
}
