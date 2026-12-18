/* Where the pages get their data from.
 *
 * Sixteen routes, two sources, one interface (R1.5's contract):
 *
 *              http     — GET /api/v1/… on the same origin as the page, plus
 *              the one POST (R4.5's terminate, the only route in the contract
 *              that changes anything). Because the Go binary serves the SPA
 *              itself (R10.1), same-origin is the normal case and no CORS or
 *              base-URL config is needed. The sixteen routes here are sixteen
 *              of the thirty-four the contract marks `x-status: implemented`
 *              (`grep -c 'x-status: implemented' api/openapi.yaml`: 22 at
 *              `62740ed`, 23 since `db265b6`, 28 at `ce5a166`, 31 since
 *              `17abc98`, 32 since `6002a30`, 33 at `33c8834`, 34 since
 *              `5f660ba` — the twenty-third is `/sessions/{pid}/terminate`,
 *              whose entry landed the day this fetcher did, and the
 *              thirty-third is `/search`, R10.17's palette route):
 *              `/clusters`, `/insights/queries`, `/insights/queries/{fp}`,
 *              `/insights/queries/{fp}/plans` (`41282e1`'s entry, answered by
 *              `74c0cd7`), `/insights/queries/series`, `/insights/tags`
 *              (`62740ed`), `/active-queries` (`e6a4921`),
 *              `/sessions/{pid}/terminate`, `/poolers` (`da2d4dc`), the three
 *              dimensions.go routes `/insights/databases`, `/insights/users`,
 *              `/insights/client-addresses`, R8.3's PromQL pair
 *              `/metrics/query` and `/metrics/system`, R5.9's `/events`
 *              (`17abc98`) and R10.17's `/search` (`33c8834`) — one fetcher
 *              each, and every one taken from the shapes the contract states
 *              rather than a shape invented here. The earlier wording here
 *              ("the four routes are the four the contract marks implemented")
 *              was false the moment the fifth fetcher landed; the document now
 *              marks thirty-four.
 *              fixture  — web/src/api/fixtures.ts, which is itself generated
 *              from testdata/api/*.json (R16.8), so the two sources serve the
 *              same bytes through the same parser.
 *
 * The switch is a URL flag (`?fixture=0`) or a build-time env
 * (`VITE_PGSI_API_BASE`), never a code change — so flipping to the live client
 * is a rebuild, not a rewrite.
 *
 * The http path does not cast the response. It parses it (see envelope.ts):
 * `await res.json() as FleetResponse` was how this file shipped an empty Fleet
 * page against a working API, because the cast accepted a body with no
 * `clusters` key and `?? []` turned that into a plausible-looking empty state.
 *
 * It also reads the body as text before parsing it, so a non-JSON error page
 * is an `ApiError` with a status rather than a `SyntaxError` from the parse —
 * see `getJSON`.
 */

import {
  FIXTURE_ACTIVE_QUERIES,
  FIXTURE_EMPTY, FIXTURE_FLEET,
  FIXTURE_QUERY_DETAIL, FIXTURE_QUERY_PLANS, FIXTURE_QUERY_SERIES,
  FIXTURE_QUERIES, FIXTURE_SEARCH,
  FIXTURE_PARTIAL,
  FIXTURE_TRUNCATED_PARTIAL,
  FIXTURE_UNAVAILABLE,
  FIXTURE_TAGS,
  FIXTURE_TERMINATE_SESSION,
  FIXTURE_POOLERS,
  FIXTURE_DATABASES,
  FIXTURE_USERS,
  FIXTURE_CLIENT_ADDRESSES,
  FIXTURE_METRICS_QUERY,
  FIXTURE_METRICS_SYSTEM,
  FIXTURE_EVENTS,
} from "./fixtures";
import {
  ContractError,
  parseActiveQueriesResponse,
  parseClientAddressView,
  parseDatabaseView,
  parseEnvelope,
  parseErrorBody,
  parseEventView,
  parsePlanSampleView, parsePoolerView,
  parsePromQLQueryResponse, parseQueryDetailView,
  parseQueriesResponse,
  parseQuerySeries, parseSearchResponse,
  parseTagView,
  parseTerminateResponse,
  parseUserView,
  toFleetResponse,
} from "./envelope";
import type {
  ActiveQueriesResponse,
  ClientAddressView,
  DatabaseView,
  ErrorCode,
  Envelope,
  EventView,
  FleetResponse,
  PlanSampleView, PoolerView,
  PromQLQueryResponse, QueryDetailView,
  QueryResponse,
  QuerySeriesEnvelope, SearchResponse,
  TagView,
  TerminateResponse,
  UserView,
} from "./types";

export type Source = "http" | "fixture";

/** R10.12's named fixtures, addressable from the URL.
 *
 * `?fixture=partial` renders the partial state without a live API, which is
 * what makes every named state reachable by a URL — the requirement's own
 * wording ("reachable by a stable URL") and the handle R16.7's visual suite
 * uses to screenshot each one. `1`/`true` is the plain fleet fixture. */
export type FixtureName = "fleet" | "empty" | "partial" | "truncated-partial" | "unavailable";

export const FIXTURES: Record<FixtureName, FleetResponse> = {
  fleet: FIXTURE_FLEET,
  empty: FIXTURE_EMPTY,
  partial: FIXTURE_PARTIAL,
  "truncated-partial": FIXTURE_TRUNCATED_PARTIAL,
  unavailable: FIXTURE_UNAVAILABLE,
};

const FIXTURE_NAMES: readonly string[] = [
  "fleet",
  "empty",
  "partial",
  "truncated-partial",
  "unavailable",
];

export interface ClientConfig {
  source: Source;
  /** Base URL for the http source; "" means same-origin. */
  apiBase: string;
  /** Which fixture the fixture source serves; unused by the http source. */
  fixture: FixtureName;
  /** Artificial latency on the fixture source, ms. `?delay=5000` holds the
   *  loading state open long enough to screenshot it (R10.12 names loading as
   *  a state a page must render, and R16.7 needs to reach it). */
  delayMs: number;
}

const DEFAULT_DELAY_MS = 60;
const MAX_DELAY_MS = 60_000;

function parseDelay(raw: string | undefined): number {
  const n = Number(raw);
  if (raw === undefined || raw === "" || !Number.isFinite(n) || n < 0) return DEFAULT_DELAY_MS;
  return Math.min(Math.floor(n), MAX_DELAY_MS);
}

/** Resolve the source from the URL, then the build env, then the default.
 *
 * `?fixture=1` forces the fixture; `?fixture=0` forces the HTTP client;
 * `?fixture=empty|partial|unavailable` picks a named fixture; `?delay=5000`
 * adds latency. The query params win over the env vars because they are the
 * per-load override the e2e suite and a reviewer use without rebuilding.
 */
export function resolveConfig(search: string, env: Record<string, string | undefined>): ClientConfig {
  const params = new URLSearchParams(search);
  const flag = params.get("fixture");
  const base = env.VITE_PGSI_API_BASE ?? "";
  const delayMs = parseDelay(params.get("delay") ?? env.VITE_PGSI_DELAY);

  if (flag === "0" || flag === "false") return { source: "http", apiBase: base, fixture: "fleet", delayMs };
  if (flag !== null && FIXTURE_NAMES.includes(flag)) {
    return { source: "fixture", apiBase: base, fixture: flag as FixtureName, delayMs };
  }
  if (flag === "1" || flag === "true") return { source: "fixture", apiBase: base, fixture: "fleet", delayMs };
  // Default: the fixture. The Phase 1a endpoint is merged now, so this is a
  // choice rather than a block — the fixture is the default because it is the
  // source the R16.7 visual suite pins, and `?fixture=0` on any deployment
  // reaches the live API without a rebuild (IMPLEMENTATION.md §3.3).
  const fromEnv = env.VITE_PGSI_FIXTURE;
  if (fromEnv === "0") return { source: "http", apiBase: base, fixture: "fleet", delayMs };
  if (fromEnv !== undefined && FIXTURE_NAMES.includes(fromEnv)) {
    return { source: "fixture", apiBase: base, fixture: fromEnv as FixtureName, delayMs };
  }
  return { source: "fixture", apiBase: base, fixture: "fleet", delayMs };
}

export interface FetchOptions {
  /** Aborts an in-flight request when the page unmounts or a new one starts. */
  signal?: AbortSignal;
}

/** A tick of latency on the fixture source, so a fixture-backed page resolves on
 *  roughly the schedule the live API sets and the loading state is exercised the
 *  same way in dev as it is against the cluster. `?delay=5000` holds it open long
 *  enough to screenshot (R10.12 names loading as a state a page must render, and
 *  R16.7 waits on it). The http paths skip this — the network is their latency.
 *
 *  Extracted from `fetchFleet` when the other three fetchers landed, so the four
 *  of them share one implementation of "the fixture arm" instead of each
 *  re-deriving it. */
async function delay(cfg: ClientConfig): Promise<void> {
  await new Promise((r) => setTimeout(r, cfg.delayMs));
}

/** `?a=b&c=d` from a param record, dropping the keys the caller left undefined.
 *
 *  A `Record<string, …>` argument rather than a per-route union: one helper
 *  serves four routes, and a union would need a new member every time a route
 *  gets a fetcher — the growing-union pattern `envelope.ts` rejects for the same
 *  reason. The param types below are `type` aliases, not interfaces, because TS
 *  gives a type alias an implicit index signature and an interface not, and an
 *  interface here would not be assignable to the Record.
 *
 *  Dropping undefined matters: `?db=` asks the server about the empty-string
 *  database, which is a different question from asking about no database. Every
 *  R8.4 param is optional, so an unset one is absent from the URL, not empty.
 *
 *  The record's key order *is* the query string's order — `URLSearchParams`
 *  preserves insertion order — so each caller controls the spelling by how it
 *  builds the record, and the fetchers below put a route's required param first
 *  rather than letting a spread decide it. */
function search(params: Record<string, string | number | undefined>): string {
  const usp = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined) usp.set(key, String(value));
  }
  const q = usp.toString();
  return q === "" ? "" : `?${q}`;
}

/** `JSON.parse` reporting failure as `undefined` instead of throwing.
 *
 *  `res.json()` — the call this replaced — threw, and the throw was the bug: a
 *  caller that never receives a value cannot tell "the proxy answered HTML" from
 *  "the request never completed", and the `ApiError` shape every page's error
 *  panel is built on depended on the *body being parseable*, which is a property
 *  of the body and not of the contract. An empty body is `undefined` too:
 *  `JSON.parse("")` throws, and every route here answers 200 with a body, so an
 *  empty one is not a value either. */
function parseJson(text: string): unknown {
  if (text === "") return undefined;
  try {
    return JSON.parse(text) as unknown;
  } catch {
    return undefined;
  }
}

/** The first line of a body, cut to 80 characters. An error message that quotes
 *  a body has to quote it without pasting a whole HTML page into the error panel. */
function preview(text: string): string {
  const first = text.split("\n", 1)[0] ?? "";
  return first.length > 80 ? `${first.slice(0, 80)}…` : first;
}

/** One request path and one failure path, shared by every fetcher in this file.
 *
 *  `request` takes the method; `getJSON` and `postJSON` below are the two named
 *  entries over it. The file was `getJSON` alone until R4.5's terminate made it
 *  six GETs and one POST, and the alternative — a second body read and a second
 *  two-step `ok`/`ApiError` dance, one per verb — is the thing this function's
 *  existence argues against. The method reaches `describeFailure` with it: the
 *  message read `GET → 403 …` for every failure in the app, which was true while
 *  every request was a GET and is a lie about a POST.
 *
 *  The http side used to be inline in `fetchFleet`; one fetcher per route each
 *  repeating the trailing-slash strip, the `accept` header, the body read and the
 *  two-step `ok`/`ApiError` dance is one place per route to get R8.5's error
 *  handling subtly wrong. The sentence here used to count them ("shared by all
 *  four routes"), which is how it went stale the moment the fifth fetcher landed
 *  and again with the sixth — so it names the set instead of numbering it. The
 *  header's count is the one worth numbering, because it quotes the grep that
 *  produces it. The order is the original one — read the body, *then* branch on
 *  `ok` — because the message needs the body to recover R8.5's `code`, and a
 *  404's body is the only place that says whether it was `NotFound` or
 *  `NotReady`.
 *
 *  The body is read as text and then parsed (see `parseJson`), so an HTML 502
 *  from a proxy is an `ApiError` carrying 502 rather than a `SyntaxError`. Both
 *  arms then have to say what an unparseable body means for *them*: a failed
 *  request keeps its status line, a successful one is a contract break. */
async function request(
  cfg: ClientConfig,
  method: "GET" | "POST",
  pathWithQuery: string,
  opts: FetchOptions = {},
): Promise<unknown> {
  const url = `${cfg.apiBase.replace(/\/$/, "")}${pathWithQuery}`;
  const res = await fetch(url, { method, signal: opts.signal, headers: { accept: "application/json" } });
  const text = await res.text();
  const json = parseJson(text);

  if (!res.ok) {
    throw new ApiError(
      res.status,
      describeFailure(method, res.status, res.statusText, json),
      parseErrorBody(json)?.code,
    );
  }
  // A 200 whose body is not JSON is the same family of break as a 200 that is
  // JSON but not an envelope. `parseEnvelope` throws ContractError on that one,
  // so this throws it on this one too rather than handing the caller an
  // `undefined` to cast — which is the original bug wearing a different hat.
  if (json === undefined) {
    throw new ContractError(`${method} ${pathWithQuery} → 200 body is not JSON (${preview(text)})`);
  }
  return json;
}

/** The read verb — every GET route in this file goes through it. */
async function getJSON(cfg: ClientConfig, pathWithQuery: string, opts: FetchOptions = {}): Promise<unknown> {
  return request(cfg, "GET", pathWithQuery, opts);
}

/** The write verb, for the one route in the contract that mutates a Postgres
 *  instance. It takes no body argument because that route has no `requestBody`:
 *  the doc's own reason is that one parameter set describes both session routes,
 *  and a body repeating what the path and query already carry would be a second
 *  copy inside one request. */
async function postJSON(cfg: ClientConfig, pathWithQuery: string, opts: FetchOptions = {}): Promise<unknown> {
  return request(cfg, "POST", pathWithQuery, opts);
}

/** Fetch the fleet snapshot from the configured source. */
export async function fetchFleet(cfg: ClientConfig, opts: FetchOptions = {}): Promise<FleetResponse> {
  if (cfg.source === "fixture") {
    await delay(cfg);
    return FIXTURES[cfg.fixture];
  }

  // Throws ContractError if the body is not an Envelope — the check that the
  // old cast skipped. No `?? []` anywhere on this path: an empty fleet has to
  // be an empty `data` array, never a missing key.
  return toFleetResponse(parseEnvelope(await getJSON(cfg, "/api/v1/clusters", opts)));
}

/* ── the query routes ───────────────────────────────────────────────────────
 *
 * Three fetchers for the three `/insights/queries*` routes — which were the
 * whole implemented set besides `/clusters` when this section was written and are
 * now a subset of it, since `/insights/tags` and `/active-queries` have sections
 * below. Each one's parameters come from that route's own
 * `parameters:` list — not from a shape invented here — for the same reason
 * `fixtures.ts` imports the JSON instead of retyping it: a second copy of a
 * contract is the bug, and a fetcher that accepts a parameter the route does not
 * take is a second copy of the request half of it. */

/** `GET /api/v1/insights/queries` — R3.2's table, R9.5's top-N page.
 *
 *  R8.4's `Namespace/Cluster/DB/From/To/Limit/Sort/Cursor` set, every one of
 *  them optional. `limit` is passed through, never clamped: R8.10 fixes the
 *  default at 50 and the maximum at 500 and rules that above the maximum the
 *  answer is `InvalidRequest`, not a silent clamp — "a client that asks for 5000
 *  learns about it instead of getting 500". Clamping here would replace the
 *  server's answer with the client's opinion, which is the thing R8.10 forbids.
 *
 *  `sort` is a plain string here, not an enum: the route's `Sort` component is
 *  `type: string` with no `enum:` (the sort keys are R8.10's per-endpoint list,
 *  and the stable secondary key — `queryid` — is implicit, not a parameter), so
 *  an enum in the client would be a stricter contract than the published one. */
export type QueryListParams = {
  namespace?: string;
  cluster?: string;
  db?: string;
  from?: string;
  to?: string;
  limit?: number;
  sort?: string;
  cursor?: string;
};

export async function fetchQueries(
  cfg: ClientConfig,
  params: QueryListParams = {},
  opts: FetchOptions = {},
): Promise<QueryResponse> {
  if (cfg.source === "fixture") {
    // The one query fixture the contract has, and the params are ignored on this
    // arm exactly as `fetchFleet` ignores them when serving a fleet fixture:
    // R10.12's named states are fleet-side, so there is no named set to choose
    // between here. The two arms reach `QueryResponse` (web/src/api/types.ts:1122) by
    // different functions — this one returns the `FIXTURE_QUERIES` constant, which
    // fixtures.ts builds with `toQueriesResponse(apiQueriesJson,
    // apiQueriesJson.pgStatStatements)`, and the http arm parses with
    // `parseQueriesResponse` — because the wire body has a third key the generic
    // envelope does not carry. Since `ae9cc86` the fixture's presence rows are the
    // json's four, not the `[]` the builder's default used to hand back; the live
    // route still answers `[]` (`internal/api/queries.go:218`).
    await delay(cfg);
    return FIXTURE_QUERIES;
  }
  const json = await getJSON(cfg, `/api/v1/insights/queries${search(params)}`, opts);
  return parseQueriesResponse(json);
}

/** `GET /api/v1/insights/queries/{fingerprint}` — R10.7's payload.
 *
 *  All three fields are required, and the route's own description is the reason:
 *  `namespace` and `cluster` are required here and optional on the list, because
 *  R3.4 makes a fingerprint canonical *within* a cluster, so the pair is what
 *  turns `{fingerprint}` into a row. The list uses them as filters; this route
 *  uses them as half of the key. That is also why the fingerprint is a path
 *  segment and gets `encodeURIComponent` — the same encoding `routes.ts`'s
 *  `buildPath` applies to the URL side, so a fingerprint with a `%` in it
 *  addresses the same row from both.
 *
 *  The fixture arm answers every fingerprint with `FIXTURE_QUERY_DETAIL`, the
 *  only detail fixture there is; the http arm is the one that can answer 404,
 *  and per the route's description it answers 404 `NotFound` for every
 *  fingerprint until Phase 3's store is assigned to `Config.QueryDetail`. */
export type QueryDetailParams = {
  fingerprint: string;
  namespace: string;
  cluster: string;
};

export async function fetchQueryDetail(
  cfg: ClientConfig,
  params: QueryDetailParams,
  opts: FetchOptions = {},
): Promise<QueryDetailView> {
  if (cfg.source === "fixture") {
    await delay(cfg);
    return FIXTURE_QUERY_DETAIL;
  }
  // The fingerprint is the path segment; the other two are the query string.
  const { fingerprint, ...scope } = params;
  const json = await getJSON(
    cfg,
    `/api/v1/insights/queries/${encodeURIComponent(fingerprint)}${search(scope)}`,
    opts,
  );
  // Not `parseEnvelope`: this route's 200 is a bare object, so the check is
  // `parseQueryDetailView`'s own — which is why that function exists rather
  // than this call being the one place in the file that casts a body.
  return parseQueryDetailView(json);
}

/** R10.15's range vocabulary as the API spells it.
 *
 *  Mirrors `internal/api/series.go:63-68`'s constants and the openapi `Range`
 *  enum (`[1h, 6h, 1d, 7d, 30d, custom]`, default `1h`).
 *
 *  `state/urlState.ts`'s `TimeRange` is this list minus `custom` — A3's ruling
 *  on R10.15 phased `custom` with the auto-refresh-disable rule the same cell
 *  welds it to, so the UI offers five presets while the API has six. The fetcher
 *  keeps its own type rather than importing the UI's because the request is the
 *  API's, and because importing it would have to import the five-member version
 *  until `custom` lands. When it does, the two sets are identical and this type
 *  can become `TimeRange` — the phasing note is the only thing keeping them apart. */
export type SeriesRange = "1h" | "6h" | "1d" | "7d" | "30d" | "custom";

/** `GET /api/v1/insights/queries/series` — R8.11's batch.
 *
 *  `fingerprints` is required — an empty list is `InvalidRequest`, not an empty
 *  page — and capped at `internal/api/series.go:56`'s `MaxBatchFingerprints` (50). Above the
 *  cap the server answers `InvalidRequest` rather than truncating, so this joins
 *  the array and does not slice it to 50: a client that sends 80 and gets 50
 *  cannot tell "30 of them have no data" from "you were cut off", which is
 *  R8.10's reason for forbidding the clamp on the batch parameter too.
 *
 *  `range` is omitted when unset so the server's `1h` default applies rather
 *  than an empty string. On a preset the `from`/`to` pair is ignored rather than
 *  rejected; with `range=custom` both bounds become required, which the server
 *  enforces and this type cannot say — encoding "required when custom" would
 *  mean a discriminated union over one field's two states, and the parser in
 *  `series.go` is where that rule is actually checked. */
export type QuerySeriesParams = {
  fingerprints: readonly string[];
  range?: SeriesRange;
  namespace?: string;
  cluster?: string;
  db?: string;
  from?: string;
  to?: string;
};

/** R8.11's batched series fetch — the one call that fills R10.6's sparkline
 *  column and the one R10.7's detail chart reuses with a batch of one.
 *
 *  Returns `QuerySeriesEnvelope` — `dto.QuerySeriesEnvelope` verbatim, the
 *  alias over `Envelope<QuerySeries>` (web/src/api/types.ts:728), not a re-typed copy of
 *  it — because the route serves the generic envelope and the alias is its
 *  published name on both sides. `points` is `[]` and never null (R8.3):
 *  `parseEnvelope(json, parseQuerySeries)` is what enforces it, since
 *  `parseQuerySeries` requires the key and requires it to be an array, so a
 *  `"points": null` from the server throws here instead of plotting a hole the
 *  UI cannot tell from a real zero. */
export async function fetchQuerySeries(
  cfg: ClientConfig,
  params: QuerySeriesParams,
  opts: FetchOptions = {},
): Promise<QuerySeriesEnvelope> {
  if (cfg.source === "fixture") {
    await delay(cfg);
    return FIXTURE_QUERY_SERIES;
  }
  const { fingerprints, ...rest } = params;
  // `fingerprints` first, then the optionals in the order the type declares them:
  // `search` emits the record's own key order, and `{ ...rest, fingerprints }`
  // would put `range` ahead of the one param the route requires.
  const json = await getJSON(
    cfg,
    `/api/v1/insights/queries/series${search({ fingerprints: fingerprints.join(","), ...rest })}`,
    opts,
  );
  return parseEnvelope(json, parseQuerySeries);
}

/* ── the tags route ───────────────────────────────────────────────────────── */

/** `GET /api/v1/insights/tags` — R3.12's tag rollups over HTTP, R10.3's Tags tab.
 *
 *  The route `62740ed` promoted out of the document's x-planned-paths list, and
 *  the fetcher that left behind: `fixtures.ts` had the typed fixture and
 *  `types.ts` had the row type for a month before anything in this file returned
 *  one. Per R16.8 it returns exactly the `Envelope<TagView>` the fixture is
 *  annotated with — there is no `TagsResponse` presentation type to build, so
 *  this is the one list fetcher whose two arms hand back `parseEnvelope`'s own
 *  value with no builder between them. `fetchFleet` and `fetchQueries` have
 *  `toFleetResponse`/`toQueriesResponse` because their presentation types differ
 *  from the wire; here the two are the same type, and inventing a third name for
 *  it would be the second copy R16.8 exists to prevent.
 *
 *  The caller arrives with the Tags page itself (`routes.ts`'s tags row still has
 *  `component: null`, which is A6's phase-5 half to flip); the fetcher lands
 *  first so the page has a contract-shaped call to make rather than one it
 *  invents at the boundary.
 *
 *  Params are the route's own eight — `Namespace`, `Cluster`, `DB`, `From`, `To`,
 *  `Limit`, `Sort`, `Cursor`, every one `$ref`'d from `components/parameters` and
 *  every one `required: false` — written out rather than aliased to
 *  `QueryListParams`. Structurally the two are identical today, and aliasing them
 *  would make the queries route's shape the contract for this one: the pair
 *  drifts the first time either route gains a param, and the two routes' `sort`
 *  key sets already differ (this route's entry lists all twenty of TagView's
 *  json tags as sort keys where the queries entry curates a subset), so one
 *  shared type would be a stricter contract than one of the two published ones.
 *  `limit` is passed through unclamped for R8.10's reason, stated in full on
 *  `QueryListParams`. */
export type TagsParams = {
  namespace?: string;
  cluster?: string;
  db?: string;
  from?: string;
  to?: string;
  limit?: number;
  sort?: string;
  cursor?: string;
};

export async function fetchTags(
  cfg: ClientConfig,
  params: TagsParams = {},
  opts: FetchOptions = {},
): Promise<Envelope<TagView>> {
  if (cfg.source === "fixture") {
    // Params ignored on this arm, as every fixture arm ignores them: there is one
    // tags fixture, and it is not one of R10.12's named fleet states, so there is
    // nothing to select between.
    await delay(cfg);
    return FIXTURE_TAGS;
  }
  const json = await getJSON(cfg, `/api/v1/insights/tags${search(params)}`, opts);
  return parseEnvelope(json, parseTagView);
}

/* ── the poolers route ────────────────────────────────────────────────────── */

/** `GET /api/v1/poolers` — R8.2's pgbouncer poolers, flattened out of the
 *  cluster nesting (`da2d4dc`).
 *
 *  The body is the generic `Envelope<PoolerView>` and this signature says so
 *  inline, the way `fetchTags` writes `Envelope<TagView>`: types.ts names an
 *  envelope instantiation only where Go names one too — `QuerySeriesEnvelope`
 *  mirrors `internal/api/series.go:96`'s alias, and it is the one of the document's eight
 *  `*Envelope` schemas with a TS counterpart. `dto` has no `PoolerEnvelope`
 *  alias (`17abc98:api/openapi.yaml:4143` says so in as many words: the schema exists
 *  because OpenAPI 3.0 cannot `$ref` a generic), so minting a `PoolersResponse`
 *  here would be the invention `TerminateResponse`'s header forbids — a name
 *  invented on this side for a body the contract never names — and
 *  `QuerySeriesEnvelope`'s header forbids in the same breath: a name that exists
 *  so a document has something to `$ref` must not become a second hand-written
 *  copy of R8.4's envelope. This route also has no presentation layer to need
 *  one (no `PoolerRow`: nothing here is computed the way `health` is), which is
 *  the difference between `fetchTags` and `fetchFleet` and the reason the tags
 *  fetcher is the shape copied.
 *
 *  The eight params are R8.4's uniform list, field-for-field what `TagsParams`
 *  declares, and the reason for a second type is the reason `TagsParams` gives
 *  for not sharing with `QueryListParams`: the routes' `sort` vocabularies
 *  differ. This route accepts the seven keys `poolersQuerySpec` lists
 *  (`internal/api/poolers.go:107` — namespace, name, cluster, type, poolMode,
 *  phase, instances) where tags' entry lists twenty, so one shared type would
 *  be a stricter contract than either published one. `limit` passes through
 *  unclamped for R8.10's reason, stated on `QueryListParams`. */
export type PoolersParams = {
  namespace?: string;
  cluster?: string;
  db?: string;
  from?: string;
  to?: string;
  limit?: number;
  sort?: string;
  cursor?: string;
};

export async function fetchPoolers(
  cfg: ClientConfig,
  params: PoolersParams = {},
  opts: FetchOptions = {},
): Promise<Envelope<PoolerView>> {
  if (cfg.source === "fixture") {
    // Params ignored on this arm, as every fixture arm ignores them: there is
    // one poolers fixture — the one pooler `clusters.json` nests inside
    // ai-api-gateway/rev-proxy-pg — so there is nothing to select between.
    await delay(cfg);
    return FIXTURE_POOLERS;
  }
  const json = await getJSON(cfg, `/api/v1/poolers${search(params)}`, opts);
  return parseEnvelope(json, parsePoolerView);
}

/* ── the active-queries route ─────────────────────────────────────────────── */

/** `GET /api/v1/active-queries` — R4.1's live sessions, R4.1's scorecard,
 *  R4.4's blocking chains, in one body.
 *
 *  Both params are required on the route — `pg_stat_activity` is per-instance,
 *  so the route names one cluster's sessions and cannot answer for the fleet —
 *  which is why this fetcher takes them as required fields rather than the
 *  all-optional bag `QueryListParams` is. A params type with optional fields on
 *  a route whose two params are both required is a second copy of the request
 *  half that lets a caller build a URL the server answers with
 *  `InvalidRequest`.
 *
 *  The return type is the named `ActiveQueriesResponse`, not
 *  `Envelope<SessionView>` — see types.ts for the route's own reason — so this
 *  is the one fetcher that does not go through `parseEnvelope`. */
export type ActiveQueriesParams = {
  namespace: string;
  cluster: string;
};

export async function fetchActiveQueries(
  cfg: ClientConfig,
  params: ActiveQueriesParams,
  opts: FetchOptions = {},
): Promise<ActiveQueriesResponse> {
  if (cfg.source === "fixture") {
    // Params ignored on this arm, exactly as `fetchFleet` ignores them when
    // serving a fleet fixture: there is one active-queries fixture, so there is
    // no named set to choose between.
    await delay(cfg);
    return FIXTURE_ACTIVE_QUERIES;
  }
  const json = await getJSON(cfg, `/api/v1/active-queries${search(params)}`, opts);
  return parseActiveQueriesResponse(json);
}

/* ── the sessions route ─────────────────────────────────────────────────────
 *
 * R4.5's terminate, and the first write in this file: the six fetchers above are
 * all GETs. It is named for the route's own `operationId` rather than with the
 * `fetch` prefix the reads carry, because that prefix marks a read and this call
 * ends a backend's life. */

/** `POST /api/v1/sessions/{pid}/terminate` — R4.5's Terminate connection, the
 *  action behind R12.8's `--allow-actions` gate.
 *
 *  All four parameters the route publishes are required here, and that is the
 *  doc's shape rather than one invented on this side: `pid` is the path segment,
 *  `namespace` and `cluster` are the query pair that makes a pid identify a
 *  session at all (`pg_stat_activity` is per-instance, so a pid alone is unique
 *  only within one instance — the same reason R4.1's GET takes the same two), and
 *  `confirm` is R4.5's "requiring a confirmed UI action" as the client's own
 *  statement of a dialog R10.8 owns, which the server cannot observe.
 *
 *  `confirm` is typed as the literal `"true"` for the same reason `SeriesRange`
 *  is a union of the route's enum members: the schema is
 *  `{type: string, enum: ["true"]}` and anything else answers 400
 *  `InvalidRequest`. Making it optional — or a `boolean`, which is what a UI
 *  state naturally holds — would let a caller POST without confirming and learn
 *  about it from the server, which is the class of thing a param type exists to
 *  prevent. A caller that has not shown the dialog cannot spell the argument. */
export type TerminateSessionParams = {
  pid: number;
  namespace: string;
  cluster: string;
  confirm: "true";
};

export async function terminateSession(
  cfg: ClientConfig,
  params: TerminateSessionParams,
  opts: FetchOptions = {},
): Promise<TerminateResponse> {
  if (cfg.source === "fixture") {
    // Params ignored on this arm, as on the other two fetchers that takes them:
    // there is one terminate fixture, so there is nothing for the params to
    // select. It answers with its own pid (48213) rather than the requested one,
    // which is the fixture arm's general property — the reason the live arm's
    // echoed `pid` is the field a page should trust over the one it sent.
    await delay(cfg);
    return FIXTURE_TERMINATE_SESSION;
  }
  // `pid` is the path segment and the other three are the query string, in the
  // order the doc lists them. No request body: the route has none, for the
  // reason `postJSON` gives.
  const { pid, ...query } = params;
  const json = await postJSON(cfg, `/api/v1/sessions/${pid}/terminate${search(query)}`, opts);
  return parseTerminateResponse(json);
}

/* ── the databases route ──────────────────────────────────────────────────── */

/** `GET /api/v1/insights/databases` — R3.7's by-database rollup over HTTP,
 *  R10.3's Databases tab (`5f660ba:api/openapi.yaml:2142`).
 *
 *  The first of three dimensions.go fetchers, and the last published list route
 *  to get one. The route has had a Go handler since `0147824`, a document entry
 *  since the r8.2-catalogue listed it, and `x-status: implemented` since the
 *  entry moved up to `paths`; `web/src/api/types.ts:946`
 *  has the row type and `web/src/api/fixtures.ts:154` the fixture — and until this commit
 *  nothing in this file returned one, so the Databases page had nothing
 *  contract-shaped to call. That is the gap `fetchTags:543` documents for its own
 *  route ("the fetcher lands first so the page has a contract-shaped call to make
 *  rather than one it invents at the boundary"), and it is the half of A6's
 *  phase-5 work that `web/src/routes.ts:245`'s `component: null` is waiting on.
 *
 *  Like the tags fetcher, this route's presentation type and wire type are the
 *  same type, so there is no `DatabasesResponse` to build and no builder to write
 *  it: `Envelope<DatabaseView>` inline, for the reason `fetchPoolers:599` gives
 *  at length — the document's `DatabasesEnvelope` (`60cedf8:api/openapi.yaml:6528`)
 *  exists only because OpenAPI 3.0 cannot `$ref` a generic, and a TS alias for it
 *  would be a second hand-written copy of R8.4's envelope.
 *
 *  Params are the route's own eight, `$ref`'d from `components/parameters` and
 *  every one `required: false`, and the reason for a third identical shape is the
 *  reason `fetchPoolers:599` gives for the second: the sort vocabularies differ.
 *  This route's entry lists all twelve of the DTO's json tags as sort keys —
 *  `database`, the eight load columns, `lockWaitMs` and the `namespace`/`cluster`
 *  pair — where tags' entry lists twenty and poolers' seven. `db` is the one param
 *  that reads oddly on a
 *  by-database rollup, filtering a group-by-database list by database, and it is
 *  there because R8.4's list is uniform across every list route — which is what
 *  lets one param object move between tabs. `limit` passes through unclamped for
 *  R8.10's reason, stated on `QueryListParams`. */
export type DatabasesParams = {
  namespace?: string;
  cluster?: string;
  db?: string;
  from?: string;
  to?: string;
  limit?: number;
  sort?: string;
  cursor?: string;
};

export async function fetchDatabases(
  cfg: ClientConfig,
  params: DatabasesParams = {},
  opts: FetchOptions = {},
): Promise<Envelope<DatabaseView>> {
  if (cfg.source === "fixture") {
    // Params ignored on this arm, as every fixture arm ignores them: there is
    // one databases fixture — the six rows `testdata/api/databases.json`
    // carries — so there is nothing for the params to select.
    await delay(cfg);
    return FIXTURE_DATABASES;
  }
  const json = await getJSON(cfg, `/api/v1/insights/databases${search(params)}`, opts);
  return parseEnvelope(json, parseDatabaseView);
}

/* ── the users route ──────────────────────────────────────────────────────── */

/** `GET /api/v1/insights/users` — R3.7's by-user rollup over HTTP, R10.3's Users
 *  tab (`0147824:api/openapi.yaml:2149`).
 *
 *  Same shape as `fetchDatabases:750`, which carries the reasoning for the pair:
 *  the generic envelope written inline because `dto` names no `UsersEnvelope`
 *  alias, and a per-route params type because the routes' sort vocabularies
 *  differ — this entry lists all twelve of the DTO's json tags, starting at
 *  `userName` (`internal/api/dto/dimensions.go:119`).
 *
 *  The one spelling note worth carrying here, because it is the field a caller
 *  gets wrong: the param and the row key are `userName`, not `user`. The route's
 *  own description at `0147824:api/openapi.yaml:2163-2164` settles it — the field names
 *  the `pg_roles`/`pg_stat_activity` role column, `TagView`'s `user` is the other
 *  vocabulary's spelling of the same idea, and the entry keeps both because two
 *  strings answer two questions. A caller that passes `{ user: "app" }` to this
 *  route sends a param the server ignores, and gets an unfiltered page rather
 *  than an error. */
export type UsersParams = {
  namespace?: string;
  cluster?: string;
  db?: string;
  from?: string;
  to?: string;
  limit?: number;
  sort?: string;
  cursor?: string;
};

export async function fetchUsers(
  cfg: ClientConfig,
  params: UsersParams = {},
  opts: FetchOptions = {},
): Promise<Envelope<UserView>> {
  if (cfg.source === "fixture") {
    // Params ignored on this arm: one users fixture, the five rows
    // `testdata/api/users.json` carries.
    await delay(cfg);
    return FIXTURE_USERS;
  }
  const json = await getJSON(cfg, `/api/v1/insights/users${search(params)}`, opts);
  return parseEnvelope(json, parseUserView);
}

/* ── the client-addresses route ───────────────────────────────────────────── */

/** `GET /api/v1/insights/client-addresses` — R3.7's by-client-address rollup
 *  over HTTP, R10.3's Client Addresses tab (`0147824:api/openapi.yaml:2273`).
 *
 *  The third dimensions.go fetcher, same shape as `fetchDatabases:750` and
 *  `fetchUsers:796`; the sort keys are the twelve json tags starting at
 *  `clientAddress` (`internal/api/dto/dimensions.go:171`).
 *
 *  This is R6.4's (b) — the dimension the entry at `0147824:api/openapi.yaml:2291-2292`
 *  quotes Cloud SQL as modelling separately — and `0147824:api/openapi.yaml:2295-2297` is
 *  explicit that whether a row's address is a real IP, the literal `local`, or
 *  absent is decided by `--pooler-attribution` when the rows are produced, not
 *  here. So this fetcher's job is the envelope and nothing else: no address
 *  parsing, no CIDR grouping, no `local` special case. A client that normalised
 *  the address client-side would be a second implementation of R6.4 with no
 *  access to the config that governs it. */
export type ClientAddressesParams = {
  namespace?: string;
  cluster?: string;
  db?: string;
  from?: string;
  to?: string;
  limit?: number;
  sort?: string;
  cursor?: string;
};

export async function fetchClientAddresses(
  cfg: ClientConfig,
  params: ClientAddressesParams = {},
  opts: FetchOptions = {},
): Promise<Envelope<ClientAddressView>> {
  if (cfg.source === "fixture") {
    // Params ignored on this arm: one fixture, the three rows
    // `testdata/api/client-addresses.json` carries.
    await delay(cfg);
    return FIXTURE_CLIENT_ADDRESSES;
  }
  const json = await getJSON(
    cfg,
    `/api/v1/insights/client-addresses${search(params)}`,
    opts,
  );
  return parseEnvelope(json, parseClientAddressView);
}

/* ── the PromQL pair (R8.3) ───────────────────────────────────────────────── */

/** The five query params both halves of R8.3's pair publish, named as the
 *  contract names them.
 *
 *  One type for two routes because the two routes publish one identical list:
 *  `/metrics/query`'s `parameters:` at `d72e464:api/openapi.yaml:1240-1245` and
 *  `/metrics/system`'s at `d72e464:api/openapi.yaml:1362-1367` are the same five `$ref`s
 *  in the same order (`PromQLQuery`, `Parent`, `Resource`, `StartTime`,
 *  `EndTime`), so a second type would be a second copy of a published contract
 *  with nothing in it that differs — the thing R16.8 exists to stop. The
 *  sibling `PoolersParams` and `TagsParams` are separate types *because* their
 *  `sort` vocabularies differ; here nothing differs, so `MetricsSystemParams`
 *  below is an alias, not a duplicate.
 *
 *  `promqlQuery` is required (the route's only required param) and its value is
 *  a catalogue name from the route's own `x-promql-catalogue` list or the exact
 *  PromQL behind one — `d72e464:api/openapi.yaml:1237` says so for `/metrics/query`, and
 *  anything else is 404 `PromQLUnavailable` unless a Prometheus is configured.
 *  `parent`/`resource` are the cluster pair every R8.3 read is scoped to, in the
 *  same shape `clusterPairFrom` already produces for the envelope routes. */
export type MetricsQueryParams = {
  promqlQuery: string;
  parent?: string;
  resource?: string;
  startTime?: string;
  endTime?: string;
};

/** The `/metrics/system` half's params. An alias of `MetricsQueryParams` rather
 *  than a copy, for the reason given there. */
export type MetricsSystemParams = MetricsQueryParams;

/** `GET /api/v1/metrics/query` — R8.3's first half: the query-side PromQL
 *  surface, whose catalogue is the per-query (top-N) rollups plus the derived
 *  cache-hit ratio (`d72e464:api/openapi.yaml:1236`).
 *
 *  The pgbouncer families are *not* in this route's catalogue — they are
 *  catalogued under `/metrics/system` — so a page that wants pooler metrics
 *  calls `fetchMetricsSystem`, not this one. Both fetchers exist because the
 *  contract publishes both routes and R10.1's rule is one fetcher per route. */
export async function fetchMetricsQuery(
  cfg: ClientConfig,
  params: MetricsQueryParams,
  opts: FetchOptions = {},
): Promise<PromQLQueryResponse> {
  if (cfg.source === "fixture") {
    // Params ignored on this arm, as every fixture arm ignores them: one
    // fixture per route, and there is no `testdata/api/metrics-query.json` —
    // fixtures.ts composes both from the published examples
    // (`d72e464:api/openapi.yaml:1254-1263` here, `d72e464:api/openapi.yaml:1374-1384` for the
    // system half), which is the inlined-example pattern `client.test.ts`
    // documents for `QuerySeriesEnvelope` until the Go side mints the files.
    await delay(cfg);
    return FIXTURE_METRICS_QUERY;
  }
  const json = await getJSON(cfg, `/api/v1/metrics/query${search(params)}`, opts);
  return parsePromQLQueryResponse(json);
}

/** `GET /api/v1/metrics/system` — R8.3's second half: R9.7's system family,
 *  which is R5.2's DB metric set plus the parsed `cnpg_*` values re-exported
 *  under `pgsi_` (`33c8834:api/openapi.yaml:1485-1487`).
 *
 *  This is the route the Poolers page (R10.11) reads its charts from: the four
 *  `pgbouncer_pools_*` and five `pgbouncer_stats_total_*` families R6.1/R6.3
 *  name are in this route's `x-promql-catalogue` at
 *  `d72e464:api/openapi.yaml:1320-1323` and `d72e464:api/openapi.yaml:1334-1338`, not in
 *  `/metrics/query`'s. */
export async function fetchMetricsSystem(
  cfg: ClientConfig,
  params: MetricsSystemParams,
  opts: FetchOptions = {},
): Promise<PromQLQueryResponse> {
  if (cfg.source === "fixture") {
    // Params ignored on this arm, same reason as the route above.
    await delay(cfg);
    return FIXTURE_METRICS_SYSTEM;
  }
  const json = await getJSON(cfg, `/api/v1/metrics/system${search(params)}`, opts);
  return parsePromQLQueryResponse(json);
}

/* ── the events route ─────────────────────────────────────────────────────── */

/** R8.4's eight, `$ref`'d from `components/parameters` at
 *  `17abc98:api/openapi.yaml:2712-2719`, every one of them `required: false`. That is
 *  this route's decision and not a default inherited from the component:
 *  `internal/api/events.go:140` says so in as many words — "the route takes all
 *  eight shared parameters with none inlined as required" — because a
 *  fleet-wide request that merges every cluster's events into one time-ordered
 *  stream is a real answer here, and `EventView.subject` is what keeps a merged
 *  row attributable (`internal/api/dto/events.go:116-122`).
 *
 *  The reason for a fifth per-route shape is the reason `PoolersParams:587`
 *  gives for the second and `DatabasesParams:738` for the third: the routes'
 *  `sort` vocabularies differ, so one shared type would be a stricter contract
 *  than any of the published ones. This route's vocabulary is
 *  `eventsListQuerySpec`'s `Sorts` list (`internal/api/events.go:128-132`) —
 *  exactly the seven `EventView` json tags, `namespace`, `cluster`, `class`,
 *  `at`, `reason`, `subject`, `detail`, curated by being the field list — where
 *  poolers' spec lists seven and databases' twelve. `sort` stays a plain string for the reason
 *  `QueryListParams:351` gives: the `Sort` component (`17abc98:api/openapi.yaml:3319`)
 *  is `type: string` with no `enum:`, so an enum here would be stricter than the
 *  published contract, and the route's default (`-at`, newest first, from
 *  `internal/api/events.go:130-131`) is the server's, not something this side
 *  spells. `limit` passes through unclamped for R8.10's reason, stated there too. */
export type EventsParams = {
  namespace?: string;
  cluster?: string;
  db?: string;
  from?: string;
  to?: string;
  limit?: number;
  sort?: string;
  cursor?: string;
};

/** `GET /api/v1/events` — R5.9's timeline, R8.2's last catalogue row, served by
 *  `17abc98` (`17abc98:api/openapi.yaml:2666`).
 *
 *  The body is the generic `Envelope<EventView>` and this signature says so
 *  inline. Go does name an alias for it — `internal/api/events.go:99`'s
 *  `EventsEnvelope = dto.Envelope[dto.EventView]`, whose own header says the
 *  name exists only so the document has something to `$ref`
 *  (`internal/api/events.go:95-98`) — and the TS side declines it anyway, the way
 *  `fetchDatabases:750` declines the one `internal/api/databases.go:74` has: a
 *  TS alias over `Envelope<T>` is a second hand-written copy of R8.4's envelope,
 *  and `Envelope<EventView>` is the definition. `web/src/api/types.ts:800`'s
 *  `QuerySeriesEnvelope` is the
 *  one named instance in types.ts and its header gives that same reason for
 *  being an alias rather than a restatement; the newer routes write the generic
 *  inline, which is what this one follows.
 *
 *  The fixture arm ignores `params` like every other arm does — one fixture,
 *  `testdata/api/events.json`, five rows, one per `EventClass` — and returns it
 *  with no parsing, which is the arm's general property that `fetchQueries:363`
 *  documents: the constant is the imported JSON — plus the pair `fixtures.ts`
 *  fills for R8.4's amendment, the same construction the other four rollup
 *  fixtures use — so the fixture arm cannot disagree with the wire shape while
 *  the http arm can. The http arm runs
 *  `parseEnvelope(json, parseEventView)` (`web/src/api/envelope.ts:1324`), which
 *  is the shortest row parser in that file for the reason its own docblock gives:
 *  `dto.EventView` has no `omitempty` anywhere, so there is no
 *  `requireIfPresent` to call and an absent `subject` is a contract break rather
 *  than an empty one. */
export async function fetchEvents(
  cfg: ClientConfig,
  params: EventsParams = {},
  opts: FetchOptions = {},
): Promise<Envelope<EventView>> {
  if (cfg.source === "fixture") {
    await delay(cfg);
    return FIXTURE_EVENTS;
  }
  const json = await getJSON(cfg, `/api/v1/events${search(params)}`, opts);
  return parseEnvelope(json, parseEventView);
}

export type QueryPlansParams = {
  fingerprint: string;
  namespace: string;
  cluster: string;
};

/** `GET /api/v1/insights/queries/{fingerprint}/plans` — R3.10's captured plans.
 *  The entry is `1c78f88:api/openapi.yaml:1902` (`operationId: getQueryPlans`); the
 *  handler stopped answering from `internal/api/query_plans.go:130`'s
 *  `emptyQueryPlansSource` when `74c0cd7` added `internal/store/query_plans.go`
 *  and `cmd/pgsi/main.go:913` assigned it to `Config.QueryPlans`, which is what
 *  makes this fetcher return rows instead of the empty envelope.
 *
 *  `QueryPlansParams` is its own type and not an alias of `QueryDetailParams`
 *  (`fetchQueryDetail:408`'s params), even though all three fields match. The two
 *  routes are separate contract entries and this one's `namespace` is
 *  `required: true` (`1c78f88:api/openapi.yaml:1962-1969`) — inline rather than a `$ref`
 *  "because the shared Namespace and Cluster components say `required: false` and
 *  this route requires both" (`1c78f88:api/openapi.yaml:1941-1942`) — while
 *  `QueryListParams` makes all eight of its params optional. An alias would fuse
 *  two param shapes that evolve apart the day one route gains a `limit`;
 *  `TagsParams`/`QueryListParams` are the precedent for two same-shaped types
 *  staying separate.
 *
 *  The return is the generic `Envelope<PlanSampleView>` written inline, the way
 *  `fetchEvents:1002` writes `Envelope<EventView>` and declines the Go alias:
 *  `1c78f88:api/openapi.yaml:5148`'s `QueryPlansEnvelope` exists only so the document has
 *  something to `$ref`, and a TS alias over `Envelope<T>` would be a second
 *  hand-written copy of R8.4's envelope.
 *
 *  The fixture arm returns `FIXTURE_QUERY_PLANS`
 *  (`web/src/api/fixtures.ts:97`, the imported
 *  `testdata/api/query-plans.json`) — two rows, one `available`
 *  `prepare_execute` sample with a plan and one
 *  `unavailable (insufficient table privileges)` `explain` sample with a message
 *  and no plan, which is R3.10's (c) pair. The http arm parses with
 *  `parsePlanSampleView` (`web/src/api/envelope.ts:1402`) rather than casting,
 *  for the reason the file header gives. */
export async function fetchQueryPlans(
  cfg: ClientConfig,
  params: QueryPlansParams,
  opts: FetchOptions = {},
): Promise<Envelope<PlanSampleView>> {
  if (cfg.source === "fixture") {
    await delay(cfg);
    return FIXTURE_QUERY_PLANS;
  }
  // The fingerprint is the path segment and the other two are the query string —
  // the split `fetchQueryDetail:408` makes for the same reason: R3.4 rules a
  // fingerprint canonical only *within* a cluster, so the pair is part of the
  // address, not a filter on it.
  const { fingerprint, ...scope } = params;
  const json = await getJSON(
    cfg,
    `/api/v1/insights/queries/${encodeURIComponent(fingerprint)}/plans${search(scope)}`,
    opts,
  );
  return parseEnvelope(json, parsePlanSampleView);
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    /** R8.5's machine-readable code, when the body carried one. Present for
     *  every well-formed error from the Go side; absent when a proxy or a
     *  non-pgsi server answered. */
    readonly code?: ErrorCode,
  ) {
    super(message);
    this.name = "ApiError";
  }
}

/** One line for the error panel. The R8.5 `code` is what the panel needs to
 *  distinguish `NotReady` ("discovery has not synced yet", retry) from
 *  `Forbidden` ("the ServiceAccount cannot read these namespaces", fix RBAC) —
 *  both are a 4xx with a message, and only one of them is fixed by waiting.
 *
 *  The verb is the line's first word, and it is a parameter rather than a
 *  literal, because a panel that says `GET → 403` under a Terminate button the
 *  user just clicked reports the wrong request as the one that was refused. */
function describeFailure(
  method: "GET" | "POST",
  status: number,
  statusText: string,
  json: unknown,
): string {
  const detail = parseErrorBody(json);
  if (detail === null) return `${method} → ${status} ${statusText}`;
  const extra = detail.details.length > 0 ? ` — ${detail.details.join("; ")}` : "";
  return `${method} → ${status} ${detail.code}: ${detail.message}${extra}`;
}

/* ── the search route (R10.17) ────────────────────────────────────────────── */

/** `GET /api/v1/search` — R8.2's search over the four classes R10.17's ⌘K palette indexes
 * (`33c8834:api/openapi.yaml:2507`), and the sixteenth fetcher in this file.
 *
 * The only one whose body is not an envelope. The response is `SearchResponse`
 * (`web/src/api/types.ts:1359`): the four envelope types the other routes already serve,
 * composed side by side, plus the term the request asked for. Its parser
 * (`web/src/api/envelope.ts:1661`) checks all five keys and throws on a missing one, so a
 * payload that omits a section is a rejected payload rather than that section quietly
 * becoming an empty list — the `?? []` defect class the palette has no other way to report
 * around.
 *
 * It parses by section rather than by row type because there is no row. Each of the four
 * is parsed by the same `parseX` its own route uses, which is what makes one request's
 * database page the same object `/insights/databases` returns.
 * `web/src/lib/search.ts:290`'s `collectCorpus` is the caller, and the swap its header
 * names is one call here for the four this file used to serve separately.
 *
 * Params are R8.4's eight plus `q`, the route's own parameter — inlined in the entry
 * rather than `$ref`'d from `components/parameters`, because that block is the set the
 * other list routes use verbatim and this one extends it. `q` is optional and an absent
 * one is the browse-all list the palette shows before the user types, not a missing
 * parameter. `limit`, `sort` and `cursor` are declared here for the reason every route
 * declares them and left unset by the palette: the entry's own description says the
 * palette does not page (`web/src/lib/search.ts:438` caps at 8 per kind and 32 total), and
 * that `sort` accepts exactly one key, `name`.
 *
 * The placement below `describeFailure` rather than beside its three siblings is the
 * file's own growth rule. The routes above sit in the order they were implemented, the
 * error classes sit at the bottom, and the last route to be added is therefore the last
 * line — R16.8's contract grew in the same order, and the fetcher does not get to be an
 * exception.
 */
export type SearchParams = {
  namespace?: string;
  cluster?: string;
  db?: string;
  from?: string;
  to?: string;
  limit?: number;
  sort?: string;
  cursor?: string;
  q?: string;
};

export async function fetchSearch(
  cfg: ClientConfig,
  params: SearchParams = {},
  opts: FetchOptions = {},
): Promise<SearchResponse> {
  if (cfg.source === "fixture") {
    // The rows are the search fixture's and only those — one cluster, one
    // database, one user and two fingerprints, every section's `meta.total`
    // equal to its count — so the term selects nothing among them. It is
    // echoed anyway, because the route it stands in for echoes the term it was
    // asked for, trimmed and case-folded (`internal/api/search.go:179`), and
    // an absent `q` is the empty string there for the reason it is here.
    await delay(cfg);
    return { ...FIXTURE_SEARCH, query: params.q ?? "" };
  }
  // `q` first, because it is the route's own parameter and the one a caller
  // reading the URL is looking for. `search` drops the undefined keys, so an
  // untouched palette sends no `?q=` at all and asks for the browse-all list.
  const { q, ...scope } = params;
  const json = await getJSON(cfg, `/api/v1/search${search({ q, ...scope })}`, opts);
  return parseSearchResponse(json);
}
