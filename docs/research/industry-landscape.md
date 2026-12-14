# Industry Landscape — Open-Source Alternatives to `pgsi`

Research brief on the open-source field around `pgsi`: which projects fill a similar gap, which
fill it better, which cannot, and where `pgsi`'s current and planned surface sits against them.

Compiled 2026-12-14. Every star count, language, archive flag and push date below is read live from
the GitHub REST API on that date (§0), not from memory. `pgsi` claims are read from
[`../../requirements.md`](../../requirements.md) (v0.3.0), [`../../IMPLEMENTATION.md`](../../IMPLEMENTATION.md)
(§3) and [`../../README.md`](../../README.md). Anything inferred rather than read is marked
**(unverified)**.

This document is not named by R14.4's seven-artifact inventory; it is an added reference, and it is
indexed in [`../README.md`](../README.md) under "In `docs/` but not named by R14.4".

---

## 0. Sources and verification

| Source | How read | What it yielded |
|---|---|---|
| GitHub REST `GET /repos/{owner}/{repo}` | `curl` with the `gh` OAuth token, 2026-12-14 | stars, forks, language, `pushed_at`, `archived`, description — for 30+ candidate repos |
| GitHub REST `GET /search/repositories?q=…&sort=stars` | same, 2026-12-14 | candidate discovery for the names not known up front (`pgwatch`, `pgcenter`, `pgmetrics`, `pgdash`, `pgbadger`, `stackgres`, `pg_explain`, `cnpg-i`, `pg+observability`) |
| GitHub REST `GET /orgs/pganalyze/repos` | same, 2026-12-14 | the pganalyze repo set, including `cnpg-i-pganalyze` |
| `syst-m/pgsql-insights` @ `56dba5c` | local clone | the `pgsi` side of the comparison |

Three corrections the API forced, recorded because the naive names are the ones people repeat:

| Commonly cited | Actual repo | Note |
|---|---|---|
| `pgmetrics/pgmetrics` | `rapidloop/pgmetrics` | ★1116 |
| `pgcenter/pgcenter` | `lesovsky/pgcenter` | ★1633 (the author's `leskinen` account was renamed) |
| `pgadmin/pgadmin4` | `pgadmin-org/pgadmin4` | ★3974 |
| `pgwatch3/pgwatch3` | `cybertec-postgresql/pgwatch` | ★915 — pgwatch3 was renamed to `pgwatch`; `pgwatch2` ★1834 is **archived** (last push 2024-12-17) |
| `pganalyze/pganalyze-agent` | `pganalyze/collector` | ★411 |
| `dalibo/pgbadger` | `darold/pgbadger` | ★4085 — `dalibo/pgbadger` ★26 is the GitHub Pages site, not the tool |
| `stackgres/stackgres-operator` | `ongres/stackgres` | ★1452, marked "!! Mirror repos" |
| `crunchydata/crunchy-postgres-operator` | `CrunchyData/postgres-operator` | ★4459 — the org is capitalised `CrunchyData` |

`postgrespro/pgpro_stats`, `postgrespro/pqInspector` and `postgrespro/pgscv` all returned 404 from the
API on 2026-12-14 — Postgres Pro's tooling now lives primarily on its own GitLab. They are listed in
§3 as **(unverified)** and excluded from the scoring.

---

## 1. What `pgsi` is claiming, in one paragraph per axis

The comparison only means anything if the claim is stated precisely, so it is quoted rather than
paraphrased. From `README.md:1-13`:

> `pgsi` — Cloud SQL Query Insights and System Insights, for PostgreSQL clusters that run on
> Kubernetes under CloudNativePG instead of inside Google Cloud. One Go binary. It serves the API,
> the metrics and the web UI from the same port, so there is one thing to install and one thing to
> authenticate. It is **read-only**.

Five separable claims, and the field competes on each one differently:

| # | Claim | Who else competes on it |
|---|---|---|
| C1 | **Cloud SQL Query Insights parity** (normalization, top-N, percentiles, plans, tags) | pganalyze, pgdash, pghero, RDS Performance Insights, Azure Query Store |
| C2 | **Cloud SQL System Insights parity** (OS + DB resource families, summary cards, compare, export) | PMM, pgwatch, pghero, CNPG's own Grafana dashboard |
| C3 | **CloudNativePG-native discovery** (cluster/instance/pooler enumeration via the K8s API, R1) | nothing — see §4 |
| C4 | **One binary serving API + `/metrics` + SPA on one port, one auth** | pgwatch (Go, single binary, no SPA); pgmoneta (Go, single binary, different domain) |
| C5 | **Read-only contract** (single `pg_terminate_backend()` exception, R4.5) | pg_activity/pgcenter (read-only + terminate), pghero (writes migrations) |

---

## 2. The field, segmented

The alternatives are not one list. They fall into five groups that compete with `pgsi` on different
axes, and conflating them is how a landscape review goes wrong.

**A. Query-Insights products** — the direct analogues of what Google ships inside Cloud SQL.
pganalyze (SaaS + open agent), pgdash (SaaS + open CLI), pghero, and the two cloud-vendor products
that are not open source but set the bar users compare against (RDS Performance Insights, Azure
Query Performance Insight).

**B. Postgres data collectors and exporters** — they gather what `pgsi` gathers, and stop there.
`prometheus-community/postgres_exporter` ★3661, `rapidloop/pgmetrics` ★1116,
`cybertec-postgresql/pgwatch` ★915, `pganalyze/collector` ★411, `woblerr/pgbackrest_exporter` ★108.

**C. Postgres UIs without Kubernetes awareness** — they render what `pgsi` renders, for a hostname
rather than a fleet of CRs. `ankane/pghero` ★8964, `pgadmin-org/pgadmin4` ★3974,
`dalibo/pg_activity` ★3059, `darold/pgbadger` ★4085, `lesovsky/pgcenter` ★1633,
`dlt/pg_glimpse` ★89, `krylosov-aa/pg-status` ★82.

**D. Kubernetes operators that bundle monitoring** — the cheapest answer to "how do I watch my
Postgres on K8s", because it arrives with the operator. `cloudnative-pg/cloudnative-pg` ★9741,
`zalando/postgres-operator` ★5275, `CrunchyData/postgres-operator` ★4459, `ongres/stackgres` ★1452,
`percona/percona-postgresql-operator` ★392.

**E. Generic analytics surfaces** — what a team reaches for before buying a Postgres-specific tool.
`grafana/grafana` ★78546, `metabase/metabase` ★50938.

`pgsi` is the only project in this table that sits in A, B, C and D at once — which is the whole
thesis, and also the whole risk (§6).

---

## 3. The alternatives, one row each

Stars/forks/language/push are live API reads from 2026-12-14. "vs `pgsi`" is the one-line verdict,
not a score.

### A. Query-Insights products

| Project | ★ | Lang | Pushed | vs `pgsi` |
|---|---|---|---|---|
| [`ankane/pghero`](https://github.com/ankane/pghero) | 8964 | Ruby | 2026-11-20 | The most-starred "performance dashboard for Postgres". Single-database, Rails app, no K8s/CR awareness, no `/metrics` endpoint, no plan capture. Strongest UI-per-star in the field; the closest thing to a product `pgsi` competes with on C1/C2 for a non-K8s audience. |
| [`pganalyze/collector`](https://github.com/pganalyze/collector) | 411 | Go | 2026-12-14 | The open agent behind pganalyze (SaaS). This is the most credible competitor in the field and the only one doing real Query-Insights work in Go. The agent is Apache-2.0; the product is paid and the web UI is not open. See §5. |
| [`pganalyze/cnpg-i-pganalyze`](https://github.com/pganalyze/cnpg-i-pganalyze) | 0 | Go | 2026-11-11 | **"CNPG-I plugin to simplify pganalyze integration (experimental)".** Zero stars, four weeks old. The signal is not the stars, it is that pganalyze built a CloudNativePG integration at all — the SaaS incumbents have noticed the CNPG niche `pgsi` is targeting. See §6-R1. |
| [`rapidloop/pgdash`](https://github.com/rapidloop/pgdash) | 36 | Go | 2026-09-18 | CLI for pgdash.io (RapidLoop's hosted Postgres monitoring). The open artifact is a client, not the dashboard; RapidLoop moved the product to SaaS. Same shape as pganalyze: open agent, closed UI. |
| [`pgElephant/pg_stat_insights`](https://github.com/pgElephant/pg_stat_insights) | 9 | PLpgSQL | 2025-11-30 | "The Ultimate PostgreSQL Query Performance Monitoring Extension". An extension, not a product; no UI, no K8s. Included for name-collision hygiene. |
| [`lob/pg_insights`](https://github.com/lob/pg_insights) | 310 | TSQL | 2019-12-11 | **Archived.** A SQL script collection for Postgres health, last touched 2019. The nearest name-collision to `pgsql-insights`; it is dead, which is worth knowing before someone else cites it. |
| [`mezbahalam/pg_insights`](https://github.com/mezbahalam/pg_insights) | 10 | Ruby | 2026-01-21 | "PostgreSQL performance monitoring for Rails apps". Rails-internal, not a cluster tool. |
| RDS Performance Insights (AWS) | — | — | — | Not open source. The bar for C1 on AWS; `pgsi`'s spec models Google's product, not this one, but a user migrating from RDS compares against it. |
| Query Performance Insight (Azure) | — | — | — | Not open source. Same role for Azure Database for PostgreSQL. |

### B. Collectors and exporters

| Project | ★ | Lang | Pushed | vs `pgsi` |
|---|---|---|---|---|
| [`prometheus-community/postgres_exporter`](https://github.com/prometheus-community/postgres_exporter) | 3661 | Go | 2026-12-14 | The default Postgres→Prometheus bridge. Query-string-based collector registry, single instance, no UI, no normalization, no plans. `pgsi`'s R9 metrics family overlaps it; the two are complements in practice and competitors in principle. |
| [`cybertec-postgresql/pgwatch`](https://github.com/cybertec-postgresql/pgwatch) | 915 | Go | 2026-12-14 | pgwatch3, renamed. Single Go binary, multi-cluster, metric collection + Grafana provisioning. The closest structural match to `pgsi`'s C4 (one Go binary, many clusters) — but it is K8s-agnostic (no CRs), ships no SPA, and has no Query-Insights surface. `pgwatch2` ★1834 is archived; the project consolidated on `pgwatch`. |
| [`rapidloop/pgmetrics`](https://github.com/rapidloop/pgmetrics) | 1116 | Go | 2026-12-14 | Snapshot collector: one run, one JSON/HTML report. No daemon, no UI, no K8s. Useful as a fixture oracle for R16.2. |
| [`percona/pmm`](https://github.com/percona/pmm) | 1152 | Go | 2026-12-14 | PMM 2.x/3.x. Full observability platform with PostgreSQL support (Query Analytics, dashboards, alerting). Heavier than `pgsi` by design (a server + per-host agents, container/VM deployed), not K8s-native. `percona/pmm-client` ★64 is archived (1.x). The most serious general-purpose rival for C2. |
| [`pgmoneta/pgmoneta`](https://github.com/pgmoneta/pgmoneta) | 331 | C | 2026-12-14 | Backup/restore, not insights — but it is the reference for "single Go-ish binary, one port, metrics endpoint, K8s-aware" and it shipped an MCP server (`pgmoneta_mcp` ★24) in the same window. Different domain, same packaging argument. |
| [`woblerr/pgbackrest_exporter`](https://github.com/woblerr/pgbackrest_exporter) | 108 | Go | 2026-11-16 | Backup metrics only. Shows the ecosystem's pattern: one narrow domain, one exporter, no UI. |
| [`vibhorkum/pg_background`](https://github.com/vibhorkum/pg_background) | 263 | PLpgSQL | 2026-11-10 | Adjacent (background job execution). Listed because R7's recommenders eventually need a place to *act*, and this is the extension that would do it. |

### C. UIs without Kubernetes awareness

| Project | ★ | Lang | Pushed | vs `pgsi` |
|---|---|---|---|---|
| [`pgadmin-org/pgadmin4`](https://github.com/pgadmin-org/pgadmin4) | 3974 | Python | 2026-12-14 | The default admin tool. Dashboard tab, EXPLAIN, pg_stat_statements views. Server-per-server; no CR/fleet concept; not a metrics product. |
| [`dalibo/pg_activity`](https://github.com/dalibo/pg_activity) | 3059 | Python | 2026-12-14 | `top` for Postgres, TUI. The reference implementation for R4's session/activity rendering and R4.5's terminate. Single connection, no history, no web. |
| [`darold/pgbadger`](https://github.com/darold/pgbadger) | 4085 | Perl | 2026-12-08 | The log-analysis standard. `pgsi`'s R5.10 log source is Phase 7 and thin; pgbadger is what a reviewer will name as the better answer to "show me slow queries from logs". |
| [`lesovsky/pgcenter`](https://github.com/lesovsky/pgcenter) | 1633 | Go | 2026-11-30 | CLI admin tool: top-like, EXPLAIN, pg_stat_statements, bulk ops. Overlaps R4/R3's read paths in a terminal. The `leskinen` account is renamed; `pgcenter/pgcenter` 404s. |
| [`dlt/pg_glimpse`](https://github.com/dlt/pg_glimpse) | 89 | Rust | 2026-05-09 | Terminal dashboard for queries/locks/replication. Active, small, single-instance. |
| [`krylosov-aa/pg-status`](https://github.com/krylosov-aa/pg-status) | 82 | C | 2026-10-18 | Sidecar microservice that answers "is this Postgres up" instantly. The closest *packaging* analogue to `pgsi`'s sidecar shape at small scale. |
| [`jnidzwetzki/pg-lock-tracer`](https://github.com/jnidzwetzki/pg-lock-tracer) | 177 | Python | 2026-12-13 | eBPF lock tracer. Directly relevant to R4.4, whose `LocksSamples` currently returns nil (`IMPLEMENTATION.md` §3.4, Phase 2 row) — this is the external source that would fill it. |
| [`dalibo/explain.dalibo.com`](https://github.com/dalibo/explain.dalibo.com) | 83 | TypeScript | 2026-09-15 | PEV2, the standard EXPLAIN renderer. `pgsi`'s R3.10 captures plans (`internal/api/system_metric.go`, `fetchQueryPlans`) but renders nothing; PEV2 is embeddable and is what every competitor uses. |
| [`jnidzwetzki/planexplorer`](https://github.com/jnidzwetzki/planexplorer) | 28 | TypeScript | 2026-12-11 | Web EXPLAIN visualizer. Same gap as PEV2, smaller. |
| [`chriserin/pg_explain`](https://github.com/chriserin/pg_explain) | 15 | Go | 2026-08-25 | Terminal EXPLAIN explorer. |
| [`markwkm/pg_top`](https://github.com/markwkm/pg_top) | 121 | C | 2024-06-06 | Mirror of the GitLab project; superseded by pg_activity in practice. |
| [`nilenso/postgresql-monitoring`](https://github.com/nilenso/postgresql-monitoring) | 389 | — | 2023-05-17 | A query collection for monitoring; last pushed 2023. |
| [`xeraa/postgresql-monitoring`](https://github.com/xeraa/postgresql-monitoring) | 12 | Shell | 2017-07-13 | Postgres + Elastic Stack; dead. |
| [`awslabs/amazon-aurora-postgres-monitoring`](https://github.com/awslabs/amazon-aurora-postgres-monitoring) | 39 | Python | 2025-10-28 | Aurora-specific; not applicable to CNPG. |

### D. Operators that bundle monitoring

| Project | ★ | Lang | Pushed | vs `pgsi` |
|---|---|---|---|---|
| [`cloudnative-pg/cloudnative-pg`](https://github.com/cloudnative-pg/cloudnative-pg) | 9741 | Go | 2026-12-14 | **The incumbent.** The operator ships its own metrics endpoint on :9187, the `cnpg-default-monitoring` ConfigMap (14 queries, documented in [`cloudnativepg.md`](cloudnativepg.md) §4.10), the `cnpg_collector_*` family (§5–§5.3), PodMonitor, and a published Grafana dashboard. For "I have a CNPG cluster and want graphs", the free answer is the operator's own dashboard. `pgsi` beats it on C1 (the CNPG dashboard has no query normalization, no top-N, no plans, no percentiles) and must say so out loud. |
| [`zalando/postgres-operator`](https://github.com/zalando/postgres-operator) | 5275 | Go | 2026-12-14 | Spilo-based. The Spilo image bakes in `postgres_exporter`, pgBadger, pg_top and pg_activity — i.e. it bundles three of the C-category tools. No CR-aware web UI. |
| [`CrunchyData/postgres-operator`](https://github.com/CrunchyData/postgres-operator) | 4459 | Go | 2026-12-10 | Ships `crunchy-postgres-exporter` + Grafana dashboards + pgBackRest. The `crunchydata/crunchy-postgres-operator` name 404s; the org is `CrunchyData`. |
| [`ongres/stackgres`](https://github.com/ongres/stackgres) | 1452 | Java | 2026-11-25 | "Full Stack PostgreSQL on Kubernetes" — the operator installs Prometheus, Grafana, pgBadger **and** pganalyze in one shot. Structurally the closest rival to `pgsi`'s "one thing to install" claim, and the most likely to be proposed as the alternative to it. Repo is marked a mirror; the canonical tree is on GitLab. |
| [`percona/percona-postgresql-operator`](https://github.com/percona/percona-postgresql-operator) | 392 | Go | 2026-12-14 | Bundles PMM (see B). |
| [`cloudnative-pg/cnpg-i`](https://github.com/cloudnative-pg/cnpg-i) | 98 | Go | 2026-12-11 | The CNPG-I gRPC plugin interface. `pgsi` is a *peer binary* to the operator, not a plugin; `pganalyze` chose the plugin route. See §6-R4. |
| [`cloudnative-pg/plugin-barman-cloud`](https://github.com/cloudnative-pg/plugin-barman-cloud) | 226 | Go | 2026-12-14 | The reference CNPG-I plugin — the template any `pgsi` plugin would follow. |
| [`movetokube/postgres-operator`](https://github.com/movetokube/postgres-operator) | 252 | Go | 2026-12-14 | External-Postgres operator; not a monitoring competitor. |

### E. Generic surfaces

| Project | ★ | Lang | Pushed | vs `pgsi` |
|---|---|---|---|---|
| [`grafana/grafana`](https://github.com/grafana/grafana) | 78546 | Go | 2026-12-14 | What a team builds before they buy anything. `pgsi`'s answer is that Grafana renders metrics and cannot render Query Insights (normalization, plans, tags) — which is C1's whole argument and should be stated in the README. |
| [`metabase/metabase`](https://github.com/metabase/metabase) | 50938 | Clojure | 2026-12-14 | BI, not observability. Listed to close the "why not Metabase" question. |
| [`openblocks-dev/openblocks`](https://github.com/openblocks-dev/openblocks) | 6245 | TypeScript | 2023-10-19 | Dead since 2023; appears in every "Retool alternative" search. |

---

## 4. Requirement-by-requirement coverage

Does any alternative cover the gap `pgsi`'s requirement opens? `none` means no open-source project in
§3 does it for a CNPG cluster.

| Req | What it opens | Best open-source alternative | Gap `pgsi` still owns |
|---|---|---|---|
| R1 | CNPG cluster/instance/pooler discovery via the K8s API | **none** — every B/C tool connects by DSN; only the operators know CRs, and they don't expose a fleet UI | C3 outright. This is `pgsi`'s only uncontested requirement. |
| R2 | Collector framework + PG version matrix | postgres_exporter, pgwatch, pgmetrics | The version matrix + budget/scheduler is `pgsi`'s; the SQL is shared with postgres_exporter |
| R3 | `pg_stat_statements` + normalizer + query store + top-N + plans | pganalyze (SaaS), pgcenter (CLI), pghero | The *combination* in Go with a web UI and no SaaS. The normalizer itself is weaker — see §5. |
| R4 | Active queries, blocking chain, wait events, terminate | pg_activity ★3059, pgcenter ★1633 | R4.4's `LocksSamples` returns nil (`IMPLEMENTATION.md` §3.4) — pg_activity is the reference, pg-lock-tracer the eBPF source |
| R5 | System Insights (OS + DB families, cards, compare-5, PNG/CSV export) | PMM ★1152, pghero, CNPG's Grafana dashboard | The compare-5 and the export pair have no open equivalent |
| R6 | Pooler insights | CNPG's `cnpg_pgbouncer_*` family (§5.4) | The UI on top of those metrics |
| R7 | Recommenders (bloat, autovacuum, TXID; index advisor + rightsizing post-0.1) | pghero (bloat + index advisor, mature) | pghero is ahead on R7.1; `pgsi`'s R7.1 is explicitly deferred to post-0.1 |
| R8 | Full API surface + OpenAPI + auth + PromQL pair | **none** — no competitor ships a checked OpenAPI contract | R14.7's "never add a route that isn't in the docs" is CI-enforced here and nowhere else |
| R9 | Metrics catalogue + cardinality assertion | postgres_exporter (breadth), CNPG (its own family) | The cardinality assertion (R9.6) is unusual and defensible |
| R10 | 14-page SPA, design system, visual regression | pghero (mature), pgadmin4 (mature) | R16.7's Playwright baselines-as-screenshots is a stronger harness than either |
| R11 | Packaging: Helm, plain-yaml, multi-arch, release automation | pgwatch (Helm via `pgwatch-charts` ★6) | The multi-arch + image-size gate + SBOM-from-audit chain |
| R12 | Auth model | postgres_exporter (bearer), pgwatch | The per-group policy + `/healthz` never-gated rule |
| R13 | Non-functional (memory ceiling, latency, first paint) | **none** measure these | R13.6's measured 67.62 MB vs an 80 Mi cap is a claim no competitor makes |
| R14 | Docs discipline (spec-as-contract, validation entries, parity matrix) | **none** | `pgsi`'s most defensible asset and its least transferable one |
| R15 | License audit as a committed, CI-regenerated artifact | **none** | Same |
| R16 | Test harness (fixtures, visual suite, integration) | pg_activity/pgcenter (unit tests) | R16.7's visual suite is ahead of the field |

---

## 5. Where `pgsi` is behind, stated plainly

Three gaps are visible to any reviewer who opens a competitor's repo next to this one.

**SQL normalization.** `pgsi` hand-rolls `internal/query/normalizer.go` (~1 file). pganalyze ships
`libpg_query` ★1498 (the PostgreSQL parser, C) with `pg_query_go` ★871 as Go bindings, and
`pg_query` ★887 / `pg_query.rs` ★262 for other languages — parser-backed normalization is the
industry standard and `pgsi` does not use it. This is a quality ceiling on R4.7's fingerprint and on
R3's top-N grouping: a hand-written normalizer over-fingerprints (two shapes that differ only in
literals stay separate) or under-fingerprints (it strips something it should not). Adopting
`pg_query_go` is the single highest-leverage change available on C1. It needs an R15.3 license check
before it is proposed as code — the audit at `docs/licenses/` is regenerated in CI, so the
dependency's license has to be settled first, not assumed.

**Plan rendering.** R3.10 captures plans (`fetchQueryPlans`, `internal/api/system_metric.go`) and
`internal/query` has a parser, but nothing renders a plan. The ecosystem standard is PEV2
(`dalibo/explain.dalibo.com` ★83), embeddable as TypeScript, and it is what pganalyze, pgdash,
pgcenter and pghero all render with. `pgsi` currently ships the data and not the picture.

**Log analysis.** R5.10's log source is Phase 7 and, per `IMPLEMENTATION.md` §3, still open.
`darold/pgbadger` ★4085 is the standard answer and is actively maintained (pushed 2026-12-08).
`pgsi` should either integrate it or scope R5.10 down explicitly rather than ship a thin version
next to a mature one.

---

## 6. Risks to the thesis

**R1 — pganalyze has entered the CNPG niche.** `pganalyze/cnpg-i-pganalyze` (0★, Go, pushed
2026-11-11, described "experimental") is a funded SaaS vendor building a CloudNativePG integration in
the same window `pgsi` is targeting. `pgsi`'s moat is that it is open and self-hosted where pganalyze
is paid and hosted; that moat holds only while the open version is as good. §5's three gaps are what
determines whether it holds.

**R2 — The operator's own dashboard is free and already installed.** CNPG ships metrics on :9187
plus a published Grafana dashboard. For a team that only wants graphs, `pgsi` has to win on C1
(query-level insight), not on C2 (graphs), because C2 is already provided by the thing they installed
to get Postgres. The README currently leads with the Fleet screenshot; it should also state, in one
paragraph, what `pgsi` shows that the CNPG dashboard cannot.

**R3 — StackGres is the "one thing to install" rival.** `ongres/stackgres` ★1452 installs Prometheus,
Grafana, pgBadger and pganalyze in a single operator install. It is the most likely answer to
"why not just use StackGres". `pgsi`'s answer is one Go binary vs a Java operator plus four
sub-components, and a native SPA instead of Grafana panels.

**R4 — The plugin surface vs the peer-binary surface.** CNPG's extension point is CNPG-I
(`cloudnative-pg/cnpg-i` ★98, with `plugin-barman-cloud` ★226 as the reference implementation), and
pganalyze chose to build a plugin. `pgsi` is a peer binary that discovers CRs through the K8s API.
That is a deliberate architecture choice, and it is not recorded as a decision in
`docs/implementation/decisions.md` — it should be, because every future reviewer will ask why `pgsi`
is not a CNPG-I plugin.

**R5 — Breadth-vs-depth exposure.** `pgsi` claims fourteen pages across five surfaces (C1–C5) with
six agent slots and a pre-1.0 codebase, against pghero (8964★, one surface, ten years), pg_activity
(3059★, one surface), and PMM (1152★, funded). Seven of ten phases are 🔄 and none of 6a, 7 or 8 is
⬜→✅. The realistic risk is not that a competitor ships first; it is that `pgsi` ships seven
half-finished surfaces where each competitor ships one finished one.

---

## 7. Recommendations

Ordered by leverage per unit of work.

1. **Adopt `pg_query_go` for R4.7/R3 normalization** (§5). Gate it on an R15.3 license check, since
   `docs/licenses/` is CI-regenerated and a new dependency changes the audit.
2. **Embed PEV2 for R3.10 plan rendering** (§5) instead of building a renderer. It is TypeScript, the
   SPA is already TypeScript + Vite, and it closes a visible gap for roughly the cost of a dependency.
3. **Add a "Why not X" section to the README** naming pghero, pgwatch, PMM, pg_activity, pgbadger,
   CNPG's own dashboard and StackGres, with the one-line answer for each (§2–§3). The README is the
   shop window and it currently does not answer the first question a reviewer asks.
4. **Record the peer-binary-vs-CNPG-I-plugin choice in `docs/implementation/decisions.md`** (§6-R4).
   It is an architecture decision that is currently only implicit in the code.
5. **Fill R4.4's nil `LocksSamples`** — pg_activity is the reference implementation and
   `jnidzwetzki/pg-lock-tracer` ★177 is an eBPF source. This is the one visible hole in the Activity
   page and it is already documented as open in `IMPLEMENTATION.md` §3.4.
6. **Track `pganalyze/cnpg-i-pganalyze` quarterly** (§6-R1). It is the only competitor that is doing
   the same thing, in the same language, for the same operator.
7. **Scope R5.10 (log source) down or integrate pgbadger** (§5) rather than shipping a thin version
   beside a 4085★ standard.

---

## 8. What this document is not

It is not a market-size or adoption study — stars are a proxy for visibility, not for installs, and
`pgadmin4`'s 3974★ and `grafana`'s 78546★ say more about their categories than about competition with
a 10-phase pre-1.0 project. It covers open-source projects only; the paid field (pganalyze, pgdash,
Datadog, New Relic, Crunchy Bridge, Supabase) is named where it sets a bar and not scored. And it is
a snapshot: every number is a 2026-12-14 API read, and §3's archive flags are the fastest-moving
column in it.
