/* The Poolers page — R10.11's twelfth-of-fourteen page in `routes.ts`'s order,
 * and the only page in the app that reads two routes to satisfy one requirement.
 *
 * The route entry is `web/src/routes.ts:310` (`page: "poolers"`, `requirement:
 * "R10.11"`, `path: "/c/:ns/:name/poolers"`); its `component:` was `null` until
 * this commit. R10.11 (`../../../requirements.md:208`) is one sentence and it names two
 * surfaces: "pool utilisation and stats charts per pooler with the R6.5 config
 * panel beside them." The charts are R6.1–R6.3's metrics; the panel is R6.5's
 * configuration. Neither one lives in the route the entry names.
 *
 * ── two payloads, because the requirement spans two routes ──────────────────
 *
 * `web/src/routes.ts:313`'s `endpoint` is `GET /api/v1/poolers/{ns}/{name}`, and that
 * route answers with `PoolerView` — identity, `spec.pgbouncer.parameters`, pods,
 * `metricsURL`. That is R6.5's panel and nothing else. The DTO carries no
 * numbers, which `../api/fixtures.ts:347-356` documents as R6.2's shape rather than a
 * fixture gap ("the metrics surface's pool identity cannot be derived from the
 * payload the Poolers page renders"), and the ruling at
 * `../../../internal/api/poolers.go:25-26` routes R6.1–R6.3 through the metrics surface
 * instead of through the DTO.
 *
 * So the page reads a second route: R8.3's `/metrics/system`, whose
 * `x-promql-catalogue` lists the nine pgbouncer families R6.1/R6.2/R6.3 name
 * (`d72e464:api/openapi.yaml:1320-1323` and `d72e464:api/openapi.yaml:1334-1338`).
 * `../api/client.ts:922`'s docblock says so outright — "This is the route the Poolers
 * page (R10.11) reads its charts from" — and `fetchPoolers:593` is the
 * one-fetcher-per-route half of R10.1. The two payloads meet only on
 * namespace/cluster/pooler, which is why `seriesFor` matches on those labels and
 * why the fixture's `POOLER_LABELS` (`../api/fixtures.ts:406`) exists at all.
 *
 * One metrics request, not nine. `POOLER_METRICS_QUERY` is a single PromQL
 * selector with a regex `__name__` matcher over the nine families, so the page
 * asks once per render rather than once per chart: the route takes one `query`
 * param (`d72e464:api/openapi.yaml:1237`), and a nine-request fan-out would be nine
 * requests to answer one sentence of the requirement.
 *
 * ── the charts, and the dataviz rules that shape them ───────────────────────
 *
 * Nine framed `Sparkline`s per pooler, stacked in a column — the small-multiple
 * answer the skill gives for a payload of measures that do not share a unit, and
 * the same one `../components/QueryLoadChart.tsx:170` reaches for its four R9.5
 * metrics. One axis per frame, never a dual axis: `cl_waiting` (a count),
 * `client_server_ratio` (a dimensionless ratio), `saturation` (a boolean pair)
 * and `sv_active` (a count) would be four measures on one y-scale if they shared
 * a chart, which is the #1 mistake the skill's anti-patterns list names.
 *
 * Colour is `--series-1` through the one `.spark-line` rule, for the reason
 * `../components/QueryLoadChart.tsx:47-56` gives at length: in a small multiple the entity is
 * the frame, the figcaption already names it in words, and a legend is forbidden
 * on a one-series plot. Status colours stay reserved. Each frame's values get
 * `formatValue` from `POOLER_CHARTS` — counts through `formatNumber`, the ratio
 * at two digits, bytes through `formatSize`, `wait_time` through
 * `formatDurationMs` (the family is in microseconds, the formatter takes ms), and
 * `saturation` through a yes/no formatter because plotting a boolean as a
 * 0/1 line and labelling it "0" would be a chart that lies about its own units.
 *
 * ── the rest of the page ────────────────────────────────────────────────────
 *
 * The fetch is `usePoolersFetch`, inlined for the reason `Databases.tsx:44-55`
 * gives for its own (`web/src/state/` has no `usePoolers` to import). No
 * polling: R10.11 names no interval and R10.8's 15 s belongs to Active Queries.
 * The R6.5 panel is `PoolerConfigPanel` below — R6.5's five named fields plus
 * the identity fields, and nothing derived, because R6.2's pool sizing reads the
 * parameters verbatim and a computed "max clients per server" would be a second
 * model of the same number.
 */

import { useCallback, useEffect, useMemo, useRef, useState, type ReactElement } from "react";

import {
  fetchMetricsSystem,
  fetchPoolers,
  type ClientConfig,
  type MetricsQueryParams,
  type PoolersParams,
} from "../api/client";
import { POOLER_NOUN } from "../api/envelope";
import { FIXTURE_POOLERS } from "../api/fixtures";
import type {
  Envelope,
  PoolerView,
  PromQLQueryResponse,
  PromQLSeries,
  SamplePair,
} from "../api/types";
import { buildPath, type PageProps } from "../routes";
import { TIME_RANGES, type TimeRange, type UrlState } from "../state/urlState";
import type { Phase } from "../state/useFleet";
import {
  NULL_VALUE,
  formatDurationMs,
  formatNumber,
  formatSize,
  formatTimestamp,
} from "../lib/format";
import { ShortcutHelp, useKeyboardShortcuts } from "../components/KeyboardShortcuts";
import {
  POOLER_COPY,
  StatePanel,
  copyFor,
  derivePoolersPanelState,
  type FetchPhase,
} from "../components/StatePanel";
import { clusterPairFrom, windowFrom } from "../components/RollupTable";
import { Sparkline, axisTimeLabel } from "../components/Sparkline";

/* ── the chart set ─────────────────────────────────────────────────────────── */

/** One framed chart: the metric family it plots, the title it wears, and the
 *  formatter its values get. */
interface PoolerChart {
  /** The catalogue family, as it appears in the series' `__name__` label. */
  metric: string;
  /** The human title in the figcaption. The metric name rides beside it, the
   *  way `../components/QueryLoadChart.tsx:203-206` puts both in every frame head. */
  label: string;
  /** R10.19's formatter for this family's unit. Required by `Sparkline`'s
   *  framed variant, and the reason the array carries one per entry rather than
   *  letting the chart guess: `formatSize` on a count is a wrong answer that
   *  looks right. */
  format: (v: number) => string;
}

/** The nine charts R10.11 asks for, in the order the route's own catalogue lists
 *  the families.
 *
 *  The order is not a choice. `d72e464:api/openapi.yaml:1320-1323` publishes the four
 *  `pgbouncer_pools_*` families and `d72e464:api/openapi.yaml:1334-1338` the five
 *  `pgbouncer_stats_total_*` ones — R6.2's utilisation set then R6.3's
 *  throughput set — and `../api/fixtures.ts:391-406` builds `FIXTURE_METRICS_SYSTEM`
 *  from the same two lists in the same order, so the chart set, the catalogue and
 *  the fixture are one inventory written down three ways and checkable against
 *  each other. */
export const POOLER_CHARTS: readonly PoolerChart[] = [
  {
    metric: "pgsi_pgbouncer_pools_cl_waiting",
    label: "Clients waiting",
    format: (v) => formatNumber(v),
  },
  {
    metric: "pgsi_pgbouncer_pools_client_server_ratio",
    label: "Client/server ratio",
    // Two digits: the ratio's own precision is what makes 4.10 distinguishable
    // from 4.1, and `formatNumber`'s default of zero would collapse the series.
    format: (v) => formatNumber(v, 2),
  },
  {
    metric: "pgsi_pgbouncer_pools_saturation",
    label: "Saturated",
    // R6.2's headline is a boolean (`min_over_time(cl_waiting[5m]) > 0`), so the
    // value is 0 or 1 and the honest label is the word, not the digit.
    format: (v) => (v >= 1 ? "yes" : "no"),
  },
  {
    metric: "pgsi_pgbouncer_pools_sv_active",
    label: "Server connections active",
    format: (v) => formatNumber(v),
  },
  {
    metric: "pgsi_pgbouncer_stats_total_query_count",
    label: "Queries",
    format: (v) => formatNumber(v),
  },
  {
    metric: "pgsi_pgbouncer_stats_total_received",
    label: "Bytes received",
    format: (v) => formatSize(v),
  },
  {
    metric: "pgsi_pgbouncer_stats_total_sent",
    label: "Bytes sent",
    format: (v) => formatSize(v),
  },
  {
    metric: "pgsi_pgbouncer_stats_total_wait_time",
    label: "Wait time",
    // The family is in microseconds (`testdata/cnpg-metrics/ai-api-gateway__rev-proxy-pg-pooler-86b4bdd84d-n9vlv__9127.txt:211`);
    // the formatter takes ms, so the chart divides rather than multiplies.
    format: (v) => formatDurationMs(v / 1000),
  },
  {
    metric: "pgsi_pgbouncer_stats_total_xact_count",
    label: "Transactions",
    format: (v) => formatNumber(v),
  },
];

/** The one PromQL string the page sends to `/metrics/system`.
 *
 *  Derived from `POOLER_CHARTS` so the chart set and the query cannot disagree:
 *  adding a tenth chart adds a tenth family to the selector in the same edit.
 *  `{__name__=~"a|b"}` is the form Prometheus accepts for a set of families
 *  without naming one, which is what lets nine charts be one request. */
export const POOLER_METRICS_QUERY: string = `{__name__=~"${POOLER_CHARTS.map(
  (c) => c.metric,
).join("|")}"}[^:]*`;

/** The series list inside a `PromQLQueryResponse`, or `[]`.
 *
 *  Three layers of "maybe there is no result here" collapse into one function so
 *  `seriesFor` and the Alerts page read the same rule instead of each writing
 *  their own: `promqlResult` is nullable (`../api/types.ts:1186-1192` — null
 *  means "not an answer", and the empty case is `result: []`), and `result`
 *  itself is `PromQLSeries[] | number | string` (`../api/types.ts:1213`) because
 *  OpenAPI 3.0 cannot tie a property's type to a sibling's value
 *  (`0cced62:api/openapi.yaml:4081-4086`). A `scalar` or `string` answer has no
 *  series to plot, which is what `Array.isArray` decides here — not a type
 *  workaround. */
export function seriesOf(
  metrics: PromQLQueryResponse | null | undefined,
): readonly PromQLSeries[] {
  const result = metrics?.promqlResult?.result;
  return Array.isArray(result) ? result : [];
}

/** The samples a chart should plot for one pooler, out of a multi-family
 *  response.
 *
 *  Exported and pure because this is the function the requirement's correctness
 *  rests on: R10.11 says "per pooler", and the response is a flat list of series
 *  whose only tie to the payload's rows is the `pooler` label. The four arms, in
 *  order:
 *
 *  1. the family *and* this pooler's name — the normal answer;
 *  2. the family, any pooler — a response scoped to one pooler by `parent`
 *     still labels its series, and a pooler renamed in the DTO but not yet in
 *     Prometheus should draw the line rather than draw nothing;
 *  3. a lone series with no `__name__` — the published example's shape
 *     (`d72e464:api/openapi.yaml:1258-1262` and
 *     `d72e464:api/openapi.yaml:1378-1383` both omit the label, as
 *     `../api/fixtures.ts:369-374` notes), which a response with exactly one
 *     series can be;
 *  4. nothing — an empty array, which the caller renders as the empty line
 *     rather than as a zero.
 *
 *  Arm 3 is gated on `all.length === 1` on purpose: with several series and no
 *  `__name__` there is no way to tell which chart a series belongs to, and
 *  drawing one line in nine frames is nine wrong charts. The series list itself
 *  comes from `seriesOf` above, which is the one place the response's nullable
 *  and polymorphic result types are resolved. */
export function seriesFor(
  metrics: PromQLQueryResponse | null | undefined,
  chart: PoolerChart,
  pooler: PoolerView,
): readonly SamplePair[] {
  const all = seriesOf(metrics);
  const samplesOf = (series: PromQLSeries): readonly SamplePair[] =>
    series.values ?? (series.value === undefined ? [] : [series.value]);

  // `noUncheckedIndexedAccess` makes `all[0]` a `| undefined` even after the
  // length check, so the lone series is bound once and checked once.
  const only = all.length === 1 ? all[0] : undefined;
  if (only !== undefined && only.metric.__name__ === undefined) return samplesOf(only);

  const forMetric = all.filter((s) => s.metric.__name__ === chart.metric);
  const forPooler = forMetric.filter((s) => s.metric.pooler === pooler.name);
  const match = forPooler[0] ?? forMetric[0];
  return match === undefined ? [] : samplesOf(match);
}

/** The tooltip x labels for a sample list: R10.21's full timestamps. */
function sampleXLabels(pairs: readonly SamplePair[]): string[] {
  return pairs.map((p) => formatTimestamp(new Date(p[0] * 1000).toISOString()));
}

/** The same samples in `Sparkline`'s short axis form, so the axis stops
 *  overlapping itself while the tooltip keeps the full string. */
function sampleAxisLabels(pairs: readonly SamplePair[]): string[] {
  return pairs.map((p) => axisTimeLabel(new Date(p[0] * 1000).toISOString()));
}

/* ── the page ──────────────────────────────────────────────────────────────── */

export type PoolersPageProps = PageProps<Envelope<PoolerView>> & {
  /** The pgbouncer series payload, for the visual suite and for a test that
   *  wants charts without a second fetch.
   *
   *  `PageProps.fixtureOverride` is typed to the route the entry names —
   *  `Envelope<PoolerView>` — and there is no slot in it for the second
   *  payload's type, so this is an extra prop the way
   *  `ClientAddresses.tsx:103-108`'s `extensionInstalled` is one: a page whose
   *  requirement spans two routes needs two overrides, and widening `PageProps`
   *  to a union of payloads is the shared-file edit `docs/agents.md` §5 rule 1
   *  exists to stop. */
  metricsOverride?: PromQLQueryResponse;
};

export function PoolersPage(props: PoolersPageProps): ReactElement {
  const { state } = props;

  // The params-identity contract (`Fleet.tsx:47-49`): a fresh params object per
  // render is a refetch per render. One memo feeds both fetches — the hook
  // derives the metrics params from it (`poolerMetricsParamsFrom`), so there is
  // exactly one object whose identity decides when the page refetches.
  const params = useMemo(() => poolersParamsFrom(state), [state]);
  const { state: data, refresh } = usePoolersFetch(props.cfg, params);

  // The prop wins over the fetched payload so R16.7's suite renders a named
  // fixture without a fetch; before the first response lands, the contract
  // fixture is what is on screen. Plain consts, above the early return.
  const resp: Envelope<PoolerView> = props.fixtureOverride ?? data.poolers ?? FIXTURE_POOLERS;
  const phase: FetchPhase = props.fixtureOverride !== undefined ? "ready" : data.phase;
  const metrics: PromQLQueryResponse | null = props.metricsOverride ?? data.metrics;

  // R10.25's keyboard layer. One row per pooler, so the row track is the pooler
  // list. `Enter` has nothing to open — a pooler has no detail route — so the
  // hook no-ops it, as it does on the rollup pages.
  const kb = useKeyboardShortcuts({
    rows: resp.data.map((pooler) => pooler.name),
    timeRanges: TIME_RANGES,
    timeRange: state.range,
    onTimeRangeChange: (range) => props.onPatch({ range }),
  });

  // Every hook is above this line; `poolersParamsFrom` can return `null` and the
  // early return has to come after them.
  if (params === null) return <NoCluster {...props} />;

  const panel = derivePoolersPanelState({
    phase,
    poolers: resp,
    error: data.error ?? undefined,
  });
  // R10.22's composed wording: the page that served 2 of the 3 poolers has to
  // name the third, which is what `copyFor`'s `source` argument does — and here
  // the noun is the one `envelope.ts`'s `POOLER_NOUN` exists to supply.
  const bannerCopy = copyFor(panel, { meta: resp.meta, data: resp.data }, POOLER_COPY, POOLER_NOUN);

  // R10.11's charts need a metrics source; without one there is nothing to put
  // the config panel beside, so the panel's own screen replaces the content
  // block. `POOLER_COPY.unavailable` is written to be read on its own.
  if (panel === "unavailable") {
    return (
      <div className="page" data-page="poolers">
        <PageHeader state={state} resp={resp} onPatch={props.onPatch} />
        <StatePanel state="unavailable" copy={POOLER_COPY} />
      </div>
    );
  }

  if (panel === "loading" || panel === "empty" || panel === "error") {
    return (
      <div className="page" data-page="poolers">
        <PageHeader state={state} resp={resp} onPatch={props.onPatch} />
        <StatePanel
          state={panel}
          error={data.error ?? undefined}
          onAction={refresh}
          copy={POOLER_COPY}
        />
      </div>
    );
  }

  return (
    <div className="page" data-page="poolers">
      <PageHeader state={state} resp={resp} onPatch={props.onPatch} />

      {bannerCopy !== null && (
        <div className="banner" role="status">
          <strong>{bannerCopy.title}</strong>
          <span>{bannerCopy.body}</span>
        </div>
      )}

      {/* R10.11's layout, one block per pooler: the charts and R6.5's panel
          side by side, so "beside them" is the layout and not a caption. */}
      {resp.data.map((pooler) => (
        <PoolerSection
          key={`${pooler.namespace}/${pooler.cluster ?? ""}/${pooler.name}`}
          pooler={pooler}
          metrics={metrics}
        />
      ))}

      {kb.helpOpen && <ShortcutHelp onClose={() => kb.setHelpOpen(false)} />}
    </div>
  );
}

/* ── one pooler: charts beside configuration ───────────────────────────────── */

/** R10.11's per-pooler block: the nine charts, and R6.5's configuration beside
 *  them. */
function PoolerSection({
  pooler,
  metrics,
}: {
  pooler: PoolerView;
  metrics: PromQLQueryResponse | null;
}): ReactElement {
  return (
    <section className="pooler-card" data-pooler={pooler.name}>
      <div className="card-head">
        <h2 className="card-title">{pooler.name}</h2>
        <div className="card-actions">
          <span className="card-meta num">
            {formatNumber(pooler.readyInstances)}/{formatNumber(pooler.instances)} ready
          </span>
        </div>
      </div>

      <div className="pooler-layout">
        <div className="pooler-charts">
          {POOLER_CHARTS.map((chart) => {
            const pairs = seriesFor(metrics, chart, pooler);
            return (
              <figure className="small-multiple" key={chart.metric}>
                <figcaption className="small-multiple-head">
                  <span className="small-multiple-title">{chart.label}</span>
                  <span className="small-multiple-metric">{chart.metric}</span>
                </figcaption>
                {pairs.length === 0 ? (
                  /* R10.13: an explanation, never a blank box — the frame is
                     still drawn and named, because the chart set is the
                     requirement's inventory and a missing family has to be
                     accounted for rather than silently dropped. */
                  <p className="chart-empty" data-testid={`chart-empty-${chart.metric}`}>
                    No series for this family from GET /api/v1/metrics/system.
                  </p>
                ) : (
                  <Sparkline
                    values={pairs.map((p) => Number(p[1]))}
                    framed
                    formatValue={chart.format}
                    xLabels={sampleXLabels(pairs)}
                    xAxisLabels={sampleAxisLabels(pairs)}
                    label={`${pooler.name} ${chart.label}`}
                  />
                )}
              </figure>
            );
          })}
        </div>

        <PoolerConfigPanel pooler={pooler} />
      </div>
    </section>
  );
}

/** R6.5's pooler configuration panel.
 *
 *  R6.5 names five fields — pool mode, pooler type, `default_pool_size`,
 *  `max_client_conn`, `min_pool_size` — and this renders exactly those five plus
 *  the identity fields the header shows, with `NULL_VALUE` for the optionals the
 *  DTO omits (`PoolerView.type`, `poolMode` and `parameters` are all optional,
 *  `web/src/api/types.ts:325-340`). Nothing is computed: a "max clients per server" row
 *  would be this page's opinion about two numbers the pooler itself states.
 *
 *  It is a `<dl>` in the shared `.rl-grid` (`web/src/styles/base.css:1494`) because that is the
 *  app's one label/value grid and a second one would be the `.kv-grid` fold
 *  candidate `web/src/styles/base.css:1518-1523` already lists. */
export function PoolerConfigPanel({ pooler }: { pooler: PoolerView }): ReactElement {
  const parameters = pooler.parameters ?? {};
  const rows: readonly [string, string][] = [
    ["Pool mode", pooler.poolMode ?? NULL_VALUE],
    ["Type", pooler.type ?? NULL_VALUE],
    ["default_pool_size", parameters.default_pool_size ?? NULL_VALUE],
    ["max_client_conn", parameters.max_client_conn ?? NULL_VALUE],
    ["min_pool_size", parameters.min_pool_size ?? NULL_VALUE],
    ["Namespace", pooler.namespace],
    ["Cluster", pooler.cluster ?? NULL_VALUE],
    ["Service", pooler.service ?? NULL_VALUE],
    ["Image", pooler.image ?? NULL_VALUE],
    ["Metrics URL", pooler.metricsURL ?? NULL_VALUE],
  ];

  return (
    <aside className="pooler-config" data-panel="config">
      <div className="card-head">
        <h3 className="card-title">Configuration</h3>
      </div>
      <dl className="rl-grid">
        {rows.map(([label, value]) => (
          <FragmentRow key={label} label={label} value={value} />
        ))}
      </dl>
    </aside>
  );
}

/** One `<dt>`/`<dd>` pair, split out so the `key` sits on a single element —
 *  a `<dl>`'s children must be `dt`/`dd` pairs, and a fragment is the only way
 *  to key a two-element group. */
function FragmentRow({ label, value }: { label: string; value: string }): ReactElement {
  return (
    <>
      <dt>{label}</dt>
      <dd className={value === NULL_VALUE ? undefined : "num"}>{value}</dd>
    </>
  );
}

/* ── header ────────────────────────────────────────────────────────────────── */

/** Breadcrumb, title, the R10.21 stamp, and R10.15's range control.
 *
 *  The range is here because `PoolersParams` takes `from`/`to`
 *  (`web/src/api/client.ts:582`), so the window is part of what the page asks for, and
 *  R10.15's five presets are the only vocabulary for stating one. Changing it
 *  patches the URL, which re-derives `params`, which refetches both routes. */
function PageHeader({
  state,
  resp,
  onPatch,
}: {
  state: UrlState;
  resp: Envelope<PoolerView>;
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
          <span>Poolers</span>
        </p>
        {/* The exact nav label, which `web/src/routes.ts:312`'s `title` is. */}
        <h1 className="page-title">Poolers</h1>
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

/* ── params ────────────────────────────────────────────────────────────────── */

/** URL state → the params `fetchPoolers` takes.
 *
 *  `null` when the URL names no cluster or a malformed pair — `clusterPairFrom`'s
 *  rule, and the route is `scope: "cluster"` (`web/src/routes.ts:311`), so there is no
 *  fleet-wide form to fall back to.
 *
 *  `db` and `sort` are unmapped for the reasons `Databases.tsx:305-313` gives for
 *  its own params (`UrlState` has no per-database filter field and its `SortKey`
 *  names the *fleet* table's columns); `limit`/`cursor` are paging, which no page
 *  owns yet. The return type narrows `namespace` and `cluster` to required
 *  because the function always sets both when it returns a value at all. */
export function poolersParamsFrom(
  state: UrlState,
  now: Date = new Date(),
): (PoolersParams & { namespace: string; cluster: string }) | null {
  const pair = clusterPairFrom(state);
  if (pair === null) return null;
  return { ...pair, ...windowFrom(state, now) };
}

/** The poolers params → the metrics params for the same window.
 *
 *  Split out from `poolersParamsFrom` because the two routes take different
 *  param types (`PoolersParams` and `MetricsQueryParams` share only `from`/`to`)
 *  and one function returning both would be a tuple nobody destructures. The
 *  `parent` string is R8.3's documented form — `namespaces/<ns>/clusters/<name>`
 *  (`5f660ba:api/openapi.yaml:4048-4062`) — not the `namespace`/`cluster` pair the
 *  envelope routes take, which is the one place the two routes spell the same
 *  subject differently.
 *
 *  `resource` is left unset: it is the comma-separated label list
 *  (`33c8834:api/openapi.yaml:3913-3925`'s second scoping param, e.g.
 *  `pooler=rw`), and the page wants every pooler's series in one response so
 *  `seriesFor` can distribute them, not one pooler's. */
export function poolerMetricsParamsFrom(
  params: PoolersParams,
): MetricsQueryParams | null {
  if (params.namespace === undefined || params.cluster === undefined) return null;
  return {
    promqlQuery: POOLER_METRICS_QUERY,
    parent: `namespaces/${params.namespace}/clusters/${params.cluster}`,
    startTime: params.from,
    endTime: params.to,
  };
}

/* ── the fetch ─────────────────────────────────────────────────────────────── */

interface PoolersFetchState {
  phase: Phase;
  poolers: Envelope<PoolerView> | null;
  /** The pgbouncer series payload. `null` while loading, and it stays `null` on
   *  a metrics failure that the poolers list survived — see the hook. */
  metrics: PromQLQueryResponse | null;
  error: string | null;
  /** True when a refresh is running over an existing payload (R10.22). */
  refreshing: boolean;
}

export interface UsePoolers {
  state: PoolersFetchState;
  /** Force a refresh (the error panel's Retry calls it; R16.7's suite calls it). */
  refresh: () => void;
}

/** The subject a `PoolersParams` names: the cluster pair, and nothing else. The
 *  window is a query parameter and the subject is the cluster, so changing the
 *  range refetches the same cluster and the rows belonging to that cluster are
 *  the ones worth holding while the new frame is in flight. Exported so the suite
 *  can name the key it is testing. */
export function poolersKey(params: PoolersParams): string {
  return `${params.namespace ?? ""}/${params.cluster ?? ""}`;
}

/** `fetchPoolers` (`web/src/api/client.ts:599`) and `fetchMetricsSystem` (`../api/client.ts:928`)
 *  behind R10.22's refetch envelope, as one hook.
 *
 *  One hook for two routes because the requirement is one page: R10.11's charts
 *  and R6.5's panel render together or not at all, and two hooks would mean two
 *  `phase`s for one screen — the pair `derivePoolersPanelState` already resolves
 *  by keying the state off the poolers payload and treating the metrics payload as
 *  content. `Promise.all` is what makes that honest: one `try`, so a failure of
 *  either request is *the* error the panel reports, and the held frame is replaced
 *  only when both answers arrive, so the page never pairs a new pooler list with
 *  the old cluster's series.
 *
 *  `useTagsFetch`'s body (`Tags.tsx:641`), inlined for the reason the
 *  header gives. The four rules that make a fetch correct rather than merely
 *  working: abort the previous request and abort on unmount, so a slow response
 *  for the cluster you navigated away from cannot overwrite the one you are on;
 *  R10.22's hold-previous pair, so a failed refresh keeps the last good frame and
 *  shows the banner instead of an error screen; `err instanceof Error ?
 *  err.message : String(err)`, so a `ContractError` surfaces as its own message
 *  instead of as `[object Object]` (the R16.8 bug class); and `params` in `load`'s
 *  dep list, which is why the caller memoises it. */
export function usePoolersFetch(
  cfg: ClientConfig,
  params: PoolersParams | null,
): UsePoolers {
  const [state, setState] = useState<PoolersFetchState>({
    phase: "idle",
    poolers: null,
    metrics: null,
    error: null,
    refreshing: false,
  });
  const abort = useRef<AbortController | null>(null);
  /** The payloads and the subject they belong to, as one value (R10.22): lets
   *  `load` read the previous frame without putting `state.poolers` in `load`'s
   *  own dep list, and the `key` half separates "refetch the same cluster with a
   *  new range" (hold the rows) from "navigate to a different cluster" (drop
   *  them). Both payloads travel together for the reason the docblock gives. */
  const last = useRef<{
    key: string | null;
    poolers: Envelope<PoolerView> | null;
    metrics: PromQLQueryResponse | null;
  }>({ key: null, poolers: null, metrics: null });

  const load = useCallback(async () => {
    abort.current?.abort();

    if (params === null) {
      last.current = { key: null, poolers: null, metrics: null };
      setState({ phase: "idle", poolers: null, metrics: null, error: null, refreshing: false });
      return;
    }

    const ctrl = new AbortController();
    abort.current = ctrl;
    const key = poolersKey(params);
    const held = last.current.key === key ? last.current : null;

    setState({
      phase: held?.poolers === null || held === null ? "loading" : "ready",
      poolers: held?.poolers ?? null,
      metrics: held?.metrics ?? null,
      error: null,
      refreshing: held?.poolers != null,
    });

    try {
      const metricsParams = poolerMetricsParamsFrom(params);
      const [poolers, metrics] = await Promise.all([
        fetchPoolers(cfg, params, { signal: ctrl.signal }),
        metricsParams === null
          ? Promise.resolve(null)
          : fetchMetricsSystem(cfg, metricsParams, { signal: ctrl.signal }),
      ]);
      if (ctrl.signal.aborted) return;
      last.current = { key, poolers, metrics };
      setState({ phase: "ready", poolers, metrics, error: null, refreshing: false });
    } catch (err) {
      if (ctrl.signal.aborted) return;
      const message = err instanceof Error ? err.message : String(err);
      last.current = { key, poolers: held?.poolers ?? null, metrics: held?.metrics ?? null };
      setState({
        phase: held?.poolers == null ? "error" : "ready",
        poolers: held?.poolers ?? null,
        metrics: held?.metrics ?? null,
        error: message,
        refreshing: false,
      });
    }
  }, [cfg, params]);

  useEffect(() => {
    void load();
    return () => abort.current?.abort();
    // `load` is the only dep: the payloads are read inside it through the ref,
    // and including them would re-run the effect on every state change it causes.
  }, [load]);

  return { state, refresh: () => void load() };
}

/* ── a URL that names no cluster ───────────────────────────────────────────── */

function NoCluster({ state, onPatch }: PoolersPageProps): ReactElement {
  return (
    <section className="card">
      <div className="card-head">
        <h2 className="card-title">Poolers</h2>
      </div>
      <p className="card-note">
        {state.cluster === null
          ? "This URL does not name a cluster."
          : `“${state.cluster}” is not a namespace/name pair.`}{" "}
        GET /api/v1/poolers/{'{ns}'}/{'{name}'} takes a namespace and a cluster, so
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
