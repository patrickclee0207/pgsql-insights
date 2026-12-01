package dto

// FindingView is one diagnostic finding (R5.11, R5.12, R3.16).
//
// It is not an R7.6 recommendation. R7.6's object — evidence, suggested
// action, confidence — is what R7.1's advisor emits, and that advisor is
// post-0.1. These rows are the collector's own measurements, phrased so an
// operator can act, with no confidence score and no claim that a recommender
// produced them.
type FindingView struct {
	// Namespace is the Kubernetes namespace of the cluster.
	Namespace string `json:"namespace"`
	// Cluster is the CloudNativePG Cluster name.
	Cluster string `json:"cluster"`
	// Pod is the instance the measurement came from. Empty when the finding
	// is not tied to one pod.
	Pod string `json:"pod,omitempty"`
	// InstanceRole is primary or replica, the role the collector read.
	InstanceRole string `json:"instanceRole,omitempty"`
	// Kind is sequence_exhaustion, xmin_horizon or statements_setup.
	Kind string `json:"kind"`
	// Severity is warning. The collectors do not invent a second band.
	Severity string `json:"severity"`
	// Summary is one sentence naming what was measured.
	Summary string `json:"summary"`
	// Evidence is the measured value the summary is drawn from.
	Evidence string `json:"evidence,omitempty"`
	// Action is the step that addresses the finding. The product does not
	// apply it; R3.15 owns the only patch this product performs.
	Action string `json:"action"`
	// Database is set for a statements_setup finding that names one database.
	Database string `json:"database,omitempty"`
}
