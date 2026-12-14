/* The shared half of R3.7's three dimensions.go pages.
 *
 * R3.7 (`requirements.md` §3, "the by-database / by-user / by-client-address
 * rollups") produces three payloads that differ in exactly one field and are
 * otherwise the same type: `DatabaseView`, `UserView` and `ClientAddressView`
 * (`api/types.ts:940`, `:951`, `:964`) each `extends LoadColumns` and add one
 * string — `database`, `userName`, `clientAddress` — plus `lockWaitMs`. Three
 * pages that render one column set and nine formatted numbers, so the column
 * set, the formatting rules and the windowed table go here and the three pages
 * stay the parts that are actually per-page: which route to call, which field
 * is the row's identity, and what the page is called.
 *
 * ── why this is a component and Tags.tsx is not ─────────────────────────────
 *
 * `pages/Tags.tsx` renders its own `<table>` and its own `cell()` because
 * `TagView` has eighteen columns and its cell rules are specific to R3.12's two
 * dimension families (an absent comment-derived dimension renders `—`, and the
 * header's whole argument is about making that visible). The three pages here
 * have ten columns each, and nine of the ten are the same nine keys with the
 * same nine formats in all three files. Duplicating that three times is three
 * places where `avgRowsReturned` can be formatted with 0 decimals while its two
 * siblings use 1 — which is the class of bug R16.8 exists to catch on the API
 * side and nothing catches on the render side.
 *
 * `components/QueryTable.tsx` is the precedent for the shape of this file: a
 * table component that owns its columns, its cell formatting and its windowing,
 * with the page supplying the props. `loadCellFor` there is typed to
 * `QueryView` because a query row carries `pgMajor` and R3.2's IO-wait
 * derivation differs across PG16/PG17, so its bar tooltips have to name which
 * column pair produced the number. None of the three rollup views has a
 * `pgMajor` — a rollup spans every query in a group, which can span majors, and
 * the dto does not say which derivation the aggregate used — so the cells here
 * are formatted values, not bars, for the same reason `pages/Tags.tsx:51-60`
 * gives for its own. `QueryTable.loadCellFor` is not reusable across that
 * boundary and this file does not pretend to reuse it.
 *
 * ── the params helpers, and why they are in a component file ────────────────
 *
 * `RANGE_SECONDS`, `trimMs` and `clusterPairFrom` are not component concerns.
 * They are here because the two files that should own them — `web/src/lib/` and
 * `web/src/state/` — are A4's, and `pages/Tags.tsx:513-530` documents its own
 * `RANGE_SECONDS` as "the second copy", the first being `state/useQueries.ts:63`
 * and module-private there. Three pages each carrying their own would make it
 * five copies of five numbers; exporting one from the module the three pages
 * already import makes it one, and the ask on `web/src/state/` that
 * `Tags.tsx:516-523` records stays open and unchanged.
 */

import { useCallback, useState, type ReactElement } from "react";

import type { BannerNoun } from "../api/envelope";
import type { LoadColumns } from "../api/types";
import { formatDurationMs, formatNumber, formatPercent, NULL_VALUE } from "../lib/format";
import type { TimeRange, UrlState } from "../state/urlState";
import { ColumnMenu, useColumnVisibility, type ColumnDef } from "./ColumnMenu";
import { DensityToggle, ROW_HEIGHT, useVirtualWindow, type Density } from "./VirtualList";

/** Height of the table's scroll viewport, in px. The same number
 *  `pages/Tags.tsx:125` and `components/QueryTable.tsx:326` use, for the reason
 *  `components/VirtualList.tsx:162-165` gives: a ResizeObserver's first frame is
 *  0, and the app's windowed tables all window against one height rather than
 *  against a measurement that has not happened yet. */
const VIEWPORT_HEIGHT = 640;

/** The shape all three dimensions.go views share: R3.7's eight load columns,
 *  plus the `lockWaitMs` the rollup has and the per-query row does not.
 *
 *  R3.2 (`requirements.md` §3) withholds lock wait per query — `dto.QueryView`
 *  has no source for it, which is why `QueryTable` renders the
 *  `n/a (no per-query source, §5)` literal — and grants it on every aggregate.
 *  So it is required here and absent there, and that asymmetry is the spec's,
 *  not a gap in the DTO.
 *
 *  `DatabaseView`, `UserView` and `ClientAddressView` are each structurally
 *  assignable to this, which is what lets one table serve all three without a
 *  union: the pages pass their own row type and `T` binds to it. */
export interface RollupRow extends LoadColumns {
  lockWaitMs: number;
}

/** The nine load columns, in the order `api/types.ts:446`'s `LoadColumns`
 *  declares them with `lockWaitMs` last — the order `pages/Tags.tsx:158-168`
 *  uses for the same nine keys, so the four R3.7 tables name a column one way.
 *  The labels are byte-identical to `TAG_COLUMNS`' entries for these keys;
 *  `RollupTable.test.tsx` asserts that, because a table that renames
 *  "Load by CPU" to "CPU time" in one place is a rename no test catches. */
export const LOAD_COLUMNS: readonly ColumnDef[] = [
  { key: "loadByTotalTime", label: "Load by total time" },
  { key: "pctLoadByQueries", label: "% load by Queries" },
  { key: "avgExecTimeMs", label: "Avg exec time" },
  { key: "totalExecTimeMs", label: "Total exec time" },
  { key: "avgRowsReturned", label: "Avg rows returned" },
  { key: "timesCalled", label: "Times called" },
  { key: "loadByCPUMs", label: "Load by CPU" },
  { key: "loadByIOWaitMs", label: "Load by IO wait" },
  { key: "lockWaitMs", label: "Load by lock wait" },
];

/** The cell one load column renders for one rollup row.
 *
 *  Exported and pure so the formatting rules are assertable without a table —
 *  the same reason `QueryTable` exports `textCell` and `Tags.tsx` exports
 *  `cell`. The three rules worth stating:
 *
 *  - the two percentages go through `formatPercent` (one decimal), because
 *    `loadByTotalTime` is "this row's share of the cluster's total load" and
 *    the fixture's rows sum to exactly 100.0 — `fixtures.ts:147-151` names that
 *    as the invariant the by-database, by-user and by-client-address payloads
 *    share. A row rendered as `41` instead of `41.2%` breaks the eye-test that
 *    the partition is a partition;
 *  - `avgRowsReturned` gets one decimal (`formatNumber(v, 1)`) and `timesCalled`
 *    gets none: one is a mean over an R3.3 delta — 12.5, not 12 — and the other
 *    is a count. Same split `QueryTable.tsx:273-275` makes and for the same
 *    stated reason;
 *  - the four durations go through `formatDurationMs`, which is the only
 *    formatter in `lib/format.ts` that renders 189244.6 ms as a duration rather
 *    than as a number a reader has to divide by 1000 in their head.
 *
 *  The identity keys (`database`, `userName`, `clientAddress`) are not this
 *  function's: each page renders its own identity cell, because that is the one
 *  column where the three pages differ. */
export function loadCellFor(row: RollupRow, key: string): string {
  switch (key) {
    case "loadByTotalTime":
    case "pctLoadByQueries":
      return formatPercent(row[key]);
    case "avgExecTimeMs":
    case "totalExecTimeMs":
    case "loadByCPUMs":
    case "loadByIOWaitMs":
    case "lockWaitMs":
      return formatDurationMs(row[key]);
    case "avgRowsReturned":
      return formatNumber(row.avgRowsReturned, 1);
    case "timesCalled":
      return formatNumber(row.timesCalled);
    default:
      return NULL_VALUE;
  }
}

/** Every load column is right-aligned as a number — including `lockWaitMs`,
 *  which is a duration and not a judgement. The set exists as data rather than
 *  as a per-key `if` so a tenth load column added to `LoadColumns` shows up
 *  here when it is added to `LOAD_COLUMNS`, in the same edit. */
const NUMERIC_KEYS: readonly string[] = LOAD_COLUMNS.map((c) => c.key);

export function isNumericColumn(key: string): boolean {
  return NUMERIC_KEYS.includes(key);
}

/** A column key's label, resolved against the list the page passed in — the one
 *  place a key and a label are defined together, so a header cell can never
 *  render a label its own column set does not declare. `pages/Tags.tsx:507`'s
 *  `labelFor` is the same lookup against `TAG_COLUMNS`. */
export function labelFor(columns: readonly ColumnDef[], key: string): string {
  return columns.find((c) => c.key === key)?.label ?? key;
}

/* ── the table ─────────────────────────────────────────────────────────────── */

export interface RollupTableProps<T extends RollupRow> {
  /** The route's slug — `databases`, `users`, `client-addresses`. It becomes
   *  `pgsi:columns:${subject}` in storage and the `data-testid` pair on the
   *  scroll container and the table, so the three pages' suites and the
   *  visual suite address their tables by the same name the route uses. */
  subject: string;
  /** The card title, which is `routes.ts`'s `title` for the page and therefore
   *  `routes.test.tsx`'s `R10_3_TITLES` entry. */
  title: string;
  /** The subject noun, for the `N databases` count line. Same `BannerNoun`
   *  `api/envelope.ts:1218` uses for R10.22's banner, because "1 database" and
   *  "9 databases" are not derivable from one string there either. */
  noun: BannerNoun;
  rows: readonly T[];
  /** Every column the page can render — the menu's list and the source
   *  `useColumnVisibility` validates a stored selection against. */
  allColumns: readonly ColumnDef[];
  /** The cell for one (row, key) pair. The page supplies it because the
   *  identity column differs per page and the nine load cells come from
   *  `loadCellFor`; `Tags.tsx`'s exported `cell` is the same arrangement. */
  cellFor: (row: T, key: string) => ReactElement | string;
  /** The React key for a row. Its own prop rather than derived, because the
   *  field that identifies a row is the page's identity field and the table is
   *  generic over it. */
  rowKey: (row: T) => string;
  /** The `<caption>` text: the table's accessible name, spelled with the
   *  cluster the rows belong to. */
  caption: string;
  /** R10.25's keyboard cursor — the row `j`/`k` is on, marked with the
   *  `aria-selected` that `web/src/styles/base.css:255` already styles. */
  cursor?: string | null;
  /** R10.18's density, defaulted rather than hoisted to the page: the toggle
   *  and the `data-density` attribute are both the table's, so the value they
   *  share is too. `Tags.tsx:208` keeps it in its page only because
   *  `QueryTable` takes it as a prop. */
  defaultDensity?: Density;
}

/** The windowed table every R3.7 rollup page renders.
 *
 *  R10.18's two halves, in the one primitive the requirement is satisfied
 *  through elsewhere: the toggle sets `density`, `ROW_HEIGHT[density]` sizes the
 *  rows, and the two spacer rows inside `<tbody>` are what keep the scrollbar
 *  the length of all N rows rather than the handful the window mounts. The
 *  spacers are the half a naive windowed table forgets — without them a
 *  6-row table renders a 6-row scrollbar and the reader cannot tell a short
 *  payload from a truncated one.
 */
export function RollupTable<T extends RollupRow>({
  subject,
  title,
  noun,
  rows,
  allColumns,
  cellFor,
  rowKey,
  caption,
  cursor = null,
  defaultDensity = "compact",
}: RollupTableProps<T>): ReactElement {
  const columns = useColumnVisibility({ viewId: subject, columns: allColumns });
  const [density, setDensity] = useState<Density>(defaultDensity);
  const [scrollTop, setScrollTop] = useState(0);

  const onScroll = useCallback((e: { currentTarget: EventTarget | null }) => {
    const target = e.currentTarget as { scrollTop?: number } | null;
    if (target && typeof target.scrollTop === "number") setScrollTop(target.scrollTop);
  }, []);

  const win = useVirtualWindow({
    count: rows.length,
    rowHeight: ROW_HEIGHT[density],
    viewportHeight: VIEWPORT_HEIGHT,
    scrollTop,
  });

  const count = `${rows.length} ${rows.length === 1 ? noun.one : noun.many}`;

  return (
    <section className="card">
      <div className="card-head">
        <h2 className="card-title">{title}</h2>
        <div className="card-actions">
          <span className="card-meta num">{count}</span>
          <DensityToggle density={density} onChange={setDensity} />
          <ColumnMenu columns={allColumns} visible={columns.visible} onChange={columns.setVisible} />
        </div>
      </div>

      <div
        className="table-wrap"
        onScroll={onScroll}
        style={{ height: VIEWPORT_HEIGHT, overflowY: "auto" }}
        data-testid={`${subject}-table-scroll`}
      >
        <table className="data" data-testid={`${subject}-table`} data-density={density}>
          <caption className="sr-only">{caption}</caption>
          <thead>
            <tr>
              {columns.visible.map((key) => (
                <th key={key} scope="col" className={isNumericColumn(key) ? "num" : undefined}>
                  {labelFor(allColumns, key)}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {win.padTop > 0 && (
              <tr className="virtual-spacer" aria-hidden="true">
                <td colSpan={columns.visible.length} style={{ height: win.padTop, padding: 0 }} />
              </tr>
            )}
            {rows.slice(win.start, win.end).map((row) => (
              <tr
                key={rowKey(row)}
                data-rollup-row={rowKey(row)}
                data-shortcut-row={rowKey(row)}
                aria-selected={cursor === rowKey(row) || undefined}
              >
                {columns.visible.map((key) => (
                  <td key={key} className={isNumericColumn(key) ? "num" : undefined}>
                    {cellFor(row, key)}
                  </td>
                ))}
              </tr>
            ))}
            {win.padBottom > 0 && (
              <tr className="virtual-spacer" aria-hidden="true">
                <td colSpan={columns.visible.length} style={{ height: win.padBottom, padding: 0 }} />
              </tr>
            )}
          </tbody>
        </table>
      </div>
    </section>
  );
}

/* ── the params the three pages derive ─────────────────────────────────────── */

/** Each preset's window in seconds — the five `TIME_RANGES`
 *  (`state/urlState.ts:141`) enumerates. The single copy, for the reason the
 *  header's last section gives; the `Record<TimeRange, number>` type is what
 *  makes a sixth preset a compile error here rather than an `undefined` in a
 *  URL. */
export const RANGE_SECONDS: Record<TimeRange, number> = {
  "1h": 3_600,
  "6h": 21_600,
  "1d": 86_400,
  "7d": 604_800,
  "30d": 2_592_000,
};

/** `2026-11-23T12:00:00.000Z` → `2026-11-23T12:00:00Z`, matching `time.RFC3339`
 *  as `internal/api/series.go:178` formats it (R10.21: every timestamp the API
 *  emits is RFC 3339 UTC). */
export function trimMs(d: Date): string {
  return d.toISOString().replace(/\.\d{3}Z$/, "Z");
}

/** The `namespace`/`cluster` pair a URL names, or `null` when it names none or a
 *  malformed one.
 *
 *  The malformed-pair rule is `useActiveQueries.ts:88-96`'s verbatim: a pair
 *  needs a non-empty name on both sides of the slash, so "noslash", "ns/" and
 *  "/name" are all `null`. All three rollup routes are `scope: "cluster"`
 *  (`routes.ts:243`, `:251`, `:271`) and their param types take a pair, so — as
 *  `Tags.tsx:537-546` argues for its own route — there is no cluster-less form
 *  to fall back to and a page that cannot name its cluster should say so rather
 *  than fetch a fleet-wide rollup and label it with a cluster's name. */
export function clusterPairFrom(state: UrlState): { namespace: string; cluster: string } | null {
  if (state.cluster === null) return null;
  const slash = state.cluster.indexOf("/");
  if (slash <= 0 || slash === state.cluster.length - 1) return null;
  return { namespace: state.cluster.slice(0, slash), cluster: state.cluster.slice(slash + 1) };
}

/** The `from`/`to` pair a preset names, as a pure function of the clock so the
 *  clock is an argument and not a hidden dependency — a bare `new Date()` inside
 *  a page's `useMemo` would put a value that changes every render in the
 *  params, which is a refetch per render (the contract every page's
 *  params-identity comment is about). */
export function windowFrom(state: UrlState, now: Date = new Date()): { from: string; to: string } {
  const seconds = RANGE_SECONDS[state.range];
  return { from: trimMs(new Date(now.getTime() - seconds * 1_000)), to: trimMs(now) };
}
