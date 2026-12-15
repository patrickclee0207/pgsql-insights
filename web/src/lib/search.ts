/* R10.17 — the index the ⌘K palette searches.
 *
 * The requirement's own wording is the design brief: "Global search / ⌘K palette
 * **over clusters, databases, users and query fingerprints**, backed by
 * `GET /api/v1/search?q=`." The four entity classes are the index's shape, and
 * the backing route is the part that does not exist yet.
 *
 * ## Why this file searches client-side, and what replaces it
 *
 * `GET /api/v1/search` is in `api/x-planned-paths.yaml:168` and not in
 * `api/openapi.yaml`'s `paths:` — it is a documented route that has no handler,
 * so calling it today answers 404. Option (b) was to call it anyway and degrade;
 * that makes the palette's *happy path* an error and forces this file to invent
 * a response type for a body nobody has authored — the exact failure mode
 * `web/src/api/types.ts` exists to prevent (R16.8: the TypeScript types are a
 * copy of the Go DTO, not a description of it). A `SearchResponse` written here
 * would be prose wearing a type, and A5's route gets to rule on what it returns.
 *
 * So this is option (a): build the index from the routes that do answer today.
 * The consequence is a rule this file can state exactly — **the palette indexes,
 * for the current scope, what the pages at that scope already fetch** — and the
 * consequence of the rule is the honest gap that argues for the server route:
 *
 *   - clusters: `/api/v1/clusters`, always. The fleet's own source; every row
 *     carries `namespace` + `name`, so every entry is navigable from anywhere.
 *   - queries: `/api/v1/insights/queries` with no params, always. `QueryView`
 *     carries its own `namespace`/`cluster`/`database`, so a global page of
 *     query rows yields globally navigable entries. It is one page (R8.10's
 *     default 50), and `SourceReport.truncated` says so rather than hiding it.
 *   - databases, users: `/api/v1/insights/databases` and `/insights/users`
 *     **only when a cluster is selected**. `DatabaseView` and `UserView` carry
 *     no namespace and no cluster — the pair of routes answers per cluster and
 *     the row has no way to say which one it came from — so a fleet-wide rollup
 *     of them cannot name a navigable target. `Corpus.rollupCluster` records the
 *     scope they were fetched for, and with no cluster selected they are
 *     reported `not-fetched` with the reason, not indexed as empty.
 *
 * That last line is the argument for the server route in one sentence: four
 * client-side requests to answer one query, and two of the four entity classes
 * still can't be searched fleet-wide. When A5 lands `?q=`, `collectCorpus` is
 * the swap point — one function, one call site, and `SearchEntry`/`SearchTarget`
 * (which are what the palette actually renders) survive the swap unchanged.
 *
 * ## The rule against `?? []`
 *
 * `web/src/api/client.ts` throws rather than defaulting, because `raw.clusters
 * ?? []` makes a missing key indistinguishable from an empty fleet — the defect
 * class R8.4 and R10.12 both name. A search index has the same failure in a more
 * convincing costume: an index built from four sources that all failed looks
 * exactly like a fleet with nothing in it, and "no matches" is a lie that
 * renders confidently. So presence here is explicit (`Corpus.clusters?` is
 * optional *by type*, and every read checks it) and every source reports itself
 * in `Corpus.sources` — indexed, failed (with R8.5's code), or not fetched (with
 * the reason). The palette renders that account in its footer, so a partial
 * index says it is partial instead of being quietly wrong.
 */

import { ApiError, fetchDatabases, fetchFleet, fetchQueries, fetchUsers } from "../api/client";
import type { ClientConfig, FetchOptions } from "../api/client";
import { clusterId } from "../api/types";
import type {
  DatabaseView,
  Envelope,
  ErrorCode,
  FleetResponse,
  Meta,
  QueryResponse,
  QueryView,
  UserView,
} from "../api/types";
import type { UrlState } from "../state/urlState";

/* ── what the index holds ─────────────────────────────────────────────────── */

/** The four entity classes R10.17 names, in the order it names them.
 *
 *  The order is not cosmetic: it is the order the palette groups its results in
 *  and the order `Corpus.sources` lists its reports in, so a reader comparing
 *  the rendered palette with the requirement is reading the same list. */
export type SearchKind = "cluster" | "database" | "user" | "query";

export const SEARCH_KINDS: readonly SearchKind[] = ["cluster", "database", "user", "query"];

/** Labels for the palette's rows and footer.
 *
 *  Both numbers because the row needs the singular ("Cluster") and the footer
 *  needs the plural ("3 of 4 clusters indexed"), and deriving one from the other
 *  with `+ "s"` is how a codebase ends up with "Userss". */
export const KIND_LABEL: Record<SearchKind, { one: string; many: string }> = {
  cluster: { one: "Cluster", many: "Clusters" },
  database: { one: "Database", many: "Databases" },
  user: { one: "User", many: "Users" },
  query: { one: "Query", many: "Queries" },
};

/** The half of `UrlState` that selecting an entity needs.
 *
 *  `App.tsx`'s `patch()` takes `Partial<UrlState>`, so a palette result is a
 *  router patch and nothing else — no `navigate()`, no second history stack, no
 *  special case in R10.16's URL model. Naming the three keys instead of taking
 *  `Partial<UrlState>` is the narrower contract: a result cannot accidentally
 *  carry a `tab` or a `sort` from wherever it was indexed, and `withState()`'s
 *  invariants (a cluster-scoped page with no cluster falls back to the fleet)
 *  are what validate it. */
export type SearchTarget = Pick<UrlState, "page" | "cluster" | "row">;

/** One searchable row. */
export interface SearchEntry {
  kind: SearchKind;
  /** Unique across kinds. The `kind:` prefix is what keeps a database named
   *  `freeidp` and a cluster named `freeidp` from colliding as a React key and
   *  as the listbox's `aria-activedescendant`; the rest is the entity's own
   *  canonical key (`clusterId()` for a cluster, R3.4's fingerprint scoped by
   *  its cluster for a query), which is what makes the same row reached through
   *  two sources dedupe to one entry. */
  id: string;
  /** The row's primary text — the cluster name, the database name, the username,
   *  the normalised SQL. */
  title: string;
  /** Where it came from: the namespace, or the cluster for a row whose page is
   *  reached through one. Rendered as the row's secondary text. */
  subtitle: string;
  target: SearchTarget;
  /** Lowercased, whitespace-collapsed, built once here rather than per keystroke
   *  in the component. Field order is deliberate: the fields that identify the
   *  entity come first, so `wordStart()` ranks an identifier match above a
   *  match buried in a SQL body. */
  haystack: string;
}

/** How the SQL is shown in a row: collapsed to one line (the normalised template
 *  is multi-line) and capped, because a palette row is one line.
 *
 *  R3.6's `truncated` flag says the *stored* text is a prefix of the full
 *  statement; this cap truncates the *display* further, and the ellipsis covers
 *  both cases with one glyph. The full text is on the Query Detail page, which
 *  is what the row navigates to. */
export const QUERY_TITLE_MAX = 90;

export function queryTitle(query: QueryView): string {
  const oneLine = query.query.replace(/\s+/g, " ").trim();
  if (oneLine.length <= QUERY_TITLE_MAX) return oneLine;
  return `${oneLine.slice(0, QUERY_TITLE_MAX - 1)}…`;
}

/* ── what the index reports about itself ───────────────────────────────────── */

/** Did this source contribute to the index, and if not, why. */
export type SourceState = "indexed" | "failed" | "not-fetched";

/** One line of the palette's footer: what one route contributed. */
export interface SourceReport {
  kind: SearchKind;
  state: SourceState;
  /** Rows the source returned. `0` with `state: "indexed"` means the route
   *  answered with an empty list — which is a different fact from
   *  `state: "failed"` (it answered badly) and from `state: "not-fetched"` (we
   *  never asked), and collapsing the three is the `?? []` defect this module
   *  exists to not repeat. */
  rows: number;
  /** R8.10's `meta.total` — matching objects across *all* pages. Rendered only
   *  as the denominator of a truncation note, never as a row count: R10.22's
   *  banner defect was reading this field as the number of rows shown, and the
   *  row count is `rows` above. */
  total: number;
  /** R8.10: `rows < total`, i.e. the index holds one page of this source. */
  truncated: boolean;
  /** R8.5's code, present when `state` is `"failed"` and the failure was an
   *  `ApiError`. Its absence alongside `"failed"` is the other failure the
   *  client distinguishes: a `ContractError` (a 200 whose body did not match the
   *  DTO) has no R8.5 code to report, and `web/src/api/client.ts:68` is the
   *  import that says so. */
  code?: ErrorCode;
  /** Why the source was never queried, when that is the state — e.g. the
   *  databases rollup with no cluster selected. */
  reason?: string;
}

/** Everything the palette knows: the payloads, and the account of them.
 *
 *  Every payload field is optional and every one is *named by the requirement*:
 *  the optionality is not defensive typing, it is the per-source failure state
 *  made structural. A `Corpus` with `sources: [cluster: failed, database:
 *  not-fetched, user: not-fetched, query: failed]` and no payloads is what an
 *  unreachable API looks like, and the palette renders that as an error, not as
 *  an empty result set. */
export interface Corpus {
  clusters?: FleetResponse;
  /** The cluster `databases` and `users` were fetched for. Their rows carry no
   *  namespace and no cluster of their own, so without this the entries they
   *  index would have no navigable target — see the module header. */
  rollupCluster?: string;
  databases?: Envelope<DatabaseView>;
  users?: Envelope<UserView>;
  queries?: QueryResponse;
  /** One entry per kind, always all four, in `SEARCH_KINDS` order. */
  sources: readonly SourceReport[];
}

/* ── building the corpus ───────────────────────────────────────────────────── */

/** One fetch's outcome: its report, and the payload it produced.
 *
 *  A pair rather than a report with a `value` field bolted on, so `Corpus.sources`
 *  holds `SourceReport`s and nothing else — a report carrying its own payload
 *  would put the whole cluster list inside the footer's data and make the
 *  "what did each route do" table impossible to read or assert. */
interface Attempted<T> {
  report: SourceReport;
  value?: T;
}

/** R8.5's code, when the failure was an `ApiError`; see `SourceReport.code`. */
function apiCode(err: unknown): ErrorCode | undefined {
  return err instanceof ApiError ? err.code : undefined;
}

/** Run one source's fetch and turn its outcome into an `Attempted`.
 *
 *  The generic is bounded by `{ meta: Meta }` because that is the one field R8.4
 *  puts on every list response (`FleetResponse`, `QueryResponse` and
 *  `Envelope<T>` all carry it) — so `total`/`truncated` come from the shared
 *  envelope for every kind, and the caller only has to say where the rows are.
 *
 *  This never rejects: a throwing fetch becomes `state: "failed"`. That is the
 *  whole point — one route failing must not take the palette down with it,
 *  because the other three kinds are still searchable. */
async function attempt<T extends { meta: Meta }>(
  kind: SearchKind,
  load: () => Promise<T>,
  rowsOf: (value: T) => number,
): Promise<Attempted<T>> {
  try {
    const value = await load();
    return {
      report: {
        kind,
        state: "indexed",
        rows: rowsOf(value),
        total: value.meta.total,
        truncated: value.meta.truncated,
      },
      value,
    };
  } catch (err) {
    return {
      report: {
        kind,
        state: "failed",
        rows: 0,
        total: 0,
        truncated: false,
        code: apiCode(err),
      },
    };
  }
}

/** A source we deliberately did not query, and the sentence saying why. */
function notFetched(kind: SearchKind, reason: string): SourceReport {
  return { kind, state: "not-fetched", rows: 0, total: 0, truncated: false, reason };
}

/** `"ns/name"` as a pair of parts, or null when the string isn't a cluster id.
 *
 *  `routes.ts:515` and two pages each destructure `cluster.split("/")` with
 *  `["", ""]` defaults, which accepts `""` as a cluster id and then asks the API
 *  about a namespace named `""`. Here an unparseable id means *no scope*, which
 *  is the answer `collectCorpus` can act on. */
function splitClusterId(cluster: string): { namespace: string; name: string } | null {
  const [namespace, name] = cluster.split("/");
  if (namespace === undefined || name === undefined) return null;
  if (namespace === "" || name === "") return null;
  return { namespace, name };
}

/** The reason the databases/users entries are absent with no cluster selected,
 *  in the words the palette shows. */
const NO_CLUSTER_SCOPE = "select a cluster — this route answers per cluster";

/** Fetch what R10.17's index is built from, for the current scope.
 *
 *  Four routes, all in flight at once, each reporting for itself. The scoping
 *  rule is the module header's: clusters and queries always, databases and
 *  users only when `cluster` names one.
 *
 *  `cluster` is the caller's current selection rather than something read from
 *  the window, because the palette is mounted by `App.tsx` and handed the same
 *  parsed `UrlState` the pages render from — R10.16's single source of truth. */
export async function collectCorpus(
  cfg: ClientConfig,
  cluster: string | null,
  opts: FetchOptions = {},
): Promise<Corpus> {
  const scoped = cluster === null ? null : splitClusterId(cluster);
  const [fleet, queries, databases, users] = await Promise.all([
    attempt("cluster", () => fetchFleet(cfg, opts), (value) => value.clusters.length),
    // No params: the global page. Passing the current cluster here would make
    // the fleet page's palette unable to find a query that lives on any other
    // cluster, which is what "global search over query fingerprints" promises.
    attempt("query", () => fetchQueries(cfg, {}, opts), (value) => value.queries.length),
    scoped === null
      ? null
      : attempt(
          "database",
          () => fetchDatabases(cfg, { namespace: scoped.namespace, cluster: scoped.name }, opts),
          (value) => value.data.length,
        ),
    scoped === null
      ? null
      : attempt(
          "user",
          () => fetchUsers(cfg, { namespace: scoped.namespace, cluster: scoped.name }, opts),
          (value) => value.data.length,
        ),
  ]);

  const corpus: Corpus = {
    sources: [
      fleet.report,
      databases?.report ?? notFetched("database", NO_CLUSTER_SCOPE),
      users?.report ?? notFetched("user", NO_CLUSTER_SCOPE),
      queries.report,
    ],
  };
  if (fleet.value !== undefined) corpus.clusters = fleet.value;
  if (queries.value !== undefined) corpus.queries = queries.value;
  if (scoped !== null) {
    // The scope is recorded from the parsed id, not from the caller's string, so
    // a `cluster` with stray whitespace can't produce an entry whose target
    // differs from the one `routes.ts` would build for the same cluster.
    corpus.rollupCluster = `${scoped.namespace}/${scoped.name}`;
    if (databases?.value !== undefined) corpus.databases = databases.value;
    if (users?.value !== undefined) corpus.users = users.value;
  }
  return corpus;
}

/* ── indexing it ───────────────────────────────────────────────────────────── */

/** Flatten a corpus to searchable rows.
 *
 *  Pure, and separate from the fetch so the ranking is testable without a
 *  network: a test can hand `buildIndex` a corpus it wrote and `searchEntries`
 *  the rows it got back.
 *
 *  Deduplicated by `SearchEntry.id`, because the same query reached through two
 *  sources (a cluster's own page and the global page) is one entity — R3.4's
 *  fingerprint is the canonical key, so the two ids agree and one row appears. */
export function buildIndex(corpus: Corpus): SearchEntry[] {
  const entries: SearchEntry[] = [];
  const seen = new Set<string>();
  const add = (entry: SearchEntry): void => {
    if (seen.has(entry.id)) return;
    seen.add(entry.id);
    entries.push(entry);
  };

  if (corpus.clusters !== undefined) {
    for (const row of corpus.clusters.clusters) {
      const id = clusterId(row);
      add({
        kind: "cluster",
        id: `cluster:${id}`,
        title: row.name,
        subtitle: row.namespace,
        target: { page: "cluster", cluster: id, row: null },
        haystack: haystackOf(row.name, row.namespace),
      });
    }
  }

  const rollup = corpus.rollupCluster;
  if (corpus.databases !== undefined && rollup !== undefined) {
    for (const row of corpus.databases.data) {
      add({
        kind: "database",
        id: `database:${rollup}/${row.database}`,
        title: row.database,
        subtitle: rollup,
        target: { page: "databases", cluster: rollup, row: null },
        haystack: haystackOf(row.database, rollup),
      });
    }
  }

  if (corpus.users !== undefined && rollup !== undefined) {
    for (const row of corpus.users.data) {
      add({
        kind: "user",
        id: `user:${rollup}/${row.userName}`,
        title: row.userName,
        subtitle: rollup,
        target: { page: "users", cluster: rollup, row: null },
        haystack: haystackOf(row.userName, rollup),
      });
    }
  }

  if (corpus.queries !== undefined) {
    for (const row of corpus.queries.queries) {
      const cluster = `${row.namespace}/${row.cluster}`;
      add({
        kind: "query",
        id: `query:${cluster}/${row.fingerprint}`,
        title: queryTitle(row),
        subtitle: `${cluster} · ${row.database}`,
        // R10.16's Query Detail route takes the fingerprint as its `row`, so the
        // entry carries it rather than making the palette re-derive it.
        target: { page: "query-detail", cluster, row: row.fingerprint },
        haystack: haystackOf(row.fingerprint, row.query, row.database, cluster),
      });
    }
  }

  return entries;
}

/** The fields that identify an entity, joined and lowercased — once, at index
 *  time. `queryTitle()` already collapsed the SQL's newlines, so the SQL half of
 *  a query's haystack is one line too. */
function haystackOf(...fields: string[]): string {
  return fields.join(" ").toLowerCase();
}

/* ── searching it ──────────────────────────────────────────────────────────── */

export interface SearchOptions {
  /** Cap per kind, not on the flat list. The palette shows every kind it has
   *  results for, so a flat cap lets one kind with 200 matches push the other
   *  three off the screen; a per-kind cap keeps the answer an answer about all
   *  four. Default 8. */
  perKind?: number;
  /** Cap on the flat list, applied after the per-kind caps. Default 32. */
  limit?: number;
}

export const DEFAULT_SEARCH_OPTIONS: Required<SearchOptions> = { perKind: 8, limit: 32 };

/** How strongly an entry matches, lowest first.
 *
 *  0 the title *is* the query · 1 the title starts with it · 2 a word in the
 *  haystack starts with it · 3 the haystack contains it anywhere.
 *
 *  Four tiers because one tier is what makes a palette useless: with a single
 *  substring test, typing `free` ranks `cookbook-pg` (substring) above
 *  `freeidp-pg` (prefix), which is the wrong answer in the one case the user is
 *  actually typing for. */
type Tier = 0 | 1 | 2 | 3;

function rankOf(entry: SearchEntry, query: string): Tier | null {
  const title = entry.title.toLowerCase();
  if (title === query) return 0;
  if (title.startsWith(query)) return 1;
  if (!entry.haystack.includes(query)) return null;
  return startsAWord(entry.haystack, query) ? 2 : 3;
}

/** Does any word in the haystack begin with the query?
 *
 *  Words are runs of `[a-z0-9]`, which is also how a user's double-click selects
 *  one. Splitting on that class rather than matching with a regex is deliberate:
 *  the query is user input and can be `*` or `(`, and a split needs no escaping. */
function startsAWord(haystack: string, query: string): boolean {
  return haystack.split(/[^a-z0-9]+/).some((word) => word.startsWith(query));
}

/** Rank the index against a query.
 *
 *  An empty query is not a special case: the empty string is a prefix of every
 *  title, so every entry scores tier 1 and the ranking degenerates to "the
 *  first `perKind` of each kind, in kind order" — which is the palette's
 *  "jump to…" list, produced by the same function that answers a real query
 *  instead of by a second code path that can drift from the first. */
export function searchEntries(
  entries: readonly SearchEntry[],
  query: string,
  options: SearchOptions = {},
): SearchEntry[] {
  const perKind = options.perKind ?? DEFAULT_SEARCH_OPTIONS.perKind;
  const limit = options.limit ?? DEFAULT_SEARCH_OPTIONS.limit;
  const q = query.trim().toLowerCase();

  const scored = entries.flatMap((entry) => {
    const tier = rankOf(entry, q);
    return tier === null ? [] : [{ entry, tier }];
  });

  scored.sort((a, b) => {
    if (a.tier !== b.tier) return a.tier - b.tier;
    const byKind = SEARCH_KINDS.indexOf(a.entry.kind) - SEARCH_KINDS.indexOf(b.entry.kind);
    if (byKind !== 0) return byKind;
    // Code-unit order, not `localeCompare`: the sort has to mean the same thing
    // in every locale and on every runner, because the tests assert it.
    return a.entry.title < b.entry.title ? -1 : a.entry.title > b.entry.title ? 1 : 0;
  });

  const taken: Record<SearchKind, number> = { cluster: 0, database: 0, user: 0, query: 0 };
  const out: SearchEntry[] = [];
  for (const { entry } of scored) {
    if (out.length >= limit) break;
    if (taken[entry.kind] >= perKind) continue;
    taken[entry.kind] += 1;
    out.push(entry);
  }
  return out;
}
