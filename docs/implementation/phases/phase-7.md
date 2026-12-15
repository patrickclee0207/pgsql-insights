# Phase 7 — System Insights: OS + DB families, summary cards, compare-5, PNG/CSV export + log source

## Status

🔄 In progress. Both of R8.2's system routes are registered. `0cced62` landed the aggregate —
`internal/api/system.go`, `internal/api/dto/system.go`, `testdata/api/system.json` and that
route's move into `api/openapi.yaml`'s `paths` — and `d72e464` the `{metric}` sibling. `50e25ac`
landed task 6, `internal/api/system_source.go` and its test: R5.3's S7 → `metrics.k8s.io` →
degraded-with-a-note source, written to replace the `emptySystemSource`; `f950e0c` mounted it, so
`f950e0c:cmd/pgsi/main.go:616` now assigns both `System` and `SystemMetric` (A3's S236, fixed there by an A1 commit the row had assigned to A2; its two stale docblocks are A3's S245).

Reviewed at `0cced62`, at `7c5000d` for task 8, at `50e25ac` + `b7397e4` for task 6, and at `f950e0c` for the mount. The
entries below are R14.2's artifacts and A3 wrote all three; the page half is A4's and stays open. No
deviation rows in [deviations.md](../deviations.md) carry phase `7`.

## Owners

A2 (sonnet). This commit is the Coordinator executing A2's charter while the slot is
vacated (roster §3); the page half stays A4's.

## Task breakdown

| # | Task | Req | File(s) | Status |
|---|---|---|---|---|
| 1 | `GET /api/v1/insights/system` — handler, query spec, sort keys, paging | R8.2 | `internal/api/system.go`, `internal/api/server.go` | done |
| 2 | The fourteen-family vocabulary and the response DTO | R5.2, R5.3 | `internal/api/dto/system.go`, `internal/api/dto/system_test.go` | done |
| 3 | The endpoint's JSON fixture and its byte check | R16.8 | `testdata/api/system.json` | done |
| 4 | The route's `paths` entry, its schema entry, and its removal from the planned list | R8.1b, R14.7 | `api/openapi.yaml`, `internal/api/openapi_annotations.go`, `api/x-planned-paths.yaml` | done |
| 5 | The `{metric}` sibling route — one family's series | R8.2, R5.7 | `internal/api/system_metric.go`, `internal/api/dto/system_series.go`, `internal/api/dto/system_series_test.go`, `testdata/api/system-metric.json` | done |
| 6 | The metrics source: S7, then `metrics.k8s.io`, then degraded-with-a-note | R5.3 | `internal/api/system_source.go`, `internal/api/system_source_test.go` | done |
| 7 | The page: metric-group tabs, summary cards, chart toolbar, compare-5, PNG/CSV | R5.1, R5.5, R5.6, R10.10 | `web/src/pages/SystemInsights.tsx` (A4's) | in progress |
| 8 | Log-source ingestion behind `--log-source=off\|pods-log` | R5.10 | `internal/collector/logs.go`, `internal/collector/logs_test.go`, `cmd/pgsi/main.go`, `cmd/pgsi/config.go`, `cmd/pgsi/targets.go`, `cmd/pgsi/main_test.go`, `cmd/pgsi/targets_test.go`, `cmd/pgsi/activity_source.go`, `cmd/pgsi/activity_source_test.go`, `cmd/pgsi/budget_test.go`, `internal/collector/naming.go`, `internal/collector/naming_test.go` | done |
| 9 | 30-day retention and 1-minute refresh for the system series | R5.8 | `internal/store/system_series.go`, `internal/store/system_series_test.go`, `internal/store/schema.go`, `internal/store/store.go`, `internal/store/retention.go` | done |

## Requirement → file → status (R14.8)

The eleven ids the §7.2 row at `requirements.md:414` claims — R5.1–R5.8, R5.10, R9.7,
R10.10 — rowed once each. R5.2 now reads `validated`: that is the reviewer's word, and the
evidence behind it is the DTO's ten DB families (`internal/api/dto/system.go:100`) checked
row-by-row against `testdata/api/system.json` and both checked against the route that serves
them. The three `in-progress` cells cannot read `validated` while their page halves are open,
and R9.7's cell stays `implemented` for the reason in its own row and in A3's S230 — the file
it cites publishes a different set of metric names than the fixture it cites beside it.

| Req | Requirement (abridged) | File(s) | Status |
|---|---|---|---|
| R5.1 | Cloud SQL's summary-card set per cluster: CPU P99\|P50, peak connections, TXID utilization, disk utilization, log errors | `internal/api/system.go:83` serves the aggregate the cards read; the cards themselves are R10.10's page half | **in-progress** |
| R5.2 | The ten DB metric families: transactions, tuples, blocks, temp, deadlocks, backends, sizes, age, WAL, checkpoints | `internal/api/dto/system.go:100`, `testdata/api/system.json` | **validated** |
| R5.3 | The four OS families (CPU, memory, disk, network) with S7 → `metrics.k8s.io` → degraded-with-a-note sourcing, and never a blank chart without a reason | `internal/api/dto/system.go:100` names the four; `internal/api/system_source.go:103`'s `SystemOSQueries` carries their PromQL and `internal/api/system_source.go:206`'s `Tier` picks the source, so the API half is written and only R10.10's page half keeps this row open | **in-progress** |
| R5.4 | Database-count guard: Cloud SQL's 500-database collapse and its 50-database `tuple_size` floor, adopted as configurable limits | a page and store rule; the route carries no threshold — `internal/api/system.go:112`'s `SystemQuery` is the shared `ListQuery` | **not-started** |
| R5.5 | Degenerate paths: an empty replication section on single-instance clusters, topology from S4's `replicationInfo[]` | page half, `web/src/pages/SystemInsights.tsx` — the `ReplicationSection` card and the `replicationView` / `ReplicationRow` / `ReplicationInfoEntry` set beside it, mounted between R5.1's cards and R5.2's tabs where R10.5 puts them. The card renders for all three shapes the fixture offers: the single-instance cluster R5.5's sentence names gets an empty table with the sentence that says why empty is correct there, a multi-instance cluster gets its pods primary-first with an unassigned role rendered as the null glyph, and a cluster with no instances at all gets its own layout rather than R10.13's blank box. The second clause's source is what keeps the row open: S4's `replicationInfo[]` has no DTO yet, so the array is an optional prop the page does not pass and `ReplicationInfoEntry` is the interim type the component's own docblock marks A2's standing ask — the topology renders from S1's instance list and names the missing source instead of inventing one | **in-progress** |
| R5.6 | Chart toolbar parity: drag-to-zoom, Download PNG, Download CSV, and the Prometheus/Grafana deep link built from the panel's PromQL | `web/src/components/ChartToolbar.tsx` (new) and `web/src/components/ChartToolbar.test.tsx`, mounted per chart by `web/src/pages/SystemInsights.tsx`'s `GroupChart` — the four controls in one component, the link built from the row's `promql` as R10.10's ruling prescribes. It cannot read `implemented` yet on the strength of the page it sits on: no plot is mounted there, so the image PNG would export and the rows CSV would write both exist only as the component's own inputs (an injected exporter, a `CsvTable`), and the page renders the two controls disabled with their reasons in their `title`s | **in-progress** |
| R5.7 | Compare up to 5 instances on one chart, on the R9.3 label contract | `internal/api/dto/system_series.go:112` carries the base set on every series; the chart that consumes it is R10.10's page half | **in-progress** |
| R5.8 | 30 days of system metrics retained and served, with a 1-minute auto-refresh | `internal/store/system_series.go:223` (`PutSystemSeries`) and `internal/store/system_series_test.go` (the fixture round-trip); `internal/store/schema.go:556` (`system_series`) and `internal/store/schema.go:597` (`system_sample`) are the two tables it writes; `internal/store/store.go:111` (`DefaultSystemRetention`) and `internal/store/store.go:123` (`SystemRefreshInterval`) are the requirement's two numbers; `internal/store/retention.go:243` is the pass that enforces the first | **implemented** |
| R5.10 | Log-source ingestion behind `--log-source=off\|pods-log` (default off), feeding R5.1's Log errors card | `internal/collector/logs.go` (S10: `ParseLogSource`, the severity parser, `LogsCollector`), `internal/collector/logs_test.go`, and the flag/target wiring in `cmd/pgsi/main.go`, `cmd/pgsi/config.go`, `cmd/pgsi/targets.go` — the card's numeric value has no route yet (A2's half) and the R5.9 timeline half is gated on an `EventClass` ruling | **in-progress** |
| R9.7 | Export the system family: the full R5.2 set plus parsed `cnpg_*` values re-exported under `pgsi_` | `internal/api/promql_catalogue.go:230` publishes the family under `pgsi_db_*` names (`pgsi_db_xact_commit_total` at `internal/api/promql_catalogue.go:231`); the fixture quotes `pgsi_xact_commit` at `testdata/api/system.json:60` — none of the thirteen `pgsi_*` names its `promql` column uses is in that table, A3's S230 | **implemented** — (`A3's S371`: the fixture moved and the row still describes the pre-fix one — `testdata/api/system.json:60` now reads `sum(rate(pgsi_db_xact_commit_total[5m])) + sum(rate(pgsi_db_xact_rollback_total[5m]))`, the catalogue's spelling, landed in `7585e29`; `A3's S230` is `fixed`.)|
| R10.10 | The System Insights page: metric-group tabs with R5.6's toolbar per chart, rendering from R8.2's two routes and not from R8.3's | `web/src/pages/SystemInsights.tsx` (A4's), plus this commit's `web/src/api/fixtures.ts:183`; R5.6's per-chart toolbar is `web/src/components/ChartToolbar.tsx` now, rendered once per metric group by the page's `GroupChart` | **in-progress** |

## Validation entry (R14.2)

- **Scope, stated as a file list rather than as "Phase 7 reviewed."** The commit under review is
  `0cced62` — 22 files, 1409 insertions, 47 deletions. Seven of the 22 are the phase's Go and
  fixture half: `internal/api/system.go` (238 lines, new), `internal/api/system_test.go` (618,
  new), `internal/api/dto/system.go` (7 changed), `internal/api/dto/system_test.go` (55/5),
  `testdata/api/system.json` (79, new), `internal/api/openapi_annotations.go` (171/1) and
  `internal/api/server.go` (16/1). Two more are A4's and were read only as far as R16.8's
  pairing reaches: `web/src/api/fixtures.ts` (10 added) and `web/e2e/fleet.spec.ts` (1/1). The
  remaining thirteen are the documents R14.7 pairs with a route — `api/openapi.yaml`,
  `api/x-planned-paths.yaml`, `IMPLEMENTATION.md`, `docs/implementation/README.md`,
  `docs/implementation/deviations.md`, `docs/reviews/finding-index.md` and the five
  `docs/implementation/phases/` files — which are in this phase's scope because a route commit
  that leaves them stale is the defect class R14.7 exists to catch, not because A2 owns them.
- **What was checked, and with which instrument.** The gate, run in a detached worktree at the
  rev: `bash scripts/check-parity-matrix.sh` → `rc=0`, with `path citations: 2493 resolved · 0
  wrong · 0 unresolvable · 0 ambiguous · 4 exempt` and `non-md path citations (report-only):
  842 checked · 0 wrong`. The fourteen-family vocabulary: `internal/api/dto/system.go:100`'s
  `MetricFamilies` map holds exactly four OS keys (R5.3's) and ten DB keys (R5.2's), and the
  fixture's fourteen rows carry the same fourteen groups. The route's sort contract:
  `internal/api/system.go:103`'s `systemListQuerySpec` whitelists `group`, `promql`, `value`
  with `group` as the default, and `internal/api/openapi_annotations.go:2706` cites that range
  (`internal/api/system.go:99-106`) for the same claim — the range covers the declaration at
  `internal/api/system.go:103`, so the cite covers what the annotation asserts. The nullable-sort
  fix: `internal/api/system.go:134`'s `sortableNullableFloat` returns a single space for a nil
  reading, and the claim in its docblock — that `|` (0x7C) sorts above every digit, so the empty
  string made a missing reading sort *last* ascending — is arithmetically right (0x20 < 0x2D <
  0x30-0x39 < 0x7C), and `internal/api/system_test.go:421` pins it. The three finding-index
  retargets the commit carried, checked by diffing the three rows against `1c9eb99` and reading
  each new target rather than by arithmetic: S77's `1c9eb99:internal/api/server.go:507-510` is
  `0cced62:internal/api/server.go:515-518`, S157's `1c9eb99:internal/api/server.go:747` is
  `0cced62:internal/api/server.go:762`, S179's `1c9eb99:api/openapi.yaml:4571` is
  `0cced62:api/openapi.yaml:4698` — every pair byte-identical, so the numbers moved and the text
  did not. S77's and S179's *graded* cells are revved (`1b11199:IMPLEMENTATION.md:857`,
  `requirements.md:192`) and S157's carries `this review`, so the first two are graded at the rev
  their rows name and only the third at HEAD — retargeting a frozen row's cite is the move the
  file's own preamble warns against, and here it is the row's *body* prose that moved, not its
  graded cells.
- **Findings.** Three, in A3's S230 (R9.7's row cites a catalogue that publishes a different
  name set than the fixture beside it — the R5.6 deep link built from the DTO's `promql` field
  points at metrics R9.7 does not export), A3's S231 (the commit reflowed `finding-index.md` and
  `IMPLEMENTATION.md` and updated 25 cites while leaving 129 unrevved cites in those files and
  their siblings pointing at lines that no longer hold what they claim), and A3's S232
  (`docs/reviews/finding-index.md:21`'s prose row count, which the file itself declares and no
  tier checks). All three are the review slot's own artifacts, not A2's code; the phase's code
  produced no finding beyond S230.
- **Open set.** R5.1's card set, R5.5–R5.8 and R10.10's page half — every
  one of them gated on A4's page or on the `{metric}` sibling route's series DTO (task 5). The
  R5.3 tier logic was open for a narrower reason — `internal/api/system.go:177` declared
  `SystemSource` with only `emptySystemSource` — and the source the requirement describes is
  `internal/api/system_source.go` now, so the chain has an implementation to review.

| File | Round that read it | Findings filed | Last commit touching it |
|---|---|---|---|
| `IMPLEMENTATION.md` | this review | S231 | `0cced62` |
| `api/openapi.yaml` | this review | — | `0cced62` |
| `api/x-planned-paths.yaml` | this review | — | `0cced62` |
| `docs/implementation/README.md` | this review | — | `0cced62` |
| `docs/implementation/deviations.md` | this review | S231 | `0cced62` |
| `docs/implementation/phases/phase-3.md` | this review | — | `0cced62` |
| `docs/implementation/phases/phase-5.md` | this review | — | `0cced62` |
| `docs/implementation/phases/phase-6.md` | this review | — | `0cced62` |
| `docs/implementation/phases/phase-7.md` | this review | S230 | `0cced62` |
| `docs/implementation/phases/phase-8.md` | this review | — | `0cced62` |
| `docs/reviews/finding-index.md` | this review | S231, S232 | `0cced62` |
| `internal/api/dto/system.go` | this review | — | `0cced62` |
| `internal/api/dto/system_test.go` | this review | — | `0cced62` |
| `internal/api/openapi_annotations.go` | this review | — | `0cced62` |
| `internal/api/openapi_gen_test.go` | this review | — | `0cced62` |
| `internal/api/promql_catalogue.go` | this review | S230 | `02381ba` |
| `internal/api/queries.go` | this review | — | `0cced62` |
| `internal/api/server.go` | this review | — | `0cced62` |
| `internal/api/system.go` | this review | — | `0cced62` |
| `internal/api/system_test.go` | this review | — | `0cced62` |
| `testdata/api/system.json` | this review | S230 | `0cced62` |
| `web/e2e/fleet.spec.ts` | this review | — | `0cced62` |
| `web/src/api/fixtures.ts` | this review | — | `0cced62` |

### Validation entry (R14.2) — task 8, `7c5000d` (R5.10, the S10 pod-log collector)

- **Scope, as a file list.** The commit under review is `7c5000d` — 24 files, 1583 insertions,
  76 deletions. Twelve are code: `internal/collector/logs.go` (532 lines, new) and
  `internal/collector/logs_test.go` (874, new) are the collector and its test;
  `internal/collector/naming.go:721` adds the `log_errors` export row and
  `internal/collector/naming_test.go:186` moves `wantDotless` 51→52 with it;
  `cmd/pgsi/main.go:193` adds the field, `cmd/pgsi/main.go:469` the flag and
  `cmd/pgsi/main.go:1361` the `newRegistry` parameter; `cmd/pgsi/config.go:221` rows the flag in
  the settings table; `cmd/pgsi/targets.go:100` takes the value in `collectTargets` and
  `cmd/pgsi/targets.go:326`'s `podLogsURL` builds the S10 address;
  `cmd/pgsi/activity_source.go:206`'s `targetResolver` threads the same set. The remaining four
  — `cmd/pgsi/main_test.go`, `cmd/pgsi/targets_test.go`, `cmd/pgsi/activity_source_test.go`,
  `cmd/pgsi/budget_test.go` — are call-site updates. The other twelve files are .md:
  `requirements.md`, `IMPLEMENTATION.md`, `docs/implementation/README.md`,
  `docs/implementation/deviations.md`, `docs/reviews/finding-index.md` and six
  `docs/implementation/phases/` pages, in scope because R14.7 pairs a route or source commit
  with its documents and a stale doc is the defect that rule exists to catch.
- **What was checked, and with which instrument.** The gate, in a detached worktree at the rev:
  `bash scripts/check-parity-matrix.sh` → `rc=0`, `path citations: 2553 resolved · 0 wrong · 0
  unresolvable (reported, not failed) · 0 ambiguous (failed) · 4 exempt` and `non-md path
  citations (report-only): 967 checked · 0 wrong · 0 ambiguous · 72 unresolvable`. Against the
  requirement at `requirements.md:134`: the flag's value set is `off|pods-log` with `off` the
  default, which is what `cmd/pgsi/main.go:469` registers and `internal/collector/logs.go:113`'s
  `ParseLogSource` accepts; the collector is registered only when the flag selects `pods-log`, so
  the requirement's "renders `not configured` rather than `0`" half is satisfied by absence rather
  than by a sentinel value; `internal/collector/logs.go:465`'s `Collect` emits one `Sample` and
  `internal/collector/logs.go:531` sets `Events: nil`, which is the half that needed a ruling.
  The severity boundary at `internal/collector/logs.go:216` was checked line by line against the
  Postgres severity vocabulary, and the export name against `internal/collector/naming.go:721`.
- **Findings.** Three, all in this slot's own artifacts rather than in A1's code: A3's S233 (the
  commit's `Blast radius:` paragraph counts 12 files for a diff `git show --stat` reports as 24,
  and the tier that enforces the paragraph grades its presence and not its number), A3's S234
  (S231's fix at `docs/reviews/finding-index.md:344` cleared 82 cites and left 60 more in the
  same four files, because it revved cites per-line instead of revving the files), and A3's S235
  (`internal/collector/sink_test.go:419` cites `requirements.md:348` for the R5.9 ruling; that
  line is now the §3.2 Retention row, and the ruling is at `requirements.md:133`). A1's code
  produced no finding beyond those three.
- **Rulings written into the spec by this review.** Two, both asked by the commit and both filed
  as prose in the rows they govern rather than in a reply: the sixth `EventClass` in the R5.9 row
  at `requirements.md:133` (ruled: the enum gains `EventLogError`, five → six in the commit that
  adds it, which is the change `internal/collector/sink_test.go:418` says it is waiting for), and
  the severity vocabulary in the R5.10 row at `requirements.md:134` (ruled: error, fatal and
  panic count; warning, notice, info, log and debug do not). One question stays open and is
  named in the R5.10 row itself: the window the card counts over, which is A1's to answer.
- **Open set for task 8.** The card's numeric value has no route yet — that is A2's half of R5.1,
  and the row at `requirements.md:133`'s timeline half is now unblocked by the `EventClass`
  ruling but not yet built. The counting window is open as above.

### Validation entry (R14.2) — task 6, `50e25ac` (+ `b7397e4`)

- **Scope, as a file list.** The commit under review is `50e25ac` — 5 files, 1444 insertions,
  10 deletions. Two are code: `internal/api/system_source.go` (656 lines at `50e25ac`, 662 at `5cd110e`) and
  `internal/api/system_source_test.go` (778 at `50e25ac`, 1191 at `5cd110e`). The other three are the documents R14.7 pairs
  with a source commit — `IMPLEMENTATION.md` (2 lines), `docs/implementation/README.md` (2) and
  this page (16). `b7397e4` is reviewed alongside it: 1 file, 2 insertions, 2 deletions, a
  `gofmt` reformat of `internal/api/system_metric.go`.
- **What was checked, and with which instrument.** The gate, in a detached worktree at each rev.
  At `50e25ac`: `bash scripts/check-parity-matrix.sh` → `rc=0`, with `citations: 208 distinct ids
  across 306 files · 0 not defined by §4 · 0 orphan exemptions`, `path citations: 2537 resolved ·
  0 wrong · 0 unresolvable (reported, not failed) · 0 ambiguous (failed) · 4 exempt · 0 orphan
  exemptions`, `non-md path citations (report-only): 843 checked · 3 wrong · 0 ambiguous · 0
  unresolvable`, and `finding ids: 227 in docs/reviews/finding-index.md · 131 cited across 62
  files · 0 cites with no row · 96 rows never cited`. At `b7397e4`: `rc=0`, with `path citations:
  2542 resolved · 0 wrong` and the same 843-checked/3-wrong non-md counts and the same 227-id
  finding table as `8df1dea`. Against the requirement at `requirements.md:127`: the three tiers
  are the three R5.3 names in the order it gives them — `internal/api/system_source.go:206`'s
  `Tier` returns `TierPrometheus` when a Prometheus URL is configured, `systemFromMetricsAPI`
  (`internal/api/system_source.go:594`) is the `metrics.k8s.io` tier, and `systemDegraded`
  (`internal/api/system_source.go:250`) is the third, which is the half that answers R5.3's
  "Never render a blank chart without saying why": every degraded row carries a `PromQL` and a
  null `Value` rather than an empty `data` array.
- **Findings.** Five. A3's S236 (blocking at that rev: the source is never mounted — `cb8ab05:cmd/pgsi/main.go:616`
  sets neither `System` nor `SystemMetric`, so both routes still answer through
  `emptySystemSource`/`emptySystemMetricSource`, while this page's status paragraph at that rev
  read "as of this commit, both are served by a source that reads real metrics"), A3's S237 (ten
  assertions in the 778-line test that cannot fail, two dead code items, one short-circuited
  comparison, and eight unreached branches in the file under test), A3's S238 (two test names that
  assert the opposite of their own bodies), A3's S239 (tier-2 rows publish the node-exporter PromQL
  beside a metrics-server value, and R5.6's deep link is built from that field), and A3's S241
  (`gofmt -s -l .` non-empty at both reviewed revs while the gate has no gofmt tier and printed
  `rc=0`; fixed by `b7397e4`).
- **Rulings written by this review.** None. R5.3's three tiers are named by the requirement and the
  code follows them. The one question the code raises — what a tier-2 row's `promql` field should
  hold when the value beside it did not come from that query — is filed as S239 rather than ruled,
  because the requirement that has to change first is R5.6's deep-link clause, and that row is A2's.
- **Open set for task 6.** Closed at `f950e0c`: the two `api.Config` assignments that mount the source
  landed there (A1 authored the commit S236 had assigned to A2), and with them the reason `docs/implementation/phases/phase-7.md:30` reads `done` for a source no route
  reaches. The two docblocks that half also left behind are rowed as A3's S245.
