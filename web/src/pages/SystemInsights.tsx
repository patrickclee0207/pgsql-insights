/* The System Insights page — R10.10's cluster page (requirements.md:423), the
 * eleventh of R10.3's fourteen (web/src/routes.ts:283-293).
 *
 * ── what it renders, and from what ──────────────────────────────────────────
 *
 * A3's endpoint ruling on this row (requirements.md:423) names two routes:
 * `/api/v1/insights/system` for the group aggregate and
 * `/api/v1/insights/system/{metric}` for each tab's series — R8.2's pair, filed
 * at api/x-planned-paths.yaml:147-148. The aggregate half has landed: the
 * handler is A2's and the DTO is `internal/api/dto/system.go`, mirrored in
 * `web/src/api/types.ts:1046-1052`. The series half has not — the standing ask
 * on A1/A2 — and this page is the ruling rendered on both sides of that line:
 * the aggregate answers the summary cards and the chart note, and the chart
 * slot waits, sentence-bearing, for a DTO R10.13 forbids a blank plot without.
 *
 * ── R5.8's half of the row ─────────────────────────────────────────────────
 *
 * R5.8 (requirements.md:132) retains 30 days of system metrics and refreshes
 * them on a 1-minute interval; the store states both outright —
 * `internal/store/store.go:111`'s `DefaultSystemRetention` and `:123`'s
 * `SystemRefreshInterval` — and until 2026-12-17 the page honoured neither: no
 * fetcher, no poll. It has both now, named as exported constants so the side of
 * the tree that serves them states the same sentence the side that stores them
 * does, and the header prints the interval in R10.8's widget
 * (`web/src/pages/WaitEvents.tsx:241`'s shape), because now there is a poll.
 *
 * ── the payload type, and why it is here ────────────────────────────────────
 *
 * R16.8 pins `web/src/api/types.ts` to `internal/api/dto/*.go` field-for-field,
 * and the Phase 7 DTO has landed (`internal/api/dto/system.go`). The ruling
 * names `web/src/components/ResourceLoadPanel.tsx:59-64` — and its rule:
 * declare the type in the component from the requirement's own sentence, mark
 * it the standing ask on A2, and move it to `types.ts` when the Go DTO does.
 * It did: the row type is `SystemGroupView` in `../api/types` now, and its
 * three fields are the three the requirements name — the group (R10.10's tabs
 * are the groups), the PromQL (R5.6's external link is "built from the panel's
 * PromQL"), and the aggregate value (A3's "the group aggregate" at
 * `internal/api/dto/system.go:173`).
 *
 * The envelope is R8.4's contract shape: `Envelope<T>`
 * (`web/src/api/types.ts:165`) — every route returns it, and `Tags.tsx` types
 * an R8.2 route's payload as `Envelope<TagView>` for exactly that reason, so
 * the page's payload is `Envelope<SystemGroupView>`. `FIXTURE_SYSTEM`
 * (`web/src/api/fixtures.ts:193`) is the captured `testdata/api/system.json`,
 * and the fetch falls back to it on the fixture source — the arm every fetcher
 * in `client.ts` has, kept page-local here for the same reason `useTagsFetch`
 * is: the state layer serves the hooks it owns, and this one's payload it hasn't.
 *
 * ── R10.19 for this surface ────────────────────────────────────────────────
 *
 * R10.19 states the contract per chart type rather than once for the app, and
 * this page has eleven chart slots with none of the charts drawn, so the
 * contract is stated per slot and shipped in the parts that exist today:
 *
 *   - **hover**: every card here derives its `title` from the same table that
 *     renders its visible text (`SUMMARY_CARDS`, `METRIC_GROUPS`) —
 *     never a second string, the rule
 *     `web/src/components/ResourceLoadPanel.tsx:157-161` states for its own
 *     tooltip. The plots' crosshair-plus-all-series tooltip arrives with the
 *     charts and inherits `web/src/components/QueryLoadArea.tsx:133`'s shape.
 *   - **legend**: the tab strip is the legend for the group set and names every
 *     group whether or not its chart exists (R10.23's non-colour rule: the
 *     inventory is in text, not in a swatch). Each chart's own series legend
 *     arrives with the chart.
 *   - **click-through**: the tab strip (selects a group) and the compare selector
 *     (selects instances). Neither is a route. R10.16's URL grammar has `tab`,
 *     typed `ClusterTab` (`web/src/state/urlState.ts:56`), which enumerates the
 *     *cluster detail* tabs and has no metric group — the same gap
 *     `web/src/pages/WaitEvents.tsx:26-31` documents for its drill: page state, not a URL slot.
 *   - **table twin** (R10.23): the summary-card row is the twin of the numbers
 *     the charts will plot; each chart's own twin arrives with the chart.
 *
 * ── the zero that is a value ───────────────────────────────────────────────
 *
 * R5.1's five cards read one number each from the payload, and the requirement
 * says nothing about zero, so the page must decide what a card prints when the
 * metric is genuinely zero — a cluster at idle has deadlocks of 0, and the card
 * must print it. The rule: a `0` is a value and prints as `0`, while a missing
 * value prints the em dash with its pending marker, because the two answers are
 * different facts and the glyph must mean exactly one of them. `|| null` and
 * `?? 0` are both banned in this file's arithmetic: `summaryCardValue` and
 * `groupRow` below are the only places a card or a chart meets the payload, and
 * they treat null and zero as the contract states them, not as code prefers.
 */

import { useCallback, useEffect, useMemo, useRef, useState, type ReactElement } from "react";

import { FIXTURE_CLUSTERS, FIXTURE_GENERATED_AT, FIXTURE_SYSTEM } from "../api/fixtures";
import type { ClientConfig, FetchOptions } from "../api/client";
import type { Envelope, FleetRow, SystemGroupView } from "../api/types";
import { buildPath, type PageProps } from "../routes";
import { formatNumber, formatTimestamp, NULL_VALUE } from "../lib/format";
import { ChartToolbar, type TimeWindow } from "../components/ChartToolbar";
import { LoadSourcePending } from "../components/LoadBars";
import { copyFor, deriveSystemPanelState, StatePanel, SYSTEM_COPY, type FetchPhase } from "../components/StatePanel";

/* ── the requirement's inventories ──────────────────────────────────────────── */

/** R10.10's metric groups, in the order the two source requirements list them:
 *  R5.3's OS families first, then R5.2's DB families in R5.2's own order.
 *
 *  The key vocabulary is ruled in `requirements.md:342` (R5.2's ten DB tokens,
 *  with its three multi-word names normalised to `sizes`, `age`, `wal`) and
 *  `requirements.md:343` (R5.3's four OS families are one page *section* keyed
 *  `os`, not four groups). That ruling's clause (4) splits the page's two
 *  vocabularies: this union is the *navigation* one — eleven members, and it
 *  never gains `cpu` — while the families R5.1's cards join are
 *  `MetricFamilyKey` below. `internal/api/dto/system.go` landed at Phase 7; the
 *  plan was that this union imports from `web/src/api/types.ts` (R16.8) once the
 *  DTO does, and `os` stays here either way, as the section→families mapping. */
export type MetricGroupKey =
  | "os"
  | "transactions"
  | "tuples"
  | "blocks"
  | "temp"
  | "deadlocks"
  | "backends"
  | "sizes"
  | "age"
  | "wal"
  | "checkpoints";

/** The family vocabulary `requirements.md:343` clause (4) splits out of it: the
 *  fourteen names the DTO's union will carry — R5.3's four plus R5.2's ten —
 *  and the requirement each one comes from. `SummaryCard.group` is typed with
 *  this, so the CPU card can join `cpu` without the tab strip gaining a cpu tab
 *  (A3's S151, `docs/reviews/finding-index.md:221`). The `Record` is the
 *  checker: tsc fails if a family is missing from the table or extra to the
 *  union, which is exactly the class of bug S151 filed — a card naming a group
 *  that resolves to the wrong number. Interim until R16.8's mirror in
 *  `web/src/api/types.ts` replaces it. */
export type MetricFamilyKey =
  | "cpu"
  | "memory"
  | "disk"
  | "network"
  | "transactions"
  | "tuples"
  | "blocks"
  | "temp"
  | "deadlocks"
  | "backends"
  | "sizes"
  | "age"
  | "wal"
  | "checkpoints";

export const METRIC_FAMILIES: Record<MetricFamilyKey, "R5.3" | "R5.2"> = {
  cpu: "R5.3",
  memory: "R5.3",
  disk: "R5.3",
  network: "R5.3",
  transactions: "R5.2",
  tuples: "R5.2",
  blocks: "R5.2",
  temp: "R5.2",
  deadlocks: "R5.2",
  backends: "R5.2",
  sizes: "R5.2",
  age: "R5.2",
  wal: "R5.2",
  checkpoints: "R5.2",
};

export interface MetricGroup {
  key: MetricGroupKey;
  /** The tab label: the requirement's own word for the family, so the tab strip
   *  can be checked against R5.2/R5.3 by reading it (the same rule
   *  `web/src/routes.ts:140-141` applies to nav labels). */
  label: string;
  /** The measures the group's chart will plot, copied from the requirement's
   *  parenthetical where it has one. Stated now so the commit that draws a chart
   *  fills a named slot instead of inventing one. */
  measures: string;
  /** Which requirement the family comes from. */
  source: "R5.3" | "R5.2";
}

/** The eleven groups. R5.3's sentence is "Provide the OS metric families (CPU,
 *  memory, disk, network)"; R5.2's is "Provide the DB metric families:
 *  transactions (commit/rollback/TPS), tuples (returned/fetched/inserted/
 *  updated/deleted), blocks (hit/read, cache hit ratio), temp (files/bytes),
 *  deadlocks, backends by state and by application name, database sizes, TXID
 *  and MXID age, WAL volume and generation rate, checkpoints." Every entry below
 *  is copied from one of those two sentences; the list is not a design choice,
 *  which is what lets the test assert it against the requirement. */
export const METRIC_GROUPS: readonly MetricGroup[] = [
  { key: "os", label: "OS", measures: "CPU, memory, disk, network", source: "R5.3" },
  {
    key: "transactions",
    label: "Transactions",
    measures: "commit / rollback / TPS",
    source: "R5.2",
  },
  {
    key: "tuples",
    label: "Tuples",
    measures: "returned / fetched / inserted / updated / deleted",
    source: "R5.2",
  },
  {
    key: "blocks",
    label: "Blocks",
    measures: "hit / read, cache hit ratio",
    source: "R5.2",
  },
  { key: "temp", label: "Temp", measures: "files / bytes", source: "R5.2" },
  { key: "deadlocks", label: "Deadlocks", measures: "deadlocks", source: "R5.2" },
  {
    key: "backends",
    label: "Backends",
    measures: "by state and by application name",
    source: "R5.2",
  },
  {
    key: "sizes",
    label: "Database sizes",
    measures: "database sizes",
    source: "R5.2",
  },
  { key: "age", label: "TXID / MXID age", measures: "TXID and MXID age", source: "R5.2" },
  {
    key: "wal",
    label: "WAL",
    measures: "volume and generation rate",
    source: "R5.2",
  },
  {
    key: "checkpoints",
    label: "Checkpoints",
    measures: "checkpoints",
    source: "R5.2",
  },
];

/** R5.1's five summary cards, in the requirement's order and wording. */
export type SummaryCardKey = "cpu" | "connections" | "txid" | "disk" | "logErrors";

export interface SummaryCard {
  key: SummaryCardKey;
  /** R5.1's label, verbatim — including the `P99 | P50` form it prints, which is
   *  the requirement's own spelling and not a chart option. */
  label: string;
  /** The family the card's value is computed from, and so the payload row that
   *  answers it. `MetricFamilyKey`, not `MetricGroupKey`: `requirements.md:343`
   *  clause (4) gives the card the family vocabulary so the CPU card joins `cpu`
   *  while the tab strip keeps its eleven sections (A3's S151). `null` for Log
   *  errors, which R5.1 sources from R5.10 — a log ingestion, not one of
   *  R5.2/R5.3's metric families — so no metric family's aggregate can
   *  answer it. */
  group: MetricFamilyKey | null;
}

export const SUMMARY_CARDS: readonly SummaryCard[] = [
  { key: "cpu", label: "CPU utilization P99 | P50", group: "cpu" },
  { key: "connections", label: "Peak connections", group: "backends" },
  { key: "txid", label: "Transaction ID utilization", group: "age" },
  { key: "disk", label: "Disk utilization", group: "disk" },
  { key: "logErrors", label: "Log errors", group: null },
];

/** The value a card prints.
 *
 *  Four of the five print `NULL_VALUE` while the payload is absent, and R10.4
 *  (`19eb117:requirements.md:417`) is the row that owns that glyph: a column whose
 *  source phase has not run renders `—` *with a source-pending marker*. The
 *  marker is half the rule, so the tile renders it through `LoadSourcePending`
 *  (`web/src/components/LoadBars.tsx:134`) — the app's one marker, whose own
 *  docblock at `web/src/components/LoadBars.tsx:127` says it is "the same
 *  marker, not a second one"; A3's S150 (`docs/reviews/finding-index.md:220`,
 *  filed in `06320f8`) is the finding that this file printed the glyph without
 *  it. R10.13 (`requirements.md:426`) is the chart rule — "no chart renders as
 *  a blank box without a one-line explanation" — and it is cited at the chart
 *  frame below, not here.
 *
 *  The fifth is the one card the spec answers for a default deployment before any
 *  DTO exists. R5.1's [A] clause says the Log errors card "is sourced from R5.10
 *  and renders `not configured` when `--log-source=off`", and R5.10's flag
 *  defaults to `off` — so `not configured` is the requirement's stated answer
 *  today, and printing `—` there would contradict R5.1 while claiming to obey
 *  R10.4. */
export function summaryCardValue(
  card: SummaryCard,
  system: Envelope<SystemGroupView> | null,
): string {
  // A3's S274 (`docs/reviews/finding-index.md:394`) — the flag decides this card.
  if (card.key === "logErrors") return "not configured";
  if (system === null) return NULL_VALUE;
  if (card.group === null) return NULL_VALUE;
  const row = system.data.find((v) => v.group === card.group);
  // `formatNumber` takes `null` to the glyph and `0` to `"0"`: a zero counter
  // is a fact about the cluster, not an absence of one, and nothing below
  // coerces it back — `|| null` would print the dash for a true zero.
  return formatNumber(row === undefined ? null : row.value);
}

/** The requirement that owns a card's family, read out of `METRIC_FAMILIES` —
 *  the same table that types `SummaryCard.group`, so there is no fallback left
 *  to paper over a family the union gained without a ruling (the `?? "R5.2"`
 *  this replaces is what made `cpu` answer `R5.2`). `R5.10` for the one card
 *  with no group (R5.1's [A] clause sources Log errors from log ingestion) —
 *  which is what R10.4's marker names as the pending source.
 *  `web/src/components/QueryTable.tsx:493` passes the same kind of string
 *  (`source="R7.1"`). */
export function cardSource(card: SummaryCard): string {
  if (card.group === null) return "R5.10";
  return METRIC_FAMILIES[card.group];
}

/** The page's full payload: one row per family in `METRIC_FAMILIES` plus the
 *  `os` section row the tab strip selects by default — every `group` value the
 *  page can ask about, so every card and every tab has a row to read.
 *
 *  Exported because `web/src/routes.test.tsx`'s `IMPLEMENTED` row needs a
 *  payload of exactly this type and `web/src/api/fixtures.ts` cannot hold one —
 *  its rule is that it exports the generated `testdata/api/*.json`, and a
 *  hand-built envelope there is a non-generated shape in the R16.8-pinned
 *  layer. The page owns the interim type, so the page owns the interim payload:
 *  A4's mount imports this and `SystemInsights.test.tsx`'s `FULL` aliases it, so
 *  there is one copy and not three. Dated 2026-11-25; A2's DTO has since landed
 *  and `fixtures.ts` carries the real `FIXTURE_SYSTEM`, so the retirement
 *  condition has arrived in part — what still differs is the `os` section row
 *  and the synthetic values, and the envelope stays until the series DTO lands
 *  and this page reads a payload it can derive the section from. */
const FULL_GROUPS: readonly string[] = [...Object.keys(METRIC_FAMILIES), "os"];

export const FULL_SYSTEM_ENVELOPE: Envelope<SystemGroupView> = {
  data: FULL_GROUPS.map((group, i) => ({
    group,
    promql: `up{insights_group="${group}"}`,
    value: i * 100,
  })),
  meta: {
    generatedAt: FIXTURE_GENERATED_AT,
    total: FULL_GROUPS.length,
    truncated: false,
  },
};

/* R5.6's per-chart toolbar used to be a list here: three disabled buttons and a
 * sentence for the fourth control, because the page had no plot to hang them on.
 * It is `web/src/components/ChartToolbar.tsx` now, and `GroupChart` at the bottom
 * of this file renders one per chart — "we match them per chart, not per page".
 * The requirement's four controls, their disabled reasons, and the wording of
 * each one's `title` all moved with it; R10.10's parenthetical "(zoom / PNG / CSV
 * / external link)" is the same four this component renders. The CSV one now has
 * the series rows handed to it — header now, rows when the time-series DTO gives
 * the plot something to plot — so R5.6's fourth control is powered by the same
 * payload its deep-link is. */

/* ── R5.8's fetch and its 1-minute poll ────────────────────────────────────── */

/** R5.8's interval, as an exported constant rather than an inlined `60000`:
 *  the requirement states the number ("with a 1-minute auto-refresh",
 *  requirements.md:132) and so does the store
 *  (`internal/store/store.go:123`'s `SystemRefreshInterval`), and the page's
 *  end of the pair is that the header can print the same sentence the store
 *  serves. Inlining it would leave the header's printed interval and the timer
 *  behind two different answers to one question — the class the constant
 *  exists to close. */
export const SYSTEM_REFRESH_MS = 60_000;

/** R5.8's window, the same treatment: 30 days is the requirement's own number
 *  and the store's `DefaultSystemRetention` (`internal/store/store.go:111`) is
 *  the store's copy of it. The page never truncates on it — the aggregate
 *  fetch asks the store for the window it serves — so the constant is stated
 *  here so both halves of R5.8's sentence are visible on the side of the tree
 *  that serves them. */
export const SYSTEM_RETENTION_DAYS = 30;

/** The page's fetcher, page-local for the reason `useTagsFetch` is: the state
 *  layer serves the hooks it owns, and this page's payload is the one none of
 *  them serves. It is `client.ts`'s fetch-helper shape — the fixture arm and
 *  the http arm — kept inline because `delay`, `search` and `getJSON` are not
 *  exported, and it is the R16.8 rule applied one level down: one arm per
 *  source, and a body that is not an envelope is a failure like any other. */
async function fetchSystemEnvelope(
  cfg: ClientConfig,
  opts: FetchOptions = {},
): Promise<Envelope<SystemGroupView>> {
  if (cfg.source === "fixture") {
    if (cfg.delayMs > 0) await new Promise((r) => setTimeout(r, cfg.delayMs));
    return FIXTURE_SYSTEM;
  }
  const url = `${cfg.apiBase.replace(/\/$/, "")}/api/v1/insights/system`;
  const res = await fetch(url, {
    signal: opts.signal,
    headers: { accept: "application/json" },
  });
  const text = await res.text();
  if (!res.ok) {
    // R8.5's rule in one line: the failure carries the status line, so an HTML
    // 502 from a proxy reads as 502 and not as a parse error.
    throw new Error(`GET /api/v1/insights/system: HTTP ${res.status}`);
  }
  let json: unknown;
  try {
    json = JSON.parse(text);
  } catch {
    throw new Error("GET /api/v1/insights/system: body is not JSON");
  }
  const envelope = json as Envelope<SystemGroupView>;
  if (envelope === null || typeof envelope !== "object" || !Array.isArray(envelope.data)) {
    throw new Error("GET /api/v1/insights/system: body carries no data array");
  }
  return envelope;
}

/** What the hook below serves: the payload, the phase, the message when the
 *  read failed, and whether a read is in flight over a frame it is replacing.
 *  R10.22's field pair, on the state layer's own `FetchPhase` union. */
export interface SystemFetch {
  phase: FetchPhase;
  system: Envelope<SystemGroupView> | null;
  error: string | null;
  refreshing: boolean;
}

/** `fetchSystemEnvelope` behind R10.22's refetch envelope, on `useTagsFetch`'s
 *  body. The rules carry across verbatim — abort the previous request and
 *  abort on unmount, hold the previous frame across a failed refresh, and the
 *  message rule `err instanceof Error ? err.message : String(err)` — and R5.8
 *  adds one: a poll. When `pollMs` is positive the hook re-runs the read on
 *  the interval; when it is zero the poll is off and the page fetches once.
 *  The page mounts with `SYSTEM_REFRESH_MS`, and it is the requirement's
 *  number rather than a literal at the call site.
 *
 *  The subject key works as it does in Tags: `cluster` names the subject, so a
 *  failed refresh keeps the frame it belongs to and a cluster change drops the
 *  frame and the marker on it. The fourth parameter, `enabled`, gives the hook
 *  its one job and no more: the page hands it `props.fixtureOverride ===
 *  undefined`, so a render handed a payload to stand in for the fetch never
 *  races its own fetcher for the screen. */
export function useSystemFetch(
  cfg: ClientConfig,
  cluster: string | null,
  pollMs: number = SYSTEM_REFRESH_MS,
  enabled: boolean = cluster !== null,
): SystemFetch {
  const [state, setState] = useState<SystemFetch>({
    phase: "idle",
    system: null,
    error: null,
    refreshing: false,
  });
  const abort = useRef<AbortController | null>(null);
  const last = useRef<{ key: string | null; system: Envelope<SystemGroupView> | null }>({
    key: null,
    system: null,
  });

  const load = useCallback(async () => {
    abort.current?.abort();

    if (cluster === null || !enabled) {
      last.current = { key: null, system: null };
      setState({ phase: "idle", system: null, error: null, refreshing: false });
      return;
    }

    const ctrl = new AbortController();
    abort.current = ctrl;
    // R10.22: same subject → hold the previous frame; different subject → drop
    // it. `held` comes from the ref, never from `state`, so `load`'s dep list
    // stays `[cfg, cluster]`.
    const held = last.current.key === cluster ? last.current.system : null;

    setState({ phase: held === null ? "loading" : "ready", system: held, error: null, refreshing: held !== null });

    try {
      const next = await fetchSystemEnvelope(cfg, { signal: ctrl.signal });
      if (ctrl.signal.aborted) return;
      last.current = { key: cluster, system: next };
      setState({ phase: "ready", system: next, error: null, refreshing: false });
    } catch (err) {
      if (ctrl.signal.aborted) return;
      const message = err instanceof Error ? err.message : String(err);
      last.current = { key: cluster, system: held };
      setState({ phase: held === null ? "error" : "ready", system: held, error: message, refreshing: false });
    }
  }, [cfg, cluster]);

  useEffect(() => {
    void load();
    return () => abort.current?.abort();
  }, [load]);

  // R5.8's half: the poll. `useActiveQueries` sets the same shape for its
  // interval; the off-switch is the `!enabled || pollMs <= 0` return, and the
  // test asserts it with the requirement's own number.
  useEffect(() => {
    if (!enabled || pollMs <= 0) return;
    const id = setInterval(() => void load(), pollMs);
    return () => clearInterval(id);
  }, [load, pollMs, enabled]);

  return state;
}

/** R5.7's cap, from its sentence: "Compare up to 5 instances on one chart
 *  (Cloud SQL parity)". Exported so the test asserts the requirement's number
 *  rather than restating the literal at the assertion. */
export const MAX_COMPARE = 5;

/** The instances the R5.7 selector offers.
 *
 *  R9.3 makes instance identity the triple `(namespace, cluster, pod)`, and the
 *  cluster row carries all three: `namespace` and `name` are the first two
 *  (`web/src/api/types.ts:358-359`) and `instanceList[].name` is the third
 *  (`web/src/api/types.ts:393`). So this control is populated from data the app
 *  already has — and it works because R9.3's contract landed in Phase 1a, not
 *  because anything Phase 7 shipped.
 *
 *  The primary sorts first: R5.7's parity target compares instances of one
 *  cluster, and the instance a reader asks about first is the one accepting
 *  writes. The rest follow in payload order, and the list is capped at
 *  `MAX_COMPARE` because the requirement caps it, not because the UI does. */
export function compareOptions(cluster: FleetRow): string[] {
  const primary = cluster.currentPrimary;
  const names = cluster.instanceList.map((i) => i.name);
  const ordered =
    primary !== undefined && names.includes(primary)
      ? [primary, ...names.filter((n) => n !== primary)]
      : names;
  return ordered.slice(0, MAX_COMPARE);
}

/* ── page ───────────────────────────────────────────────────────────────────── */

export type SystemInsightsPageProps = PageProps<Envelope<SystemGroupView>>;

export function SystemInsightsPage(props: SystemInsightsPageProps): ReactElement {
  const { state } = props;

  // Every hook above every early return — the rule
  // `web/src/pages/WaitEvents.tsx:108-110` states after Active Queries was
  // bitten by it: a render that turns a malformed URL into a valid one renders
  // more hooks than the render before it and throws.
  const cluster = useMemo(
    () => FIXTURE_CLUSTERS.find((c) => `${c.namespace}/${c.name}` === state.cluster),
    [state.cluster],
  );
  const [groupKey, setGroupKey] = useState<MetricGroupKey>("os");
  const [picked, setPicked] = useState<string[]>([]);

  const fetched = useSystemFetch(
    props.cfg,
    state.cluster,
    SYSTEM_REFRESH_MS,
    props.fixtureOverride === undefined,
  );

  // The payload: the caller's pin over the hook's frame. `props.fixtureOverride`
  // wins when one is handed in — and the pin is also what the hook's `enabled`
  // is set from, so a pinned render never races its own fetcher for the screen
  // — while `fetched.system` is what R5.8's fetch serves when none is. `null`
  // until the first frame lands is the page's one honest empty.
  const system: Envelope<SystemGroupView> | null =
    props.fixtureOverride ?? fetched.system ?? null;
  // `phase` follows the payload, not the poll: `ready` the moment either source
  // answers, and `deriveSystemPanelState` turns the pair into R10.12's answer.
  const phase: FetchPhase = system === null ? fetched.phase : "ready";

  if (cluster === undefined) {
    return (
      <div className="page" data-page="system">
        <PageHeader state={state} system={system} />
        <NoCluster {...props} />
      </div>
    );
  }

  const panel = deriveSystemPanelState({ phase, system });
  // R10.22's composed body for `partial` comes from `copyFor` with the payload as
  // its source — the same call `web/src/pages/Tags.tsx:248` makes for its own
  // table — so the page never re-types a sentence `StatePanel` already owns.
  const bannerCopy = copyFor(
    panel,
    system === null ? undefined : { meta: system.meta, data: system.data },
    SYSTEM_COPY,
  );

  if (panel === "loading" || panel === "empty" || panel === "error") {
    return (
      <div className="page" data-page="system">
        <PageHeader state={state} system={system} />
        <StatePanel state={panel} copy={SYSTEM_COPY} />
      </div>
    );
  }

  // `unavailable` and `partial` render as a banner over the body and `ready`
  // renders the body alone: R10.12's rule that the two warning states are a
  // banner over real content rather than a replacement for it
  // (`web/src/components/StatePanel.tsx:655-656` says so for the pair). Here the
  // content is the inventory the requirement states, and the banner is the
  // sentence that says why none of it has numbers.
  const options = compareOptions(cluster);
  const selected = picked.filter((p) => options.includes(p));
  const active = selected.length > 0 ? selected : options.slice(0, MAX_COMPARE);
  const group = METRIC_GROUPS.find((g) => g.key === groupKey) ?? METRIC_GROUPS[0]!;

  return (
    <div className="page" data-page="system">
      <PageHeader state={state} system={system} />

      {bannerCopy !== null && (
        <div className="banner" role="status">
          <strong>{bannerCopy.title}</strong>
          <span>{bannerCopy.body}</span>
        </div>
      )}

      <SummaryCards system={system} />

      <ReplicationSection cluster={cluster} />

      <MetricTabs groupKey={group.key} onSelect={setGroupKey} />

      <GroupChart group={group} system={system} />

      <CompareSelector
        options={options}
        active={active}
        onToggle={(pod) =>
          setPicked((prev) => {
            const current = prev.filter((p) => options.includes(p));
            const base = current.length > 0 ? current : options.slice(0, MAX_COMPARE);
            if (base.includes(pod)) return base.filter((p) => p !== pod);
            if (base.length >= MAX_COMPARE) return base;
            return [...base, pod];
          })
        }
      />
    </div>
  );
}

/* ── header ─────────────────────────────────────────────────────────────────── */

/** The header block, in the shape `web/src/pages/WaitEvents.tsx:220-248` gives
 *  it: crumb, title, then the R10.21 stamp with the absolute UTC on hover.
 *
 *  And now R10.8's widget beside it: the header used to print no refresh
 *  indicator because the page had no poll to advertise — R5.8's 1-minute
 *  refresh was a rule for a route with no fetcher. `useSystemFetch` gives it
 *  the poll, and the indicator prints `SYSTEM_REFRESH_MS` — the requirement's
 *  own number, the same constant the timer runs on, so the printed interval
 *  and the real one can never disagree. */
function PageHeader({
  state,
  system,
}: {
  state: PageProps["state"];
  system: Envelope<SystemGroupView> | null;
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
          <span>System Insights</span>
        </p>
        <h1 className="page-title">System Insights</h1>
        {/* R10.21's pair: the local rendering in the text, the absolute UTC in
            the hover title, both from the one `meta.generatedAt` field — the
            shape `web/src/pages/WaitEvents.tsx:239` gives it. With no payload
            there is no timestamp to stamp, so the title is absent rather than
            empty, and the text carries the sentence that says why. */}
        <p
          className="page-meta"
          {...(system === null ? {} : { title: `${system.meta.generatedAt} UTC` })}
        >
          {system === null
            ? "No system-metrics payload has been fetched for this cluster."
            : `Data as of ${formatTimestamp(system.meta.generatedAt)}`}
          {/* R10.8's widget: the poll this page runs, printed. The interval is
              the exported constant, not a second literal — the claim the header
              makes is the claim the timer makes. */}
          <span className="refresh-indicator" data-poll-ms={SYSTEM_REFRESH_MS}>
            {" · refreshes every "}
            {Math.round(SYSTEM_REFRESH_MS / 1000)} s
          </span>
        </p>
      </div>
    </header>
  );
}

/** The URL names no cluster, or names one that is not a namespace/name pair.
 *
 *  Same shape as `web/src/pages/WaitEvents.tsx:251-256`'s `NoCluster`, with this
 *  route's sentence: R10.10's page is per-cluster (`web/src/routes.ts:290`'s
 *  `scope: "cluster"`), because R5.1's cards and R5.7's instances are both
 *  computed per cluster and neither has a fleet-wide form. */
function NoCluster({ state, onPatch }: SystemInsightsPageProps): ReactElement {
  return (
    <section className="card" data-panel="no-cluster">
      <div className="card-head">
        <h2 className="card-title">No cluster selected</h2>
        <span className="card-meta">R10.10</span>
      </div>
      <p className="card-note">
        <code>{state.cluster ?? ""}</code> is not in the current fleet snapshot. System
        Insights renders one cluster&apos;s metric groups, so there is no fleet-wide form
        of this page to fall back to.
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

/* ── R5.1's summary cards ───────────────────────────────────────────────────── */

function SummaryCards({
  system,
}: {
  system: Envelope<SystemGroupView> | null;
}): ReactElement {
  return (
    <section className="card" data-panel="system-summary" aria-labelledby="si-summary-title">
      <div className="card-head">
        <h2 className="card-title" id="si-summary-title">
          Summary
        </h2>
        <span className="card-meta">R5.1</span>
      </div>
      <div className="stat-row">
        {SUMMARY_CARDS.map((card) => {
          const value = summaryCardValue(card, system);
          return (
            <div
              className="stat-tile"
              key={card.key}
              title={
                card.group === null
                  ? `${card.label} — sourced from R5.10 (log ingestion), not from a metric family.`
                  : `${card.label} — computed from the ${card.group} family.`
              }
            >
              <div className="stat-label">{card.label}</div>
              {/* R10.4's rule is the glyph *with* a marker naming the pending
                  source (`19eb117:requirements.md:417`), and `LoadSourcePending` is the
                  app's one marker (`web/src/components/LoadBars.tsx:134`), so a
                  card with no value renders it rather than a bare `—` — the
                  concrete half of A3's S150. */}
              <div className="stat-value">
                {value === NULL_VALUE ? (
                  <LoadSourcePending source={cardSource(card)} />
                ) : (
                  value
                )}
              </div>
            </div>
          );
        })}
      </div>
    </section>
  );
}

/* ── R10.10's metric-group tabs ─────────────────────────────────────────────── */

/** The tab strip. `.segmented` (`web/src/styles/base.css:319`) is the shell's
 *  one mutually-exclusive button group — the control `PlanViewer.tsx:185`,
 *  `VirtualList.tsx:62` and `ThemeToggle.tsx:96` all reuse rather than
 *  restyle — and R10.10's tabs are exactly that shape: one group selected at a
 *  time, every group present whether or not its chart exists. */
function MetricTabs({
  groupKey,
  onSelect,
}: {
  groupKey: MetricGroupKey;
  onSelect: (key: MetricGroupKey) => void;
}): ReactElement {
  return (
    <section className="card" data-panel="system-tabs" aria-labelledby="si-tabs-title">
      <div className="card-head">
        <h2 className="card-title" id="si-tabs-title">
          Metric groups
        </h2>
        <span className="card-meta num">{METRIC_GROUPS.length}</span>
      </div>
      <div className="segmented" role="group" aria-label="Metric groups">
        {METRIC_GROUPS.map((g) => (
          <button
            key={g.key}
            type="button"
            aria-pressed={g.key === groupKey}
            onClick={() => onSelect(g.key)}
            title={`${g.measures} · ${g.source}`}
          >
            {g.label}
          </button>
        ))}
      </div>
    </section>
  );
}

/* ── the selected group's chart slot, with its R5.6 toolbar ─────────────────── */

/** The range a chart shows before anyone zooms: the hour ending at the payload's
 *  own `meta.generatedAt`.
 *
 *  R5.6's toolbar needs a window to narrow, and the only timestamp this page has
 *  is the envelope's — so the window is derived from it rather than invented as
 *  "the last hour", which against a fixture dated 2023 would be a window the data
 *  is not in. An unparseable `generatedAt` yields the epoch, which
 *  `formatTimestamp` renders as a date and not as a guess. */
export function defaultChartWindow(generatedAt: string): TimeWindow {
  const ms = Date.parse(generatedAt);
  const end = Number.isFinite(ms) ? Math.floor(ms / 1000) : 0;
  return { start: end - 3600, end };
}

/** R5.3's four OS families, read out of the same table `METRIC_FAMILIES`
 *  types. R5.3's sentence is "Provide the OS metric families (CPU, memory,
 *  disk, network)" and the four are exactly those — the list is the
 *  requirement's, not a design choice, which is what lets the test assert it
 *  against the requirement. This is the section→families mapping the
 *  `MetricGroupKey` docblock promises it will stay. */
export const OS_SECTION_FAMILIES: readonly MetricFamilyKey[] = (
  Object.entries(METRIC_FAMILIES) as [MetricFamilyKey, "R5.3" | "R5.2"][]
).filter(([, source]) => source === "R5.3").map(([family]) => family);

/** The row that answers a group — the chart slot's and the tab's both.
 *
 *  A direct hit first: the payload row whose `group` is the group's key. The
 *  one member the payload will never answer directly is the section key `os`:
 *  `testdata/api/system.json` carries the fourteen families and no `os` row,
 *  so for `os` the row is derived — the sum of R5.3's four. The derivation is
 *  what keeps the section honest for as long as the aggregate DTO is the only
 *  source. Any of the four absent or `null` and the section answers
 *  `undefined`: a sum over unknowns is a guess, and the chart slot prints its
 *  sentence instead. */
export function groupRow(
  group: MetricGroup,
  system: Envelope<SystemGroupView> | null,
): SystemGroupView | undefined {
  const rows = system === null ? [] : system.data;
  const direct = rows.find((v) => v.group === group.key);
  if (direct !== undefined) return direct;
  if (group.key !== "os") return undefined;
  let sum = 0;
  for (const family of OS_SECTION_FAMILIES) {
    const row = rows.find((v) => v.group === family);
    if (row === undefined || row.value === null) return undefined;
    sum += row.value;
  }
  return { group: "os", promql: OS_SECTION_FAMILIES.join(" + "), value: sum };
}

/** R5.6's chart card for the selected group: the heading, the toolbar, the note,
 *  the plot frame and the zoom status line — all of them `ChartToolbar`'s.
 *
 *  The card keeps its own `<section>` because the `data-panel`/`data-group`/
 *  `data-state` attributes and the `aria-labelledby` are this page's contract with
 *  its own tests; everything inside the section is the component's.
 *
 *  Two things it feeds the toolbar are the payload's: the deep link reads the
 *  row's own PromQL — via `groupRow`, so the OS section charts itself with a
 *  row of its own — and the CSV export gets the series rows the plot will hang
 *  on: header now, rows when the time-series DTO gives the chart something to
 *  plot. The plot itself remains R10.13's sentence-bearing slot until that DTO
 *  lands. */
function GroupChart({
  group,
  system,
}: {
  group: MetricGroup;
  system: Envelope<SystemGroupView> | null;
}): ReactElement {
  const row = groupRow(group, system);
  const hasSeries = row !== undefined;
  // The range lives here and not in the toolbar: the toolbar asks for a new one
  // when the user drags, and this card decides whether to take it. Seeded from
  // the payload's own generated-at (see `defaultChartWindow`).
  const [window_, setWindow] = useState<TimeWindow>(() =>
    defaultChartWindow(system?.meta.generatedAt ?? FIXTURE_GENERATED_AT),
  );

  return (
    <section
      className="card"
      data-panel="system-chart"
      data-group={group.key}
      data-state={hasSeries ? "ready" : "unavailable"}
      aria-labelledby="si-chart-title"
    >
      <ChartToolbar
        titleId="si-chart-title"
        title={group.label}
        // R5.6's link source. `SystemGroupView.promql` is the query the number
        // came from; with no row there is no query, and the control says so
        // rather than linking to an empty expression.
        promql={row?.promql ?? ""}
        // R5.6's fourth control, powered: the rows the plot will plot, handed
        // to the toolbar's CSV arm as a table. The series DTO has not landed,
        // so the table is the header until it does — the export works the day
        // the plot does, and the control is enabled the day the group has a row.
        csv={
          row === undefined
            ? undefined
            : { header: ["timestamp", "promql", "value"], rows: [] }
        }
        window={window_}
        onWindowChange={setWindow}
        note={`${group.measures} · ${group.source}`}
        emptyNote={
          hasSeries
            ? `The ${group.label.toLowerCase()} chart is Phase 7's to draw; the slot is named here.`
            : `No ${group.label.toLowerCase()} row answers this group — the payload carries no row for it or for any of its members, so the frame carries a sentence instead of a plot (R10.13).`
        }
      />
    </section>
  );
}

/* ── R5.7's compare-up-to-5 selector ───────────────────────────────────────── */

/** R5.7's selector. The cap in the header and in the disabled buttons is the
 *  requirement's `MAX_COMPARE`; the selection is page state, and
 *  `data-selected` is the one place it is written down — R10.16's URL grammar
 *  has no slot for it, so the DOM records what the URL cannot. */
function CompareSelector({
  options,
  active,
  onToggle,
}: {
  options: readonly string[];
  active: readonly string[];
  onToggle: (pod: string) => void;
}): ReactElement {
  return (
    <section
      className="card"
      data-panel="system-compare"
      data-selected={active.join(" ")}
      aria-labelledby="si-compare-title"
    >
      <div className="card-head">
        <h2 className="card-title" id="si-compare-title">
          Compare instances
        </h2>
        <span className="card-meta num">
          {active.length} of {MAX_COMPARE}
        </span>
      </div>

      {options.length === 0 ? (
        <p className="chart-empty">
          This cluster reports no instances, so R5.7&apos;s comparison has nothing to
          select.
        </p>
      ) : (
        <div className="segmented" role="group" aria-label="Instances to compare">
          {options.map((pod) => {
            const on = active.includes(pod);
            return (
              <button
                key={pod}
                type="button"
                aria-pressed={on}
                // R5.7's cap is the requirement's, so at five selected the sixth
                // instance is not selectable — and `disabled` says so rather than
                // swallowing the click.
                disabled={!on && active.length >= MAX_COMPARE}
                onClick={() => onToggle(pod)}
              >
                {pod}
              </button>
            );
          })}
        </div>
      )}

      <p className="card-note">
        R5.7 compares up to {MAX_COMPARE} instances on one chart, and R9.3&apos;s
        identity triple (namespace, cluster, pod) is what makes an instance nameable
        across scrapes. The selection is page state: R10.16&apos;s URL grammar has no
        slot for it.
      </p>
    </section>
  );
}

/* ── R5.5's replication section ─────────────────────────────────────────────── */

/* R5.5 (requirements.md:129) leaves two things unspelled, and both answers are
 * visible in the DOM, so they are stated here rather than discovered in a diff.
 *
 * 1. WHAT "EMPTY" RENDERS AS. The sentence's own words are "an empty replication
 *    section with an explanation (not a broken chart)", which rules out the two
 *    readings it does not name: the section is not *absent* on a single-instance
 *    cluster — the sentence says it renders — and it does not render the lone
 *    instance as a one-node topology, because a topology is a set of replication
 *    relationships and this cluster has none. The card is always present, its
 *    table is empty, and the sentence beside it says why empty is the correct
 *    answer rather than a missing one. That is R10.12's rule for this exact input
 *    (requirements.md:209 names "a single-instance cluster" as one of the four
 *    states the reference environment guarantees) and R10.13's
 *    (requirements.md:210) is the same rule on the other axis: "no chart renders
 *    as a blank box without a one-line explanation". R10.5
 *    (requirements.md:202) is the row that puts this card on the page at all —
 *    "Plus the R5.1 summary cards, a replication topology view sourced from S4
 *    (R5.5), and instance chips with roles" — and the card sits where that
 *    sentence puts it, between the summary cards and the rest of R10.10's body.
 *
 * 2. WHERE `replicationInfo[]` COMES FROM. Not from the contract.
 *    `web/src/api/types.ts` mirrors `internal/api/dto/*.go` field-for-field
 *    (R16.8) and has no replication type in it: the only string in the file
 *    containing the word is `replicationTLSSecret` (`web/src/api/types.ts:250`),
 *    a certificate secret name. The Go side says the same outright —
 *    `internal/collector/replication.go:140` — "there is no replicationInfo
 *    reader in the tree to declare". So the prop below is optional, the page
 *    passes nothing, and the entry type is declared here rather than in
 *    `web/src/api/types.ts`. That is the interim-type rule requirements.md:207
 *    prescribes for exactly this hole — "declare the type in the component from
 *    the requirement's own sentence, mark it the standing ask on A2, and move it
 *    to `web/src/api/types.ts` when the Go DTO does" — with
 *    `web/src/components/ResourceLoadPanel.tsx:59-64` as the shipped precedent.
 *    Inventing the shape in `types.ts` ahead of the Go DTO is the class R16.8
 *    mints rows from, so the type lives here and moves when the DTO does.
 *
 *    What the contract does carry is the topology's *shape*: `instances`
 *    (`web/src/api/types.ts:377`), `currentPrimary` (`web/src/api/types.ts:385`)
 *    and `instanceList` (`web/src/api/types.ts:400`), each pod carrying its own
 *    `role` (`web/src/api/types.ts:205`, the `InstanceRole` union at
 *    `web/src/api/types.ts:198`). So the section renders the topology from S1 and
 *    names S4 as the missing source of the streaming columns, instead of
 *    rendering replica relationships the API has never returned.
 *
 * The measured shape of "empty", from the captured S4 documents. The
 * two-instance cluster's document has 27 keys and names `replicationInfo`
 * (`testdata/pg-status/ai-api-gateway__rev-proxy-pg-2__8000.json:1`) — the "27
 * verified fields" R5.5's sentence counts. The captured document for the cluster
 * that sentence names, cookbook, has 24, and the three it lacks are
 * `replicationInfo`, `replicationSlotsInfo` and `lastFailedWAL`. So on a
 * single-instance cluster "empty" is not an empty array on the wire, it is the
 * key's absence — Go's `omitempty` on a nil slice — and a reader looking only at
 * that field cannot tell "no replicas" from "not collected". Which is why the
 * explanation is built from the cluster's instance count and not from the
 * array's presence: the count is what makes a cluster single-instance, and the
 * array's absence is the consequence being reported, not the diagnosis.
 */

/** One entry of S4's `replicationInfo[]`, the array R5.5 names as the topology's
 *  source.
 *
 *  The field set and their spellings come from the captured document itself, not
 *  from a guess: eleven fields, all of them strings. `applicationName` and
 *  `state` are the two the section joins on and renders, so they are required;
 *  the nine after them are `omitempty` strings on the Go side, where an empty
 *  value is absent from the document rather than `""`, which is why they are
 *  optional here — the same reason `currentPrimary` (`web/src/api/types.ts:385`)
 *  is `string | undefined` and not `string`.
 *
 *  This is the interim type, declared in the component and not in
 *  `web/src/api/types.ts`, for the reason in the block above. */
export interface ReplicationInfoEntry {
  /** The replica's `application_name`, which for a CNPG cluster is its pod name
   *  (`rev-proxy-pg-1`) — the value that joins an entry to an instance row. */
  applicationName: string;
  /** PG's own streaming vocabulary (`streaming`, `startup`, `catchup`, `backup`,
   *  `stopping`, `quorumcatchup`). `string`, not a union: a PG release can add a
   *  member and the mirror's job is to render the unfamiliar answer, not to
   *  refuse to compile it. */
  state: string;
  receivedLsn?: string;
  writeLsn?: string;
  flushLsn?: string;
  replayLsn?: string;
  /** PG's `HH:MM:SS[.uuuuuu]` duration strings, passed through. R10.21's rule
   *  governs instants and their zone; a lag is a duration, so there is no zone to
   *  render and no `formatTimestamp` call to make. */
  writeLag?: string;
  flushLag?: string;
  replayLag?: string;
  /** `async` | `quorum` | `sync` | `potential`, same reasoning as `state`. */
  syncState?: string;
  syncPriority?: string;
}

/** The three shapes R5.5's sentence covers. `single-instance` is the one it
 *  names; `topology` is the one it names for every other cluster;
 *  `no-instances` is the residue — a cluster whose pod list is empty has no
 *  replication either, and rendering an empty table for it would be the blank box
 *  R10.13 forbids. */
export type ReplicationLayout = "no-instances" | "single-instance" | "topology";

/** One pod's place in the topology, plus the S4 entry that describes its
 *  streaming state when the payload carries one. */
export interface ReplicationRow {
  /** The pod name — R9.3's identity triple's third element. */
  pod: string;
  /** `InstanceView.role` (`web/src/api/types.ts:205`) verbatim. `""` when the pod
   *  has no role yet — freeidp-pg-2's state while it is Pending — which is a
   *  third answer besides the union's three and renders as the null glyph rather
   *  than being invented as a replica. */
  role: string;
  /** The `replicationInfo[]` entry whose `applicationName` is this pod. Absent
   *  whenever the payload carries no S4 data, which today is always. */
  streaming?: ReplicationInfoEntry;
}

/** What the section renders: the shape, the rows, and the sentence. */
export interface ReplicationView {
  layout: ReplicationLayout;
  /** The pods the table lists. Empty for the two degenerate layouts — that
   *  emptiness is the requirement's deliverable, not a render that went missing. */
  rows: ReplicationRow[];
  /** The one-line explanation R10.13 requires beside an empty render, and the
   *  source R10.12 requires beside a populated one. One string, both jobs. */
  note: string;
}

/** The section's content for a cluster, derived rather than stored so the page
 *  and its test read the same answer — the pattern `summaryCardValue`
 *  (`web/src/pages/SystemInsights.tsx:283`) and `compareOptions`
 *  (`web/src/pages/SystemInsights.tsx:519`) set for the page's other two cards.
 *
 *  The pod list decides the layout and `spec.instances` only confirms it: a CR
 *  that claims two instances and lists one renders as a topology carrying the
 *  mismatch, not as single-instance, because "single-instance" is a claim about
 *  the cluster and those two counts are the only evidence the contract offers for
 *  it. Agreement is what licenses the empty table. */
export function replicationView(
  cluster: FleetRow,
  replicationInfo: readonly ReplicationInfoEntry[] = [],
): ReplicationView {
  const pods = cluster.instanceList;
  const byPod = new Map(replicationInfo.map((e) => [e.applicationName, e]));

  if (pods.length === 0) {
    const claim =
      cluster.instances > 0 ? ` while spec.instances says ${cluster.instances}` : "";
    return {
      layout: "no-instances",
      rows: [],
      note: `${cluster.name} reports no instances${claim}, so there is no replication to render and none to infer.`,
    };
  }

  if (pods.length === 1 && cluster.instances === 1) {
    // R5.5's named case. The table is empty and the sentence is the content.
    return {
      layout: "single-instance",
      rows: [],
      note:
        `${cluster.name} runs one instance (${pods[0]?.name ?? "unnamed"}) and has no replicas, ` +
        "so its replication set is empty by shape: a single-instance cluster has nothing to " +
        "stream to. The section is empty because there is nothing in it, not because the read failed.",
    };
  }

  // Primary first, then payload order — the ordering rule `compareOptions`
  // (`web/src/pages/SystemInsights.tsx:519`) already applies to R5.7's selector,
  // reused so the two cards never disagree about which instance leads.
  const primary = cluster.currentPrimary;
  const ordered =
    primary !== undefined && pods.some((p) => p.name === primary)
      ? [
          ...pods.filter((p) => p.name === primary),
          ...pods.filter((p) => p.name !== primary),
        ]
      : [...pods];

  const rows: ReplicationRow[] = ordered.map((p) => ({
    pod: p.name,
    role: p.role ?? "",
    streaming: byPod.get(p.name),
  }));

  const mismatch =
    cluster.instances !== pods.length
      ? ` spec.instances says ${cluster.instances} and the pod list has ${pods.length}.`
      : "";
  const source =
    replicationInfo.length > 0
      ? "Streaming columns from S4's replicationInfo[]; the instance list itself is S1's."
      : "Streaming columns are empty: S4's replicationInfo[] is R5.5's preferred source and has no DTO yet, so this topology is S1's instance list and roles only.";
  return { layout: "topology", rows, note: `${source}${mismatch}` };
}

/** R5.5's card. Present on every render of a cluster whatever the cluster's
 *  shape — see the block above for why "absent" is the answer the requirement
 *  rules out. The markup is the page's own card shell (`card` / `card-head` /
 *  `card-title` / `card-meta` / `card-note`) and `table.data`
 *  (`web/src/styles/base.css:222`), so the section adds no rule to the
 *  stylesheet and no colour to the palette. */
function ReplicationSection({
  cluster,
  replicationInfo,
}: {
  cluster: FleetRow;
  replicationInfo?: readonly ReplicationInfoEntry[];
}): ReactElement {
  const view = replicationView(cluster, replicationInfo);
  return (
    <section
      className="card"
      data-panel="system-replication"
      data-layout={view.layout}
      aria-labelledby="si-replication-title"
    >
      <div className="card-head">
        <h2 className="card-title" id="si-replication-title">
          Replication
        </h2>
        {/* The count of replication relationships, not of pods: the
            single-instance cluster's answer is 0, and printing the 0 is what
            makes "empty" visible instead of merely implied. */}
        <span className="card-meta num">{view.rows.length}</span>
      </div>

      {view.rows.length > 0 && (
        <div className="table-wrap">
          <table className="data">
            <caption>{`${cluster.namespace}/${cluster.name}`}</caption>
            <thead>
              <tr>
                <th scope="col">Instance</th>
                <th scope="col">Role</th>
                <th scope="col">Streaming state</th>
                <th scope="col">Sync mode</th>
                <th scope="col">Replay lag</th>
              </tr>
            </thead>
            <tbody>
              {view.rows.map((row) => (
                <tr key={row.pod}>
                  <td>{row.pod}</td>
                  {/* An unassigned role renders as the null glyph
                      (`web/src/lib/format.ts:93`), never as a guessed one: the
                      contract says this pod has no role, and `—` is the only
                      cell that says so without inventing one. */}
                  <td>{row.role === "" ? NULL_VALUE : row.role}</td>
                  <td>{row.streaming?.state ?? NULL_VALUE}</td>
                  <td>{row.streaming?.syncState ?? NULL_VALUE}</td>
                  <td className="num">{row.streaming?.replayLag ?? NULL_VALUE}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      <p className="card-note">{view.note}</p>
    </section>
  );
}
