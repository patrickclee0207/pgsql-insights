package collector

import (
	"strings"
	"time"
)

// Setup states for pg_stat_statements (R3.16).
//
// R3.1's presence report is still true/false/not-known. These states are the
// reason behind an explicit false, which is what makes the remediation
// actionable: a library that is not preloaded needs a restart, and a library
// that is preloaded only needs CREATE EXTENSION. R3.15 owns the patch; this
// collector only says which of the two the operator is looking at.
const (
	// SetupReady means the library is in shared_preload_libraries and the
	// extension is installed in the database.
	SetupReady = "ready"
	// SetupNotCreated means the library is preloaded and CREATE EXTENSION has
	// not been run in this database. No restart is required.
	SetupNotCreated = "not_created"
	// SetupNotPreloaded means shared_preload_libraries does not list
	// pg_stat_statements. CREATE EXTENSION fails until the parameter is set
	// and the postmaster is restarted.
	SetupNotPreloaded = "not_preloaded"
	// SetupNotInstalled means the statements view is not queryable and this
	// round has not read the GUC, so the two causes above are not yet split.
	SetupNotInstalled = "not_installed"
)

// MetricStatementsSetup is the unprefixed gauge. The value is
// SetupGaugeValue(state); the state label is the classification.
const MetricStatementsSetup = "statements_setup"

// LibraryPreloaded reports whether shared_preload_libraries lists
// pg_stat_statements as its own entry. A comma-separated list is the GUC's
// wire form; surrounding spaces are not significant.
func LibraryPreloaded(setting string) bool {
	for _, part := range strings.Split(setting, ",") {
		if strings.TrimSpace(part) == PGStatStatements {
			return true
		}
	}
	return false
}

// ClassifyStatementsSetup is R3.16's split.
//
// preloaded is the GUC; installed is whether pg_extension in that database
// contains the extension. The two are independent: a rolling restart can
// have the library loaded on one instance and not another, and CREATE
// EXTENSION can have been run in one database and not the next.
func ClassifyStatementsSetup(preloaded, installed bool) string {
	switch {
	case preloaded && installed:
		return SetupReady
	case preloaded:
		return SetupNotCreated
	default:
		return SetupNotPreloaded
	}
}

// SetupGaugeValue maps a state onto the gauge. ready is 2, not_created is 1,
// and both not-yet-usable states are 0 so an alert on `== 0` fires for either
// cause while the state label says which.
func SetupGaugeValue(state string) float64 {
	switch state {
	case SetupReady:
		return 2
	case SetupNotCreated:
		return 1
	default:
		return 0
	}
}

// SetupAction is the sentence an operator can act on. It names the step and
// does not apply it (R3.15 is the patch).
func SetupAction(state string) string {
	switch state {
	case SetupReady:
		return ""
	case SetupNotCreated:
		return "CREATE EXTENSION pg_stat_statements in this database. shared_preload_libraries already lists it, so no restart is required."
	case SetupNotPreloaded:
		return "Add pg_stat_statements to shared_preload_libraries on the Cluster (a postmaster parameter; the instances must restart), then CREATE EXTENSION pg_stat_statements in each database."
	default:
		return "pg_stat_statements is not queryable. If shared_preload_libraries does not list it, add it and restart the instances, then CREATE EXTENSION pg_stat_statements. If it is already preloaded, only CREATE EXTENSION is required."
	}
}

// statementsSetupGap reports whether err is the view being absent rather than
// a failure of the collector. The two messages Postgres returns are the
// relation not existing and, when someone runs CREATE EXTENSION without the
// preload, the explicit shared_preload_libraries error.
func statementsSetupGap(err error) (string, bool) {
	if err == nil {
		return "", false
	}
	msg := err.Error()
	if !strings.Contains(msg, PGStatStatements) && !strings.Contains(msg, "shared_preload_libraries") {
		return "", false
	}
	if strings.Contains(msg, "shared_preload_libraries") {
		return SetupNotPreloaded, true
	}
	if strings.Contains(msg, "does not exist") || strings.Contains(msg, "42P01") {
		return SetupNotInstalled, true
	}
	return "", false
}

func statementsSetupSample(state string, now time.Time) Sample {
	return Sample{
		Metric:     MetricStatementsSetup,
		Labels:     map[string]string{"state": state},
		Value:      SetupGaugeValue(state),
		IngestTime: now,
	}
}

func sharedPreloadSetting(rows map[string][]Row) (string, bool) {
	for query, rs := range rows {
		if !strings.Contains(query, "pg_catalog.pg_settings") || strings.Contains(query, "pg_file_settings") {
			continue
		}
		for _, r := range rs {
			name, _ := r.Get("name")
			if name != "shared_preload_libraries" {
				continue
			}
			setting, _ := r.Get("setting")
			return setting, true
		}
	}
	return "", false
}

func setupSamples(preload string, probes []ProbeResult, now time.Time) []Sample {
	preloaded := LibraryPreloaded(preload)
	out := make([]Sample, 0, len(probes))
	for _, p := range probes {
		if p.Database == "" {
			continue
		}
		installed := false
		for _, ext := range p.Extensions {
			if ext == PGStatStatements {
				installed = true
				break
			}
		}
		state := ClassifyStatementsSetup(preloaded, installed)
		out = append(out, Sample{
			Metric: MetricStatementsSetup,
			Labels: map[string]string{
				"datname": p.Database,
				"state":   state,
			},
			Value:      SetupGaugeValue(state),
			IngestTime: now,
		})
	}
	return out
}
