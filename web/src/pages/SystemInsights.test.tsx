/* R10.10's page shell (`requirements.md:423`, `web/src/routes.ts:283-293`).
 *
 * The page has no chart and no fetcher yet — A3's ruling is that it renders
 * R10.12's unavailable state until Phase 7's DTO lands — so this file cannot
 * test a rendered chart. What it tests is the four inventories the requirement
 * states today, each of which is a contract the eventual chart has to honour:
 *
 * 1. **the shell** — `data-page`, the `<h1>` the route's `title:` promises
 *    (`web/src/routes.ts:285`), and R10.21's stamp pair. The `data-page`/`h1`
 *    pair is also what `routes.test.tsx`'s `IMPLEMENTED` row asserts now that
 *    A4 flipped it at `web/src/routes.ts:289`, so it is asserted
 *    here first — the same order `WaitEvents.test.tsx:8-11` sets.
 * 2. **R5.1's five cards** — the labels verbatim, and the one value the spec
 *    answers for a default deployment (`Log errors` → `not configured`, from
 *    R5.1's [A] clause plus R5.10's default `off`) against the four it does not
 *    (R10.4's `—`, with its source-pending marker), and the family each card
 *    joins — `requirements.md:343` clause (4)'s fourteen-member union, which
 *    A3's S151 filed because two of them joined `os` instead of `cpu`/`disk`.
 * 3. **R5.2/R5.3's eleven groups** — the tab strip's contents, order and
 *    selection, plus the R10.19 rule that each tab's hover text is derived from
 *    the same table that renders its label.
 * 4. **R5.6's toolbar and R5.7's selector** — three buttons with per-button
 *    reasons for being disabled, the zoom gesture stated in prose because it is
 *    not a button, and the compare-up-to-5 cap read out of the cluster's own
 *    `instanceList`.
 *
 * Rendered directly, not through `<App>`: the mount is `routes.test.tsx`'s to
 * assert, and `PageProps<T>` exists so a page test can pass the props the shell
 * will — `fixtureOverride` among them, which is how every case here pins a
 * payload. The cluster is read out of `FIXTURE_CLUSTERS[0]` rather than
 * retyped, so a fixture rename moves this file with it instead of turning it
 * red for the wrong reason (`EmptyStateCatalogue.test.tsx:34-39`'s rule).
 */

import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import type { ClientConfig } from "../api/client";
import { FIXTURE_CLUSTERS, FIXTURE_GENERATED_AT } from "../api/fixtures";
import type { Envelope, FleetRow, InstanceView, SystemGroupView } from "../api/types";
import { pgsiMetricsSystem } from "../components/ChartToolbar";
import { formatNumber, formatTimestamp, NULL_VALUE } from "../lib/format";
import { DEFAULT_STATE, type UrlState } from "../state/urlState";
import {
  cardSource,
  compareOptions,
  FULL_SYSTEM_ENVELOPE,
  METRIC_FAMILIES,
  METRIC_GROUPS,
  replicationView,
  SUMMARY_CARDS,
  summaryCardValue,
  SystemInsightsPage,
  defaultChartWindow,
  type ReplicationInfoEntry,
  type SummaryCard,
  type SystemInsightsPageProps,
} from "./SystemInsights";

const CFG: ClientConfig = { source: "fixture", apiBase: "", fixture: "fleet", delayMs: 0 };

/** The first fixture cluster, read rather than retyped: the page resolves the
 *  URL's `namespace/name` against `FIXTURE_CLUSTERS`, so the id and the row
 *  under test have to be the same object. */
const CLUSTER = FIXTURE_CLUSTERS[0] as FleetRow;
const CLUSTER_ID = `${CLUSTER.namespace}/${CLUSTER.name}`;

/** `/c/:ns/:name/system` (`web/src/routes.ts:290`) — `scope: "cluster"`, and the
 *  route takes no other params, so this is the whole URL. */
const URL_STATE: UrlState = { ...DEFAULT_STATE, page: "system", cluster: CLUSTER_ID };

function renderPage(overrides: Partial<SystemInsightsPageProps> = {}) {
  const onPatch = vi.fn();
  const props: SystemInsightsPageProps = {
    state: URL_STATE,
    onPatch,
    cfg: CFG,
    ...overrides,
  };
  return { ...render(<SystemInsightsPage {...props} />), onPatch };
}

/** A payload built over the groups named in the first argument. */
function systemEnvelope(
  groups: readonly string[],
  valueOf: (group: string, index: number) => number | null = (_g, i) => i * 100,
): Envelope<SystemGroupView> {
  const data: SystemGroupView[] = groups.map((group, i) => ({
    group,
    promql: `up{insights_group="${group}"}`,
    value: valueOf(group, i),
  }));
  return {
    data,
    meta: { generatedAt: FIXTURE_GENERATED_AT, total: data.length, truncated: false },
  };
}

/** A payload covering every group, so every grouped card has a row to read.
 *  Aliased from the page rather than rebuilt here: A4's `routes.test.tsx` mount
 *  imports the same export, and a third copy in this file would outlive the
 *  other two when the DTO lands. */
const FULL = FULL_SYSTEM_ENVELOPE;

/** The tile for a card label, so the test reads the pair the user sees rather
 *  than trusting the function in isolation. */
function tileFor(container: HTMLElement, label: string): Element | undefined {
  return Array.from(container.querySelectorAll(".stat-tile")).find(
    (t) => t.querySelector(".stat-label")?.textContent === label,
  );
}

/** The value a tile prints, including any marker it renders beside it. */
function tileValue(container: HTMLElement, label: string): string | undefined {
  return tileFor(container, label)?.querySelector(".stat-value")?.textContent ?? undefined;
}

/* ── 1. the shell ──────────────────────────────────────────────────────────── */

describe("SystemInsightsPage — the shell (R10.10, R10.21)", () => {
  it("renders the shell a cluster URL names", () => {
    const { container } = renderPage();
    expect(container.querySelector('[data-page="system"]')).not.toBeNull();
    // The heading text is the route table's `title:` at `web/src/routes.ts:285`,
    // read through the fixture rather than retyped here.
    expect(screen.getByRole("heading", { level: 1, name: "System Insights" })).toBeInTheDocument();
  });

  it("stamps the header from the payload when there is one (R10.21)", () => {
    const { container } = renderPage({ fixtureOverride: FULL });
    const meta = container.querySelector(".page-meta");
    expect(meta?.getAttribute("title")).toBe(`${FIXTURE_GENERATED_AT} UTC`);
    expect(meta?.textContent).toContain(formatTimestamp(FIXTURE_GENERATED_AT));
  });

  it("says so in the header when there is no payload, and prints no stamp", () => {
    const { container } = renderPage();
    const meta = container.querySelector(".page-meta");
    // R10.21's stamp is a timestamp; with no payload there is no timestamp to
    // stamp, so the attribute is absent rather than empty and the text carries
    // the sentence that says why.
    expect(meta?.hasAttribute("title")).toBe(false);
    expect(meta?.textContent).toBe("No system-metrics payload has been fetched for this cluster.");
  });

  it("shows no refresh indicator, because the page has no poll to advertise", () => {
    const { container } = renderPage({ fixtureOverride: FULL });
    // R10.8's widget prints a poll interval. This page has no fetcher, so
    // printing R5.8's 60 s would advertise a poll that never happens.
    expect(container.querySelector(".refresh-indicator")).toBeNull();
  });
});

/* ── 2. R5.1's five summary cards ──────────────────────────────────────────── */

describe("R5.1's summary cards", () => {
  it("renders the five cards with the requirement's own labels", () => {
    renderPage();
    expect(SUMMARY_CARDS).toHaveLength(5);
    for (const card of SUMMARY_CARDS) {
      expect(screen.getByText(card.label)).toBeInTheDocument();
    }
  });

  it("prints `not configured` for Log errors and the marked `—` for the other four", () => {
    // The one card the spec answers before the DTO exists: R5.1's [A] clause
    // sources it from R5.10 and says it renders `not configured` when
    // `--log-source=off`, and R5.10's flag defaults to off. The other four have
    // no answer yet, so they take R10.4's glyph (`19eb117:requirements.md:417`) — `—`
    // *with* its source-pending marker, never `0` and never the bare dash
    // A3's S150 (`docs/reviews/finding-index.md:220`) filed here.
    const { container } = renderPage();
    expect(container.querySelector(".stat-row")).not.toBeNull();
    for (const card of SUMMARY_CARDS) {
      const expected = card.key === "logErrors" ? "not configured" : NULL_VALUE;
      const pending = expected === NULL_VALUE;
      expect(summaryCardValue(card, null)).toBe(expected);
      const tile = tileFor(container, card.label) as Element;
      // `LoadSourcePending` renders the glyph *and* the marker inside
      // `.stat-value`, so a pending tile's text is `—R5.3`, not `—` alone —
      // which is the whole content of A3's S150.
      expect(tile.querySelector(".stat-value")?.textContent).toBe(
        pending ? `${expected}${cardSource(card)}` : expected,
      );
      expect(tile.querySelector(".pending-marker")?.textContent).toBe(
        pending ? cardSource(card) : undefined,
      );
    }
  });

  it("reads each card's value from its group's row once a payload exists", () => {
    const { container } = renderPage({ fixtureOverride: FULL });
    for (const card of SUMMARY_CARDS) {
      if (card.group === null) continue;
      // The row is found here independently of `summaryCardValue`, so the test
      // checks the pairing (card → group → row) rather than restating it.
      const row = FULL.data.find((v) => v.group === card.group) as SystemGroupView;
      expect(tileValue(container, card.label)).toBe(formatNumber(row.value));
    }
  });

  it("gives the CPU and Disk cards different numbers (A3's S151)", () => {
    // S151 (`docs/reviews/finding-index.md:221`): both cards said `group: "os"`,
    // so one `os` row answered R5.1's two OS cards with one string, and the
    // fixture builder's single `(group, index) => i * 100` meant no assertion
    // paired a card with a *distinct* OS value. They now join `cpu` and `disk`,
    // so a payload with per-family rows answers them separately.
    const payload = systemEnvelope(
      ["cpu", "memory", "disk", "network"],
      (_g, i) => 1000 + i * 7,
    );
    const { container } = renderPage({ fixtureOverride: payload });
    const cpu = SUMMARY_CARDS.find((c) => c.key === "cpu") as SummaryCard;
    const disk = SUMMARY_CARDS.find((c) => c.key === "disk") as SummaryCard;
    expect(cpu.group).toBe("cpu");
    expect(disk.group).toBe("disk");
    const cpuValue = tileValue(container, cpu.label);
    const diskValue = tileValue(container, disk.label);
    expect(cpuValue).toBe(formatNumber(1000));
    expect(diskValue).toBe(formatNumber(1014));
    expect(cpuValue).not.toBe(diskValue);
  });

  it("sources the four OS families from R5.3 and the ten DB ones from R5.2", () => {
    // The fourteen-member union `requirements.md:343` clause (4) rules, checked
    // through the table that types `SummaryCard.group` — the artifact the S151
    // ruling names, so the split is asserted, not just written down.
    const families = Object.entries(METRIC_FAMILIES);
    expect(families).toHaveLength(14);
    expect(families.filter(([, source]) => source === "R5.3").map(([key]) => key).sort()).toEqual([
      "cpu",
      "disk",
      "memory",
      "network",
    ]);
    expect(families.filter(([, source]) => source === "R5.2")).toHaveLength(10);
  });

  it("falls back to the marked `—` for a card whose family has no row", () => {
    // Since S151 the CPU card joins `cpu`, not `os`, so a payload with only the
    // section row leaves it without a value: R10.4's glyph with its marker,
    // naming R5.3 — the requirement that owns the family.
    const osOnly = systemEnvelope(["os"]);
    const { container } = renderPage({ fixtureOverride: osOnly });
    const cpu = SUMMARY_CARDS.find((c) => c.key === "cpu") as SummaryCard;
    expect(cpu.group).toBe("cpu");
    expect(summaryCardValue(cpu, osOnly)).toBe(NULL_VALUE);
    const cpuTile = tileFor(container, cpu.label) as Element;
    expect(cpuTile.querySelector(".stat-value")?.textContent).toBe(`${NULL_VALUE}R5.3`);
    expect(cpuTile.querySelector(".pending-marker")?.textContent).toBe("R5.3");

    // A3's S274 (`docs/reviews/finding-index.md:394`): the answer comes from the flag,
    // not the payload — R5.1's [A] clause with R5.10's default `off` answers
    // `not configured` either way, and a value leaves no room for R10.4's marker.
    const logErrors = SUMMARY_CARDS.find((c) => c.key === "logErrors") as SummaryCard;
    expect(summaryCardValue(logErrors, osOnly)).toBe("not configured");
    const tile = tileFor(container, logErrors.label) as Element;
    expect(tile.querySelector(".stat-value")?.textContent).toBe("not configured");
    expect(tile.querySelector(".pending-marker")).toBeNull();
  });
});

/* ── 3. R5.2 / R5.3's metric groups ────────────────────────────────────────── */

describe("R5.2 and R5.3's metric groups", () => {
  it("renders one tab per group, in the requirements' order", () => {
    const { container } = renderPage();
    const tabs = Array.from(
      container.querySelectorAll('[data-panel="system-tabs"] .segmented > button'),
    );
    expect(tabs).toHaveLength(METRIC_GROUPS.length);
    expect(tabs.map((t) => t.textContent)).toEqual(METRIC_GROUPS.map((g) => g.label));
  });

  it("keeps exactly one tab selected, and moves the selection on click", () => {
    const { container } = renderPage();
    const pressed = () =>
      Array.from(container.querySelectorAll('[data-panel="system-tabs"] button')).filter(
        (b) => b.getAttribute("aria-pressed") === "true",
      );
    expect(pressed().map((b) => b.textContent)).toEqual(["OS"]);

    const wal = screen.getByRole("button", { name: "WAL" });
    fireEvent.click(wal);
    expect(pressed().map((b) => b.textContent)).toEqual(["WAL"]);
    // The chart card follows the tab rather than keeping its own selection — the
    // one-chart-one-selection rule R10.10's single `metric` route implies.
    expect(container.querySelector('[data-panel="system-chart"]')?.getAttribute("data-group")).toBe(
      "wal",
    );
  });

  it("derives each tab's hover text from the table that renders its label (R10.19)", () => {
    const { container } = renderPage();
    for (const g of METRIC_GROUPS) {
      const tab = Array.from(container.querySelectorAll('[data-panel="system-tabs"] button')).find(
        (b) => b.textContent === g.label,
      );
      // One table for both the visible label and the tooltip: a tooltip with its
      // own wording would be a second copy of the answer.
      expect(tab?.getAttribute("title")).toBe(`${g.measures} · ${g.source}`);
    }
  });
});

/* ── 4. R5.6's toolbar and R5.7's selector ─────────────────────────────────── */

describe("R5.6's chart toolbar", () => {
  // The controls themselves — their labels, their disabled reasons, the CSV they
  // build, the link they make — are `ChartToolbar.test.tsx`'s. What is tested here
  // is the wiring: that the chart card renders one per chart, titled with the
  // group, and feeds it the fields the requirement names (the group's label, the
  // row's PromQL, the card's window).

  it("renders one toolbar inside the chart card, titled with the group", () => {
    const { container } = renderPage({ fixtureOverride: FULL });
    const card = container.querySelector('[data-panel="system-chart"]');
    const title = card?.querySelector("h2#si-chart-title")?.textContent ?? "";
    // The card's `aria-labelledby` points at the heading the toolbar renders, so
    // the heading has to keep the id the section names.
    expect(title.length).toBeGreaterThan(0);
    const toolbar = card?.querySelector('[data-role="chart-toolbar"]');
    expect(toolbar?.getAttribute("aria-label")).toBe(`${title} chart toolbar`);
    // R5.6's four controls, and the count is the requirement's: "per chart, not
    // per page" means the card has its own set, not the page's. Three are buttons
    // and one is a link, so the element count and the control count differ here —
    // the earlier page-level toolbar had three buttons and a sentence.
    expect(toolbar?.querySelectorAll("button, a").length).toBe(4);
    expect(toolbar?.querySelector('[data-role="zoom"]')).not.toBeNull();
    expect(toolbar?.querySelector('[data-role="download-png"]')).not.toBeNull();
    expect(toolbar?.querySelector('[data-role="download-csv"]')).not.toBeNull();
    expect(toolbar?.querySelector('[data-role="deep-link"]')).not.toBeNull();
  });

  it("links out with the row's own PromQL over the window the card holds", () => {
    const { container } = renderPage({ fixtureOverride: FULL });
    const card = container.querySelector('[data-panel="system-chart"]');
    const groupKey = card?.getAttribute("data-group") ?? "";
    const row = FULL.data.find((v) => v.group === groupKey);
    const link = card?.querySelector('[data-role="deep-link"]');
    // R10.10's ruling: this route is the R5.6 toolbar's external-link target, and
    // the page builds it from `SystemGroupView.promql` — the query the number came
    // from, not a page-level URL.
    expect(link?.tagName).toBe("A");
    expect(link?.getAttribute("href")).toBe(
      pgsiMetricsSystem(row?.promql ?? "", defaultChartWindow(FULL.meta.generatedAt)),
    );
  });

  it("disables the controls the payload cannot power, each naming what it needs", () => {
    const { container } = renderPage({ fixtureOverride: FULL });
    const card = container.querySelector('[data-panel="system-chart"]');
    // The plot and the series rows are Phase 7's, so PNG and CSV are inert here —
    // and R10.12's rule is that an inert control names the field it is missing
    // rather than sitting there doing nothing.
    for (const role of ["download-png", "download-csv"]) {
      const button = card?.querySelector<HTMLButtonElement>(`button[data-role="${role}"]`);
      expect(button?.disabled).toBe(true);
      expect(button?.getAttribute("title")).toMatch(/disabled, needs /);
    }
    // The zoom is enabled because the card holds a window to change, and the
    // status line under the plot states the gesture in prose (R5.6's first
    // control is a gesture, so it has a sentence as well as a button).
    expect(card?.querySelector<HTMLButtonElement>("button[data-role='zoom']")?.disabled).toBe(false);
    expect(card?.querySelector("[data-role='zoom-status']")?.textContent).toContain(
      "Drag-to-zoom is a gesture on the plot",
    );
  });

  it("disables the link too when the group has no row, so there is no PromQL", () => {
    const { container } = renderPage();
    // The other half of R10.12's pair: with no row there is no query to link with,
    // and the control says that instead of linking to an empty expression.
    const link = container.querySelector('[data-panel="system-chart"] [data-role="deep-link"]');
    expect(link?.tagName).toBe("SPAN");
    expect(link?.getAttribute("aria-disabled")).toBe("true");
    expect(link?.getAttribute("title")).toMatch(/disabled, needs /);
  });
});

describe("R5.7's compare selector", () => {
  const POD = CLUSTER.instanceList[0] as InstanceView;
  const SEVEN: FleetRow = {
    ...CLUSTER,
    currentPrimary: "pg-3",
    instanceList: Array.from({ length: 7 }, (_, i) => ({ ...POD, name: `pg-${i}` })),
  };

  it("caps the options at five and puts the primary first", () => {
    // R5.7's cap is the requirement's ("Compare up to 5 instances"), and R9.3's
    // identity triple is what makes a pod nameable at all.
    expect(compareOptions(SEVEN)).toEqual(["pg-3", "pg-0", "pg-1", "pg-2", "pg-4"]);
    const names = CLUSTER.instanceList.map((i) => i.name);
    const options = compareOptions(CLUSTER);
    expect(options.length).toBeLessThanOrEqual(5);
    // Same pods, reordered: the set is the payload's, and the primary leads it.
    // Asserting the array equals the payload order would restate the fixture and
    // miss the point — the fixture's primary is not its first pod.
    expect([...options].sort()).toEqual([...names].sort());
    expect(options[0]).toBe(CLUSTER.currentPrimary);
  });

  it("selects every offered instance by default and toggles one off", () => {
    const { container } = renderPage();
    const buttons = Array.from(
      container.querySelectorAll('[data-panel="system-compare"] .segmented > button'),
    );
    expect(buttons).toHaveLength(compareOptions(CLUSTER).length);
    expect(buttons.every((b) => b.getAttribute("aria-pressed") === "true")).toBe(true);

    fireEvent.click(buttons[0] as HTMLElement);
    expect(buttons[0]?.getAttribute("aria-pressed")).toBe("false");
    expect(buttons[1]?.getAttribute("aria-pressed")).toBe("true");
    expect(
      container.querySelector('[data-panel="system-compare"] .card-meta')?.textContent,
    ).toBe(`${compareOptions(CLUSTER).length - 1} of 5`);
  });
});

/* ── 5. R5.5's replication section ─────────────────────────────────────────── */

describe("R5.5's replication section", () => {
  // The single-instance cluster R5.5's own sentence names — "the `cookbook`
  // cluster is exactly this case" — read out of the fixture rather than rebuilt,
  // so the row under test is the one the page renders for that URL.
  const COOKBOOK = FIXTURE_CLUSTERS.find((c) => c.name === "cookbook-pg") as FleetRow;
  // The streaming entry the fixture's DTO has no field for. Every value is copied
  // from the captured S4 document for the cluster under test, so the join is
  // tested against the payload's real spelling and not a plausible one.
  const REPLICA_ENTRY: ReplicationInfoEntry = {
    applicationName: "rev-proxy-pg-1",
    state: "streaming",
    receivedLsn: "3A/FD017550",
    writeLsn: "3A/FD017550",
    flushLsn: "3A/FD017550",
    replayLsn: "3A/FD017550",
    writeLag: "00:00:00.001467",
    flushLag: "00:00:00.003898",
    replayLag: "00:00:00.003943",
    syncState: "quorum",
    syncPriority: "1",
  };

  /** The card, its layout, its rows and its sentence, in one read — so each test
   *  asserts the four things a caller can see rather than re-deriving the DOM. */
  function section(container: HTMLElement) {
    const card = container.querySelector('[data-panel="system-replication"]');
    return {
      card,
      layout: card?.getAttribute("data-layout"),
      rows: Array.from(card?.querySelectorAll("tbody tr") ?? []),
      note: card?.querySelector(".card-note")?.textContent ?? "",
    };
  }

  it("is present on the single-instance cluster, which is the whole requirement", () => {
    // Existence before content: of the three readings the docblock weighs, the one
    // a `return null` would ship is "absent", and it is the one the requirement's
    // wording rules out. A page that renders nothing here passes every other test
    // in this file.
    const { container } = renderPage({
      state: {
        ...DEFAULT_STATE,
        page: "system",
        cluster: `${COOKBOOK.namespace}/${COOKBOOK.name}`,
      },
      fixtureOverride: FULL,
    });
    expect(container.querySelector('[data-panel="system-replication"]')).not.toBeNull();
  });

  it("renders that cluster as an empty table whose note says why it is empty", () => {
    const { container } = renderPage({
      state: {
        ...DEFAULT_STATE,
        page: "system",
        cluster: `${COOKBOOK.namespace}/${COOKBOOK.name}`,
      },
      fixtureOverride: FULL,
    });
    const { card, layout, rows, note } = section(container);
    expect(layout).toBe("single-instance");
    expect(rows).toHaveLength(0);
    // The sentence is the deliverable, not a caption. It has to name the pod, say
    // the set is empty by shape, and say the read did not fail — the third of
    // those is what distinguishes "no replicas" from "not collected", which the
    // wire itself cannot: on this cluster the S4 key is absent, not empty.
    expect(note).toContain("cookbook-pg-1");
    expect(note).toMatch(/no replicas/);
    expect(note).toMatch(/not because the read failed/);
    // The card prints its own zero. Hiding the count would make the empty table
    // read as a card that forgot to fill in.
    expect(card?.querySelector(".card-meta")?.textContent).toBe("0");
  });

  it("renders a two-instance cluster's topology with the primary first", () => {
    const { container } = renderPage({ fixtureOverride: FULL });
    const { rows } = section(container);
    const pods = rows.map((r) => r.querySelector("td")?.textContent);
    // The fixture lists the replica first, so this order is the page's and not the
    // payload's — the same rule `compareOptions` applies to R5.7's selector, so
    // the two cards cannot disagree about which instance leads.
    expect(pods[0]).toBe(CLUSTER.currentPrimary);
    expect([...pods].sort()).toEqual(CLUSTER.instanceList.map((i) => i.name).sort());
  });

  it("leaves the streaming columns null and names the source that is missing", () => {
    const { container } = renderPage({ fixtureOverride: FULL });
    const { rows, note } = section(container);
    const cells = Array.from(rows[0]?.querySelectorAll("td") ?? []).map((c) => c.textContent);
    expect(cells).toHaveLength(5);
    // Instance and Role come from the contract; the three after them come from S4,
    // which has no DTO yet, so they render the null glyph and the note says which
    // source is absent rather than leaving three blank cells unexplained.
    expect(cells.slice(2)).toEqual([NULL_VALUE, NULL_VALUE, NULL_VALUE]);
    expect(note).toContain("S4's replicationInfo[]");
  });

  it("joins a replicationInfo entry to its pod on applicationName", () => {
    const view = replicationView(CLUSTER, [REPLICA_ENTRY]);
    const replica = view.rows.find((r) => r.pod === "rev-proxy-pg-1");
    expect(replica?.streaming?.state).toBe("streaming");
    expect(replica?.streaming?.replayLag).toBe("00:00:00.003943");
    // The join is by name, not by position: the primary is not itself a replica,
    // so it gets no entry, and an entry naming a pod the cluster does not have
    // would attach to nothing rather than to the row above it.
    expect(view.rows.find((r) => r.pod === "rev-proxy-pg-2")?.streaming).toBeUndefined();
    expect(view.note).toBe(
      "Streaming columns from S4's replicationInfo[]; the instance list itself is S1's.",
    );
  });

  it("renders an unassigned role as the null glyph, never as an invented replica", () => {
    // freeidp-pg-2 has no `role` while it is Pending. The contract's answer is
    // "not yet known", and the honest cell is the one that says so — defaulting it
    // to `replica` would invent a topology member the API never named.
    const { container } = renderPage({
      state: { ...DEFAULT_STATE, page: "system", cluster: "freeidp/freeidp-pg" },
      fixtureOverride: FULL,
    });
    const { rows } = section(container);
    const cell = rows
      .find((r) => r.querySelector("td")?.textContent === "freeidp-pg-2")
      ?.querySelectorAll("td")[1];
    expect(cell?.textContent).toBe(NULL_VALUE);
  });

  it("gives a cluster with no instances its own layout, not a blank table", () => {
    // R10.12's fourth state has no card of its own on this route, so the section
    // covers it here: a pod list with nothing in it has no replication either, and
    // the sentence reports which of the two counts is missing rather than
    // rendering an empty table and letting the reader guess.
    const view = replicationView({ ...CLUSTER, instances: 0, instanceList: [] });
    expect(view.layout).toBe("no-instances");
    expect(view.rows).toEqual([]);
    expect(view.note).toContain("reports no instances");
  });

  it("keeps a count mismatch a topology and puts the mismatch in the note", () => {
    // "single-instance" is a claim about the cluster, and the two counts are the
    // only evidence the contract offers for it. A CR that says three and lists two
    // has not made the claim, so the section renders the topology it can see and
    // reports the disagreement instead of picking a layout from one number.
    const view = replicationView({ ...CLUSTER, instances: 3 });
    expect(view.layout).toBe("topology");
    expect(view.note).toContain("spec.instances says 3 and the pod list has 2");
  });
});

/* ── 6. the no-cluster URL ─────────────────────────────────────────────────── */

describe("a URL with no cluster", () => {
  it("renders the NoCluster card and offers the way back", () => {
    const onPatch = vi.fn();
    const props: SystemInsightsPageProps = {
      state: { ...DEFAULT_STATE, page: "system", cluster: null },
      onPatch,
      cfg: CFG,
    };
    const { container } = render(<SystemInsightsPage {...props} />);
    expect(container.querySelector('[data-panel="no-cluster"]')).not.toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Back to Fleet" }));
    expect(onPatch).toHaveBeenCalledWith({ page: "fleet", cluster: null });
  });
});
