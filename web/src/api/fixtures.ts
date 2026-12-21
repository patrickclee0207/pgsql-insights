/* The R10.12 named fixtures — now generated from the contract, not retyped.
 *
 * This file used to be 386 lines of hand-transcribed cluster data. That was
 * R16.8's failure waiting to happen: a second copy of the contract, on this
 * side, that CI validated the TS types against — and the TS types were written
 * by the same person who wrote them. When A1 froze the real contract at
 * `9214534`, the two copies disagreed in every nested type and nothing
 * complained.
 *
 * So the duplicate is gone. `FIXTURE_FLEET` is now `testdata/api/clusters.json`
 * — the file R16.8 names as the byte-level contract, the same one the Go
 * `TestGoldenFixtureIsCanonical` re-marshals — run through the same
 * `parseEnvelope`/`toFleetResponse` path the live client uses. Two things
 * follow:
 *
 *   - the annotation on `FIXTURE_ENVELOPE` below makes a json tag renamed on the
 *     Go side a *compile* error here, because `resolveJsonModule` gives the
 *     import a structural type and `Envelope<ClusterView>` has to accept it;
 *   - the fixture and the live payload now go through identical code, so the
 *     fixture cannot pass by being shaped differently from the API.
 *
 * The four reference clusters themselves (ai-api-gateway/rev-proxy-pg with the
 * only Pooler, cookbook/cookbook-pg single-instance, freeidp/freeidp-pg with
 * two instances and zero serving, open-webui/open-webui-pg on PG16) are
 * unchanged in content — they came from docs/ENVIRONMENT.md and
 * docs/research/live-probe.md and are now maintained on the Go side.
 */

import apiActiveQueriesJson from "../../../testdata/api/active-queries.json";
import apiClientAddressesJson from "../../../testdata/api/client-addresses.json";
import apiClustersJson from "../../../testdata/api/clusters.json";
import apiDatabasesJson from "../../../testdata/api/databases.json";
import apiEventsJson from "../../../testdata/api/events.json";
import apiPoolersJson from "../../../testdata/api/poolers.json";
import apiQueryDetailJson from "../../../testdata/api/query-detail.json";
import apiQueryPlansJson from "../../../testdata/api/query-plans.json";
import apiQuerySeriesJson from "../../../testdata/api/query-series.json";
import apiQueriesJson from "../../../testdata/api/queries.json";
import apiSearchJson from "../../../testdata/api/search.json";
import apiSessionsTerminateJson from "../../../testdata/api/sessions-terminate.json";
import apiSystemJson from "../../../testdata/api/system.json";
import apiTagsJson from "../../../testdata/api/tags.json";
import apiUsersJson from "../../../testdata/api/users.json";

import { emptyEnvelope, parseSearchResponse, toFleetResponse, toQueriesResponse, type RowExtras } from "./envelope";
import type {
  ActiveQueriesResponse,
  ClientAddressView,
  ClusterMetrics,
  ClusterView,
  DatabaseView,
  Envelope,
  EventView, ExtensionPresenceView,
  Finding,
  FleetResponse,
  FleetRow,
  PlanSampleView,
  PoolerView, PromQLQueryResponse,
  PromQLSeries, QueryDetailView,
  QueryResponse, QuerySeriesEnvelope, QueryView,
  SamplePair, SearchResponse, SystemGroupView,
  TagView,
  TerminateResponse,
  UserView,
} from "./types";

/** The drift check, in one line.
 *
 *  `apiClustersJson`'s type is inferred from the JSON by `resolveJsonModule`;
 *  assigning it to `Envelope<ClusterView>` only compiles while the two agree.
 *  Rename a json tag in internal/api/dto/clusters.go without regenerating the
 *  fixture and `make typecheck-web` fails — which is the R16.8 guarantee,
 *  enforced by the compiler instead of by review. */
export const FIXTURE_ENVELOPE: Envelope<ClusterView> = apiClustersJson;

/* The Phase 3 query fixtures, same rule as the cluster ones: the annotation is
 * the drift check, so a json tag renamed in internal/api/dto/queries.go without
 * regenerating the fixture is a compile error here. R16.8 wants a fixture per
 * endpoint and Phase 3 serves four from that file, so there are four files and
 * four exports — `queries.json` is the name clusters_test.go pre-announces, the
 * other three are named after the routes that serve them. */

/** GET /api/v1/insights/queries — the R3.2 table, R9.5's top-N page. */
export const FIXTURE_QUERIES: QueryResponse = toQueriesResponse(
  apiQueriesJson,
  apiQueriesJson.pgStatStatements,
);

/** GET /api/v1/insights/queries/{fingerprint} — R10.7's detail payload. Not an
 *  envelope: the detail endpoint returns one object, so this mirrors the dto's
 *  `QueryDetailView` directly rather than `Envelope<…>`. */
export const FIXTURE_QUERY_DETAIL: QueryDetailView = apiQueryDetailJson;

/** GET /api/v1/insights/queries/{fingerprint}/plans — R3.10's two states: one
 *  `available` sample with its plan JSON, one
 *  `unavailable (insufficient table privileges)` with a message and no plan. */
export const FIXTURE_QUERY_PLANS: Envelope<PlanSampleView> = apiQueryPlansJson;

/* R8.11's series fixture, from dto/series.go rather than dto/queries.go, so it
 * sits outside the four-file group above — and it is the one `4cef345` shipped
 * the route without. That commit landed `series.go`, its Go test, the openapi
 * entry and the handler, and left `testdata/api/query-series.json` out, which
 * left `client.test.ts` holding an inlined copy of the openapi example instead
 * of importing the fixture (its own comment said so, and named this file as the
 * fix). A1's `8b046ef` added the JSON and the Go test that guards it; this is
 * the TS half of that.
 *
 * Three entries, and the three shapes R8.11 allows are all here: one with every
 * `omitempty` label and two minutes of points, one with no `pod`/`instanceRole`
 * (the cluster-aggregated answer, one point), and one whose `points` is `[]` —
 * the empty-not-null case that `parseQuerySeries` exists to police.
 *
 * The one fixture here written with `as` instead of the annotation the other five
 * use, and the reason is `instanceRole`. `resolveJsonModule` types every string
 * in a JSON file as `string`, so a bare annotation can only carry the drift check
 * while the payload has no union-typed field — which is why `types.ts` types
 * `PlanSampleView.availability` as `string` and keeps `PlanAvailability` as a
 * separate type. `QuerySeries.instanceRole` is the exception, and its own doc
 * explains why the union is the narrow two rather than `InstanceRole`; widening
 * it to `string` to satisfy the annotation would delete that decision to fix a
 * typing artefact. The cast keeps the check that matters: it is still an
 * assignability test, so a json tag renamed in `series.go` without regenerating
 * the fixture fails with TS2352 (verified — `fingerprint`→`fp` and
 * `executionTimeSeconds: number`→`string` both error), and what it stops
 * re-checking is only that `"primary"` is a member of a union the JSON import
 * already erased. The runtime half is `parseQuerySeries`, which does police the
 * enum, and `client.test.ts` runs this object through it. */
export const FIXTURE_QUERY_SERIES = apiQuerySeriesJson as QuerySeriesEnvelope;

/** GET /api/v1/insights/tags — R3.12's dimensions with R3.7's rollup. Three
 *  tags: a full comment, no comment at all, and a partial one. Each row names
 *  its own namespace and cluster (R8.4's third amendment); `tags.json` carries
 *  the pair, so the import is the whole fixture. */
export const FIXTURE_TAGS: Envelope<TagView> = apiTagsJson;

/** GET /api/v1/active-queries — R4.1's sessions and scorecard plus R4.4's
 *  chains. Three rows, one chain, both `longest*` pointers populated, and
 *  `meta.total: 3` equal to `data.length` — the pairing `client.test.ts`
 *  asserts on instead of trusting. Assigned, not cast: the same drift check
 *  `FIXTURE_ENVELOPE` is, so a renamed tag in sessions.go fails the build here
 *  rather than rendering a table with a blank column. The third row carries no
 *  `queryid`, which is the fixture's own proof that the field is omitempty. */
export const FIXTURE_ACTIVE_QUERIES: ActiveQueriesResponse = apiActiveQueriesJson;

/** POST /api/v1/sessions/{pid}/terminate — R4.5's audit answer, and the second
 *  fixture here for a route whose body is not an envelope. Assigned, not cast:
 *  the same one-line drift check `FIXTURE_ENVELOPE` is, so a json tag renamed on
 *  `dto.TerminateResponse` without regenerating the fixture fails the typecheck
 *  here. One object, four fields, no `meta` — the non-envelope case the
 *  interface above explains, and the reason there is no `data` array to pin. */
export const FIXTURE_TERMINATE_SESSION: TerminateResponse = apiSessionsTerminateJson;

/** GET /api/v1/insights/databases — R3.7's by-database rollup. Six rows whose
 *  `loadByTotalTime` column sums to exactly 100.0: the dimension partitions the query
 *  population, which is the invariant the by-user and by-client-address fixtures share
 *  and `tags.json` deliberately does not (its rows overlap, so it sums to 241.1).
 *  Assigned, not cast: the same one-line drift check `FIXTURE_ENVELOPE` is. Each
 *  row names its own namespace and cluster (R8.4's third amendment) and
 *  `databases.json` carries the pair. */
export const FIXTURE_DATABASES: Envelope<DatabaseView> = apiDatabasesJson;

/** GET /api/v1/insights/users — R3.7's by-user rollup. Five rows, same 100.0
 *  partition invariant, each naming its own namespace and cluster
 *  (R8.4's third amendment) out of `users.json`. */
export const FIXTURE_USERS: Envelope<UserView> = apiUsersJson;

/** GET /api/v1/insights/client-addresses — R3.7's by-client-address rollup, the
 *  surface R6.4's (b) names for the pooler-attribution fix. Three rows, all real
 *  client IPs (10.44.0.51, 10.44.1.19, 10.44.2.7) and no `local` row. Each row
 *  names its own namespace and cluster (R8.4's third amendment); the addresses
 *  are not derivable from the cluster list — its pod IPs are 10.42.x — so the
 *  pair comes from `client-addresses.json` rather than from a lookup. */
export const FIXTURE_CLIENT_ADDRESSES: Envelope<ClientAddressView> = apiClientAddressesJson;

/** GET /api/v1/poolers — R8.2's pgbouncer poolers, flattened out of the cluster
 *  nesting (`0147824:api/openapi.yaml:969` `listPoolers`, `da2d4dc`). One row and
 *  `meta.total: 1` equal to `data.length`, so the page is whole — the pairing
 *  every envelope fixture is asserted on rather than trusted. Assigned, not
 *  cast: the same one-line drift check `FIXTURE_ENVELOPE` is, so a json tag
 *  renamed on `dto.PoolerView` (clusters.go:363) fails the typecheck here. The
 *  row is byte-identical to the one `clusters.json` nests inside
 *  `ai-api-gateway/rev-proxy-pg` — the derivation R16.8 demands of this fixture
 *  and `TestPoolersServesTheFrozenFixture` byte-compares on the Go side — so
 *  this import is the TS-side half of the proof the two cannot disagree. */
export const FIXTURE_POOLERS: Envelope<PoolerView> = apiPoolersJson;


/** GET /api/v1/insights/system — R5.3's four OS families and R5.2's ten DB ones,
 *  one row each. `network` carries `value: null` so the nullable case is in the
 *  fixture and not only in the type (`0cced62:api/openapi.yaml:5793` marks it nullable for
 *  the same reason); the Go side byte-compares the same file in
 *  `TestSystemFixtureIsCanonical` (dto/system_test.go:135). */
export const FIXTURE_SYSTEM: Envelope<SystemGroupView> = apiSystemJson;

/** GET /api/v1/events — R5.9's timeline, R8.2's last catalogue row, served by
 *  `17abc98` (`17abc98:api/openapi.yaml:2666`, whose response `$ref`s the
 *  `EventsEnvelope` at `17abc98:api/openapi.yaml:6249`). Five rows, one per
 *  `EventClass`, newest first, and `meta.total: 5` equal to `data.length` — the
 *  pairing every envelope fixture is asserted on rather than trusted. Assigned,
 *  not cast: the same one-line drift check `FIXTURE_ENVELOPE` is, so a json tag
 *  renamed on `dto.EventView` (internal/api/dto/events.go:78) fails the typecheck here. The Go
 *  side byte-compares the same file in `TestEventsRowJSONMatchesFixture`
 *  (`internal/api/events_test.go:236`), which is the TS-side and Go-side pair
 *  R16.8 asks for: the fixture cannot be shaped differently from the API on
 *  either side.
 *
 *  The `phase-transition` row carries `"subject": ""`, and that empty string is
 *  the reason the file keeps the key on every row where the other envelopes have
 *  optional ones: `internal/api/dto/events.go:48-57` says an omitted `subject`
 *  and an empty one are different answers. The `(namespace, cluster)` pair
 *  R8.4's third amendment makes mandatory arrives with `events.json` itself —
 *  `postgres`/`pgs-db` on every row, the namespace the route's own tests use
 *  (`internal/api/events_test.go:304`) — so this fixture is the import and not a
 *  copy of it, and importing the file rather than typing a literal is what keeps
 *  the TS copy from dropping the key that looks redundant. */
export const FIXTURE_EVENTS: Envelope<EventView> = apiEventsJson;


/** Now read from the contract instead of being a second copy of it. The old
 *  value ("2026-11-20T11:04:12Z") was invented here; the contract's is
 *  "2026-11-20T09:12:00Z". Still fixed, so the visual snapshots and the
 *  R10.21 timezone tests stay deterministic. */
export const FIXTURE_GENERATED_AT: string = FIXTURE_ENVELOPE.meta.generatedAt;

/* The presentation extras the wire does not carry (see types.ts): `metrics` is
 * Phase 5's R9 contract and `topFinding` R7.2–R7.6's finding surface (R7.1, post-0.1). They are
 * declared here as presentation data — which is what they are — rather than
 * being added to the wire type, where they would be a lie about the endpoint.
 *
 * `unconfigured` on three clusters is live-probe Finding 1 (pg_stat_statements
 * is absent on every reachable cluster); `failed` on freeidp-pg is Finding 3
 * (the endpoint is unreachable at all, so the scrape broke rather than never
 * being set up). R10.12's "unavailable (source not configured)" state needs the
 * distinction and the fixture is where it is asserted. */
const UNCONFIGURED: ClusterMetrics = {
  tps: null,
  p95LatencyMs: null,
  connectionsPct: null,
  diskPct: null,
  source: "unconfigured",
  collectedAt: null,
};

const FAILED: ClusterMetrics = {
  tps: null,
  p95LatencyMs: null,
  connectionsPct: null,
  diskPct: null,
  source: "failed",
  collectedAt: null,
};

const DISK_PRESSURE: Finding = {
  code: "disk-pressure",
  severity: "critical",
  summary: "No space left on device; postgres container in CrashLoopBackOff",
};

const PRESENTATION: Record<string, RowExtras> = {
  "ai-api-gateway/rev-proxy-pg": { metrics: UNCONFIGURED },
  "cookbook/cookbook-pg": { metrics: UNCONFIGURED },
  "freeidp/freeidp-pg": { metrics: FAILED, topFinding: DISK_PRESSURE },
  "open-webui/open-webui-pg": { metrics: UNCONFIGURED },
};

/** The four clusters as the contract serialises them, plus the derived row
 *  fields. Exported so tests can address a single row without rebuilding the
 *  envelope. */
export const FIXTURE_CLUSTERS: readonly FleetRow[] = toFleetResponse(FIXTURE_ENVELOPE, PRESENTATION).clusters;

/** The plain fleet: all four reference clusters, no partial render.
 *
 *  Every cluster in this envelope has a metrics source that cannot answer
 *  (unconfigured or failed), so the fleet derives as R10.12's *unavailable*
 *  state — which is what Fleet.test.tsx pins at the `FIXTURE_FLEET` case. It is
 *  no longer the same render as `?fixture=unavailable`: S266 gave that state its
 *  own envelope (UNAVAILABLE_ENV) so the two named states have distinct
 *  baselines instead of one blob shared under two filenames. */
export const FIXTURE_FLEET: FleetResponse = toFleetResponse(FIXTURE_ENVELOPE, PRESENTATION);

/** R10.12's empty state: a valid envelope that served zero clusters. */
export const FIXTURE_EMPTY: FleetResponse = toFleetResponse(emptyEnvelope(FIXTURE_GENERATED_AT));

/** R10.22's partial render: three of the four clusters, with the fourth's
 *  namespace named in `meta.loading` rather than in a `partial` key.
 *
 *  `meta.total` is 3, not 4 — the contract counts what the response serves and
 *  names the missing namespace instead, so "attempted" never has to be encoded
 *  in a field that already means "served". */
const PARTIAL_ENV: Envelope<ClusterView> = {
  data: FIXTURE_ENVELOPE.data.filter((c) => c.namespace !== "freeidp"),
  meta: {
    total: FIXTURE_ENVELOPE.data.filter((c) => c.namespace !== "freeidp").length,
    truncated: false,
    generatedAt: FIXTURE_GENERATED_AT,
    loading: ["freeidp"],
  },
};

export const FIXTURE_PARTIAL: FleetResponse = toFleetResponse(PARTIAL_ENV, PRESENTATION);

/** R10.22's second partial case: truncated *and* partial, which is the pair the
 *  spec says the fixture set was missing.
 *
 *  `FIXTURE_PARTIAL` sets `meta.total` to the filtered length with
 *  `truncated: false`, so `total` and `data.length` are equal there and a
 *  banner built from either one reads the same. R8.4 says paging and a partial
 *  render co-occur in contract — with 120 matching and `limit=50`, `total` is
 *  120 and `data.length` is 50 — and only that case separates the two.
 *
 *  Here four clusters match, this page serves two of them, and the other two
 *  (freeidp, open-webui) are named in `loading` because their namespaces are
 *  still in the first discovery pass — so `total: 4` and `data.length: 2` are
 *  both correct and the banner has to pick the second one. */
const TRUNCATED_PARTIAL_ENV: Envelope<ClusterView> = {
  data: FIXTURE_ENVELOPE.data.slice(0, 2),
  meta: {
    total: FIXTURE_ENVELOPE.data.length,
    truncated: true,
    generatedAt: FIXTURE_GENERATED_AT,
    nextCursor: "eyJvZmZzZXQiOjJ9",
    loading: ["freeidp", "open-webui"],
  },
};

export const FIXTURE_TRUNCATED_PARTIAL: FleetResponse =
  toFleetResponse(TRUNCATED_PARTIAL_ENV, PRESENTATION);

/** R10.12's "unavailable (source not configured)".
 *
 *  S266: this used to be `toFleetResponse(FIXTURE_ENVELOPE, PRESENTATION)` —
 *  byte-for-byte the FIXTURE_FLEET call — so the two named states rendered one
 *  image under two filenames and the visual-regression suite screened the fleet
 *  twice. It now has its own envelope (UNAVAILABLE_ENV) and its own presentation
 *  (UNAVAILABLE_PRESENTATION). The cluster set is the full fleet — the test pins
 *  four rows, and the reference environment has exactly four clusters — but the
 *  presentation marks every one of them `unconfigured` with no findings, which is
 *  what "source not configured" means. The shared PRESENTATION gives freeidp a
 *  `failed` source and a disk-pressure finding (live-probe Finding 3), and a
 *  fleet with no metrics source has neither; that is the cell that makes the two
 *  baselines diverge while both still derive as unavailable. */
const UNAVAILABLE_PRESENTATION: Record<string, RowExtras> = {
  "ai-api-gateway/rev-proxy-pg": { metrics: UNCONFIGURED },
  "cookbook/cookbook-pg": { metrics: UNCONFIGURED },
  "freeidp/freeidp-pg": { metrics: UNCONFIGURED },
  "open-webui/open-webui-pg": { metrics: UNCONFIGURED },
};

const UNAVAILABLE_ENV: Envelope<ClusterView> = {
  data: FIXTURE_ENVELOPE.data,
  meta: {
    total: FIXTURE_ENVELOPE.data.length,
    truncated: false,
    generatedAt: FIXTURE_GENERATED_AT,
  },
};

export const FIXTURE_UNAVAILABLE: FleetResponse =
  toFleetResponse(UNAVAILABLE_ENV, UNAVAILABLE_PRESENTATION);

/* ── the PromQL pair (R8.3) ─────────────────────────────────────────────────── */

/** The `/metrics/query` fixture: the published example at
 *  `d72e464:api/openapi.yaml:1254-1263`, written out in TS.
 *
 *  There is no `testdata/api/metrics-query.json` — the Go side has not minted
 *  one — so this is the *other* pin pattern the file already uses.
 *  `FIXTURE_QUERY_SERIES`'s comment names it: when a route has no JSON file, the
 *  fixture is the contract's published example inlined here, and the annotation
 *  is the check. Rename a field on `api.PromQLQueryResponse`
 *  (`internal/api/promql.go:98`) without updating this object and the typecheck
 *  fails; hand `client.test.ts` a malformed one and `parsePromQLQueryResponse`
 *  throws. `value` stays the string `"0.4182"` rather than a number for the
 *  reason `types.ts:1251-1259` gives: Prometheus renders sample values as
 *  strings and a float loses the distinction between `"1.5"` and
 *  `"1.5000000000000002"`. */
export const FIXTURE_METRICS_QUERY: PromQLQueryResponse = {
  promqlResult: {
    resultType: "vector",
    result: [
      {
        metric: {
          namespace: "open-webui",
          cluster: "open-webui-pg",
          datname: "openwebui",
          usename: "app",
        },
        value: [1764209523, "0.4182"],
      },
    ],
  },
};

/** The pgbouncer label set every pooler series carries: the pooler's own
 *  identity plus the two pool dimensions R6.1 keys the `pools_*` families by
 *  (`database`, `user` — `types.ts:1236-1238` lists them).
 *
 *  The pair is the fixture's own, and it has to be: `PoolerView`
 *  (`testdata/api/poolers.json`) describes the *pooler* — its mode, its
 *  parameters, its pods — and carries no database/user pair, so the metrics
 *  surface's pool identity cannot be derived from the payload the Poolers page
 *  renders. That is R6.2's shape, not a fixture gap: the ruling recorded at
 *  `internal/api/poolers.go:25-26` routes R6.1–R6.3 through the metrics surface
 *  instead of through the DTO, so the two payloads meet only on
 *  namespace/cluster/pooler. */
const POOLER_LABELS: Record<string, string> = {
  namespace: "ai-api-gateway",
  cluster: "rev-proxy-pg",
  pooler: "rev-proxy-pg-pooler",
  database: "appdb",
  user: "app",
};

/** One matrix series: the `__name__` label, the pool's labels, and `values`
 *  stepped hourly back from `end`.
 *
 *  `__name__` is here because a recorded series always carries it — the
 *  catalogue's entries are recording rules (`internal/api/promql_catalogue.go:417`
 *  is the one R6.2's row names) and Prometheus puts the rule's output name in
 *  the label set. The two published examples omit it (`d72e464:api/openapi.yaml:1258-1262`
 *  and `d72e464:api/openapi.yaml:1378-1383`), which is why `Poolers.tsx`'s `seriesFor`
 *  falls back to the lone series when a response has one and no `__name__`
 *  rather than requiring the label. */
function poolerSeries(name: string, end: number, values: readonly string[]): PromQLSeries {
  const step = 3600;
  const start = end - (values.length - 1) * step;
  return {
    metric: { __name__: name, ...POOLER_LABELS },
    values: values.map((v, i): SamplePair => [start + i * step, v]),
  };
}

/** The `/metrics/system` fixture, and the reason it is a matrix.
 *
 *  The published example (`d72e464:api/openapi.yaml:1374-1384`) is a one-point vector —
 *  `open-webui-pg`'s `pgsi_cnpg_pg_status` value, one sample. R10.11 asks for
 *  *charts*, and a chart needs a range, so this fixture is the range form of the
 *  same shape: `resultType: matrix`, and each series carries `values` instead of
 *  `value` — the pairing `TestPromQLSeriesMarshalsPerResultType` pins on the Go
 *  side and `types.ts:1240-1246` mirrors.
 *
 *  Nine series, and the nine are not a free choice: they are the four
 *  `pgbouncer_pools_*` families the route's own `x-promql-catalogue` lists at
 *  `d72e464:api/openapi.yaml:1320-1323` and the five `pgbouncer_stats_total_*` families
 *  it lists at `d72e464:api/openapi.yaml:1334-1338` — which is exactly R6.2's metric set
 *  (utilisation) and R6.3's (throughput), and therefore exactly the chart set
 *  R10.11 renders. The values are the fixture's own, chosen to be internally
 *  consistent with the pooler's parameters in `poolers.json`: six hourly points
 *  ending at `FIXTURE_GENERATED_AT`'s epoch, server connections that never
 *  exceed `default_pool_size: 20` (peak 18), and a client/server ratio that
 *  stays under `max_client_conn / default_pool_size` = 20 (peak 13.2). The
 *  counters increase monotonically, because a cumulative counter that goes down
 *  is a counter reset — R6.3's `stats_reset` case, which
 *  `internal/collector/pooler.go:271-281` documents as unrepresentable for
 *  pgbouncer and so the fixture does not fake one. */
export const FIXTURE_METRICS_SYSTEM: PromQLQueryResponse = {
  promqlResult: {
    resultType: "matrix",
    result: [
      poolerSeries("pgsi_pgbouncer_pools_cl_waiting", 1795194720, ["0", "1", "3", "2", "0", "1"]),
      poolerSeries("pgsi_pgbouncer_pools_client_server_ratio", 1795194720, [
        "4.10", "6.75", "13.20", "9.40", "3.80", "5.25",
      ]),
      // R6.2's headline number: `min_over_time(cl_waiting[5m]) > 0`, so the
      // series is a boolean pair and the two true points are the two minutes
      // `cl_waiting` above them is non-zero.
      poolerSeries("pgsi_pgbouncer_pools_saturation", 1795194720, ["0", "0", "1", "1", "0", "0"]),
      poolerSeries("pgsi_pgbouncer_pools_sv_active", 1795194720, ["4", "6", "18", "14", "4", "5"]),
      poolerSeries("pgsi_pgbouncer_stats_total_query_count", 1795194720, [
        "128410", "131902", "135744", "139117", "142860", "146301",
      ]),
      poolerSeries("pgsi_pgbouncer_stats_total_received", 1795194720, [
        "8412093", "8655120", "8930471", "9188302", "9471660", "9720114",
      ]),
      poolerSeries("pgsi_pgbouncer_stats_total_sent", 1795194720, [
        "20411788", "21003344", "21744905", "22360118", "23055471", "23661209",
      ]),
      poolerSeries("pgsi_pgbouncer_stats_total_wait_time", 1795194720, [
        "1042.5", "1067.3", "1121.9", "1160.4", "1204.8", "1233.1",
      ]),
      poolerSeries("pgsi_pgbouncer_stats_total_xact_count", 1795194720, [
        "61208", "62877", "64790", "66412", "68155", "69820",
      ]),
    ],
  },
};

/* ── the Alerts surface (R10.26) ──────────────────────────────────────────── */

/** One `/metrics/query` answer for one alert rule: a vector with a single
 *  sample, which is what an instant evaluation of a rule's `expr` returns.
 *
 *  The labels are the cluster pair and nothing else — the shape the published
 *  examples use (`d72e464:api/openapi.yaml:1258-1262`). No `__name__`: a rule's `expr`
 *  is an expression, not necessarily a recorded series, and `deriveAlertState`
 *  keys off the Record, not the labels. */
function promqlVector(labels: Record<string, string>, at: number, value: string): PromQLQueryResponse {
  return {
    promqlResult: {
      resultType: "vector",
      result: [{ metric: labels, value: [at, value] }],
    },
  };
}

/** The empty answer — a rule whose `expr` matched nothing.
 *
 *  `types.ts:1196-1202` is unusually explicit that this is not `null`: a
 *  successful query that matched nothing answers with `resultType` plus an empty
 *  result array, and `null` means "not an answer". R10.26's inactive state is
 *  the empty array, and its unavailable state is the null. */
function promqlEmpty(): PromQLQueryResponse {
  return { promqlResult: { resultType: "vector", result: [] } };
}

/** The fifteen rules that have an answer, as `[rule, at, value]`.
 *
 *  `at` is the sample's unix seconds, and the whole table is anchored to
 *  `FIXTURE_GENERATED_AT`'s epoch — **1795165920**, which is what
 *  `Date.parse("2026-11-20T09:12:00Z") / 1000` returns — so a test that passes
 *  that same instant as `now` gets a deterministic firing/pending split. The
 *  number is computed from the string rather than remembered: an earlier version
 *  of this table used 1795194720, which is 2026-11-20T**17**:12:00Z, and every
 *  sample sat eight hours in the future of the `now` it was judged against, so
 *  `held` was negative and no rule could ever fire. The split follows Alertmanager's own rule, implemented in
 *  `Alerts.tsx`'s `deriveAlertState`: a sample older than the rule's `for` makes
 *  the alert **firing**, a newer one makes it **pending**. Each row's comment is
 *  the `for:` the rule carries in `chart/templates/prometheusrule.yaml`, so the
 *  fixture and the rule set can be checked against each other by reading one
 *  table.
 *
 *  Five firing, six pending, four inactive (`promqlEmpty`, below) and one
 *  unavailable (`promqlResult: null`) — all four of R10.12's panel states,
 *  per-rule, because R10.26's page is the first surface where the states are a
 *  property of a *row* and not of a fetch. */
const ALERT_SAMPLES: readonly (readonly [rule: string, at: number, value: string])[] = [
  // ── firing: the sample predates now - for ────────────────────────────────
  ["PGSINotScraped", 1795164120, "1"], //        for: 10m, 30 min old  → firing
  ["PGSIClusterUnreachable", 1795164720, "0"], // for:  5m, 20 min old  → firing
  ["PGSICollectorErrors", 1795162320, "7"], //    for: 15m, 60 min old  → firing
  ["PGSIStoreAtCapacity", 1795165020, "3.2"], //  for: 10m, 15 min old  → firing
  ["PGSILockWaitDominant", 1795162320, "0.62"], //for: 30m, 60 min old  → firing
  // ── pending: the sample is newer than now - for ──────────────────────────
  ["PGSIPrimaryUnreachable", 1795165740, "0"], // for:  5m,  3 min old  → pending
  ["PGSIAPILatencyCritical", 1795165320, "2.9"],//for: 15m, 10 min old  → pending
  ["PGSISchedulerQueueSaturated", 1795165620, "0.94"], // for: 10m, 5 min → pending
  ["PGSIStoreNearCapacity", 1795164720, "0.88"], //for: 30m, 20 min old  → pending
  ["PGSICacheHitRatioLow", 1795165320, "0.912"],//for: 30m, 10 min old  → pending
  ["PGSIVersionSkew", 1795165020, "16.4"], //     for: 30m, 15 min old  → pending
];

/** The four rules whose `expr` answered "nothing matched" — inactive. */
const ALERT_INACTIVE: readonly string[] = [
  "PGSIInstanceUnreachable",
  "PGSICollectionRoundSlow",
  "PGSIScrapeTargetDown",
  "PGSISchedulerShedding",
];

/** The one rule with no answer at all: `promqlResult: null`, which
 *  `types.ts:1196-1202` reserves for "not an answer" (an ErrorBody is what the
 *  route really returns in that case, and `parseErrorBody` is what parses it).
 *  R10.12's unavailable state, per row. */
const ALERT_UNAVAILABLE: readonly string[] = ["PGSIAPILatencyHigh"];

/** Every rule in `Alerts.tsx`'s `ALERT_RULES` mapped to its fixture answer:
 *  11 with a sample, 4 empty, 1 null — 16 keys, the same 16 the chart's
 *  `prometheusrule.yaml` publishes.
 *
 *  Keyed by rule name because that is how the page reaches it: `Alerts.tsx`
 *  iterates its own rule list and asks for `FIXTURE_ALERT_METRICS[rule.name]`,
 *  so a rule added to the chart without a fixture entry shows up as `undefined`
 *  and renders unavailable rather than silently disappearing. */
export const FIXTURE_ALERT_METRICS: Record<string, PromQLQueryResponse> = {
  ...Object.fromEntries(ALERT_SAMPLES.map(
    ([rule, at, value]): [string, PromQLQueryResponse] => [
      rule,
      promqlVector({ namespace: "ai-api-gateway", cluster: "rev-proxy-pg" }, at, value),
    ],
  )),
  ...Object.fromEntries(ALERT_INACTIVE.map((rule): [string, PromQLQueryResponse] => [rule, promqlEmpty()])),
  ...Object.fromEntries(ALERT_UNAVAILABLE.map((rule): [string, PromQLQueryResponse] => [rule, { promqlResult: null }])),
};

/* ── the search payload (R10.17) ──────────────────────────────────────────── */

/** GET /api/v1/search — R10.17's palette payload: the term, plus the four
 *  sections the handler composes out of the four routes (`internal/api/search.go:125-131`).
 *  The one fixture here whose body is not a single envelope, and the reason it is
 *  the last one in the file rather than filed with the routes it is made of.
 *
 *  The annotation reaches the JSON through the exported `FIXTURE_SEARCH_WIRE` and
 *  not through `FIXTURE_SEARCH`, which is how `FIXTURE_QUERIES` gets its check too —
 *  `toQueriesResponse`'s first parameter is `Envelope<QueryView>`, and a builder's
 *  *declared return type* would have voided the annotation on the fixture itself.
 *  The wire is exported so `client.test.ts` can stub the http arm with the same
 *  JSON the parser is built from. So `FIXTURE_SEARCH_WIRE`
 *  names the wire shape by hand and the compiler is what checks it: rename
 *  `json:"query"` in `search.go`, or `data`/`meta` in any of the four dto files,
 *  and `make typecheck-web` fails here. `queries` is an intersection because the
 *  envelope plus R3.1's presence report is the whole of `dto.QueriesResponse`,
 *  and a bare `Envelope<QueryView>` would leave `pgStatStatements` unchecked — the
 *  one key `parseQueriesResponse` requires and the generic shell knows nothing about.
 *
 *  One row per section, and every one of them matches the term: the
 *  `ai-api-gateway/rev-proxy-pg` cluster, the `gateway` database, the `gateway`
 *  user and two fingerprints from that cluster. So `truncated` is `false` in all
 *  four metas, no section is a truncation note, and the per-kind cap
 *  (`DEFAULT_SEARCH_OPTIONS.perKind`) is never what a test is looking at. The
 *  `databases` and `users` sections carry the pair R8.4's third amendment makes
 *  mandatory, and `search.json` carries it there too. */
export const FIXTURE_SEARCH_WIRE: {
  query: string;
  clusters: Envelope<ClusterView>;
  databases: Envelope<DatabaseView>;
  users: Envelope<UserView>;
  queries: Envelope<QueryView> & { pgStatStatements: ExtensionPresenceView[] };
} = apiSearchJson;

/** R10.17's corpus, through the parser the live arm runs — the fixture and the
 *  wire answer the same way, which is the property `FIXTURE_ENVELOPE`'s header
 *  argues for the whole file. */
export const FIXTURE_SEARCH: SearchResponse = parseSearchResponse(FIXTURE_SEARCH_WIRE);
