/* The wire → presentation boundary (R8.1, R16.8).
 *
 * This module is the only place a JSON payload becomes a `FleetResponse`. It
 * exists as its own file for one reason: `client.ts` and `fixtures.ts` both
 * need it, and if it lived in `client.ts` then `fixtures.ts` would import
 * `client.ts`, which imports `fixtures.ts` — a cycle.
 *
 * The important property is in `parseEnvelope`. The first version of the client
 * did `await res.json() as FleetResponse`, and `normalizeFleet` then read
 * `raw.clusters ?? []`. Against A1's real envelope — `{data, meta}`, no
 * `clusters` key — that cast succeeded (a cast never checks anything), the
 * `?? []` fired, and the page rendered the empty state against a working API.
 * A blank page and an empty fleet were indistinguishable, which is exactly the
 * R16.8 failure class: two copies of a contract disagreeing silently.
 *
 * So the envelope is *checked*, not cast. A payload that is not an
 * `Envelope` throws, and the error says what arrived.
 */

import { healthFor } from "./health";
import {
  clusterId,
  type ActiveQueriesResponse,
  type BlockingChainView,
  type ClientAddressView,
  type ClusterView,
  type DatabaseView,
  type Envelope,
  type ErrorDetail,
  type ErrorCode,
  type EventView,
  type ExtensionPresenceView,
  type FleetRow,
  type FleetResponse,
  type Meta,
  type PlanSampleView, type PoolerView,
  type PromQLQueryResponse, type PromQLResult,
  type PromQLSeries, type QueryDetailView,
  type QueryResponse, type QuerySeries,
  type QueryView, type SamplePair,
  type ScorecardView, type SearchResponse,
  type SessionView,
  type TagView,
  type TerminateResponse,
  type UserView,
} from "./types";

/** Thrown when a payload is not shaped like the contract. Distinct from
 *  `ApiError`, which is a non-2xx HTTP response: this is a 200 whose body the
 *  client cannot use. */
export class ContractError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "ContractError";
  }
}

function typeName(v: unknown): string {
  if (v === null) return "null";
  if (Array.isArray(v)) return "array";
  return typeof v;
}

function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

/** How a row of type `T` is validated: the parser each endpoint's rows get
 *  checked with. Its own type so `parseEnvelope` can take it as a parameter
 *  with a default, which is what keeps one generic function serving every
 *  list endpoint instead of a union that has to be widened by hand each time a
 *  page lands (`FleetResponse | QueryResponse | DatabasesResponse …` — a
 *  growing union is a per-phase edit to a shared file, and shared files are
 *  where the `docs/agents.md` §5 rule-1 commits happen). */
export type RowParser<T> = (raw: unknown) => T;

/** Check the R8.4 envelope shell and return it typed.
 *
 * This validates the envelope's own shape (`data` is an array; `meta` has the
 * three required fields) and then each row's required fields — it does not
 * re-implement the Go validator. The division of labour is deliberate: the Go
 * side owns the shape, and this exists to catch the one failure that a cast
 * hides, which is the top-level key being wrong. Deep field validation would
 * turn every future server bug into a blank page; a shell check catches the
 * class that actually bit.
 *
 *  Two overloads rather than one generic signature with a default. The obvious
 *  form — `parseEnvelope<T>(json, parseRow: RowParser<T> = parseClusterView)` —
 *  does not compile: TS will not infer a type parameter from a parameter's
 *  *default value*, so `T` resolves to `unknown` and the default is then
 *  rejected (`ClusterView is not assignable to T`). The first overload is what
 *  keeps every existing `parseEnvelope(json)` call site returning
 *  `Envelope<ClusterView>`; the second is the generic form a new endpoint uses.
 *  The implementation signature is the non-generic `RowParser<unknown>` form
 *  with the default on it — a generic implementation signature is not accepted
 *  either (the same complaint, from the other side), because an overload's
 *  implementation must be assignable to *both* signatures and a
 *  `<T>(…, parseRow: RowParser<T> = parseClusterView)` cannot be: for the
 *  generic one, `T` is every type at once, and `ClusterView` is not. */
export function parseEnvelope(json: unknown): Envelope<ClusterView>;
export function parseEnvelope<T>(json: unknown, parseRow: RowParser<T>): Envelope<T>;
export function parseEnvelope(
  json: unknown,
  parseRow: RowParser<unknown> = parseClusterView,
): Envelope<unknown> {
  if (!isRecord(json)) {
    throw new ContractError(`expected an Envelope object from the API, got ${typeName(json)}`);
  }
  const { data, meta } = json;
  if (!Array.isArray(data)) {
    // The bug this exists for: a body with `clusters` instead of `data`, or a
    // bare array, or an error body served with a 200.
    throw new ContractError(
      `Envelope.data is ${typeName(data)}, expected array (keys present: ${
        Object.keys(json).join(", ") || "none"
      })`,
    );
  }
  return { data: data.map(parseRow), meta: parseMeta(meta) };
}

/** Check `meta`'s required fields. `nextCursor`, `failed` and `loading` are
 *  `omitempty` in Go, so their absence is normal and only their *types* are
 *  checked when present. */
function parseMeta(meta: unknown): Meta {
  if (!isRecord(meta)) {
    throw new ContractError(`Envelope.meta is ${typeName(meta)}, expected object`);
  }
  const { total, truncated, generatedAt } = meta;
  if (typeof total !== "number") {
    throw new ContractError(`meta.total is ${typeName(total)}, expected number`);
  }
  if (typeof truncated !== "boolean") {
    throw new ContractError(`meta.truncated is ${typeName(truncated)}, expected boolean`);
  }
  if (typeof generatedAt !== "string") {
    throw new ContractError(`meta.generatedAt is ${typeName(generatedAt)}, expected string`);
  }
  return meta as unknown as Meta;
}

/** Check one row's required fields and name it in the error.
 *
 * `name`/`namespace` are checked first because `clusterId()` would otherwise
 * render the row as "undefined/undefined" — a table full of blank links is the
 * same silent failure the envelope check exists to prevent. */
export function parseClusterView(raw: unknown): ClusterView {
  if (!isRecord(raw)) {
    throw new ContractError(`cluster entry is ${typeName(raw)}, expected object`);
  }
  // Name the row in every message, so a bad row in a 4-cluster payload says
  // which one instead of failing the whole page with "cluster entry".
  const where = typeof raw.name === "string" ? `${raw.namespace ?? "?"}/${raw.name}` : typeName(raw);
  const require = (field: string, type: "string" | "number" | "boolean" | "object" | "array") => {
    const v = raw[field];
    // `pgMajor` is legitimately null in the contract (R1.3: unresolved), and
    // `null` is not one of the named types, so it gets its own check below.
    if (v === undefined) throw new ContractError(`cluster ${where}: missing required field "${field}"`);
    if (type === "object" ? !isRecord(v) : type === "array" ? !Array.isArray(v) : typeof v !== type) {
      throw new ContractError(`cluster ${where}: field "${field}" is ${typeName(v)}, expected ${type}`);
    }
  };

  require("namespace", "string");
  require("name", "string");
  require("phase", "string");
  require("instances", "number");
  require("readyInstances", "number");
  require("servingInstances", "number");
  // Two-step, because `require` cannot express "null is valid": R1.3's field is
  // `*int` with no omitempty, so the Go side always emits it — `"pgMajor": 17`
  // or `"pgMajor": null` — and an *absent* key is the contract break, while a
  // null is the documented unknown. A single check would have to report the
  // null as `field "pgMajor" is null, expected number`, which is the opposite
  // of the truth.
  if (raw.pgMajor === undefined) {
    throw new ContractError(`cluster ${where}: missing required field "pgMajor"`);
  }
  if (raw.pgMajor !== null && typeof raw.pgMajor !== "number") {
    throw new ContractError(`cluster ${where}: field "pgMajor" is ${typeName(raw.pgMajor)}, expected number or null`);
  }
  require("instanceList", "array");
  require("conditions", "array");
  require("certificates", "object");
  require("pvcs", "array");
  require("services", "array");
  require("poolers", "array");
  require("credentialSource", "string");
  require("createdAt", "string");

  // `certificates.expirations` is not omitempty in Go — a cluster with no
  // known certs still serialises it as `{}` — so a missing one is a contract
  // break, and the detail page's cert table reads it unconditionally.
  if (!isRecord((raw.certificates as Record<string, unknown>).expirations)) {
    throw new ContractError(`cluster ${where}: certificates.expirations is not an object`);
  }

  return raw as unknown as ClusterView;
}

/** Check one pooler row and name it in the error.
 *
 *  The row type of `GET /api/v1/poolers` (R8.2, `0147824:api/openapi.yaml:969`
 *  `listPoolers`, `da2d4dc`). `parseClusterView:146` requires `poolers` as an
 *  array and never opens it — the rule `parseQuerySeries:574` states and
 *  `parseClusterView`'s own `instanceList` follows — so this is the first place
 *  a `dto.PoolerView` (clusters.go:363) gets its fields checked at all, and it
 *  checks them for the flat route only: the nested copy on a cluster row still
 *  stops at the array, because giving the nested rows a parser would change what
 *  `/clusters` accepts without this commit being the one R8.2 asked for.
 *
 *  Four fields are non-`omitempty` and so are checks; the seven omitempty
 *  strings are type-checked when present, the `requireIfPresent` form
 *  `parseTagView:500` uses for its dimensions. `pods` is omitempty too, so a
 *  pooler with no pods yet omits the key rather than sending `[]`, and its
 *  entries are not validated: `parseQuerySeries`'s one-level-deep rule is for
 *  the array that *is* the row's payload (`points`), and a pooler's pod list is
 *  a sub-table the way `instanceList` is one, not the row's whole answer. */
export function parsePoolerView(raw: unknown): PoolerView {
  if (!isRecord(raw)) {
    throw new ContractError(`pooler row is ${typeName(raw)}, expected object`);
  }
  // Name the row the way every other parser does: the identity pair first, so a
  // bad row in a two-pooler payload says which one. `namespace` is required, so
  // the `??` is for the row that is missing both.
  const where = typeof raw.name === "string" ? `${raw.namespace ?? "?"}/${raw.name}` : typeName(raw);
  const require = (field: string, type: "string" | "number") => {
    const v = raw[field];
    if (v === undefined) throw new ContractError(`pooler ${where}: missing required field "${field}"`);
    if (typeof v !== type) {
      throw new ContractError(`pooler ${where}: field "${field}" is ${typeName(v)}, expected ${type}`);
    }
  };
  const requireIfPresent = (field: string) => {
    const v = raw[field];
    if (v !== undefined && typeof v !== "string") {
      throw new ContractError(`pooler ${where}: field "${field}" is ${typeName(v)}, expected string`);
    }
  };

  require("name", "string");
  require("namespace", "string");
  require("instances", "number");
  require("readyInstances", "number");

  // The seven omitempty strings (clusters.go:367-393). Absence is legal on each
  // — a pooler mid-rollout has a name, zero ready instances and no `phase` yet —
  // so only the type is policed, exactly as the tags parser does its eight
  // dimension strings. `metricsURL` is spelled with a capital URL here and on the
  // wire (clusters.go:393), which is why it is in this list and not a `metricsUrl`
  // a TS-side convention would have produced.
  for (const field of [
    "cluster",
    "type",
    "poolMode",
    "phase",
    "image",
    "service",
    "metricsURL",
  ] as const) {
    requireIfPresent(field);
  }

  // `parameters` is `map[string]string` with omitempty (clusters.go:388), and
  // R6.2's pool sizing reads three of its keys. The values are strings in the
  // contract because pgbouncer's own config is a map of strings, so a
  // `"default_pool_size": 20` — the number, not the string — is a server-side
  // bug this catches and a page would render as `20` anyway.
  if (raw.parameters !== undefined) {
    if (!isRecord(raw.parameters)) {
      throw new ContractError(
        `pooler ${where}: field "parameters" is ${typeName(raw.parameters)}, expected object`,
      );
    }
    for (const [key, value] of Object.entries(raw.parameters)) {
      if (typeof value !== "string") {
        throw new ContractError(
          `pooler ${where}: parameters["${key}"] is ${typeName(value)}, expected string`,
        );
      }
    }
  }

  // `pods` is omitempty (clusters.go:390), so the check is the array's type when
  // present, not its presence; its entries are not validated, for the reason the
  // header gives.
  if (raw.pods !== undefined && !Array.isArray(raw.pods)) {
    throw new ContractError(`pooler ${where}: field "pods" is ${typeName(raw.pods)}, expected array`);
  }

  return raw as unknown as PoolerView;
}

/** Check one query row's required fields and name it in the error.
 *
 *  Same rule as `parseClusterView`: check the fields the Go declares
 *  non-`omitempty` and stop. `pgMajor` has no two-step here — queries.go:203
 *  types it a plain `int`, not the `*int` R1.3's cluster field is, because a
 *  query row only exists once a collector resolved the major — so a plain
 *  `require(…, "number")` is the correct check and a null would be a contract
 *  break rather than the documented unknown.
 *
 *  The eight `LoadColumns` members are listed rather than spread, because
 *  `extends` on the TS side mirrors Go's embedded struct but a runtime object
 *  carries them as flat keys; the list is the mirror of queries.go:90–132. */
export function parseQueryView(raw: unknown): QueryView {
  if (!isRecord(raw)) {
    throw new ContractError(`query entry is ${typeName(raw)}, expected object`);
  }
  // Name the row the same way clusters do: a bad fingerprint in a 7-row payload
  // should say which one.
  const where = typeof raw.fingerprint === "string" ? raw.fingerprint.slice(0, 12) : typeName(raw);
  const require = (field: string, type: "string" | "number" | "boolean" | "object" | "array") => {
    const v = raw[field];
    if (v === undefined) throw new ContractError(`query ${where}: missing required field "${field}"`);
    if (type === "object" ? !isRecord(v) : type === "array" ? !Array.isArray(v) : typeof v !== type) {
      throw new ContractError(`query ${where}: field "${field}" is ${typeName(v)}, expected ${type}`);
    }
  };

  require("fingerprint", "string");
  require("query", "string");
  require("truncated", "boolean");
  require("database", "string");
  require("namespace", "string");
  require("cluster", "string");
  require("pgMajor", "number");
  require("recommendations", "array");
  // LoadColumns, embedded in Go (queries.go:215) and flat on the wire.
  for (const col of [
    "loadByTotalTime",
    "pctLoadByQueries",
    "avgExecTimeMs",
    "totalExecTimeMs",
    "avgRowsReturned",
    "timesCalled",
    "loadByCPUMs",
    "loadByIOWaitMs",
  ] as const) {
    require(col, "number");
  }

  return raw as unknown as QueryView;
}

/** Check the `/insights/queries/{fingerprint}` body and return it typed.
 *
 *  The fourth published payload, and the only one that is not an envelope: the
 *  detail route's 200 is a bare `QueryDetailView` (openapi's 200 schema is the
 *  object itself, not `Envelope[…]`), so there is no `parseEnvelope` call to
 *  hang the check on. Without this function, `fetchQueryDetail`'s http path is
 *  the one place in the client that would have to cast a body — the exact
 *  `res.json() as FleetResponse` this module was extracted to remove, and the
 *  reason `client.ts`'s header says the http path parses rather than casts.
 *
 *  The inherited half is checked by `parseQueryView`, not restated. The dto
 *  embeds `QueryView` in `QueryDetailView` (queries.go:241) and the TS mirror
 *  extends it (web/src/api/types.ts:591), so the six identity fields and the eight
 *  `LoadColumns` get exactly the checks the list route applies to them — one
 *  copy of the field list, which is R16.8's whole point.
 *
 *  `plans[]` entries are not inspected here, for the same reason
 *  `parseClusterView` stops at `instanceList` and `parseQueryView` stops at
 *  `recommendations`: a malformed entry costs one sub-table on a page, not the
 *  page. `parseQuerySeries` is the exception because there `points` *is* the
 *  payload. `parsePlanSampleView` (declared below, and the parser
 *  `fetchQueryPlans` uses) is now the copy that validates them; this parser still
 *  does not call it, for the reason this paragraph has always given. */
export function parseQueryDetailView(raw: unknown): QueryDetailView {
  if (!isRecord(raw)) {
    throw new ContractError(`query-detail payload is ${typeName(raw)}, expected object`);
  }
  // The embedded half first, so its errors name the row the way the list
  // parser's do (`query 84f2a91c…: …`) and so `fingerprint` is known to be a
  // string before the detail-only checks use it as the address.
  const view = parseQueryView(raw);
  const where = view.fingerprint.slice(0, 12);
  const require = (field: string, type: "string" | "object" | "array") => {
    const v = raw[field];
    if (v === undefined) throw new ContractError(`query-detail ${where}: missing required field "${field}"`);
    if (type === "object" ? !isRecord(v) : type === "array" ? !Array.isArray(v) : typeof v !== type) {
      throw new ContractError(`query-detail ${where}: field "${field}" is ${typeName(v)}, expected ${type}`);
    }
  };

  // The four fields queries.go:250-276 adds to the embedded QueryView. All four
  // are tagged without `omitempty`, so all four are always present — and for the
  // two slices that includes the empty case: a nil Go slice with no omitempty
  // marshals as `null`, which this rejects for the same reason `parseEnvelope`
  // rejects `"data": null` (the house rule is `[]` on the wire).
  require("firstSeen", "string");
  require("latency", "object");
  require("plans", "array");
  require("planChanges", "array");
  // `user` is the one field on this shape that is omitempty (queries.go:250):
  // R3.2's table has no user column, and a fingerprint the store knows the
  // cluster for but not the role for has nothing to show.
  if (raw.user !== undefined && typeof raw.user !== "string") {
    throw new ContractError(`query-detail ${where}: field "user" is ${typeName(raw.user)}, expected string`);
  }

  return raw as unknown as QueryDetailView;
}

/** Check one `QuerySeriesPoint`'s seven fields, naming the owning fingerprint.
 *
 *  A checker, not a constructor — same shape as the `require` closures in the
 *  other two parsers: it throws or returns, and the caller casts.
 *
 *  Required and nullable are two questions, and this note used to answer the
 *  first with the second. `dto/series.go:69-76` declares seven fields, every one
 *  with a plain json tag and no `omitempty`, and `ae05c96:api/openapi.yaml:2930-2937`
 *  lists all seven under `required` — so an absent key is a contract break for
 *  every field. Two of the seven are separately marked `nullable: true`
 *  (`ae05c96:api/openapi.yaml:2958` and `:2968`), because R8.3's ruling at `7cecc49` —
 *  shipped in Go by A1's `d0ea2c4` — made `lockTimeSeconds` and `ioTimeSeconds`
 *  `*float64` (`dto/series.go:75-76`): the wire says "no value" with `null`, not
 *  with a sentinel number. So a null is a contract break for five fields and the
 *  documented answer for two, which is what the two entry points below encode.
 *  The four plain metric fields are `number` because Go types them `float64` —
 *  including `rows`, which is a per-minute delta off a cumulative counter (R3.3)
 *  and so is not narrowable to an int even though rows are countable.
 *
 *  The sentence this replaced said "the five metric fields are `number` because
 *  Go types them all `float64`": true of five until `d0ea2c4`, true of four
 *  after, and it never mentioned that the parser checked six fields against a
 *  struct declaring seven. `ioTimeSeconds` was the one never checked, so a point
 *  with no `ioTimeSeconds` key parsed and the returned row asserted a field its
 *  own type says is there. A2 filed both halves; the fixture could not have
 *  caught either — `testdata/api/query-series.json` contains zero nulls
 *  (`grep -c null` → `0`), so fixture mode only ever exercised the case where
 *  both nullable fields carry values. */
function checkQuerySeriesPoint(raw: unknown, where: string, index: number): void {
  if (!isRecord(raw)) {
    throw new ContractError(`query ${where}: points[${index}] is ${typeName(raw)}, expected object`);
  }
  // One implementation, two entry points, so the two error strings cannot drift
  // apart the way the two sentences above did.
  const check = (field: string, type: "string" | "number", nullable: boolean) => {
    const v = raw[field];
    if (v === undefined) {
      throw new ContractError(`query ${where}: points[${index}] missing required field "${field}"`);
    }
    // `typeof null === "object"`, so a null never satisfies `typeof v === "number"`
    // and cannot be judged by the typeof test at all — `nullable` decides it
    // first. Widening `require` itself instead would make the four non-nullable
    // fields accept a null, and refusing nulls is the reason this file exists.
    const ok = v === null ? nullable : typeof v === type;
    if (!ok) {
      throw new ContractError(
        `query ${where}: points[${index}].${field} is ${typeName(v)}, expected ${type}${nullable ? " or null" : ""}`,
      );
    }
  };
  /** A field whose type is exactly `type`: a null is a contract break here. */
  const require = (field: string, type: "string" | "number") => check(field, type, false);
  /** A field whose type is `type | null` (Go `*float64`, R8.3): a null is the
   *  documented way to say "no value". */
  const requireNullable = (field: string, type: "string" | "number") => check(field, type, true);

  require("timestamp", "string");
  require("executionTimeSeconds", "number");
  require("rows", "number");
  require("sharedBlocksHit", "number");
  require("sharedBlocksRead", "number");
  requireNullable("lockTimeSeconds", "number");
  requireNullable("ioTimeSeconds", "number");
}

/** Check one `/insights/tags` row and name it in the error.
 *
 *  The mirror of `dto.TagView` (queries.go:540), and the parser `fetchTags`'s
 *  http arm needs so that arm stops casting: `web/src/api/fixtures.ts:121` has typed the
 *  tags fixture `Envelope<TagView>` since the fixture landed, and
 *  `parseEnvelope(json, parseTagView)` is what makes the live arm return the type
 *  the fixture arm already returns. That is R16.8's point applied to the client:
 *  one field list, and the fixture import is where it comes from.
 *
 *  The required/optional split is the Go struct's `omitempty` set read off
 *  queries.go:544-570, not a judgement made here. `tagHash`, `lockWaitMs` and
 *  the `namespace`/`cluster` pair R8.4's third amendment makes mandatory have no
 *  omitempty, so all are required; all eight dimension strings do — the
 *  (a) trio (`application`/`database`/`user`, from `application_name`,
 *  `datname`, `usename`) because a collector that has not resolved one sends
 *  nothing, and the comment-grammar five (`action`, `route`, `controller`,
 *  `framework`, `dbDriver`) because a statement with no `pgsi:` SQL comment has
 *  none of them and still has the (a) trio. So their absence is normal and only
 *  their type is policed — the `queryid` rule from `parseSessionView:495`,
 *  applied to eight fields at once. The fixture's second row is exactly that
 *  case, and a parser that required the (b) five would pass on row one and fail
 *  on row two, which is the common case.
 *
 *  `lockWaitMs` is required here and absent from `QueryView`: R3.7 grants the
 *  lock column at rollup level and withholds it per query, and queries.go:565's
 *  comment says so in the same breath. A tags parser that copied
 *  `parseQueryView`'s field list verbatim would be missing the one column this
 *  route has and the queries route does not.
 *
 *  The eight `LoadColumns` are listed rather than spread, for the reason
 *  `parseQueryView:202` gives: `extends` mirrors Go's embedded struct on the TS
 *  side, but a wire object carries them as flat keys. */
export function parseTagView(raw: unknown): TagView {
  if (!isRecord(raw)) {
    throw new ContractError(`tag row is ${typeName(raw)}, expected object`);
  }
  // `tagHash` before the require helper, because it is the row's identity
  // (R3.12's digest, R8.2's path key) and every other message on this row is
  // labelled with it — the rule `parseClusterView` applies to name/namespace and
  // `parseSessionView` to pid. Cut to 12 chars for the reason
  // `parseQueryView:211` cuts the fingerprint: the value is 64 hex.
  if (typeof raw.tagHash !== "string") {
    throw new ContractError(`tag row: field "tagHash" is ${typeName(raw.tagHash)}, expected string`);
  }
  const where = raw.tagHash.slice(0, 12);
  const require = (field: string, type: "string" | "number") => {
    const v = raw[field];
    if (v === undefined) throw new ContractError(`tag ${where}: missing required field "${field}"`);
    if (typeof v !== type) {
      throw new ContractError(`tag ${where}: field "${field}" is ${typeName(v)}, expected ${type}`);
    }
  };
  // The omitempty form of the same check: no presence requirement, type only.
  const requireIfPresent = (field: string) => {
    const v = raw[field];
    if (v !== undefined && typeof v !== "string") {
      throw new ContractError(`tag ${where}: field "${field}" is ${typeName(v)}, expected string`);
    }
  };

  // LoadColumns, embedded in Go (queries.go:563) and flat on the wire.
  for (const col of [
    "loadByTotalTime",
    "pctLoadByQueries",
    "avgExecTimeMs",
    "totalExecTimeMs",
    "avgRowsReturned",
    "timesCalled",
    "loadByCPUMs",
    "loadByIOWaitMs",
  ] as const) {
    require(col, "number");
  }
  require("lockWaitMs", "number");

  // The pair R8.4's third amendment makes mandatory: `/insights/tags` takes only
  // ListQuery, so an unfiltered call spans the fleet and every row must name its
  // own cluster. Required, like `tagHash`, and the cast below is why it must be
  // checked here rather than trusted to the TS type. Checked after the columns
  // this route has always required, so the error a rejection test sees is the
  // load column it was written about — the amendment does not reorder the
  // message precedence.
  require("namespace", "string");
  require("cluster", "string");

  // The (a) trio and the (b) five, all omitempty.
  for (const dim of [
    "application",
    "database",
    "user",
    "action",
    "route",
    "controller",
    "framework",
    "dbDriver",
  ] as const) {
    requireIfPresent(dim);
  }

  return raw as unknown as TagView;
}

/** Check one `/insights/databases` row and name it in the error.
 *
 *  The first of the three `dto/dimensions.go` parsers, and the last published row
 *  type to get one. `web/src/api/types.ts:946` has had the type and `web/src/api/fixtures.ts:154` the
 *  fixture since the fixture set landed, and `5f660ba:api/openapi.yaml:2142` has carried
 *  `x-status: implemented` since the Go handler did — but `parseEnvelope` had no
 *  parser for the payload, so the route's only client-side type check was the
 *  cast this module exists to remove.
 *
 *  The three dimensions.go structs are the same three things — the dimension key,
 *  the embedded `LoadColumns`, and `LockWaitMs` — because R3.7 gives the four
 *  per-dimension rollups one rule instead of four: each answers "which X accounts
 *  for the most load" with R3.2's load columns, plus the lock column R3.2 denies
 *  a per-query row and grants at this level from `pg_locks` +
 *  `pg_stat_activity`. So is the check: the key as a string, the eight load
 *  columns as numbers, `lockWaitMs` as a number, nothing else.
 *
 *  No `requireIfPresent` block, unlike `parseTagView:500`. Not one of the twelve
 *  json tags on `dto.DatabaseView` (`internal/api/dto/dimensions.go:69-87`)
 *  carries `omitempty` — every field is required, so an absent one is a contract
 *  break and not a blank cell. That is the one structural difference from the tags
 *  parser, and the reason the two cannot share a body despite embedding the same
 *  `LoadColumns`: tags' eight dimension fields are omitempty because a statement
 *  with no `pgsi:` SQL comment has five of them absent, per the comment above it.
 *
 *  `where` is the whole value, not a 12-char slice: the truncation at
 *  `parseTagView:512` exists because a tagHash is 64 hex chars, and a datname is
 *  not. */
export function parseDatabaseView(raw: unknown): DatabaseView {
  if (!isRecord(raw)) {
    throw new ContractError(`database row is ${typeName(raw)}, expected object`);
  }
  // The identity field before the require helper — the rule `parseClusterView:146`
  // applies to name/namespace, `parseQueryView:305` to fingerprint and
  // `parseTagView:500` to tagHash. Here it is also R3.7's group-by key and
  // R10.3's first column, so it is the field whose absence most changes what the
  // row means.
  if (typeof raw.database !== "string") {
    throw new ContractError(
      `database row: field "database" is ${typeName(raw.database)}, expected string`,
    );
  }
  const where = raw.database;
  const require = (field: string, type: "string" | "number") => {
    const v = raw[field];
    if (v === undefined) {
      throw new ContractError(`database ${where}: missing required field "${field}"`);
    }
    if (typeof v !== type) {
      throw new ContractError(
        `database ${where}: field "${field}" is ${typeName(v)}, expected ${type}`,
      );
    }
  };

  // LoadColumns, embedded in Go (dimensions.go:80) and flat on the wire.
  for (const col of [
    "loadByTotalTime",
    "pctLoadByQueries",
    "avgExecTimeMs",
    "totalExecTimeMs",
    "avgRowsReturned",
    "timesCalled",
    "loadByCPUMs",
    "loadByIOWaitMs",
  ] as const) {
    require(col, "number");
  }
  // The column R3.2 withholds per query and grants here (dimensions.go:85).
  require("lockWaitMs", "number");

  // The pair R8.4's third amendment makes mandatory: the route takes only
  // ListQuery, so an unfiltered call spans the fleet and every row names its own
  // cluster. Required like `database`, and the cast below is why the TS type
  // cannot be the only check.
  require("namespace", "string");
  require("cluster", "string");

  return raw as unknown as DatabaseView;
}

/** Check one `/insights/users` row.
 *
 *  Same rule as `parseDatabaseView:588`, which carries the reasoning for all
 *  three dimensions.go parsers: the fields Go declares non-`omitempty` and stop
 *  (dimensions.go:117-134 — `userName` :95, the embedded `LoadColumns` :98,
 *  `lockWaitMs` :102). `dto.UserView.UserName` is `usename`, and the header at
 *  dimensions.go:105-106 keeps the two spellings apart on purpose — web/src/api/types.ts:970
 *  mirrors the Go, not the page's word for it, so a parser that checked `user`
 *  here would be a second contract and the first rename would break it. */
export function parseUserView(raw: unknown): UserView {
  if (!isRecord(raw)) {
    throw new ContractError(`user row is ${typeName(raw)}, expected object`);
  }
  if (typeof raw.userName !== "string") {
    throw new ContractError(
      `user row: field "userName" is ${typeName(raw.userName)}, expected string`,
    );
  }
  const where = raw.userName;
  const require = (field: string, type: "string" | "number") => {
    const v = raw[field];
    if (v === undefined) {
      throw new ContractError(`user ${where}: missing required field "${field}"`);
    }
    if (typeof v !== type) {
      throw new ContractError(
        `user ${where}: field "${field}" is ${typeName(v)}, expected ${type}`,
      );
    }
  };

  for (const col of [
    "loadByTotalTime",
    "pctLoadByQueries",
    "avgExecTimeMs",
    "totalExecTimeMs",
    "avgRowsReturned",
    "timesCalled",
    "loadByCPUMs",
    "loadByIOWaitMs",
  ] as const) {
    require(col, "number");
  }
  require("lockWaitMs", "number");
  // The pair R8.4's third amendment makes mandatory (see `parseDatabaseView`
  // for the reasoning it carries in full).
  require("namespace", "string");
  require("cluster", "string");

  return raw as unknown as UserView;
}

/** Check one `/insights/client-addresses` row.
 *
 *  The third dimensions.go parser, same rule as `parseDatabaseView:588`
 *  (dimensions.go:168-185 — `clientAddress` :171, `LoadColumns` :180,
 *  `lockWaitMs` :184).
 *
 *  The one field here with a documented empty case is the key itself, and it is
 *  not omitempty: dimensions.go:158-159 explains that under R3.13's
 *  `--record-client-address=false` there are no rows to carry it, so the route
 *  returns an empty list rather than rows with a blank address. That is why
 *  `""` is a legal value to accept here and why the check is a type check, not a
 *  non-empty one — a row whose address is `""` under the `pg_stat_activity`
 *  background-worker case renders as an empty cell, and a parser that rejected it
 *  would fail the payload the same way the tags parser's `requireIfPresent`
 *  exists not to. */
export function parseClientAddressView(raw: unknown): ClientAddressView {
  if (!isRecord(raw)) {
    throw new ContractError(`client-address row is ${typeName(raw)}, expected object`);
  }
  if (typeof raw.clientAddress !== "string") {
    throw new ContractError(
      `client-address row: field "clientAddress" is ${typeName(raw.clientAddress)}, expected string`,
    );
  }
  const where = raw.clientAddress;
  const require = (field: string, type: "string" | "number") => {
    const v = raw[field];
    if (v === undefined) {
      throw new ContractError(`client-address ${where}: missing required field "${field}"`);
    }
    if (typeof v !== type) {
      throw new ContractError(
        `client-address ${where}: field "${field}" is ${typeName(v)}, expected ${type}`,
      );
    }
  };

  for (const col of [
    "loadByTotalTime",
    "pctLoadByQueries",
    "avgExecTimeMs",
    "totalExecTimeMs",
    "avgRowsReturned",
    "timesCalled",
    "loadByCPUMs",
    "loadByIOWaitMs",
  ] as const) {
    require(col, "number");
  }
  require("lockWaitMs", "number");
  // The pair R8.4's third amendment makes mandatory (see `parseDatabaseView`
  // for the reasoning it carries in full).
  require("namespace", "string");
  require("cluster", "string");

  return raw as unknown as ClientAddressView;
}

/** Check one `/insights/queries/series` row and name it in the error.
 *
 *  The third row parser, for the third published payload family (R8.11; the
 *  types live in `internal/api/series.go`, not `dto` — see the header note).
 *  `parseEnvelope(json, parseQuerySeries)` is how the Detail chart's client
 *  call gets a typed envelope, and it is the reason the overload pair exists.
 *
 *  **This one checks its nested array, where the other two do not.**
 *  `parseClusterView` validates `instanceList` as an array and stops; the
 *  `InstanceView` entries inside are never inspected. Same for
 *  `parseQueryView`'s `recommendations`. The reason those two can stop is that
 *  the array is one of seven sibling collections on the row — a malformed entry
 *  there costs one sub-table on a detail page. Here `points` *is* the row's
 *  payload: the endpoint exists to serve it, the chart renders nothing else, and
 *  a point missing `executionTimeSeconds` plots a hole the UI has no way to
 *  distinguish from a real zero. That is the class this module exists to catch,
 *  so the check goes one level deep. */
export function parseQuerySeries(raw: unknown): QuerySeries {
  if (!isRecord(raw)) {
    throw new ContractError(`query-series entry is ${typeName(raw)}, expected object`);
  }
  // Same naming rule as the other two: a bad entry in a multi-entry payload says
  // which one. Truncated to 12 chars because a fingerprint is 64.
  const where = typeof raw.fingerprint === "string" ? raw.fingerprint.slice(0, 12) : typeName(raw);
  const require = (field: string, type: "string" | "array") => {
    const v = raw[field];
    if (v === undefined) throw new ContractError(`query-series ${where}: missing required field "${field}"`);
    if (type === "array" ? !Array.isArray(v) : typeof v !== type) {
      throw new ContractError(`query-series ${where}: field "${field}" is ${typeName(v)}, expected ${type}`);
    }
  };

  // The four fields series.go:142 declares without `omitempty`.
  require("fingerprint", "string");
  require("namespace", "string");
  require("cluster", "string");
  require("points", "array");

  // The five it declares *with* `omitempty` — `queryid`, `pod`, `instanceRole`,
  // `datname`, `usename`. Their absence is legal and means something specific:
  // a cluster-aggregated answer (what R10.6's table row asks for) has no pod and
  // no role, and `QueryDetailView`'s own chart asks for exactly that shape. So
  // these are type-checked only when present; a check that demanded them would
  // throw on the most common legal response.
  const optional = (field: string, type: "string") => {
    const v = raw[field];
    if (v !== undefined && typeof v !== type) {
      throw new ContractError(`query-series ${where}: field "${field}" is ${typeName(v)}, expected ${type}`);
    }
  };
  optional("queryid", "string");
  optional("pod", "string");
  optional("datname", "string");
  optional("usename", "string");
  // The enum, not the wider `InstanceRole` union: the published schema admits
  // exactly two values (openapi QuerySeries.instanceRole `enum: [primary,
  // replica]`), so a third — including clusters.go's `unhealthy`, which is not a
  // role a sample can belong to — is a contract break, not a type to accept.
  if (raw.instanceRole !== undefined && raw.instanceRole !== "primary" && raw.instanceRole !== "replica") {
    throw new ContractError(
      `query-series ${where}: field "instanceRole" is ${JSON.stringify(raw.instanceRole)}, expected "primary" or "replica"`,
    );
  }

  (raw.points as unknown[]).forEach((point, i) => checkQuerySeriesPoint(point, where, i));

  return raw as unknown as QuerySeries;
}

/** Check one `SessionView`'s fields, naming the pid in every message.
 *
 *  The house rule the other row parsers follow, applied to
 *  `dto.SessionView` (sessions.go:43): every field without `omitempty` is
 *  required and type-checked, the two `omitempty` fields (`queryid`,
 *  `fingerprint`) are type-checked only when present, and `blockingPids`
 *  must be an array of numbers — a Go nil slice marshals `null` without
 *  omitempty, and `"blockingPids": null` is rejected here for the same reason
 *  `parseEnvelope` rejects `"data": null`. `clientPort` is checked as a string
 *  because that is what the collector sends; a future editor who "corrects" the
 *  type to number gets a red test on the contract fixture, which is the point
 *  of checking it.
 */
export function parseSessionView(raw: unknown): SessionView {
  if (!isRecord(raw)) {
    throw new ContractError(`session row is ${typeName(raw)}, expected object`);
  }
  // `pid` first, for the same reason parseClusterView checks name/namespace
  // before anything else: every other message on this row is labelled with it,
  // and a row without one would otherwise report as `session undefined: …`.
  if (typeof raw.pid !== "number") {
    throw new ContractError(`session row: field "pid" is ${typeName(raw.pid)}, expected number`);
  }
  const where = `pid ${raw.pid}`;
  const require = (field: string, type: "string" | "number" | "boolean" | "array") => {
    const v = raw[field];
    if (v === undefined) throw new ContractError(`session ${where}: missing required field "${field}"`);
    const ok =
      type === "string" ? typeof v === "string"
      : type === "number" ? typeof v === "number"
      : type === "boolean" ? typeof v === "boolean"
      : Array.isArray(v);
    if (!ok) {
      throw new ContractError(`session ${where}: field "${field}" is ${typeName(v)}, expected ${type}`);
    }
  };

  require("query", "string");
  require("queryType", "string");
  // A string, not the union: the Go field is `string`, so admitting only the
  // states this file could list would be a stricter contract than the one
  // published — the same argument `QueryListParams.sort` makes.
  require("status", "string");
  require("sessionDurationSeconds", "number");
  require("transactionDurationSeconds", "number");
  require("queryDurationSeconds", "number");
  require("waitEventType", "string");
  require("waitEvent", "string");
  require("unknownWaitEvent", "boolean");
  require("database", "string");
  require("applicationName", "string");
  require("userName", "string");
  require("clientAddress", "string");
  require("clientPort", "string");
  require("backendType", "string");
  // The struct's first omitempty field: PG's own query id, and an empty string
  // is correct on PG13 (no query_id column), so presence is not required and
  // only the type is checked.
  if (raw.queryid !== undefined && typeof raw.queryid !== "string") {
    throw new ContractError(`session ${where}: field "queryid" is ${typeName(raw.queryid)}, expected string`);
  }
  // The second omitempty field, and not a second spelling of the first: R4.7's
  // link target, resolved by the store and absent whenever the store has no row
  // for this session (all three fixture rows omit it), which is what makes the
  // page render the id as text rather than a link.
  if (raw.fingerprint !== undefined && typeof raw.fingerprint !== "string") {
    throw new ContractError(
      `session ${where}: field "fingerprint" is ${typeName(raw.fingerprint)}, expected string`,
    );
  }
  require("blockingPids", "array");
  (raw.blockingPids as unknown[]).forEach((pid, i) => {
    if (typeof pid !== "number") {
      throw new ContractError(`session ${where}: blockingPids[${i}] is ${typeName(pid)}, expected number`);
    }
  });
  require("action", "string");
  require("sourceTime", "string");

  return raw as unknown as SessionView;
}

/** Check R4.1's scorecard (the header above R4.1's table).
 *
 *  `byState`'s keys are not validated against a list on purpose: the Go side
 *  keys the map by whatever `status` strings the collector emitted, so the
 *  check is "every value is a number" and nothing more. `total` is likewise not
 *  checked against the sum of `byState` — that is a server invariant, not a
 *  shape, and enforcing an arithmetic invariant here turns a server bug into a
 *  blank page, which is the trade `parseEnvelope`'s docblock makes explicitly.
 *  The two `longest*` pointers are omitempty, so they are parsed only when
 *  present.
 */
export function parseScorecardView(raw: unknown): ScorecardView {
  if (!isRecord(raw)) {
    throw new ContractError(`scorecard is ${typeName(raw)}, expected object`);
  }
  const { byState, total } = raw;
  if (!isRecord(byState)) {
    throw new ContractError(`scorecard: field "byState" is ${typeName(byState)}, expected object`);
  }
  for (const [state, n] of Object.entries(byState)) {
    if (typeof n !== "number") {
      throw new ContractError(`scorecard: byState[${JSON.stringify(state)}] is ${typeName(n)}, expected number`);
    }
  }
  if (typeof total !== "number") {
    throw new ContractError(`scorecard: field "total" is ${typeName(total)}, expected number`);
  }
  for (const field of ["longestQuery", "longestIdleInTransaction"] as const) {
    const v = raw[field];
    if (v !== undefined) parseSessionView(v);
  }
  return raw as unknown as ScorecardView;
}

/** Check one R4.4 chain: the blocked session, then each of its blockers.
 *  `blockers` has no omitempty, so an array is required and `null` is not —
 *  the empty array is legal, which is a chain node the resolver rendered with
 *  no blocker attached. */
export function parseBlockingChainView(raw: unknown): BlockingChainView {
  if (!isRecord(raw)) {
    throw new ContractError(`blocking chain is ${typeName(raw)}, expected object`);
  }
  const { blocked, blockers } = raw;
  if (!Array.isArray(blockers)) {
    throw new ContractError(`blocking chain: field "blockers" is ${typeName(blockers)}, expected array`);
  }
  // `blocked` parsed first so a chain holding a malformed row names that row.
  parseSessionView(blocked);
  blockers.forEach((b, i) => {
    if (!isRecord(b)) {
      throw new ContractError(`blocking chain: blockers[${i}] is ${typeName(b)}, expected object`);
    }
    parseSessionView(b);
  });
  return raw as unknown as BlockingChainView;
}

/** Check the whole `GET /api/v1/active-queries` body.
 *
 *  Not `parseEnvelope`: this route's body is a named struct with four keys and
 *  R8.4's generic has two, so there is no `Envelope<T>` to hand a row parser.
 *  The checks are the ones `parseEnvelope` makes — `data` must be an array and
 *  never null, `meta` must carry all three of its fields — plus the two keys
 *  the generic has no place for. The result is *built* from the parsed parts
 *  rather than cast, so a body that parses but is missing `scorecard` throws
 *  here instead of handing the page an `undefined` to render as an empty header
 *  — the `?? []` failure class, one level up.
 */
export function parseActiveQueriesResponse(json: unknown): ActiveQueriesResponse {
  if (!isRecord(json)) {
    throw new ContractError(
      `expected an ActiveQueriesResponse object from the API, got ${typeName(json)}`,
    );
  }
  const { data, blockingChains } = json;
  if (!Array.isArray(data)) {
    // The bug the generic envelope's check exists for, restated for this body:
    // a `sessions` key instead of `data`, or a bare array, or an error body
    // served with a 200.
    throw new ContractError(
      `ActiveQueriesResponse.data is ${typeName(data)}, expected array (keys present: ${
        Object.keys(json).join(", ") || "none"
      })`,
    );
  }
  if (!Array.isArray(blockingChains)) {
    throw new ContractError(
      `ActiveQueriesResponse.blockingChains is ${typeName(blockingChains)}, expected array`,
    );
  }
  return {
    data: data.map(parseSessionView),
    scorecard: parseScorecardView(json.scorecard),
    blockingChains: blockingChains.map(parseBlockingChainView),
    meta: parseMeta(json.meta),
  };
}

/** Check R4.5's terminate answer: the second of the four named, non-envelope
 *  bodies (types.ts names all four and the reason each one is not an
 *  `Envelope<T>`; `parseActiveQueriesResponse` above is the first one this file
 *  validates).
 *
 *  The dto puts no `omitempty` on any of the four fields, which is what makes
 *  each one a required check rather than an optional one: `terminated: false`
 *  on a 200 is a real answer (the doc's "the signal reached no backend"), so a
 *  missing `terminated` is not a falsy value, it is a body that is not this
 *  contract. Same argument for `actor` and `target` — the audit pair the route
 *  writes to the log line and the body from one read — and for `pid`, which the
 *  route echoes back so the caller can match the response to the request it
 *  made. The object is *built* from the four checked fields instead of cast, so
 *  a fifth key in the body is dropped rather than reaching a page as an untyped
 *  extra, and a renamed one is the throw rather than `undefined` in a toast that
 *  says the backend was terminated.
 */
export function parseTerminateResponse(raw: unknown): TerminateResponse {
  if (!isRecord(raw)) {
    throw new ContractError(`expected a TerminateResponse object from the API, got ${typeName(raw)}`);
  }
  // Field order is the dto's (`dto/sessions.go:302`), so a failure names the
  // first field the Go side would have written wrong.
  const { pid, terminated, actor, target } = raw;
  if (typeof pid !== "number") {
    throw new ContractError(`TerminateResponse.pid is ${typeName(pid)}, expected number`);
  }
  if (typeof terminated !== "boolean") {
    throw new ContractError(`TerminateResponse.terminated is ${typeName(terminated)}, expected boolean`);
  }
  if (typeof actor !== "string") {
    throw new ContractError(`TerminateResponse.actor is ${typeName(actor)}, expected string`);
  }
  if (typeof target !== "string") {
    throw new ContractError(`TerminateResponse.target is ${typeName(target)}, expected string`);
  }
  return { pid, terminated, actor, target };
}

/** Check one row of R3.1's presence report — `ExtensionPresenceView` at
 *  web/src/api/types.ts:546, `dto/queries.go:270` as of `e4ea88c`.
 *
 *  `installed` is the only place the third state lives, and the reason `null` is a
 *  contract error here rather than the not-known encoding: the Go field is `*bool`
 *  with `omitempty`, so a nil pointer is *absent from the body* and `false` is a
 *  measured answer. requirements.md:306 rules `nullable: true` on this field's
 *  schema "the defect" for exactly that reason — it "adds a second not-known
 *  encoding" (`"installed": null`) the Go type cannot emit — and says the TS type
 *  "must not widen to `boolean | null` when the field is adopted". Accepting `null`
 *  here would be that widening by the back door, so the check is: `undefined` →
 *  omit the key, `boolean` → keep it, anything else → throw. */
export function parseExtensionPresenceView(raw: unknown): ExtensionPresenceView {
  if (!isRecord(raw)) {
    throw new ContractError(`expected an ExtensionPresenceView object from the API, got ${typeName(raw)}`);
  }
  // Field order is the dto's (`dto/queries.go:270`), so a failure names the
  // first field the Go side would have written wrong.
  const { namespace, cluster, database, installed } = raw;
  if (typeof namespace !== "string") {
    throw new ContractError(`ExtensionPresenceView.namespace is ${typeName(namespace)}, expected string`);
  }
  if (typeof cluster !== "string") {
    throw new ContractError(`ExtensionPresenceView.cluster is ${typeName(cluster)}, expected string`);
  }
  if (typeof database !== "string") {
    throw new ContractError(`ExtensionPresenceView.database is ${typeName(database)}, expected string`);
  }
  if (installed === undefined) {
    // The not-known arm, and the reason the object is built field by field rather
    // than spread: `{ ...row, installed: undefined }` would put the key back with a
    // value the Go type can only express by leaving it out, and `'installed' in row`
    // would stop meaning what the wire says it means.
    return { namespace, cluster, database };
  }
  if (typeof installed !== "boolean") {
    throw new ContractError(
      `ExtensionPresenceView.installed is ${typeName(installed)}, expected boolean or absent`,
    );
  }
  return { namespace, cluster, database, installed };
}

/** Check the body of `GET /api/v1/insights/queries` — the third named, non-envelope
 *  body this file validates, after `web/src/api/envelope.ts:982` (`parseActiveQueriesResponse`) and
 *  `web/src/api/envelope.ts:1029` (`parseTerminateResponse`). The route's body is `dto.QueriesResponse`
 *  (`17abc98:api/openapi.yaml:4613`), which replaced the `QueriesEnvelope` alias over
 *  `dto.Envelope[dto.QueryView]` because "a route with a named struct has a name
 *  already, so keeping both would be two names for one body".
 *
 *  `parseEnvelope(json, parseQueryView)` — what `fetchQueries` called until this
 *  commit — validates two of the three keys and drops the third without noticing,
 *  so the generic could not stay this route's checker. All three keys are required
 *  (`required: [data, meta, pgStatStatements]`), so each is a check rather than a
 *  default: a body missing `pgStatStatements` is not a response with an empty
 *  report, it is a body that is not this contract. That is the argument
 *  `parseTerminateResponse` makes for its four fields, and the `?? []` failure class
 *  client.test.ts's header names: a missing key defaulted to a plausible empty is
 *  the one bug the whole trust boundary exists to catch. The object is built from
 *  the three checked fields, in the order types.ts declares them, so a fourth key is
 *  dropped rather than reaching a page as an untyped extra. */
export function parseQueriesResponse(json: unknown): QueryResponse {
  if (!isRecord(json)) {
    throw new ContractError(`expected a QueriesResponse object from the API, got ${typeName(json)}`);
  }
  const { data, pgStatStatements } = json;
  if (!Array.isArray(data)) {
    // Restated from parseEnvelope's own check for this body: a `queries` key where
    // the wire says `data`, a bare array, or an error body served with a 200.
    throw new ContractError(
      `QueriesResponse.data is ${typeName(data)}, expected array (keys present: ${
        Object.keys(json).join(", ") || "none"
      })`,
    );
  }
  if (!Array.isArray(pgStatStatements)) {
    throw new ContractError(
      `QueriesResponse.pgStatStatements is ${typeName(pgStatStatements)}, expected array`,
    );
  }
  return {
    meta: parseMeta(json.meta),
    queries: data.map(parseQueryView),
    pgStatStatements: pgStatStatements.map(parseExtensionPresenceView),
  };
}

/** Parse an R8.5 error body. Returns null when the body is not one, so the
 *  caller can fall back to the HTTP status line rather than throwing a second
 *  error on top of the first. */
export function parseErrorBody(json: unknown): ErrorDetail | null {
  if (!isRecord(json) || !isRecord(json.error)) return null;
  const { code, message, details } = json.error as Record<string, unknown>;
  if (typeof code !== "string" || typeof message !== "string") return null;
  return {
    code: code as ErrorCode,
    message,
    // NewError normalises a nil slice to `[]`, so a missing `details` means the
    // server did not go through NewError. Defaulting here keeps the client from
    // branching on the array's existence, which is the whole point of R8.5.
    details: Array.isArray(details) ? details.filter((d): d is string => typeof d === "string") : [],
  };
}

/* ── the PromQL pair (R8.3) ───────────────────────────────────────────────── */

/** Parse the body of `GET /api/v1/metrics/query` or `GET /api/v1/metrics/system`.
 *
 *  One parser for both routes because the Go side publishes one type for both
 *  (`internal/api/promql.go:98`, whose docblock at `internal/api/promql.go:94-97`
 *  gives the reason: "a second type with the same fields would be a second name
 *  for one shape"); `client.ts`'s two fetchers differ only in the path they
 *  request. This is the runtime half of the R16.8 pin the way `parseQuerySeries`
 *  is for `series.go` — `types.ts` declares the shape, this function is what
 *  makes a payload that does not match it a thrown `ContractError` rather than
 *  `undefined` on a page.
 *
 *  `null` is a legal body and is returned, not defaulted: the Go field is
 *  `*PromQLResult` (`internal/api/promql.go:103`) and its own docblock says an
 *  error answer carries no result at all. A *missing* key is not legal — the
 *  field has no `omitempty` — so that is the throw. */
export function parsePromQLQueryResponse(raw: unknown): PromQLQueryResponse {
  if (!isRecord(raw)) {
    throw new ContractError(
      `expected a PromQLQueryResponse object from the API, got ${typeName(raw)}`,
    );
  }
  // Field order is the Go struct's (`internal/api/promql.go:98-104`), so a
  // failure names the first field the server would have written wrong.
  const { promqlResult } = raw;
  if (promqlResult === null) return { promqlResult: null };
  if (promqlResult === undefined) {
    throw new ContractError(
      "PromQLQueryResponse.promqlResult is missing, expected an object or null",
    );
  }
  return { promqlResult: parsePromQLResult(promqlResult) };
}

/** The `promqlResult` object: a `resultType` plus the polymorphic `result`.
 *
 *  Go holds the body as `json.RawMessage` (`internal/api/promql.go:120`) and the
 *  schema narrows it to `oneOf: [array of PromQLSeries, number, string]`
 *  (`d72e464:api/openapi.yaml:4081-4086`); `types.ts` mirrors that union, and this is the
 *  check that the mirror is honest — anything else is a contract break, not a
 *  shape to be forgiving about. */
function parsePromQLResult(raw: unknown): PromQLResult {
  if (!isRecord(raw)) {
    throw new ContractError(`expected a PromQLResult object, got ${typeName(raw)}`);
  }
  const { resultType, result } = raw;
  if (typeof resultType !== "string") {
    throw new ContractError(
      `PromQLResult.resultType is ${typeName(resultType)}, expected string`,
    );
  }
  if (Array.isArray(result)) {
    return { resultType, result: result.map((s, i) => parsePromQLSeries(s, i)) };
  }
  if (typeof result === "number" || typeof result === "string") {
    return { resultType, result };
  }
  throw new ContractError(
    `PromQLResult.result is ${typeName(result)}, expected an array of series, a number or a string`,
  );
}

/** One series: a label set plus whichever sample field its result type uses.
 *  `metric` is required (`internal/api/promql.go:129`); `value` and `values` are
 *  both `omitempty` (`internal/api/promql.go:134`, `internal/api/promql.go:136`)
 *  so each is checked only when present, which is the pair
 *  `TestPromQLSeriesMarshalsPerResultType` pins from the Go side. */
function parsePromQLSeries(raw: unknown, index: number): PromQLSeries {
  if (!isRecord(raw)) {
    throw new ContractError(`PromQL result[${index}] is ${typeName(raw)}, expected an object`);
  }
  const { metric, value, values } = raw;
  if (!isRecord(metric)) {
    throw new ContractError(
      `PromQL result[${index}].metric is ${typeName(metric)}, expected an object of string labels`,
    );
  }
  // Every label value is a string in Go (`map[string]string`,
  // `internal/api/promql.go:129`), so the copy is per-key checked rather than
  // cast: a number in the JSON means the server stopped quoting label values,
  // which is the same class of break as a renamed tag.
  const labels: Record<string, string> = {};
  for (const [key, v] of Object.entries(metric)) {
    if (typeof v !== "string") {
      throw new ContractError(
        `PromQL result[${index}].metric.${key} is ${typeName(v)}, expected string`,
      );
    }
    labels[key] = v;
  }
  const series: PromQLSeries = { metric: labels };
  if (value !== undefined) {
    series.value = parseSamplePair(value, `result[${index}].value`);
  }
  if (values !== undefined) {
    if (!Array.isArray(values)) {
      throw new ContractError(
        `PromQL result[${index}].values is ${typeName(values)}, expected an array of sample pairs`,
      );
    }
    series.values = values.map((p, i) => parseSamplePair(p, `result[${index}].values[${i}]`));
  }
  return series;
}

/** The `[unix_seconds, "value"]` tuple (`internal/api/promql.go:146`,
 *  `d72e464:api/openapi.yaml:4120`). Go marshals a struct into this array; here the array
 *  *is* the type, so the check is length and element types. The value stays a
 *  `string`, not a `number` — see the note on `SamplePair` in `types.ts`. */
function parseSamplePair(raw: unknown, where: string): SamplePair {
  if (!Array.isArray(raw) || raw.length !== 2) {
    throw new ContractError(`PromQL ${where} is ${typeName(raw)}, expected a [timestamp, value] pair`);
  }
  const [timestamp, value] = raw;
  if (typeof timestamp !== "number") {
    throw new ContractError(`PromQL ${where}[0] is ${typeName(timestamp)}, expected number`);
  }
  if (typeof value !== "string") {
    throw new ContractError(`PromQL ${where}[1] is ${typeName(value)}, expected string`);
  }
  return [timestamp, value];
}

/** Check one `/api/v1/events` row and name it in the error.
 *
 *  The row type of R5.9's timeline (`33c8834:api/openapi.yaml:6962`'s `EventView`,
 *  served by `17abc98`). All seven of `dto.EventView`'s json tags are
 *  non-`omitempty` — `internal/api/dto/events.go:48-57` says so in as many
 *  words, and the reason is the `subject: ""` case: an omitted subject means
 *  "no subject" and an empty one means "the cluster itself", so the empty string
 *  has to be a check and not an omission. Two of the seven are the
 *  `namespace`/`cluster` pair R8.4's third amendment makes mandatory —
 *  `/events` takes only `ListQuery`, so an unfiltered call spans the fleet and
 *  every row names its own cluster. That makes this the shortest parser
 *  shape in the file — two identity checks and five `require`s, with no
 *  `requireIfPresent` anywhere — and the reason `parseDatabaseView:588`'s
 *  structure copies over exactly while `parseTagView:500`'s cannot: tags' eight
 *  dimension fields are omitempty because a statement with no `pgsi:` comment has
 *  five of them absent, and an event row has no field that can be.
 *
 *  `where` is `class` plus `at` rather than one field. `dto.EventView` has no id
 *  — `internal/api/dto/events.go:78`'s struct is seven fields and its header's
 *  paging section explains that the whole row is therefore the identity — so the
 *  pair that separates two rows of a page is the class and the instant, which is
 *  what `internal/api/events.go:152`'s `eventIdentity` concatenates.
 *
 *  That pair is *validated* before `require` runs, which is `parseDatabaseView:598-601`'s
 *  shape and not `parsePoolerView:225`'s ternary, and the difference is the one
 *  case the ternary cannot name. `parsePoolerView` builds its `where` behind
 *  `typeof raw.name === "string"`, so a row whose identity field is the mistyped
 *  one answers `pooler object: …` — the row loses its name exactly when the field
 *  that names it is the one under suspicion. `EventView` has that collision twice
 *  over, because `class` and `at` are both its identity and two of its seven
 *  fields: a guard-based `where` would degrade the message for a mistyped
 *  `at` *and* for a mistyped `class` — two of the seven, and the only two the
 *  message is built from. Checking the pair first means every later message
 *  carries the real pair, and the two
 *  checks carry `parseDatabaseView:598-601`'s `database row: field "database" is …`
 *  message shape for the same reason.
 *
 *  `at` is type-checked as a string and never parsed as a date. Every time field
 *  in this module is a string (`parseClusterView:146`'s `createdAt`,
 *  `parsePoolerView:218`'s `creationTime`), and `internal/api/dto/events.go:97-105`
 *  states the rule that makes a malformed one a contract break rather than a
 *  value to normalise: a collector that cannot read a real time omits the row
 *  instead of stamping a guess, so a row whose `at` is not an RFC3339 string did
 *  not come from the collector. `new Date(v).getTime()` here would turn that into
 *  `NaN` and render an empty cell; the check makes it a `ContractError`. */
export function parseEventView(raw: unknown): EventView {
  if (!isRecord(raw)) {
    throw new ContractError(`event row is ${typeName(raw)}, expected object`);
  }
  // The identity pair, validated before the require helper — the shape the
  // docblock above gives the reason for. Both messages are the
  // `parseDatabaseView:598-601` form (`<noun> row: field "x" is …`), because a row
  // whose `class` or `at` is not a string has no pair to be named by yet.
  if (typeof raw.class !== "string") {
    throw new ContractError(`event row: field "class" is ${typeName(raw.class)}, expected string`);
  }
  if (typeof raw.at !== "string") {
    throw new ContractError(`event row: field "at" is ${typeName(raw.at)}, expected string`);
  }
  const where = `${raw.class}@${raw.at}`;
  const require = (field: string, type: "string" | "number") => {
    const v = raw[field];
    if (v === undefined) throw new ContractError(`event ${where}: missing required field "${field}"`);
    if (typeof v !== type) {
      throw new ContractError(`event ${where}: field "${field}" is ${typeName(v)}, expected ${type}`);
    }
  };

  // The remaining three, in the Go struct's order
  // (`internal/api/dto/events.go:107-130`). `class` and `at` are checked above as
  // the identity pair, so all seven of the non-`omitempty` tags are still checked —
  // the case the docblock is about — and `subject` is in the list even when it is
  // `""`, which is the whole point of that paragraph.
  require("reason", "string");
  require("subject", "string");
  require("detail", "string");

  // The pair R8.4's third amendment makes mandatory: `/events` takes only
  // ListQuery, so an unfiltered call spans the fleet and every row names its own
  // cluster (see `parseDatabaseView` for the reasoning in full). Last in the
  // check order so the message precedence the rejection tests pin does not move:
  // a row missing `detail` still answers `"detail"`, not the amendment.
  require("namespace", "string");
  require("cluster", "string");

  return raw as unknown as EventView;
}

/** `PlanSampleView` — R3.10's captured plan, the row of the fourth envelope.
 *
 *  The field list is `internal/api/dto/queries.go:465-533`'s struct and not a
 *  list written here, and the required/type-checked split comes straight off its
 *  `omitempty` tags: `capturedAt`, `method` and `availability` have none and are
 *  required, `sql`, `plan`, `planHash` and `message` all have one and are
 *  type-checked only when present — the `require`/`requireIfPresent` split
 *  `parsePoolerView:219` documents. The document agrees in its own vocabulary:
 *  `1c78f88:api/openapi.yaml:5202` is `required: [capturedAt, method, availability]`.
 *
 *  `method` and `availability` are checked as strings and not against the
 *  published enums (`1c78f88:api/openapi.yaml:5211-5218` and `1c78f88:api/openapi.yaml:5219-5226`),
 *  following `parseClusterView:188`'s treatment of `credentialSource` rather than
 *  `parseQuerySeries:791-795`'s of `instanceRole`. The reason is in the mirrored
 *  type: `web/src/api/types.ts:600-601` documents the field as `string` with the
 *  union one line above it — "Documented as a union, used as a `string` on the
 *  field" — so an enum check here would enforce a constraint the TS type refuses
 *  to carry, and a fourth capture method on the Go side would break this parser
 *  before it broke the contract. `parseQuerySeries` checks its enum because there
 *  the union *is* the field's type, which its own comment gives as the condition.
 *
 *  One cross-field rule is enforced, because it is the one the contract states in
 *  words: `planHash` must exist whenever `plan` does
 *  (`1c78f88:api/openapi.yaml:5244-5247`, "Present whenever there is a plan; its absence
 *  on an available plan is a bug, not a state"). The plan↔availability pairing is
 *  *not* checked — the schema states no such rule, and
 *  `testdata/api/query-plans.json`'s second row is an
 *  `unavailable (insufficient table privileges)` sample with no plan, which
 *  R3.10's (c) makes a supported state rather than a shape to forbid.
 *
 *  `plan` is checked as an object, matching `web/src/api/types.ts:609`'s
 *  `Record<string, unknown>`. That rejects the bare array Postgres's own
 *  `EXPLAIN (FORMAT JSON)` returns (`[{ "Plan": { … } }]`): `json.RawMessage`
 *  passes the bytes through and the fixture writes an object, so the array form
 *  is a contract break here rather than a second accepted shape. */
export function parsePlanSampleView(raw: unknown): PlanSampleView {
  if (!isRecord(raw)) {
    throw new ContractError(`plan sample is ${typeName(raw)}, expected object`);
  }
  // `capturedAt` is validated first and its value becomes the address every
  // later message names, the way `parseEventView:1285` builds `where` out of
  // `class`@`at` (`:1299`): a sample with no timestamp has nothing else to be
  // named by, and the alternative is a parser whose errors cannot say which row
  // of a five-row `data` broke.
  if (typeof raw.capturedAt !== "string") {
    throw new ContractError(
      `plan sample: field "capturedAt" is ${typeName(raw.capturedAt)}, expected string`,
    );
  }
  const where = raw.capturedAt;
  const require = (field: string, type: "string") => {
    const v = raw[field];
    if (v === undefined) {
      throw new ContractError(`plan sample ${where}: missing required field "${field}"`);
    }
    if (typeof v !== type) {
      throw new ContractError(`plan sample ${where}: field "${field}" is ${typeName(v)}, expected ${type}`);
    }
  };

  // The two remaining non-`omitempty` fields, in the Go struct's order.
  require("method", "string");
  require("availability", "string");

  // The three `omitempty` string fields, in the same order. `plan` is the one
  // field whose type is not a string, so it gets its own check below rather than
  // a call to this helper.
  const requireIfPresent = (field: string) => {
    const v = raw[field];
    if (v !== undefined && typeof v !== "string") {
      throw new ContractError(`plan sample ${where}: field "${field}" is ${typeName(v)}, expected string`);
    }
  };
  requireIfPresent("sql");

  if (raw.plan !== undefined && !isRecord(raw.plan)) {
    throw new ContractError(`plan sample ${where}: field "plan" is ${typeName(raw.plan)}, expected object`);
  }
  requireIfPresent("planHash");
  // The documented coupling, enforced here rather than in a type: a sample with a
  // plan and no hash is the bug `1c78f88:api/openapi.yaml:5244-5247` names.
  if (raw.plan !== undefined && raw.planHash === undefined) {
    throw new ContractError(`plan sample ${where}: has a "plan" but no "planHash"`);
  }
  requireIfPresent("message");

  return raw as unknown as PlanSampleView;
}

/** The presentation extras a row can carry that the wire does not send yet.
 *
 * `metrics` and `topFinding` are Phase 5's R9 contract and Phase 6's insight
 * engine; dto/clusters.go leaves them out of ClusterView on purpose. The
 * fixture supplies them so the R10.12 states stay assertable, and the live
 * client supplies nothing until Phase 5 lands. */
export type RowExtras = Pick<FleetRow, "metrics" | "topFinding">;

/** Build the page's payload from a validated envelope.
 *
 * `observedAt` is `meta.generatedAt` denormalised onto each row: R10.21's
 * "data as of" stamp is per-response, but the table sorts and renders it per
 * row. `health` is R1.2's rollup, computed from the counts (health.ts). */
export function toFleetResponse(env: Envelope<ClusterView>, extras: Record<string, RowExtras> = {}): FleetResponse {
  return {
    meta: env.meta,
    clusters: env.data.map((c) => ({
      ...c,
      health: healthFor(c),
      observedAt: env.meta.generatedAt,
      ...extras[clusterId(c)],
    })),
  };
}

/** The Queries page's payload from a validated query envelope.
 *
 *  The mirror of `toFleetResponse` with the presentation half subtracted: no
 *  `health` to compute (health.ts is R1.2's rule about clusters) and no
 *  `observedAt` to denormalise (R10.21's stamp stays on `meta`, because the
 *  Queries table sorts by `totalExecTimeMs`, not by freshness). What is left is
 *  the pair A6 asked for — the same 3 lines with `queries` in place of
 *  `clusters` — and that is the point: the envelope is generic, so a new
 *  endpoint costs a row parser and a builder, not a new shape family.
 *
 *  `pgStatStatements` is the second parameter for the same reason `toFleetResponse`
 *  takes `extras`: `Envelope<T>` is `data` + `meta` and "nothing else" (web/src/api/types.ts:165),
 *  and a per-route key beside `data` belongs to the route, not to the shared shell.
 *  The default of `[]` keeps the envelope-only call sites — `emptyEnvelope`, the
 *  fixture before its `-update`, every test that builds a page from an envelope
 *  alone — compiling and answering `[]`, which is what the live route answers today
 *  (`internal/api/queries.go:218`); `parseQueriesResponse` above is the arm that
 *  supplies real rows. */
export function toQueriesResponse(
  env: Envelope<QueryView>,
  pgStatStatements: ExtensionPresenceView[] = [],
): QueryResponse {
  return { meta: env.meta, queries: env.data, pgStatStatements };
}

/** An envelope with no rows, for the R10.12 empty fixture. */
export function emptyEnvelope<T = ClusterView>(generatedAt: string): Envelope<T> {
  return { data: [], meta: { total: 0, truncated: false, generatedAt } };
}

/** Everything the banner needs: the rows this response actually served, plus
 *  their `meta`. Both the wire type and the presentation type qualify, which is
 *  the point — the banner is derived from a *response*.
 *
 *  Taking `Meta` alone was the first signature, and it is how the bug got in:
 *  with only `meta` in reach, the served count available to interpolate is
 *  `meta.total`, and R8.4 (corrected at A1's `f08b6ac`) says `meta.total` is
 *  R8.10's **pre-cut** count — matching rows across *all* pages. On a truncated
 *  page that overstates the banner by the rest of the result set: "120 clusters
 *  served" above a table rendering 50. R10.22 now names the rule directly:
 *  "The banner's served-cluster count comes from `data.length`, never
 *  `meta.total`." */
export type BannerSource<T = unknown> = { meta: Meta } & ({ data: readonly T[] } | { clusters: readonly T[] });

/** `data.length` on the wire type, `clusters.length` on the presentation type —
 *  the same number, because `toFleetResponse` maps `data` 1:1. */
function rowsServed<T>(source: BannerSource<T>): number {
  return "data" in source ? source.data.length : source.clusters.length;
}

/** What the served-count sentence counts, in both grammatical numbers.
 *
 *  A pair, not one string, because the plural is not derivable: the Queries
 *  page needs "1 query served" and "9 queries served", and `query + "s"` is the
 *  wrong one of those two. The old code hardcoded `cluster${n === 1 ? "" : "s"}`,
 *  which was right for exactly one of the three pages that called it when A6
 *  filed it (`StatePanel.tsx:55`, `:110`, `:151`) — the other two rendered
 *  "3 clusters served" above a table of sessions (A6's finding on `99f37f0`) and
 *  above a table of queries. That count is dated to the fix rather than kept
 *  current: the list below is the half that grows as pages land, and `TAG_NOUN`
 *  is its fourth entry while the three `dimensions.go` nouns below it are its
 *  fifth, sixth and seventh, and `POOLER_NOUN` and `ALERT_NOUN` are its eighth
 *  and ninth, and `EVENT_NOUN` its tenth — each added with the page that consumes
 *  it, which is what "grows as pages land" means in practice.
 *
 *  `CLUSTER_NOUN` is the parameter's default so every pre-existing call site —
 *  `Fleet.tsx`, `StatePanel.test.tsx`, and the whole `partialBanner` suite in
 *  `client.test.ts` — keeps its exact string. */
export type BannerNoun = { readonly one: string; readonly many: string };

export const CLUSTER_NOUN: BannerNoun = { one: "cluster", many: "clusters" };
export const QUERY_NOUN: BannerNoun = { one: "query", many: "queries" };
export const SESSION_NOUN: BannerNoun = { one: "session", many: "sessions" };
export const TAG_NOUN: BannerNoun = { one: "tag", many: "tags" };
// The three R3.7 rollup pages' nouns. `USER_NOUN` is "user"/"users" rather than
// "role"/"roles" because the page's title is `routes.ts:253`'s "Users" and the
// row field is `UserView.userName` (`web/src/api/types.ts:989`); R3.2's `rolname` is the
// Postgres spelling and `web/src/api/client.ts:772-774` is the record of which one the
// product uses where.
export const DATABASE_NOUN: BannerNoun = { one: "database", many: "databases" };
export const USER_NOUN: BannerNoun = { one: "user", many: "users" };
export const CLIENT_ADDRESS_NOUN: BannerNoun = {
  one: "client address",
  many: "client addresses",
};

// R10.11's and R10.26's nouns, added with the pages that consume them.
// `ALERT_NOUN` counts *alerts*, not rules: the Alerts surface's subject is the
// firing/pending set (R10.26), and the rule count is a different number — the
// 16 in `chart/templates/prometheusrule.yaml` — so the noun that counts the
// rows has to be the one the rows are.
export const POOLER_NOUN: BannerNoun = { one: "pooler", many: "poolers" };
export const ALERT_NOUN: BannerNoun = { one: "alert", many: "alerts" };

// R5.9's noun, added with the page that consumes it (`pages/EventsTimeline.tsx`).
// `c1acd9e` mirrored the payload — `client.ts:1004`'s `fetchEvents` — without
// adding the noun its banner counts, so the page that consumes it had to either
// import nothing or invent one locally; the docblock above is explicit that
// adding it here, with the page, is the pattern.
export const EVENT_NOUN: BannerNoun = { one: "event", many: "events" };

/** R10.22's banner sentence, composed from the response rather than read from a
 *  `partial` key the API does not emit.
 *
 *  `truncated` alone is not a partial render — it means there is another page
 *  (R8.10), which is a paging affordance, not a warning. The banner fires only
 *  when a namespace failed or is still loading, which is what R10.22's
 *  "3 of 4 clusters shown, and it says so" is about. `meta.generatedAt` is
 *  R10.21's page-header stamp and is deliberately not a banner input either.
 *
 *  The `namespace(s)` nouns in the two reason clauses stay hardcoded: `meta
 *  .failed` and `meta.loading` list namespaces on every page (R4.1's read is
 *  per-cluster but the failure set is the discovery pass's), so only the
 *  *subject* noun varies — which is why `noun` governs the served clause alone. */
export function partialBanner<T>(source: BannerSource<T>, noun: BannerNoun = CLUSTER_NOUN): string | null {
  const meta = source.meta;
  const failed = meta.failed ?? [];
  const loading = meta.loading ?? [];
  if (failed.length === 0 && loading.length === 0) return null;

  const parts: string[] = [];
  if (loading.length > 0) {
    parts.push(
      `${loading.length} namespace${loading.length === 1 ? "" : "s"} still in the first discovery pass (${joinNames(loading)})`,
    );
  }
  if (failed.length > 0) {
    const detail = failed
      .map((f) => {
        const stale = f.lastSuccessTime === undefined ? "" : `, stale since ${f.lastSuccessTime}`;
        return `${f.namespace} (${f.code}${stale})`;
      })
      .join(", ");
    parts.push(`${failed.length} namespace${failed.length === 1 ? "" : "s"} failed to sync: ${detail}`);
  }

  const served = `${rowsServed(source)} ${rowsServed(source) === 1 ? noun.one : noun.many} served`;
  const paging = meta.truncated && meta.nextCursor !== undefined ? ", more pages available" : "";
  return `${served}${paging}. ${parts.join("; ")}.`;
}

/** First three names, then "+N more" — a banner is one line, and a failed
 *  RBAC scope can list dozens of namespaces. */
function joinNames(names: readonly string[]): string {
  if (names.length <= 3) return names.join(", ");
  return `${names.slice(0, 3).join(", ")} +${names.length - 3} more`;
}

/* ── the search payload (R10.17) ──────────────────────────────────────────── */

/** Check `GET /api/v1/search` — R10.17's palette payload.
 *
 *  The fourth named, non-envelope body this file validates, after
 *  `web/src/api/envelope.ts:982` (`parseActiveQueriesResponse`),
 *  `web/src/api/envelope.ts:1029` (`parseTerminateResponse`) and
 *  `web/src/api/envelope.ts:1112` (`parseQueriesResponse`) — and the only one of
 *  the four composed of other answers rather than of rows. The body is the four
 *  routes' payloads beside one another (`internal/api/search.go:125-131`), so
 *  each section is checked by the parser that already serves that route and the
 *  whole is built from the results. `clusters` comes back presentation-shaped
 *  through `toFleetResponse`, `queries` through `parseQueriesResponse` rather
 *  than through `toQueriesResponse` — whose second parameter would have defaulted
 *  to `[]` and dropped the presence report the section carries — and
 *  `databases`/`users` stay envelopes, the asymmetry `types.ts` documents where
 *  it declares `FleetResponse` and `QueryResponse`.
 *
 *  `query` is the one key the top level owns, and it is the reason this parser
 *  exists at all. The Go side echoes the term back trimmed and case-folded
 *  (`internal/api/search.go:179`), which is what lets the palette tell an answer
 *  to its own keystroke from an answer to the one before it. It is also this
 *  file's `?? []` argument at full strength: an empty term is a real answer — the
 *  browse-all list (`dfd1d3a:api/openapi.yaml:7121-7122`) — so an *absent* one
 *  has to throw rather than default, or the value that means "no term yet" would
 *  be indistinguishable from a body that never carried one.
 *
 *  Field order is the Go struct's, so a failure names the first key the server
 *  would have written wrong. The four sections are named rather than left to
 *  `parseEnvelope`, whose message for a missing key is true — "expected an
 *  Envelope object from the API, got undefined" — and silent about which of the
 *  four it was. */
export function parseSearchResponse(json: unknown): SearchResponse {
  if (!isRecord(json)) {
    throw new ContractError(`expected a SearchResponse object from the API, got ${typeName(json)}`);
  }
  const { query, clusters, databases, users, queries } = json;
  if (typeof query !== "string") {
    throw new ContractError(`SearchResponse.query is ${typeName(query)}, expected string`);
  }
  for (const key of ["clusters", "databases", "users", "queries"] as const) {
    if (json[key] === undefined) {
      throw new ContractError(
        `SearchResponse.${key} is absent (keys present: ${Object.keys(json).join(", ") || "none"})`,
      );
    }
  }
  return {
    query,
    clusters: toFleetResponse(parseEnvelope(clusters, parseClusterView)),
    databases: parseEnvelope(databases, parseDatabaseView),
    users: parseEnvelope(users, parseUserView),
    queries: parseQueriesResponse(queries),
  };
}
