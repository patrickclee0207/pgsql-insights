/* R10.26's Alerts surface — the fourteenth and last page in `../routes.ts`'s
 * order, and the only page in the app whose payload is not an `Envelope`.
 *
 * The route entry is `web/src/routes.ts:348` (`page: "alerts"`, `requirement:
 * "R10.26"`, `path: "/c/:ns/:name/alerts"`); its `component:` was `null` until
 * this commit. R10.26 (`../../../requirements.md:223`) asks for "firing and
 * pending alerts for a cluster, fetched from the Prometheus API using R9.11's
 * rules, each with its `runbook_url` linked."
 *
 * ── why the payload is page-local ───────────────────────────────────────────
 *
 * `web/src/routes.ts:353` names `GET /api/v1/metrics/query` as the endpoint, and
 * that route answers `PromQLQueryResponse` — a `promqlResult` and nothing else.
 * It has no `meta`, so it cannot be an `Envelope<T>`, and `Envelope<T>` is what
 * `partialBanner` and every other page's `derive*PanelState` read their `failed`
 * and `loading` lists from. So `AlertView`/`AlertsResponse` are declared here,
 * in the page, which is R16.8's documented interim pattern for a type the Go DTO
 * does not have: the pinned mirror at `../api/types.ts` stays a mirror of the
 * DTO, and a page that needs a shape the DTO lacks mints it locally with the
 * standing ask on A2 rather than widening the pinned file with a type the server
 * never sends.
 *
 * The same reason moves `ALERTS_COPY` and `deriveAlertsPanelState` here instead
 * of next to the other fourteen in `../components/StatePanel.tsx`: that file
 * imports its payload types from `../api/types.ts`, and making it import one
 * from a page would invert the dependency (components → pages) for every page
 * that imports it back. `./SystemInsights.tsx`'s `FULL_SYSTEM_ENVELOPE` is the
 * precedent for a fixture living with the page that needs it.
 *
 * ── the rule set, and where it comes from ───────────────────────────────────
 *
 * R9.11's rules are the chart's
 * `../../../chart/templates/prometheusrule.yaml` — sixteen of them, five in
 * `pgsi.critical` and eleven in `pgsi.warning`. The requirement says the alerts
 * are fetched "using R9.11's rules", so the page cannot invent a shorter list,
 * and `ALERT_RULES` below is that file transcribed field-for-field: each entry's
 * comment carries the yaml line it came from, so the table is checkable against
 * the chart by reading it. `../api/fixtures.ts:510`'s `FIXTURE_ALERT_METRICS` is
 * keyed by the same sixteen names, and the two sets are equal — eleven rules with
 * a sample, four answering `result: []`, one with no answer at all.
 *
 * One query per rule, not one query for all of them. `/metrics/query` takes a
 * single `query` param (`../../../api/openapi.yaml:1237`) and each rule's `expr`
 * is its own PromQL, so sixteen rules are sixteen requests; there is no batch
 * leg of the route to collapse them into. That is the same constraint the Poolers
 * page met and answered the other way (`./Poolers.tsx`'s `POOLER_METRICS_QUERY`):
 * nine families *can* be one `{__name__=~"a|b"}` selector, sixteen unrelated
 * expressions cannot.
 *
 * ── firing, pending, and the clock ──────────────────────────────────────────
 *
 * R10.26 names two states and the fixture names the rule that produces them
 * (`../api/fixtures.ts:458-463`): Alertmanager's own — a rule must hold for its
 * `for` before it fires. `deriveAlertState` implements exactly that, on the
 * sample's timestamp and a `now` the caller supplies, so the split is a pure
 * function of the payload and a test can pin it by passing the fixture's own
 * epoch. The two states R10.26 does *not* name — `inactive` (the expr matched
 * nothing) and `unavailable` (no answer at all) — are R10.12's panel states
 * applied per row, and they are what the other five fixture entries render.
 *
 * No time-range control. R10.26 asks a present-tense question — what is firing
 * *now* — and each rule's `for:` is its own evaluation window, so R10.15's five
 * presets have nothing to narrow here. `../components/KeyboardShortcuts.tsx:134`
 * makes `timeRanges` optional for exactly this case, and the two "right now"
 * pages (`Active Queries`, `Wait Events`) are the precedent for omitting it.
 */

import { useCallback, useEffect, useMemo, useRef, useState, type ReactElement } from "react";

import { fetchMetricsQuery, type ClientConfig, type MetricsQueryParams } from "../api/client";
import { ALERT_NOUN } from "../api/envelope";
import { FIXTURE_ALERT_METRICS, FIXTURE_GENERATED_AT } from "../api/fixtures";
import type { PromQLQueryResponse, SamplePair } from "../api/types";
import { buildPath, type PageProps } from "../routes";
import type { UrlState } from "../state/urlState";
import type { Phase } from "../state/useFleet";
import { clusterPairFrom } from "../components/RollupTable";
import { AlertStateChip, type AlertState } from "../components/StatusGlyph";
import {
  StatePanel,
  copyFor,
  type FetchPhase,
  type PanelCopy,
  type PanelState,
} from "../components/StatePanel";
import { formatDurationMs, formatTimestamp, NULL_VALUE } from "../lib/format";
import { ShortcutHelp, useKeyboardShortcuts } from "../components/KeyboardShortcuts";

/* ── the rule set (R9.11) ──────────────────────────────────────────────────── */

/** `labels.severity`, the only two values the chart's two groups use. */
export type AlertSeverity = "critical" | "warning";

/** One alert rule from `../../../chart/templates/prometheusrule.yaml`.
 *
 *  Field-for-field: `alert`, `groups[].name`, `labels.severity`, `for`, `expr`,
 *  `annotations.runbook_url`. `forSeconds` is `for` in seconds rather than the
 *  yaml's `"10m"` string because the firing/pending split is an arithmetic
 *  comparison, and a page that parses `"15m"` at render time is a page with a
 *  duration parser no other page has. */
export interface AlertRule {
  /** The `alert:` name, e.g. `PGSINotScraped`. */
  name: string;
  /** The `groups[].name` the rule is declared in. */
  group: string;
  /** `labels.severity`. */
  severity: AlertSeverity;
  /** `for:`, in seconds. */
  forSeconds: number;
  /** The PromQL sent as the route's `query` param. */
  expr: string;
  /** `annotations.runbook_url` — the link R10.26 names outright. */
  runbookUrl: string;
}

/** R9.11's sixteen rules, in the order the chart declares them.
 *
 *  Transcribed from `../../../chart/templates/prometheusrule.yaml`; every entry's
 *  comment carries the yaml line it came from, so the table can be checked
 *  against the chart by reading one column. The fixture's
 *  `../api/fixtures.ts:510` table has an answer for each of these sixteen names
 *  and for no others. */
export const ALERT_RULES: readonly AlertRule[] = [
  // PGSINotScraped — `../../../chart/templates/prometheusrule.yaml:52`, group pgsi.critical, `for: 10m`
  {
    name: "PGSINotScraped",
    group: "pgsi.critical",
    severity: "critical",
    forSeconds: 600,
    expr: "absent(pgsi_build_info)",
    runbookUrl: "https://github.com/syst-m/pgsql-insights/blob/main/docs/runbooks/pgsi-not-scraped.md",
  },
  // PGSIClusterUnreachable — `../../../chart/templates/prometheusrule.yaml:73`, group pgsi.critical, `for: 5m`
  {
    name: "PGSIClusterUnreachable",
    group: "pgsi.critical",
    severity: "critical",
    forSeconds: 300,
    expr: "min by (namespace, cluster) (pgsi_up) == 0",
    runbookUrl: "https://github.com/syst-m/pgsql-insights/blob/main/docs/runbooks/pgsi-cluster-unreachable.md",
  },
  // PGSIPrimaryUnreachable — `../../../chart/templates/prometheusrule.yaml:92`, group pgsi.critical, `for: 5m`
  {
    name: "PGSIPrimaryUnreachable",
    group: "pgsi.critical",
    severity: "critical",
    forSeconds: 300,
    expr: "pgsi_up{instance_role=\"primary\"} == 0",
    runbookUrl: "https://github.com/syst-m/pgsql-insights/blob/main/docs/runbooks/pgsi-primary-unreachable.md",
  },
  // PGSIStoreAtCapacity — `../../../chart/templates/prometheusrule.yaml:110`, group pgsi.critical, `for: 10m`
  {
    name: "PGSIStoreAtCapacity",
    group: "pgsi.critical",
    severity: "critical",
    forSeconds: 600,
    expr: "(pgsi_store_size_bytes / 536870912) > 0.99",
    runbookUrl: "https://github.com/syst-m/pgsql-insights/blob/main/docs/runbooks/pgsi-store-capacity.md",
  },
  // PGSIAPILatencyCritical — `../../../chart/templates/prometheusrule.yaml:130`, group pgsi.critical, `for: 15m`
  {
    name: "PGSIAPILatencyCritical",
    group: "pgsi.critical",
    severity: "critical",
    forSeconds: 900,
    expr: "histogram_quantile(0.95, sum by (le) (rate(pgsi_http_request_duration_seconds_bucket{path!~\"/healthz|/readyz|/metrics\"}[10m]))) > 1.5",
    runbookUrl: "https://github.com/syst-m/pgsql-insights/blob/main/docs/runbooks/pgsi-api-latency.md",
  },
  // PGSIInstanceUnreachable — `../../../chart/templates/prometheusrule.yaml:154`, group pgsi.warning, `for: 10m`
  {
    name: "PGSIInstanceUnreachable",
    group: "pgsi.warning",
    severity: "warning",
    forSeconds: 600,
    expr: "pgsi_up{instance_role=\"replica\"} == 0",
    runbookUrl: "https://github.com/syst-m/pgsql-insights/blob/main/docs/runbooks/pgsi-instance-unreachable.md",
  },
  // PGSICollectorErrors — `../../../chart/templates/prometheusrule.yaml:174`, group pgsi.warning, `for: 15m`
  {
    name: "PGSICollectorErrors",
    group: "pgsi.warning",
    severity: "warning",
    forSeconds: 900,
    expr: "sum by (namespace, cluster) (rate(pgsi_collector_errors_total[15m])) > 0",
    runbookUrl: "https://github.com/syst-m/pgsql-insights/blob/main/docs/runbooks/pgsi-collector-errors.md",
  },
  // PGSICollectionRoundSlow — `../../../chart/templates/prometheusrule.yaml:192`, group pgsi.warning, `for: 15m`
  {
    name: "PGSICollectionRoundSlow",
    group: "pgsi.warning",
    severity: "warning",
    forSeconds: 900,
    expr: "max by (namespace, cluster) (pgsi_collector_duration_seconds) > 3",
    runbookUrl: "https://github.com/syst-m/pgsql-insights/blob/main/docs/runbooks/pgsi-collection-round-slow.md",
  },
  // PGSIScrapeTargetDown — `../../../chart/templates/prometheusrule.yaml:210`, group pgsi.warning, `for: 15m`
  {
    name: "PGSIScrapeTargetDown",
    group: "pgsi.warning",
    severity: "warning",
    forSeconds: 900,
    expr: "pgsi_scrape_target_up == 0",
    runbookUrl: "https://github.com/syst-m/pgsql-insights/blob/main/docs/runbooks/pgsi-scrape-target-down.md",
  },
  // PGSISchedulerShedding — `../../../chart/templates/prometheusrule.yaml:231`, group pgsi.warning, `for: 15m`
  {
    name: "PGSISchedulerShedding",
    group: "pgsi.warning",
    severity: "warning",
    forSeconds: 900,
    expr: "sum(rate(pgsi_scheduler_shed_total[15m])) > 0",
    runbookUrl: "https://github.com/syst-m/pgsql-insights/blob/main/docs/runbooks/pgsi-scheduler-shedding.md",
  },
  // PGSISchedulerQueueSaturated — `../../../chart/templates/prometheusrule.yaml:250`, group pgsi.warning, `for: 10m`
  {
    name: "PGSISchedulerQueueSaturated",
    group: "pgsi.warning",
    severity: "warning",
    forSeconds: 600,
    expr: "max(pgsi_scheduler_queue_depth) > 256",
    runbookUrl: "https://github.com/syst-m/pgsql-insights/blob/main/docs/runbooks/pgsi-scheduler-queue-saturated.md",
  },
  // PGSIAPILatencyHigh — `../../../chart/templates/prometheusrule.yaml:267`, group pgsi.warning, `for: 15m`
  {
    name: "PGSIAPILatencyHigh",
    group: "pgsi.warning",
    severity: "warning",
    forSeconds: 900,
    expr: "histogram_quantile(0.95, sum by (le) (rate(pgsi_http_request_duration_seconds_bucket{path!~\"/healthz|/readyz|/metrics\"}[10m]))) > 0.4",
    runbookUrl: "https://github.com/syst-m/pgsql-insights/blob/main/docs/runbooks/pgsi-api-latency.md",
  },
  // PGSIStoreNearCapacity — `../../../chart/templates/prometheusrule.yaml:284`, group pgsi.warning, `for: 30m`
  {
    name: "PGSIStoreNearCapacity",
    group: "pgsi.warning",
    severity: "warning",
    forSeconds: 1800,
    expr: "(pgsi_store_size_bytes / 536870912) > 0.9",
    runbookUrl: "https://github.com/syst-m/pgsql-insights/blob/main/docs/runbooks/pgsi-store-capacity.md",
  },
  // PGSICacheHitRatioLow — `../../../chart/templates/prometheusrule.yaml:304`, group pgsi.warning, `for: 30m`
  {
    name: "PGSICacheHitRatioLow",
    group: "pgsi.warning",
    severity: "warning",
    forSeconds: 1800,
    expr: "sum(rate(pgsi_query_shared_blocks_hit_total[15m])) / clamp_min(sum(rate(pgsi_query_shared_blocks_hit_total[15m]) + rate(pgsi_query_shared_blocks_read_total[15m])), 1) < 0.9",
    runbookUrl: "https://github.com/syst-m/pgsql-insights/blob/main/docs/runbooks/pgsi-cache-hit-ratio.md",
  },
  // PGSILockWaitDominant — `../../../chart/templates/prometheusrule.yaml:319`, group pgsi.warning, `for: 30m`
  {
    name: "PGSILockWaitDominant",
    group: "pgsi.warning",
    severity: "warning",
    forSeconds: 1800,
    expr: "sum(rate(pgsi_query_lock_time_seconds_total[15m])) / clamp_min(sum(rate(pgsi_query_execution_time_seconds_total[15m])), 1) > 0.25",
    runbookUrl: "https://github.com/syst-m/pgsql-insights/blob/main/docs/runbooks/pgsi-lock-wait.md",
  },
  // PGSIVersionSkew — `../../../chart/templates/prometheusrule.yaml:335`, group pgsi.warning, `for: 30m`
  {
    name: "PGSIVersionSkew",
    group: "pgsi.warning",
    severity: "warning",
    forSeconds: 1800,
    expr: "count(count by (version) (pgsi_build_info)) > 1",
    runbookUrl: "https://github.com/syst-m/pgsql-insights/blob/main/docs/runbooks/pgsi-version-skew.md",
  },
];

/* ── the payload (page-local; see the header) ──────────────────────────────── */

/** One rule as the page renders it: the rule's own fields plus the verdict.
 *
 *  `value` and `activeAt` are the sample, verbatim. They are optional because
 *  the two states with no sample have nothing to put there — an `inactive` rule
 *  renders an empty cell, not a `0`, which is the R16.8 bug class in miniature: a
 *  missing reading shown as zero is a wrong answer that looks right. */
export interface AlertView {
  /** The rule's name; the row's identity and what the keyboard cursor tracks. */
  rule: string;
  state: AlertState;
  severity: AlertSeverity;
  /** The rule's `for`, in seconds, rendered through `formatDurationMs`. */
  forSeconds: number;
  runbookUrl: string;
  /** `SamplePair`'s string half, unformatted — Prometheus's own rendering of the
   *  value, which is the only honest one for a union of sixteen units. */
  value?: string;
  /** The sample's instant, as an ISO string (R10.21). */
  activeAt?: string;
}

/** The page's payload. Not an `Envelope`: see the header. */
export interface AlertsResponse {
  alerts: AlertView[];
}

/** The rule's sample, and the three ways a rule can have none.
 *
 *  `undefined` — there is no answer (`promqlResult: null`,
 *  `../api/types.ts:1123-1129`, or no entry at all for the rule);
 *  `null` — there is an answer with no sample (`result: []`), which the same
 *  docblock reserves for "the query matched nothing";
 *  a `SamplePair` — the reading to date the rule from.
 *
 *  The two absences are different values because they mean different things and
 *  render as different states, and collapsing them is how an unavailable rule
 *  ends up looking like an inactive one. A `scalar`/`string` `result`
 *  (`../api/types.ts:1150`) has no sample and is not an answer, so it joins the
 *  first group rather than becoming a fourth case. */
function sampleOf(answer: PromQLQueryResponse | undefined): SamplePair | null | undefined {
  if (answer === undefined || answer.promqlResult === null) return undefined;
  const { result } = answer.promqlResult;
  if (!Array.isArray(result)) return undefined;
  const first = result[0];
  if (first === undefined) return null;
  // `value` is a vector's sample, `values` a matrix's; both are optional on
  // `PromQLSeries` (`../api/types.ts:1232-1246`) so that one type serves both
  // result types. A series with neither is not an answer.
  return first.value ?? first.values?.[0] ?? undefined;
}

/** R10.26's firing/pending split, plus the two states it does not name.
 *
 *  Alertmanager's rule, and the one the fixture documents at
 *  `../api/fixtures.ts:458-463`: a rule must hold for its `for` before it fires.
 *  The sample's timestamp is when the condition became true, so a sample older
 *  than `now - for` has held (firing) and a newer one has not (pending).
 *
 *  `now` is a parameter, not `new Date()`, for the reason every other page's
 *  params function has one: a page that reads the wall clock during render cannot
 *  be tested against a fixture whose firing/pending split is pinned to a fixed
 *  instant. `FIXTURE_ALERT_NOW` is that instant. */
export function deriveAlertState(
  rule: AlertRule,
  answer: PromQLQueryResponse | undefined,
  now: string,
): AlertState {
  const sample = sampleOf(answer);
  if (sample === undefined) return "unavailable";
  if (sample === null) return "inactive";
  const held = Math.floor(Date.parse(now) / 1000) - sample[0];
  return held >= rule.forSeconds ? "firing" : "pending";
}

/** One row: the rule's fields and its verdict, as one object. */
export function alertViewFor(
  rule: AlertRule,
  answer: PromQLQueryResponse | undefined,
  now: string,
): AlertView {
  const sample = sampleOf(answer);
  const known = sample !== undefined && sample !== null;
  return {
    rule: rule.name,
    state: deriveAlertState(rule, answer, now),
    severity: rule.severity,
    forSeconds: rule.forSeconds,
    runbookUrl: rule.runbookUrl,
    value: known ? sample[1] : undefined,
    activeAt: known ? new Date(sample[0] * 1000).toISOString() : undefined,
  };
}

/** Every rule in `ALERT_RULES`, judged against the answers the fetch returned.
 *
 *  Iterates the rule list and looks the answer up, not the other way round, for
 *  the reason `../api/fixtures.ts:512-516` gives: a rule with no answer renders
 *  as `unavailable` instead of disappearing from the table, so the list the page
 *  shows is always R9.11's list and a gap is visible. */
export function buildAlerts(
  answers: Record<string, PromQLQueryResponse>,
  now: string,
): AlertView[] {
  return ALERT_RULES.map((rule) => alertViewFor(rule, answers[rule.name], now));
}

/** The instant the fixture's answers are judged at: `FIXTURE_GENERATED_AT`, the
 *  epoch `../api/fixtures.ts:458-463` says the whole alert table is anchored to.
 *  Passing anything else makes the fixture's firing/pending split move. */
export const FIXTURE_ALERT_NOW: string = FIXTURE_GENERATED_AT;

/** The fixture payload, built from the fixture answers.
 *
 *  Derived rather than written out because the answers *are* the fixture and the
 *  states are a function of them: a second, hand-written list of sixteen states
 *  could disagree with the eleven samples, four empties and one null it is meant
 *  to be derived from. `./SystemInsights.tsx`'s `FULL_SYSTEM_ENVELOPE` is the
 *  same pattern — a page-local fixture export so `../routes.test.tsx` has a
 *  named payload to mount. */
export const FIXTURE_ALERTS: AlertsResponse = {
  alerts: buildAlerts(FIXTURE_ALERT_METRICS, FIXTURE_ALERT_NOW),
};

/* ── panel states ──────────────────────────────────────────────────────────── */

export interface AlertsPanelInput {
  phase: FetchPhase;
  alerts: AlertsResponse | null;
  error?: string;
}

/** R10.12's five states for this page.
 *
 *  The phase half is the shared rule every page's derive function uses. The
 *  payload half differs in one place: `partial` here is derived from the rows,
 *  because a `PromQLQueryResponse` has no `meta.failed[]` to read it from.
 *  Fifteen rules answered and one did not *is* a partial render, and the fixture
 *  payload is exactly that — so mounting the fixture exercises R10.22's partial
 *  state and not only the easy `ready` one. */
export function deriveAlertsPanelState(input: AlertsPanelInput): PanelState {
  const { phase, alerts } = input;
  if (phase === "idle" || phase === "loading") return alerts === null ? "loading" : "partial";
  if (phase === "error") return alerts === null ? "error" : "partial";
  if (alerts === null) return "loading";
  if (alerts.alerts.length === 0) return "empty";
  const answered = alerts.alerts.filter((a) => a.state !== "unavailable").length;
  if (answered > 0 && answered < alerts.alerts.length) return "partial";
  return "ready";
}

export const ALERTS_COPY: Record<Exclude<PanelState, "ready">, PanelCopy> = {
  loading: {
    title: "Loading alerts",
    body: "Running R9.11's sixteen rules against GET /api/v1/metrics/query for this cluster.",
  },
  empty: {
    title: "No alert rules",
    body: "R9.11's rule set is empty, so there is nothing to evaluate for this cluster. The chart's prometheusrule.yaml declares the rules this page runs; if it declares none, this page has no rows.",
  },
  partial: {
    title: "Some rules did not answer",
    body: "GET /api/v1/metrics/query answered for some of R9.11's rules and not others. The rules that did not answer are marked \"No answer\" rather than dropped, so the table still shows every rule the chart declares.",
  },
  unavailable: {
    title: "No alert rules to evaluate",
    body: "R9.11's rule set is empty and GET /api/v1/metrics/query has no answer for this cluster, so there is no firing, pending or inactive state to report.",
  },
  error: {
    title: "Could not load alerts",
    body: "GET /api/v1/metrics/query did not answer for this cluster.",
    action: "Retry",
  },
};

/* ── the page ──────────────────────────────────────────────────────────────── */

export type AlertsPageProps = PageProps<AlertsResponse>;

export function AlertsPage(props: AlertsPageProps): ReactElement {
  const { state } = props;

  // The params-identity contract (`Fleet.tsx:47-49`): a fresh params object per
  // render is a refetch per render. One memo feeds the hook.
  const cluster = useMemo(() => clusterPairFrom(state), [state]);
  const { state: data, refresh } = useAlertsFetch(props.cfg, cluster);

  // The prop wins over the fetched payload so R16.7's suite renders a named
  // fixture without a fetch; before the first response lands, the derived fixture
  // is what is on screen. Plain consts, above the early return.
  const resp: AlertsResponse = props.fixtureOverride ?? data.alerts ?? FIXTURE_ALERTS;
  const phase: FetchPhase = props.fixtureOverride !== undefined ? "ready" : data.phase;

  // R10.25's keyboard layer: the row track is the rule list. `Enter` has nothing
  // to open — an alert row has no detail route — and there is no time range to
  // cycle, so only `rows` is passed.
  const kb = useKeyboardShortcuts({ rows: resp.alerts.map((alert) => alert.rule) });

  // Every hook is above this line; `clusterPairFrom` can return `null` and the
  // early return has to come after them.
  if (cluster === null) return <NoCluster {...props} />;

  const panel = deriveAlertsPanelState({
    phase,
    alerts: resp,
    error: data.error ?? undefined,
  });
  // No `source` argument: R10.22's composed body reads an `Envelope`'s `meta`,
  // and this payload has none (`copyFor`'s docblock,
  // `../components/StatePanel.tsx:911`, is what says so — `source` is inert for
  // every state but `partial`, and for `partial` without a source the fixed copy
  // is what renders).
  const bannerCopy = copyFor(panel, undefined, ALERTS_COPY, ALERT_NOUN);

  if (panel === "unavailable") {
    return (
      <div className="page" data-page="alerts">
        <PageHeader state={state} />
        <StatePanel state="unavailable" copy={ALERTS_COPY} />
      </div>
    );
  }

  if (panel === "loading" || panel === "empty" || panel === "error") {
    return (
      <div className="page" data-page="alerts">
        <PageHeader state={state} />
        <StatePanel
          state={panel}
          error={data.error ?? undefined}
          onAction={refresh}
          copy={ALERTS_COPY}
        />
      </div>
    );
  }

  return (
    <div className="page" data-page="alerts">
      <PageHeader state={state} />

      {bannerCopy !== null && (
        <div className="banner" role="status">
          <strong>{bannerCopy.title}</strong>
          <span>{bannerCopy.body}</span>
        </div>
      )}

      <AlertTable alerts={resp.alerts} cursor={kb.cursor} />

      {kb.helpOpen && <ShortcutHelp onClose={() => kb.setHelpOpen(false)} />}
    </div>
  );
}

/* ── the table ─────────────────────────────────────────────────────────────── */

/** The columns, in R10.26's own order of interest: which rule, what it says, how
 *  bad, for how long, at what value, since when, and the runbook it links to. */
export const ALERT_COLUMNS: readonly string[] = [
  "Rule",
  "State",
  "Severity",
  "For",
  "Value",
  "Active since",
  "Runbook",
];

/** The sixteen-row table.
 *
 *  `Runbook` is the column R10.26 names outright ("each with its `runbook_url`
 *  linked"), so the cell is an `<a>` whose `href` is the rule's own
 *  `annotations.runbook_url` — never a constructed URL, because the chart
 *  publishes one per rule and two of the sixteen (`PGSIAPILatencyCritical` and
 *  `PGSIAPILatencyHigh`, `PGSIStoreAtCapacity` and `PGSIStoreNearCapacity`) share
 *  a runbook that a name-derived URL would get wrong for one of the pair. */
export function AlertTable({
  alerts,
  cursor,
}: {
  alerts: readonly AlertView[];
  cursor: string | null;
}): ReactElement {
  return (
    <div className="table-wrap">
      <table className="data" data-testid="alerts-table">
        <caption className="sr-only">
          R9.11's alert rules for this cluster, with each rule's state and runbook
        </caption>
        <thead>
          <tr>
            {ALERT_COLUMNS.map((label) => (
              <th key={label} scope="col">
                {label}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {alerts.map((alert) => (
            <tr
              key={alert.rule}
              data-alert-row={alert.rule}
              data-shortcut-row={alert.rule}
              aria-selected={cursor === alert.rule || undefined}
            >
              <td>{alert.rule}</td>
              <td>
                <AlertStateChip state={alert.state} />
              </td>
              <td>{alert.severity}</td>
              <td className="num">{formatDurationMs(alert.forSeconds * 1000)}</td>
              <td className="num">{alert.value ?? NULL_VALUE}</td>
              <td
                className="num"
                title={alert.activeAt === undefined ? undefined : `${alert.activeAt} UTC`}
              >
                {alert.activeAt === undefined ? NULL_VALUE : formatTimestamp(alert.activeAt)}
              </td>
              <td>
                <a href={alert.runbookUrl} title={alert.runbookUrl}>
                  Runbook
                </a>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/* ── header ────────────────────────────────────────────────────────────────── */

/** Breadcrumb and title. No `.page-actions` block: see the header's note on the
 *  missing time-range control. */
function PageHeader({ state }: { state: UrlState }): ReactElement {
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
          <span>Alerts</span>
        </p>
        {/* The exact nav label, which `web/src/routes.ts:352`'s `title` is. */}
        <h1 className="page-title">Alerts</h1>
      </div>
    </header>
  );
}

/* ── the fetch ─────────────────────────────────────────────────────────────── */

interface AlertsFetchState {
  phase: Phase;
  alerts: AlertsResponse | null;
  error: string | null;
  /** True when a refresh is running over an existing payload (R10.22). */
  refreshing: boolean;
}

export interface UseAlerts {
  state: AlertsFetchState;
  /** Force a refresh (the error panel's Retry calls it; R16.7's suite calls it). */
  refresh: () => void;
}

/** The query params one rule needs, scoped to one cluster.
 *
 *  `parent` is R8.3's documented form — `namespaces/<ns>/clusters/<name>`
 *  (`../../../api/openapi.yaml:3898-3912`) — and `startTime`/`endTime` are left
 *  unset: an alert rule's answer is its *current* value, and the route's
 *  instant-query leg is the one that answers that. The rule's own `for:` is the
 *  window over which the condition must hold, and it is inside the rule, not in
 *  the request. */
export function alertQueryFor(
  pair: { namespace: string; cluster: string },
  rule: AlertRule,
): MetricsQueryParams {
  return {
    promqlQuery: rule.expr,
    parent: `namespaces/${pair.namespace}/clusters/${pair.cluster}`,
  };
}

/** `fetchMetricsQuery` (`../api/client.ts:899`) sixteen times behind R10.22's
 *  refetch envelope.
 *
 *  One `Promise.all` over `ALERT_RULES`, so the sixteen queries are one
 *  request-group with one error: a page that rendered nine rules and failed on
 *  seven would have to say so, and `Promise.all`'s single rejection is what makes
 *  "the route did not answer" one reportable fact instead of sixteen partial
 *  ones. The alternative — settling each and counting rejections — is what the
 *  envelope pages get for free from `meta.failed[]` and this route cannot
 *  provide; `deriveAlertsPanelState`'s row-derived `partial` covers the case
 *  where the route answers *something*, and a total failure is the `error` state.
 *
 *  `useTagsFetch`'s body (`./Tags.tsx:641`), inlined for the reason every page
 *  gives for its own (`web/src/state/` has no `useAlerts` to import). The four
 *  rules that make a fetch correct rather than merely working: abort the previous
 *  request and abort on unmount, so a slow response for the cluster you navigated
 *  away from cannot overwrite the one you are on; R10.22's hold-previous frame, so
 *  a failed refresh keeps the last good table and shows the banner instead of an
 *  error screen; `err instanceof Error ? err.message : String(err)`, so a
 *  `ContractError` surfaces as its own message instead of as `[object Object]`
 *  (the R16.8 bug class); and `cluster` in `load`'s dep list, which is why the
 *  caller memoises it. */
export function useAlertsFetch(
  cfg: ClientConfig,
  cluster: { namespace: string; cluster: string } | null,
): UseAlerts {
  const [state, setState] = useState<AlertsFetchState>({
    phase: "idle",
    alerts: null,
    error: null,
    refreshing: false,
  });
  const abort = useRef<AbortController | null>(null);
  /** The last good payload (R10.22). Read through a ref so `load` does not depend
   *  on the state it writes. */
  const last = useRef<AlertsResponse | null>(null);

  const load = useCallback(async () => {
    abort.current?.abort();

    if (cluster === null) {
      last.current = null;
      setState({ phase: "idle", alerts: null, error: null, refreshing: false });
      return;
    }

    const ctrl = new AbortController();
    abort.current = ctrl;
    const held = last.current;

    setState({
      phase: held === null ? "loading" : "ready",
      alerts: held,
      error: null,
      refreshing: held !== null,
    });

    try {
      const results = await Promise.all(
        ALERT_RULES.map((rule) =>
          fetchMetricsQuery(cfg, alertQueryFor(cluster, rule), { signal: ctrl.signal }),
        ),
      );
      if (ctrl.signal.aborted) return;

      const answers: Record<string, PromQLQueryResponse> = {};
      ALERT_RULES.forEach((rule, i) => {
        const answer = results[i];
        if (answer !== undefined) answers[rule.name] = answer;
      });
      const alerts: AlertsResponse = { alerts: buildAlerts(answers, new Date().toISOString()) };
      last.current = alerts;
      setState({ phase: "ready", alerts, error: null, refreshing: false });
    } catch (err) {
      if (ctrl.signal.aborted) return;
      const message = err instanceof Error ? err.message : String(err);
      setState({
        phase: held === null ? "error" : "ready",
        alerts: held,
        error: message,
        refreshing: false,
      });
    }
  }, [cfg, cluster]);

  useEffect(() => {
    void load();
    return () => abort.current?.abort();
    // `load` is the only dep: the payload is read inside it through the ref, and
    // including it would re-run the effect on every state change it causes.
  }, [load]);

  return { state, refresh: () => void load() };
}

/* ── a URL that names no cluster ───────────────────────────────────────────── */

function NoCluster({ state, onPatch }: AlertsPageProps): ReactElement {
  return (
    <section className="card">
      <div className="card-head">
        <h2 className="card-title">Alerts</h2>
      </div>
      <p className="card-note">
        {state.cluster === null
          ? "This URL does not name a cluster."
          : `“${state.cluster}” is not a namespace/name pair.`}{" "}
        R10.26's alerts are "firing and pending alerts *for a cluster*", so there is
        no fleet-wide form of this page to fall back to.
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

