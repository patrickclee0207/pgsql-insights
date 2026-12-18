/* The Databases page — R10.3's seventh page, R3.7's by-database rollup, served
 * by R8.2's `GET /api/v1/insights/databases`.
 *
 * R10.3 (`requirements.md:416`) names the page in its list of fourteen; R3.7
 * (`:312`) is what the page is *about* — "the by-database / by-user /
 * by-client-address rollups" — and this file is the by-database third of that.
 * The route entry is `routes.ts:240-250` (`page: "databases"`,
 * `requirement: "R10.3 · R3.7 · R8.2"`, `path: "/c/:ns/:name/databases"`,
 * `inNav: true`); its `component:` was `null` until this commit, which is the
 * same half-pair `99f37f0`/`a5e5be0` were for Active Queries and
 * `843986b` was for Tags — the page file from this slot, the import and the
 * `IMPLEMENTED` entry from theirs.
 *
 * ── what the row is, and the one field that makes it a rollup ───────────────
 *
 * `api/types.ts:946`'s `DatabaseView` is `LoadColumns` plus `database`
 * (`datname`) plus `lockWaitMs`. The eight `LoadColumns` fields are the same
 * eight every R3.7 aggregate carries; `lockWaitMs` is the field R3.2 withholds
 * per query and grants on the aggregate — `dto.QueryView` has no source for it
 * (R3.2's own note, which is why `components/QueryTable.tsx` renders the
 * `n/a (no per-query source, §5)` literal in that cell), while the rollup
 * sources it from `pg_locks` + `pg_stat_activity` at group level.
 *
 * So this page is the shortest answer to "which database waits on locks": the
 * per-query table cannot say it at all, and the by-database rollup can. That
 * asymmetry is the reason the column is in the default set here
 * (`components/ColumnMenu.tsx`'s `DEFAULTS.databases`) and the reason it is not
 * a placeholder on this page: `dto.DatabaseView` carries no `omitempty` on any
 * field (`api/envelope.ts:599`'s `parseDatabaseView` is written against that),
 * so every field is present in every response and there is no
 * missing-field-for-missing-data case to render. The `—` this page can still
 * show is `NULL_VALUE` from a formatter given a value it cannot format, not a
 * stand-in for an absent key.
 *
 * ── why the table is shared and the header is not ───────────────────────────
 *
 * The nine load columns, their formatting, the windowing and the column menu all
 * come from `components/RollupTable.tsx`, which is the shared half of the three
 * dimensions.go pages and states why they share. What cannot be shared is the
 * route to call, the field that identifies a row (`database`, and the
 * `userName`/`clientAddress` pair beside it), and the page's name — so those are
 * the three things this file is made of, three times over across the family.
 *
 * ── the fetch, and why it is inline ─────────────────────────────────────────
 *
 * `web/src/state/` is A4's slot and their half of this pair is routes.ts +
 * routes.test.tsx + dist, so there is no `useDatabases` hook to import and
 * restating one inside `pages/` would be a second copy of a pattern the state
 * layer owns. `useDatabasesFetch` below is `useTagsFetch`'s body
 * (`pages/Tags.tsx:641`) — abort-previous, abort-on-unmount, R10.22's
 * hold-previous-on-error, `Phase` *imported* from `../state/useFleet` rather
 * than restated — written so that extracting it to `state/useDatabases.ts`
 * later is a cut-paste rather than a rewrite. The standing ask on `web/src/api/`
 * is unchanged by this file: `fetchDatabases` exists (`client.ts:745`, A4's
 * `9b1c6fa`), the hook does not.
 *
 * No polling. R10.8 names 15 s for Active Queries and `useQueries.ts:111`
 * defaults to 30 s; R3.7 and R8.2 name no interval at all for the rollups, and a
 * page that picks one is inventing it. The R10.21 stamp is this page's freshness
 * answer.
 */

import { useCallback, useEffect, useMemo, useRef, useState, type ReactElement } from "react";

import { fetchDatabases, type ClientConfig, type DatabasesParams } from "../api/client";
import { DATABASE_NOUN } from "../api/envelope";
import { FIXTURE_DATABASES } from "../api/fixtures";
import type { DatabaseView, Envelope } from "../api/types";
import { buildPath, type PageProps } from "../routes";
import { TIME_RANGES, type TimeRange, type UrlState } from "../state/urlState";
import type { Phase } from "../state/useFleet";
import { formatTimestamp } from "../lib/format";
import type { ColumnDef } from "../components/ColumnMenu";
import { ShortcutHelp, useKeyboardShortcuts } from "../components/KeyboardShortcuts";
import { ExtensionNotInstalled } from "../components/ExtensionNotInstalled";
import {
  DATABASES_COPY,
  StatePanel,
  copyFor,
  deriveDatabasesPanelState,
  type FetchPhase,
} from "../components/StatePanel";
import {
  LOAD_COLUMNS,
  RollupTable,
  clusterPairFrom,
  loadCellFor,
  windowFrom,
} from "../components/RollupTable";

/** The page's column set: `DatabaseView`'s ten json tags, in the order the type
 *  declares them — the identity field first, then R3.7's eight rollup fields
 *  plus `lockWaitMs`.
 *
 *  `database` is the one `required` column: it is the row's identity and the
 *  only cell a reader needs in order to use the row at all. Every other column
 *  is switchable, because R10.20's contract is that the menu lists what the
 *  table can render and the default set is a documented choice, not a limit —
 *  `ColumnMenu.DEFAULTS["databases"]` shows five of the ten and says why. */
export const DATABASE_COLUMNS: readonly ColumnDef[] = [
  { key: "database", label: "Database", required: true },
  ...LOAD_COLUMNS,
];

export type DatabasesPageProps = PageProps<Envelope<DatabaseView>> & {
  /** R3.1's per-database presence, for the R10.27 screen. The rollup is
   *  computed from the query store, which is what `pg_stat_statements` feeds, so
   *  an empty set is ambiguous in the same way the tags page's is; the envelope
   *  does not carry the answer, so it is a prop here exactly as it is one on
   *  `Queries.tsx:45` and `Tags.tsx:177`, with the same default of *unknown*. */
  extensionInstalled?: boolean;
};

export function DatabasesPage(props: DatabasesPageProps): ReactElement {
  const { state } = props;

  // The params-identity contract every page in this tree observes: the hook
  // puts `params` in `load`'s dep list, so a fresh object per render is a
  // refetch per render, and since `load` calls `setState` that is a render
  // loop, not merely an extra request. `Fleet.tsx:47-49` states it; every page
  // since has memoised for the same reason.
  const params = useMemo(() => databasesParamsFrom(state), [state]);
  const { state: data, refresh } = useDatabasesFetch(props.cfg, params);

  // The prop still wins over the fetched payload, so the visual suite renders a
  // named fixture without a fetch; before the first response lands the contract
  // fixture is what is on screen, as on every other page. Plain consts, not
  // hooks, and above the early return with everything else that is not one —
  // the rule `ActiveQueries.tsx:164-169` states.
  const resp: Envelope<DatabaseView> = props.fixtureOverride ?? data.databases ?? FIXTURE_DATABASES;
  const phase: FetchPhase = props.fixtureOverride !== undefined ? "ready" : data.phase;

  // R10.25's keyboard layer. The rollup has one row per database, so the row
  // track is the payload itself. `Enter` has nothing to open — a rollup row is
  // an aggregate with no detail route — so the hook no-ops it.
  const kb = useKeyboardShortcuts({
    rows: resp.data.map((r) => r.database),
    timeRanges: TIME_RANGES,
    timeRange: state.range,
    onTimeRangeChange: (range) => props.onPatch({ range }),
  });

  // Every hook is above this line, because `databasesParamsFrom` can return
  // `null` and the early return below has to come after them — the rule
  // `Fleet.tsx:66-67` states and `QueryDetail.tsx`'s no-such-query frame follows.
  if (params === null) return <NoCluster {...props} />;

  const panel = deriveDatabasesPanelState({
    phase,
    databases: resp,
    error: data.error ?? undefined,
    extensionInstalled: props.extensionInstalled,
  });
  // R10.22's wording is composed from the payload rather than written here: the
  // rollup that served 5 of the 6 databases has to name the sixth, which is what
  // `copyFor`'s `source` argument does and a fixed sentence cannot.
  const bannerCopy = copyFor(panel, { meta: resp.meta, data: resp.data }, DATABASES_COPY, DATABASE_NOUN);

  // R10.27's first-class screen, then R10.12's named states, then the table —
  // the same order `Tags.tsx:250-276` uses, and for the same stated reason: the
  // not-installed case is a designed screen with the flow and the CLI line on
  // it, and an empty table with a tooltip is what R10.27 rules out.
  if (panel === "unavailable") {
    return (
      <div className="page" data-page="databases">
        <PageHeader state={state} resp={resp} onPatch={props.onPatch} />
        <ExtensionNotInstalled cluster={params.cluster} />
      </div>
    );
  }

  if (panel === "loading" || panel === "empty" || panel === "error") {
    return (
      <div className="page" data-page="databases">
        <PageHeader state={state} resp={resp} onPatch={props.onPatch} />
        <StatePanel
          state={panel}
          error={data.error ?? undefined}
          onAction={refresh}
          copy={DATABASES_COPY}
        />
      </div>
    );
  }

  return (
    <div className="page" data-page="databases">
      <PageHeader state={state} resp={resp} onPatch={props.onPatch} />

      {bannerCopy !== null && (
        <div className="banner" role="status">
          <strong>{bannerCopy.title}</strong>
          <span>{bannerCopy.body}</span>
        </div>
      )}

      <RollupTable
        subject="databases"
        title="Databases"
        noun={DATABASE_NOUN}
        rows={resp.data}
        allColumns={DATABASE_COLUMNS}
        cellFor={cell}
        rowKey={(row) => row.database}
        caption={`Databases reported for ${params.namespace}/${params.cluster}`}
        cursor={kb.cursor}
      />

      {kb.helpOpen && <ShortcutHelp onClose={() => kb.setHelpOpen(false)} />}
    </div>
  );
}

/* ── header ────────────────────────────────────────────────────────────────── */

/** Breadcrumb, title, the R10.21 stamp, and R10.15's range control.
 *
 *  The range is here because the route takes it: `DatabasesParams` has
 *  `from`/`to` (`client.ts:738`), so the window is part of what the page asks
 *  for, and R10.15's five presets are the only vocabulary for stating one.
 *  Changing it patches the URL, which re-derives `params`, which refetches — the
 *  same chain `Tags.tsx:363`'s header drives. */
function PageHeader({
  state,
  resp,
  onPatch,
}: {
  state: UrlState;
  resp: Envelope<DatabaseView>;
  onPatch: (p: Partial<UrlState>) => void;
}): ReactElement {
  return (
    <header className="page-head">
      <div>
        <p className="breadcrumb">
          <a className="cluster-link" href="/">
            Fleet
          </a>
          <span aria-hidden> / </span>
          {state.cluster !== null && (
            <>
              <a className="cluster-link" href={buildPath("cluster", state.cluster, null)}>
                {state.cluster}
              </a>
              <span aria-hidden> / </span>
            </>
          )}
          <span>Databases</span>
        </p>
        {/* The exact nav label, which `routes.ts:242`'s `title` is and
            `routes.test.tsx:50-67`'s `R10_3_TITLES` asserts. */}
        <h1 className="page-title">Databases</h1>
        <p className="page-meta" title={`${resp.meta.generatedAt} UTC`}>
          {/* R10.21: the stamp is the payload's own `meta.generatedAt`, rendered
              in the local zone and labelled, with the absolute UTC on hover. */}
          Data as of {formatTimestamp(resp.meta.generatedAt)}
        </p>
      </div>
      <div className="page-actions">
        <label className="field">
          <span className="field-label">Range</span>
          <select
            value={state.range}
            onChange={(e) => onPatch({ range: e.target.value as TimeRange })}
          >
            {TIME_RANGES.map((r) => (
              <option key={r} value={r}>
                {r}
              </option>
            ))}
          </select>
        </label>
      </div>
    </header>
  );
}

/** The cell a column renders for one database row.
 *
 *  Exported and pure for the same reason `RollupTable` exports `loadCellFor`:
 *  the formatting rules are then assertable without a table. The identity cell
 *  is this page's own — a plain left-aligned name, `trunc`-bounded so a long
 *  `datname` cannot widen the column — and the nine load cells are the shared
 *  ones. */
export function cell(row: DatabaseView, key: string): ReactElement | string {
  if (key === "database") {
    return (
      <span className="trunc" title={row.database}>
        {row.database}
      </span>
    );
  }
  return loadCellFor(row, key);
}

/* ── params ────────────────────────────────────────────────────────────────── */

/** URL state → the params `fetchDatabases` takes.
 *
 *  `null` when the URL names no cluster or a malformed pair — the rule
 *  `clusterPairFrom` carries and the reason `Tags.tsx:565-574` gives for it:
 *  this route is `scope: "cluster"` (`routes.ts:241`) and `DatabasesParams`
 *  takes a pair, so there is no fleet-wide form of this page to fall back to.
 *
 *  `db` is the param that reads oddly on a by-database rollup — filtering a
 *  group-by-database list by database — and it is on the route because R8.4's
 *  param list is uniform across every list route (`client.ts:728-730` says so
 *  about this exact oddity). The page does not set it: `UrlState` has no
 *  per-database filter field, and inventing one here would be a URL-scheme
 *  change in a page file rather than an R10.16 change in `state/urlState.ts`.
 *  `sort` is unmapped for the reason `Tags.tsx:581-585` gives — `UrlState`'s
 *  `SortKey` names the *fleet* table's columns and none of them is a database
 *  column — and `limit`/`cursor` are paging, which no page owns yet.
 *
 *  The return type narrows `namespace` and `cluster` from optional to required
 *  because the function always sets both when it returns a value at all, and it
 *  stays assignable to `DatabasesParams` everywhere one is wanted. */
export function databasesParamsFrom(
  state: UrlState,
  now: Date = new Date(),
): (DatabasesParams & { namespace: string; cluster: string }) | null {
  const pair = clusterPairFrom(state);
  if (pair === null) return null;
  return { ...pair, ...windowFrom(state, now) };
}

/* ── the fetch ─────────────────────────────────────────────────────────────── */

interface DatabasesFetchState {
  phase: Phase;
  databases: Envelope<DatabaseView> | null;
  error: string | null;
  /** True when a refresh is running over an existing payload (R10.22). */
  refreshing: boolean;
}

export interface UseDatabases {
  state: DatabasesFetchState;
  /** Force a refresh (the error panel's Retry calls it; R16.7's suite calls it). */
  refresh: () => void;
}

/** The subject a `DatabasesParams` names: the cluster pair, and nothing else.
 *
 *  `tagsKey` (`Tags.tsx:646`) in another vocabulary — the pair, not the window —
 *  because the window is a query parameter and the subject is the cluster:
 *  changing the range refetches the same cluster, and the rows that belong to
 *  that cluster are the ones worth holding while the new frame is in flight.
 *  Exported so the suite can name the key it is testing. */
export function databasesKey(params: DatabasesParams): string {
  return `${params.namespace ?? ""}/${params.cluster ?? ""}`;
}

/** `fetchDatabases` (`client.ts:751`) behind R10.22's refetch envelope.
 *
 *  `useTagsFetch`'s body, inlined for the reason the header gives. Four rules
 *  carry across verbatim, and they are the four that make a fetch correct rather
 *  than merely working:
 *    - abort the previous request when a new one starts, and abort on unmount,
 *      so a slow response for the cluster you navigated away from cannot
 *      overwrite the one you are on;
 *    - R10.22's hold-previous pair — a failed refresh keeps the last good frame
 *      and shows the banner instead of replacing it with an error screen
 *      (`phase: held === null ? "error" : "ready"`);
 *    - `err instanceof Error ? err.message : String(err)`, so a
 *      `ContractError` surfaces as its own message instead of as
 *      `[object Object]` swallowed into a blank table (the R16.8 bug class);
 *    - `params` in `load`'s dep list, which is why the caller memoises it.
 *
 *  No `pollMs`: see the header. The `refresh` the error panel's Retry calls is
 *  the same `load`, so the button in `DATABASES_COPY.error` does what it says. */
export function useDatabasesFetch(cfg: ClientConfig, params: DatabasesParams | null): UseDatabases {
  const [state, setState] = useState<DatabasesFetchState>({
    phase: "idle",
    databases: null,
    error: null,
    refreshing: false,
  });
  const abort = useRef<AbortController | null>(null);
  /** The payload and the subject it belongs to, as one value (R10.22). Two jobs,
   *  one ref: it lets `load` read the previous frame without putting
   *  `state.databases` in `load`'s own dep list, and the `key` half is what
   *  separates "refetch the same cluster with a new range" (hold the rows) from
   *  "navigate to a different cluster" (drop them). `Tags.tsx:677-694` gives the
   *  full argument; it is the same argument here. */
  const last = useRef<{ key: string | null; databases: Envelope<DatabaseView> | null }>({
    key: null,
    databases: null,
  });

  const load = useCallback(async () => {
    abort.current?.abort();

    if (params === null) {
      last.current = { key: null, databases: null };
      setState({ phase: "idle", databases: null, error: null, refreshing: false });
      return;
    }

    const ctrl = new AbortController();
    abort.current = ctrl;
    const key = databasesKey(params);
    const held = last.current.key === key ? last.current.databases : null;

    setState({
      phase: held === null ? "loading" : "ready",
      databases: held,
      error: null,
      refreshing: held !== null,
    });

    try {
      const next = await fetchDatabases(cfg, params, { signal: ctrl.signal });
      if (ctrl.signal.aborted) return;
      last.current = { key, databases: next };
      setState({ phase: "ready", databases: next, error: null, refreshing: false });
    } catch (err) {
      if (ctrl.signal.aborted) return;
      const message = err instanceof Error ? err.message : String(err);
      last.current = { key, databases: held };
      setState({
        phase: held === null ? "error" : "ready",
        databases: held,
        error: message,
        refreshing: false,
      });
    }
  }, [cfg, params]);

  useEffect(() => {
    void load();
    return () => abort.current?.abort();
    // `load` is the only dep, exactly as in the template: `state.databases` is
    // read inside `load` through the ref, and including it in the dep list would
    // re-run the effect on every state change it causes.
  }, [load]);

  return { state, refresh: () => void load() };
}

/* ── a URL that names no cluster ───────────────────────────────────────────── */

function NoCluster({ state, onPatch }: DatabasesPageProps): ReactElement {
  return (
    <section className="card">
      <div className="card-head">
        <h2 className="card-title">Databases</h2>
      </div>
      <p className="card-note">
        {state.cluster === null
          ? "This URL does not name a cluster."
          : `“${state.cluster}” is not a namespace/name pair.`}{" "}
        GET /api/v1/insights/databases takes a namespace and a cluster, so there
        is no fleet-wide form of this page to fall back to.
      </p>
      <button
        type="button"
        className="btn"
        onClick={() => onPatch({ page: "fleet", cluster: null })}
      >
        Back to Fleet
      </button>
    </section>
  );
}
