/* The shared table behind R3.7's three dimensions.go pages, and the one
 * assertion the three page suites cannot make for themselves.
 *
 * The file's header makes two promises, and this suite is where each one is
 * paid:
 *
 * 1. *"The labels are byte-identical to `TAG_COLUMNS`' entries for these keys;
 *    `RollupTable.test.tsx` asserts that, because a table that renames
 *    'Load by CPU' to 'CPU time' in one place is a rename no test catches."*
 *    That assertion is the `LOAD_COLUMNS`/`TAG_COLUMNS` pair below. It cannot
 *    live in `Tags.test.tsx` (that file asserts its own column set against its
 *    own `DEFAULTS`) and it cannot live in the three page suites (each would
 *    compare its own list against Tags', giving three copies of the same
 *    comparison and three ways for two of them to be stale). One test, one
 *    comparison, in the file that owns the shared list.
 * 2. *"the four R3.7 tables — Queries, Tags, Databases, Users, this one — name
 *    a load column one way."* The `LoadColumns` field list is the third
 *    vocabulary, so the test asserts the key list against the type's field
 *    order too, not just against Tags' labels.
 *
 * The rest is the component's own contract: `loadCellFor`'s formatter routing
 * (asserted per key against the formatter applied to the same field, so the
 * test pins *which formatter a column uses* and leaves the formatter's own
 * output to `lib/format.test.ts`), the windowing pair R10.18 requires (the
 * density attribute and the spacer rows), and the three params helpers the
 * header explains are here for lack of a better owner.
 */

import { act, fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";

import { FIXTURE_TAGS } from "../api/fixtures";
import type { LoadColumns, TagView } from "../api/types";
import { DEFAULTS } from "./ColumnMenu";
import { formatDurationMs, formatNumber, formatPercent, NULL_VALUE } from "../lib/format";
import { DEFAULT_STATE, TIME_RANGES, type TimeRange, type UrlState } from "../state/urlState";
import { TAG_COLUMNS } from "../pages/Tags";
import {
  LOAD_COLUMNS,
  RANGE_SECONDS,
  RollupTable,
  clusterPairFrom,
  isNumericColumn,
  labelFor,
  loadCellFor,
  trimMs,
  windowFrom,
  type RollupTableProps,
} from "./RollupTable";

/* ── the shared column set ─────────────────────────────────────────────────── */

describe("LOAD_COLUMNS — the shared nine", () => {
  it("labels each key exactly the way Tags.tsx labels it", () => {
    // The header's promise, verbatim. `TAG_COLUMNS` (`pages/Tags.tsx:145`) is
    // the only other place these nine keys appear with labels, so it is the
    // only possible source of disagreement — and a disagreement is invisible,
    // because a table renders whichever label its own list holds.
    const tags = new Map(TAG_COLUMNS.map((c) => [c.key, c.label]));
    expect(LOAD_COLUMNS.length).toBeGreaterThan(0);
    for (const col of LOAD_COLUMNS) {
      expect(tags.has(col.key), `LOAD_COLUMNS declares "${col.key}", TAG_COLUMNS does not`).toBe(
        true,
      );
      expect(
        col.label,
        `"${col.key}" is "${col.label}" here and "${tags.get(col.key)}" in TAG_COLUMNS`,
      ).toBe(tags.get(col.key));
    }
  });

  it("is the LoadColumns field list, in the type's order, plus lockWaitMs last", () => {
    // The type is the third vocabulary (`api/types.ts:446`), and the order is
    // the one `pages/Tags.tsx:158-168` uses. A tenth field on `LoadColumns`
    // makes this list incomplete, which is the failure the header says the
    // `Record<…>`-style exports exist to turn into a compile error — here it is
    // a length assertion, because the list is a `ColumnDef[]`, not a mapped type.
    const fields: (keyof LoadColumns)[] = [
      "loadByTotalTime",
      "pctLoadByQueries",
      "avgExecTimeMs",
      "totalExecTimeMs",
      "avgRowsReturned",
      "timesCalled",
      "loadByCPUMs",
      "loadByIOWaitMs",
    ];
    const keys = LOAD_COLUMNS.map((c) => c.key);
    expect(keys.slice(0, 8)).toEqual(fields);
    // The ninth is the field the rollup has and the per-query row does not
    // (R3.2), which is why it is not in `fields` and is here.
    expect(keys[8]).toBe("lockWaitMs");
    expect(new Set(keys).size).toBe(9);
  });

  it("has every DEFAULTS entry for the three rollup views backed by a ColumnDef", () => {
    // `normalizeSelection` (`ColumnMenu.tsx:216`) drops unknown keys silently,
    // so a typo in `DEFAULTS.databases` is a column that quietly stops
    // rendering. The three page suites each assert their own list; this asserts
    // the shared half — every default key that is not the page's identity column
    // must be one of the nine this file exports.
    for (const view of ["databases", "users", "client-addresses"] as const) {
      const defaults = DEFAULTS[view] ?? [];
      expect(defaults.length, `DEFAULTS.${view} is empty`).toBeGreaterThan(0);
      const identity = defaults[0]!;
      for (const key of defaults.slice(1)) {
        expect(
          LOAD_COLUMNS.some((c) => c.key === key),
          `DEFAULTS.${view} names "${key}", which LOAD_COLUMNS does not declare`,
        ).toBe(true);
      }
      // And the identity column is the one field that page's own view type has.
      expect(["database", "userName", "clientAddress"]).toContain(identity);
    }
  });
});

/* ── the cell formatting ───────────────────────────────────────────────────── */

describe("loadCellFor", () => {
  /** A row built from a fixture row, so the numbers are the contract's. */
  const row: LoadColumns & { lockWaitMs: number } = {
    ...FIXTURE_TAGS.data[0]!,
    lockWaitMs: 3120.4,
  };

  it("routes each key to the formatter the header names", () => {
    // Two percentages, four durations, one mean with a decimal, one count with
    // none. Each assertion compares against the formatter applied to the same
    // field, so the test pins the routing and not the formatter's output.
    expect(loadCellFor(row, "loadByTotalTime")).toBe(formatPercent(row.loadByTotalTime));
    expect(loadCellFor(row, "pctLoadByQueries")).toBe(formatPercent(row.pctLoadByQueries));
    expect(loadCellFor(row, "avgExecTimeMs")).toBe(formatDurationMs(row.avgExecTimeMs));
    expect(loadCellFor(row, "totalExecTimeMs")).toBe(formatDurationMs(row.totalExecTimeMs));
    expect(loadCellFor(row, "loadByCPUMs")).toBe(formatDurationMs(row.loadByCPUMs));
    expect(loadCellFor(row, "loadByIOWaitMs")).toBe(formatDurationMs(row.loadByIOWaitMs));
    expect(loadCellFor(row, "lockWaitMs")).toBe(formatDurationMs(row.lockWaitMs));
    expect(loadCellFor(row, "avgRowsReturned")).toBe(formatNumber(row.avgRowsReturned, 1));
    expect(loadCellFor(row, "timesCalled")).toBe(formatNumber(row.timesCalled));
  });

  it("renders an unrecognised key as the marker", () => {
    // The identity keys land here when a page forgets to branch on them, and the
    // answer must be `—` rather than an empty string that reads as a blank cell.
    expect(loadCellFor(row, "database")).toBe(NULL_VALUE);
    expect(loadCellFor(row, "notAColumn")).toBe(NULL_VALUE);
  });

  it("marks every load column numeric, and the identity keys not", () => {
    // The `num` class is what right-aligns a column; a load column that loses it
    // renders left-aligned and breaks the column scan. Derived from
    // `LOAD_COLUMNS` in the same edit as the list, which is what this asserts.
    for (const key of LOAD_COLUMNS.map((c) => c.key)) {
      expect(isNumericColumn(key)).toBe(true);
    }
    for (const key of ["database", "userName", "clientAddress", "tagHash", "application"]) {
      expect(isNumericColumn(key)).toBe(false);
    }
  });

  it("resolves a label from the list the caller passed, and falls back to the key", () => {
    const columns = [{ key: "database", label: "Database", required: true }, ...LOAD_COLUMNS];
    expect(labelFor(columns, "database")).toBe("Database");
    expect(labelFor(columns, "loadByCPUMs")).toBe("Load by CPU");
    // A key no ColumnDef declares renders itself rather than nothing, so a
    // header cell can never be blank.
    expect(labelFor(columns, "mystery")).toBe("mystery");
  });
});

/* ── the params helpers ────────────────────────────────────────────────────── */

describe("RANGE_SECONDS / trimMs / windowFrom", () => {
  it("gives every TIME_RANGES preset exactly one entry", () => {
    // `Record<TimeRange, number>` makes a sixth preset a compile error; this
    // asserts the runtime key set matches the array, which is the half the type
    // cannot check once `TIME_RANGES` gains a member.
    expect(Object.keys(RANGE_SECONDS).sort()).toEqual([...TIME_RANGES].sort());
    expect(RANGE_SECONDS["1h"]).toBe(3_600);
    expect(RANGE_SECONDS["30d"]).toBe(2_592_000);
  });

  it("trimMs strips the milliseconds to match time.RFC3339", () => {
    expect(trimMs(new Date("2026-11-23T12:00:00.000Z"))).toBe("2026-11-23T12:00:00Z");
    // The only input shape is a Date, so the only variance is the instant.
    expect(trimMs(new Date("2026-11-23T12:00:00.456Z"))).toBe("2026-11-23T12:00:00Z");
  });

  it("windowFrom derives from+to from the preset and an injected clock", () => {
    const now = new Date("2026-11-23T12:00:00Z");
    const expected: Record<TimeRange, string> = {
      "1h": "2026-11-23T11:00:00Z",
      "6h": "2026-11-23T06:00:00Z",
      "1d": "2026-11-22T12:00:00Z",
      "7d": "2026-11-16T12:00:00Z",
      "30d": "2026-10-24T12:00:00Z",
    };
    for (const range of TIME_RANGES) {
      const state: UrlState = { ...DEFAULT_STATE, page: "databases", cluster: "ns/name", range };
      const win = windowFrom(state, now);
      expect(win.from, `${range} window`).toBe(expected[range]);
      expect(win.to).toBe("2026-11-23T12:00:00Z");
    }
  });
});

describe("clusterPairFrom", () => {
  it("splits a namespace/name pair", () => {
    expect(clusterPairFrom({ ...DEFAULT_STATE, page: "databases", cluster: "ns/name" })).toEqual({
      namespace: "ns",
      cluster: "name",
    });
    // The first slash wins, so a name containing one keeps its tail intact.
    expect(
      clusterPairFrom({ ...DEFAULT_STATE, page: "users", cluster: "open-webui/open-webui-pg" }),
    ).toEqual({ namespace: "open-webui", cluster: "open-webui-pg" });
  });

  it("rejects every string that is not a pair", () => {
    // `useActiveQueries.ts:88-96`'s rule, verbatim: both sides must be non-empty.
    for (const cluster of ["noslash", "ns/", "/name", ""]) {
      expect(
        clusterPairFrom({ ...DEFAULT_STATE, page: "users", cluster }),
        `"${cluster}" is not a pair`,
      ).toBeNull();
    }
    expect(clusterPairFrom({ ...DEFAULT_STATE, page: "users", cluster: null })).toBeNull();
  });
});

/* ── the table ─────────────────────────────────────────────────────────────── */

/** A `RollupTable` props bundle for the render tests: the shared nine plus one
 *  identity column, and rows built by re-labelling a fixture row so a row is
 *  never hand-written (the reason every fixture-derived row in this suite is a
 *  spread). */
const IDENTITY = { key: "database", label: "Database", required: true } as const;
const ALL = [IDENTITY, ...LOAD_COLUMNS];
type Row = LoadColumns & { lockWaitMs: number; database: string };
const ROWS: Row[] = FIXTURE_TAGS.data.map((r: TagView, i) => ({ ...r, database: `db-${i}` }));

function renderTable(overrides: Partial<RollupTableProps<Row>> = {}) {
  const props: RollupTableProps<Row> = {
    subject: "databases",
    title: "Databases",
    noun: { one: "database", many: "databases" },
    rows: ROWS,
    allColumns: ALL,
    cellFor: (row, key) => (key === "database" ? row.database : loadCellFor(row, key)),
    rowKey: (row) => row.database,
    caption: "Databases reported for ns/name",
    ...overrides,
  };
  return render(<RollupTable {...props} />);
}

/** The keys `useColumnVisibility` resolves for a view with an empty storage:
 *  `DEFAULTS[view]` filtered to the declared columns and re-ordered into
 *  *column* order (`ColumnMenu.tsx:227-229`), which is the order the header row
 *  and the body cells follow. Deriving it here rather than reading
 *  `DEFAULTS[view]` directly is what keeps the assertion honest about that
 *  re-ordering rule. */
function visibleFor(view: string, columns: readonly { key: string }[]): string[] {
  const declared = new Set(columns.map((c) => c.key));
  const picked = new Set((DEFAULTS[view] ?? []).filter((k) => declared.has(k)));
  return columns.map((c) => c.key).filter((k) => picked.has(k));
}

describe("RollupTable — the shell (R10.18, R10.20)", () => {
  beforeEach(() => {
    // `useColumnVisibility` reads a persisted selection before falling back to
    // `DEFAULTS`, and any test that drives the menu writes one. Without the
    // clear, a test renders whatever the previous test left in storage.
    try {
      globalThis.localStorage?.clear();
    } catch {
      // Storage absent: nothing to leak (`ThemeToggle.tsx:61`'s own fallback).
    }
  });

  it("addresses the table and its scroller by the subject the route uses", () => {
    const { container } = renderTable();
    expect(container.querySelector('[data-testid="databases-table"]')).not.toBeNull();
    expect(container.querySelector('[data-testid="databases-table-scroll"]')).not.toBeNull();
    // The card title is the route's `title`, and the count line is the noun the
    // page passed — `3 databases`, not a hardcoded "rows".
    expect(screen.getByRole("heading", { level: 2, name: "Databases" })).toBeInTheDocument();
    expect(screen.getByText("3 databases")).toBeInTheDocument();
    // The accessible name, which a `<table>` without a caption has none of.
    expect(container.querySelector("caption")?.textContent).toBe(
      "Databases reported for ns/name",
    );
  });

  it("names the noun's singular form for a one-row payload", () => {
    // "1 databases" is the bug `BannerNoun` exists to prevent, and the table
    // renders the count, so the table is where it is asserted.
    const { container } = renderTable({
      rows: [ROWS[0]!],
      subject: "users",
      title: "Users",
      noun: { one: "user", many: "users" },
      allColumns: [{ key: "userName", label: "User name", required: true }, ...LOAD_COLUMNS],
      cellFor: (row, key) => (key === "userName" ? "app_rw" : loadCellFor(row, key)),
      rowKey: () => "app_rw",
      caption: "Users reported for ns/name",
    });
    expect(screen.getByText("1 user")).toBeInTheDocument();
    expect(container.querySelector('[data-testid="users-table"]')).not.toBeNull();
  });

  it("renders the header cells from the visible set and the cells from cellFor", () => {
    const { container } = renderTable();
    const heads = [...container.querySelectorAll("thead th")].map((th) => th.textContent?.trim());
    expect(heads).toEqual(visibleFor("databases", ALL).map((k) => labelFor(ALL, k)));
    // Every visible load cell is right-aligned; the identity cell is not.
    const firstRow = container.querySelector("tbody tr[data-rollup-row]")!;
    const cells = [...firstRow.querySelectorAll("td")];
    expect(cells[0]?.getAttribute("class")).toBeNull();
    expect(cells[1]?.getAttribute("class")).toBe("num");
    expect(cells[0]?.textContent).toBe("db-0");
  });

  it("carries the density from the toggle to the table attribute", () => {
    const { container } = renderTable();
    const toggle = container.querySelector('.segmented[aria-label="Row density"]');
    expect(toggle?.querySelector('button[aria-pressed="true"]')?.textContent).toBe("Compact");
    expect(
      container.querySelector('[data-testid="databases-table"]')?.getAttribute("data-density"),
    ).toBe("compact");
    fireEvent.click(screen.getByRole("button", { name: "Comfortable" }));
    expect(
      container.querySelector('[data-testid="databases-table"]')?.getAttribute("data-density"),
    ).toBe("comfortable");
  });

  it("windows a long payload and keeps the scrollbar the payload's length", () => {
    // The spacer pair is the half of R10.18 a plain `<table>` loses: without it
    // a 60-row payload renders a 60-row-height scrollbar only when all 60 mount,
    // and a windowed table that omits them renders a window-height scrollbar and
    // reads as a short payload. At compact (24px) in the 640px viewport the
    // window is ceil(640/24)=27 visible + 2×6 overscan = 39 mounted, so
    // padBottom carries the 21 rows below it: 21 × 24 = 504px.
    const rows = Array.from({ length: 60 }, (_, i) => ({
      ...FIXTURE_TAGS.data[0]!,
      database: `db-${i}`,
    }));
    const { container } = renderTable({ rows });
    expect(container.querySelectorAll("tbody tr[data-rollup-row]")).toHaveLength(39);
    const spacers = container.querySelectorAll("tbody tr.virtual-spacer");
    expect(spacers).toHaveLength(1); // padTop is 0 at the top, so only the bottom one renders
    const cell = spacers[0]?.querySelector("td");
    expect(cell?.getAttribute("colspan")).toBe(String(visibleFor("databases", ALL).length));
    expect(cell?.getAttribute("style")).toContain("height: 504px");
  });

  it("re-windows when the scroller moves", () => {
    const rows = Array.from({ length: 60 }, (_, i) => ({
      ...FIXTURE_TAGS.data[0]!,
      database: `db-${i}`,
    }));
    const { container } = renderTable({ rows });
    const scroller = container.querySelector(
      '[data-testid="databases-table-scroll"]',
    ) as HTMLElement;
    act(() => {
      fireEvent.scroll(scroller, { target: { scrollTop: 240 } });
    });
    // 240px is 10 rows, minus the 6-row overscan the window leads with, so row 4
    // is the first mounted and padTop is exactly the 4 rows above it.
    expect(
      container.querySelector("tbody tr[data-rollup-row]")?.getAttribute("data-rollup-row"),
    ).toBe("db-4");
    expect(container.querySelector("tbody tr.virtual-spacer td")?.getAttribute("style")).toContain(
      "height: 96px",
    );
  });
});
