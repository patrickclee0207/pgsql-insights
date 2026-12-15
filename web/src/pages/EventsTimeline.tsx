/* R5.9's events timeline — R10.3's fourteenth page, and the last one
 * `web/src/routes.ts` still had at `component: null` outside R7.2's
 * recommendations.
 *
 * The route entry is `web/src/routes.ts:332-340` (`page: "events"`, `requirement:
 * "R5.9"`, `endpoint: "GET /api/v1/events"`, `path: "/c/:ns/:name/events"`);
 * `web/src/routes.ts:338`'s `component:` was `null` until this commit. The client mirror landed
 * first — `web/src/api/client.ts:1002` (`fetchEvents`) shipped in `c1acd9e` with
 * no page to mount it — so this file is the half that gives the route a body.
 *
 * ── the form, and why it is not a chart ─────────────────────────────────────
 *
 * R5.9 (requirements.md:133) asks for "one timeline per cluster" out of six
 * signal classes, and the obvious build — dots on a time axis, one hue per class
 * — is the one the dataviz skill talks most out of. `choosing-a-form`
 * ("Is it even a chart?") settles the form before colour, and its answer for data
 * that is *occurrences* rather than *measures* is a table: the row's job is to be
 * read, and the payload is a sentence (`EventView.detail`), which a dot cannot
 * carry. So the page is two things, both from that one table:
 *
 *   · a **KPI row of stat tiles**, one per class — its row for "a handful of
 *     headline numbers", and the same reading `base.css:1054`'s `.stat-row`
 *     already records for R3.9's statistics ("Tiles, not a chart: the skill's
 *     answer for a single number is a tile, not a plot"); and
 *   · the **event list**, newest first — which is the route's own default sort
 *     (`internal/api/events.go:130-131`'s `-at`) rendered, not re-derived.
 *
 * Nothing here draws a chart, so no chart library enters and IMPLEMENTATION.md §4
 * gains a row recording that rather than a library name.
 *
 * ── colour ──────────────────────────────────────────────────────────────────
 *
 * Six classes, six hues, assigned in slot order and nowhere else.
 * `EVENT_CLASSES` below pairs each class with `--series-1` … `--series-6` in the
 * order the Go const block lists them (`internal/collector/sink.go:162-178`),
 * which is the order R5.9's own sentence lists them in. `tokens.css:36-38` is the
 * rule that pairing obeys — "Slot order is the CVD-safety mechanism, not
 * cosmetic. Assign in order 1→8; a 9th series folds into 'Other', it is never a
 * generated hue" — and colour follows the *entity*, the class, never its rank in
 * this cluster's counts: a cluster whose backups outnumber its promotions does not
 * move `backup` to `--series-1`. Six series sit inside the ladder's 5-6 soft cap
 * (`choosing-a-form`), which asks for a legend or small multiples; the tile
 * row *is* the legend, because each of the six names itself in words beside its
 * swatch, and `marks-and-anatomy` is explicit that the legend is "the
 * dependable identity channel; never make the reader rely on color-matching
 * alone" while direct labels only "supplement" it. A separate legend box would be
 * a second copy of the same six names, which is R16.8's objection.
 *
 * The swatch is the skill's marker spec: `marks-and-anatomy` sets "Marker /
 * end-dot **>= 8px** (r >= 4), filled with the series color" and its line 16 gives
 * it "a **2px ring in the surface color**" — a `box-shadow` here, not a border,
 * because its line 19 forbids drawing a stroke around a mark. The class *text*
 * wears `--text-secondary`, never the hue: its line 56's "Text never wears the
 * data color …
 * Identity comes from the colored mark *beside* the text". That is also why the
 * swatch is not a `Glyph`: `StatusGlyph.tsx:41` reserves that primitive's token
 * for state ("never a series token: status colour is reserved for state"), and an
 * event class is a category, not a state.
 *
 * ── R5.10's other half: `not configured` is not `0` ─────────────────────────
 *
 * requirements.md:134 rules that an unmeasured card and a zero card are different
 * answers — "conflating them is how a product lies" — and the events payload is
 * ambiguous in exactly the way `deriveQueryPanelState`'s is. `Envelope` and `Meta`
 * carry no per-class configuration field, so an empty `data` cannot say whether
 * the producers were configured and silent or never configured at all. The
 * precedent for a page that needs a fact its payload does not carry is
 * `StatePanel.tsx:94-96`: the page takes it as a prop, defaults it to *unknown*,
 * and unknown renders the plain empty rather than guessing. `sourceConfigured`
 * below is that prop, generalised — one flag for the events surface rather than
 * one per class, because the server declares none per class and minting six
 * would be six inventions.
 * (every caller today) renders `0` per class, which is the honest default: the
 * rows are the proof when there are any, and their absence is not proof of a
 * switch.
 *
 * ── the rest ────────────────────────────────────────────────────────────────
 *
 * R10.21's stamp is `meta.generatedAt`, labelled, with the absolute UTC on hover —
 * the payload's field, not a per-row one, which is what `web/src/api/types.ts:1021`
 * says the envelope's `generatedAt` is for.
 *
 * R10.22's banner comes from `copyFor` (`web/src/components/StatePanel.tsx:912`)
 * with `EVENT_NOUN` (`web/src/api/envelope.ts:1543`), the noun `c1acd9e` left out
 * of the `*_NOUN` list while it added the payload the banner counts.
 *
 * The derivation lives *here*, not in `StatePanel.tsx`: `web/src/components/**` is
 * A6's (`docs/agents.md` §5), and `derivePoolersPanelState` is the tenth
 * per-payload derivation in a file that would need an eleventh for a page that is
 * not its own. `Poolers.tsx:274-286` set the precedent for the other half of the
 * same problem — extra props on the page rather than a widened shared type.
 *
 * No polling: R5.9 names no interval, and R10.8's 15 s belongs to Active Queries.
 */

import { useCallback, useEffect, useMemo, useRef, useState, type ReactElement } from "react";

import { fetchEvents, type ClientConfig, type EventsParams } from "../api/client";
import { EVENT_NOUN, partialBanner } from "../api/envelope";
import { FIXTURE_EVENTS } from "../api/fixtures";
import type { Envelope, EventView } from "../api/types";
import { buildPath, type PageProps } from "../routes";
import { TIME_RANGES, type TimeRange, type UrlState } from "../state/urlState";
import type { Phase } from "../state/useFleet";
import { formatNumber, formatTimestamp } from "../lib/format";
import { ShortcutHelp, useKeyboardShortcuts } from "../components/KeyboardShortcuts";
import {
  StatePanel,
  copyFor,
  type FetchPhase,
  type PanelCopy,
  type PanelState,
} from "../components/StatePanel";
import { clusterPairFrom, windowFrom } from "../components/RollupTable";

/* ── the class roster, and the colour each class wears ────────────────────── */

/** One of R5.9's six signal classes, its requirements wording, and its slot.
 *
 *  The set is closed: `internal/collector/sink.go:184`'s `ValidEventClass`
 *  rejects anything else, so a response cannot carry a seventh value
 *  `web/src/api/types.ts:1038` types the field as `string` rather than a union,
 *  so the renderer still needs an answer for one it does not know. That answer is
 *  `tokenForClass`'s `null`, and `EventRow` falls back to `--series-other`
 *  (`tokens.css:47`, the slot the palette reserves for series 9+) rather than
 *  dropping the row: a value the contract rejects is a bug to look at, and a row
 *  that fails to render hides the bug. */
export interface EventClassEntry {
  /** The wire value, spelled identically in Go, on the wire and in the
   *  document's `enum:` (`web/src/api/types.ts:1021`'s docblock is the record). */
  readonly class: string;
  /** R5.9's own words for it (requirements.md:133 lists the five), so the UI and
   *  the requirement never hold two names for one class — R16.8 again. */
  readonly label: string;
  /** The categorical slot, as a `var(--series-N)` reference. Never a hex. */
  readonly token: string;
}

/** The six, in the order `internal/collector/sink.go:162-178` declares them —
 *  which is the order requirements.md:133 lists them ("phase transitions from S1,
 *  Kubernetes events, fencing changes …, promotions …, and backup outcomes"), plus
 *  the cell's own sixth-class ruling adding `log-error`. Slot order is the
 *  assignment rule (`tokens.css:36-38`); this list is the entity order, and the
 *  two are aligned once, here, so no render path can re-derive either. */
export const EVENT_CLASSES: readonly EventClassEntry[] = [
  { class: "phase-transition", label: "Phase transitions", token: "var(--series-1)" },
  { class: "k8s-event", label: "Kubernetes events", token: "var(--series-2)" },
  { class: "fencing", label: "Fencing changes", token: "var(--series-3)" },
  { class: "promotion", label: "Promotions", token: "var(--series-4)" },
  { class: "backup", label: "Backup outcomes", token: "var(--series-5)" },
  { class: "log-error", label: "Log errors", token: "var(--series-6)" },
];

/** The slot a class wears, or `null` for a class outside the six. */
export function tokenForClass(class_: string): string | null {
  return EVENT_CLASSES.find((e) => e.class === class_)?.token ?? null;
}

/** The label a class wears, or the value itself for one outside the six. The
 *  raw string is the label rather than a guess at a nicer one: an unrecognised
 *  class should read as its own value so the bug is legible in the screenshot. */
export function labelForClass(class_: string): string {
  return EVENT_CLASSES.find((e) => e.class === class_)?.label ?? class_;
}

/* ── the counts the tiles show ─────────────────────────────────────────────── */

/** `data` → per-class counts, keyed by every class present.
 *
 *  Pure and exported so the test can compare the rendered tiles against a
 *  computed answer instead of against the fixture's own length — the failure mode
 *  S243 filed against `internal/api/events_test.go:99` is a test that asserts a
 *  constant equals the constant it came from, which cannot fail. Here the tiles
 *  render from this function's output, so a page that drops a class or
 *  double-counts one is caught by the comparison rather than by a literal.
 *
 *  Classes with no rows are *not* in this map — the tile row iterates
 *  `EVENT_CLASSES` and reads `0` from a missing key, which is what keeps R5.9's
 *  six on screen whether or not the payload has rows for each. */
export function countsByClass(env: Envelope<EventView>): Map<string, number> {
  const counts = new Map<string, number>();
  for (const row of env.data) {
    counts.set(row.class, (counts.get(row.class) ?? 0) + 1);
  }
  return counts;
}

/** `data` → the rows in the order the list renders them: newest first, which is
 *  the route's own default sort (`internal/api/events.go:130-131`, `-at`).
 *
 *  Sorted here rather than trusted from the server because the fixture arm returns
 *  the file verbatim (`web/src/api/client.ts:1001`'s docblock says the arm cannot
 *  disagree with the wire shape but also does not re-run the server's ORDER BY),
 *  and a timeline whose order is a property of the response rather than of the
 *  page is a timeline a fixture can render wrong. */
export function eventsForRender(env: Envelope<EventView>): readonly EventView[] {
  return [...env.data].sort((a, b) => b.at.localeCompare(a.at));
}

/* ── R10.12's states, and the rule that picks one ──────────────────────────── */

export interface EventsPanelInput {
  phase: FetchPhase;
  /** The last good payload, if any. Present during a background refetch. */
  events: Envelope<EventView> | null;
  /** Set when the fetch failed. */
  error?: string;
  /** R5.10's answer to "was this measured at all", for the reason
   *  `StatePanel.tsx:94-96` gives for `QueryPanelInput.extensionInstalled`: the
   *  payload cannot say it, so the page is told. `undefined` — every caller
   *  today — is *unknown*, and unknown renders the plain empty. */
  sourceConfigured?: boolean;
}

/** The events page's rule. Same shape as the ten derivations in
 *  `StatePanel.tsx`, one payload type apart, and the same reason they cannot share
 *  a body: `unavailable` here needs a fact `Meta` does not carry. */
export function deriveEventsPanelState(input: EventsPanelInput): PanelState {
  const { phase, events } = input;

  if (phase === "idle" || phase === "loading") {
    return events === null ? "loading" : "partial";
  }
  if (phase === "error") {
    return events === null ? "error" : "partial";
  }
  if (events === null) return "loading";
  if (events.data.length === 0) {
    // The two readings of an empty payload, and R5.10's rule that they are
    // different answers. Inside the zero-row branch because a populated payload
    // is proof the source answered, whatever its configuration says.
    return input.sourceConfigured === false ? "unavailable" : "empty";
  }
  if (partialBanner({ meta: events.meta, data: events.data }, EVENT_NOUN) !== null) {
    return "partial";
  }
  return "ready";
}

/** R10.12's copy table for this page. `unavailable` is R5.10's string — the
 *  requirement's own wording, "not configured", not a paraphrase of it. */
export const EVENTS_COPY: Record<Exclude<PanelState, "ready">, PanelCopy> = {
  loading: {
    title: "Loading events",
    body: "GET /api/v1/events is in flight for this cluster.",
  },
  empty: {
    title: "No events",
    body: "The events route answered, and this cluster has no events in the window.",
  },
  // `partial` is the one state whose wording is not the page's own: `copyFor`
  // (`web/src/components/StatePanel.tsx:912`) swaps in the composed banner
  // whenever there is a source, and every one of the ten tables there titles it
  // "Partial results" — a tenth name for the same state would be R16.8's
  // objection, so this one copies the house string.
  partial: {
    title: "Partial results",
    body: "Some namespaces have not reported yet. The rows shown are complete for the namespaces that have.",
  },
  // R5.10's `not configured`, verbatim, for the case R5.10 names: a source
  // switched off renders this string and not a `0`, because "we did not look" and
  // "there were none" are different answers.
  unavailable: {
    title: "Events not configured",
    body: "The events source is off, so there is nothing to count here. This is not a zero: the timeline has not been read.",
  },
  error: {
    title: "Events unavailable",
    body: "GET /api/v1/events failed.",
    action: "Retry",
  },
};

/* ── the page ──────────────────────────────────────────────────────────────── */

export type EventsTimelinePageProps = PageProps<Envelope<EventView>> & {
  /** R5.10's configured-or-not flag, for the reason `Poolers.tsx:274-286` gives
   *  for `metricsOverride`: `PageProps.fixtureOverride` is typed to the one
   *  payload the route names, and a page whose requirement spans a fact the
   *  envelope does not carry takes it as an extra prop rather than widening the
   *  shared type. */
  sourceConfigured?: boolean;
};

export function EventsTimelinePage(props: EventsTimelinePageProps): ReactElement {
  const { state } = props;

  // The params-identity contract (`Fleet.tsx:47-49`): a fresh params object per
  // render is a refetch per render.
  const params = useMemo(() => eventsParamsFrom(state), [state]);
  const { state: data, refresh } = useEventsFetch(props.cfg, params);

  // The prop wins over the fetched payload so R16.7's suite renders a named
  // fixture without a fetch; before the first response lands, the contract
  // fixture is what is on screen. Plain consts, above the early return.
  const resp: Envelope<EventView> = props.fixtureOverride ?? data.events ?? FIXTURE_EVENTS;
  const phase: FetchPhase = props.fixtureOverride !== undefined ? "ready" : data.phase;

  // R10.25's keyboard layer. One row per event, so the row track is the event
  // list; `Enter` has nothing to open — an event has no detail route — so the
  // hook no-ops it, as it does on Poolers and the rollup pages.
  const kb = useKeyboardShortcuts({
    rows: eventsForRender(resp).map((row) => `${row.class}@${row.at}`),
    timeRanges: TIME_RANGES,
    timeRange: state.range,
    onTimeRangeChange: (range) => props.onPatch({ range }),
  });

  // Every hook is above this line; `eventsParamsFrom` can return `null` and the
  // early return has to come after them.
  if (params === null) return <NoCluster {...props} />;

  const panel = deriveEventsPanelState({
    phase,
    events: resp,
    error: data.error ?? undefined,
    sourceConfigured: props.sourceConfigured,
  });

  // R10.22's composed wording: the page that served 2 of 7 events has to say so,
  // and the noun that counts the rows is `EVENT_NOUN`.
  const bannerCopy = copyFor(panel, { meta: resp.meta, data: resp.data }, EVENTS_COPY, EVENT_NOUN);

  if (panel !== "ready") {
    // `unavailable`, `empty`, `loading` and `error` each replace the content
    // block with their own named screen (R10.12), and `partial` keeps the list
    // below the banner — which is why `partial` is not in this branch's body but
    // is in its condition's set.
    if (panel !== "partial") {
      return (
        <div className="page" data-page="events">
          <PageHeader state={state} resp={resp} onPatch={props.onPatch} />
          <StatePanel
            state={panel}
            error={data.error ?? undefined}
            onAction={refresh}
            copy={EVENTS_COPY}
          />
        </div>
      );
    }
  }

  const counts = countsByClass(resp);
  const rows = eventsForRender(resp);

  return (
    <div className="page" data-page="events">
      <PageHeader state={state} resp={resp} onPatch={props.onPatch} />

      {bannerCopy !== null && (
        <div className="banner" role="status">
          <strong>{bannerCopy.title}</strong>
          <span>{bannerCopy.body}</span>
        </div>
      )}

      {/* R5.9's six classes, each with its count. This row is the legend: every
          series is named in words beside its swatch, which is what
          `marks-and-anatomy` asks for and what makes a second legend box a
          duplicate. Classes the payload does not carry render `0` rather than
          disappearing — the roster is the requirement's six, not the response's. */}
      <div className="stat-row" data-testid="class-tiles">
        {EVENT_CLASSES.map((entry) => (
          <div className="stat-tile" data-class={entry.class} key={entry.class}>
            <span className="stat-label">
              <ClassSwatch token={entry.token} />
              {entry.label}
            </span>
            <span className="stat-value">{formatNumber(counts.get(entry.class) ?? 0)}</span>
          </div>
        ))}
        {/* A class outside the six, if the server ever sends one: it gets a tile
            too, so the count and the list can never disagree. */}
        {[...counts.keys()]
          .filter((class_) => tokenForClass(class_) === null)
          .map((class_) => (
            <div className="stat-tile" data-class={class_} key={class_}>
              <span className="stat-label">
                <ClassSwatch token="var(--series-other)" />
                {labelForClass(class_)}
              </span>
              <span className="stat-value">{formatNumber(counts.get(class_) ?? 0)}</span>
            </div>
          ))}
      </div>

      <ol className="event-list">
        {rows.map((row) => (
          <EventRow row={row} key={`${row.class}@${row.at}`} />
        ))}
      </ol>

      {kb.helpOpen && <ShortcutHelp onClose={() => kb.setHelpOpen(false)} />}
    </div>
  );
}

/* ── one event ─────────────────────────────────────────────────────────────── */

/** The swatch: `marks-and-anatomy`'s >= 8px dot in the series colour, with the
 *  2px surface ring its line 16 asks for, drawn as a box-shadow so it is not a
 *  border. */
function ClassSwatch({ token }: { token: string }): ReactElement {
  return <span className="class-swatch" style={{ background: token }} aria-hidden />;
}

function EventRow({ row }: { row: EventView }): ReactElement {
  return (
    <li className="event-row" data-class={row.class}>
      <time className="event-time" dateTime={row.at} title={`${row.at} UTC`}>
        {formatTimestamp(row.at)}
      </time>
      <span className="event-class">
        <ClassSwatch token={tokenForClass(row.class) ?? "var(--series-other)"} />
        {labelForClass(row.class)}
      </span>
      <span className="event-reason">{row.reason}</span>
      {/* `subject` empty means the cluster itself (`web/src/api/types.ts:1021`'s
          docblock), which is a real answer and not a missing one — so it renders
          as the cluster, not as an empty cell. */}
      <span className="event-subject">{row.subject === "" ? "cluster" : row.subject}</span>
      <span className="event-detail">{row.detail}</span>
    </li>
  );
}

/* ── header ────────────────────────────────────────────────────────────────── */

function PageHeader({
  state,
  resp,
  onPatch,
}: {
  state: UrlState;
  resp: Envelope<EventView>;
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
          <span>Events Timeline</span>
        </p>
        {/* The exact nav label, which `web/src/routes.ts:334`'s `title` is. */}
        <h1 className="page-title">Events Timeline</h1>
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

/** URL state → the params `fetchEvents` takes.
 *
 *  `null` when the URL names no cluster or a malformed pair — `clusterPairFrom`'s
 *  rule, and the route is `scope: "cluster"` (`web/src/routes.ts:339`), so there
 *  is no fleet-wide form to fall back to.
 *
 *  `db`, `sort` and `cursor` are unmapped for the reasons `Poolers.tsx:562-566`
 *  gives for its own (`UrlState` has no per-database filter, its `SortKey` names
 *  the *fleet* table's columns, and paging is a route capability no page owns
 *  yet); the route's default sort is `-at` and the page renders newest-first
 *  either way (`eventsForRender`). */
export function eventsParamsFrom(
  state: UrlState,
  now: Date = new Date(),
): (EventsParams & { namespace: string; cluster: string }) | null {
  const pair = clusterPairFrom(state);
  if (pair === null) return null;
  return { ...pair, ...windowFrom(state, now) };
}

/* ── the fetch ─────────────────────────────────────────────────────────────── */

interface EventsFetchState {
  phase: Phase;
  events: Envelope<EventView> | null;
  error: string | null;
  /** True when a refresh is running over an existing payload (R10.22). */
  refreshing: boolean;
}

export interface UseEvents {
  state: EventsFetchState;
  /** Force a refresh (the error panel's Retry calls it; R16.7's suite calls it). */
  refresh: () => void;
}

/** The subject a `EventsParams` names: the cluster pair, and nothing else. The
 *  window is a query parameter and the subject is the cluster, so changing the
 *  range refetches the same cluster and the rows belonging to that cluster are the
 *  ones worth holding while the new frame is in flight. Exported so the suite can
 *  name the key it is testing. */
export function eventsKey(params: EventsParams): string {
  return `${params.namespace ?? ""}/${params.cluster ?? ""}`;
}

/** `fetchEvents` (`web/src/api/client.ts:1002`) behind R10.22's refetch envelope.
 *
 *  `usePoolersFetch`'s body (`Poolers.tsx:654`), inlined for the same reason
 *  `Poolers.tsx:59` gives (`web/src/state/` has no `useEvents` to import). The
 *  four rules that make a fetch correct rather than merely working: abort the
 *  previous request and abort on unmount, so a slow response for the cluster you
 *  navigated away from cannot overwrite the one you are on; R10.22's
 *  hold-previous pair, so a failed refresh keeps the last good frame and shows the
 *  banner instead of an error screen; `err instanceof Error ? err.message :
 *  String(err)`, so a `ContractError` surfaces as its own message instead of as
 *  `[object Object]` (the R16.8 bug class); and `params` in `load`'s dep list,
 *  which is why the caller memoises it. */
export function useEventsFetch(cfg: ClientConfig, params: EventsParams | null): UseEvents {
  const [state, setState] = useState<EventsFetchState>({
    phase: "idle",
    events: null,
    error: null,
    refreshing: false,
  });
  const abort = useRef<AbortController | null>(null);
  /** The payload and the subject it belongs to, as one value (R10.22): lets
   *  `load` read the previous frame without putting `state.events` in `load`'s own
   *  dep list, and the `key` half separates "refetch the same cluster with a new
   *  range" (hold the rows) from "navigate to a different cluster" (drop them). */
  const last = useRef<{ key: string | null; events: Envelope<EventView> | null }>({
    key: null,
    events: null,
  });

  const load = useCallback(async () => {
    abort.current?.abort();

    if (params === null) {
      last.current = { key: null, events: null };
      setState({ phase: "idle", events: null, error: null, refreshing: false });
      return;
    }

    const ctrl = new AbortController();
    abort.current = ctrl;
    const key = eventsKey(params);
    const held = last.current.key === key ? last.current : null;

    setState({
      phase: held?.events == null ? "loading" : "ready",
      events: held?.events ?? null,
      error: null,
      refreshing: held?.events != null,
    });

    try {
      const events = await fetchEvents(cfg, params, { signal: ctrl.signal });
      if (ctrl.signal.aborted) return;
      last.current = { key, events };
      setState({ phase: "ready", events, error: null, refreshing: false });
    } catch (err) {
      if (ctrl.signal.aborted) return;
      const message = err instanceof Error ? err.message : String(err);
      last.current = { key, events: held?.events ?? null };
      setState({
        phase: held?.events == null ? "error" : "ready",
        events: held?.events ?? null,
        error: message,
        refreshing: false,
      });
    }
  }, [cfg, params]);

  useEffect(() => {
    void load();
    return () => abort.current?.abort();
    // `load` is the only dep: the payload is read inside it through the ref, and
    // including it would re-run the effect on every state change it causes.
  }, [load]);

  return { state, refresh: () => void load() };
}

/* ── a URL that names no cluster ───────────────────────────────────────────── */

function NoCluster({ state, onPatch }: EventsTimelinePageProps): ReactElement {
  return (
    <section className="card">
      <div className="card-head">
        <h2 className="card-title">Events Timeline</h2>
      </div>
      <p className="card-note">
        {state.cluster === null
          ? "This URL does not name a cluster."
          : `“${state.cluster}” is not a namespace/name pair.`}{" "}
        GET /api/v1/events/{'{ns}'}/{'{name}'} takes a namespace and a cluster, so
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
