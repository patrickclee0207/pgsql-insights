/* R5.6's chart toolbar — the four controls, per chart and not per page.
 *
 * `requirements.md:130` is the sentence this file implements: "Chart toolbar
 * parity: drag-to-zoom a time range, **Download PNG**, **Download CSV**, and
 * 'View in Prometheus/Grafana' deep link built from the panel's PromQL. Cloud
 * SQL offers exactly these three; we match them per chart, not per page."
 *
 * Two things follow from the wording and shape this component:
 *
 * 1. **Three of the four are buttons, and the fourth is a gesture.** Cloud SQL
 *    offers "exactly these three" — PNG, CSV, the external link. Drag-to-zoom is
 *    not a button there either; it is something you do *to the plot*. So this
 *    component owns the plot surface as well as the row: a gesture with no
 *    surface is not a control, and a zoom with no way back is not a feature. The
 *    row's first button is the gesture's affordance (arm it, cancel it, reset
 *    it), which is why it is a button that never claims to have done a download.
 *
 * 2. **The link is built from the panel's PromQL, not from a page-level URL.**
 *    `SystemGroupView.promql` (`web/src/api/types.ts:1054`, mirrored from
 *    `internal/api/dto/system.go:170`) carries the query string, and its own
 *    docblock says so: "R5.6's chart toolbar builds its external link from this
 *    string, so the panel needs the query and not only the value." `deepLink()`
 *    below is that build, and its default target is the route R10.10's ruling
 *    (`requirements.md:207`) names as this control's destination: R8.3's
 *    `/api/v1/metrics/system`, "the API shape of the R5.6 toolbar's 'View in
 *    Prometheus/Grafana' target and the route through which Prometheus enters
 *    the page". A configured Grafana or Prometheus base takes precedence over it
 *    because those are the two UIs the requirement names by name.
 *
 * Every control here is either enabled or disabled-with-a-named-reason, in the
 * same argument `SystemInsights.tsx`'s placeholder made before this component
 * existed: an inert control that does not say why is R10.12's failure mode in
 * button form.
 */

import {
  useCallback,
  useMemo,
  useRef,
  useState,
  type MouseEvent as ReactMouseEvent,
  type ReactElement,
  type ReactNode,
} from "react";

import { formatTimestamp } from "../lib/format";

/* ── the visible window ───────────────────────────────────────────────────── */

/** The x-range a chart is showing, in epoch **seconds**.
 *
 *  Seconds because that is the unit the contract uses: R8.3's pair takes
 *  `startTime`/`endTime` as RFC 3339 (`a20a874:api/openapi.yaml:3579`,
 *  `a20a874:api/openapi.yaml:3592`) and its payload is `[unix_seconds, "value"]`
 *  (`web/src/api/types.ts:1311`); R8.4's list routes take the same two bounds as
 *  `?from=`/`?to=`. Milliseconds appear only where Grafana asks for them, in
 *  `grafanaExplore()`. */
export interface TimeWindow {
  start: number;
  end: number;
}

/** RFC 3339 for an epoch-second value, in the exact form the API's own
 *  emitters use (no millisecond field). `""` for a value that is not a number,
 *  because `Date.prototype.toISOString` throws on NaN and a thrown error in a
 *  toolbar is worse than an empty bound. */
export function rfc3339(epochSeconds: number): string {
  if (!Number.isFinite(epochSeconds)) return "";
  return new Date(Math.trunc(epochSeconds) * 1000).toISOString();
}

/* ── Download CSV ─────────────────────────────────────────────────────────── */

/** One CSV cell. `null` is the plotted value's own null (`SystemGroupView.value`
 *  is `number | null`, `web/src/api/types.ts:1046-1052`) and serializes empty —
 *  not `"null"`, not `0`, both of which would be a different answer. */
export type CsvCell = string | number | null;

/** The rows a chart's CSV export is made of: a header plus its rows. */
export interface CsvTable {
  header: readonly string[];
  rows: readonly (readonly CsvCell[])[];
}

/** The CSV payload, in whichever form the caller has it: already serialized, or
 *  as the rows to serialize. */
export type CsvSource = string | CsvTable;

/** The fetcher form. R5.6's CSV is the plotted data, and for a paged panel the
 *  rows are one request away rather than in hand. */
export type CsvFetcher = () => CsvSource | Promise<CsvSource>;

/** RFC 4180 field encoding: quote only when the value needs it, double the
 *  quotes inside it. Quoting everything is legal and unreadable; quoting nothing
 *  is what turns a SQL string with a comma into two columns. */
export function escapeCell(cell: CsvCell): string {
  if (cell === null) return "";
  const s = String(cell);
  return /[",\n\r]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s;
}

/** Serialize a table to CSV.
 *
 *  CRLF line endings and a trailing CRLF, per RFC 4180 §2.1-2.2 — the trailing
 *  newline is part of the spec and not cosmetic, so it is asserted rather than
 *  assumed. Rows are normalised to the header's width: a short row is padded
 *  with empty fields and extra cells are dropped, because RFC 4180 §2.6 requires
 *  every record in a file to have the same number of fields and a ragged row is
 *  the difference between a spreadsheet and a stack trace. */
export function toCsv(table: CsvTable): string {
  const width = table.header.length;
  const line = (cells: readonly CsvCell[]): string =>
    cells.slice(0, width).map(escapeCell).join(",") + ",".repeat(Math.max(0, width - cells.length));
  const lines = [line(table.header), ...table.rows.map(line)];
  return `${lines.join("\r\n")}\r\n`;
}

/** Resolve either source form to text. */
export function csvText(source: CsvSource): string {
  return typeof source === "string" ? source : toCsv(source);
}

/** The CSV bytes as an href. A data URL rather than an object URL because an
 *  object URL needs revoking and a leaked one is a blob the page keeps forever;
 *  the CSV of one chart is small enough that encoding it is cheaper than
 *  tracking it. */
export function csvHref(text: string): string {
  return `data:text/csv;charset=utf-8,${encodeURIComponent(text)}`;
}

/** The filename stem for both exports: the chart's title, so a downloaded file is
 *  named after the chart it came from. Lowercased, runs of anything that is not a
 *  letter or digit collapsed to a single `-`, leading and trailing separators
 *  dropped, and `chart` when nothing survives — an empty stem would make the
 *  browser save `.csv`, which is a file with no name. */
export function slug(title: string): string {
  const s = title
    .toLowerCase()
    .normalize("NFKD")
    .replace(/[^\p{Ll}\p{N}]+/gu, "-")
    .replace(/^-+|-+$/g, "");
  return s.length > 0 ? s : "chart";
}

/* ── the download itself ──────────────────────────────────────────────────── */

/** One file handed to the browser: an href plus the name to save it as. */
export interface Download {
  href: string;
  filename: string;
}

export type DownloadFn = (download: Download) => void;

/** Hand a href to the browser as a file save.
 *
 *  The anchor is attached before the click and removed after it: Safari and
 *  Firefox ignore `download` on a detached anchor, so `a.click()` on a free
 *  floating element opens the data URL in the tab instead of saving it. */
export const downloadFile: DownloadFn = ({ href, filename }) => {
  if (typeof document === "undefined") return;
  const a = document.createElement("a");
  a.href = href;
  a.download = filename;
  a.rel = "noopener";
  a.textContent = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
};

/* ── Download PNG ─────────────────────────────────────────────────────────── */

/** A rendered plot, handed back as a file: the `href` to save and the name to
 *  save it under. `mime` is part of the contract because the extension follows
 *  the bytes actually produced — see `exportPlotPng`. */
export interface PlotImage extends Download {
  mime: string;
}

export type PngExporter = (plot: Element | null, stem: string) => Promise<PlotImage | null>;

export const SVG_XMLNS = "http://www.w3.org/2000/svg";

/** The plot's markup as a data URL, or null when the element has nothing to
 *  serialize. `XMLSerializer` is the browser path; `outerHTML` is the fallback
 *  for a host that has a DOM but not the serializer. */
function serializeSvg(svg: Element): string | null {
  let raw: string | null = null;
  if (typeof XMLSerializer === "function") raw = new XMLSerializer().serializeToString(svg);
  else if (typeof svg.outerHTML === "string" && svg.outerHTML.length > 0) raw = svg.outerHTML;
  if (raw === null || raw.length === 0) return null;
  // A serialized fragment loses the namespace declaration the inline element
  // inherits from its parent, and an SVG without it is not an image.
  const markup = /\bxmlns=/.test(raw)
    ? raw
    : raw.replace(/^<svg(?=[\s>])/, `<svg xmlns="${SVG_XMLNS}"`);
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(markup)}`;
}

/** Load an image href, resolving once it decodes and rejecting when it cannot. */
function loadImage(href: string): Promise<void> {
  return new Promise((resolve, reject) => {
    if (typeof Image !== "function") {
      reject(new Error("no Image constructor"));
      return;
    }
    const img = new Image();
    img.onload = () => resolve();
    img.onerror = () => reject(new Error(`image failed to load: ${href.slice(0, 48)}`));
    img.src = href;
  });
}

/** Rasterize a plot to a PNG data URL.
 *
 *  The plot's `<svg>` is serialized and drawn onto a 2d canvas, which is the
 *  only in-browser route from vector markup to a PNG — there is no `svg → png`
 *  encoder in the platform. Where the host has no canvas (jsdom answers
 *  "Not implemented" and returns a null context, which is also what
 *  `web/src/components/HealthBar.tsx:66` probes) the serialized SVG is returned
 *  instead, and the filename's extension follows the bytes: `chart.svg`, not
 *  `chart.png` over SVG content. Downloading something is better than
 *  downloading nothing, and naming SVG bytes `.png` is the lie the extension
 *  exists to prevent.
 *
 *  A plot drawn to a `<canvas>` rather than an `<svg>` (the R10.6 sparkline
 *  variant) is served by the same rule once it exposes its own export: the
 *  `exportPng` prop replaces this function wholesale, so a chart that can
 *  produce a better image than the generic path is not limited by it. */
export async function exportPlotPng(plot: Element | null, stem: string): Promise<PlotImage | null> {
  if (plot === null) return null;
  const svg = matchesSvg(plot) ? plot : plot.querySelector("svg");
  if (svg === null) return null;
  const svgHref = serializeSvg(svg);
  if (svgHref === null) return null;

  const svgFallback: PlotImage = { href: svgHref, filename: `${stem}.svg`, mime: "image/svg+xml" };
  if (typeof document === "undefined") return svgFallback;

  const canvas = document.createElement("canvas");
  const ctx = canvas.getContext?.("2d") ?? null;
  if (ctx === null || typeof canvas.toDataURL !== "function") return svgFallback;

  const width = positiveAttr(svg, "width") ?? canvas.width;
  const height = positiveAttr(svg, "height") ?? canvas.height;
  if (width <= 0 || height <= 0) return svgFallback;
  try {
    canvas.width = width;
    canvas.height = height;
    await loadImage(svgHref);
    ctx.drawImage(canvas, 0, 0);
    return { href: canvas.toDataURL("image/png"), filename: `${stem}.png`, mime: "image/png" };
  } catch {
    // A canvas that exists but cannot decode the SVG (a foreignObject, a font
    // it cannot resolve) still has a serializable plot, so the SVG is the file.
    return svgFallback;
  }
}

function matchesSvg(el: Element): boolean {
  return typeof el.matches === "function" && el.matches("svg");
}

/** An element attribute as a positive integer, or null. SVG charts here carry
 *  explicit `width`/`height` (`web/src/components/QueryLoadChart.tsx:165-167`),
 *  which is what the raster needs; a plot sized by CSS alone has no number to
 *  read and takes the fallback path. */
function positiveAttr(el: Element, name: string): number | null {
  if (typeof el.getAttribute !== "function") return null;
  const n = Number(el.getAttribute(name));
  return Number.isFinite(n) && n > 0 ? n : null;
}

/* ── the Prometheus/Grafana deep link ─────────────────────────────────────── */

/** Where the external link points. All three are optional because a deployment
 *  may have configured none of them, and the fallback is the app's own route. */
export interface DeepLinkOptions {
  /** Grafana's root, e.g. `https://grafana.example.com`. Its Explore view is
   *  the target the requirement names first. */
  grafanaBase?: string;
  /** Prometheus's root, e.g. `https://prometheus.example.com`. Its graph view. */
  prometheusBase?: string;
  /** The datasource Grafana's Explore payload names. */
  datasourceUid?: string;
}

/** R8.3's system route, the default target. `web/src/api/types.ts:1235-1239`
 *  enumerates R8.3's pair and `requirements.md:207` names this one as R5.6's
 *  external-link destination. */
export const PROMETHEUS_METRICS_SYSTEM_PATH = "/api/v1/metrics/system";

/** Normalise a base URL: null when absent, no trailing slash otherwise (a base
 *  of `https://x/` producing `https://x//explore` is the whole bug class). */
function base(value: string | undefined): string | null {
  if (value === undefined) return null;
  const trimmed = value.trim().replace(/\/+$/, "");
  return trimmed.length > 0 ? trimmed : null;
}

/** Grafana's Explore deep link, in the payload form its own "Export for panel"
 *  writes: `left` is a JSON document naming the datasource, the query and the
 *  range, and the range bounds are epoch **milliseconds** (Grafana's unit, not
 *  the API's seconds — hence the explicit `* 1000`). */
export function grafanaExplore(promql: string, window: TimeWindow, uid = "prometheus"): string {
  const left = JSON.stringify({
    datasource: { type: "prometheus", uid },
    queries: [{ refId: "A", expr: promql, range: false }],
    range: { from: String(Math.trunc(window.start) * 1000), to: String(Math.trunc(window.end) * 1000) },
  });
  return `explore?left=${encodeURIComponent(left)}`;
}

/** Prometheus's own graph URL for one expression over one range. `g0.` is the
 *  prefix the Prometheus 2.x UI uses for its first graph pane, and `g0.start` /
 *  `g0.end` are the seconds-form bounds its UI writes into a shared link. */
export function prometheusGraph(promql: string, window: TimeWindow): string {
  const params = new URLSearchParams({
    "g0.expr": promql,
    "g0.tab": "0",
    "g0.start": String(Math.trunc(window.start)),
    "g0.end": String(Math.trunc(window.end)),
  });
  return `graph?${params.toString()}`;
}

/** Our own R8.3 route, answering the same PromQL in Prometheus response form.
 *  The parameter names are the contract's, not Prometheus': `promqlQuery`
 *  (`a20a874:api/openapi.yaml:3535-3536`, with `query` as the documented alias),
 *  `startTime` (`60cedf8:api/openapi.yaml:4990`) and `endTime` (`60cedf8:api/openapi.yaml:4997`),
 *  and `a20a874:api/openapi.yaml:3585-3587` requires the two bounds together — "one
 *  bound alone is 400" — which is why this function always emits both. */
export function pgsiMetricsSystem(promql: string, window: TimeWindow): string {
  const params = new URLSearchParams({
    promqlQuery: promql,
    startTime: rfc3339(window.start),
    endTime: rfc3339(window.end),
  });
  return `${PROMETHEUS_METRICS_SYSTEM_PATH}?${params.toString()}`;
}

/** R5.6's fourth control, built from the panel's PromQL.
 *
 *  Precedence is the order the requirement names its targets in: Grafana, then
 *  Prometheus, then — when a deployment has configured neither — the app's own
 *  R8.3 route, which is the route R10.10's ruling calls this control's target and
 *  which always exists because the binary serves it.
 *
 *  Returns null when there is no PromQL to build from. That is the disabled
 *  state, and the caller renders it as one with the reason in the `title`
 *  (R10.12), not as a link that goes nowhere. */
export function deepLink(promql: string, window: TimeWindow, opts: DeepLinkOptions = {}): string | null {
  const query = promql.trim();
  if (query === "") return null;

  const grafana = base(opts.grafanaBase);
  if (grafana !== null) return `${grafana}/${grafanaExplore(query, window, opts.datasourceUid)}`;

  const prometheus = base(opts.prometheusBase);
  if (prometheus !== null) return `${prometheus}/${prometheusGraph(query, window)}`;

  return pgsiMetricsSystem(query, window);
}

/** The disabled reason for the link, in the same shape the other controls use:
 *  `<label>: disabled, needs <field>.` */
export const DEEP_LINK_LABEL = "View in Prometheus/Grafana";
export const DEEP_LINK_NEEDS = "the panel's PromQL, which `SystemGroupView.promql` carries";

/** The other three controls' disabled reasons, in the same
 *  `<label>: disabled, needs <field>.` shape. The PNG and CSV wording is carried
 *  over verbatim from the placeholder row in `SystemInsights.tsx` that this
 *  component replaces, so the reason a control was inert before is the reason it
 *  is inert now. */
export const PNG_NEEDS = "a rendered plot — the export is an image of the chart";
export const CSV_NEEDS = "the series rows — R5.6's CSV is the plotted data";
export const ZOOM_NEEDS = "a plot whose range the page can change; this panel's window is fixed";

/* ── drag-to-zoom ─────────────────────────────────────────────────────────── */

/** What the row's zoom button does next.
 *
 *  The button is one control with three states rather than two buttons that
 *  appear and disappear, so the row has the same four controls in every state
 *  and the requirement's four controls are countable in the DOM. */
export type ZoomAction = "arm" | "disarm" | "reset";

export function zoomAction(window: TimeWindow, full: TimeWindow, armed: boolean): ZoomAction {
  if (armed) return "disarm";
  return isZoomed(window, full) ? "reset" : "arm";
}

export function zoomLabel(action: ZoomAction): string {
  switch (action) {
    case "arm":
      return "Drag to zoom";
    case "disarm":
      return "Cancel drag";
    case "reset":
      return "Reset zoom";
  }
}

/** True when the visible range is narrower than the full one. */
export function isZoomed(window: TimeWindow, full: TimeWindow): boolean {
  return window.start !== full.start || window.end !== full.end;
}

/** Map a horizontal pixel selection onto the window the plot is showing.
 *
 *  The plot's x-axis is a linear map from `[0, width]` to
 *  `[window.start, window.end]`, so a drag from `x0` to `x1` selects exactly the
 *  sub-range those two pixels stand for. A drag is ordered and clamped before the
 *  mapping, so a right-to-left selection (the natural direction when zooming the
 *  tail of a chart) selects the same range as a left-to-right one.
 *
 *  `width <= 0` returns the window unchanged. That is not a guard for its own
 *  sake: jsdom lays out nothing, so every element reports width 0, and a
 *  division by it would produce `Infinity` bounds rather than the honest answer,
 *  which is that a plot with no measured width has no pixel-to-time mapping. The
 *  `plotWidth` prop exists for the same reason — it lets a caller that already
 *  measures its plot (or a test) supply the number the DOM cannot. */
export function windowFromPixels(
  x0: number,
  x1: number,
  width: number,
  window: TimeWindow,
): TimeWindow {
  if (!(width > 0) || !Number.isFinite(x0) || !Number.isFinite(x1)) return window;
  const clamp = (v: number): number => Math.min(width, Math.max(0, v));
  const a = clamp(Math.min(x0, x1));
  const b = clamp(Math.max(x0, x1));
  if (b - a <= 0) return window; // a click, not a drag: a zero-width range is not a zoom
  const span = window.end - window.start;
  if (!(span > 0)) return window;
  const at = (px: number): number => window.start + (px / width) * span;
  return { start: Math.round(at(a)), end: Math.round(at(b)) };
}

/** The status line under the plot: what the gesture is, and where the window
 *  currently sits. Replaces the placeholder page's static `ZOOM_NOTE` with the
 *  same sentence once a zoom exists — a note that describes a state the chart is
 *  not in is the same class of lie as a chart that draws a value it does not have. */
export function zoomStatus(window: TimeWindow, full: TimeWindow): string {
  if (!isZoomed(window, full)) {
    return "Drag-to-zoom is a gesture on the plot: drag horizontally to narrow the visible range.";
  }
  return `Zoomed to ${formatTimestamp(rfc3339(window.start))} – ${formatTimestamp(
    rfc3339(window.end),
  )} of ${formatTimestamp(rfc3339(full.start))} – ${formatTimestamp(rfc3339(full.end))}.`;
}

/* ── the component ────────────────────────────────────────────────────────── */

/** One control in the row, in whichever of its two forms it is currently in.
 *
 *  The two forms exist because R10.12's rule — an inert control must name the
 *  input it is missing — has to be expressible for all four controls at once, and
 *  the four controls are not the same element: three are buttons and the external
 *  link is an anchor. A `<button disabled>` carries the state natively and keeps
 *  the `.card-actions button` selector matching in both states; an anchor has no
 *  `disabled` attribute, so its inert form is a `role="link"` span with
 *  `aria-disabled` and the reason in its `title`.
 *
 *  The `title` string is the placeholder row's own format, carried over verbatim:
 *  `<label>` when enabled, `<label>: disabled, needs <needs>.` when not. */
interface ControlProps {
  role: "button" | "link";
  dataRole: string;
  label: string;
  enabled: boolean;
  needs: string;
  pressed?: boolean;
  onClick?: () => void;
  href?: string;
}

function Control({ role, dataRole, label, enabled, needs, pressed, onClick, href }: ControlProps): ReactElement {
  const title = enabled ? label : `${label}: disabled, needs ${needs}.`;

  if (role === "link") {
    return enabled && href !== undefined ? (
      <a
        className="btn btn-xs"
        data-role={dataRole}
        href={href}
        target="_blank"
        rel="noopener noreferrer"
        title={title}
      >
        {label}
      </a>
    ) : (
      <span className="btn btn-xs" data-role={dataRole} role="link" aria-disabled="true" title={title}>
        {label}
      </span>
    );
  }

  return (
    <button
      type="button"
      className="btn btn-xs"
      data-role={dataRole}
      disabled={!enabled}
      aria-pressed={enabled && pressed !== undefined ? pressed : undefined}
      onClick={enabled ? onClick : undefined}
      title={title}
    >
      {label}
    </button>
  );
}

export interface ChartToolbarProps extends DeepLinkOptions {
  /** The chart's own title. It is the card heading, the accessible name of the
   *  control group, and the stem of both export filenames — one string, so a
   *  downloaded file is named after the chart it came from. */
  title: string;
  /** The `id` for the rendered heading. A card whose `<section>` says
   *  `aria-labelledby="si-chart-title"` needs the heading to carry that id, so
   *  the card passes it through instead of re-deriving one. */
  titleId?: string;
  /** R5.6's link source: the PromQL the panel's numbers came from
   *  (`SystemGroupView.promql`). `""` disables the link and names itself as the
   *  reason. */
  promql: string;
  /** The visible x-range. */
  window: TimeWindow;
  /** Called when a drag or a reset changes it. Absent means the chart cannot be
   *  zoomed, which disables the zoom control with this as its reason. */
  onWindowChange?: (next: TimeWindow) => void;
  /** The un-zoomed range, i.e. what "Reset zoom" restores. Defaults to `window`,
   *  which reads as "never zoomed" — correct for a chart whose window is fixed. */
  fullWindow?: TimeWindow;
  /** The CSV payload: the rows, or the text, or a fetcher for either. */
  csv?: CsvSource;
  fetchCsv?: CsvFetcher;
  /** The card note under the head — what the group measures and where it comes
   *  from on the pages that have one (`SystemInsights.tsx`'s
   *  `${group.measures} · ${group.source}`). */
  note?: string;
  /** The plot. Omitted while a panel has no plot to show — which today is every
   *  group on `SystemInsights.tsx`, since Phase 7 owns the drawing — and its
   *  absence is what disables Download PNG. */
  children?: ReactNode;
  /** R10.13's sentence for an empty plot frame: "no chart renders as a blank box
   *  without a one-line explanation." */
  emptyNote?: string;
  /** Replace the PNG builder. A chart that can produce a better image than the
   *  generic SVG-serialization path (a canvas plot, a server-side render) passes
   *  it here instead of being limited by it. */
  exportPng?: PngExporter;
  /** Replace the file hand-off. Tests use it; the default clicks an anchor. */
  onDownload?: DownloadFn;
  /** Set false to render the row without a plot surface, for a card that keeps
   *  its own frame. */
  renderPlot?: boolean;
}

/** The R5.6 toolbar. Rendered once per chart — "we match them per chart, not per
 *  page" — inside the chart's own card, where it renders the card head's title,
 *  the control row, the note, the plot frame and the zoom status line. */
export function ChartToolbar({
  title,
  titleId,
  promql,
  window: window_,
  onWindowChange,
  fullWindow,
  csv,
  fetchCsv,
  note,
  children,
  emptyNote,
  exportPng = exportPlotPng,
  onDownload = downloadFile,
  renderPlot = true,
  grafanaBase,
  prometheusBase,
  datasourceUid,
}: ChartToolbarProps): ReactElement {
  const [armed, setArmed] = useState(false);
  const [selection, setSelection] = useState<{ from: number; to: number } | null>(null);
  const frameRef = useRef<HTMLDivElement | null>(null);

  const full = fullWindow ?? window_;
  const action = zoomAction(window_, full, armed);
  const link = deepLink(promql, window_, { grafanaBase, prometheusBase, datasourceUid });

  /** The plot's pixel width, measured from the frame. A host that lays nothing
   *  out answers 0, and `windowFromPixels` treats that as "no mapping" rather
   *  than dividing by it. */
  const plotWidth = useCallback((): number => {
    const el = frameRef.current;
    if (el === null || typeof el.getBoundingClientRect !== "function") return 0;
    return el.getBoundingClientRect().width;
  }, []);

  const localX = useCallback(
    (event: ReactMouseEvent<Element>): number => {
      const el = frameRef.current;
      const left = el !== null && typeof el.getBoundingClientRect === "function"
        ? el.getBoundingClientRect().left
        : 0;
      return event.clientX - left;
    },
    [],
  );

  const endDrag = useCallback(
    (event: ReactMouseEvent<Element>): void => {
      const current = selection;
      setSelection(null);
      if (current === null || onWindowChange === undefined) return;
      const next = windowFromPixels(current.from, localX(event), plotWidth(), window_);
      // A drag that maps to the window it already has is a click on the plot,
      // not a zoom; firing onWindowChange for it would say the range changed.
      if (next.start !== window_.start || next.end !== window_.end) onWindowChange(next);
      setArmed(false);
    },
    [localX, onWindowChange, plotWidth, selection, window_],
  );

  const onMouseDown = useCallback(
    (event: ReactMouseEvent<Element>): void => {
      if (!armed || onWindowChange === undefined) return;
      const x = localX(event);
      setSelection({ from: x, to: x });
    },
    [armed, localX, onWindowChange],
  );

  const onMouseMove = useCallback(
    (event: ReactMouseEvent<Element>): void => {
      if (selection === null) return;
      setSelection({ from: selection.from, to: localX(event) });
    },
    [localX, selection],
  );

  const csvTextSync = useMemo<string | null>(() => (csv === undefined ? null : csvText(csv)), [csv]);
  const csvEnabled = csvTextSync !== null || fetchCsv !== undefined;

  const downloadCsv = useCallback((): void => {
    const download = (text: string): void => onDownload({ href: csvHref(text), filename: `${slug(title)}.csv` });
    if (csvTextSync !== null) {
      download(csvTextSync);
      return;
    }
    // The fetcher form is one request away, so the download is async. A rejected
    // fetch downloads nothing and stays silent: the rows exist, they are just
    // unreachable at this moment, and a control that disables itself on a
    // transient error is a control that flickers. The caller that wants the error
    // surfaced gets it from its own fetcher, which is where the request lives.
    if (fetchCsv === undefined) return;
    void Promise.resolve(fetchCsv()).then(
      (source) => download(csvText(source)),
      () => undefined,
    );
  }, [csvTextSync, fetchCsv, onDownload, title]);

  const downloadPng = useCallback((): void => {
    const plot = frameRef.current;
    void exportPng(plot, slug(title)).then((image) => {
      if (image !== null) onDownload(image);
    });
  }, [exportPng, frameRef, onDownload, title]);

  const onZoomClick = useCallback((): void => {
    if (action === "arm") setArmed(true);
    else if (action === "disarm") {
      setArmed(false);
      setSelection(null);
    } else onWindowChange?.(full);
  }, [action, full, onWindowChange]);

  // The PNG is an image of the plot, so the control is enabled exactly when the
  // caller handed us a plot: `renderPlot` on, and `children` present. A frame
  // holding only an empty-note has nothing to photograph, and R10.12's rule is
  // that the control then names what it needs rather than downloading nothing.
  const pngEnabled = renderPlot && children !== undefined;

  return (
    <>
      <div className="card-head">
        <h2 className="card-title" id={titleId}>
          {title}
        </h2>
        <div
          className="card-actions chart-toolbar"
          data-role="chart-toolbar"
          role="group"
          aria-label={`${title} chart toolbar`}
        >
          {/* Every control carries its `data-role` in both states, so a test or a
              stylesheet addresses the control and not its state — the row has four
              controls, and the count does not change when one of them is inert.
              The disabled form of a button-control is a real `<button disabled>`,
              which is the native idiom and the one the placeholder row used; the
              link's disabled form is a span because an anchor has no `disabled`
              attribute to set, and `aria-disabled` plus a `title` naming the
              missing input is R10.12's rule for a control that cannot act. */}
          <Control
            role="button"
            dataRole="zoom"
            label={zoomLabel(action)}
            enabled={onWindowChange !== undefined}
            needs={ZOOM_NEEDS}
            pressed={armed}
            onClick={onZoomClick}
          />

          <Control
            role="button"
            dataRole="download-png"
            label="Download PNG"
            enabled={pngEnabled}
            needs={PNG_NEEDS}
            onClick={downloadPng}
          />

          <Control
            role="button"
            dataRole="download-csv"
            label="Download CSV"
            enabled={csvEnabled}
            needs={CSV_NEEDS}
            onClick={downloadCsv}
          />

          <Control
            role="link"
            dataRole="deep-link"
            label={DEEP_LINK_LABEL}
            enabled={link !== null}
            needs={DEEP_LINK_NEEDS}
            href={link ?? undefined}
          />
        </div>
      </div>

      {note !== undefined && note.length > 0 ? <p className="card-note">{note}</p> : null}

      {renderPlot ? (
        <div
          className="chart-frame"
          data-role="plot"
          data-armed={armed ? "true" : "false"}
          ref={frameRef}
          onMouseDown={onMouseDown}
          onMouseMove={onMouseMove}
          onMouseUp={endDrag}
          onMouseLeave={endDrag}
        >
          {children ??
            (emptyNote !== undefined && emptyNote.length > 0 ? (
              <p className="chart-empty">{emptyNote}</p>
            ) : null)}
          {selection === null ? null : (
            <div
              className="chart-selection"
              data-role="zoom-selection"
              style={{
                left: Math.min(selection.from, selection.to),
                width: Math.abs(selection.to - selection.from),
              }}
            />
          )}
        </div>
      ) : null}

      {onWindowChange === undefined ? null : (
        <p className="card-note" data-role="zoom-status">
          {zoomStatus(window_, full)}
        </p>
      )}
    </>
  );
}
