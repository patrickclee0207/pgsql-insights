/* R10.17 — the index the ⌘K palette searches.
 *
 * The requirement's own wording is the design brief: "Global search / ⌘K palette
 * **over clusters, databases, users and query fingerprints**, backed by `GET
 * /api/v1/search?q=`." The four entity classes are the index's shape; the route
 * it names is the shape of what feeds it.
 *
 * ## The route arrived, and the four requests became one
 *
 * This file shipped before `/api/v1/search` had a handler: the route sat in
 * `api/x-planned-paths.yaml`, the manifest R8.2's catalogue was written into,
 * and not in `api/openapi.yaml`'s `paths:`, so calling it answered 404. The
 * index was built from the four routes that did answer — `fetchFleet`,
 * `fetchQueries`, `fetchDatabases`, `fetchUsers` — four requests per open, each
 * source reporting for itself. `33c8834` promoted the entry up into `paths:` and
 * `internal/api/search.go` grew the handler.
 *
 * The swap was one function and one call site, as this header promised:
 * `collectCorpus` makes one request — `web/src/api/client.ts`'s `fetchSearch` —
 * and reads four sections out of one `SearchResponse`
 * (`web/src/api/types.ts:1359`). Three things survived unchanged: `SearchEntry`
 * and `SearchTarget`, which the palette renders; `buildIndex`, which turns a
 * corpus into rows; and the ranking, which stays client-side either way — the
 * tiers are computed over a *merged* list, and the route answers four pages.
 *
 * Two things did not survive, and both are written down here so a reader need
 * not diff this file against its own history. `SourceState` lost "not-fetched":
 * a class the client never asked about stopped existing once one request
 * answered all four, and the third state is now "not-indexed" — the route
 * answered and the index took none of it. `Corpus` gained a required `query`,
 * the term the route echoed back: the corpus now carries the term the server
 * matched rather than the term the caret held, and the two differ whenever a
 * user types a trailing space.
 *
 * ## The rule against `?? []`
 *
 * `web/src/api/client.ts` throws rather than defaults, because `raw.clusters ??
 * []` makes a missing key indistinguishable from an empty fleet — the defect
 * class R8.4 and R10.12 name. A search index fails the same way more
 * convincingly: four empty sections look exactly like a fleet with nothing in
 * it, and "no matches" is a lie that renders confidently. So presence is
 * explicit — `Corpus.clusters?` is optional *by type* — and each source reports
 * itself in `Corpus.sources`: indexed, failed (with R8.5's code), or not indexed
 * (with the reason), which the palette renders in its footer rather than being
 * quietly wrong. `parseSearchResponse` applies it one level down: a payload
 * missing a section is a rejected payload.
 *
 * The gap that remains is in the DTOs. `DatabaseView` and `UserView` are `{
 * database | userName, R3.2's load columns, lockWaitMs }` — neither names a
 * namespace or cluster, and the route composes the four DTOs, so their rows
 * arrive with nowhere to go. The cluster page attributes them to the selected
 * cluster (`Corpus.rollupCluster`); the fleet page has nothing to attribute them
 * to, and both read `not-indexed`. The fix is `namespace`/`cluster` on the two
 * DTOs; until it lands, the fleet page's palette searches two of four classes.
 */

import { ApiError, fetchSearch } from "../api/client";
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
  SearchResponse,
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
   *  entity come first, so `startsAWord()` ranks an identifier match above a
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
export type SourceState = "indexed" | "failed" | "not-indexed";

/** One line of the palette's footer: what one kind contributed. */
export interface SourceReport {
  kind: SearchKind;
  state: SourceState;
  /** Rows the index took. `0` with `state: "indexed"` means the route answered
   *  with an empty list — which is a different fact from `state: "failed"` (it
   *  answered badly) and from `state: "not-indexed"` (the route answered and the
   *  index took none of it), and collapsing the three is the `?? []` defect this
   *  module exists to not repeat. */
  rows: number;
  /** R8.10's `meta.total` — matching objects across *all* pages. Rendered only
   *  as the denominator of a truncation note, never as a row count: R10.22's
   *  banner defect was reading this field as the number of rows shown, and the
   *  row count is `rows` above. */
  total: number;
  /** R8.10: `rows < total`, i.e. the index holds one page of this kind. */
  truncated: boolean;
  /** R8.5's code, present when `state` is `"failed"` and the failure was an
   *  `ApiError`. Its absence alongside `"failed"` is the other failure the
   *  client distinguishes: a `ContractError` (a 200 whose body did not match the
   *  DTO) has no R8.5 code to report, and `web/src/api/client.ts:68` is the
   *  import that says so. */
  code?: ErrorCode;
  /** Why the index took none of it, when that is the state — e.g. the databases
   *  page with no cluster selected to attribute its rows to. */
  reason?: string;
}

/** Everything the palette knows: payloads, the term, and the account of both.
 *
 *  Every payload field is optional, and every one is *named by the
 *  requirement*: the optionality is not defensive typing but the per-source
 *  failure state made structural. A `Corpus` whose four `sources` all read
 *  failed, carrying no payloads, is an unreachable API's shape, and the palette
 *  renders it as an error, not an empty result set. `query` is the one field
 *  never optional: the term the index answers for, as the route echoes it. */
export interface Corpus {
  /** The term this index answers for: the route's echo when it answered, the fold
   *  the client sent when none did. Required, never defaulted. */
  query: string;
  clusters?: FleetResponse;
  /** The cluster `databases` and `users` are attributed to. Their rows name no
   *  cluster of their own, so without this the entries they index would have no
   *  navigable target — see the module header. */
  rollupCluster?: string;
  databases?: Envelope<DatabaseView>;
  users?: Envelope<UserView>;
  queries?: QueryResponse;
  /** One report per kind, always all four, in `SEARCH_KINDS` order. */
  sources: readonly SourceReport[];
}

/* ── building the corpus ───────────────────────────────────────────────────── */

/** The one place the term is folded: trimmed, then lowercased.
 *
 *  `internal/api/search.go`'s `parseSearchQuery` makes the same two moves on
 *  the same parameter, and they have to agree: the server answers the term it
 *  was sent, and the ranking below matches the caret's word against the index
 *  that term produced. The fold lives here and nowhere else — `collectCorpus`
 *  sends it, `searchEntries` ranks with it — and a second copy stays invisible. */
export function normaliseQuery(query: string): string {
  return query.trim().toLowerCase();
}

/** R8.5's code, when the failure was an `ApiError`; see `SourceReport.code`. */
function apiCode(err: unknown): ErrorCode | undefined {
  return err instanceof ApiError ? err.code : undefined;
}

/** The report for a kind the route answered and the index took.
 *
 *  Takes `meta`, not the envelope: the two fields it reads are `total` and
 *  `truncated`, and all four payloads carry them. `rows` comes from the caller,
 *  the only place that knows what the index took. */
function sectionReport(kind: SearchKind, rows: number, meta: Meta): SourceReport {
  const { total, truncated } = meta;
  return { kind, state: "indexed", rows, total, truncated };
}

/** A kind the route answered but the index took none of.
 *
 *  The databases and users pages name no cluster of their own, so with no
 *  cluster selected there is no `rollupCluster` to attribute their entries to,
 *  and no navigable target for them — the DTO gap the module header names. The
 *  route's own count still says what was on the far side, so `total` and
 *  `truncated` are real and `rows` is the honest zero the footer reports. */
function notIndexed(kind: SearchKind, reason: string, meta: Meta): SourceReport {
  const { total, truncated } = meta;
  return { kind, state: "not-indexed", rows: 0, total, truncated, reason };
}

/** All four kinds at once, when one request answers none of them.
 *
 *  The single-request shape is what makes this one function: there is no longer
 *  a per-kind failure that is not also a total one, which the old per-fetch
 *  helper guarded. `code` lands on all four reports at once, and when the
 *  refusal was a `ContractError` there is no code to pass at all. */
function allFailed(code: ErrorCode | undefined): readonly SourceReport[] {
  return SEARCH_KINDS.map((kind): SourceReport => ({
    kind,
    state: "failed",
    rows: 0,
    total: 0,
    truncated: false,
    code,
  }));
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

/** Why a kind reads `not-indexed`, in the words the palette shows. */
export const NO_CLUSTER_ATTRIBUTION = "no cluster selected — this row names no cluster of its own";

/** Fetch R10.17's index: the current scope, the term and the abort signal.
 *
 *  One request, four sections. `collectCorpus` used to make four requests and
 *  assemble the same `Corpus` from four routes; the swap this header promised
 *  is the whole of the change.
 *
 *  `cluster` is the caller's current selection, handed in by `App.tsx` from the
 *  same parsed `UrlState` the pages render from — R10.16's single source of
 *  truth. It decides one thing: whether `databases` and `users` can be
 *  attributed to a cluster, and therefore indexed at all.
 *
 *  `query` is folded before it is sent and never defaulted afterwards: the
 *  route's echo when a route answered, the client's own fold when none did.
 *  Nothing downstream re-derives it. */
export async function collectCorpus(
  cfg: ClientConfig,
  cluster: string | null,
  query: string,
  opts: FetchOptions = {},
): Promise<Corpus> {
  // The term, folded: sent as `?q=` and used to rank the index the route returns, so
  // the term the palette searches is the term that was matched rather than the term
  // the caret held.
  const fold = normaliseQuery(query);
  let response: SearchResponse;
  try {
    response = await fetchSearch(cfg, { q: fold }, opts);
  } catch (err) {
    // All four kinds fail together: one request, one refusal, and the echoed term no
    // route can supply. `query` is then the fold the client sent, and each report
    // carries R8.5's code when the refusal was an `ApiError`; `ContractError`, the
    // other refusal the client names, has no code to report.
    return { query: fold, sources: allFailed(apiCode(err)) };
  }
  const scoped = cluster === null ? null : splitClusterId(cluster);
  const corpus: Corpus = {
    query: response.query,
    clusters: response.clusters,
    queries: response.queries,
    // In `SEARCH_KINDS` order, so the footer and the requirement read the same list:
    // `SearchKind`'s docblock already fixes the order and this keeps it.
    sources: [
      sectionReport("cluster", response.clusters.clusters.length, response.clusters.meta),
      scoped === null
        ? notIndexed("database", NO_CLUSTER_ATTRIBUTION, response.databases.meta)
        : sectionReport("database", response.databases.data.length, response.databases.meta),
      scoped === null
        ? notIndexed("user", NO_CLUSTER_ATTRIBUTION, response.users.meta)
        : sectionReport("user", response.users.data.length, response.users.meta),
      sectionReport("query", response.queries.queries.length, response.queries.meta),
    ],
  };
  // The two classes whose DTOs name no cluster. They attach only when there is a
  // cluster to attribute them to, since a row the index cannot place is a row no
  // entry can be built from — see `NO_CLUSTER_ATTRIBUTION`.
  if (scoped !== null) {
    corpus.rollupCluster = `${scoped.namespace}/${scoped.name}`;
    corpus.databases = response.databases;
    corpus.users = response.users;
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
  const q = normaliseQuery(query);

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
