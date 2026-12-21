/* R10.17's index, and the one defect class most of this file is written against.
 *
 * A search index has a way of being wrong that a table does not: an index built
 * from sources that all failed looks exactly like a fleet with nothing in it,
 * and it answers "no matches" in a font that looks like an answer. That is the
 * `raw.clusters ?? []` defect — a missing key rendered as an empty list — in a
 * more convincing costume, and it is the reason `Corpus` makes every payload
 * optional *by type* and makes every source file a `SourceReport`. So the tests
 * here do not only ask what the index found; they ask, for every corpus shape,
 * whether the index can tell the difference between empty, broken and absent —
 * and the http-arm cases put a real `ApiError` and a real `ContractError` in
 * front of it rather than asserting the type allows the field.
 *
 * One request feeds all of it now — `GET /api/v1/search?q=`, answered once per
 * settled keystroke — so a failure is total or it is not: a corpus with one kind
 * `failed` and another `indexed` is one a test writes by hand, and this file
 * writes several. `not-indexed` is the third state, and the one the route
 * produces: it answered, and the index took none of it.
 * The fixtures are the contract's own (`testdata/api/*.json` through
 * `api/fixtures.ts`), so the expected ids, titles and targets are read out of
 * them rather than retyped — the same rule `api/fixtures.ts:5-9` states for the
 * payload and `Nav.test.tsx:11` states for the nav table.
 */

import { afterEach, describe, expect, it } from "vitest";

import searchJson from "../../../testdata/api/search.json";

import { FIXTURES } from "../api/client";
import type { ClientConfig } from "../api/client";
import { FIXTURE_DATABASES, FIXTURE_QUERIES, FIXTURE_SEARCH, FIXTURE_USERS } from "../api/fixtures";
import type { QueryResponse, QueryView } from "../api/types";
import {
  KIND_LABEL,
  NO_CLUSTER_ATTRIBUTION,
  QUERY_TITLE_MAX,
  SEARCH_KINDS,
  buildIndex,
  collectCorpus,
  queryTitle,
  searchEntries,
} from "./search";
import type { Corpus, SearchEntry, SearchKind } from "./search";

const FLEET_CFG: ClientConfig = { source: "fixture", apiBase: "", fixture: "fleet", delayMs: 0 };
const HTTP_CFG: ClientConfig = { source: "http", apiBase: "http://api.test", fixture: "fleet", delayMs: 0 };

/** The cluster the palette is scoped to in every test below — the fixture
 *  cluster `routes.test.tsx` uses, so the ids the entries build are the ones
 *  `buildPath` would build for the same selection. */
const CLUSTER = "open-webui/open-webui-pg";

/** The four route fixtures' expected row counts, read off them once. `FULL` is
 *  built from these and `buildIndex` is measured against them. */
const ROWS = { cluster: 4, database: 6, user: 5, query: 7 } as const;

/** What the route answers for `?q=gateway` — one cluster, one database, one user
 *  and two fingerprints, every section's `meta.total` equal to its count
 *  (`testdata/api/search.json`). This is what `collectCorpus` gets on the
 *  fixture arm, and the counts the cases below assert. */
const SEARCH_ROWS = {
  cluster: FIXTURE_SEARCH.clusters.clusters.length,
  database: FIXTURE_SEARCH.databases.data.length,
  user: FIXTURE_SEARCH.users.data.length,
  query: FIXTURE_SEARCH.queries.queries.length,
} as const;

/** A corpus over the four route fixtures with a cluster selected, written out
 *  rather than fetched so `buildIndex` is tested against a corpus and not
 *  against a fetch. `query` is the empty term — the suggestion list, which is
 *  what the route answers before the user types. */
const FULL: Corpus = {
  query: "",
  clusters: FIXTURES.fleet,
  rollupCluster: CLUSTER,
  databases: FIXTURE_DATABASES,
  users: FIXTURE_USERS,
  queries: FIXTURE_QUERIES,
  sources: [
    { kind: "cluster", state: "indexed", rows: ROWS.cluster, total: ROWS.cluster, truncated: false },
    { kind: "database", state: "indexed", rows: ROWS.database, total: ROWS.database, truncated: false },
    { kind: "user", state: "indexed", rows: ROWS.user, total: ROWS.user, truncated: false },
    { kind: "query", state: "indexed", rows: ROWS.query, total: ROWS.query, truncated: false },
  ],
};

const FULL_INDEX = buildIndex(FULL);

/** Every entry of one kind, in index order. */
function ofType(kind: SearchKind, index: readonly SearchEntry[] = FULL_INDEX): SearchEntry[] {
  return index.filter((entry) => entry.kind === kind);
}

/** The first entry of a kind, with the `undefined` case made a failure rather
 *  than an `!` — a missing entry is the bug, and an assertion on `undefined`
 *  reports it as one. */
function firstOf(kind: SearchKind, index: readonly SearchEntry[] = FULL_INDEX): SearchEntry {
  const entry = ofType(kind, index)[0];
  if (entry === undefined) throw new Error(`no ${kind} entry in the index`);
  return entry;
}

/** A real fixture row with its SQL replaced by the text under test. */
function queryRow(query: string): QueryView {
  const base = FIXTURE_QUERIES.queries[0];
  if (base === undefined) throw new Error("the queries fixture has no rows");
  return { ...base, query };
}

describe("SEARCH_KINDS", () => {
  it("is the four entity classes R10.17 names, in the order it names them", () => {
    // The requirement's list is the spec; the order is what the palette groups
    // by and what `Corpus.sources` reports in, so it is asserted as data.
    expect(SEARCH_KINDS).toEqual(["cluster", "database", "user", "query"]);
  });

  it("has a label pair for every kind, and for nothing else", () => {
    expect(Object.keys(KIND_LABEL).sort()).toEqual([...SEARCH_KINDS].sort());
  });
});

describe("queryTitle", () => {
  it("leaves a statement at exactly the cap uncut and unmarked", () => {
    // The boundary, not just the easy side of it: an off-by-one here renders
    // 89 characters plus an ellipsis for a 90-character title.
    const atCap = "x".repeat(QUERY_TITLE_MAX);
    expect(queryTitle(queryRow(atCap))).toBe(atCap);
  });

  it("cuts one past the cap and marks the cut", () => {
    const title = queryTitle(queryRow("x".repeat(QUERY_TITLE_MAX + 1)));
    expect(title).toBe(`${"x".repeat(QUERY_TITLE_MAX - 1)}…`);
    expect(title).toHaveLength(QUERY_TITLE_MAX);
  });

  it("collapses the template's newlines and space runs into one line", () => {
    // R3.5's normalised templates are multi-line; a palette row is not.
    expect(queryTitle(queryRow("SELECT a,\n   b\nFROM t WHERE id = $1"))).toBe(
      "SELECT a, b FROM t WHERE id = $1",
    );
  });

  it("is the row's own SQL, not its fingerprint", () => {
    // The fingerprint is searchable (it is in the haystack) but a 64-character
    // hex digest is not a readable title for a row the user is choosing.
    const row = FIXTURE_QUERIES.queries[0];
    if (row === undefined) throw new Error("the queries fixture has no rows");
    expect(firstOf("query", buildIndex({ ...FULL, queries: { ...FIXTURE_QUERIES, queries: [row] } })).title).toBe(
      row.query,
    );
  });
});

describe("buildIndex", () => {
  it("indexes one entry per row of every payload the corpus carries", () => {
    expect(FULL_INDEX).toHaveLength(ROWS.cluster + ROWS.database + ROWS.user + ROWS.query);
    for (const kind of SEARCH_KINDS) {
      expect(ofType(kind)).toHaveLength(ROWS[kind]);
    }
  });

  it("gives every entry the target its page is reached from", () => {
    // The router contract: these four targets are what `App.tsx`'s `patch()`
    // receives, and `routes.ts`'s invariants (a cluster-scoped page needs a
    // cluster; query-detail needs a row) are what they have to satisfy.
    expect(firstOf("cluster").target).toEqual({
      page: "cluster",
      cluster: "ai-api-gateway/rev-proxy-pg",
      row: null,
    });
    expect(firstOf("database").target).toEqual({ page: "databases", cluster: CLUSTER, row: null });
    expect(firstOf("user").target).toEqual({ page: "users", cluster: CLUSTER, row: null });
    const query = FIXTURE_QUERIES.queries[0];
    if (query === undefined) throw new Error("the queries fixture has no rows");
    expect(firstOf("query").target).toEqual({
      page: "query-detail",
      cluster: `${query.namespace}/${query.cluster}`,
      row: query.fingerprint,
    });
  });

  it("keeps a database and a user that share a name as two entries", () => {
    // `openwebui` is both a database and a user on this cluster (and `open-webui`
    // is a namespace). Without the `kind:` prefix the ids collide, and the
    // listbox ends up with two options sharing one aria-activedescendant target.
    const shared = FULL_INDEX.filter((entry) => entry.title === "openwebui");
    expect(shared.map((entry) => entry.id).sort()).toEqual([
      `database:${CLUSTER}/openwebui`,
      `user:${CLUSTER}/openwebui`,
    ]);
  });

  it("indexes nothing from a source that failed, and the report is what says so", () => {
    // The `?? []` case, in the costume this module exists to prevent: a corpus
    // whose cluster section failed must produce no cluster entries *and* must
    // not read as an empty fleet. The payload's absence plus `state: "failed"`
    // is the pair that keeps the two apart; an empty array would not.
    //
    // Written by hand, because one request now answers all four kinds: a corpus
    // in which one section failed and another was indexed is no longer a shape
    // `collectCorpus` can return. `buildIndex` reads payloads, not reports.
    const broken: Corpus = {
      query: "",
      rollupCluster: CLUSTER,
      queries: FIXTURE_QUERIES,
      sources: [
        { kind: "cluster", state: "failed", rows: 0, total: 0, truncated: false, code: "Unavailable" },
        { kind: "database", state: "not-indexed", rows: 0, total: 0, truncated: false, reason: NO_CLUSTER_ATTRIBUTION },
        { kind: "user", state: "not-indexed", rows: 0, total: 0, truncated: false, reason: NO_CLUSTER_ATTRIBUTION },
        { kind: "query", state: "indexed", rows: ROWS.query, total: ROWS.query, truncated: false },
      ],
    };
    expect(ofType("cluster", buildIndex(broken))).toEqual([]);
    expect(buildIndex(broken)).toHaveLength(ROWS.query);
  });

  it("indexes a database only when the corpus names the cluster it came from", () => {
    // `DatabaseView` carries no namespace and no cluster, so a payload without a
    // `rollupCluster` has no navigable target: the rows are skipped, not
    // attributed to a guessed cluster.
    const unscoped: Corpus = {
      query: "",
      databases: FIXTURE_DATABASES,
      users: FIXTURE_USERS,
      sources: [
        { kind: "database", state: "indexed", rows: ROWS.database, total: ROWS.database, truncated: false },
        { kind: "user", state: "indexed", rows: ROWS.user, total: ROWS.user, truncated: false },
      ],
    };
    expect(buildIndex(unscoped)).toEqual([]);
  });

  it("dedupes a row that arrives twice, so the report counts rows and the index counts entities", () => {
    // R3.4's fingerprint is the canonical key, so the same statement served by
    // two pages (a cluster's own page and the global one) is one entity. The
    // report still says nine rows, because that is what the route returned.
    const row = FIXTURE_QUERIES.queries[0];
    if (row === undefined) throw new Error("the queries fixture has no rows");
    const doubled: QueryResponse = {
      ...FIXTURE_QUERIES,
      queries: [row, row, ...FIXTURE_QUERIES.queries],
    };
    const index = buildIndex({
      query: "",
      queries: doubled,
      sources: [{ kind: "query", state: "indexed", rows: 9, total: 9, truncated: false }],
    });
    expect(index).toHaveLength(ROWS.query);
    expect(new Set(index.map((entry) => entry.id)).size).toBe(ROWS.query);
  });

  it("indexes an empty payload as no entries, and the report still says it was indexed", () => {
    // The distinction the palette renders: `rows: 0` + `state: "indexed"` is an
    // empty fleet; `state: "failed"` is a broken one. Both index to nothing.
    const empty: Corpus = {
      query: "",
      clusters: FIXTURES.empty,
      sources: [{ kind: "cluster", state: "indexed", rows: 0, total: 0, truncated: false }],
    };
    expect(buildIndex(empty)).toEqual([]);
    expect(empty.sources[0]?.state).toBe("indexed");
  });
});

describe("collectCorpus", () => {
  it("asks the one route for the term, and reports all four kinds when a cluster is selected", async () => {
    const corpus = await collectCorpus(FLEET_CFG, CLUSTER, "gateway");
    // One assertion for the whole account: order, state and row count per kind.
    expect(corpus.sources).toEqual([
      { kind: "cluster", state: "indexed", rows: SEARCH_ROWS.cluster, total: SEARCH_ROWS.cluster, truncated: false },
      { kind: "database", state: "indexed", rows: SEARCH_ROWS.database, total: SEARCH_ROWS.database, truncated: false },
      { kind: "user", state: "indexed", rows: SEARCH_ROWS.user, total: SEARCH_ROWS.user, truncated: false },
      { kind: "query", state: "indexed", rows: SEARCH_ROWS.query, total: SEARCH_ROWS.query, truncated: false },
    ]);
    expect(corpus.query).toBe("gateway");
    expect(corpus.rollupCluster).toBe(CLUSTER);
    // The four sections are the search route's own, and the cluster section is
    // *not* the answer to `/clusters`: one row, where the fleet route serves
    // four. That is the whole swap this requirement is — one request, four
    // sections, and the same `Corpus` the four requests used to assemble.
    expect(corpus.clusters).toEqual(FIXTURE_SEARCH.clusters);
    expect(corpus.databases).toEqual(FIXTURE_SEARCH.databases);
    expect(corpus.users).toEqual(FIXTURE_SEARCH.users);
    expect(corpus.queries).toEqual(FIXTURE_SEARCH.queries);
  });

  it("leaves the two cluster-scoped rollups out of the corpus when no cluster is selected", async () => {
    const corpus = await collectCorpus(FLEET_CFG, null, "");
    // Absent, not empty: an empty envelope here would index zero databases and
    // zero users and look like a cluster with none.
    expect(corpus.databases).toBeUndefined();
    expect(corpus.users).toBeUndefined();
    expect(corpus.rollupCluster).toBeUndefined();
    const report = (kind: SearchKind) => corpus.sources.find((source) => source.kind === kind);
    // `not-indexed`, and the route's own count still real: the request asked for
    // the rows and was answered about them, and the index took none of it.
    expect(report("database")).toEqual({
      kind: "database",
      state: "not-indexed",
      rows: 0,
      total: SEARCH_ROWS.database,
      truncated: false,
      reason: NO_CLUSTER_ATTRIBUTION,
    });
    expect(report("user")?.state).toBe("not-indexed");
    // …and the two kinds that answer at any scope still do.
    expect(corpus.clusters).toEqual(FIXTURE_SEARCH.clusters);
    expect(corpus.queries).toEqual(FIXTURE_SEARCH.queries);
  });

  it("folds the term it was given before sending it, and keeps the route's echo", async () => {
    // `internal/api/search.go:179` trims and lowercases the same parameter this
    // module folds at `search.ts:479`, and the two have to agree: a term the
    // palette would match and the server would not is a bug neither side can see.
    const corpus = await collectCorpus(FLEET_CFG, CLUSTER, "  GaTeWaY  ");
    expect(corpus.query).toBe("gateway");
    expect(corpus.sources.find((source) => source.kind === "query")?.rows).toBe(SEARCH_ROWS.query);
  });

  describe("http source", () => {
    const realFetch = globalThis.fetch;
    afterEach(() => {
      globalThis.fetch = realFetch;
    });

    /** Answer the one route with one body, and record what was asked for. */
    function stub(status: number, body: unknown): string[] {
      const requests: string[] = [];
      const text = JSON.stringify(body);
      globalThis.fetch = (input: RequestInfo | URL) => {
        requests.push(String(input));
        return Promise.resolve({
          ok: status >= 200 && status < 300,
          status,
          statusText: status >= 200 && status < 300 ? "OK" : "Error",
          text: async () => text,
          json: async () => JSON.parse(text) as unknown,
        } as unknown as Response);
      };
      return requests;
    }

    const ENVELOPE = { data: [], meta: { total: 0, truncated: false, generatedAt: "2026-11-20T09:12:00Z" } };

    /** All four sections empty — R10.12's empty fleet, on the route the palette
     *  actually asks. It has to be put in front of `collectCorpus` on the arm
     *  that can be told: `fetchSearch`'s fixture arm answers with the search
     *  fixture whatever `cfg.fixture` says, since one search body is the whole
     *  of what that fixture is. */
    const EMPTY_SEARCH = {
      query: "",
      clusters: ENVELOPE,
      databases: ENVELOPE,
      users: ENVELOPE,
      queries: { ...ENVELOPE, pgStatStatements: [] },
    };

    it("reports an empty fleet as indexed with zero rows, not as a failure", async () => {
      stub(200, EMPTY_SEARCH);
      const corpus = await collectCorpus(HTTP_CFG, null, "");
      expect(corpus.sources).toEqual([
        { kind: "cluster", state: "indexed", rows: 0, total: 0, truncated: false },
        { kind: "database", state: "not-indexed", rows: 0, total: 0, truncated: false, reason: NO_CLUSTER_ATTRIBUTION },
        { kind: "user", state: "not-indexed", rows: 0, total: 0, truncated: false, reason: NO_CLUSTER_ATTRIBUTION },
        { kind: "query", state: "indexed", rows: 0, total: 0, truncated: false },
      ]);
      expect(corpus.clusters?.clusters).toEqual([]);
      expect(buildIndex(corpus)).toEqual([]);
    });

    it("asks the one route once, with the term it was given folded", async () => {
      const asked = stub(200, searchJson);
      await collectCorpus(HTTP_CFG, CLUSTER, "  GaTeWaY ");
      // One request for four kinds. The shape this file started from asked two or
      // four, depending on the scope; the count coming down to one is the
      // requirement's whole claim about the route.
      expect(asked).toHaveLength(1);
      expect(new URL(asked[0] ?? "").pathname).toBe("/api/v1/search");
      // The scope is not a parameter of this route: the cluster the rows are
      // attributed to is the caller's selection, and `q` is the whole query.
      expect(new URL(asked[0] ?? "").search).toBe("?q=gateway");
    });

    it("reports every kind as failed with the API's code when the route errors", async () => {
      stub(503, { error: { code: "Unavailable", message: "prometheus is not reachable" } });
      const corpus = await collectCorpus(HTTP_CFG, CLUSTER, "  Gateway ");
      // Four reports from one refusal, no payloads, and an index that is empty
      // for a reason the palette can render. This is the case a `?? []` client
      // renders as "nothing matches" and a correct one renders as "nothing
      // answered". `query` is the fold the client sent, because no route was
      // there to echo it.
      expect(corpus.query).toBe("gateway");
      expect(corpus.sources).toEqual([
        { kind: "cluster", state: "failed", rows: 0, total: 0, truncated: false, code: "Unavailable" },
        { kind: "database", state: "failed", rows: 0, total: 0, truncated: false, code: "Unavailable" },
        { kind: "user", state: "failed", rows: 0, total: 0, truncated: false, code: "Unavailable" },
        { kind: "query", state: "failed", rows: 0, total: 0, truncated: false, code: "Unavailable" },
      ]);
      expect(corpus.clusters).toBeUndefined();
      expect(buildIndex(corpus)).toEqual([]);
    });

    it("reports a contract break as a failure with no code", async () => {
      // A 200 whose body is not a search body: `client.ts` throws
      // `ContractError`, which has no R8.5 code to report. The absent `code`
      // alongside `state: "failed"` is what distinguishes it from the 503 above —
      // the distinction `?? []` throws away entirely.
      stub(200, { meta: { total: 0, truncated: false, generatedAt: "2026-11-20T09:12:00Z" } });
      const corpus = await collectCorpus(HTTP_CFG, CLUSTER, "");
      const cluster = corpus.sources.find((source) => source.kind === "cluster");
      expect(cluster?.state).toBe("failed");
      expect(cluster?.code).toBeUndefined();
      expect(corpus.clusters).toBeUndefined();
    });
  });
});

describe("searchEntries", () => {
  /** A small hand-written index, for the ranking cases where the fixture's
   *  seven queries are not enough variety to rank between. */
  function indexOf(...titles: [SearchKind, string][]): SearchEntry[] {
    return titles.map(([kind, title]) => ({
      kind,
      id: `${kind}:${title}`,
      title,
      subtitle: "ns/x",
      target: { page: "fleet", cluster: null, row: null },
      haystack: `${title} ns x`.toLowerCase(),
    }));
  }

  it("returns the per-kind suggestion list for an empty query", () => {
    // The empty state, produced by the same function as a real query: the empty
    // string is a prefix of every title, so everything scores tier 1 and the
    // per-kind caps decide the list.
    const index = indexOf(
      ["cluster", "alpha"],
      ["cluster", "beta"],
      ["user", "carol"],
      ["user", "dave"],
    );
    expect(searchEntries(index, "").map((e) => e.id)).toEqual([
      "cluster:alpha",
      "cluster:beta",
      "user:carol",
      "user:dave",
    ]);
  });

  it("ranks an exact title above a prefix, a prefix above a word start, and a word start above a substring", () => {
    // The four tiers, in one assertion, on real fixture data. Searching "cook"
    // over the fleet fixture matches three titles that *are* or *start with* it
    // (the cluster cookbook-pg, the database cookbook, the user cookbook — tiers
    // 0 and 1, ordered by kind), and one query that only has it inside a word of
    // its haystack (tier 2, via its `database`/`cluster` fields). A single
    // substring test would put all four in one bucket and order them by kind
    // alone, which ranks the SQL statement above the user.
    const hits = searchEntries(FULL_INDEX, "cook").map((entry) => entry.id);
    expect(hits).toEqual([
      "cluster:cookbook/cookbook-pg",
      "database:open-webui/open-webui-pg/cookbook",
      "user:open-webui/open-webui-pg/cookbook",
      `query:cookbook/cookbook-pg/${FIXTURE_QUERIES.queries.find((q) => q.database === "cookbook")?.fingerprint}`,
    ]);
  });

  it("matches a word's interior at the weakest tier, not not at all", () => {
    // "book" is inside `cookbook-pg` but starts no word: it must still be found
    // (users type fragments), and it must rank below anything that starts a word.
    const index = indexOf(["cluster", "cookbook-pg"], ["cluster", "bookmobile"]);
    expect(searchEntries(index, "book").map((e) => e.id)).toEqual([
      "cluster:bookmobile",
      "cluster:cookbook-pg",
    ]);
  });

  it("is case-insensitive and ignores surrounding whitespace", () => {
    const index = indexOf(["cluster", "cookbook-pg"]);
    expect(searchEntries(index, "  COOKBOOK  ").map((e) => e.id)).toEqual(["cluster:cookbook-pg"]);
  });

  it("searches a query's SQL and fingerprint, not only its title", () => {
    // Typing a table name has to find the statement that mentions it — the
    // haystack is what makes that work, and a title-only index would miss every
    // query but the one whose SQL is short enough to be the title.
    const hits = searchEntries(FULL_INDEX, "pg_stat_activity");
    expect(hits.map((e) => e.id)).toContain(
      `query:ai-api-gateway/rev-proxy-pg/${FIXTURE_QUERIES.queries.find((q) => q.query.includes("pg_stat_activity"))?.fingerprint}`,
    );
  });

  it("returns nothing for a query no haystack contains", () => {
    // The no-results case, and the one assertion that separates "no matches"
    // from "no index": the empty result here is produced by a full index.
    expect(searchEntries(FULL_INDEX, "zzzz")).toEqual([]);
    expect(FULL_INDEX.length).toBeGreaterThan(0);
  });

  it("caps per kind so one kind cannot crowd the others off the list", () => {
    const index = indexOf(
      ["cluster", "z1"],
      ["cluster", "z2"],
      ["cluster", "z3"],
      ["cluster", "z4"],
      ["cluster", "z5"],
      ["cluster", "z6"],
      ["cluster", "z7"],
      ["cluster", "z8"],
      ["cluster", "z9"],
      ["cluster", "z10"],
      ["user", "zu"],
    );
    const hits = searchEntries(index, "z", { perKind: 3 });
    expect(hits.filter((e) => e.kind === "cluster")).toHaveLength(3);
    // The user is still reachable even though nine clusters match: a flat cap of
    // 3 would have returned three clusters and nothing else.
    expect(hits.filter((e) => e.kind === "user")).toHaveLength(1);
  });

  it("caps the flat list at `limit`, after the per-kind caps", () => {
    const index = indexOf(["cluster", "a1"], ["cluster", "a2"], ["user", "a3"], ["user", "a4"]);
    expect(searchEntries(index, "a", { perKind: 2, limit: 3 }).map((e) => e.id)).toEqual([
      "cluster:a1",
      "cluster:a2",
      "user:a3",
    ]);
  });

  it("never returns more than one entry per id", () => {
    const ids = searchEntries(FULL_INDEX, "e").map((e) => e.id);
    expect(new Set(ids).size).toBe(ids.length);
  });
});
