/* The Users page — R10.3's eighth page, R3.7's by-user rollup, served by R8.2's
 * `GET /api/v1/insights/users`.
 *
 * R10.3 (`requirements.md:416`) names the page in its list of fourteen; R3.7
 * (`:312`) is what the page is about — "the by-database / by-user /
 * by-client-address rollups" — and this file is the by-user second of that. The
 * route entry is `routes.ts:252` (`page: "users"`,
 * `requirement: "R10.3 · R3.7 · R8.2"`, `path: "/c/:ns/:name/users"`); its
 * `component:` was `null` until this commit, the same half-pair shape
 * `843986b` was for Tags.
 *
 * ── the field is `userName`, and the page has to be careful about it ────────
 *
 * `api/types.ts:945`'s `UserView` is `LoadColumns` plus `userName` plus
 * `lockWaitMs`. `client.ts:790`'s docblock is the reason this sentence exists at
 * all: *"the param and the row key are `userName`, not `user`… A caller that
 * passes `{ user: "app" }` to this route sends a param the server ignores."* R3.2
 * (`requirements.md` §3) calls the role `rolname` in Postgres and `userName` in
 * the DTO, and `UsersParams` (`client.ts:780`) takes `userName` — so a page that
 * renders `row.user` gets `undefined` rendered as an empty cell, and a page that
 * filters with `{ user: … }` gets an unfiltered answer. Both are silent. This
 * file names the field in its header, uses it in `usersKey` and `cell`, and the
 * suite asserts the rendered identity cell against the fixture's own
 * `userName` values so a rename in either place fails a test.
 *
 * `lockWaitMs` is the field R3.2 withholds per query and grants on the aggregate
 * — the same asymmetry `pages/Databases.tsx:18-23` spells out for its own view,
 * and the reason the column is in `ColumnMenu.DEFAULTS.users`: the per-query
 * table cannot answer "which role waits on locks", this one can. No field on
 * `dto.UserView` carries `omitempty` (`api/envelope.ts:643`'s `parseUserView` is
 * written against that), so there is no missing-field case to render.
 *
 * ── the rest of the page ────────────────────────────────────────────────────
 *
 * The table, the nine load columns and their formatting come from
 * `components/RollupTable.tsx`; the fetch is `useUsersFetch`, inlined for the
 * reason `Databases.tsx:44-55` gives for its own (`web/src/state/` is A4's and
 * there is no `useUsers` to import). No polling: R3.7 and R8.2 name no interval
 * for the rollups, and R10.8's 15 s belongs to Active Queries.
 */

import { useCallback, useEffect, useMemo, useRef, useState, type ReactElement } from "react";

import { fetchUsers, type ClientConfig, type UsersParams } from "../api/client";
import { USER_NOUN } from "../api/envelope";
import { FIXTURE_USERS } from "../api/fixtures";
import type { Envelope, UserView } from "../api/types";
import { buildPath, type PageProps } from "../routes";
import { TIME_RANGES, type TimeRange, type UrlState } from "../state/urlState";
import type { Phase } from "../state/useFleet";
import { formatTimestamp } from "../lib/format";
import type { ColumnDef } from "../components/ColumnMenu";
import { ShortcutHelp, useKeyboardShortcuts } from "../components/KeyboardShortcuts";
import { ExtensionNotInstalled } from "../components/ExtensionNotInstalled";
import {
  StatePanel,
  USERS_COPY,
  copyFor,
  deriveUsersPanelState,
  type FetchPhase,
} from "../components/StatePanel";
import {
  LOAD_COLUMNS,
  RollupTable,
  clusterPairFrom,
  loadCellFor,
  windowFrom,
} from "../components/RollupTable";

/** The page's column set: `UserView`'s ten json tags in the type's own order —
 *  the identity field first, then R3.7's eight rollup fields plus `lockWaitMs`.
 *
 *  `userName` is the one `required` column, and it is spelled `userName` in the
 *  label too, not `User`: the header is the only place a reader of this page
 *  learns the product's word for a role, and `User` would be a third word beside
 *  Postgres's `rolname` and the DTO's `userName`. The other nine are
 *  `LOAD_COLUMNS` verbatim — see `components/RollupTable.tsx:87` and the
 *  byte-identical-label assertion its test makes. */
export const USER_COLUMNS: readonly ColumnDef[] = [
  { key: "userName", label: "User name", required: true },
  ...LOAD_COLUMNS,
];

export type UsersPageProps = PageProps<Envelope<UserView>> & {
  /** R3.1's per-database presence, for the R10.27 screen. Same reasoning as
   *  `Databases.tsx:106-111`: the rollup is computed from the query store, which
   *  is what `pg_stat_statements` feeds, so an empty set is ambiguous, the
   *  envelope does not carry the answer, and the prop defaults to *unknown*. */
  extensionInstalled?: boolean;
};

export function UsersPage(props: UsersPageProps): ReactElement {
  const { state } = props;

  // The params-identity contract (`Fleet.tsx:47-49`): a fresh params object per
  // render is a refetch per render, and `load` calls `setState`, so it is a
  // render loop rather than merely an extra request.
  const params = useMemo(() => usersParamsFrom(state), [state]);
  const { state: data, refresh } = useUsersFetch(props.cfg, params);

  // The prop wins over the fetched payload so R16.7's suite renders a named
  // fixture without a fetch; before the first response lands, the contract
  // fixture is what is on screen. Plain consts, above the early return.
  const resp: Envelope<UserView> = props.fixtureOverride ?? data.users ?? FIXTURE_USERS;
  const phase: FetchPhase = props.fixtureOverride !== undefined ? "ready" : data.phase;

  // R10.25's keyboard layer. One row per user, so the row track is the payload
  // itself. `Enter` has nothing to open: a rollup row is an aggregate with no
  // detail route, and the hook no-ops it.
  const kb = useKeyboardShortcuts({
    rows: resp.data.map((r) => r.userName),
    timeRanges: TIME_RANGES,
    timeRange: state.range,
    onTimeRangeChange: (range) => props.onPatch({ range }),
  });

  // Every hook is above this line; `usersParamsFrom` can return `null` and the
  // early return has to come after them.
  if (params === null) return <NoCluster {...props} />;

  const panel = deriveUsersPanelState({
    phase,
    users: resp,
    error: data.error ?? undefined,
    extensionInstalled: props.extensionInstalled,
  });
  // R10.22's composed wording: the rollup that served 4 of the 5 roles has to
  // name the fifth, which is what `copyFor`'s `source` argument does.
  const bannerCopy = copyFor(panel, { meta: resp.meta, data: resp.data }, USERS_COPY, USER_NOUN);

  // R10.27's first-class screen, then R10.12's named states, then the table —
  // the order `Tags.tsx:250-276` uses and the reason it gives there.
  if (panel === "unavailable") {
    return (
      <div className="page" data-page="users">
        <PageHeader state={state} resp={resp} onPatch={props.onPatch} />
        <ExtensionNotInstalled cluster={params.cluster} />
      </div>
    );
  }

  if (panel === "loading" || panel === "empty" || panel === "error") {
    return (
      <div className="page" data-page="users">
        <PageHeader state={state} resp={resp} onPatch={props.onPatch} />
        <StatePanel state={panel} error={data.error ?? undefined} onAction={refresh} copy={USERS_COPY} />
      </div>
    );
  }

  return (
    <div className="page" data-page="users">
      <PageHeader state={state} resp={resp} onPatch={props.onPatch} />

      {bannerCopy !== null && (
        <div className="banner" role="status">
          <strong>{bannerCopy.title}</strong>
          <span>{bannerCopy.body}</span>
        </div>
      )}

      <RollupTable
        subject="users"
        title="Users"
        noun={USER_NOUN}
        rows={resp.data}
        allColumns={USER_COLUMNS}
        cellFor={cell}
        rowKey={(row) => row.userName}
        caption={`Users reported for ${params.namespace}/${params.cluster}`}
        cursor={kb.cursor}
      />

      {kb.helpOpen && <ShortcutHelp onClose={() => kb.setHelpOpen(false)} />}
    </div>
  );
}

/* ── header ────────────────────────────────────────────────────────────────── */

/** Breadcrumb, title, the R10.21 stamp, and R10.15's range control.
 *
 *  The range is here because `UsersParams` takes `from`/`to` (`client.ts:783`),
 *  so the window is part of what the page asks for, and R10.15's five presets are
 *  the only vocabulary for stating one. Changing it patches the URL, which
 *  re-derives `params`, which refetches. */
function PageHeader({
  state,
  resp,
  onPatch,
}: {
  state: UrlState;
  resp: Envelope<UserView>;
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
          <span>Users</span>
        </p>
        {/* The exact nav label, which `routes.ts:253`'s `title` is and
            `routes.test.tsx:50-67`'s `R10_3_TITLES` asserts. */}
        <h1 className="page-title">Users</h1>
        <p className="page-meta" title={`${resp.meta.generatedAt} UTC`}>
          {/* R10.21: the payload's own `meta.generatedAt`, in the local zone,
              labelled, with the absolute UTC on hover. */}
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

/** The cell a column renders for one user row.
 *
 *  Exported and pure so the formatting rules are assertable without a table. The
 *  identity cell renders `row.userName` — the field named in the header — in a
 *  `trunc` span so a long role name cannot widen the column; the nine load cells
 *  are `RollupTable.loadCellFor`. */
export function cell(row: UserView, key: string): ReactElement | string {
  if (key === "userName") {
    return (
      <span className="trunc" title={row.userName}>
        {row.userName}
      </span>
    );
  }
  return loadCellFor(row, key);
}

/* ── params ────────────────────────────────────────────────────────────────── */

/** URL state → the params `fetchUsers` takes.
 *
 *  `null` when the URL names no cluster or a malformed pair — `clusterPairFrom`'s
 *  rule, and the route is `scope: "cluster"` (`routes.ts:251`), so there is no
 *  fleet-wide form to fall back to.
 *
 *  `userName` is the param this page would most plausibly set and does not:
 *  `UsersParams` (`client.ts:779`) declares the eight uniform params and has no
 *  `userName` field at all — the route has one (`client.ts:771-773`'s spelling note
 *  is about it), the TS type does not, so there is nothing here to map.
 *  `UrlState` has no per-user filter field either, so adding one would be a
 *  URL-scheme change in a page file rather than an R10.16 change in
 *  `state/urlState.ts`. `sort` is unmapped for the
 *  reason `Tags.tsx:581-585` gives — `UrlState`'s `SortKey` names the *fleet*
 *  table's columns and none of them is a user column — and `limit`/`cursor` are
 *  paging, which no page owns yet.
 *
 *  The return type narrows `namespace` and `cluster` to required because the
 *  function always sets both when it returns a value at all. */
export function usersParamsFrom(
  state: UrlState,
  now: Date = new Date(),
): (UsersParams & { namespace: string; cluster: string }) | null {
  const pair = clusterPairFrom(state);
  if (pair === null) return null;
  return { ...pair, ...windowFrom(state, now) };
}

/* ── the fetch ─────────────────────────────────────────────────────────────── */

interface UsersFetchState {
  phase: Phase;
  users: Envelope<UserView> | null;
  error: string | null;
  /** True when a refresh is running over an existing payload (R10.22). */
  refreshing: boolean;
}

export interface UseUsers {
  state: UsersFetchState;
  /** Force a refresh (the error panel's Retry calls it; R16.7's suite calls it). */
  refresh: () => void;
}

/** The subject a `UsersParams` names: the cluster pair, and nothing else. The
 *  window is a query parameter and the subject is the cluster, so changing the
 *  range refetches the same cluster and the rows belonging to that cluster are
 *  the ones worth holding while the new frame is in flight. Exported so the suite
 *  can name the key it is testing. */
export function usersKey(params: UsersParams): string {
  return `${params.namespace ?? ""}/${params.cluster ?? ""}`;
}

/** `fetchUsers` (`client.ts:790`) behind R10.22's refetch envelope.
 *
 *  `useTagsFetch`'s body (`pages/Tags.tsx:641`), inlined for the reason the
 *  header gives. The four rules that make a fetch correct rather than merely
 *  working: abort the previous request and abort on unmount, so a slow response
 *  for the cluster you navigated away from cannot overwrite the one you are on;
 *  R10.22's hold-previous pair, so a failed refresh keeps the last good frame and
 *  shows the banner instead of an error screen; `err instanceof Error ?
 *  err.message : String(err)`, so a `ContractError` surfaces as its own message
 *  instead of as `[object Object]` (the R16.8 bug class); and `params` in `load`'s
 *  dep list, which is why the caller memoises it.
 *
 *  No `pollMs`: see the header. The `refresh` the error panel's Retry calls is the
 *  same `load`, so the button in `USERS_COPY.error` does what it says. */
export function useUsersFetch(cfg: ClientConfig, params: UsersParams | null): UseUsers {
  const [state, setState] = useState<UsersFetchState>({
    phase: "idle",
    users: null,
    error: null,
    refreshing: false,
  });
  const abort = useRef<AbortController | null>(null);
  /** The payload and the subject it belongs to, as one value (R10.22): lets
   *  `load` read the previous frame without putting `state.users` in `load`'s own
   *  dep list, and the `key` half separates "refetch the same cluster with a new
   *  range" (hold the rows) from "navigate to a different cluster" (drop them). */
  const last = useRef<{ key: string | null; users: Envelope<UserView> | null }>({
    key: null,
    users: null,
  });

  const load = useCallback(async () => {
    abort.current?.abort();

    if (params === null) {
      last.current = { key: null, users: null };
      setState({ phase: "idle", users: null, error: null, refreshing: false });
      return;
    }

    const ctrl = new AbortController();
    abort.current = ctrl;
    const key = usersKey(params);
    const held = last.current.key === key ? last.current.users : null;

    setState({
      phase: held === null ? "loading" : "ready",
      users: held,
      error: null,
      refreshing: held !== null,
    });

    try {
      const next = await fetchUsers(cfg, params, { signal: ctrl.signal });
      if (ctrl.signal.aborted) return;
      last.current = { key, users: next };
      setState({ phase: "ready", users: next, error: null, refreshing: false });
    } catch (err) {
      if (ctrl.signal.aborted) return;
      const message = err instanceof Error ? err.message : String(err);
      last.current = { key, users: held };
      setState({
        phase: held === null ? "error" : "ready",
        users: held,
        error: message,
        refreshing: false,
      });
    }
  }, [cfg, params]);

  useEffect(() => {
    void load();
    return () => abort.current?.abort();
    // `load` is the only dep: `state.users` is read inside it through the ref,
    // and including it would re-run the effect on every state change it causes.
  }, [load]);

  return { state, refresh: () => void load() };
}

/* ── a URL that names no cluster ───────────────────────────────────────────── */

function NoCluster({ state, onPatch }: UsersPageProps): ReactElement {
  return (
    <section className="card">
      <div className="card-head">
        <h2 className="card-title">Users</h2>
      </div>
      <p className="card-note">
        {state.cluster === null
          ? "This URL does not name a cluster."
          : `“${state.cluster}” is not a namespace/name pair.`}{" "}
        GET /api/v1/insights/users takes a namespace and a cluster, so there is no
        fleet-wide form of this page to fall back to.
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
