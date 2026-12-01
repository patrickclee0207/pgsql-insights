package collector

// TargetScope is R2.10's answer to "which instances does this collector run on".
//
// S2 targets are one per instance pod (cmd/pgsi/targets.go), labelled with that
// pod's role. That is the right shape for instance-local statistics: a replica's
// pg_stat_statements, pg_stat_activity and pg_stat_database are not a second copy
// of the primary's, and dropping them is how a failover target goes dark until
// promotion. It is the wrong shape for a fact that is replicated, or that only
// the primary can answer. A sequence's last_value is catalog data, so every
// replica reports the same number; summing sequence_near_max across pods counts
// one exhausted sequence once per instance. The primary's xmin horizon is what
// holds autovacuum back, and a replica's pg_stat_activity does not list the
// session that holds it.
//
// The zero value is ScopeAny. A descriptor that leaves the field unset keeps the
// behaviour every collector had before R2.10: the scheduler pairs it with every
// target of its source.
type TargetScope int

const (
	// ScopeAny runs on every target of the collector's source, whatever role the
	// instance reports. Instance-local statistics are this scope.
	ScopeAny TargetScope = iota
	// ScopePrimary runs only when the target's role is not "replica".
	//
	// An empty role still runs. A pod that has not been assigned a role yet is
	// not a known replica (R1.2: empty is the normal state of a pod that has not
	// been assigned one), and skipping it would drop the only target a
	// single-node cluster has during startup. "unhealthy" still runs for the
	// same reason: the label does not say which role the pod had.
	ScopePrimary
)

// RunsOn reports whether a collector with this scope should be paired with an
// instance of the given role.
//
// "replica" is the only role ScopePrimary refuses. Every other string, including
// the empty one, is eligible, and any value other than ScopePrimary is ScopeAny.
func (s TargetScope) RunsOn(role string) bool {
	if s != ScopePrimary {
		return true
	}
	return role != "replica"
}
