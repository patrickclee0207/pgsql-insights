/* The Fleet table (R10.4), and the one assertion its page suite cannot make.
 *
 * The component's header names the failure this file exists to catch: the body
 * used to be ten hardcoded `<td>`s written out in order while the header mapped
 * `COLUMNS`, so the day a `columns` prop arrived (R10.20's persisted selection)
 * the header would shrink and the body would not, putting every cell under the
 * wrong heading — "the worst kind of wrong, because nothing looks broken"
 * (`web/src/components/ClusterTable.tsx:11-20`). That shape is invisible to a
 * render that only counts rows; it takes a count *per row, against the same
 * array the header maps*. That count is the spine of this suite, and the subset
 * test in `ClusterTable rendering` is the one the file was written for.
 *
 * The rest is the component's own contract, in the order the header states it:
 *
 *   1. **The column set as data** — keys, labels, and the two flags
 *      (`numeric`, `required`) against `requirements.md:201`. `ColumnMenu.test.tsx:108`
 *      already pins `DEFAULTS.fleet` to `COLUMNS.map(c => c.key)`; this extends
 *      the pin to the labels and the flags, which that test reads but never
 *      checks.
 *   2. **`renderCell` per column** — which cell is the chip, which is the link,
 *      which is `—`, which carries the R1.2 tooltip. Asserted per column, the way
 *      `QueryTable.test.tsx` does for its own `QueryCell`, because a cell wired to
 *      the wrong field still renders *a* string and the DOM cannot tell them apart.
 *   3. **The R10.18 pair** — `data-density` plus `ROW_HEIGHT[density]` on the
 *      rows, and the two spacer rows with their `colSpan` and heights.
 *   4. **The R10.16 half** — the table owns no sort state: clicking a header
 *      changes nothing on screen until the parent re-renders with a new `state`.
 *
 * The row's click-through cite. The header used to attribute it to R10.19
 * (`web/src/components/ClusterTable.tsx:53`) — the *per-chart* interaction
 * contract (`requirements.md:216`, whose file list at
 * `docs/implementation/phases/phase-6.md:239` is six chart components and not
 * this one) — where the Fleet table's click-through is R10.4's sentence
 * (`requirements.md:201`). Filed in `2598c69` and corrected in the commit that
 * added this paragraph, so header and suite now cite the same requirement.
 *
 * The fixture is `FIXTURE_CLUSTERS` — `testdata/api/clusters.json` through
 * `toFleetResponse`, i.e. the bytes the Go endpoint emits plus the derived
 * `health`/`observedAt` — so every cell assertion runs against contract data.
 * The four reference clusters supply a healthy 2-instance row, a single-instance
 * row, and the two-reported/zero-serving `freeidp-pg` row that R1.2
 * (`requirements.md:62`) was written from.
 */

import { act, fireEvent, render, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { FIXTURE_CLUSTERS, FIXTURE_GENERATED_AT } from "../api/fixtures";
import { presentationFor } from "../api/health";
import type { ClusterMetrics, FleetRow } from "../api/types";
import { buildPath } from "../routes";
import { DEFAULT_STATE, type SortKey, type UrlState } from "../state/urlState";
import {
  COLUMNS,
  ClusterTable,
  instancesTooltip,
  pvcCell,
  renderCell,
  type Column,
} from "./ClusterTable";
import { ROW_HEIGHT } from "./VirtualList";
import {
  NULL_VALUE,
  formatDurationMs,
  formatNumber,
  formatPercent,
  formatSize,
  formatTimestamp,
} from "../lib/format";

const rows = FIXTURE_CLUSTERS;
/** 2 instances, 2 ready, 2 serving, PG17 — the boring healthy row. */
const gateway = rows.find((r) => r.namespace === "ai-api-gateway") as FleetRow;
/** 2 instances reported, 0 ready, 0 serving — R1.2's "a green cluster that is
 *  fully down", and the reason the Instances cell shows two numbers. */
const freeidp = rows.find((r) => r.namespace === "freeidp") as FleetRow;

/** A row with Phase 5's `metrics` populated.
 *
 *  Every fixture row carries `metrics: null` (the four reference clusters have
 *  no source that can answer — live-probe Finding 1), so the *populated* half of
 *  the four metric columns has no fixture. It is built here rather than in
 *  `fixtures.ts` because `metrics` is a presentation field, not a wire one
 *  (`web/src/api/types.ts:1010`), and the numbers below are chosen to be exactly
 *  representable so the formatter assertions can't fail on rounding: 1234 not
 *  1234.5, 71.5 not 71.25. */
const MEASURED: ClusterMetrics = {
  tps: 1234,
  p95LatencyMs: 1423,
  connectionsPct: 12.5,
  diskPct: 71.5,
  source: "cnpg_metrics",
  collectedAt: "2026-11-20T09:11:30Z",
};
const measured: FleetRow = { ...gateway, metrics: MEASURED };

/** `rows` with unique names, for the windowing tests.
 *
 *  The row key is `namespace/name`, so four fixture rows repeated would collide
 *  on the key and React would render only what it can key — the window would
 *  look wrong for a reason that has nothing to do with the window. */
function manyRows(n: number): FleetRow[] {
  return Array.from({ length: n }, (_, i): FleetRow => {
    const src = rows[i % rows.length] as FleetRow;
    return { ...src, name: `${src.name}-${i.toString(36)}` };
  });
}

const col = (key: SortKey): Column => COLUMNS.find((c) => c.key === key) as Column;

const state = (patch: Partial<UrlState> = {}): UrlState => ({ ...DEFAULT_STATE, ...patch });

/* ── the column set ──────────────────────────────────────────────────────── */

describe("the R10.4 column set", () => {
  it("is the ten columns the spec and the 1b row name, in the reading order the header states", () => {
    // `requirements.md:201` for the requirement's own list and
    // `docs/implementation/phases/phase-1.md:44` for the 1b-scoped subset
    // ("health, cluster, namespace, instances serving/reported, PG major,
    // age") — the array is that list plus the four Phase-5 metric columns R10.4
    // scopes to Phase 5. The order is part of the assertion: state first, then
    // identity, then shape, then metrics, then freshness.
    expect(COLUMNS.map((c) => c.key)).toEqual([
      "health",
      "name",
      "namespace",
      "instances",
      "pgMajor",
      "tps",
      "p95LatencyMs",
      "connectionsPct",
      "diskPct",
      "observedAt",
    ]);
    expect(COLUMNS.map((c) => c.label)).toEqual([
      "Health",
      "Cluster",
      "Namespace",
      "Instances",
      "PG",
      "TPS",
      "p95",
      "Conn %",
      "Disk %",
      "Observed",
    ]);
  });

  it("has unique keys", () => {
    const keys = COLUMNS.map((c) => c.key);
    expect(new Set(keys).size).toBe(keys.length);
  });

  it("makes exactly two columns required, one per reason R10.20's ColumnDef gives", () => {
    // `web/src/components/ColumnMenu.tsx:216`'s `normalizeSelection` re-adds
    // every required key to any selection, so the set it produces is a policy
    // decision and this is where it is pinned. `health` because it is what the
    // page is ordered by (`DEFAULT_STATE.sort`); `name` because it is the only
    // cell carrying the row's link — hide it and every row still looks fine
    // while the cluster detail page becomes unreachable.
    expect(COLUMNS.filter((c) => c.required).map((c) => c.key)).toEqual(["health", "name"]);
  });

  it("marks every figure-bearing column numeric, and the three words not", () => {
    // Right-align + tabular figures is a per-column fact the table must not
    // re-derive from the key's shape: `web/src/styles/base.css` styles the cell
    // through `.num`, so a missing flag is a number that silently left-aligns.
    expect(COLUMNS.filter((c) => c.numeric).map((c) => c.key)).toEqual([
      "instances",
      "pgMajor",
      "tps",
      "p95LatencyMs",
      "connectionsPct",
      "diskPct",
      "observedAt",
    ]);
    expect(COLUMNS.filter((c) => !c.numeric).map((c) => c.key)).toEqual([
      "health",
      "name",
      "namespace",
    ]);
  });
});

/* ── one cell of one row ─────────────────────────────────────────────────── */

describe("renderCell", () => {
  const onOpen = vi.fn();

  it("Health renders the chip, so the cell carries shape and word, not only colour (R10.23)", () => {
    const { container } = render(renderCell(freeidp, col("health"), onOpen));
    const chip = container.querySelector(".status-chip");
    expect(chip?.getAttribute("data-health")).toBe(freeidp.health);
    expect(chip?.textContent).toBe(presentationFor(freeidp.health).label);
  });

  it("Cluster is the row's only link, and its href is the router's own path (R10.4)", () => {
    const { container } = render(renderCell(gateway, col("name"), onOpen));
    const link = within(container).getByRole("link");
    // `web/src/routes.ts:484` is the builder the back button parses through;
    // a cell that hand-rolls a href the router cannot resolve is a link you can
    // click once and never come back to, so the cell's string is compared to
    // `buildPath`'s rather than to a literal.
    expect(link.getAttribute("href")).toBe(buildPath("cluster", `${gateway.namespace}/${gateway.name}`, null));
    expect(link.getAttribute("href")).toBe("/c/ai-api-gateway/rev-proxy-pg");
    expect(container.querySelectorAll("a")).toHaveLength(1);
  });

  it("percent-encodes the name it puts in the href", () => {
    // The fixture's names are DNS-1123 labels, where encoding is identity, so
    // the encoding itself needs a name that exercises it.
    const odd: FleetRow = { ...gateway, name: "rev proxy" };
    const { container } = render(renderCell(odd, col("name"), onOpen));
    expect(within(container).getByRole("link").getAttribute("href")).toBe(
      "/c/ai-api-gateway/rev%20proxy",
    );
  });

  it("a plain click goes through onOpen; a modifier click is left to the browser", () => {
    const { container } = render(renderCell(gateway, col("name"), onOpen));
    const link = within(container).getByRole("link");

    onOpen.mockClear();
    // fireEvent returns false when the handler called preventDefault — the
    // plain-click arm is the one that does.
    expect(fireEvent.click(link)).toBe(false);
    expect(onOpen).toHaveBeenCalledWith(`${gateway.namespace}/${gateway.name}`);

    onOpen.mockClear();
    expect(fireEvent.click(link, { metaKey: true })).toBe(true);
    expect(onOpen).not.toHaveBeenCalled();
  });

  it("Namespace renders the raw string and no link", () => {
    const { container } = render(renderCell(gateway, col("namespace"), onOpen));
    expect(container.textContent).toBe(gateway.namespace);
    expect(container.querySelector("a")).toBeNull();
  });

  it("Instances shows serving-of-reported, and its tooltip adds the third count (R1.2)", () => {
    // R1.2 (`requirements.md:62`) is a sentence about three numbers, and the
    // cell only shows two of them. The third lives in the tooltip, which is why
    // `instancesTooltip` is exported rather than inlined — see its own suite.
    const { container } = render(renderCell(freeidp, col("instances"), onOpen));
    expect(container.textContent).toBe(`${freeidp.servingInstances}/${freeidp.instances}`);
    expect(container.textContent).toBe("0/2");
    expect(container.querySelector("td")?.getAttribute("title")).toBe(instancesTooltip(freeidp));
  });

  it("PG renders the major version, and a null one renders the em dash, not 0", () => {
    const { container } = render(renderCell(gateway, col("pgMajor"), onOpen));
    expect(container.textContent).toBe(String(gateway.pgMajor));

    const unknown: FleetRow = { ...gateway, pgMajor: null };
    const empty = render(renderCell(unknown, col("pgMajor"), onOpen));
    expect(empty.container.textContent).toBe(NULL_VALUE);
  });

  it("the four metric columns render em dashes while their source has not run", () => {
    // R10.4's availability rule: "A column whose source phase has not run
    // renders `—`", and every fixture row has `metrics: null` because none of
    // the four reference clusters has a source that can answer. A zero here
    // would claim the collector ran and measured nothing.
    for (const key of ["tps", "p95LatencyMs", "connectionsPct", "diskPct"] as SortKey[]) {
      const { container } = render(renderCell(gateway, col(key), onOpen));
      expect(container.textContent).toBe(NULL_VALUE);
    }
  });

  it("the four metric columns each route their field through its own formatter", () => {
    // The assertion worth making is *which formatter a column uses*: TPS at
    // "1,234", p95 at "1.42 s" and Conn % at "12.5%" all come from the same
    // number formatted three ways, and a cell that swaps two of them still
    // renders a plausible figure. The formatters' own output is
    // `lib/format.test.ts`'s job; this pins the routing.
    const cases: [SortKey, string][] = [
      ["tps", formatNumber(MEASURED.tps)],
      ["p95LatencyMs", formatDurationMs(MEASURED.p95LatencyMs)],
      ["connectionsPct", formatPercent(MEASURED.connectionsPct)],
      ["diskPct", formatPercent(MEASURED.diskPct)],
    ];
    expect(cases.map(([k]) => k)).toEqual(["tps", "p95LatencyMs", "connectionsPct", "diskPct"]);
    for (const [key, expected] of cases) {
      const { container } = render(renderCell(measured, col(key), onOpen));
      expect(container.textContent).toBe(expected);
    }
    expect([
      formatNumber(MEASURED.tps),
      formatDurationMs(MEASURED.p95LatencyMs),
      formatPercent(MEASURED.connectionsPct),
    ]).toEqual(["1,234", "1.42 s", "12.5%"]);
  });

  it("Observed shows the local rendering and titles with the zoned one (R10.21)", () => {
    const { container } = render(renderCell(gateway, col("observedAt"), onOpen));
    const td = container.querySelector("td") as HTMLElement;
    expect(td.textContent).toBe(formatTimestamp(gateway.observedAt, { withZone: false }));
    expect(td.getAttribute("title")).toBe(formatTimestamp(gateway.observedAt, { withZone: true }));
    // The value is the envelope's `meta.generatedAt` denormalised onto the row
    // (`web/src/api/envelope.ts:1137`), not a per-cluster timestamp — the
    // cluster's own is `createdAt`.
    expect(gateway.observedAt).toBe(FIXTURE_GENERATED_AT);
  });

  it("every column produces exactly one td, so no arm returns a different element", () => {
    // The switch in `renderCell` is exhaustive over `Column["key"]`, which the
    // compiler checks; what it cannot check is that each arm returns a `<td>`.
    // A `<div>` there would still render, and inside a `<tbody>` it is markup
    // the browser repairs silently — the cell disappears rather than erroring.
    for (const c of COLUMNS) {
      const { container } = render(renderCell(gateway, c, onOpen));
      expect(container.children).toHaveLength(1);
      expect(container.children[0]?.tagName).toBe("TD");
    }
  });
});

/* ── the exported strings ────────────────────────────────────────────────── */

describe("instancesTooltip", () => {
  it("names all three of R1.2's counts, from the row that has them", () => {
    // R1.2's whole point is that the three counts disagree on freeidp-pg: 2
    // reported, 0 ready, 0 serving. A tooltip that interpolates the spec count
    // twice — the shape this function replaces — reads "2 ready, 0 serving of
    // 2" and the disagreement disappears.
    expect(instancesTooltip(freeidp)).toBe("0 ready, 0 serving of 2 (R1.2)");
    expect(instancesTooltip(gateway)).toBe("2 ready, 2 serving of 2 (R1.2)");
  });

  it("keeps the three numbers distinct for a row where they differ", () => {
    const partial: FleetRow = { ...gateway, instances: 3, readyInstances: 2, servingInstances: 1 };
    expect(instancesTooltip(partial)).toBe("2 ready, 1 serving of 3 (R1.2)");
  });
});

describe("pvcCell", () => {
  it("is the detail page's Storage cell, and formats a k8s quantity as-is", () => {
    // `web/src/pages/ClusterDetail.tsx:547` calls this now; it used to inline
    // `formatSize(p.size ?? null)`, which left the export with one caller — this
    // test — and the detail page's cell and this function were the same sentence
    // written twice. The duplicate is what `2598c69` filed and this commit folds;
    // the assertion stays because the cell's value is the contract's.
    expect(pvcCell("10Gi")).toBe(formatSize("10Gi"));
    expect(pvcCell("10Gi")).toBe("10Gi");
    expect(pvcCell(undefined)).toBe(NULL_VALUE);
    expect(pvcCell("")).toBe(NULL_VALUE);
  });
});

/* ── the table ───────────────────────────────────────────────────────────── */

describe("ClusterTable rendering", () => {
  const base = { onSort: vi.fn(), onOpen: vi.fn(), density: "compact" as const };

  it("renders one th per column and one td per column per row", () => {
    const { container } = render(<ClusterTable {...base} rows={rows} state={state()} />);
    const table = container.querySelector("table.data") as HTMLElement;
    const head = within(table).getAllByRole("row")[0] as HTMLElement;
    // `COLUMNS.length`, not a literal: the exact list is the column-set test's
    // job. Here the claim is about the count — every header has a column behind
    // it and every row has a cell per header.
    expect(within(head).getAllByRole("columnheader")).toHaveLength(COLUMNS.length);
    for (const row of rows) {
      const tr = container.querySelector(`tr[data-health="${row.health}"]`) as HTMLElement;
      expect(within(tr).getAllByRole("cell")).toHaveLength(COLUMNS.length);
    }
  });

  it("makes every header a sortable button, and marks the figure ones num", () => {
    // Unlike the Queries table, this one has no non-sortable column: every
    // column in `COLUMNS` is a member of `urlState.ts:37`'s `SortKey`, so all
    // ten get the button. The class spelling is asserted too — `sortable` is
    // what `web/src/styles/base.css` styles through (`th.sortable button`), and
    // a header that drops it renders an unstyled UA button.
    const { container } = render(<ClusterTable {...base} rows={[gateway]} state={state()} />);
    const head = within(container.querySelector("thead")!).getByRole("row");
    const headers = within(head).getAllByRole("columnheader");
    expect(headers).toHaveLength(COLUMNS.length);
    expect(within(head).getAllByRole("button")).toHaveLength(COLUMNS.length);
    for (const c of COLUMNS) {
      const th = headers.find((h) => h.textContent?.startsWith(c.label)) as HTMLElement;
      expect(th.className).toBe(c.numeric ? "sortable num" : "sortable");
    }
  });

  it("puts aria-sort and the caret on the active header only, and they match dir", () => {
    const { container, rerender } = render(<ClusterTable {...base} rows={[gateway]} state={state()} />);
    const head = within(container.querySelector("thead")!).getByRole("row");
    const health = within(head).getByRole("button", { name: "Health" }).closest("th") as HTMLElement;
    expect(head.querySelectorAll("[aria-sort]")).toHaveLength(1);
    expect(health.getAttribute("aria-sort")).toBe("descending");
    expect(health.querySelector(".caret")?.textContent).toBe("▼");
    // The caret is the visual twin of aria-sort, so it exists exactly where
    // aria-sort does and nowhere else.
    expect(container.querySelectorAll(".caret")).toHaveLength(1);

    rerender(<ClusterTable {...base} rows={[gateway]} state={state({ dir: "asc" })} />);
    const head2 = within(container.querySelector("thead")!).getByRole("row");
    expect(
      within(head2).getByRole("button", { name: "Health" }).closest("th")?.getAttribute("aria-sort"),
    ).toBe("ascending");
    expect(within(container.querySelector("thead")!).getByRole("row").querySelector(".caret")?.textContent).toBe("▲");
  });

  it("names the sort in the caption, which is what a screen reader announces", () => {
    const { container } = render(
      <ClusterTable {...base} rows={[gateway]} state={state({ sort: "tps", dir: "asc" })} />,
    );
    expect(container.querySelector("caption")?.textContent).toBe(
      "PostgreSQL clusters in the fleet, sorted by tps ascending",
    );
  });

  it("reports a header click as that column's key", () => {
    const onSort = vi.fn();
    const { container } = render(<ClusterTable {...base} rows={[gateway]} state={state()} onSort={onSort} />);
    const head = within(container.querySelector("thead")!).getByRole("row");
    fireEvent.click(within(head).getByRole("button", { name: "TPS" }));
    expect(onSort).toHaveBeenCalledWith("tps");
  });

  it("owns no sort state: a header click changes nothing until the parent re-renders (R10.16)", () => {
    // R10.16 puts sort in the URL, so the table must not keep its own copy — a
    // local copy is a second answer, and the two disagree the moment the URL
    // changes from anywhere else (back button, a link, the search box). The
    // proof is that clicking does nothing on its own.
    const { container, rerender } = render(<ClusterTable {...base} rows={[gateway]} state={state()} />);
    const before = within(container.querySelector("thead")!).getByRole("row");
    fireEvent.click(within(before).getByRole("button", { name: "TPS" }));
    expect(
      within(container.querySelector("thead")!).getByRole("row").querySelector("[aria-sort]")?.textContent,
    ).toContain("Health");

    rerender(<ClusterTable {...base} rows={[gateway]} state={state({ sort: "tps" })} />);
    expect(
      within(container.querySelector("thead")!).getByRole("row").querySelector("[aria-sort]")?.textContent,
    ).toContain("TPS");
  });

  it("marks the selected row and no other (R10.16's selected row)", () => {
    const { container } = render(
      <ClusterTable {...base} rows={rows} state={state({ row: `${gateway.namespace}/${gateway.name}` })} />,
    );
    const selected = container.querySelectorAll("tbody tr[data-selected]");
    expect(selected).toHaveLength(1);
    expect(selected[0]?.getAttribute("data-selected")).toBe("true");
    expect(selected[0]?.getAttribute("data-health")).toBe(gateway.health);
  });

  it("windows the rows and pads the rest with spacer rows (R10.18)", () => {
    // The numbers are `windowFor(200, 24, 640, 0, 6)`'s, not this file's
    // invention: 640/24 → 27 visible, +12 overscan → end 39, padBottom
    // (200-39)*24 = 3864. The page suites pin the same arithmetic for their own
    // tables; this is the Fleet table's share of R10.18's "every table".
    const many = manyRows(200);
    const { container } = render(<ClusterTable {...base} rows={many} state={state()} />);
    const body = container.querySelector("tbody")!;
    const dataRows = body.querySelectorAll("tr:not(.virtual-spacer)");
    expect(dataRows).toHaveLength(39);
    expect(dataRows[0]?.textContent).toContain(many[0]?.name);
    expect(dataRows[38]?.textContent).toContain(many[38]?.name);
    const spacer = body.querySelector("tr.virtual-spacer") as HTMLElement;
    expect(spacer.querySelector("td")?.getAttribute("colspan")).toBe(String(COLUMNS.length));
    expect(spacer.querySelector("td")?.style.height).toBe(`${(200 - 39) * ROW_HEIGHT.compact}px`);
  });

  it("re-windows when the scroller moves", () => {
    // 240px is 10 rows; minus the 6-row overscan the window leads with row 4,
    // and padTop is exactly the four rows above it. This is the half of R10.18
    // that a static render cannot show: a table that ignores `scrollTop` renders
    // the same 39 rows at every scroll position and still looks correct.
    const many = manyRows(200);
    const { container } = render(<ClusterTable {...base} rows={many} state={state()} />);
    const scroller = container.querySelector('[data-testid="cluster-table-scroll"]') as HTMLElement;
    act(() => {
      fireEvent.scroll(scroller, { target: { scrollTop: 240 } });
    });
    const dataRows = container.querySelectorAll("tbody tr:not(.virtual-spacer)");
    expect(dataRows[0]?.textContent).toContain(many[4]?.name);
    expect(container.querySelector<HTMLElement>("tr.virtual-spacer td")?.style.height).toBe("96px");
  });

  it("renders no spacer when everything fits, and no rows at all when there are none", () => {
    const fits = render(<ClusterTable {...base} rows={[gateway]} state={state()} />);
    expect(fits.container.querySelector(".virtual-spacer")).toBeNull();

    const empty = render(<ClusterTable {...base} rows={[]} state={state()} />);
    expect(empty.container.querySelector("tbody")?.children).toHaveLength(0);
    // The header survives an empty body: R10.12's empty state is StatePanel's
    // job, but a table that renders no columns when it has no rows would take
    // the column set down with it.
    expect(
      within(empty.container.querySelector("thead")!).getAllByRole("columnheader"),
    ).toHaveLength(COLUMNS.length);
  });

  it("renders a column subset with cells that match the headers, in order", () => {
    // THE test this file was written for. The header and the body are one map
    // over one `visible` array now; before that they were a map and a hardcoded
    // row, and a subset shrank the header while the body kept all ten cells —
    // every value under the wrong heading, with nothing on screen to say so.
    // So: the header list, the first row's cell list, and the spacer's colSpan
    // must all be the same two columns.
    const many = manyRows(60);
    const { container } = render(
      <ClusterTable
        {...base}
        rows={many}
        state={state()}
        columns={["name", "namespace", "not-a-column"]}
      />,
    );
    const head = within(container.querySelector("thead")!).getByRole("row");
    expect(within(head).getAllByRole("columnheader").map((th) => th.textContent)).toEqual([
      "Cluster",
      "Namespace",
    ]);
    const first = container.querySelector("tbody tr:not(.virtual-spacer)") as HTMLElement;
    expect(within(first).getAllByRole("cell").map((td) => td.textContent)).toEqual([
      many[0]?.name,
      many[0]?.namespace,
    ]);
    // The spacer follows the visible set, not `COLUMNS` — a spacer sized to the
    // full column set under a two-column header is the same bug in the spacers.
    // 60 rows at 24px in a 640px viewport: end 39, padBottom (60-39)*24 = 504.
    const spacer = container.querySelector("tr.virtual-spacer td") as HTMLElement;
    expect(spacer.getAttribute("colspan")).toBe("2");
    expect(spacer.style.height).toBe("504px");
  });

  it("carries the density onto the table and the rows (R10.18)", () => {
    const { container, rerender } = render(<ClusterTable {...base} rows={[gateway]} state={state()} />);
    expect(container.querySelector("table.data")?.getAttribute("data-density")).toBe("compact");
    expect(container.querySelector("tbody tr")?.getAttribute("style")).toContain(
      `height: ${ROW_HEIGHT.compact}px`,
    );
    rerender(<ClusterTable {...base} rows={[gateway]} state={state()} density="comfortable" />);
    expect(container.querySelector("table.data")?.getAttribute("data-density")).toBe("comfortable");
    expect(container.querySelector("tbody tr")?.getAttribute("style")).toContain(
      `height: ${ROW_HEIGHT.comfortable}px`,
    );
  });
});
