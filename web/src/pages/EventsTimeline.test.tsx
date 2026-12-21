/* R16.7's suite for R5.9's events timeline.
 *
 * The shape is `./Poolers.test.tsx`'s — layout, cells, header, R10.12 states,
 * params, fetch envelope — for the reason that file gives at its own top
 * (`./Poolers.test.tsx:5-8`): the contract each page suite states is one
 * contract, and a fifth spelling of it is a fifth place for the rules to drift.
 * `./ClientAddresses.test.tsx:359-391` is the single-payload precedent for the
 * banner pair; this file carries the same two cases with `EVENT_NOUN`
 * (`../api/envelope.ts:1570`), because the composed sentence counts events here
 * and a copied string would test the wrong noun.
 *
 * What this file has that the others do not comes from S243, a3's finding on
 * `internal/api/events_test.go` — the Go side's mirror of this payload asserts
 * seven constant-vs-constant facts, including a value compared to the constant
 * that produced it and a fixture list no assertion reads. The TS-side failure
 * mode is the same one and it is easy to write by accident: `expect(tiles).toBe
 * 5` next to a page that renders `EVENT_CLASSES.length` tiles passes whether or
 * not the counts are right. So the three functions that compute —
 * `countsByClass` (`./EventsTimeline.tsx:180`), `eventsForRender` (`:196`) and
 * `deriveEventsPanelState` (`:217`) — are each tested against a *constructed*
 * payload with a hand-written answer, and the rendered DOM is compared against
 * the function's output rather than against a literal copied from the fixture.
 * One of those comparisons found a bug while this file was being written:
 * `labelForClass` (`./EventsTimeline.tsx:162`) returned the entry's `class`
 * where its docblock promises its `label`, so every list row rendered `backup`
 * while the tile above it rendered `Backup outcomes` — two names for one class,
 * which is R16.8's objection in the page's own words. The test at §1 below is
 * the one that fails on the old body.
 */

import { act, fireEvent, render, renderHook, waitFor } from "@testing-library/react";

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { ClientConfig, EventsParams } from "../api/client";
import { FIXTURE_EVENTS } from "../api/fixtures";
import type { Envelope, EventView, Meta } from "../api/types";
import { EVENT_NOUN, partialBanner } from "../api/envelope";
import { buildPath } from "../routes";
import { DEFAULT_STATE, TIME_RANGES, type TimeRange, type UrlState } from "../state/urlState";
import { formatNumber, formatTimestamp } from "../lib/format";
import {
  EVENTS_COPY,
  EVENT_CLASSES,
  EventsTimelinePage,
  countsByClass,
  deriveEventsPanelState,
  eventsForRender,
  eventsKey,
  eventsParamsFrom,
  labelForClass,
  tokenForClass,
  useEventsFetch,
  type EventsTimelinePageProps,
  type EventsPanelInput,
} from "./EventsTimeline";

const CFG: ClientConfig = { source: "fixture", apiBase: "", fixture: "fleet", delayMs: 0 };
const HTTP: ClientConfig = { source: "http", apiBase: "", fixture: "fleet", delayMs: 0 };
const CLUSTER_ID = "ai-api-gateway/rev-proxy-pg";

/** The unstubbed fetch, so the http-arm suite can put it back
 *  (`./Poolers.test.tsx:59`). */
const realFetch = globalThis.fetch;

/** The URL this page is mounted from: `web/src/routes.ts:339`'s `scope:
 *  "cluster"` and `:340`'s `/c/:ns/:name/events`. */
const URL_STATE: UrlState = { ...DEFAULT_STATE, page: "events", cluster: CLUSTER_ID };

beforeEach(() => {
  try {
    globalThis.localStorage?.clear();
  } catch {
    // Accessing the property itself threw: storage is absent.
  }
});

function renderPage(overrides: Partial<EventsTimelinePageProps> = {}) {
  const onPatch = vi.fn();
  const props: EventsTimelinePageProps = {
    state: URL_STATE,
    onPatch,
    cfg: CFG,
    fixtureOverride: FIXTURE_EVENTS,
    ...overrides,
  };
  return { ...render(<EventsTimelinePage {...props} />), onPatch };
}

/** One `EventView`, so a test can build a payload without copying the fixture's
 *  prose into seven places. The `namespace`/`cluster` pair R8.4's third amendment
 *  makes mandatory defaults to the page's own mount cluster. */
function row(
  class_: string,
  at: string,
  reason = "R",
  detail = "d",
  subject = "s",
  namespace = "ai-api-gateway",
  cluster = "rev-proxy-pg",
): EventView {
  return { namespace, cluster, class: class_, at, reason, subject, detail };
}

/** The fixture with its payload and/or its meta replaced. Both are arguments
 *  because the two banner conditions live in `meta` while every other state
 *  lives in `data`, and a test that can only change one cannot build the case
 *  R10.22 names. */
function envelopeWith(data: readonly EventView[], meta: Partial<Meta> = {}): Envelope<EventView> {
  return { meta: { ...FIXTURE_EVENTS.meta, ...meta }, data: [...data] };
}

/* ── 1. the class roster (R5.9's six, and the colour each wears) ───────────── */

describe("EVENT_CLASSES / tokenForClass / labelForClass", () => {
  it("pairs the six classes with slots 1-6 in the order the Go const block lists them", () => {
    // The pairing is the requirement's content, so it is asserted as a table
    // rather than as a length. `internal/collector/sink.go:160-178` declares the
    // six in this order and `web/src/api/types.ts:1093`'s `EventView.class`
    // docblock repeats the same list; `tokens.css:36-38` ("Assign in order 1→8")
    // is the rule the token column obeys. A page that assigned hues by count —
    // `--series-1` to whichever class has the most rows — would keep every other
    // test here green and fail this one.
    expect(EVENT_CLASSES.map((e) => [e.class, e.token])).toEqual([
      ["phase-transition", "var(--series-1)"],
      ["k8s-event", "var(--series-2)"],
      ["fencing", "var(--series-3)"],
      ["promotion", "var(--series-4)"],
      ["backup", "var(--series-5)"],
      ["log-error", "var(--series-6)"],
    ]);
  });

  it("has a roster entry for every class the contract's fixture carries", () => {
    // The cross-check S243's file lacks: `web/src/api/fixtures.ts:216` imports
    // the payload from `testdata/api/events.json`, which is generated from the
    // Go DTO, so the fixture's class strings are the Go side's spelling. A class
    // that appears on the wire with no roster entry renders its raw value
    // (`labelForClass`'s `?? class_` arm) and this loop is what catches it.
    expect.assertions(FIXTURE_EVENTS.data.length * 2);
    for (const event of FIXTURE_EVENTS.data) {
      expect(tokenForClass(event.class), `${event.class} has a slot`).not.toBeNull();
      expect(
        labelForClass(event.class),
        `${event.class} has a label, not its raw wire value`,
      ).not.toBe(event.class);
    }
  });

  it("gives every roster entry the label its own row says", () => {
    // `labelForClass` once returned `entry.class` instead of `entry.label`, which
    // made it `class_ → class_` for every known class: a function that returns
    // its argument cannot fail, and the list rendered `backup` under a tile that
    // said `Backup outcomes`. This assertion is the one that fails on that body.
    for (const entry of EVENT_CLASSES) {
      expect(labelForClass(entry.class)).toBe(entry.label);
    }
  });

  it("returns null and the raw string for a class outside the six", () => {
    // `web/src/api/types.ts:1104` types the field as `string`, not as the Go
    // enum, so the renderer needs an answer for a value
    // `internal/collector/sink.go:184`'s
    // `ValidEventClass` would have rejected.
    expect(tokenForClass("wal-switch")).toBeNull();
    expect(labelForClass("wal-switch")).toBe("wal-switch");
  });
});

/* ── 2. the tiles' numbers, and the rows' order ────────────────────────────── */

describe("countsByClass / eventsForRender", () => {
  // A payload the fixture is not: three backups, one fencing change, and nothing
  // for the other three classes. Every assertion below is against this table, so
  // a page that reads `meta.total`, drops a class, or double-counts one fails.
  const HANDFUL = [
    row("backup", "2026-11-20T09:11:42Z"),
    row("backup", "2026-11-20T08:11:42Z"),
    row("backup", "2026-11-20T07:11:42Z"),
    row("fencing", "2026-11-20T09:08:03Z"),
  ];

  it("counts each class present and omits the classes absent", () => {
    const counts = countsByClass(envelopeWith(HANDFUL));
    expect([...counts.entries()].sort()).toEqual([
      ["backup", 3],
      ["fencing", 1],
    ]);
    expect(counts.has("promotion")).toBe(false);
  });

  it("renders a tile per class with the count the helper computed", () => {
    const env = envelopeWith(HANDFUL);
    const { container } = renderPage({ fixtureOverride: env });
    const counts = countsByClass(env);
    const tiles = [...container.querySelectorAll<HTMLElement>(".stat-tile")];
    // The roster's six, not the payload's two: the roster lists six classes and a
    // class with no rows still gets a `0` tile, because "none" and "not on the
    // page" are different answers (R5.10's rule, one level down).
    expect(tiles.map((t) => t.dataset.class)).toEqual(EVENT_CLASSES.map((e) => e.class));
    for (const tile of tiles) {
      expect(
        tile.querySelector(".stat-value")?.textContent,
        `${tile.dataset.class} tile`,
      ).toBe(formatNumber(counts.get(tile.dataset.class!) ?? 0));
    }
    // And the two numbers the payload actually has, spelled out, so the test
    // names its answer rather than only echoing the helper.
    expect(
      tiles.find((t) => t.dataset.class === "backup")?.querySelector(".stat-value")?.textContent,
    ).toBe("3");
    expect(
      tiles
        .find((t) => t.dataset.class === "phase-transition")
        ?.querySelector(".stat-value")?.textContent,
    ).toBe("0");
  });

  it("gives a class outside the six a tile in the Other slot", () => {
    // The tile row iterates the roster *plus* any class the payload carries that
    // the roster lacks, so the tiles and the list can never disagree about what
    // exists. `tokens.css:47`'s `--series-other` is the palette's own answer for
    // a series with no slot of its own.
    const env = envelopeWith([row("backup", "2026-11-20T09:11:42Z"), row("wal-switch", "…")]);
    const { container } = renderPage({ fixtureOverride: env });
    const tiles = [...container.querySelectorAll<HTMLElement>(".stat-tile")];
    expect(tiles).toHaveLength(EVENT_CLASSES.length + 1);
    const stray = tiles.find((t) => t.dataset.class === "wal-switch");
    expect(stray).toBeDefined();
    expect(stray?.querySelector(".stat-label")?.textContent).toBe("wal-switch");
    expect(stray?.querySelector(".class-swatch")?.getAttribute("style")).toContain(
      "var(--series-other)",
    );
  });

  it("renders the rows newest-first whatever order the payload sends", () => {
    // The fixture's five rows are already descending, so a page that rendered
    // `env.data` verbatim would pass a fixture-only test. This one shuffles.
    const shuffled = [
      row("k8s-event", "2026-11-20T08:57:20Z"),
      row("backup", "2026-11-20T09:11:42Z"),
      row("promotion", "2026-11-20T09:02:58Z"),
      row("fencing", "2026-11-20T09:08:03Z"),
    ];
    const expected = shuffled.map((r) => r.at).sort().reverse();
    const env = envelopeWith(shuffled);
    expect(eventsForRender(env).map((r) => r.at)).toEqual(expected);

    const { container } = renderPage({ fixtureOverride: env });
    expect([...container.querySelectorAll<HTMLElement>(".event-row")].map((li) =>
      li.querySelector("time")?.getAttribute("datetime"),
    )).toEqual(expected);
  });

  it("sorts a copy, leaving the envelope's array alone", () => {
    // `eventsForRender` is `[...env.data].sort(...)`. Sorting in place would
    // mutate a payload the header and the banner are also reading, and the
    // fixture arm hands out the contract object itself.
    const env = envelopeWith([row("a", "2026-01-02T00:00:00Z"), row("b", "2026-01-01T00:00:00Z")]);
    const before = [...env.data];
    eventsForRender(env);
    expect(env.data).toEqual(before);
  });
});

/* ── 3. the states R10.12 names ────────────────────────────────────────────── */

describe("deriveEventsPanelState", () => {
  const READY = envelopeWith(FIXTURE_EVENTS.data);
  const EMPTY = envelopeWith([]);

  const cases: [string, EventsPanelInput, string][] = [
    ["idle, no payload", { phase: "idle", events: null }, "loading"],
    ["loading, no payload", { phase: "loading", events: null }, "loading"],
    // R10.22's hold-previous pair: a refetch in flight over a payload is `partial`
    // (the banner says "still loading"), never a blank `loading` screen.
    ["loading, with a payload", { phase: "loading", events: READY }, "partial"],
    ["error, no payload", { phase: "error", events: null, error: "boom" }, "error"],
    ["error, with a payload", { phase: "error", events: READY, error: "boom" }, "partial"],
    ["ready, empty", { phase: "ready", events: EMPTY }, "empty"],
    // R5.10's `not configured` is not `0`, and it is reachable only from a
    // populated-or-empty payload plus the prop: the payload cannot say it.
    ["ready, empty, source off", { phase: "ready", events: EMPTY, sourceConfigured: false }, "unavailable"],
    ["ready, empty, source unknown", { phase: "ready", events: EMPTY, sourceConfigured: true }, "empty"],
    ["ready, populated, no banner", { phase: "ready", events: READY }, "ready"],
    [
      "ready, populated, banner composes",
      {
        phase: "ready",
        events: envelopeWith(FIXTURE_EVENTS.data, {
          failed: [{ namespace: "other", code: "Forbidden", message: "no RBAC" }],
        }),
      },
      "partial",
    ],
    ["ready, null payload", { phase: "ready", events: null }, "loading"],
  ];

  for (const [name, input, expected] of cases) {
    it(`maps ${name} to ${expected}`, () => {
      expect(deriveEventsPanelState(input)).toBe(expected);
    });
  }

  it("reads a banner from partialBanner, not from copyFor", () => {
    // `copyFor` (`web/src/components/StatePanel.tsx:912`) returns the table copy
    // whenever the banner does not compose, so `copyFor(...) !== null` is true for
    // every non-ready state and a derivation written that way returns `partial`
    // for every populated payload. The page must ask `partialBanner` directly, as
    // `StatePanel.tsx:498` does.
    const noBanner = envelopeWith([row("backup", "2026-11-20T09:11:42Z")]);
    expect(partialBanner(noBanner, EVENT_NOUN)).toBeNull();
    expect(deriveEventsPanelState({ phase: "ready", events: noBanner })).toBe("ready");
  });

  it("uses this page's copy table, not the fleet's", () => {
    const { container } = renderPage({ fixtureOverride: envelopeWith([]) });
    const panel = container.querySelector('.state-panel[data-state="empty"]');
    expect(panel).not.toBeNull();
    expect(panel?.textContent).toContain(EVENTS_COPY.empty.title);
    expect(panel?.textContent).not.toContain("No client addresses in this window");
    expect(container.querySelector(".event-list")).toBeNull();
  });

  it("says `not configured` in the unavailable copy (R5.10)", () => {
    // The requirement's own words, and the point of the prop: a source that is
    // off must not render a screen that says there were none.
    const { container } = renderPage({
      fixtureOverride: envelopeWith([]),
      sourceConfigured: false,
    });
    const panel = container.querySelector('.state-panel[data-state="unavailable"]');
    expect(panel?.textContent).toContain("Events not configured");
    expect(panel?.textContent).not.toContain("No events");
  });

  it("has copy for every state R10.12 names except ready", () => {
    // `EVENTS_COPY` is typed `Record<Exclude<PanelState, "ready">, PanelCopy>`, so
    // a missing key is a tsc error; what the type cannot say is that each entry is
    // *populated*. A page that ships `body: ""` for `loading` renders an empty
    // box and passes the type check.
    const keys = Object.keys(EVENTS_COPY).sort();
    expect(keys).toEqual(["empty", "error", "loading", "partial", "unavailable"]);
    for (const [state, copy] of Object.entries(EVENTS_COPY)) {
      expect(copy.title, `${state} title`).not.toBe("");
      expect(copy.body, `${state} body`).not.toBe("");
      if (state === "error") expect(copy.action, "error offers a Retry").toBe("Retry");
    }
  });
});

/* ── 4. R10.22's named case, and its easy twin ─────────────────────────────── */

describe("EventsTimelinePage — R10.22's banner", () => {
  it("renders the composed banner when the response is truncated *and* partial", () => {
    // The case the charter records as having been missed once for being tested
    // only in its easy form (`./Poolers.test.tsx:436-467`,
    // `./ClientAddresses.test.tsx:359-391`). Two rows served out of a `total` of
    // seven, a cursor for the rest, and a namespace that failed to sync: the
    // served count comes from `data.length` (`../api/envelope.ts:1525-1528`), never
    // from `meta.total` — reading `total` here would say "7 events served" above
    // a list of two, which is the bug the fleet suite shipped green.
    const env = envelopeWith(FIXTURE_EVENTS.data.slice(0, 2), {
      total: 7,
      truncated: true,
      nextCursor: "eyJvZmZzZXQiOjN9",
      failed: [{ namespace: "other", code: "Forbidden", message: "no RBAC on events" }],
    });
    const { container } = renderPage({ fixtureOverride: env });
    const banner = container.querySelector(".banner");
    expect(banner).not.toBeNull();
    expect(banner?.textContent).toContain("Partial results");
    expect(banner?.textContent).toContain("2 events served, more pages available");
    expect(banner?.textContent).not.toContain("7 events served");
    expect(banner?.textContent).not.toContain("2 clusters served");
    expect(banner?.textContent).toContain("1 namespace failed to sync: other (Forbidden)");
    // `partial` keeps the content below the banner — the other four states
    // replace it, which is why the list is still here.
    expect(container.querySelectorAll(".event-row")).toHaveLength(2);
    // And the string is the one the module composes, so the page cannot pass by
    // rendering its own paraphrase of it.
    expect(banner?.textContent).toContain(partialBanner(env, EVENT_NOUN)!);
  });

  it("does not read meta.truncated alone as a partial render", () => {
    // R8.10: `truncated` is a paging affordance, not a warning. Without this case
    // a page that banners on every truncated response passes the test above.
    const { container } = renderPage({
      fixtureOverride: {
        ...FIXTURE_EVENTS,
        meta: { ...FIXTURE_EVENTS.meta, truncated: true, nextCursor: "eyJvZmZzZXQiOjZ9" },
      },
    });
    expect(container.querySelector(".banner")).toBeNull();
    expect(container.querySelector(".event-list")).not.toBeNull();
  });

  it("shows the contract fixture while the first fetch is in flight", () => {
    const { container } = renderPage({ fixtureOverride: undefined, cfg: { ...CFG, delayMs: 60_000 } });
    expect(container.querySelectorAll(".event-row")).toHaveLength(FIXTURE_EVENTS.data.length);
  });

  it("keeps the rows under the banner when a refresh fails", async () => {
    // R10.22's hold-previous rule: a failed *refresh* renders the last good
    // payload plus the banner, never an error screen that blanks the list.
    globalThis.fetch = () => Promise.reject(new Error("GET /api/v1/events: 500"));
    try {
      const { container } = renderPage({ fixtureOverride: undefined, cfg: HTTP });
      const banner = await waitFor(() => {
        const found = container.querySelector(".banner");
        expect(found).not.toBeNull();
        return found!;
      });
      expect(banner.textContent).toContain("Partial results");
      expect(container.querySelectorAll(".event-row")).toHaveLength(FIXTURE_EVENTS.data.length);
    } finally {
      globalThis.fetch = realFetch;
    }
  });
});

/* ── 5. the header (R10.21, R10.15) ────────────────────────────────────────── */

describe("EventsTimelinePage — the header", () => {
  it("renders the shell and the exact route title", () => {
    const { container } = renderPage();
    expect(container.querySelector('[data-page="events"]')).not.toBeNull();
    // `web/src/routes.ts:334`'s `title`, which `routes.test.tsx` asserts for the
    // nav and this asserts for the page's `<h1>`.
    expect(
      container.querySelector("h1.page-title")?.textContent,
    ).toBe("Events Timeline");
  });

  it("stamps the payload's own generatedAt, local-zone with UTC on hover (R10.21)", () => {
    const { container } = renderPage();
    const meta = container.querySelector(".page-meta");
    const generatedAt = FIXTURE_EVENTS.meta.generatedAt;
    expect(meta?.textContent).toContain(`Data as of ${formatTimestamp(generatedAt)}`);
    expect(meta?.getAttribute("title")).toBe(`${generatedAt} UTC`);
  });

  it("offers the five R10.15 presets and patches the URL on change", () => {
    const { onPatch } = renderPage();
    const select = document.querySelector<HTMLSelectElement>(".page-actions select")!;
    expect([...select.querySelectorAll("option")].map((o) => o.value)).toEqual([...TIME_RANGES]);
    expect(select.value).toBe(URL_STATE.range);
    const next: TimeRange = "7d";
    fireEvent.change(select, { target: { value: next } });
    expect(onPatch).toHaveBeenCalledWith({ range: next });
  });

  it("links the breadcrumb back to the cluster the URL names", () => {
    const { container } = renderPage();
    const link = container.querySelector<HTMLAnchorElement>(
      `a.cluster-link[href="${buildPath("cluster", CLUSTER_ID, null)}"]`,
    );
    expect(link?.textContent).toBe(CLUSTER_ID);
  });

  it("renders the cluster itself for an event whose subject is empty", () => {
    // `web/src/api/types.ts:1117` says an empty `subject` means the cluster,
    // which is an answer and not a missing one — the fixture's phase-transition
    // row is exactly that case (`web/src/api/fixtures.ts:216`).
    const { container } = renderPage();
    const rowEl = [...container.querySelectorAll<HTMLElement>(".event-row")].find(
      (li) => li.dataset.class === "phase-transition",
    );
    expect(rowEl?.querySelector(".event-subject")?.textContent).toBe("cluster");
    expect(rowEl?.querySelector(".event-reason")?.textContent).toBe("ClusterHealthy");
    // The row's swatch wears its class's slot, so colour follows the entity and
    // not the row's position in the list.
    expect(rowEl?.querySelector(".class-swatch")?.getAttribute("style")).toContain(
      "var(--series-1)",
    );
  });
});

/* ── 6. a URL that names no cluster ────────────────────────────────────────── */

describe("EventsTimelinePage — a URL that names no cluster", () => {
  it("renders the no-cluster frame instead of the page", () => {
    const { container, onPatch } = renderPage({
      state: { ...DEFAULT_STATE, page: "events" },
      fixtureOverride: undefined,
    });
    expect(container.querySelector('[data-page="events"]')).toBeNull();
    expect(container.querySelector(".event-list")).toBeNull();
    fireEvent.click(document.querySelector(".btn")!);
    expect(onPatch).toHaveBeenCalledWith({ page: "fleet", cluster: null });
  });

  it("names a malformed cluster instead of hiding it", () => {
    const { container } = renderPage({
      state: { ...DEFAULT_STATE, page: "events", cluster: "rev-proxy-pg" },
      fixtureOverride: undefined,
    });
    expect(container.querySelector('[data-page="events"]')).toBeNull();
    expect(container.textContent).toContain("“rev-proxy-pg” is not a namespace/name pair.");
  });
});

/* ── 7. the params ─────────────────────────────────────────────────────────── */

describe("eventsParamsFrom / eventsKey", () => {
  const NOW = new Date("2026-11-23T12:00:00Z");

  it("splits the cluster pair into namespace and cluster", () => {
    const params = eventsParamsFrom({ ...DEFAULT_STATE, page: "events", cluster: CLUSTER_ID }, NOW);
    expect(params?.namespace).toBe("ai-api-gateway");
    expect(params?.cluster).toBe("rev-proxy-pg");
  });

  it("turns each preset into the window it names", () => {
    // The five `TIME_RANGES` and the seconds each is worth, from one fixed `now`
    // — the clock is a parameter precisely so this is assertable
    // (`web/src/components/RollupTable.tsx:344`).
    const expected: Record<TimeRange, string> = {
      "1h": "2026-11-23T11:00:00Z",
      "6h": "2026-11-23T06:00:00Z",
      "1d": "2026-11-22T12:00:00Z",
      "7d": "2026-11-16T12:00:00Z",
      "30d": "2026-10-24T12:00:00Z",
    };
    for (const range of TIME_RANGES) {
      const params = eventsParamsFrom(
        { ...DEFAULT_STATE, page: "events", cluster: CLUSTER_ID, range },
        NOW,
      );
      expect(params?.from).toBe(expected[range]);
      expect(params?.to).toBe("2026-11-23T12:00:00Z");
    }
  });

  it("rejects every cluster string that is not a namespace/name pair", () => {
    for (const cluster of ["noslash", "ns/", "/name", ""]) {
      expect(
        eventsParamsFrom({ ...DEFAULT_STATE, page: "events", cluster }, NOW),
        `"${cluster}" is not a pair`,
      ).toBeNull();
    }
    expect(eventsParamsFrom({ ...DEFAULT_STATE, page: "events", cluster: null }, NOW)).toBeNull();
  });

  it("keys on the cluster pair and nothing else", () => {
    const params = eventsParamsFrom(URL_STATE, NOW)!;
    expect(eventsKey(params)).toBe("ai-api-gateway/rev-proxy-pg");
    // The window is a query parameter, not the subject: changing the range
    // refetches the same cluster, and the rows belonging to that cluster are the
    // ones worth holding while the new frame is in flight.
    expect(eventsKey({ ...params, from: "2026-11-23T11:00:00Z" })).toBe(eventsKey(params));
    expect(eventsKey({ namespace: "postgres-operator", cluster: "postgres-operator-pg" })).toBe(
      "postgres-operator/postgres-operator-pg",
    );
  });
});

/* ── 8. useEventsFetch (S96's params identity, and the http arm) ───────────── */

describe("useEventsFetch", () => {
  const NOW = new Date("2026-11-23T12:00:00Z");
  const PARAMS_A: EventsParams = eventsParamsFrom(URL_STATE, NOW)!;
  const PARAMS_B: EventsParams = { namespace: "postgres-operator", cluster: "postgres-operator-pg" };

  afterEach(() => {
    globalThis.fetch = realFetch;
  });

  it("fetches once per params change, not once per render (S96)", () => {
    let calls = 0;
    const text = JSON.stringify(FIXTURE_EVENTS);
    globalThis.fetch = () => {
      calls += 1;
      return Promise.resolve({
        ok: true,
        status: 200,
        statusText: "OK",
        text: async () => text,
        json: async () => JSON.parse(text) as unknown,
      } as unknown as Response);
    };
    const { rerender } = renderHook(
      ({ cfg, params }: { cfg: ClientConfig; params: EventsParams | null }) =>
        useEventsFetch(cfg, params),
      { initialProps: { cfg: HTTP, params: PARAMS_A } },
    );
    // One request per load — one payload per route, unlike Poolers' pair. Three
    // renders with the same params, still one request.
    expect(calls).toBe(1);
    rerender({ cfg: HTTP, params: PARAMS_A });
    rerender({ cfg: HTTP, params: PARAMS_A });
    expect(calls).toBe(1);
    rerender({ cfg: HTTP, params: PARAMS_B });
    expect(calls).toBe(2);
  });

  it("parses the http response into the typed envelope", async () => {
    // The fixture arm returns the contract object, so it proves nothing about the
    // parse. This one hands the raw JSON over the http arm and asserts the hook's
    // payload deep-equals it — which is `parseEventView`'s field-for-field copy
    // (R16.8) being exercised, not just its existence.
    const synthetic = envelopeWith(
      [row("promotion", "2026-11-20T09:02:58Z", "RoleChanged", "promoted", "pgs-db-2")],
      { total: 1 },
    );
    const text = JSON.stringify(synthetic);
    let requested = "";
    globalThis.fetch = (input: RequestInfo | URL) => {
      requested = String(input);
      return Promise.resolve({
        ok: true,
        status: 200,
        statusText: "OK",
        text: async () => text,
        json: async () => JSON.parse(text) as unknown,
      } as unknown as Response);
    };
    const { result } = renderHook(() => useEventsFetch(HTTP, PARAMS_A));
    await act(async () => {
      await Promise.resolve();
    });
    // The full query string, not just the path: `search(params)` serialises every
    // param the route takes that the page sets (`web/src/api/client.ts:1004`), so
    // a page that dropped `namespace` from the request would still get a 200 and
    // a payload from the wrong scope.
    expect(requested).toBe(
      "/api/v1/events?namespace=ai-api-gateway&cluster=rev-proxy-pg" +
        "&from=2026-11-22T12%3A00%3A00Z&to=2026-11-23T12%3A00%3A00Z",
    );
    expect(result.current.state.phase).toBe("ready");
    expect(result.current.state.events).toEqual(synthetic);
  });

  it("surfaces a rejected fetch as its message, not as [object Object]", async () => {
    // The R16.8 bug class: `String(err)` on a non-Error is the contract, and a
    // page that stringifies an Error object into the banner shows
    // `Error: …`-shaped noise instead of the message.
    globalThis.fetch = () => Promise.reject(new Error("GET /api/v1/events: 500"));
    const { result } = renderHook(() => useEventsFetch(HTTP, PARAMS_A));
    await act(async () => {
      await Promise.resolve();
    });
    expect(result.current.state.phase).toBe("error");
    expect(result.current.state.error).toBe("GET /api/v1/events: 500");
    expect(result.current.state.events).toBeNull();
  });

  it("holds the previous payload while a same-subject refetch is in flight", async () => {
    const open: ((res: Response) => void)[] = [];
    const first = JSON.stringify(FIXTURE_EVENTS);
    globalThis.fetch = (input: RequestInfo | URL) =>
      new Promise<Response>((resolve) => {
        if (String(input).includes("2026-11-22")) {
          resolve({
            ok: true,
            status: 200,
            statusText: "OK",
            text: async () => first,
            json: async () => JSON.parse(first) as unknown,
          } as unknown as Response);
        } else {
          open.push(resolve);
        }
      });
    const { result, rerender } = renderHook(
      ({ params }: { params: EventsParams }) => useEventsFetch(HTTP, params),
      { initialProps: { params: PARAMS_A } },
    );
    await act(async () => {
      await Promise.resolve();
    });
    expect(result.current.state.events).toEqual(FIXTURE_EVENTS);

    // The page memoises `params` with `useMemo(..., [state])`, so patching any
    // *other* URL param hands over a new object for the same cluster. The rows
    // must stay put while the new window is in flight.
    rerender({ params: { ...PARAMS_A, from: "2026-11-23T11:00:00Z" } });
    expect(result.current.state.phase).toBe("ready");
    expect(result.current.state.events).toEqual(FIXTURE_EVENTS);
    expect(result.current.state.refreshing).toBe(true);
    await act(async () => {
      open[0]!(
        (() => {
          const body = envelopeWith([row("backup", "2026-11-23T10:00:00Z")], { total: 1 });
          const t = JSON.stringify(body);
          return {
            ok: true,
            status: 200,
            statusText: "OK",
            text: async () => t,
            json: async () => JSON.parse(t) as unknown,
          } as unknown as Response;
        })(),
      );
    });
    expect(result.current.state.events?.data).toHaveLength(1);
  });

  it("refresh() re-runs the load", async () => {
    let calls = 0;
    const text = JSON.stringify(FIXTURE_EVENTS);
    globalThis.fetch = () => {
      calls += 1;
      return Promise.resolve({
        ok: true,
        status: 200,
        statusText: "OK",
        text: async () => text,
        json: async () => JSON.parse(text) as unknown,
      } as unknown as Response);
    };
    const { result } = renderHook(() => useEventsFetch(HTTP, PARAMS_A));
    await act(async () => {
      await Promise.resolve();
    });
    expect(calls).toBe(1);
    await act(async () => {
      result.current.refresh();
    });
    expect(calls).toBe(2);
  });
});
