// Phase 7's System Insights contract: the row type of
// GET /api/v1/insights/system (R8.2's route, R10.10's page).
//
// This file is the artifact three rulings name without writing. R5.3's ruling
// names it directly — "The DTO mirror R16.8 will pin -- `web/src/api/types.ts`
// when `internal/api/dto/system.go` lands -- carries the **fourteen family
// names**" (requirements.md:127) — and R10.10's ruling names the same file as
// the thing Phase 7 owes: "The DTO is Phase 7's ... until it lands,
// `web/src/components/ResourceLoadPanel.tsx:59-64` is the shipped precedent for
// the same hole: declare the type in the component from the requirement's own
// sentence, mark it the standing ask on A2, and move it to `web/src/api/types.ts`
// when the Go DTO does" (requirements.md:207). Two components are holding interim
// copies on the strength of that sentence — `SystemGroupView` at
// 1e24eb1:web/src/components/StatePanel.tsx:271 and the `MetricFamilyKey` union at
// web/src/pages/SystemInsights.tsx:133 — and both are marked as A2's to replace.
// This is the replacement; the TS side moves in the commit that follows.
//
// The route landed in the same commit as this file's first half, so the two halves
// of R16.8's pairing are one change: `api/openapi.yaml` now carries the `paths`
// entry at api/openapi.yaml:2507 and the schema above at api/openapi.yaml:6134.
// Splitting them is what the `RecommendationView` precedent was — its route is
// still planned (internal/api/dto/queries.go:702, schema at api/openapi.yaml:5018)
// — and R10.10's ruling says the page renders R10.12's unavailable state until the
// handler exists. It does now, so the four artifacts move as one change.
//
// # Why `group` is a `string` and not a named type
//
// The TS side gets a union (`MetricFamilyKey`, web/src/pages/SystemInsights.tsx:133),
// which is the strongest form available there: tsc rejects a string outside the
// union. Go has no union, and the obvious translation — `type MetricFamilyKey
// string` — is not available in this package for a reason specific to the
// OpenAPI generator. `parseGoPackage` (internal/api/openapi_schemas.go:131)
// records a `TypeSpec` in `structs` only when the type is an `*ast.StructType`,
// and in `aliases` only under `if ts.Assign.IsValid()` — the `type X = Y` form
// (internal/api/openapi_schemas.go:238). A defined type whose underlying type is
// `string` satisfies neither branch, so it is captured in neither map, and a
// field typed with it has no schema to reference. No file in this package
// declares one today (the two `type X string` declarations in internal/api are
// auth.go:53's `AuthMode` and auth.go:315's `RouteGroup`, outside the parsed
// `dto` directory), so there is no precedent here to copy — and the six existing
// dto files all spell enumerated string vocabularies as `string` plus a docblock
// that names the set. This file follows them.
//
// The vocabulary is therefore a const block, which the generator does not read at
// all (it walks `GenDecl` only for `token.TYPE`, so a `ConstDecl` is skipped) and
// which gives the Go side named, greppable values without touching the schema.
// `TestMetricFamilyVocabulary` (system_test.go) is the Go analogue of the TS
// union's exhaustiveness check: it asserts the const set and the table agree on
// exactly fourteen names, which is the class of bug A3's S151 filed.

package dto

import "sort"

// The fourteen metric-family names R5.3's ruling pins as the DTO's vocabulary:
// this row's four OS families (requirements.md:127 — "CPU, memory, disk,
// network") plus the ten DB families R5.2's ruling settles (requirements.md:126
// — `transactions`, `tuples`, `blocks`, `temp`, `deadlocks`, `backends`,
// `sizes`, `age`, `wal`, `checkpoints`, with "database sizes" normalised to
// `sizes`, "TXID and MXID age" to `age`, and "WAL volume and generation rate"
// to `wal`).
//
// These are the *family* names. R5.3's clause (2) keeps them separate from the
// page's navigation type — `MetricGroupKey` is eleven members (`os` plus the
// ten) and "is *not* that mirror", because `os` is a section over the four OS
// families and a union carrying `os` and `cpu` together "would let a tab be
// keyed `cpu` on a page that has no cpu tab". The API has no nav type: it
// returns rows keyed by family, which is why R5.1's CPU and Disk cards join on
// `cpu` and `disk` and not on `os` (clause (3), fixed in `82411bd`).
const (
	// The four OS families, R5.3 (requirements.md:127).
	FamilyCPU     = "cpu"
	FamilyMemory  = "memory"
	FamilyDisk    = "disk"
	FamilyNetwork = "network"

	// The ten DB families, R5.2 (requirements.md:126).
	FamilyTransactions = "transactions"
	FamilyTuples       = "tuples"
	FamilyBlocks       = "blocks"
	FamilyTemp         = "temp"
	FamilyDeadlocks    = "deadlocks"
	FamilyBackends     = "backends"
	FamilySizes        = "sizes"
	FamilyAge          = "age"
	FamilyWAL          = "wal"
	FamilyCheckpoints  = "checkpoints"
)

// MetricFamilies maps every family name to the requirement that names it, which
// is the Go mirror of the TS `METRIC_FAMILIES: Record<MetricFamilyKey, "R5.3" |
// "R5.2">` (web/src/pages/SystemInsights.tsx:149).
//
// The TS Record is a compile-time check — tsc fails if a family is missing from
// the table or extra to the union. Go has no equivalent, so the table here is
// the list and the TS Record is derived from it; system_test.go's
// TestMetricFamilyVocabulary is what stops the two halves of this file (the
// const block and this map) from drifting apart, which is the only way the Go
// side can be wrong without the compiler noticing.
var MetricFamilies = map[string]string{
	FamilyCPU:          "R5.3",
	FamilyMemory:       "R5.3",
	FamilyDisk:         "R5.3",
	FamilyNetwork:      "R5.3",
	FamilyTransactions: "R5.2",
	FamilyTuples:       "R5.2",
	FamilyBlocks:       "R5.2",
	FamilyTemp:         "R5.2",
	FamilyDeadlocks:    "R5.2",
	FamilyBackends:     "R5.2",
	FamilySizes:        "R5.2",
	FamilyAge:          "R5.2",
	FamilyWAL:          "R5.2",
	FamilyCheckpoints:  "R5.2",
}

// MetricFamilyNames returns the fourteen family names in sorted order, for
// callers that need the set as a slice (the handler's validation path, and the
// test that pins the count). Derived from MetricFamilies rather than written out
// a third time, so the map is the single source.
func MetricFamilyNames() []string {
	names := make([]string, 0, len(MetricFamilies))
	for name := range MetricFamilies {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// IsMetricFamily reports whether name is one of the fourteen. The handler uses
// it to answer `unknown metric family` on GET /api/v1/insights/system/{metric}
// rather than returning an empty series for a typo — R8.3's house rule that an
// unanswerable question says so instead of answering it with nothing.
func IsMetricFamily(name string) bool {
	_, ok := MetricFamilies[name]
	return ok
}

// SystemGroupView is one metric family's aggregate — one row of
// GET /api/v1/insights/system, and one tab's headline number on R10.10's page.
//
// The three fields are the three the requirements name, and they are the same
// three the interim at 1e24eb1:web/src/components/StatePanel.tsx:271 declares, so the
// TS move is a re-export rather than a rewrite:
//
//   - `group` is which family the row answers. R10.10's metric-group tabs are
//     rendered from this value, and it is the join key for R5.1's five summary
//     cards — `summaryCardValue` (web/src/pages/SystemInsights.tsx:283) resolves
//     each card with `system.data.find((v) => v.group === card.group)`, which is
//     why the field carries the family name and never the section name
//     (R5.3's clause (3)).
//   - `promql` is the query the number came from. R5.6's chart toolbar offers an
//     external link "built from the panel's PromQL", so the panel needs the
//     string itself, not only the value — the R8.3 pair (`/api/v1/metrics/{...}`)
//     takes a PromQL as input, and without this field the only way to build the
//     link is to re-derive a query the server already had.
//   - `value` is the aggregate. It is `*float64` because a family can have no
//     value: R5.3's degraded-with-a-note state ("Never render a blank chart
//     without saying why") has to be representable, and R8.3's ruling at 7cecc49
//     — the same one that made `QuerySeriesPoint.LockTimeSeconds` a pointer
//     (internal/api/dto/series.go:96) — is that the wire says "no value" with
//     `null`, not with a sentinel number. No `omitempty`: omitting the key and
//     sending `null` are different statements, and the nullable one is the one
//     the requirement asks for.
//
// The row carries no `namespace`/`cluster` pair, unlike every other R8.2 list
// row. The route is scoped to one cluster by its query parameters, so the pair
// would be a copy of the request; R5.7's compare-up-to-5 needs per-instance
// identity and that lives in the `{metric}` route's series points, not here.
type SystemGroupView struct {
	Group  string   `json:"group"`
	PromQL string   `json:"promql"`
	Value  *float64 `json:"value"`
}
