# Phase 3 — `pg_stat_statements` collector, normalizer, query store, top-N API, rollups

## Status

✅ Done (A5). The store, the normalizer and every read path shipped; the
`pg_stat_statements` collector and the R9.5/R9.5b metrics family have since shipped too —
[deviations.md](../deviations.md) §5-D18 is closed.

## Owners

A5. `internal/store/**` and `internal/query/**`.

## Task breakdown

§3.11 carries no task table; Phase 3's WBS row in the [README](../README.md) is the task list.

## Validation entry (R14.2)

Full text at `1b11199:IMPLEMENTATION.md` §3.11; the short version:

- **Scope** — every `.go` file in `internal/store` was read in full across four review rounds, and (`A3's S345`: `git ls-files internal/store` is 31 files and the table at :52-66 has 15 rows — `events.go`, `latency.go`, `perquery.go`, `pertag.go`, `query_plans.go`, `queryid.go`, `system_series.go` and their tests are unrowed, and `perquery.go`/`pertag.go` are the artifacts this file's own R9.5 (:89) and R9.6 rows name as shipped. The entry overstates its coverage by roughly half the package.)
  each round's output is the ledger rows it filed; the file table below is checkable against
  `docs/reviews/finding-index.md` because every row names a file and a line range.
  `internal/query/normalizer.go` and its test were reviewed in the Phase 1a round (`65ed2ee`) and are
  not re-opened here; R3.5's fixture-corpus clause belongs to R16.1 and is tracked in
  [phase-1.md](phase-1.md).
- **Commands run, in one call, at `ab13ca4`** — `python3 scripts/check-parity-matrix.py
  requirements.md` → `rc=0` (`mismatches: 0`, `citations: 207 distinct ids across 186 files · 0 not
  defined by §4`, `status cells: 77 requirement rows · 0 non-canonical`, `phase cells: 12 §3 phase
  rows · 0 malformed · 5 §1 phase rows · 0 disagreeing with §3`, `markdown links: 73 checked · 0
  broken`). A5's own run of `gofmt -l` (empty), `go build ./...`, `go vet ./internal/store/` and
  `go test -count=1 ./internal/store/` is quoted in their report for the same commit and is the
  source for the Go-side result; this entry does not re-run the Go toolchain over a tree A5 owns.
- **Gap 1 — closed.** Phase 3's scope line names the `pg_stat_statements` collector first, and the
  rev this entry was measured at is where it had no file: it shipped at `76b0f56` as
  `internal/collector/statements.go`, which is what the R3.1 row below now records. The store's write
  path (`internal/store/sink.go`'s `Publish`) was complete and tested against fixtures at that rev.
- **Gap 2 — R9.5 / R9.5b's per-query metrics family is not emitted.** The catalogue documents it
  (`internal/api/promql_catalogue.go` carries the R9.5b fingerprint label) but the exposition at
  `0cced62:internal/api/server.go:762` writes `metricsBody()`: a metric in docs with no code, which is
  R14.7's inverse. Closed since for the body and the composer — the body is
  `internal/store/perquery.go` (`3418da3`) and the composer is `internal/metrics/metrics.go`
  (`c8f2024`) — and the inverse no longer holds for the running binary: the bundle's per-query
  family is passed to `metrics.New` from `cmd/pgsi` (`c5c3665`), the half this bullet calls in flight.
- **Why ⚠️ and not 🔄** — the store, the normalizer and every read path R3.2–R3.8 name are done and
  reviewed, and the two gaps are the phase's scope line's first and fifth clauses; neither is fixable
  inside Phase 3 without reopening Phase 2's collector set, which is why they are deviations and not
  work-in-progress.

| File | Round that read it | Findings filed | Last commit touching it |
|---|---|---|---|
| `internal/store/schema.go` | the `8a86b8d` round | A3's S26, A3's S33-class | `adea4fd` (`A3's S386`: all 15 rows in this table name a commit that `git log -1 --format=%h <path>` contradicts at HEAD — the column is a snapshot, not a live reference, and nothing marks it as one.)|
| `internal/store/store.go` | the `8a86b8d` round | A3's S35 | `8a86b8d` |
| `internal/store/statements.go` | the `8a86b8d` round, re-read at the A3's S43 fix | A3's S43 | `6623812` |
| `internal/store/detail.go` | the `8a86b8d` round | A3's S35's read-path half | `adea4fd` |
| `internal/store/statements_test.go` | the `cd861fb` round | — | `adea4fd` |
| `internal/store/topn_test.go` | the `cd861fb` round, re-read at the A3's S49 fix | — | `ab13ca4` |
| `internal/store/detail_test.go` | the `764ce20` round | A3's S42, A3's S43, A3's S44 | `6623812` |
| `internal/store/series.go` | this round | — (clean) | `6e713ef` |
| `internal/store/series_test.go` | this round | — (clean) | `6405120` |
| `internal/store/rollups.go` | this round | A3's S45 | `ab13ca4` |
| `internal/store/rollups_test.go` | this round (the tests A3's S45 asked for, filed as A3's S29) | — | `e0fc76c` |
| `internal/store/retention.go` | this round | A3's S46 | `ab13ca4` |
| `internal/store/sink.go` | this round | A3's S47, A3's S48 | `ab13ca4` |
| `internal/store/topn.go` | this round | A3's S49 | `ab13ca4` |
| `internal/store/store_test.go` | this round | — (clean) | `ed6f96d` |

## Requirement → file → status (R14.8)

R8.2, R8.4 and R8.5 are Phase 3 ids that Phase 5 owns the implementation of; they are
cross-referenced to [phase-5.md](phase-5.md) rather than re-implemented here, because a second row
for one requirement is how a requirement gets two contradictory statuses (R14.9).

| Req | File | Status |
|---|---|---|
| R3.1 | `internal/collector/settings.go` (`extensionSamples`, `a83612b:internal/collector/settings.go:288-298`), `cmd/pgsi/config.go`, `internal/api/queries.go`, `internal/api/dto/queries.go` (A1, `a83612b` — `ExtensionPresenceView` and `QueriesResponse`; A2 swapped the `Envelope[QueryView]` alias to `QueriesResponse` at `ffc2b47`, so the type now has its fetcher) | **implemented** — the `pg_extension` metric surface R3.1's S2 detection feeds exists and every wiring half this cell named as remaining is in. The collector shipped at `76b0f56` with `internal/collector/statements.go`; the `collector.Registry` the cell said was never constructed is `cmd/pgsi/main.go:1353` (`newRegistry`, A1 `9e6572a`) and is called at `cmd/pgsi/main.go:729`, so collectors run in the binary; the database target the cell said `SQLConfig` lacked is `internal/collector/sql.go:182` (`Database string`, A1 `6e88618`), which fans the `pg_extension` probe out per connectable database; and the route serves the swapped alias from `ffc2b47`. The cell's earlier "no collector of any kind runs in the binary" and "three fields today … none of them a database" were both stale by five days of commits — the same class as the `6cddd66` correction, caught late (`A3's S385`: the two `cmd/pgsi/main.go` cites drift — the `newRegistry` declaration at `cmd/pgsi/main.go:1353` is `cmd/pgsi/main.go:1365` and the `newRegistry` call site at `cmd/pgsi/main.go:729` is `cmd/pgsi/main.go:733` at HEAD.)|
| R3.2 | `internal/store/topn.go`, `internal/store/topn_test.go`, `internal/api/queries.go` (`51c5bbd`) | **implemented** — the store side and the route; the column set is the R3.2 per-query set, sourced from `query_rollup` |
| R3.3 | `internal/store/statements.go`, `internal/store/statements_test.go` | **implemented** — snapshot deltas and the counter-reset path; `internal/store/statements_test.go:546-549` pins the `plan_change` hash chain |
| R3.4 | `internal/query/normalizer.go`, `internal/store/schema.go` (the `query` table, keyed on `fingerprint` alone) | **implemented** |
| R3.5 | `internal/query/normalizer.go`, `internal/query/normalizer_test.go` | **implemented** — literals → `$1`; R16.1's fixture-corpus clause is Phase 7's and is rowed in §3.8 |
| R3.6 | `internal/store/store.go:577` (`firstSeenText`), `1b11199:internal/store/schema.go:78` | **implemented** — the cap is enforced on write and the capped column is separate from the raw one |
| R3.7 | `internal/store/rollups.go`, `internal/store/rollups_test.go` | **implemented** — four kinds; S45's kind-scoped `digest()` landed at `ab13ca4` and `validate()` now rejects fields the kind does not own |
| R3.8 | `internal/store/detail.go`, `internal/store/detail_test.go` (`6623812`) | **implemented** |
| R3.13 | `internal/store/store.go:179-183` (`RecordClientAddress`), `internal/store/store.go:151-208` (`ApplicationTagSource`, `ValidApplicationTagSource`), `internal/store/store.go:254` (`filterRows`), `1b11199:internal/store/schema.go:371` | **implemented** — both halves now gate writes. `Config.filterRows` (store.go:220) drops `kind='client_address'` rows unless `RecordClientAddress`, and the `application` row unless `ApplicationTagSource` is `off`; `ValidApplicationTagSource` (:202) enumerates the three `--application-tag-source` values R3.12's two tag sources make necessary, and `Open` (:289) rejects anything outside them rather than letting `withDefaults` rewrite an unspellable value to the default. The `--record-client-address` half previously stored the field without any code reading it, so the row's "gates `kind='client_address'` rows" described an intent; `filterRows` is the gate. Tests: `TestR313WriteGate` (rollups_test.go:675), `TestApplicationTagSourceGate` (store_test.go:316) |
| R3.14 | `internal/store/retention.go`, `internal/api/dto/queries.go:274` | **implemented** — S46's windowed orphan-query pass landed at `ab13ca4`; the week-over-week answer is the dto's plan-change correlation (`A3's S385`: `internal/api/dto/queries.go:274` is inside `ExtensionPresenceView`'s docblock; the plan-change correlation this row names is `PlanChangeView` at `internal/api/dto/queries.go:578`.)|
| R8.2 | see §3.7 | **in-progress** — cross-referenced, not re-implemented |
| R8.4 | see §3.7 | **validated** — cross-referenced, not re-implemented |
| R8.5 | see §3.7 | **validated** — cross-referenced, not re-implemented |
| R9.5 | `internal/api/promql_catalogue.go`, `internal/store/perquery.go` (A5, `3418da3`), `internal/metrics/metrics.go` (A2, `c8f2024`) | **implemented** — the blocker chain this cell carried is closed end to end, so the word for the requirement is no longer `blocked`. The collector shipped at `76b0f56` with `internal/collector/statements.go:703` (`samplesFor`) minting the samples; the driver decision this cell named as the remaining gate was ruled into R13.10 (`c8e54e2`) and implemented at `9e6572a`, which registers the seven SQL collectors beside the pooler — the "registers the pooler only" clause was stale from the moment `9e6572a` landed (A3's S65 fixed the code; A3's S72 rows the cell); `internal/store/perquery.go` (`3418da3`) renders the four S25 members as four HELP/TYPE families from `query_source`, the §5-D18 source rule, with `query_rollup` excluded because a sum over a windowed rollup falls as its oldest buckets evict and a `_total` counter that decreases is a reset to every reader; and `internal/metrics/metrics.go` (`c8f2024`) composes it into the hub through the `PerQueryFamily` interface at `internal/metrics/metrics.go:139`. The caller gap the cell carried is closed (the coordinator's ruling, drafted by A5 and qualified here so every number is a resolvable cite rather than a bare one): `cmd/pgsi/main.go:873` assigns `cfg.PerQueryMetrics = bundle.perQuery` (`c5c3665:cmd/pgsi/main.go:570`, the commit that added it), and the two addresses the earlier wording named moved with it -- the `api.Config` literal is `cmd/pgsi/main.go:616` (was `d221e4f:cmd/pgsi/main.go:362`) and the hub call is `7c5000d:internal/api/server.go:772` (was internal/api/server.go:531-534). The `--discover=false` branch, which leaves `bundle.perQuery` nil, is a designed configuration mode and not a remaining gap: `7c5000d:internal/api/server.go:333` documents the typed-nil pass-through (`cfg.PerQueryMetrics = (*store.Store)(nil)`) as the shape when there is no store to render from, and `internal/store/perquery.go`'s nil-receiver guard returns `(, nil)` -- a nil source renders the family absent, which is the hub's rule for every optional source. A5's report called three of the four hub values nil at runtime; A2 measured two of them not to be — `cfg.Metrics` is assigned at `cmd/pgsi/main.go:852` and `cfg.HTTPMetrics` is defaulted inside `New` at `7c5000d:internal/api/server.go:462-463`, so the HTTP family renders — and the cell names one nil. The store family's absence is a separate gap, owned by 1b11199:IMPLEMENTATION.md:710. **Ruled on A1's question, revised twice:** the cell had kept `blocked` because `STATUS_ENUM` (`8cc7a8b:scripts/check-parity-matrix.py:842`) has no "partially unblocked" and a registry closes a blocker without emitting a family; it moved to `in-progress` once the family was emitted, and the caller-gap ruling above moves it to `implemented` -- the enum's own vocabulary both times, nothing invented. R9.5b's "same cause" resolves here **A3's S167 (fixed here 2026-11-26):** nine of this cell's eleven anchored cites resolved at `d221e4f` to lines saying something else; seven are retargeted above, and the two `(was …)` cites it carried (`d221e4f:cmd/pgsi/main.go:362`, internal/api/server.go:531-534) are quoted rather than moved because they match no rev of their files in `git log` (25 main.go revs and 23 server.go revs scanned, zero matches) -- they were never measured. The bare `:127` is now pathed: `8cc7a8b:scripts/check-parity-matrix.py:481` makes a bare `:N` inherit the line's first anchored path, so `:127` was always checked as `internal/collector/statements.go:127` and the `internal/metrics/metrics.go:139` line it meant was never checked. (`A3's S385`: `internal/metrics/metrics.go:139` is `internal/metrics/metrics.go:177` and `cmd/pgsi/main.go:873` is `cmd/pgsi/main.go:877` at HEAD.)|
| R9.5b | `internal/api/promql_catalogue.go`, `internal/api/dto/queries.go`, `internal/api/dto/series.go` | **implemented** — A3's S167: the cause this cell named was `6cddd66:internal/api/server.go:416`, which at `d221e4f` is a docblock line about `cfg.Metrics`; the argument the family needs is `d745904:internal/api/server.go:340` (`PerQueryMetrics metrics.PerQueryFamily`, added by `61461fa`) and it reaches the hub at `d745904:internal/api/server.go:773` (`metrics.WithPerQuery(s.cfg.PerQueryMetrics)`), so the shared cause R9.5's cell closed end to end now has a matching word on this side. The family exists (`3418da3`, `c8f2024`) and carries the fingerprint label, so the sentence "there is no family to carry it" is stale, and the label's own correctness in the catalogue and the dtos is unchanged |
