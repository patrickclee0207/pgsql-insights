/* The source switch (fixture vs live) and the trust boundary on a payload.
 *
 * The `parseEnvelope` block here is the regression test for the bug the
 * wire/presentation split exists to fix: `await res.json() as FleetResponse`
 * plus `raw.clusters ?? []` rendered an empty Fleet page against a working API,
 * because a cast checks nothing and `?? []` turned a missing key into a
 * plausible empty state. Both halves are asserted below — the throw, and the
 * fact that the http path now goes through it.
 */

import { afterEach, describe, expect, it, vi } from "vitest";

import {
  FIXTURE_ACTIVE_QUERIES,
  FIXTURE_EMPTY,
  FIXTURE_ENVELOPE,
  FIXTURE_FLEET,
  FIXTURE_QUERY_DETAIL, FIXTURE_QUERY_PLANS,
  FIXTURE_QUERY_SERIES,
  FIXTURE_QUERIES,
  FIXTURE_PARTIAL,
  FIXTURE_TRUNCATED_PARTIAL,
  FIXTURE_UNAVAILABLE,
  FIXTURE_CLUSTERS,
  FIXTURE_GENERATED_AT,
  FIXTURE_TAGS,
  FIXTURE_TERMINATE_SESSION,
  FIXTURE_POOLERS,
  FIXTURE_DATABASES,
  FIXTURE_USERS,
  FIXTURE_CLIENT_ADDRESSES,
  FIXTURE_METRICS_QUERY,
  FIXTURE_METRICS_SYSTEM,
  FIXTURE_EVENTS,
  FIXTURE_SEARCH,
  FIXTURE_SEARCH_WIRE,
} from "./fixtures";
import {
  ApiError,
  FIXTURES,
  fetchActiveQueries,
  fetchClientAddresses,
  fetchDatabases,
  fetchEvents,
  fetchFleet,
  fetchMetricsQuery,
  fetchMetricsSystem,
  fetchPoolers,
  fetchQueries,
  fetchQueryDetail, fetchQueryPlans,
  fetchQuerySeries,
  fetchSearch,
  fetchTags,
  fetchUsers,
  resolveConfig,
  terminateSession,
  type FixtureName,
} from "./client";
import {
  CLUSTER_NOUN,
  ContractError,
  emptyEnvelope,
  parseActiveQueriesResponse,
  parseClientAddressView,
  parseDatabaseView,
  parseEnvelope,
  parseErrorBody,
  parseEventView,
  parseExtensionPresenceView,
  parsePlanSampleView, parsePoolerView,
  parseQueriesResponse,
  parseQuerySeries,
  parseSessionView,
  parseTagView,
  parseTerminateResponse,
  parseUserView,
  partialBanner,
  QUERY_NOUN,
  SESSION_NOUN,
  TAG_NOUN,
  toFleetResponse,
} from "./envelope";
import type { ClusterView, Envelope, ErrorDetail, FleetResponse, Meta, QuerySeries } from "./types";
import OPENAPI_YAML from "../../../api/openapi.yaml?raw";
// The fixture's own bytes, imported directly. `FIXTURE_QUERIES` is now the
// `QueryResponse` built from them, so a parser test that wants the wire body —
// the two-key body below it, or the three-key one `ae9cc86` produced — has to
// name the json: the presentation type has already renamed `data` to `queries`.
import apiQueriesJson from "../../../testdata/api/queries.json";
// R10.17's wire body comes from the fixtures file now: the json import used
// to be named here, and the pair R8.4's third amendment fills into the
// databases and users sections lives in `FIXTURE_SEARCH_WIRE` — the stub must be
// the filled wire, because `parseSearchResponse` polices the pair the live
// arm will police too.
import * as api from "./client";

describe("resolveConfig", () => {
  it("defaults to the fixture", () => {
    expect(resolveConfig("", {}).source).toBe("fixture");
  });

  it("honours ?fixture=0 to force the live client", () => {
    expect(resolveConfig("?fixture=0", {}).source).toBe("http");
    expect(resolveConfig("?fixture=false", {}).source).toBe("http");
  });

  it("honours ?fixture=1 to force the fixture", () => {
    expect(resolveConfig("?fixture=1", { VITE_PGSI_FIXTURE: "0" }).source).toBe("fixture");
  });

  it("reads VITE_PGSI_FIXTURE=0 as the build-time switch", () => {
    expect(resolveConfig("", { VITE_PGSI_FIXTURE: "0" }).source).toBe("http");
  });

  it("keeps an API base for the http source and defaults it to same-origin", () => {
    expect(resolveConfig("?fixture=0", { VITE_PGSI_API_BASE: "http://localhost:8080" }).apiBase).toBe(
      "http://localhost:8080",
    );
    expect(resolveConfig("", {}).apiBase).toBe("");
  });

  it("names a fixture in the URL so every R10.12 state has a stable URL", () => {
    const expected: Record<FixtureName, FleetResponse> = {
      fleet: FIXTURE_FLEET,
      empty: FIXTURE_EMPTY,
      partial: FIXTURE_PARTIAL,
      "truncated-partial": FIXTURE_TRUNCATED_PARTIAL,
      unavailable: FIXTURE_UNAVAILABLE,
    };
    for (const name of ["fleet", "empty", "partial", "truncated-partial", "unavailable"] as const) {
      const cfg = resolveConfig(`?fixture=${name}`, {});
      expect(cfg.source).toBe("fixture");
      expect(cfg.fixture).toBe(name);
      // The named config resolves to the payload the state panel renders for it.
      expect(FIXTURES[name]).toBe(expected[name]);
    }
  });

  it("ignores an unknown fixture name and falls back to the default", () => {
    expect(resolveConfig("?fixture=banana", {}).fixture).toBe("fleet");
  });

  it("reads ?delay as the fixture's latency, clamped to a sane range", () => {
    expect(resolveConfig("", {}).delayMs).toBe(60);
    expect(resolveConfig("?delay=5000", {}).delayMs).toBe(5000);
    expect(resolveConfig("?delay=-3", {}).delayMs).toBe(60);
    expect(resolveConfig("?delay=999999", {}).delayMs).toBe(60_000);
    expect(resolveConfig("?delay=soon", {}).delayMs).toBe(60);
  });
});

describe("parseEnvelope", () => {
  /** The exact body the old client accepted and rendered as an empty fleet.
   *  It is a valid-looking Phase 1b shape with the Phase 1a payload inside it
   *  mislabelled: `clusters` where the contract says `data`, and `generatedAt`
   *  hoisted to the top level where the contract puts it under `meta`. */
  const preSplit = {
    generatedAt: FIXTURE_GENERATED_AT,
    clusters: FIXTURE_EMPTY.clusters,
  };

  it("throws on the shape the cast used to accept", () => {
    expect(() => parseEnvelope(preSplit)).toThrow(ContractError);
    // The message names the keys that did arrive, which is what turns a blank
    // page into a diagnosable one.
    expect(() => parseEnvelope(preSplit)).toThrow(/keys present: generatedAt, clusters/);
  });

  it("throws rather than defaulting a missing data array to empty", () => {
    // `?? []` was the masking operator. An empty fleet must be an empty
    // `data`, never an absent one.
    expect(() => parseEnvelope({ meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT } })).toThrow(
      /Envelope.data is undefined, expected array/,
    );
  });

  it("accepts a bare object with a valid data array and meta", () => {
    const env = parseEnvelope({
      data: [],
      meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT },
    });
    expect(env.data).toEqual([]);
    expect(env.meta.generatedAt).toBe(FIXTURE_GENERATED_AT);
  });

  it("rejects non-objects and arrays at the top level", () => {
    expect(() => parseEnvelope(null)).toThrow(/expected an Envelope object from the API, got null/);
    expect(() => parseEnvelope("[]")).toThrow(/got string/);
    expect(() => parseEnvelope([])).toThrow(/got array/);
  });

  it("checks meta's three required fields and names the one that is wrong", () => {
    const data = { data: [], meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT } };
    expect(() => parseEnvelope({ ...data, meta: { ...data.meta, total: "0" } })).toThrow(/meta.total is string/);
    expect(() => parseEnvelope({ ...data, meta: { ...data.meta, truncated: 0 } })).toThrow(
      /meta.truncated is number/,
    );
    expect(() => parseEnvelope({ ...data, meta: { ...data.meta, generatedAt: null } })).toThrow(
      /meta.generatedAt is null/,
    );
    expect(() => parseEnvelope({ data: [] })).toThrow(/Envelope.meta is undefined/);
  });

  it("tolerates the omitempty meta fields being absent", () => {
    // nextCursor/failed/loading are `omitempty` in Go; their absence is the
    // normal case and must not be a contract break.
    const env = parseEnvelope({ data: [], meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT } });
    expect(env.meta.nextCursor).toBeUndefined();
    expect(env.meta.failed).toBeUndefined();
    expect(env.meta.loading).toBeUndefined();
  });

  it("names the offending row, not just the envelope", () => {
    const rows = [
      {
        namespace: "cookbook",
        name: "cookbook-pg",
        phase: "Cluster in healthy state",
        instances: 1,
        readyInstances: 1,
        servingInstances: 1,
        pgMajor: 17,
        instanceList: [],
        conditions: [],
        certificates: { expirations: {} },
        pvcs: [],
        services: [],
        poolers: [],
        credentialSource: "secret-cluster",
        createdAt: "2026-09-01T00:00:00Z",
      },
      { namespace: "freeidp", name: "freeidp-pg" },
    ];
    expect(() => parseEnvelope({ data: rows, meta: { total: 2, truncated: false, generatedAt: FIXTURE_GENERATED_AT } })).toThrow(
      /cluster freeidp\/freeidp-pg: missing required field "phase"/,
    );
  });

  it("accepts pgMajor null (R1.3) and rejects pgMajor of any other type", () => {
    const base = {
      namespace: "x",
      name: "y",
      phase: "p",
      instances: 0,
      readyInstances: 0,
      servingInstances: 0,
      instanceList: [],
      conditions: [],
      certificates: { expirations: {} },
      pvcs: [],
      services: [],
      poolers: [],
      credentialSource: "secret-cluster",
      createdAt: "2026-09-01T00:00:00Z",
    };
    const meta = { total: 1, truncated: false, generatedAt: FIXTURE_GENERATED_AT };
    expect(() => parseEnvelope({ data: [{ ...base, pgMajor: null }], meta })).not.toThrow();
    expect(() => parseEnvelope({ data: [{ ...base, pgMajor: "17" }], meta })).toThrow(
      /field "pgMajor" is string, expected number or null/,
    );
    expect(() => parseEnvelope({ data: [base], meta })).toThrow(/missing required field "pgMajor"/);
  });

  it("requires certificates.expirations to be an object, since Go never omits it", () => {
    const meta = { total: 1, truncated: false, generatedAt: FIXTURE_GENERATED_AT };
    expect(() =>
      parseEnvelope({
        data: [
          {
            namespace: "x",
            name: "y",
            phase: "p",
            instances: 0,
            readyInstances: 0,
            servingInstances: 0,
            pgMajor: null,
            instanceList: [],
            conditions: [],
            certificates: {},
            pvcs: [],
            services: [],
            poolers: [],
            credentialSource: "secret-cluster",
            createdAt: "2026-09-01T00:00:00Z",
          },
        ],
        meta,
      }),
    ).toThrow(/certificates.expirations is not an object/);
  });
});

describe("parseQuerySeries", () => {
  /** `testdata/api/query-series.json`'s first entry, via `FIXTURE_QUERY_SERIES`.
   *
   *  This block used to carry its own copy of the object. The inlining was a known
   *  gap rather than a choice — `4cef345` shipped the route with `series.go`, its
   *  Go test, the openapi entry and the handler, and left `query-series.json` out,
   *  so the test read the document's example because there was no fixture to read
   *  — and the literal's own comment named this file as the fix and promised that
   *  when the fixture landed the assertions below would not change, only where the
   *  object came from. They did not change, with one exception worth naming: two of
   *  them hardcoded the old fingerprint (see `PREFIX`). A1's `8b046ef` added the
   *  JSON and the Go test that guards it, `web/src/api/fixtures.ts:117` is the TS half, and
   *  `18ae97d` made the openapi example that file's bytes — so the example, the
   *  fixture and this test are one object now, which is the whole point of R16.8.
   *
   *  Entry 0 is the entry with every `omitempty` label present and two points,
   *  which is the shape the variant cases below mutate. The fixture's other two
   *  entries are the no-labels and `points: []` shapes, so importing the file
   *  covers all three where the inlined example covered one. */
  const EXAMPLE = FIXTURE_QUERY_SERIES.data[0]!;

  /** The row-identifying prefix, derived rather than spelled out.
   *
   *  `web/src/api/envelope.ts:451` builds it as `raw.fingerprint.slice(0, 12)`. Two of the
   *  cases below hardcoded `9f86d081884c` — the openapi example's fingerprint —
   *  so the moment the object came from the fixture instead, those two went red
   *  while every other assertion in the block stayed green. Deriving it from
   *  `EXAMPLE` deletes the second copy instead of re-syncing it (docs/agents.md §5
   *  rule 10), so the pair cannot drift again; a fingerprint is hex, so
   *  interpolating one into a `RegExp` needs no escaping. */
  const PREFIX = EXAMPLE.fingerprint.slice(0, 12);

  it("parses the published example", () => {
    const parsed = parseQuerySeries(EXAMPLE);
    // The parser validates and returns; it does not normalise, so the row that
    // comes back is the row that went in (the same property
    // parseClusterView/parseQueryView have).
    expect(parsed).toEqual(EXAMPLE);
    expect(parsed.points).toHaveLength(2);
  });

  it("parses through parseEnvelope's generic overload", () => {
    // The call form the overload pair exists to allow: `parseEnvelope(json)`
    // alone would type this payload's rows as ClusterView and the Detail chart
    // would not compile against its own data. The annotation is the assertion —
    // a regression in the pair shows up as TS2322 here, not as a runtime pass.
    const env: Envelope<QuerySeries> = parseEnvelope(
      { data: [EXAMPLE], meta: { total: 1, truncated: false, generatedAt: "2026-11-21T09:12:03Z" } },
      parseQuerySeries,
    );
    expect(env.data[0]?.fingerprint).toBe(EXAMPLE.fingerprint);
    expect(env.meta.total).toBe(1);
  });

  it("rejects a missing fingerprint, naming the row by its type", () => {
    const { fingerprint, ...rest } = EXAMPLE;
    expect(fingerprint).toBeDefined();
    // `where` is built *from* the fingerprint, so a row missing that field is
    // named by the typeName fallback — the same behaviour parseClusterView has
    // for a cluster with no name. Asserted rather than assumed, because the
    // alternative reading of this case is "the parser can't identify the row".
    expect(() => parseQuerySeries(rest)).toThrow(
      /query-series object: missing required field "fingerprint"/,
    );
  });

  it("names the fingerprint in the message for every other missing field", () => {
    // The row-identification rule that matters in a multi-entry payload: with
    // seven entries in `data`, "missing required field" alone does not say which.
    const { namespace, ...rest } = EXAMPLE;
    expect(namespace).toBeDefined();
    expect(() => parseQuerySeries(rest)).toThrow(
      new RegExp(`query-series ${PREFIX}: missing required field "namespace"`),
    );
  });

  it("rejects points:null, which Go never emits", () => {
    // `points` has no `omitempty` (series.go:152), so a fingerprint with no
    // samples serialises as `"points": []`. A null is not that: it is the
    // `?? []`-style lie this module exists to refuse.
    expect(() => parseQuerySeries({ ...EXAMPLE, points: null })).toThrow(
      /field "points" is null, expected array/,
    );
  });

  it("rejects a missing points array", () => {
    const { points, ...rest } = EXAMPLE;
    expect(points).toBeDefined();
    expect(() => parseQuerySeries(rest)).toThrow(/missing required field "points"/);
  });

  it("checks inside the array, and names the owning fingerprint in the message", () => {
    // The case the sibling parsers skip on purpose and this one does not: the
    // array *is* the payload here, so a short point is a hole in the chart.
    const { lockTimeSeconds, ...short } = EXAMPLE.points[0]!;
    expect(lockTimeSeconds).toBeDefined();
    expect(() => parseQuerySeries({ ...EXAMPLE, points: [short] })).toThrow(
      new RegExp(`query ${PREFIX}: points\\[0\\] missing required field "lockTimeSeconds"`),
    );
  });

  it("rejects a numeric field served as a string", () => {
    // The openapi example writes `rows: 1200`; a server that stringifies it —
    // as JSON-from-Prometheus does for sample values — is a contract break, not
    // something to `Number()` into plausibility.
    expect(() =>
      parseQuerySeries({ ...EXAMPLE, points: [{ ...EXAMPLE.points[0]!, rows: "1200" }] }),
    ).toThrow(/points\[0\]\.rows is string, expected number/);
  });

  it("accepts null in the two nullable slots, which is what R8.3's absence looks like", () => {
    // The case the fixture cannot express, and the reason this test exists apart
    // from the ones above: `testdata/api/query-series.json` has zero nulls
    // (`grep -c null` → `0`), so every other assertion in this block runs on a
    // payload where both nullable fields carry values. R8.3's ruling at
    // `7cecc49` (A1's `d0ea2c4`) made `lockTimeSeconds` and `ioTimeSeconds`
    // `*float64` — `dto/series.go:75-76`, `nullable: true` at
    // `ae05c96:api/openapi.yaml:2958` and `:2968` — so a fingerprint with no lock waits
    // answers with a null, and until this commit that response failed the parse:
    // `typeof null === "object"`, which is not `"number"`.
    const point = { ...EXAMPLE.points[0]!, lockTimeSeconds: null, ioTimeSeconds: null };
    expect(() => parseQuerySeries({ ...EXAMPLE, points: [point] })).not.toThrow();
  });

  it("checks ioTimeSeconds, the field this parser never checked", () => {
    // `dto/series.go:69-76` declares seven fields and `ae05c96:api/openapi.yaml:2930-2937`
    // requires seven; the parser checked six, and `ioTimeSeconds` was the
    // missing one (A2 filed it). Before this commit a point with no
    // `ioTimeSeconds` key parsed, and the returned row asserted a field its own
    // type says is there — the sibling of the `lockTimeSeconds` case above,
    // which is the only one of the two that used to be checked.
    const { ioTimeSeconds, ...rest } = EXAMPLE.points[0]!;
    expect(ioTimeSeconds).toBeDefined();
    expect(() => parseQuerySeries({ ...EXAMPLE, points: [rest] })).toThrow(
      new RegExp(`query ${PREFIX}: points\\[0\\] missing required field "ioTimeSeconds"`),
    );
  });

  it("still rejects null in a non-nullable slot", () => {
    // The half that keeps the parser a parser: teaching two slots to accept null
    // must not teach the other four. `executionTimeSeconds` is a plain `float64`
    // (`dto/series.go:71`), so a null there is a contract break, not an absence —
    // and the message says `expected number`, with no `or null`.
    expect(() =>
      parseQuerySeries({
        ...EXAMPLE,
        points: [{ ...EXAMPLE.points[0]!, executionTimeSeconds: null }],
      }),
    ).toThrow(/points\[0\]\.executionTimeSeconds is null, expected number/);
  });

  it("names the union in the message when a nullable field has the wrong type", () => {
    // `expected number or null`, not `expected number`: the message is the only
    // place a caller learns which kind of slot rejected the value, and the
    // nullable entry point has to say so or the two entry points are
    // indistinguishable in a stack trace.
    expect(() =>
      parseQuerySeries({
        ...EXAMPLE,
        points: [{ ...EXAMPLE.points[0]!, lockTimeSeconds: "0.0031" }],
      }),
    ).toThrow(/points\[0\]\.lockTimeSeconds is string, expected number or null/);
  });

  it("accepts the cluster-aggregated answer, with all five omitempty labels absent", () => {
    // The non-obvious legal shape, and the one the Detail chart actually asks
    // for: QueryDetailView's chart has no pod (dto/queries.go:11-34 points it at
    // this route for the fingerprint's series across the cluster), so the answer
    // carries no `pod`, no `instanceRole`, and — for a multi-database cluster —
    // no `datname`/`usename` either. A parser that demanded the label fields
    // would throw on the response the chart is documented to receive.
    expect(() =>
      parseQuerySeries({
        fingerprint: EXAMPLE.fingerprint,
        namespace: EXAMPLE.namespace,
        cluster: EXAMPLE.cluster,
        points: [],
      }),
    ).not.toThrow();
  });

  it("rejects an instanceRole outside the published enum", () => {
    // `unhealthy` is a member of the *clusters* union (InstanceRole, R1.2's word
    // for a pod up with postgres not running) and not of this one
    // (`enum: [primary, replica]`): a sample belongs to an instance that was
    // primary or replica at sample time. Accepting it in TS would let a value
    // the document forbids through a green build.
    expect(() => parseQuerySeries({ ...EXAMPLE, instanceRole: "unhealthy" })).toThrow(
      /field "instanceRole" is "unhealthy", expected "primary" or "replica"/,
    );
  });
});

describe("parseErrorBody", () => {
  it("reads an R8.5 body", () => {
    const detail = parseErrorBody({ error: { code: "NotReady", message: "discovery has not synced", details: [] } });
    expect(detail).toEqual({ code: "NotReady", message: "discovery has not synced", details: [] } as ErrorDetail);
  });

  it("returns null for a body that is not an error, so the caller falls back to the status line", () => {
    expect(parseErrorBody({ data: [], meta: {} })).toBeNull();
    expect(parseErrorBody(null)).toBeNull();
    expect(parseErrorBody({ error: "NotReady" })).toBeNull();
  });

  it("defaults a missing details to [] rather than branching on it", () => {
    // NewError normalises a nil slice to `[]`; a body without it did not come
    // from NewError, and the client must not have to test for the key.
    const detail = parseErrorBody({ error: { code: "Internal", message: "boom" } });
    expect(detail?.details).toEqual([]);
  });
});

describe("toFleetResponse", () => {
  it("derives health and observedAt onto every row", () => {
    const env: Envelope<ClusterView> = {
      data: [
        {
          namespace: "x",
          name: "y",
          phase: "Cluster in healthy state",
          instances: 2,
          readyInstances: 2,
          servingInstances: 2,
          pgMajor: 17,
          instanceList: [],
          conditions: [],
          certificates: { expirations: {} },
          pvcs: [],
          services: [],
          poolers: [],
          credentialSource: "secret-cluster",
          createdAt: "2026-09-01T00:00:00Z",
        },
      ],
      meta: { total: 1, truncated: false, generatedAt: FIXTURE_GENERATED_AT },
    };
    const out = toFleetResponse(env);
    expect(out.meta).toBe(env.meta);
    expect(out.clusters[0]?.health).toBe("healthy");
    // R10.21's per-response stamp, denormalised onto the row the table sorts on.
    expect(out.clusters[0]?.observedAt).toBe(FIXTURE_GENERATED_AT);
    // Phase 1a sends no metrics, so the live path leaves the extras absent
    // rather than inventing them.
    expect(out.clusters[0]?.metrics).toBeUndefined();
    expect(out.clusters[0]?.topFinding).toBeUndefined();
  });

  it("spreads the presentation extras over the wire fields without clobbering them", () => {
    const out = toFleetResponse(parseEnvelope({ data: [], meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT } }));
    expect(out.clusters).toEqual([]);
    // The fixture is the case with extras; every one of its rows keeps its own
    // wire fields after the spread.
    for (const row of FIXTURE_FLEET.clusters) {
      expect(row.namespace).toBeDefined();
      expect(row.name).toBeDefined();
      expect(row.metrics).toBeDefined();
    }
  });
});

describe("partialBanner", () => {
  /** Build an envelope serving `rows` of the four reference clusters with
   *  `meta` around them.
   *
   *  The signature takes a response, not a `Meta`, and this helper is why the
   *  test had to change with it: passing bare `{ total: 3, ... }` objects is
   *  what let the bug hide, because `meta.total` was the only count in reach.
   *  Constructing a real `Envelope<ClusterView>` forces every case to say how
   *  many rows it served *and* what `total` claims, so the two can disagree. */
  const env = (rows: number, meta: Omit<Meta, "generatedAt">): Envelope<ClusterView> => ({
    data: FIXTURE_ENVELOPE.data.slice(0, rows),
    meta: { ...meta, generatedAt: FIXTURE_GENERATED_AT },
  });

  it("is null for a full render, even when truncated", () => {
    // R8.10's `truncated` is a paging affordance, not a warning.
    expect(partialBanner(FIXTURE_ENVELOPE)).toBeNull();
    expect(partialBanner(env(4, { total: 4, truncated: true, nextCursor: "abc" }))).toBeNull();
  });

  it("names a loading namespace (R10.22)", () => {
    expect(partialBanner(env(3, { total: 3, truncated: false, loading: ["freeidp"] }))).toBe(
      "3 clusters served. 1 namespace still in the first discovery pass (freeidp).",
    );
  });

  it("names a failed namespace with its code and staleness", () => {
    const banner = partialBanner(
      env(3, {
        total: 3,
        truncated: true,
        nextCursor: "eyJv",
        failed: [
          {
            namespace: "cookbook",
            code: "Forbidden",
            message: "cannot list pods",
            lastSuccessTime: "2026-11-19T09:00:00Z",
          },
        ],
      }),
    );
    expect(banner).toContain("3 clusters served, more pages available");
    expect(banner).toContain("cookbook (Forbidden, stale since 2026-11-19T09:00:00Z)");
  });

  it("counts served rows, not meta.total, on a truncated page (R10.22)", () => {
    // The regression A3 found. R8.4's corrected wording makes `meta.total` the
    // pre-cut count — matching rows across *all* pages — so with 4 matching and
    // a 2-row page, a banner built from `total` announces "4 clusters served"
    // above a table rendering 2. R10.22 names the fix: `data.length`, never
    // `meta.total`.
    const truncatedPartial = env(2, {
      total: 4,
      truncated: true,
      nextCursor: "eyJvZmZzZXQiOjJ9",
      loading: ["freeidp", "open-webui"],
    });
    const banner = partialBanner(truncatedPartial);
    expect(banner).toBe(
      "2 clusters served, more pages available. 2 namespaces still in the first discovery pass (freeidp, open-webui).",
    );
    expect(banner).not.toContain("4 clusters served");

    // The same number through the other arm of BannerSource: the banner reads
    // `clusters.length` off the presentation type, which toFleetResponse maps
    // 1:1 from `data`, so the two arms cannot drift apart.
    expect(partialBanner(toFleetResponse(truncatedPartial))).toBe(banner);
    expect(partialBanner(FIXTURE_TRUNCATED_PARTIAL)).toBe(banner);
  });

  it("counts the subject the caller names, in both numbers", () => {
    // The sentence hardcoded "cluster(s)", so the Queries and Active Queries
    // pages both announced clusters above a table of something else (A6's
    // finding on `99f37f0`). The *pair* form is what this case exists to pin:
    // `QUERY_NOUN` has to yield "1 query" and "9 queries", and a one-string
    // parameter with an `s` appended renders "1 querys" — which a test that only
    // checked the plural would pass by accident.
    expect(partialBanner(env(1, { total: 1, truncated: false, loading: ["cookbook"] }), QUERY_NOUN)).toBe(
      "1 query served. 1 namespace still in the first discovery pass (cookbook).",
    );
    expect(partialBanner(env(3, { total: 3, truncated: false, loading: ["cookbook"] }), QUERY_NOUN)).toBe(
      "3 queries served. 1 namespace still in the first discovery pass (cookbook).",
    );
    expect(
      partialBanner(
        env(3, { total: 3, truncated: true, nextCursor: "eyJv", loading: ["cookbook"] }),
        SESSION_NOUN,
      ),
    ).toBe(
      "3 sessions served, more pages available. 1 namespace still in the first discovery pass (cookbook).",
    );
    // `TAG_NOUN` is the fourth entry and the case R10.22 names for a new noun:
    // both numbers, because a one-string parameter that appends `s` renders
    // "1 tags" and a plural-only check passes that by accident.
    expect(partialBanner(env(1, { total: 1, truncated: false, loading: ["cookbook"] }), TAG_NOUN)).toBe(
      "1 tag served. 1 namespace still in the first discovery pass (cookbook).",
    );
    // 4, not 6: `env` slices `FIXTURE_ENVELOPE.data`, which has four rows, so
    // `env(6, …)` serves four and the banner says four — the assertion would
    // have caught a plural-only check either way, but a row count the fixture
    // cannot supply tests the builder, not the noun.
    expect(partialBanner(env(4, { total: 4, truncated: false, loading: ["cookbook"] }), TAG_NOUN)).toBe(
      "4 tags served. 1 namespace still in the first discovery pass (cookbook).",
    );
    // Omitting the argument is byte-identical to passing `CLUSTER_NOUN`, which is
    // the guarantee `Fleet.tsx` and every pre-existing case above rely on.
    const m: Omit<Meta, "generatedAt"> = { total: 3, truncated: false, loading: ["cookbook"] };
    expect(partialBanner(env(3, m))).toBe(partialBanner(env(3, m), CLUSTER_NOUN));
  });

  it("truncates a long namespace list instead of wrapping the banner", () => {
    const banner = partialBanner(env(0, { total: 5, truncated: false, loading: ["a", "b", "c", "d", "e"] }));
    expect(banner).toContain("0 clusters served");
    expect(banner).toContain("(a, b, c +2 more)");
  });

  it("is what StatePanel keys the partial state off", () => {
    expect(partialBanner(FIXTURE_PARTIAL)).not.toBeNull();
    expect(partialBanner(FIXTURE_TRUNCATED_PARTIAL)).not.toBeNull();
    expect(partialBanner(FIXTURE_FLEET)).toBeNull();
  });
});

/* The network stand-in and the two ClientConfigs, shared by every fetcher block.
 *
 * These lived inside `describe("fetchFleet over http")` while that was the only
 * block with an http arm. `fetchQueries`/`fetchQueryDetail`/`fetchQuerySeries`
 * need the same two things, and a `stub` per describe is four copies of the one
 * line every http assertion in this file depends on — the same
 * two-copies-of-a-fact problem the fixture import exists to remove on the data
 * side. The cast is on the Response, not on the payload: `fetch`'s return type
 * demands the whole `Response` interface (headers, url, clone, …) and the client
 * reads only `ok`, `status`, `statusText` and the body. The bug this file exists
 * for was casting *data* — see the ContractError cases.
 *
 * It holds the bytes and derives both accessors from them, which is what a
 * Response is. Stubbing `json()` with the object itself — the form this had —
 * let a test pass on a body the client could never have produced by parsing: the
 * 502 test passed `json: async () => "<html>…"` to a client that called
 * `res.json()`, so the parse succeeded by never running, and the SyntaxError a
 * real proxy would have caused stayed invisible behind a green suite.
 *
 * `delayMs: 0` on both configs: the fixture arm's latency is `resolveConfig`'s
 * business (it parses `?delay=`), and a suite that awaited 60ms per fetch would
 * be 60ms of waiting for nothing. */
const realFetch = globalThis.fetch;
afterEach(() => {
  globalThis.fetch = realFetch;
  vi.restoreAllMocks();
});

function stub(body: unknown, ok = true, status = 200, statusText = "OK") {
  const text = typeof body === "string" ? body : JSON.stringify(body);
  const res = {
    ok,
    status,
    statusText,
    text: async () => text,
    json: async () => JSON.parse(text) as unknown,
  } as unknown as Response;
  globalThis.fetch = vi.fn(async () => res);
}

const http = { source: "http", apiBase: "", fixture: "fleet", delayMs: 0 } as const;
const fixture = { source: "fixture", apiBase: "", fixture: "fleet", delayMs: 0 } as const;

describe("fetchFleet over http", () => {
  it("GETs the contract path on the same origin", async () => {
    stub({ data: [], meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT } });
    await fetchFleet(http);
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe("/api/v1/clusters");
  });

  it("strips a trailing slash from a configured base", async () => {
    stub({ data: [], meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT } });
    await fetchFleet({ ...http, apiBase: "http://localhost:8080/" });
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe("http://localhost:8080/api/v1/clusters");
  });

  it("throws ContractError on a 200 whose body is not an envelope", async () => {
    // The end-to-end form of the bug: 200 OK, parseable JSON, no `data`.
    stub({ generatedAt: FIXTURE_GENERATED_AT, clusters: [] });
    await expect(fetchFleet(http)).rejects.toThrow(ContractError);
  });

  it("returns the parsed envelope for a valid 200", async () => {
    stub({ data: [], meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT } });
    const out = await fetchFleet(http);
    expect(out.meta.generatedAt).toBe(FIXTURE_GENERATED_AT);
    expect(out.clusters).toEqual([]);
  });

  it("raises an ApiError carrying the R8.5 code on a non-2xx", async () => {
    stub({ error: { code: "Forbidden", message: "cannot list namespaces", details: ["ns/x"] } }, false, 403, "Forbidden");
    const err = await fetchFleet(http).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(Error);
    expect((err as Error).message).toBe("GET → 403 Forbidden: cannot list namespaces — ns/x");
    expect((err as { code?: string }).code).toBe("Forbidden");
  });

  it("is an ApiError when the error body is not JSON at all", async () => {
    // A proxy in front of the binary answers a 502 with an HTML page. That used
    // to reject inside `res.json()`, before the `ok` branch could run, so the
    // caller got `SyntaxError: Unexpected token '<'` and lost the ApiError shape
    // the error panel is built on — the error surface depended on the body being
    // parseable. The stub used to hand back `json: async () => "<html>…"`, which
    // parses because it never runs; this one holds the bytes and fails the way a
    // real Response fails.
    stub("<html>502 Bad Gateway</html>", false, 502, "Bad Gateway");
    const err = await fetchFleet(http).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect((err as Error).message).toBe("GET → 502 Bad Gateway");
    expect((err as { code?: string }).code).toBeUndefined();
  });

  it("falls back to the status line when a parseable error body is not an R8.5 body", async () => {
    // The other half of `describeFailure`: JSON that parses but carries no
    // `error` key — a gateway with its own JSON error shape. The parse succeeds,
    // `parseErrorBody` returns null, and the message is the status line alone.
    stub({ status: "degraded" }, false, 503, "Service Unavailable");
    const err = await fetchFleet(http).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect((err as Error).message).toBe("GET → 503 Service Unavailable");
    expect((err as { code?: string }).code).toBeUndefined();
  });

  it("is a ContractError when a 200 body is not JSON", async () => {
    // The success arm's half of the same rule. `parseJson` reports the
    // unparseable body as `undefined`, and the `!res.ok` branch cannot claim it —
    // the request succeeded — so the 200 arm has to turn it into an error rather
    // than return it as a value, which is what a cast used to do with it.
    stub("<html>ok</html>");
    const err = await fetchFleet(http).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ContractError);
    expect((err as Error).message).toBe("GET /api/v1/clusters → 200 body is not JSON (<html>ok</html>)");
  });

  it("truncates a long non-JSON 200 body to one line in the message", async () => {
    // `preview` exists so the message can quote a body without pasting a whole
    // HTML page into the error panel. The test above covers the short body; this
    // covers the long one, because a suite with only the short case passes with a
    // `preview` that never truncated anything.
    const body = `<html><head><title>502 Bad Gateway</title></head><body>${"x".repeat(200)}\nmore`;
    stub(body);
    const err = await fetchFleet(http).catch((e: unknown) => e);
    expect((err as Error).message).toBe(
      `GET /api/v1/clusters → 200 body is not JSON (${body.slice(0, 80)}…)`,
    );
  });
});

describe("fetchQueries", () => {
  // Three keys now, not two: `QueryResponse` requires `pgStatStatements` since
  // `ae9cc86`, so a body the parser accepts has to carry it even when it is empty.
  const empty = {
    data: [],
    meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT },
    pgStatStatements: [],
  };

  it("GETs the contract path with the params it was given", async () => {
    stub(empty);
    await fetchQueries(http, { namespace: "open-webui", cluster: "open-webui-pg", limit: 50 });
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe(
      "/api/v1/insights/queries?namespace=open-webui&cluster=open-webui-pg&limit=50",
    );
  });

  it("leaves an unset param out of the query string instead of sending it empty", async () => {
    // `?db=` asks the server about the empty-string database; a URL with no `db`
    // asks about no database at all. Every R8.4 param is optional, so an unset
    // one has to be absent — the case `fetchFleet` never had to get right because
    // it takes no params, and the reason `search()` filters undefined rather
    // than handing it to URLSearchParams.
    stub(empty);
    await fetchQueries(http, { namespace: "open-webui" });
    const url = String(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]);
    expect(url).toBe("/api/v1/insights/queries?namespace=open-webui");
    expect(url).not.toContain("db=");
    expect(url).not.toContain("cursor=");
  });

  it("sends no query string at all when every param is unset", async () => {
    stub(empty);
    await fetchQueries(http);
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe("/api/v1/insights/queries");
  });

  it("passes a limit above the maximum through instead of clamping it (R8.10)", async () => {
    // R8.10 fixes the max at 500 and rules that above it the answer is
    // InvalidRequest, not a silent clamp — "a client that asks for 5000 learns
    // about it instead of getting 500". A client that clamped would never see
    // that error and would silently disagree with the server about the page it
    // asked for, which is the same lie as defaulting a missing key to `[]`.
    stub(empty);
    await fetchQueries(http, { limit: 5000 });
    expect(String(vi.mocked(globalThis.fetch).mock.calls[0]?.[0])).toContain("limit=5000");
  });

  it("returns the parsed response for a valid 200", async () => {
    // The http arm parses the whole named body now, so the payload it returns is
    // the fixture's three keys with `data` renamed to the presentation name
    // `queries` — the mapping `QueryResponse` documents, read off the fixture
    // rather than retyped here. The fixture arm returns the same three keys now
    // that fixtures.ts builds `FIXTURE_QUERIES` through `toQueriesResponse` with
    // the json's own `pgStatStatements`, so the two arms agree on all three and the
    // transition that commit left open is closed.
    stub(apiQueriesJson);
    const out = await fetchQueries(http);
    expect(out).toEqual({
      meta: apiQueriesJson.meta,
      queries: apiQueriesJson.data,
      pgStatStatements: apiQueriesJson.pgStatStatements,
    });
  });

  it("throws ContractError on a 200 whose body is not an envelope", async () => {
    stub({ generatedAt: FIXTURE_GENERATED_AT, queries: [] });
    await expect(fetchQueries(http)).rejects.toThrow(ContractError);
  });

  it("serves the queries fixture on the fixture arm", async () => {
    await expect(fetchQueries(fixture)).resolves.toEqual(FIXTURE_QUERIES);
  });
});

describe("parseExtensionPresenceView", () => {
  /* R3.1's per-database presence row, and the third key `QueryResponse` now
   * requires. The fixture carries four rows — three with `installed`, one without
   * — so the omitempty case is tested against the contract's own bytes instead of
   * a retyped copy of them. */
  const rows = apiQueriesJson.pgStatStatements;

  it("parses every row the fixture has and keeps their keys identical", () => {
    expect(rows).toHaveLength(4);
    expect(rows.map(parseExtensionPresenceView)).toEqual(rows);
  });

  it("keeps `installed: false` — not-installed is a value, not an absence", () => {
    // The cookbook row. A falsy check would read it as the freeidp row's absence,
    // which is the `?? []` failure class one level down from the envelope.
    const row = rows.find((r) => r.cluster === "cookbook-pg");
    expect(row).toBeDefined();
    expect(parseExtensionPresenceView(row).installed).toBe(false);
  });

  it("leaves `installed` absent when the row has none", () => {
    // `omitempty *bool`: the collector knows the database but never measured it.
    // `parseTerminateResponse`'s `terminated: false` case, one type down — a
    // missing optional field must not become `undefined` rendered as a blank.
    const row = rows.find((r) => r.cluster === "freeidp-pg");
    expect(row).toBeDefined();
    const parsed = parseExtensionPresenceView(row);
    expect("installed" in parsed).toBe(false);
    expect(parsed).toEqual({ namespace: "freeidp", cluster: "freeidp-pg", database: "freeidp" });
  });

  it("rejects a body that is not an object", () => {
    expect(() => parseExtensionPresenceView([])).toThrow(/ExtensionPresenceView object from the API, got array/);
    expect(() => parseExtensionPresenceView(null)).toThrow(/got null/);
    expect(() => parseExtensionPresenceView("openwebui")).toThrow(/got string/);
  });

  it("names the field whose type broke, for each of the three required", () => {
    const row = rows[0];
    expect(row).toBeDefined();
    expect(() =>
      parseExtensionPresenceView({ cluster: row?.cluster, database: row?.database }),
    ).toThrow(/ExtensionPresenceView\.namespace is undefined, expected string/);
    expect(() =>
      parseExtensionPresenceView({ namespace: row?.namespace, database: row?.database }),
    ).toThrow(/ExtensionPresenceView\.cluster is undefined, expected string/);
    expect(() =>
      parseExtensionPresenceView({ namespace: row?.namespace, cluster: row?.cluster }),
    ).toThrow(/ExtensionPresenceView\.database is undefined, expected string/);
  });

  it("rejects a string installed, the shape a hand-written body drifts to", () => {
    // `"installed": "true"` is valid JSON and would render as truthy either way,
    // so only the parser can tell a boolean from a string holding one.
    expect(() =>
      parseExtensionPresenceView({
        namespace: "open-webui",
        cluster: "open-webui-pg",
        database: "openwebui",
        installed: "true",
      }),
    ).toThrow(/ExtensionPresenceView\.installed is string, expected boolean or absent/);
  });

  it("drops a key the contract does not have", () => {
    // Built from the checked fields, not cast, so an extra key cannot reach a page
    // as an untyped extra the type never named.
    expect(
      Object.keys(
        parseExtensionPresenceView({
          namespace: "open-webui",
          cluster: "open-webui-pg",
          database: "openwebui",
          installed: true,
          extra: 1,
        }),
      ),
    ).toEqual(["namespace", "cluster", "database", "installed"]);
  });
});

describe("parseQueriesResponse", () => {
  /* The named body behind GET /api/v1/insights/queries — `dto.QueriesResponse`,
   * published as `required: [data, meta, pgStatStatements]` (openapi.yaml:3618).
   * The fixture is the contract's own bytes, so the happy path below is the
   * object the Go test marshals, not a second copy of it written here. */

  it("parses the contract fixture and renames `data` to `queries`", () => {
    expect(parseQueriesResponse(apiQueriesJson)).toEqual({
      meta: apiQueriesJson.meta,
      queries: apiQueriesJson.data,
      pgStatStatements: apiQueriesJson.pgStatStatements,
    });
  });

  it("rejects a body that is not an object", () => {
    expect(() => parseQueriesResponse([])).toThrow(/QueriesResponse object from the API, got array/);
    expect(() => parseQueriesResponse(null)).toThrow(/got null/);
    expect(() => parseQueriesResponse("[]")).toThrow(/got string/);
  });

  it("rejects the two-key body this route used to have", () => {
    // The R16.8 regression pointing the other way: before `ae9cc86` the body was
    // `Envelope[QueryView]` — `data` plus `meta` — and a server still answering
    // that shape has to fail here rather than render a page whose presence column
    // is silently empty. The `?? []` bug class, in the direction the fixture's own
    // history provides a fixture for.
    expect(() =>
      parseQueriesResponse({ data: apiQueriesJson.data, meta: apiQueriesJson.meta }),
    ).toThrow(/QueriesResponse\.pgStatStatements is undefined, expected array/);
  });

  it("names each key the body is missing, and lists the ones it had", () => {
    // `parseEnvelope` lists the keys it did find, and so does this: a 200 from a
    // renamed route is diagnosable without opening a network tab.
    expect(() => parseQueriesResponse({ queries: [], meta: {} })).toThrow(
      /QueriesResponse\.data is undefined, expected array \(keys present: queries, meta\)/,
    );
    expect(() => parseQueriesResponse({ data: [], pgStatStatements: [] })).toThrow(
      /Envelope\.meta is undefined, expected object/,
    );
    expect(() => parseQueriesResponse({ data: {}, meta: apiQueriesJson.meta })).toThrow(
      /QueriesResponse\.data is object, expected array \(keys present: data, meta\)/,
    );
  });

  it("drops a key the contract does not have", () => {
    expect(Object.keys(parseQueriesResponse({ ...apiQueriesJson, extra: 1 }))).toEqual([
      "meta",
      "queries",
      "pgStatStatements",
    ]);
  });
});

describe("fetchQueryDetail", () => {
  const params = {
    fingerprint: FIXTURE_QUERY_DETAIL.fingerprint,
    namespace: FIXTURE_QUERY_DETAIL.namespace,
    cluster: FIXTURE_QUERY_DETAIL.cluster,
  };

  it("puts the fingerprint in the path and the scope in the query string", async () => {
    stub(FIXTURE_QUERY_DETAIL);
    await fetchQueryDetail(http, params);
    // All three fields are required here and only two of them are query params:
    // R3.4 makes a fingerprint canonical *within* a cluster, so namespace+cluster
    // are half of the key and the route makes them required, while the list route
    // — where they filter rather than identify — leaves them optional.
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe(
      `/api/v1/insights/queries/${FIXTURE_QUERY_DETAIL.fingerprint}` +
        `?namespace=${FIXTURE_QUERY_DETAIL.namespace}&cluster=${FIXTURE_QUERY_DETAIL.cluster}`,
    );
  });

  it("percent-encodes a fingerprint that needs it", async () => {
    // `{fingerprint}` is a path segment, so a value with a space or a `%` has to
    // be encoded — the same encoding routes.ts applies when it builds the URL
    // the page is at, so both sides address the same row.
    stub(FIXTURE_QUERY_DETAIL);
    await fetchQueryDetail(http, { fingerprint: "0x84f2 a", namespace: "n", cluster: "c" });
    expect(String(vi.mocked(globalThis.fetch).mock.calls[0]?.[0])).toBe(
      "/api/v1/insights/queries/0x84f2%20a?namespace=n&cluster=c",
    );
  });

  it("returns the bare object the route serves, not an envelope", async () => {
    // The fourth payload's 200 is `QueryDetailView` itself — openapi's 200
    // schema is the object, not `Envelope[…]` — so this is the one fetcher with
    // no parseEnvelope call, and the reason `parseQueryDetailView` exists is
    // that the alternative here was `json as QueryDetailView`: the cast this
    // module was extracted to remove.
    stub(FIXTURE_QUERY_DETAIL);
    await expect(fetchQueryDetail(http, params)).resolves.toEqual(FIXTURE_QUERY_DETAIL);
  });

  it("rejects an envelope body, which is the shape the other three routes serve", async () => {
    // The assertion that pins the shape rather than the parse: hand this fetcher a
    // valid envelope — what `/clusters` and `/insights/queries` return — and it
    // has to fail. A fetcher that reached for `parseEnvelope` by mistake passes
    // the test above and fails this one.
    stub({ data: [], meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT } });
    await expect(fetchQueryDetail(http, params)).rejects.toThrow(ContractError);
  });

  it("raises ApiError carrying the R8.5 code on a 404", async () => {
    // Until Phase 3's store is assigned to Config.QueryDetail this route answers
    // 404 NotFound for every fingerprint, so it is the response the page actually
    // gets today — and the code is what separates "no such query" from the
    // NotReady a page recovers from by waiting.
    stub({ error: { code: "NotFound", message: "no such query", details: [] } }, false, 404, "Not Found");
    const err = await fetchQueryDetail(http, params).catch((e: unknown) => e);
    expect((err as Error).message).toBe("GET → 404 NotFound: no such query");
    expect((err as { code?: string }).code).toBe("NotFound");
  });

  it("serves the detail fixture on the fixture arm", async () => {
    await expect(fetchQueryDetail(fixture, params)).resolves.toEqual(FIXTURE_QUERY_DETAIL);
  });
});

describe("fetchQuerySeries", () => {
  const all = FIXTURE_QUERY_SERIES.data.map((s) => s.fingerprint);
  const empty = { data: [], meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT } };

  it("joins the batch into one fingerprints param", async () => {
    stub(FIXTURE_QUERY_SERIES);
    await fetchQuerySeries(http, { fingerprints: all, range: "1h" });
    // R8.11's wire form is one comma-separated `fingerprints=`, not repeated
    // keys — the form `series.go`'s parser documents. URLSearchParams percent-
    // encodes the commas to %2C, which the server decodes back; asserting the
    // encoded form is what pins the joining rather than re-deriving it.
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe(
      `/api/v1/insights/queries/series?fingerprints=${all.map((f) => encodeURIComponent(f)).join("%2C")}&range=1h`,
    );
  });

  it("omits range when the caller leaves it unset, so the server's 1h default applies", async () => {
    // An empty `range=` is not the same as no `range=`: the server's default is
    // `1h` (series.go's DefaultRange) and its parser rejects a value it cannot
    // name, which an empty string is.
    stub(FIXTURE_QUERY_SERIES);
    await fetchQuerySeries(http, { fingerprints: all });
    const url = String(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]);
    expect(url.startsWith("/api/v1/insights/queries/series?fingerprints=")).toBe(true);
    expect(url).not.toContain("range=");
  });

  it("sends a batch above the cap without truncating it", async () => {
    // `series.go` caps the batch at MaxBatchFingerprints (50) and answers
    // InvalidRequest above it rather than serving a shorter list. Slicing here
    // would turn that error into a silent partial answer — the caller could not
    // tell "one of these has no data" from "you were cut off", which is R8.10's
    // argument against the clamp applied to a second parameter.
    const many = Array.from({ length: 51 }, (_, i) => `fp-${i}`);
    stub(empty);
    await fetchQuerySeries(http, { fingerprints: many });
    const url = String(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]);
    expect(url.split("fingerprints=")[1]!.split("%2C")).toHaveLength(51);
  });

  it("returns the parsed envelope for a valid 200", async () => {
    stub(FIXTURE_QUERY_SERIES);
    await expect(fetchQuerySeries(http, { fingerprints: all })).resolves.toEqual(FIXTURE_QUERY_SERIES);
  });

  it("throws ContractError on a 200 whose body is not an envelope", async () => {
    stub({ series: [] });
    await expect(fetchQuerySeries(http, { fingerprints: all })).rejects.toThrow(ContractError);
  });

  it("serves the series fixture on the fixture arm", async () => {
    await expect(fetchQuerySeries(fixture, { fingerprints: all })).resolves.toEqual(FIXTURE_QUERY_SERIES);
  });
});


describe("parseTagView", () => {
  const rows = FIXTURE_TAGS.data;
  const row = rows[0]!;

  it("parses every row the contract fixture ships, and returns them unchanged", () => {
    // All three, not one: they differ in the way that matters. Row one carries
    // every dimension, row two has the (a) trio only (a statement with no `pgsi:`
    // comment), row three has two of the (b) five. A parser that required the
    // comment dimensions would pass on row one and fail on the other two, which is
    // the case the omitempty rule exists for.
    expect(rows).toHaveLength(3);
    for (const r of rows) expect(parseTagView(r)).toEqual(r);
  });

  it("throws on a missing load column and names the row by its tagHash", () => {
    // The row-identity rule the other parsers follow: a bad row in a 3-row payload
    // says which one, and the hash is this row's identity.
    const { avgExecTimeMs: _dropped, ...rest } = row;
    expect(() => parseTagView(rest)).toThrow(ContractError);
    expect(() => parseTagView(rest)).toThrow(
      /tag 76201a9fd0e4: missing required field "avgExecTimeMs"/,
    );
  });

  it("requires lockWaitMs, the column this route has and QueryView does not", () => {
    // R3.7 grants the lock column at rollup level and withholds it per query
    // (queries.go:565), so a tags parser that copied parseQueryView's list would
    // be missing exactly this field — and this is the test that says so.
    const { lockWaitMs: _dropped, ...rest } = row;
    expect(() => parseTagView(rest)).toThrow(
      /tag 76201a9fd0e4: missing required field "lockWaitMs"/,
    );
  });

  it("rejects a load column typed as a string, the shape a quoted number makes", () => {
    expect(() => parseTagView({ ...row, timesCalled: "4311" })).toThrow(
      /tag 76201a9fd0e4: field "timesCalled" is string, expected number/,
    );
  });

  it("requires tagHash, and rejects it typed as a number", () => {
    // No omitempty on it (queries.go:544), so absence is a break — and it is
    // checked before the require helper runs, because every other message on the
    // row is labelled with it.
    const { tagHash: _dropped, ...rest } = row;
    expect(() => parseTagView(rest)).toThrow(/tag row: field "tagHash" is undefined, expected string/);
    expect(() => parseTagView({ ...row, tagHash: 76201 })).toThrow(
      /tag row: field "tagHash" is number, expected string/,
    );
  });

  it("accepts the omitempty dimensions absent and rejects one typed as a number", () => {
    // The eight dimension strings all carry omitempty, so only their types are
    // policed — the `queryid` rule from parseSessionView:495, applied to eight
    // fields. Row two is the all-absent case (the loop above); this pins the type
    // when present, on one (a) field and one (b) field.
    expect(() => parseTagView({ ...row, dbDriver: 9 })).toThrow(
      /tag 76201a9fd0e4: field "dbDriver" is number, expected string/,
    );
    expect(() => parseTagView({ ...row, user: ["openwebui"] })).toThrow(
      /tag 76201a9fd0e4: field "user" is array, expected string/,
    );
  });
});

describe("fetchTags", () => {
  const empty = { data: [], meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT } };

  it("GETs the contract path with the params it was given", async () => {
    stub(empty);
    await fetchTags(http, { namespace: "open-webui", limit: 50 });
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe(
      "/api/v1/insights/tags?namespace=open-webui&limit=50",
    );
  });

  it("sends no query string at all when every param is unset", async () => {
    // Every param on this route is optional, so an unset one is absent from the URL
    // rather than empty — the rule `search()` exists for, asserted per fetcher
    // because each route's param list is its own contract.
    stub(empty);
    await fetchTags(http);
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe("/api/v1/insights/tags");
  });

  it("passes a limit above the maximum through instead of clamping it (R8.10)", async () => {
    stub(empty);
    await fetchTags(http, { limit: 5000 });
    expect(String(vi.mocked(globalThis.fetch).mock.calls[0]?.[0])).toContain("limit=5000");
  });

  it("returns the parsed envelope for a valid 200", async () => {
    stub(FIXTURE_TAGS);
    // The fixture object itself, so the http arm and the fixture arm are shown to
    // agree on the type by construction rather than by assertion.
    await expect(fetchTags(http)).resolves.toEqual(FIXTURE_TAGS);
  });

  it("throws ContractError on a 200 whose body is not an envelope", async () => {
    stub({ generatedAt: FIXTURE_GENERATED_AT, tags: [] });
    await expect(fetchTags(http)).rejects.toThrow(ContractError);
  });

  it("throws on a row the parser rejects, which is what the missing parser was", async () => {
    // The class this module exists for, on the route that had no parser: a row
    // typed as TagView by the fixture's own annotation, and by a cast, without
    // being checked. Now it has to be.
    stub({
      data: [{ tagHash: "0".repeat(64), loadByTotalTime: 1 }],
      meta: { total: 1, truncated: false, generatedAt: FIXTURE_GENERATED_AT },
    });
    await expect(fetchTags(http)).rejects.toThrow(/tag 0{12}: missing required field "pctLoadByQueries"/);
  });

  it("serves the tags fixture on the fixture arm", async () => {
    await expect(fetchTags(fixture)).resolves.toEqual(FIXTURE_TAGS);
  });
});

describe("parsePoolerView", () => {
  const rows = FIXTURE_POOLERS.data;
  const row = rows[0]!;

  it("parses the row the contract fixture ships and returns it unchanged", () => {
    // One row, and it is the pooler `clusters.json` nests inside
    // ai-api-gateway/rev-proxy-pg — the whole fleet's pgbouncer population, since
    // R1.4 attaches one pooler per cluster that has one. `poolers.json` is derived
    // from `clusters.json` (R16.8), so this assertion is the TS-side half of the
    // pair the Go `TestPoolersServesTheFrozenFixture` byte-compares.
    expect(rows).toHaveLength(1);
    for (const r of rows) expect(parsePoolerView(r)).toEqual(r);
  });

  it("names the row by namespace/name in a missing-field error", () => {
    // The row-identity rule every other parser follows: a bad row in a one-row
    // payload still says which one, and the identity pair is the row's own.
    const { readyInstances: _dropped, ...rest } = row;
    expect(() => parsePoolerView(rest)).toThrow(ContractError);
    expect(() => parsePoolerView(rest)).toThrow(
      /pooler ai-api-gateway\/rev-proxy-pg-pooler: missing required field "readyInstances"/,
    );
  });

  it("rejects a required count typed as a string, the shape a quoted number makes", () => {
    expect(() => parsePoolerView({ ...row, instances: "2" })).toThrow(
      /pooler ai-api-gateway\/rev-proxy-pg-pooler: field "instances" is string, expected number/,
    );
  });

  it("accepts the seven omitempty fields absent and rejects one typed as a number", () => {
    // The fixture row carries all seven, so the all-absent case has to be built:
    // a pooler mid-rollout has a name, two counts and nothing else (clusters.go
    // marks each of the seven omitempty, so absence is the documented state, not a
    // gap). Then one present-but-mistyped field is policed, the way the tags
    // parser polices one (a) and one (b) dimension.
    const bare = { name: "cookbook-pg-pooler", namespace: "cookbook", instances: 1, readyInstances: 0 };
    expect(parsePoolerView(bare)).toEqual(bare);
    expect(() => parsePoolerView({ ...row, poolMode: 3 })).toThrow(
      /pooler ai-api-gateway\/rev-proxy-pg-pooler: field "poolMode" is number, expected string/,
    );
  });

  it("rejects a parameters value typed as a number, which is not the contract's map of strings", () => {
    // R6.2's pool sizing reads these three keys, and pgbouncer's own config is a
    // map of strings (clusters.go:388), so `"default_pool_size": 20` — the number
    // — is a server bug a page would otherwise render as a plausible `20`.
    expect(() =>
      parsePoolerView({ ...row, parameters: { ...row.parameters, default_pool_size: 20 } }),
    ).toThrow(
      /pooler ai-api-gateway\/rev-proxy-pg-pooler: parameters\["default_pool_size"\] is number, expected string/,
    );
  });

  it("rejects pods typed as an object, and accepts the key absent", () => {
    // `pods` is omitempty (clusters.go:390), so absence is legal and the type is
    // the only check; the entries themselves are not validated, for the reason
    // `parseQuerySeries:574` gives for the arrays that are not a row's payload.
    expect(() => parsePoolerView({ ...row, pods: {} })).toThrow(
      /pooler ai-api-gateway\/rev-proxy-pg-pooler: field "pods" is object, expected array/,
    );
    const { pods: _dropped, ...rest } = row;
    expect(parsePoolerView(rest)).toEqual(rest);
  });
});

describe("fetchPoolers", () => {
  const empty = { data: [], meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT } };

  it("GETs the contract path with the params it was given", async () => {
    stub(empty);
    await fetchPoolers(http, { namespace: "ai-api-gateway", limit: 50 });
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe(
      "/api/v1/poolers?namespace=ai-api-gateway&limit=50",
    );
  });

  it("sends no query string at all when every param is unset", async () => {
    // Every param on this route is optional, so an unset one is absent from the URL
    // rather than empty — asserted per fetcher because each route's param list is
    // its own contract.
    stub(empty);
    await fetchPoolers(http);
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe("/api/v1/poolers");
  });

  it("passes a limit above the maximum through instead of clamping it (R8.10)", async () => {
    stub(empty);
    await fetchPoolers(http, { limit: 5000 });
    expect(String(vi.mocked(globalThis.fetch).mock.calls[0]?.[0])).toContain("limit=5000");
  });

  it("returns the parsed envelope for a valid 200", async () => {
    stub(FIXTURE_POOLERS);
    // The fixture object itself, so the http arm and the fixture arm are shown to
    // agree on the type by construction rather than by assertion.
    await expect(fetchPoolers(http)).resolves.toEqual(FIXTURE_POOLERS);
  });

  it("throws ContractError on a 200 whose body is not an envelope", async () => {
    // The `poolers` key where the wire says `data`: the presentation-shape body a
    // hand-written client would send, and the class `parseEnvelope` exists for.
    stub({ generatedAt: FIXTURE_GENERATED_AT, poolers: [] });
    await expect(fetchPoolers(http)).rejects.toThrow(ContractError);
  });

  it("throws on a row the parser rejects", async () => {
    stub({
      data: [{ name: "rev-proxy-pg-pooler", namespace: "ai-api-gateway" }],
      meta: { total: 1, truncated: false, generatedAt: FIXTURE_GENERATED_AT },
    });
    await expect(fetchPoolers(http)).rejects.toThrow(
      /pooler ai-api-gateway\/rev-proxy-pg-pooler: missing required field "instances"/,
    );
  });

  it("serves the poolers fixture on the fixture arm", async () => {
    await expect(fetchPoolers(fixture)).resolves.toEqual(FIXTURE_POOLERS);
  });
});

describe("parseSessionView", () => {
  const rows = FIXTURE_ACTIVE_QUERIES.data;
  const row = rows[0]!;

  it("parses every row the contract fixture ships, and returns them unchanged", () => {
    // All three rows, not one: they differ in the way that matters. The third
    // (pid 41304) has no `queryid` — one of the struct's two omitempty fields —
    // and its `transactionDurationSeconds` is an int where the other two are
    // floats.
    expect(rows).toHaveLength(3);
    for (const r of rows) expect(parseSessionView(r)).toEqual(r);
  });

  it("throws on a missing required field and names both the pid and the field", () => {
    const { waitEvent: _dropped, ...rest } = row;
    expect(() => parseSessionView(rest)).toThrow(ContractError);
    expect(() => parseSessionView(rest)).toThrow(/pid 41288: missing required field "waitEvent"/);
  });

  it("rejects blockingPids:null, which Go never emits without omitempty", () => {
    // The house rule is `[]` on the wire for a slice with no omitempty. A
    // `null` means someone added omitempty or hand-wrote the body, and the
    // page's `blockingPids.length` would have to guess — the `?? []` class, on
    // a nested field.
    expect(() => parseSessionView({ ...row, blockingPids: null })).toThrow(
      /pid 41288: field "blockingPids" is null, expected array/,
    );
  });

  it("rejects a non-numeric member of blockingPids", () => {
    expect(() => parseSessionView({ ...row, blockingPids: [41102, "41103"] })).toThrow(
      /pid 41288: blockingPids\[1\] is string, expected number/,
    );
  });

  it("accepts queryid absent and rejects it typed as a number", () => {
    // Absence is the fixture's own third row (covered by the loop above); this
    // pins the type when present. The field is `queryid`, lowercase-d, on both
    // sides — a `queryId` in the body is a missing `queryid` plus an unexamined
    // extra key, which is why the fixture's spelling is the one asserted.
    expect(() => parseSessionView({ ...row, queryid: 1458305871 })).toThrow(
      /pid 41288: field "queryid" is number, expected string/,
    );
  });

  it("accepts fingerprint absent and rejects it typed as a number", () => {
    // R4.7's second half. All three fixture rows omit it — the Go side emits it
    // only when the store resolved one — so absence is the shape the loop above
    // already covers and this pins the type when present. The number form is
    // `queryid`'s; a fingerprint is a 64-char hex digest, so a number here is
    // the two fields collapsed back into one, which is the defect 7531f5e's
    // separate Go field exists to prevent.
    expect(() => parseSessionView({ ...row, fingerprint: 7104938274 })).toThrow(
      /pid 41288: field "fingerprint" is number, expected string/,
    );
  });

  it("rejects clientPort as a number, the type a hand-written copy would have used", () => {
    // The collector keeps pg_stat_activity's text form (sessions.go), so a
    // `number` here is a type that describes an endpoint that does not answer —
    // the exact defect the header of types.ts records for `health`/`metrics`.
    expect(() => parseSessionView({ ...row, clientPort: 5432 })).toThrow(
      /pid 41288: field "clientPort" is number, expected string/,
    );
  });
});

describe("parseActiveQueriesResponse", () => {
  it("parses the contract fixture into the named body type", () => {
    expect(parseActiveQueriesResponse(FIXTURE_ACTIVE_QUERIES)).toEqual(FIXTURE_ACTIVE_QUERIES);
  });

  it("throws when scorecard is missing instead of handing the page an empty header", () => {
    // The key `parseEnvelope` cannot protect, because the generic has no
    // `scorecard` field to protect: this route's body is a named struct and a
    // missing scorecard used to be one cast away from `undefined`.
    const { scorecard: _dropped, ...rest } = FIXTURE_ACTIVE_QUERIES;
    expect(() => parseActiveQueriesResponse(rest)).toThrow(/scorecard is undefined, expected object/);
  });

  it("throws on a body with no data rather than defaulting it to []", () => {
    const { data: _dropped, ...rest } = FIXTURE_ACTIVE_QUERIES;
    expect(() => parseActiveQueriesResponse(rest)).toThrow(
      // The key list is the body's own order (the fixture declares scorecard
      // before blockingChains), not a sorted one — same as the `keys present:
      // meta, clusters` assertion in the parseEnvelope block.
      /ActiveQueriesResponse\.data is undefined, expected array \(keys present: scorecard, blockingChains, meta\)/,
    );
  });

  it("rejects blockingChains:null, and a meta whose total is a string", () => {
    expect(() =>
      parseActiveQueriesResponse({ ...FIXTURE_ACTIVE_QUERIES, blockingChains: null }),
    ).toThrow(/blockingChains is null, expected array/);
    expect(() =>
      parseActiveQueriesResponse({
        ...FIXTURE_ACTIVE_QUERIES,
        meta: { total: "3", truncated: false, generatedAt: FIXTURE_GENERATED_AT },
      }),
    ).toThrow(/meta.total is string, expected number/);
  });

  it("rejects a chain whose blocker is not a row", () => {
    const chain = FIXTURE_ACTIVE_QUERIES.blockingChains[0]!;
    expect(() =>
      parseActiveQueriesResponse({ ...FIXTURE_ACTIVE_QUERIES, blockingChains: [{ ...chain, blockers: [null] }] }),
    ).toThrow(/blocking chain: blockers\[0\] is null, expected object/);
  });

  it("accepts the all-empty body: no rows, empty byState, both longest pointers absent", () => {
    // A cluster with no sessions answers an empty list — the route has no 404
    // for that reason, per its own OpenAPI note — and a scorecard whose two
    // omitempty pointers have nothing to point at.
    expect(() =>
      parseActiveQueriesResponse({
        data: [],
        scorecard: { byState: {}, total: 0 },
        blockingChains: [],
        meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT },
      }),
    ).not.toThrow();
  });
});

describe("parseTerminateResponse", () => {
  /* The second of the three named, non-envelope bodies (types.ts names all
   * three). The fixture is the contract's own bytes —
   * `testdata/api/sessions-terminate.json`, imported by fixtures.ts — so the
   * happy path here is the same object the Go test marshals, not a second copy
   * of it written in this file. */
  const fixtureBody = FIXTURE_TERMINATE_SESSION;

  it("accepts the contract fixture and returns its four fields", () => {
    expect(parseTerminateResponse(fixtureBody)).toEqual(fixtureBody);
  });

  it("rejects a body that is not an object", () => {
    expect(() => parseTerminateResponse([])).toThrow(/TerminateResponse object from the API, got array/);
    expect(() => parseTerminateResponse(null)).toThrow(/got null/);
    expect(() => parseTerminateResponse("48213")).toThrow(/got string/);
  });

  it("names the field whose type broke, for each of the four", () => {
    // The R16.8 case, at runtime: a json tag renamed in `dto/sessions.go`
    // without regenerating the fixture is a *missing* field here, and all four
    // have a check (the dto puts no `omitempty` on any of them), so none of
    // them can arrive as `undefined` and render as a blank.
    expect(() =>
      parseTerminateResponse({ terminated: fixtureBody.terminated, actor: fixtureBody.actor, target: fixtureBody.target }),
    ).toThrow(/TerminateResponse\.pid is undefined, expected number/);
    expect(() =>
      parseTerminateResponse({ pid: fixtureBody.pid, actor: fixtureBody.actor, target: fixtureBody.target }),
    ).toThrow(/TerminateResponse\.terminated is undefined, expected boolean/);
    expect(() =>
      parseTerminateResponse({ pid: fixtureBody.pid, terminated: fixtureBody.terminated, target: fixtureBody.target }),
    ).toThrow(/TerminateResponse\.actor is undefined, expected string/);
    expect(() =>
      parseTerminateResponse({ pid: fixtureBody.pid, terminated: fixtureBody.terminated, actor: fixtureBody.actor }),
    ).toThrow(/TerminateResponse\.target is undefined, expected string/);
  });

  it("rejects a string pid, the shape a hand-written body drifts to", () => {
    // `pid: "48213"` parses as JSON and would render as a number in the UI, so
    // the only place that can tell the two apart is here.
    expect(() => parseTerminateResponse({ ...fixtureBody, pid: "48213" })).toThrow(
      /TerminateResponse\.pid is string, expected number/,
    );
  });

  it("keeps `terminated: false` — a 200 that terminated nothing is a value", () => {
    // The doc's own case: the signal reached no backend. A falsy check would
    // read it as an absence, which is the `?? []` failure class one type down.
    expect(parseTerminateResponse({ ...fixtureBody, terminated: false }).terminated).toBe(false);
  });

  it("drops a key the contract does not have", () => {
    // The body is built from the four checked fields rather than cast, so an
    // extra key cannot reach a page as an untyped extra the type never named.
    expect(Object.keys(parseTerminateResponse({ ...fixtureBody, extra: 1 }))).toEqual([
      "pid",
      "terminated",
      "actor",
      "target",
    ]);
  });
});

describe("fetchActiveQueries", () => {
  const params = { namespace: "postgres-operator", cluster: "ha-cluster" };

  it("GETs the contract path with both required params", async () => {
    stub(FIXTURE_ACTIVE_QUERIES);
    await fetchActiveQueries(http, params);
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe(
      "/api/v1/active-queries?namespace=postgres-operator&cluster=ha-cluster",
    );
  });

  it("returns the parsed response for a valid 200", async () => {
    stub(FIXTURE_ACTIVE_QUERIES);
    await expect(fetchActiveQueries(http, params)).resolves.toEqual(FIXTURE_ACTIVE_QUERIES);
  });

  it("throws ContractError on a 200 whose body is the generic envelope", async () => {
    // `{data, meta}` is exactly what `Envelope<SessionView>` would have been,
    // and it is not this route's body: R4.1's scorecard and R4.4's chains are
    // required siblings of it. A server that shipped the generic here gets a
    // throw, not a table under a header that renders as nothing.
    stub({ data: [], meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT } });
    await expect(fetchActiveQueries(http, params)).rejects.toThrow(/blockingChains is undefined/);
  });

  it("serves the active-queries fixture on the fixture arm", async () => {
    await expect(fetchActiveQueries(fixture, params)).resolves.toEqual(FIXTURE_ACTIVE_QUERIES);
  });
});

describe("terminateSession", () => {
  /* The file's only non-GET fetcher, so the block asserts the verb as well as
   * the URL: a terminate that silently issued a GET would still return the
   * fixture on the fixture arm and pass every other test in this file. */
  const params = { pid: 48213, namespace: "freeidp", cluster: "freeidp-pg", confirm: "true" } as const;

  it("POSTs the contract path with the three required query params", async () => {
    stub(FIXTURE_TERMINATE_SESSION);
    await terminateSession(http, params);
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe(
      "/api/v1/sessions/48213/terminate?namespace=freeidp&cluster=freeidp-pg&confirm=true",
    );
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[1]).toMatchObject({ method: "POST" });
  });

  it("returns the parsed response for a valid 200", async () => {
    stub(FIXTURE_TERMINATE_SESSION);
    await expect(terminateSession(http, params)).resolves.toEqual(FIXTURE_TERMINATE_SESSION);
  });

  it("throws ContractError on a 200 whose body is the generic envelope", async () => {
    // `{data, meta}` is not this route's body either — R4.5's answer is a named
    // struct with four scalars and no meta, which is the case types.ts exists to
    // keep from being papered over by an `Envelope<T>`.
    stub({ data: [], meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT } });
    await expect(terminateSession(http, params)).rejects.toThrow(
      /TerminateResponse\.pid is undefined, expected number/,
    );
  });

  it("reports R4.5's 403 as a POST, with R8.5's code attached", async () => {
    // The gate-off refusal (and the replica one) both answer 403 `Unsupported`.
    // The verb is in the message because a panel that says `GET → 403` under a
    // button the user just pressed reports the wrong request as refused, and the
    // code is in the error because `Unsupported` ("feature gated off by config")
    // is a different fix from `Forbidden` ("your RBAC cannot do this").
    stub({ error: { code: "Unsupported", message: "--allow-actions is off", details: [] } }, false, 403, "Forbidden");
    await expect(terminateSession(http, params)).rejects.toThrow(
      /^POST → 403 Unsupported: --allow-actions is off$/,
    );
    await expect(terminateSession(http, params)).rejects.toMatchObject({ status: 403, code: "Unsupported" });
  });

  it("serves the terminate fixture on the fixture arm", async () => {
    await expect(terminateSession(fixture, params)).resolves.toEqual(FIXTURE_TERMINATE_SESSION);
  });
});

describe("parseDatabaseView", () => {
  const rows = FIXTURE_DATABASES.data;
  const row = rows[0]!;

  it("parses every row the contract fixture ships, and returns them unchanged", () => {
    // All six. The three dimensions.go fixtures are the only place these rows
    // exist on the TS side, and `web/src/api/types.ts:946`'s annotation on the fixture was,
    // until this parser existed, the only check any of them got.
    expect(rows).toHaveLength(6);
    for (const r of rows) expect(parseDatabaseView(r)).toEqual(r);
  });

  it("throws on a missing load column and names the row by its database", () => {
    // The row-identity rule the other parsers follow: a bad row in a 6-row
    // payload says which one.
    const { avgExecTimeMs: _dropped, ...rest } = row;
    expect(() => parseDatabaseView(rest)).toThrow(ContractError);
    expect(() => parseDatabaseView(rest)).toThrow(
      /database openwebui: missing required field "avgExecTimeMs"/,
    );
  });

  it("rejects a load column typed as a string, the shape a quoted number makes", () => {
    expect(() => parseDatabaseView({ ...row, timesCalled: "4311" })).toThrow(
      /database openwebui: field "timesCalled" is string, expected number/,
    );
  });

  it("requires lockWaitMs, the column R3.2 withholds per query and grants here", () => {
    const { lockWaitMs: _dropped, ...rest } = row;
    expect(() => parseDatabaseView(rest)).toThrow(
      /database openwebui: missing required field "lockWaitMs"/,
    );
  });

  it("requires database, and rejects it typed as a number", () => {
    // No omitempty on any of the ten tags (dimensions.go:69-87), so absence is a
    // break — and the key is checked before the require helper runs, because
    // every other message on the row is labelled with it.
    const { database: _dropped, ...rest } = row;
    expect(() => parseDatabaseView(rest)).toThrow(
      /database row: field "database" is undefined, expected string/,
    );
    expect(() => parseDatabaseView({ ...row, database: 1 })).toThrow(
      /database row: field "database" is number, expected string/,
    );
  });
});

describe("fetchDatabases", () => {
  const empty = { data: [], meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT } };

  it("GETs the contract path with the params it was given", async () => {
    stub(empty);
    await fetchDatabases(http, { namespace: "ai-api-gateway", limit: 50 });
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe(
      "/api/v1/insights/databases?namespace=ai-api-gateway&limit=50",
    );
  });

  it("sends no query string at all when every param is unset", async () => {
    // Every param on this route is optional, so an unset one is absent from the URL
    // rather than empty — the rule `search()` exists for, asserted per fetcher
    // because each route's param list is its own contract.
    stub(empty);
    await fetchDatabases(http);
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe("/api/v1/insights/databases");
  });

  it("passes a limit above the maximum through instead of clamping it (R8.10)", async () => {
    stub(empty);
    await fetchDatabases(http, { limit: 5000 });
    expect(String(vi.mocked(globalThis.fetch).mock.calls[0]?.[0])).toContain("limit=5000");
  });

  it("returns the parsed envelope for a valid 200", async () => {
    stub(FIXTURE_DATABASES);
    // The fixture object itself, so the http arm and the fixture arm are shown to
    // agree on the type by construction rather than by assertion.
    await expect(fetchDatabases(http)).resolves.toEqual(FIXTURE_DATABASES);
  });

  it("throws ContractError on a 200 whose body is not an envelope", async () => {
    stub({ generatedAt: FIXTURE_GENERATED_AT, databases: [] });
    await expect(fetchDatabases(http)).rejects.toThrow(ContractError);
  });

  it("throws on a row the parser rejects", async () => {
    // The class this module exists for: a row the fixture's annotation typed as
    // DatabaseView without checking it. Now it has to be.
    stub({
      data: [{ database: "billing", loadByTotalTime: 1 }],
      meta: { total: 1, truncated: false, generatedAt: FIXTURE_GENERATED_AT },
    });
    await expect(fetchDatabases(http)).rejects.toThrow(
      /database billing: missing required field "pctLoadByQueries"/,
    );
  });

  it("serves the databases fixture on the fixture arm", async () => {
    await expect(fetchDatabases(fixture)).resolves.toEqual(FIXTURE_DATABASES);
  });
});

describe("parseUserView", () => {
  const rows = FIXTURE_USERS.data;
  const row = rows[0]!;

  it("parses every row the contract fixture ships, and returns them unchanged", () => {
    expect(rows).toHaveLength(5);
    for (const r of rows) expect(parseUserView(r)).toEqual(r);
  });

  it("throws on a missing load column and names the row by its userName", () => {
    const { totalExecTimeMs: _dropped, ...rest } = row;
    expect(() => parseUserView(rest)).toThrow(ContractError);
    expect(() => parseUserView(rest)).toThrow(
      /user app_rw: missing required field "totalExecTimeMs"/,
    );
  });

  it("rejects a load column typed as a string", () => {
    expect(() => parseUserView({ ...row, lockWaitMs: "3921.6" })).toThrow(
      /user app_rw: field "lockWaitMs" is string, expected number/,
    );
  });

  it("requires userName, the field a caller spells `user` and gets ignored", () => {
    // dimensions.go:119's tag is `userName`; TagView's `user` is the other
    // vocabulary's spelling and this parser does not accept it, which is the point
    // of checking the key's name rather than just its type.
    const { userName: _dropped, ...rest } = row;
    expect(() => parseUserView(rest)).toThrow(
      /user row: field "userName" is undefined, expected string/,
    );
    expect(() => parseUserView({ ...rest, user: "app_rw" })).toThrow(
      /user row: field "userName" is undefined, expected string/,
    );
  });
});

describe("fetchUsers", () => {
  const empty = { data: [], meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT } };

  it("GETs the contract path with the params it was given", async () => {
    stub(empty);
    await fetchUsers(http, { namespace: "ai-api-gateway", cluster: "rev-proxy-pg", limit: 25 });
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe(
      "/api/v1/insights/users?namespace=ai-api-gateway&cluster=rev-proxy-pg&limit=25",
    );
  });

  it("sends no query string at all when every param is unset", async () => {
    stub(empty);
    await fetchUsers(http);
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe("/api/v1/insights/users");
  });

  it("passes a limit above the maximum through instead of clamping it (R8.10)", async () => {
    stub(empty);
    await fetchUsers(http, { limit: 5000 });
    expect(String(vi.mocked(globalThis.fetch).mock.calls[0]?.[0])).toContain("limit=5000");
  });

  it("returns the parsed envelope for a valid 200", async () => {
    stub(FIXTURE_USERS);
    await expect(fetchUsers(http)).resolves.toEqual(FIXTURE_USERS);
  });

  it("throws ContractError on a 200 whose body is not an envelope", async () => {
    stub({ generatedAt: FIXTURE_GENERATED_AT, users: [] });
    await expect(fetchUsers(http)).rejects.toThrow(ContractError);
  });

  it("throws on a row the parser rejects", async () => {
    stub({
      data: [{ userName: "postgres", avgExecTimeMs: 1 }],
      meta: { total: 1, truncated: false, generatedAt: FIXTURE_GENERATED_AT },
    });
    await expect(fetchUsers(http)).rejects.toThrow(
      /user postgres: missing required field "loadByTotalTime"/,
    );
  });

  it("serves the users fixture on the fixture arm", async () => {
    await expect(fetchUsers(fixture)).resolves.toEqual(FIXTURE_USERS);
  });
});

describe("parseClientAddressView", () => {
  const rows = FIXTURE_CLIENT_ADDRESSES.data;
  const row = rows[0]!;

  it("parses every row the contract fixture ships, and returns them unchanged", () => {
    expect(rows).toHaveLength(3);
    for (const r of rows) expect(parseClientAddressView(r)).toEqual(r);
  });

  it("throws on a missing load column and names the row by its clientAddress", () => {
    const { loadByCPUMs: _dropped, ...rest } = row;
    expect(() => parseClientAddressView(rest)).toThrow(ContractError);
    expect(() => parseClientAddressView(rest)).toThrow(
      /client-address 10\.44\.1\.19: missing required field "loadByCPUMs"/,
    );
  });

  it("rejects a load column typed as a string", () => {
    expect(() => parseClientAddressView({ ...row, avgRowsReturned: "12.8" })).toThrow(
      /client-address 10\.44\.1\.19: field "avgRowsReturned" is string, expected number/,
    );
  });

  it("requires clientAddress, and accepts the empty string R6.4's `local` case makes", () => {
    // The key is not omitempty (dimensions.go:171), so absence is a break; but a
    // row whose address is `""` is a legal value, not a malformed one — R6.4's
    // `local`/absent cases are decided by `--pooler-attribution` when the rows are
    // produced, and a parser that required a non-empty string would be a second
    // implementation of that rule with no access to the config.
    const { clientAddress: _dropped, ...rest } = row;
    expect(() => parseClientAddressView(rest)).toThrow(
      /client-address row: field "clientAddress" is undefined, expected string/,
    );
    expect(() => parseClientAddressView({ ...row, clientAddress: 10 })).toThrow(
      /client-address row: field "clientAddress" is number, expected string/,
    );
    expect(parseClientAddressView({ ...row, clientAddress: "" })).toEqual({
      ...row,
      clientAddress: "",
    });
  });
});

describe("fetchClientAddresses", () => {
  const empty = { data: [], meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT } };

  it("GETs the contract path with the params it was given", async () => {
    stub(empty);
    await fetchClientAddresses(http, { namespace: "open-webui", limit: 50 });
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe(
      "/api/v1/insights/client-addresses?namespace=open-webui&limit=50",
    );
  });

  it("sends no query string at all when every param is unset", async () => {
    stub(empty);
    await fetchClientAddresses(http);
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe(
      "/api/v1/insights/client-addresses",
    );
  });

  it("passes a limit above the maximum through instead of clamping it (R8.10)", async () => {
    stub(empty);
    await fetchClientAddresses(http, { limit: 5000 });
    expect(String(vi.mocked(globalThis.fetch).mock.calls[0]?.[0])).toContain("limit=5000");
  });

  it("returns the parsed envelope for a valid 200", async () => {
    stub(FIXTURE_CLIENT_ADDRESSES);
    await expect(fetchClientAddresses(http)).resolves.toEqual(FIXTURE_CLIENT_ADDRESSES);
  });

  it("throws ContractError on a 200 whose body is not an envelope", async () => {
    stub({ generatedAt: FIXTURE_GENERATED_AT, clientAddresses: [] });
    await expect(fetchClientAddresses(http)).rejects.toThrow(ContractError);
  });

  it("throws on a row the parser rejects", async () => {
    stub({
      data: [{ clientAddress: "10.44.9.9", lockWaitMs: 1 }],
      meta: { total: 1, truncated: false, generatedAt: FIXTURE_GENERATED_AT },
    });
    await expect(fetchClientAddresses(http)).rejects.toThrow(
      /client-address 10\.44\.9\.9: missing required field "loadByTotalTime"/,
    );
  });

  it("serves the client-addresses fixture on the fixture arm", async () => {
    await expect(fetchClientAddresses(fixture)).resolves.toEqual(FIXTURE_CLIENT_ADDRESSES);
  });
});

describe("parseEventView", () => {
  const rows = FIXTURE_EVENTS.data;
  const row = rows[0]!;

  it("parses each of the five fixture rows and returns it unchanged", () => {
    // One row per EventClass — the five the collector's enum admits
    // (internal/collector/sink.go:158-178) — newest first, and `meta.total: 5`
    // equal to `data.length`, the pairing every envelope fixture is asserted on
    // rather than trusted. The Go side byte-compares the same bytes in
    // TestEventsRowJSONMatchesFixture (internal/api/events_test.go:236), so
    // this is the TS-side half of the pair R16.8 asks for: the fixture cannot be
    // shaped differently from the API on either side.
    expect(rows).toHaveLength(5);
    expect(FIXTURE_EVENTS.meta.total).toBe(rows.length);
    for (const r of rows) expect(parseEventView(r)).toEqual(r);
  });

  it("accepts the phase-transition row's empty subject and rejects the same row with the key dropped", () => {
    // The case `internal/api/dto/events.go:48-57` exists to keep, and the reason
    // this parser has no `requireIfPresent` anywhere: `subject: ""` means "the
    // cluster itself" and a missing `subject` means "no subject", so the empty
    // string is a legal value and the absent key a contract break. Every other
    // row here has a non-empty subject, so the empty one is the phase-transition
    // row and it is the one this test names — the easy fixture (four rows with
    // subjects) would pass a parser that omitted the field whenever it was empty.
    const clusterLevel = rows.find((r) => r.class === "phase-transition")!;
    expect(clusterLevel.subject).toBe("");
    expect(parseEventView(clusterLevel)).toEqual(clusterLevel);
    const { subject: _dropped, ...rest } = clusterLevel;
    expect(() => parseEventView(rest)).toThrow(
      /event phase-transition@2026-11-20T08:57:20Z: missing required field "subject"/,
    );
  });

  it("names the row by class@at in a missing-field error", () => {
    // EventView carries no id (`internal/api/dto/events.go:78`'s struct is five
    // fields), so the pair that separates two rows of a page is the class and the
    // instant — what `internal/api/events.go:152`'s `eventIdentity` concatenates,
    // and the reason the error string is built from those two rather than from a
    // namespace/cluster pair the row does not have.
    const { detail: _dropped, ...rest } = row;
    expect(() => parseEventView(rest)).toThrow(ContractError);
    expect(() => parseEventView(rest)).toThrow(
      /event backup@2026-11-20T09:11:42Z: missing required field "detail"/,
    );
  });

  it("rejects each identity field typed as a number, which is not the contract's string", () => {
    // The parser type-checks `at` and never parses it as a date. Every time field
    // in envelope.ts is a string, and `internal/api/dto/events.go:97-105` gives the
    // reason a malformed one is a contract break rather than a value to normalise:
    // a collector that cannot read a real time omits the row instead of stamping a
    // guess, so a row whose `at` is not a string did not come from the collector.
    // `new Date(v)` here would have made `1731224520` a `NaN` and rendered an
    // empty cell; the check makes it a ContractError.
    //
    // The message is `event row: field "at" is …`, not `event backup@…: field
    // "at" is …`, and that is the parser's identity-pair-first shape rather than
    // the pooler parser's ternary: a row whose `at` is a number has no
    // class@at pair to be named by, so it is named by the noun. The same test on
    // `class` covers the other half of the pair.
    expect(() => parseEventView({ ...row, at: 1731224520 })).toThrow(
      /event row: field "at" is number, expected string/,
    );
    expect(() => parseEventView({ ...row, class: 2 })).toThrow(
      /event row: field "class" is number, expected string/,
    );
  });

  it("rejects a row that is not an object", () => {
    // The `isRecord` gate every parser in the file leads with, named here because
    // this parser's message is its own sentence rather than the `event ${where}`
    // prefix a row with fields can build.
    expect(() => parseEventView(null)).toThrow(/event row is null, expected object/);
  });
});

describe("fetchEvents", () => {
  const empty = { data: [], meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT } };

  it("GETs the contract path with the params it was given", async () => {
    stub(empty);
    await fetchEvents(http, { namespace: "ai-api-gateway", limit: 50 });
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe(
      "/api/v1/events?namespace=ai-api-gateway&limit=50",
    );
  });

  it("sends no query string at all when every param is unset", async () => {
    // All eight params are optional on this route — `internal/api/events.go:140`
    // says so for the specific reason that a fleet-wide request merging every
    // cluster's events is a real answer — so an unset one is absent from the URL
    // rather than empty.
    stub(empty);
    await fetchEvents(http);
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe("/api/v1/events");
  });

  it("passes a limit above the maximum through instead of clamping it (R8.10)", async () => {
    stub(empty);
    await fetchEvents(http, { limit: 5000 });
    expect(String(vi.mocked(globalThis.fetch).mock.calls[0]?.[0])).toContain("limit=5000");
  });

  it("returns the parsed envelope for a valid 200", async () => {
    stub(FIXTURE_EVENTS);
    // The fixture object itself, so the http arm and the fixture arm are shown to
    // agree on the type by construction rather than by assertion.
    await expect(fetchEvents(http)).resolves.toEqual(FIXTURE_EVENTS);
  });

  it("throws ContractError on a 200 whose body is not an envelope", async () => {
    // `events` where the wire says `data`: the presentation-shape body a
    // hand-written client would send, and the class `parseEnvelope` exists for.
    stub({ generatedAt: FIXTURE_GENERATED_AT, events: [] });
    await expect(fetchEvents(http)).rejects.toThrow(ContractError);
  });

  it("throws on a row the parser rejects", async () => {
    stub({
      data: [
        { class: "k8s-event", at: "2026-11-20T09:04:11Z", reason: "StartReplica", subject: "pgs-db-2" },
      ],
      meta: { total: 1, truncated: false, generatedAt: FIXTURE_GENERATED_AT },
    });
    await expect(fetchEvents(http)).rejects.toThrow(
      /event k8s-event@2026-11-20T09:04:11Z: missing required field "detail"/,
    );
  });

  it("serves the events fixture on the fixture arm", async () => {
    await expect(fetchEvents(fixture)).resolves.toEqual(FIXTURE_EVENTS);
  });
});

describe("parsePlanSampleView", () => {
  const rows = FIXTURE_QUERY_PLANS.data;
  const available = rows[0]!;
  const unavailable = rows[1]!;

  it("parses both fixture rows and returns them unchanged", () => {
    // The contract's two states in one fixture — R3.10's (c) pair, one
    // `available` sample with a plan and one `unavailable (insufficient table
    // privileges)` with a message and no plan — and `meta.total: 2` equal to
    // `data.length`, the pairing every envelope fixture is asserted on rather
    // than trusted. The Go side byte-compares the same bytes in
    // TestQueryPlansFixtureIsCanonical (internal/api/dto/queries_test.go:115)
    // and internal/api/query_plans_test.go:29-32 declines a second copy there for
    // being R16.8's failure inside the suite, so this is the TS-side half of the
    // pair R16.8 asks for: the fixture cannot be shaped differently from the API.
    expect(rows).toHaveLength(2);
    expect(FIXTURE_QUERY_PLANS.meta.total).toBe(rows.length);
    for (const r of rows) expect(parsePlanSampleView(r)).toEqual(r);
  });

  it("rejects the row with `method` or `availability` dropped, naming it by capturedAt", () => {
    // The two remaining fields with no `omitempty` in the Go struct
    // (web/src/api/envelope.ts:1427-1429). Dropping them from the *available*
    // row — the one with all seven keys — is the case that matters: a parser that
    // validated only the fields the second row happens to fill passes the test
    // above and fails here, which is R10.22's "the case the requirement names, not
    // just the easy one".
    const { method: _droppedMethod, ...noMethod } = available;
    expect(() => parsePlanSampleView(noMethod)).toThrow(
      /plan sample 2026-11-20T09:11:58Z: missing required field "method"/,
    );
    const { availability: _droppedAvailability, ...noAvailability } = available;
    expect(() => parsePlanSampleView(noAvailability)).toThrow(
      /plan sample 2026-11-20T09:11:58Z: missing required field "availability"/,
    );
  });

  it("gives a row with no `capturedAt` the address-less message", () => {
    // Every other message in the parser interpolates `where`
    // (web/src/api/envelope.ts:1416), which is the capturedAt value, so the field
    // that supplies the address is checked first and its own failure cannot use
    // it: `plan sample: field "capturedAt" is …`, the noun with no address. A
    // timestamp typed as a number is the same shape — the parser type-checks it
    // and never parses it as a date, so `1731224518` is a contract break rather
    // than a value to normalise.
    const { capturedAt: _dropped, ...noCapturedAt } = available;
    expect(() => parsePlanSampleView(noCapturedAt)).toThrow(
      /plan sample: field "capturedAt" is undefined, expected string/,
    );
    expect(() => parsePlanSampleView({ ...available, capturedAt: 1731224518 })).toThrow(
      /plan sample: field "capturedAt" is number, expected string/,
    );
  });

  it("type-checks the four optional fields without requiring them", () => {
    // `sql`, `plan`, `planHash` and `message` all carry `omitempty`
    // (web/src/api/envelope.ts:1434-1451), so an absent one is legal — the second
    // fixture row proves it by having no plan and no planHash — and a present one
    // must still be the type the contract gives it. `plan` is the one field whose
    // type is not a string, and its check rejects the bare array Postgres's own
    // `EXPLAIN (FORMAT JSON)` returns (`[{ "Plan": { … } }]`): the dto carries
    // `json.RawMessage` and the fixture writes an object, so the array form is a
    // contract break here rather than a second accepted shape.
    expect(() => parsePlanSampleView({ ...available, sql: 44213 })).toThrow(
      /plan sample 2026-11-20T09:11:58Z: field "sql" is number, expected string/,
    );
    expect(() => parsePlanSampleView({ ...available, plan: "Seq Scan on users" })).toThrow(
      /plan sample 2026-11-20T09:11:58Z: field "plan" is string, expected object/,
    );
    expect(() => parsePlanSampleView({ ...available, plan: [{ Plan: {} }] })).toThrow(
      /plan sample 2026-11-20T09:11:58Z: field "plan" is array, expected object/,
    );
    expect(() => parsePlanSampleView({ ...available, planHash: 33 })).toThrow(
      /plan sample 2026-11-20T09:11:58Z: field "planHash" is number, expected string/,
    );
    expect(() => parsePlanSampleView({ ...available, message: 1 })).toThrow(
      /plan sample 2026-11-20T09:11:58Z: field "message" is number, expected string/,
    );
  });

  it("enforces the one cross-field rule the contract states in words", () => {
    // `1c78f88:api/openapi.yaml:5244-5247`: "Present whenever there is a plan; its
    // absence on an available plan is a bug, not a state." The type cannot carry
    // it — `planHash?: string` says nothing about *when* it is required — so the
    // parser enforces it and this test is what makes that true rather than merely
    // documented. The mirror half matters as much: the unavailable row has a
    // message and no plan and must not be rejected for having no hash.
    const { planHash: _dropped, ...noHash } = available;
    expect(() => parsePlanSampleView(noHash)).toThrow(
      /plan sample 2026-11-20T09:11:58Z: has a "plan" but no "planHash"/,
    );
    expect(() => parsePlanSampleView(unavailable)).not.toThrow();
  });

  it("rejects a row that is not an object", () => {
    // The `isRecord` gate every parser in the file leads with
    // (web/src/api/envelope.ts:64-66). `[]` is the half worth naming: `typeof`
    // says object, so without the Array.isArray clause an array row would reach
    // the capturedAt check and fail with a field error about a row that has no
    // fields to be missing.
    expect(() => parsePlanSampleView(null)).toThrow(/plan sample is null, expected object/);
    expect(() => parsePlanSampleView([])).toThrow(/plan sample is array, expected object/);
  });
});

describe("fetchQueryPlans", () => {
  const empty = { data: [], meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT } };
  const params = {
    fingerprint: FIXTURE_QUERY_DETAIL.fingerprint,
    namespace: FIXTURE_QUERY_DETAIL.namespace,
    cluster: FIXTURE_QUERY_DETAIL.cluster,
  };

  it("puts the fingerprint in the path and the scope in the query string", async () => {
    stub(FIXTURE_QUERY_PLANS);
    await fetchQueryPlans(http, params);
    // The route's own `parameters:` list (`1c78f88:api/openapi.yaml:1953-1976`) and not a
    // shape invented here: the fingerprint is the `{fingerprint}` path segment and
    // namespace+cluster are query params, `namespace` required inline
    // (`1c78f88:api/openapi.yaml:1962-1969`) because the shared component is optional.
    // R3.4 makes a fingerprint canonical only *within* a cluster, so the pair is
    // part of the address rather than a filter on it — the same split
    // `web/src/api/client.ts:408` makes for the detail route.
    expect(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]).toBe(
      `/api/v1/insights/queries/${FIXTURE_QUERY_DETAIL.fingerprint}/plans` +
        `?namespace=${FIXTURE_QUERY_DETAIL.namespace}&cluster=${FIXTURE_QUERY_DETAIL.cluster}`,
    );
  });

  it("percent-encodes a fingerprint that needs it", async () => {
    // `{fingerprint}` is a path segment, so a value with a space or a `%` has to
    // be encoded — the same encoding routes.ts applies when it builds the URL the
    // page is at, so both sides address the same row.
    stub(empty);
    await fetchQueryPlans(http, { fingerprint: "0x84f2 a", namespace: "n", cluster: "c" });
    expect(String(vi.mocked(globalThis.fetch).mock.calls[0]?.[0])).toBe(
      "/api/v1/insights/queries/0x84f2%20a/plans?namespace=n&cluster=c",
    );
  });

  it("returns the parsed envelope for a valid 200", async () => {
    stub(FIXTURE_QUERY_PLANS);
    // The fixture object itself, so the http arm and the fixture arm are shown to
    // agree on the type by construction rather than by assertion.
    await expect(fetchQueryPlans(http, params)).resolves.toEqual(FIXTURE_QUERY_PLANS);
  });

  it("throws ContractError on a 200 whose body is not an envelope", async () => {
    // Hand this fetcher the *sibling* route's body — the bare object
    // `/insights/queries/{fingerprint}` answers with, which has neither `data` nor
    // `meta`. A fetcher that skipped `parseEnvelope` and returned
    // `json as Envelope<PlanSampleView>` passes the test above and fails this one:
    // the cast this module was extracted to remove.
    stub(FIXTURE_QUERY_DETAIL);
    await expect(fetchQueryPlans(http, params)).rejects.toThrow(ContractError);
  });

  it("throws on a row the parser rejects", async () => {
    // Pins the *row* parser rather than the envelope parser: a valid envelope, one
    // row, and that row has a plan with no planHash. `parseEnvelope` alone would
    // accept it.
    stub({
      data: [
        {
          capturedAt: "2026-11-20T09:11:58Z",
          method: "explain",
          availability: "available",
          plan: {},
        },
      ],
      meta: { total: 1, truncated: false, generatedAt: FIXTURE_GENERATED_AT },
    });
    await expect(fetchQueryPlans(http, params)).rejects.toThrow(
      /plan sample 2026-11-20T09:11:58Z: has a "plan" but no "planHash"/,
    );
  });

  it("treats an empty data array as the empty answer, never a missing key", async () => {
    // A fingerprint with no captured plans answers with `data: []`; the bug class
    // is `?? []` turning a *missing* key into the same value, and the test that
    // separates them is the one that hands the fetcher a real empty envelope and
    // asks for the object back.
    stub(empty);
    await expect(fetchQueryPlans(http, params)).resolves.toEqual(empty);
  });

  it("raises ApiError carrying the R8.5 code on a 404", async () => {
    // `74c0cd7` wired a real store behind the route, so a 404 now means "no such
    // fingerprint" rather than the `internal/api/query_plans.go:130` empty source's
    // answer for every one — and the code is what separates "no such query" from
    // the NotReady a page recovers from by waiting.
    stub(
      { error: { code: "NotFound", message: "no such fingerprint", details: [] } },
      false,
      404,
      "Not Found",
    );
    const err = await fetchQueryPlans(http, params).catch((e: unknown) => e);
    expect((err as Error).message).toBe("GET → 404 NotFound: no such fingerprint");
    expect((err as { code?: string }).code).toBe("NotFound");
  });

  it("serves the plans fixture on the fixture arm", async () => {
    await expect(fetchQueryPlans(fixture, params)).resolves.toEqual(FIXTURE_QUERY_PLANS);
  });
});

/* R10.17's route, and the only fetcher whose body is not one envelope.
 *
 * `SearchResponse` is the four sections side by side plus the term the request
 * asked for, so both of this file's standing questions land here in a form they
 * have not applied to before: what the body is when it is not an `Envelope<Row>`,
 * and what a *missing section* means. The second is R8.4's `?? []` defect one level
 * up — four sections that each look like an empty page, composed into one answer
 * that reads as an empty fleet.
 */
describe("fetchSearch", () => {
  const emptyMeta = { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT };

  it("puts `q` first in the query string", async () => {
    stub(FIXTURE_SEARCH_WIRE);
    await fetchSearch(http, { q: "gateway", namespace: "ai-api-gateway" });
    // `q` first because it is the route's own parameter and the one a caller reading
    // the URL is looking for; the scope keys follow in the order the fetcher
    // spreads them.
    expect(String(vi.mocked(globalThis.fetch).mock.calls[0]?.[0])).toBe(
      "/api/v1/search?q=gateway&namespace=ai-api-gateway",
    );
  });

  it("sends no `q` at all when the palette has not typed one", async () => {
    stub(FIXTURE_SEARCH_WIRE);
    await fetchSearch(http, {});
    // `search` drops the undefined keys, so the browse-all list is the absence of a
    // parameter rather than an empty one. `?q=` would say the same thing twice —
    // once by omission and once as the empty term the route documents.
    expect(String(vi.mocked(globalThis.fetch).mock.calls[0]?.[0])).toBe("/api/v1/search");
  });

  it("returns the parsed corpus for a valid 200", async () => {
    stub(FIXTURE_SEARCH_WIRE);
    // The json the route answers with, through the fetcher's own arm — and the
    // object it agrees with is the fixture the parser built from the same json,
    // which is the property `FIXTURE_ENVELOPE`'s header argues for the file. Each
    // section comes back as the presentation type its own route serves, which is
    // what makes one request's database page the same object `/insights/databases`
    // returns.
    await expect(fetchSearch(http, {})).resolves.toEqual(FIXTURE_SEARCH);
  });

  it("returns the term the server echoed rather than the term requested", async () => {
    // R8.2's echo clause (`dfd1d3a:api/openapi.yaml:7120-7122`), and the only pair of
    // assertions here that separates an echo from a passthrough: one request for
    // `tea` against the `gateway` the json carries. The wire arm hands back the
    // server's word — it does not overwrite the echo with the request's — and the
    // fixture arm substitutes the requested term, because no server is there to
    // answer for it. `internal/api/search.go:179` makes the same two moves on the
    // same parameter, so the two agree by construction rather than by luck.
    stub(FIXTURE_SEARCH_WIRE);
    await expect(fetchSearch(http, { q: "tea" })).resolves.toEqual(FIXTURE_SEARCH);
    await expect(fetchSearch(fixture, { q: "tea" })).resolves.toEqual({ ...FIXTURE_SEARCH, query: "tea" });
  });

  it("throws ContractError on a body missing one of the four sections", async () => {
    // Three sections and no fourth. `parseSearchResponse` names the one that is
    // absent rather than letting `parseEnvelope` report "expected an Envelope
    // object from the API, got undefined" about an index the caller never named —
    // the `?? []` class, caught at the section the payload omitted.
    const missing: Record<string, unknown> = { ...FIXTURE_SEARCH_WIRE };
    delete missing.databases;
    stub(missing);
    const err = await fetchSearch(http, {}).catch((e: unknown) => e);
    expect((err as Error).message).toMatch(/SearchResponse\.databases is absent/);
  });

  it("treats an empty section as the empty answer, never a missing key", async () => {
    // The case above's twin: every section present and empty. Zero rows is a fact
    // the route states, and the fetcher has to hand back four empty lists rather
    // than four absent ones — R10.12's "Nothing to search yet" is only honest if
    // the key was there saying so.
    stub({
      query: "",
      clusters: { data: [], meta: emptyMeta },
      databases: { data: [], meta: emptyMeta },
      users: { data: [], meta: emptyMeta },
      queries: { data: [], meta: emptyMeta, pgStatStatements: [] },
    });
    const corpus = await fetchSearch(http, {});
    expect(corpus.clusters.clusters).toEqual([]);
    expect(corpus.databases.data).toEqual([]);
    expect(corpus.users.data).toEqual([]);
    expect(corpus.queries.queries).toEqual([]);
  });

  it("serves the search fixture on the fixture arm, and the browse-all term with it", async () => {
    // The whole fixture with the requested term substituted — including the absent
    // one. `params.q ?? ""` is the only place that default lives and it is the
    // client's fold of the route's own: an empty `q` is the browse-all list, not a
    // missing parameter.
    await expect(fetchSearch(fixture, {})).resolves.toEqual({ ...FIXTURE_SEARCH, query: "" });
  });
});

describe("the fixture payload", () => {
  it("is served with the four clusters the contract promises", () => {
    expect(FIXTURE_FLEET.clusters).toHaveLength(FIXTURE_CLUSTERS.length);
    // Read from testdata/api/clusters.json, not invented here.
    expect(FIXTURE_FLEET.meta.generatedAt).toBe("2026-11-20T09:12:00Z");
    expect(FIXTURE_GENERATED_AT).toBe("2026-11-20T09:12:00Z");
  });

  it("parses the contract fixture through the same path the live client uses", () => {
    // R16.8: one copy of the contract. fixtures.ts imports the JSON and hands
    // it to parseEnvelope, so the fixture cannot be shaped differently from
    // the API and still pass. This is the assertion that would have failed
    // before the split: FIXTURE_FLEET's own shape ({meta, clusters}) is what
    // the client used to believe the endpoint sent, and parseEnvelope rejects it.
    const reparsed = toFleetResponse(parseEnvelope(FIXTURE_ENVELOPE), {});
    expect(reparsed.clusters.map((r) => `${r.namespace}/${r.name}`)).toEqual(
      FIXTURE_CLUSTERS.map((r) => `${r.namespace}/${r.name}`),
    );
    expect(() => parseEnvelope(FIXTURE_FLEET)).toThrow(/keys present: meta, clusters/);
  });

  it("marks every cluster's metrics as unconfigured or failed, never invented", () => {
    // Phase 1b ships discovery only: no cluster may show a made-up TPS number.
    for (const c of FIXTURE_CLUSTERS) {
      expect(c.metrics).not.toBeNull();
      expect(["unconfigured", "failed"]).toContain(c.metrics?.source);
      expect(c.metrics?.tps).toBeNull();
      expect(c.metrics?.p95LatencyMs).toBeNull();
    }
  });

  it("does not mutate the parsed envelope", () => {
    // The rows the page renders are spreads, not the parsed objects, so the
    // shared fixture object stays byte-identical no matter how many pages read
    // it in one test run.
    const before = JSON.stringify(FIXTURE_ENVELOPE);
    toFleetResponse(parseEnvelope(FIXTURE_ENVELOPE));
    expect(JSON.stringify(FIXTURE_ENVELOPE)).toBe(before);
  });

  it("emptyEnvelope is the empty fixture's envelope", () => {
    expect(emptyEnvelope(FIXTURE_GENERATED_AT).data).toEqual([]);
    expect(FIXTURE_EMPTY.clusters).toEqual([]);
  });

  it("ships an active-queries fixture whose scorecard counts its own rows", () => {
    // Nothing in the parser enforces that `scorecard.total` equals
    // `data.length` — an arithmetic invariant in the parser would turn a server
    // bug into a blank page (see parseScorecardView) — so it is asserted here
    // instead. If the fixture is ever regenerated with a scorecard that
    // disagrees with its own rows, this fails rather than the page showing a
    // header that contradicts its table.
    const f = FIXTURE_ACTIVE_QUERIES;
    expect(f.meta.total).toBe(f.data.length);
    expect(f.scorecard.total).toBe(f.data.length);
    expect(Object.values(f.scorecard.byState).reduce((sum, n) => sum + n, 0)).toBe(f.data.length);
  });
});

/* R16.8's URL half.
 *
 * R16.8 pairs a checked-in JSON fixture per endpoint with the SPA's suite, and
 * the A3 ruling on it extends the pairing to type *names* (`<Noun>Response` vs
 * `Envelope<Row>`). Neither half reaches the request line: `efdabb3` shipped
 * `terminateSession` building `/api/v1/sessions/48213?...` for a route the
 * contract publishes as `/api/v1/sessions/{pid}/terminate`, and the suite was
 * green because `web/src/api/client.test.ts:1429` asserted the same suffix-less string the
 * fetcher built — a fixture pins the body, and the bug was in the URL. A6 found
 * it from the page three commits later; `9790fda` fixed it.
 *
 * So this block compares code against the contract instead of code against
 * code: it reads the `paths:` keys out of api/openapi.yaml and requires every
 * path the sixteen fetchers build to be one of them. The yaml comes in through
 * vite's `?raw` suffix rather than a parser, so there is no new dependency and
 * no second copy of the list to drift — the file the Go emitter writes is the
 * file this test reads.
 *
 * The roster is asserted as well as the rows: `cases` is hand-written because
 * each row needs a body and params, so without the set comparison an eighth
 * fetcher landing without a row would pass silently — the same vacuity one
 * level up, with the list moved from the extractor to the case table.
 */
describe("every fetcher path is a contract path", () => {
  // Keys are the two-space-indented lines under `paths:`, up to the next
  // top-level key. Anchoring on the indent — not on a leading `/` alone — is
  // what keeps `/healthz` and `/debug/pprof/trace` in and a schema property out.
  const contractPaths: string[] = (() => {
    const keys: string[] = [];
    let inPaths = false;
    for (const line of OPENAPI_YAML.split("\n")) {
      if (/^paths:\s*$/.test(line)) {
        inPaths = true;
        continue;
      }
      if (!inPaths) continue;
      if (/^[^\s]/.test(line)) break;
      const m = /^ {2}(\/[^:]*):/.exec(line);
      if (m?.[1]) keys.push(m[1]);
    }
    return keys;
  })();

  // The anti-vacuity guard. An extractor that silently returns [] makes every
  // later assertion pass, so the set is asserted before it is used — this is
  // the failure A6 named, a first run "quietly allowed into a list".
  it("extracts the contract's path list", () => {
    expect(contractPaths.length).toBeGreaterThan(20);
    expect(contractPaths).toContain("/api/v1/sessions/{pid}/terminate");
    expect(contractPaths).toContain("/api/v1/clusters");
  });

  // The http arm parses through `parseEnvelope`, so the stub has to serve the
  // envelope shape; `FIXTURE_FLEET`/`FIXTURE_QUERIES`/`FIXTURE_TAGS` are the
  // pre-envelope `{meta, clusters|queries|tags}` form the generator writes for
  // testdata, and parsing one over http is the bug the split exists for.
  const emptyBody = { data: [], meta: { total: 0, truncated: false, generatedAt: FIXTURE_GENERATED_AT } };

  // `fetchQueries` cannot reuse it: `QueryResponse` requires the third key
  // `ae9cc86` added, so `parseQueriesResponse` rejects a two-key body and the
  // path assertion would never reach the URL it is testing.
  const queriesBody = { ...emptyBody, pgStatStatements: [] };

  // `{param}` segments become `[^/]+`. The placeholder is NUL because the
  // escape step below must not touch it and a space could appear in a path.
  const published = (path: string): boolean =>
    contractPaths.some((key) => {
      const pattern = key
        .replace(/\{[^}]+\}/g, "\u0000")
        .replace(/[.*+?^${}()|[\]\\]/g, "\\$&")
        .replaceAll("\u0000", "[^/]+");
      return new RegExp(`^${pattern}$`).test(path);
    });

  const cases: ReadonlyArray<{
    readonly name: string;
    readonly body: unknown;
    readonly call: () => Promise<unknown>;
  }> = [
    { name: "fetchFleet", body: emptyBody, call: () => fetchFleet(http) },
    {
      name: "fetchQueries",
      body: queriesBody,
      call: () => fetchQueries(http, { namespace: "open-webui", cluster: "open-webui-pg", limit: 50 }),
    },
    {
      name: "fetchQueryDetail",
      body: FIXTURE_QUERY_DETAIL,
      call: () =>
        fetchQueryDetail(http, {
          fingerprint: FIXTURE_QUERY_DETAIL.fingerprint,
          namespace: FIXTURE_QUERY_DETAIL.namespace,
          cluster: FIXTURE_QUERY_DETAIL.cluster,
        }),
    },
    {
      name: "fetchQuerySeries",
      body: FIXTURE_QUERY_SERIES,
      call: () =>
        fetchQuerySeries(http, {
          fingerprints: FIXTURE_QUERY_SERIES.data.map((s) => s.fingerprint),
          range: "1h",
        }),
    },
    {
      name: "fetchTags",
      body: emptyBody,
      call: () => fetchTags(http, { namespace: "open-webui", limit: 50 }),
    },
    {
      name: "fetchPoolers",
      body: FIXTURE_POOLERS,
      call: () => fetchPoolers(http, { namespace: "ai-api-gateway", limit: 50 }),
    },
    {
      name: "fetchActiveQueries",
      body: FIXTURE_ACTIVE_QUERIES,
      call: () => fetchActiveQueries(http, { namespace: "postgres-operator", cluster: "ha-cluster" }),
    },
    {
      name: "terminateSession",
      body: FIXTURE_TERMINATE_SESSION,
      call: () => terminateSession(http, { pid: 48213, namespace: "freeidp", cluster: "freeidp-pg", confirm: "true" }),
    },
    {
      name: "fetchDatabases",
      body: FIXTURE_DATABASES,
      call: () => fetchDatabases(http, { namespace: "ai-api-gateway", limit: 50 }),
    },
    {
      name: "fetchUsers",
      body: FIXTURE_USERS,
      call: () => fetchUsers(http, { namespace: "ai-api-gateway", limit: 50 }),
    },
    {
      name: "fetchClientAddresses",
      body: FIXTURE_CLIENT_ADDRESSES,
      call: () => fetchClientAddresses(http, { namespace: "open-webui", limit: 50 }),
    },
    // R8.3's PromQL pair. Both take the same params type (`MetricsQueryParams`,
    // with `MetricsSystemParams` an alias of it) and both return
    // `PromQLQueryResponse`, so the rows differ only in which published path they
    // build and which fixture answers — which is exactly the pair of facts this
    // table exists to check. The `parent` is the same cluster pair every envelope
    // route takes, in the `namespaces/<ns>/clusters/<name>` form the contract
    // spells; the `promqlQuery` is a catalogue name from the route's own
    // `x-promql-catalogue`.
    {
      name: "fetchMetricsQuery",
      body: FIXTURE_METRICS_QUERY,
      call: () =>
        fetchMetricsQuery(http, {
          promqlQuery: "pgsi_up",
          parent: "namespaces/ai-api-gateway/clusters/rev-proxy-pg",
        }),
    },
    {
      name: "fetchMetricsSystem",
      body: FIXTURE_METRICS_SYSTEM,
      call: () =>
        fetchMetricsSystem(http, {
          promqlQuery: "pgsi_pooler_max_client_connections",
          parent: "namespaces/ai-api-gateway/clusters/rev-proxy-pg",
        }),
    },
    // R5.9's timeline, `17abc98`'s route — the last `x-status: implemented` path
    // with no fetcher here. The body is the fixture so the row checks the URL and
    // the parse in one call, the way the poolers and databases rows do.
    {
      name: "fetchEvents",
      body: FIXTURE_EVENTS,
      call: () => fetchEvents(http, { namespace: "ai-api-gateway", limit: 50 }),
    },
    // R3.10's plans route — `41282e1`'s entry, and the one `74c0cd7`'s store read
    // moved off `internal/api/query_plans.go:130`'s empty source. The body is the
    // fixture, so the row checks the URL and the parse in one call the way the
    // events and poolers rows do.
    {
      name: "fetchQueryPlans",
      body: FIXTURE_QUERY_PLANS,
      call: () =>
        fetchQueryPlans(http, {
          fingerprint: FIXTURE_QUERY_DETAIL.fingerprint,
          namespace: FIXTURE_QUERY_DETAIL.namespace,
          cluster: FIXTURE_QUERY_DETAIL.cluster,
        }),
    },
    // R10.17's route — the sixteenth fetcher, and the one whose body is the four
    // sections composed rather than one envelope. `FIXTURE_SEARCH_WIRE` for the
    // reason the comment at the top of the file gives: `FIXTURE_SEARCH` has
    // already had `data` renamed, so it is the parsed body and not the one a
    // stub serves.
    {
      name: "fetchSearch",
      body: FIXTURE_SEARCH_WIRE,
      call: () => fetchSearch(http, { q: "gateway" }),
    },
  ];

  // Everything the module exports that is a function but not a fetcher, named
  // once. `FIXTURES` is excluded by the typeof check (it is an object); a new
  // non-fetcher function export has to be added here or this test fails by name,
  // which is the loud version of a decision that would otherwise be silent.
  const NON_FETCHER_EXPORTS: string[] = ["ApiError", "resolveConfig"];

  it("cases covers every fetcher the module exports", () => {
    const exported = Object.entries(api)
      .filter(([name, value]) => typeof value === "function" && !NON_FETCHER_EXPORTS.includes(name))
      .map(([name]) => name);
    expect(new Set(cases.map((c) => c.name))).toEqual(new Set(exported));
  });

  for (const c of cases) {
    it(`${c.name} builds a path the contract publishes`, async () => {
      stub(c.body);
      await c.call();
      const url = String(vi.mocked(globalThis.fetch).mock.calls[0]?.[0]);
      const path = url.split("?")[0] ?? "";
      expect(published(path), `${c.name} built ${path}, which is not a path in api/openapi.yaml`).toBe(true);
    });
  }
});
