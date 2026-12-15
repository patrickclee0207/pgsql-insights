/* The Client Addresses page — R10.3's tenth-of-fourteen page in `routes.ts`'s
 * order, R3.7's by-client-address rollup, served by R8.2's
 * `GET /api/v1/insights/client-addresses`.
 *
 * The route entry is `routes.ts:274` (`page: "client-addresses"`,
 * `requirement: "R10.3 · R3.7 · R6.4"`, `path: "/c/:ns/:name/client-addresses"`);
 * its `component:` was `null` until this commit, the same half-pair shape
 * `843986b` was for Tags. R10.3 (`requirements.md:416`) names the page; R3.7
 * (`:312`) is what it is about — "the by-database / by-user / by-client-address
 * rollups" — and this file is the by-client-address third of that.
 *
 * ── the requirement that makes this page not-a-table ────────────────────────
 *
 * The route's third requirement id is R6.4, not R8.2, and that is the whole
 * design problem in one character. R6.4 is pooler attribution: on a cluster
 * behind a pooler, the `client_addr` Postgres reports is the *pooler's* address,
 * not the client's, so a naive rollup collapses every connection in the fleet
 * into two or three rows and the page's answer is wrong in a way that looks
 * like a short payload rather than a wrong one.
 *
 * The resolution the spec reaches is a *server* one, and `client.ts:833`'s
 * docblock states the page's half of it in one sentence: the fetcher's job is
 * *"the envelope and nothing else: no address parsing, no CIDR grouping, no
 * `local` special case."* So this page renders `row.clientAddress` exactly as
 * the API returns it — a string — and does not:
 *
 *  - parse it into an address family, or render `::ffff:10.0.0.1` as
 *    `10.0.0.1` (the server's choice to normalise, and R6.4's attribution rules
 *    are where the answer lives);
 *  - group rows by CIDR, which would be a second attribution model in the
 *    client and would disagree with the server's;
 *  - special-case the literal `local` (the string a Unix-socket connection
 *    yields) into a label, because `--pooler-attribution=cloudsql` decides how
 *    that row reads and the page rendering it as `local` is the faithful
 *    rendering.
 *
 * That is why this page has no address-formatting helper: `lib/format.ts` has
 * `formatDurationMs`, `formatNumber`, `formatPercent`, `formatSize`,
 * `formatTimestamp` and no address formatter, and adding one here would be a
 * formatting rule in the one place R6.4 says the page must not have one.
 *
 * `lockWaitMs` is the field R3.2 withholds per query and grants on the aggregate
 * — the asymmetry `pages/Databases.tsx:18-23` spells out — and
 * `dto.ClientAddressView` carries no `omitempty` on any field
 * (`api/envelope.ts:697`'s `parseClientAddressView` is written against that), so
 * every field is present in every response and there is no missing-field case.
 *
 * ── the rest of the page ────────────────────────────────────────────────────
 *
 * The table, the nine load columns and their formatting come from
 * `components/RollupTable.tsx`; the fetch is `useClientAddressesFetch`, inlined
 * for the reason `Databases.tsx:44-55` gives for its own (`web/src/state/` is
 * A4's and there is no `useClientAddresses` to import). No polling: R3.7 and
 * R8.2 name no interval for the rollups, and R10.8's 15 s belongs to Active
 * Queries.
 */

import { useCallback, useEffect, useMemo, useRef, useState, type ReactElement } from "react";

import {
  fetchClientAddresses,
  type ClientAddressesParams,
  type ClientConfig,
} from "../api/client";
import { CLIENT_ADDRESS_NOUN } from "../api/envelope";
import { FIXTURE_CLIENT_ADDRESSES } from "../api/fixtures";
import type { ClientAddressView, Envelope } from "../api/types";
import { buildPath, type PageProps } from "../routes";
import { TIME_RANGES, type TimeRange, type UrlState } from "../state/urlState";
import type { Phase } from "../state/useFleet";
import { formatTimestamp } from "../lib/format";
import type { ColumnDef } from "../components/ColumnMenu";
import { ShortcutHelp, useKeyboardShortcuts } from "../components/KeyboardShortcuts";
import { ExtensionNotInstalled } from "../components/ExtensionNotInstalled";
import {
  CLIENT_ADDRESSES_COPY,
  StatePanel,
  copyFor,
  deriveClientAddressesPanelState,
  type FetchPhase,
} from "../components/StatePanel";
import {
  LOAD_COLUMNS,
  RollupTable,
  clusterPairFrom,
  loadCellFor,
  windowFrom,
} from "../components/RollupTable";

/** The page's column set: `ClientAddressView`'s ten json tags in the type's own
 *  order — the identity field first, then R3.7's eight rollup fields plus
 *  `lockWaitMs`.
 *
 *  `clientAddress` is the one `required` column. The other nine are
 *  `LOAD_COLUMNS` verbatim (`components/RollupTable.tsx:87`), so the four R3.7
 *  tables — Queries, Tags, Databases, Users, this one — name a load column one
 *  way, which is what `RollupTable.test.tsx`'s label-equality assertion holds. */
export const CLIENT_ADDRESS_COLUMNS: readonly ColumnDef[] = [
  { key: "clientAddress", label: "Client address", required: true },
  ...LOAD_COLUMNS,
];

export type ClientAddressesPageProps = PageProps<Envelope<ClientAddressView>> & {
  /** R3.1's per-database presence, for the R10.27 screen. Same reasoning as
   *  `Databases.tsx:106-111`: the rollup is computed from the query store, which
   *  is what `pg_stat_statements` feeds, so an empty set is ambiguous, the
   *  envelope does not carry the answer, and the prop defaults to *unknown*. */
  extensionInstalled?: boolean;
};

export function ClientAddressesPage(props: ClientAddressesPageProps): ReactElement {
  const { state } = props;

  // The params-identity contract (`Fleet.tsx:47-49`): a fresh params object per
  // render is a refetch per render, and `load` calls `setState`, so it is a
  // render loop rather than merely an extra request.
  const params = useMemo(() => clientAddressesParamsFrom(state), [state]);
  const { state: data, refresh } = useClientAddressesFetch(props.cfg, params);

  // The prop wins over the fetched payload so R16.7's suite renders a named
  // fixture without a fetch; before the first response lands, the contract
  // fixture is what is on screen. Plain consts, above the early return.
  const resp: Envelope<ClientAddressView> =
    props.fixtureOverride ?? data.clientAddresses ?? FIXTURE_CLIENT_ADDRESSES;
  const phase: FetchPhase = props.fixtureOverride !== undefined ? "ready" : data.phase;

  // R10.25's keyboard layer. One row per client address, so the row track is the
  // payload itself. `Enter` has nothing to open — an address rollup has no detail
  // route — so the hook no-ops it.
  const kb = useKeyboardShortcuts({
    rows: resp.data.map((r) => r.clientAddress),
    timeRanges: TIME_RANGES,
    timeRange: state.range,
    onTimeRangeChange: (range) => props.onPatch({ range }),
  });

  // Every hook is above this line; `clientAddressesParamsFrom` can return `null`
  // and the early return has to come after them.
  if (params === null) return <NoCluster {...props} />;

  const panel = deriveClientAddressesPanelState({
    phase,
    clientAddresses: resp,
    error: data.error ?? undefined,
    extensionInstalled: props.extensionInstalled,
  });
  // R10.22's composed wording: the rollup that served 2 of the 3 addresses has
  // to name the third, which is what `copyFor`'s `source` argument does.
  const bannerCopy = copyFor(
    panel,
    { meta: resp.meta, data: resp.data },
    CLIENT_ADDRESSES_COPY,
    CLIENT_ADDRESS_NOUN,
  );

  // R10.27's first-class screen, then R10.12's named states, then the table —
  // the order `Tags.tsx:250-276` uses and the reason it gives there.
  if (panel === "unavailable") {
    return (
      <div className="page" data-page="client-addresses">
        <PageHeader state={state} resp={resp} onPatch={props.onPatch} />
        <ExtensionNotInstalled cluster={params.cluster} />
      </div>
    );
  }

  if (panel === "loading" || panel === "empty" || panel === "error") {
    return (
      <div className="page" data-page="client-addresses">
        <PageHeader state={state} resp={resp} onPatch={props.onPatch} />
        <StatePanel
          state={panel}
          error={data.error ?? undefined}
          onAction={refresh}
          copy={CLIENT_ADDRESSES_COPY}
        />
      </div>
    );
  }

  return (
    <div className="page" data-page="client-addresses">
      <PageHeader state={state} resp={resp} onPatch={props.onPatch} />

      {bannerCopy !== null && (
        <div className="banner" role="status">
          <strong>{bannerCopy.title}</strong>
          <span>{bannerCopy.body}</span>
        </div>
      )}

      <RollupTable
        subject="client-addresses"
        title="Client Addresses"
        noun={CLIENT_ADDRESS_NOUN}
        rows={resp.data}
        allColumns={CLIENT_ADDRESS_COLUMNS}
        cellFor={cell}
        rowKey={(row) => row.clientAddress}
        caption={`Client addresses reported for ${params.namespace}/${params.cluster}`}
        cursor={kb.cursor}
      />

      {kb.helpOpen && <ShortcutHelp onClose={() => kb.setHelpOpen(false)} />}
    </div>
  );
}

/* ── header ────────────────────────────────────────────────────────────────── */

/** Breadcrumb, title, the R10.21 stamp, and R10.15's range control.
 *
 *  The range is here because `ClientAddressesParams` takes `from`/`to`
 *  (`client.ts:826`), so the window is part of what the page asks for, and
 *  R10.15's five presets are the only vocabulary for stating one. Changing it
 *  patches the URL, which re-derives `params`, which refetches. */
function PageHeader({
  state,
  resp,
  onPatch,
}: {
  state: UrlState;
  resp: Envelope<ClientAddressView>;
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
          <span>Client Addresses</span>
        </p>
        {/* The exact nav label, which `routes.ts:275`'s `title` is and
            `routes.test.tsx:50-67`'s `R10_3_TITLES` asserts. */}
        <h1 className="page-title">Client Addresses</h1>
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

/** The cell a column renders for one client-address row.
 *
 *  Exported and pure so the formatting rules are assertable without a table. The
 *  identity cell renders `row.clientAddress` with no transformation at all — the
 *  R6.4 rule the header gives: no parsing, no CIDR grouping, no `local` special
 *  case — in a `trunc` span so a long value cannot widen the column. The nine
 *  load cells are `RollupTable.loadCellFor`. */
export function cell(row: ClientAddressView, key: string): ReactElement | string {
  if (key === "clientAddress") {
    return (
      <span className="trunc" title={row.clientAddress}>
        {row.clientAddress}
      </span>
    );
  }
  return loadCellFor(row, key);
}

/* ── params ────────────────────────────────────────────────────────────────── */

/** URL state → the params `fetchClientAddresses` takes.
 *
 *  `null` when the URL names no cluster or a malformed pair — `clusterPairFrom`'s
 *  rule, and the route is `scope: "cluster"` (`routes.ts:271`), so there is no
 *  fleet-wide form to fall back to.
 *
 *  `db` and `sort` are unmapped for the reasons `Databases.tsx:305-313` gives for
 *  its own params (`UrlState` has no per-database filter field and its `SortKey`
 *  names the *fleet* table's columns); `limit`/`cursor` are paging, which no page
 *  owns yet. There is no `clientAddress` param to map either: all three rollup
 *  param types declare the same eight fields (`client.ts:733`, `:779`, `:822`) and
 *  none of them is an address — the address is the row key, not a filter — so the
 *  eight are identical across the family and this page maps two of them.
 *
 *  The return type narrows `namespace` and `cluster` to required because the
 *  function always sets both when it returns a value at all. */
export function clientAddressesParamsFrom(
  state: UrlState,
  now: Date = new Date(),
): (ClientAddressesParams & { namespace: string; cluster: string }) | null {
  const pair = clusterPairFrom(state);
  if (pair === null) return null;
  return { ...pair, ...windowFrom(state, now) };
}

/* ── the fetch ─────────────────────────────────────────────────────────────── */

interface ClientAddressesFetchState {
  phase: Phase;
  clientAddresses: Envelope<ClientAddressView> | null;
  error: string | null;
  /** True when a refresh is running over an existing payload (R10.22). */
  refreshing: boolean;
}

export interface UseClientAddresses {
  state: ClientAddressesFetchState;
  /** Force a refresh (the error panel's Retry calls it; R16.7's suite calls it). */
  refresh: () => void;
}

/** The subject a `ClientAddressesParams` names: the cluster pair, and nothing
 *  else. The window is a query parameter and the subject is the cluster, so
 *  changing the range refetches the same cluster and the rows belonging to that
 *  cluster are the ones worth holding while the new frame is in flight. Exported
 *  so the suite can name the key it is testing. */
export function clientAddressesKey(params: ClientAddressesParams): string {
  return `${params.namespace ?? ""}/${params.cluster ?? ""}`;
}

/** `fetchClientAddresses` (`client.ts:839`) behind R10.22's refetch envelope.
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
 *  same `load`, so the button in `CLIENT_ADDRESSES_COPY.error` does what it says. */
export function useClientAddressesFetch(
  cfg: ClientConfig,
  params: ClientAddressesParams | null,
): UseClientAddresses {
  const [state, setState] = useState<ClientAddressesFetchState>({
    phase: "idle",
    clientAddresses: null,
    error: null,
    refreshing: false,
  });
  const abort = useRef<AbortController | null>(null);
  /** The payload and the subject it belongs to, as one value (R10.22): lets
   *  `load` read the previous frame without putting `state.clientAddresses` in
   *  `load`'s own dep list, and the `key` half separates "refetch the same
   *  cluster with a new range" (hold the rows) from "navigate to a different
   *  cluster" (drop them). */
  const last = useRef<{ key: string | null; clientAddresses: Envelope<ClientAddressView> | null }>(
    { key: null, clientAddresses: null },
  );

  const load = useCallback(async () => {
    abort.current?.abort();

    if (params === null) {
      last.current = { key: null, clientAddresses: null };
      setState({ phase: "idle", clientAddresses: null, error: null, refreshing: false });
      return;
    }

    const ctrl = new AbortController();
    abort.current = ctrl;
    const key = clientAddressesKey(params);
    const held = last.current.key === key ? last.current.clientAddresses : null;

    setState({
      phase: held === null ? "loading" : "ready",
      clientAddresses: held,
      error: null,
      refreshing: held !== null,
    });

    try {
      const next = await fetchClientAddresses(cfg, params, { signal: ctrl.signal });
      if (ctrl.signal.aborted) return;
      last.current = { key, clientAddresses: next };
      setState({ phase: "ready", clientAddresses: next, error: null, refreshing: false });
    } catch (err) {
      if (ctrl.signal.aborted) return;
      const message = err instanceof Error ? err.message : String(err);
      last.current = { key, clientAddresses: held };
      setState({
        phase: held === null ? "error" : "ready",
        clientAddresses: held,
        error: message,
        refreshing: false,
      });
    }
  }, [cfg, params]);

  useEffect(() => {
    void load();
    return () => abort.current?.abort();
    // `load` is the only dep: `state.clientAddresses` is read inside it through
    // the ref, and including it would re-run the effect on every state change it
    // causes.
  }, [load]);

  return { state, refresh: () => void load() };
}

/* ── a URL that names no cluster ───────────────────────────────────────────── */

function NoCluster({ state, onPatch }: ClientAddressesPageProps): ReactElement {
  return (
    <section className="card">
      <div className="card-head">
        <h2 className="card-title">Client Addresses</h2>
      </div>
      <p className="card-note">
        {state.cluster === null
          ? "This URL does not name a cluster."
          : `“${state.cluster}” is not a namespace/name pair.`}{" "}
        GET /api/v1/insights/client-addresses takes a namespace and a cluster, so
        there is no fleet-wide form of this page to fall back to.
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
