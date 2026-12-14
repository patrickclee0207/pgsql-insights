/* R5.6's four controls, tested one control at a time plus the row they make.
 *
 * The requirement names four things — drag-to-zoom, Download PNG, Download CSV,
 * and the Prometheus/Grafana link — so each gets its own block here, and each is
 * tested in both of its states (the state where it can act and the state where it
 * cannot) rather than only the easy one. R10.22's bar is that the named case is in
 * the set: for a toolbar whose whole disabled-state contract is "say what is
 * missing", a suite that only renders the enabled toolbar proves nothing about the
 * disabled one. */

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactElement } from "react";
import { describe, expect, it, vi } from "vitest";

import {
  ChartToolbar,
  CSV_NEEDS,
  DEEP_LINK_LABEL,
  DEEP_LINK_NEEDS,
  PROMETHEUS_METRICS_SYSTEM_PATH,
  PNG_NEEDS,
  SVG_XMLNS,
  ZOOM_NEEDS,
  csvHref,
  csvText,
  deepLink,
  downloadFile,
  escapeCell,
  exportPlotPng,
  grafanaExplore,
  isZoomed,
  pgsiMetricsSystem,
  prometheusGraph,
  rfc3339,
  slug,
  toCsv,
  windowFromPixels,
  zoomAction,
  zoomLabel,
  zoomStatus,
  type CsvTable,
  type Download,
  type TimeWindow,
} from "./ChartToolbar";
import { formatTimestamp } from "../lib/format";

/** A click, wrapped in act() by the library, so React flushes the state update
 *  before the assertion runs (a raw dispatchEvent leaves it pending and the
 *  DOM still shows the previous render). */
function click(el: Element): void {
  fireEvent.click(el);
}

/** One hour, so every arithmetic assertion has a round number in it. */
const HOUR: TimeWindow = { start: 1_700_000_000, end: 1_700_003_600 };

const TABLE: CsvTable = {
  header: ["time", "value"],
  rows: [
    ["2023-11-14T22:13:20Z", 0.5],
    ["2023-11-14T22:14:20Z", null],
  ],
};

/** The plot frame, which is where every drag gesture happens. */
function plot(): HTMLElement {
  const el = document.querySelector<HTMLElement>('[data-role="plot"]');
  if (el === null) throw new Error("no [data-role=\"plot\"] in the rendered tree");
  return el;
}

/** Give the frame a layout. jsdom lays nothing out and answers every
 *  getBoundingClientRect with all zeros, which `windowFromPixels` reads as "no
 *  pixel-to-time mapping exists" — so a drag test has to supply the geometry the
 *  host cannot, exactly as a real browser would. */
function layOut(el: HTMLElement, left: number, width: number): void {
  vi.spyOn(el, "getBoundingClientRect").mockReturnValue({
    left,
    top: 0,
    right: left + width,
    bottom: 0,
    width,
    height: 120,
    x: left,
    y: 0,
    toJSON: () => ({}),
  } as DOMRect);
}

/* ── the window ───────────────────────────────────────────────────────────── */

describe("rfc3339", () => {
  it("renders an epoch-second value the way the API's own emitters do", () => {
    expect(rfc3339(1_700_000_000)).toBe("2023-11-14T22:13:20.000Z");
  });

  it("answers the empty string for a value that is not a number", () => {
    // `new Date(NaN).toISOString()` throws, and a thrown error inside a toolbar
    // takes the page down with it.
    expect(rfc3339(Number.NaN)).toBe("");
    expect(rfc3339(Number.POSITIVE_INFINITY)).toBe("");
  });
});

/* ── Download CSV ─────────────────────────────────────────────────────────── */

describe("escapeCell", () => {
  it("quotes only the fields that need it, doubling the quotes inside", () => {
    expect(escapeCell("plain")).toBe("plain");
    expect(escapeCell("a,b")).toBe('"a,b"');
    expect(escapeCell('say "hi"')).toBe('"say ""hi"""');
    expect(escapeCell("two\nlines")).toBe('"two\nlines"');
    expect(escapeCell("carriage\rreturn")).toBe('"carriage\rreturn"');
  });

  it("writes a null value as empty, not as \"null\" and not as 0", () => {
    // `SystemGroupView.value` is `number | null`; both fakes would be a
    // different answer than the chart's.
    expect(escapeCell(null)).toBe("");
    expect(escapeCell(0)).toBe("0");
    expect(escapeCell("")).toBe("");
  });
});

describe("toCsv", () => {
  it("emits CRLF records with the trailing CRLF RFC 4180 requires", () => {
    const csv = toCsv(TABLE);
    expect(csv).toBe(
      'time,value\r\n2023-11-14T22:13:20Z,0.5\r\n2023-11-14T22:14:20Z,\r\n',
    );
    // The trailing newline is a spec clause (§2.2), not a style choice, so it is
    // asserted on its own as well: a dropped one is the difference between a file
    // a spreadsheet opens and one it truncates.
    expect(csv.endsWith("\r\n")).toBe(true);
  });

  it("normalises every record to the header's width", () => {
    // RFC 4180 §2.6: every record in a file has the same field count.
    const csv = toCsv({
      header: ["a", "b", "c"],
      rows: [["1"], ["2", "3", "4", "dropped"]],
    });
    expect(csv).toBe("a,b,c\r\n1,,\r\n2,3,4\r\n");
  });

  it("emits a header-only file for a chart with no rows", () => {
    expect(toCsv({ header: ["time", "value"], rows: [] })).toBe("time,value\r\n");
  });
});

describe("csvText", () => {
  it("passes text through and serialises a table", () => {
    expect(csvText("already,csv\r\n")).toBe("already,csv\r\n");
    expect(csvText(TABLE)).toBe(toCsv(TABLE));
  });
});

describe("csvHref", () => {
  it("is a data URL with the bytes percent-encoded", () => {
    expect(csvHref("a,b\r\n")).toBe("data:text/csv;charset=utf-8,a%2Cb%0D%0A");
  });
});

describe("slug", () => {
  it("names a file after its chart", () => {
    expect(slug("CPU Utilization (%)")).toBe("cpu-utilization");
    expect(slug("Memory / Usage")).toBe("memory-usage");
  });

  it("falls back to `chart` when nothing survives, so the file is never nameless", () => {
    expect(slug("")).toBe("chart");
    expect(slug("  --  ")).toBe("chart");
    expect(slug("!!!")).toBe("chart");
  });
});

describe("downloadFile", () => {
  it("clicks an attached anchor and removes it again", () => {
    const clicked: HTMLAnchorElement[] = [];
    const spy = vi
      .spyOn(HTMLAnchorElement.prototype, "click")
      .mockImplementation(function (this: HTMLAnchorElement) {
        clicked.push(this);
      });

    downloadFile({ href: "data:text/csv;charset=utf-8,x", filename: "cpu.csv" });

    expect(spy).toHaveBeenCalledTimes(1);
    expect(clicked[0]?.getAttribute("href")).toBe("data:text/csv;charset=utf-8,x");
    // The `download` attribute is what makes this a save instead of a
    // navigation, and it only works while the anchor is attached — which is why
    // the append precedes the click and the remove follows it.
    expect(clicked[0]?.getAttribute("download")).toBe("cpu.csv");
    expect(document.body.querySelector("a")).toBeNull();
    spy.mockRestore();
  });
});

/* ── the Prometheus/Grafana link ──────────────────────────────────────────── */

describe("grafanaExplore", () => {
  it("builds the payload Grafana's own export writes, in milliseconds", () => {
    const url = grafanaExplore("rate(x[5m])", HOUR, "pgsi-ds");
    expect(url.startsWith("explore?left=")).toBe(true);
    const left = JSON.parse(decodeURIComponent(url.slice("explore?left=".length)));
    expect(left.datasource).toEqual({ type: "prometheus", uid: "pgsi-ds" });
    expect(left.queries).toEqual([{ refId: "A", expr: "rate(x[5m])", range: false }]);
    // Grafana's unit is ms and the API's is seconds; the * 1000 is the whole
    // difference and the classic way to get a Grafana link pointed at 1970.
    expect(left.range).toEqual({
      from: String(HOUR.start * 1000),
      to: String(HOUR.end * 1000),
    });
  });

  it("defaults the datasource uid to `prometheus`", () => {
    const left = JSON.parse(
      decodeURIComponent(grafanaExplore("up", HOUR).slice("explore?left=".length)),
    );
    expect(left.datasource.uid).toBe("prometheus");
  });
});

describe("prometheusGraph", () => {
  it("uses the g0.-prefixed params the Prometheus UI itself writes", () => {
    const url = new URL(`https://p.example/${prometheusGraph("up", HOUR)}`);
    expect(url.pathname).toBe("/graph");
    expect(url.searchParams.get("g0.expr")).toBe("up");
    expect(url.searchParams.get("g0.tab")).toBe("0");
    expect(url.searchParams.get("g0.start")).toBe(String(HOUR.start));
    expect(url.searchParams.get("g0.end")).toBe(String(HOUR.end));
  });
});

describe("pgsiMetricsSystem", () => {
  it("uses the contract's parameter names, not Prometheus'", () => {
    // `promqlQuery` (api/openapi.yaml:3535) with `query` as the alias; `startTime`
    // and `endTime` (:3579, :3592).
    const url = new URL(`https://pgsi.example${pgsiMetricsSystem("up", HOUR)}`);
    expect(url.pathname).toBe(PROMETHEUS_METRICS_SYSTEM_PATH);
    expect(url.searchParams.get("promqlQuery")).toBe("up");
    expect(url.searchParams.get("query")).toBeNull();
    expect(url.searchParams.get("startTime")).toBe(rfc3339(HOUR.start));
    expect(url.searchParams.get("endTime")).toBe(rfc3339(HOUR.end));
  });

  it("always emits both bounds, because one bound alone is a 400", () => {
    // api/openapi.yaml:3585-3587: "Set with `endTime` or not at all: one bound
    // alone is 400." A window with a zero start still gets a start.
    const url = new URL(`https://pgsi.example${pgsiMetricsSystem("up", { start: 0, end: 0 })}`);
    expect(url.searchParams.get("startTime")).toBe("1970-01-01T00:00:00.000Z");
    expect(url.searchParams.get("endTime")).toBe("1970-01-01T00:00:00.000Z");
  });
});

describe("deepLink", () => {
  it("returns null when there is no PromQL to build from", () => {
    // The named case: a panel whose `promql` is empty has no link, and the
    // caller renders the control as disabled rather than as a link to nowhere.
    expect(deepLink("", HOUR)).toBeNull();
    expect(deepLink("   ", HOUR)).toBeNull();
  });

  it("prefers Grafana, then Prometheus, then our own route", () => {
    const both = { grafanaBase: "https://g.example/", prometheusBase: "https://p.example" };
    expect(deepLink("up", HOUR, both)).toBe(`https://g.example/${grafanaExplore("up", HOUR)}`);
    expect(deepLink("up", HOUR, { prometheusBase: "https://p.example/" })).toBe(
      `https://p.example/${prometheusGraph("up", HOUR)}`,
    );
    // Neither configured: the app's own route, which the binary always serves.
    expect(deepLink("up", HOUR)).toBe(pgsiMetricsSystem("up", HOUR));
  });

  it("normalises a trailing slash so the join never doubles it", () => {
    // `https://g.example/` + `/explore` is the whole bug class for a deep link.
    expect(deepLink("up", HOUR, { grafanaBase: "https://g.example///" })).toBe(
      `https://g.example/${grafanaExplore("up", HOUR)}`,
    );
    expect(deepLink("up", HOUR, { prometheusBase: "https://p.example//" })).toBe(
      `https://p.example/${prometheusGraph("up", HOUR)}`,
    );
  });

  it("treats a whitespace-only base as unset", () => {
    expect(deepLink("up", HOUR, { grafanaBase: "  ", prometheusBase: " " })).toBe(
      pgsiMetricsSystem("up", HOUR),
    );
  });
});

/* ── drag-to-zoom ─────────────────────────────────────────────────────────── */

describe("zoomAction / zoomLabel", () => {
  it("arms, cancels, and resets — one control, three states", () => {
    expect(zoomAction(HOUR, HOUR, false)).toBe("arm");
    expect(zoomLabel("arm")).toBe("Drag to zoom");

    expect(zoomAction({ start: 1, end: 2 }, HOUR, true)).toBe("disarm");
    expect(zoomLabel("disarm")).toBe("Cancel drag");

    expect(zoomAction({ start: 1, end: 2 }, HOUR, false)).toBe("reset");
    expect(zoomLabel("reset")).toBe("Reset zoom");
  });

  it("prefers cancel over reset while a drag is in flight", () => {
    // A zoomed chart mid-drag: the useful action is to abandon the drag, not to
    // forget it happened.
    expect(zoomAction({ start: 1, end: 2 }, HOUR, true)).toBe("disarm");
  });
});

describe("isZoomed", () => {
  it("is true when either bound moved", () => {
    expect(isZoomed(HOUR, HOUR)).toBe(false);
    expect(isZoomed({ start: HOUR.start + 1, end: HOUR.end }, HOUR)).toBe(true);
    expect(isZoomed({ start: HOUR.start, end: HOUR.end - 1 }, HOUR)).toBe(true);
  });
});

describe("windowFromPixels", () => {
  it("maps a pixel range onto the time range it stands for", () => {
    // A 400px plot showing one hour: 100px is a quarter of it, 200px is half.
    expect(windowFromPixels(100, 200, 400, HOUR)).toEqual({
      start: 1_700_000_900,
      end: 1_700_001_800,
    });
  });

  it("reads a right-to-left drag as the same range", () => {
    expect(windowFromPixels(200, 100, 400, HOUR)).toEqual(windowFromPixels(100, 200, 400, HOUR));
  });

  it("clamps a selection that leaves the plot", () => {
    expect(windowFromPixels(-50, 900, 400, HOUR)).toEqual(HOUR);
  });

  it("refuses to zoom on a click, which has no width to map", () => {
    expect(windowFromPixels(100, 100, 400, HOUR)).toEqual(HOUR);
  });

  it("returns the window unchanged when the plot has no width", () => {
    // jsdom's answer for every element. Dividing by it would give Infinity
    // bounds; the honest answer is that there is no mapping.
    expect(windowFromPixels(10, 20, 0, HOUR)).toEqual(HOUR);
    expect(windowFromPixels(Number.NaN, 20, 400, HOUR)).toEqual(HOUR);
    expect(windowFromPixels(10, Number.NaN, 400, HOUR)).toEqual(HOUR);
  });

  it("returns the window unchanged when the window itself is empty", () => {
    expect(windowFromPixels(10, 20, 400, { start: 5, end: 5 })).toEqual({ start: 5, end: 5 });
  });
});

describe("zoomStatus", () => {
  it("describes the gesture when the chart is not zoomed", () => {
    expect(zoomStatus(HOUR, HOUR)).toContain("Drag-to-zoom is a gesture on the plot");
  });

  it("names both ranges when it is", () => {
    const zoomed = { start: 1_700_000_900, end: 1_700_001_800 };
    // The two ranges are composed through the shared formatter rather than
    // hardcoded: `formatTimestamp` renders in the browser's local zone with the
    // zone labelled (R10.21), so a literal here would be a test of the machine's
    // timezone. What is under test is which range sits in which slot — the
    // visible one first, the full one after "of" — and that the toolbar reuses
    // the shared formatter instead of formatting a timestamp a second way.
    const visible = `${formatTimestamp(rfc3339(zoomed.start))} – ${formatTimestamp(rfc3339(zoomed.end))}`;
    const full = `${formatTimestamp(rfc3339(HOUR.start))} – ${formatTimestamp(rfc3339(HOUR.end))}`;
    expect(zoomStatus(zoomed, HOUR)).toBe(`Zoomed to ${visible} of ${full}.`);
  });
});

/* ── Download PNG ─────────────────────────────────────────────────────────── */

describe("exportPlotPng", () => {
  it("returns null when there is no plot to photograph", async () => {
    await expect(exportPlotPng(null, "cpu")).resolves.toBeNull();
  });

  it("returns null when the plot has no drawable markup", async () => {
    const { container } = render(<div data-role="plot" />);
    const el = container.querySelector<HTMLElement>('[data-role="plot"]');
    if (el === null) throw new Error("the rendered div disappeared");
    await expect(exportPlotPng(el, "cpu")).resolves.toBeNull();
  });

  it("hands back the serialised SVG where the host has no canvas", async () => {
    // jsdom answers "Not implemented" for getContext and returns a null context,
    // which is the same shape as a headless host. The rule is that the extension
    // follows the bytes: SVG content is named .svg, not .png.
    const { container } = render(
      <div data-role="plot">
        <svg width="400" height="120" />
      </div>,
    );
    const el = container.querySelector<HTMLElement>('[data-role="plot"]');
    if (el === null) throw new Error("the rendered div disappeared");
    const image = await exportPlotPng(el, "cpu");
    expect(image).not.toBeNull();
    expect(image?.filename).toBe("cpu.svg");
    expect(image?.mime).toBe("image/svg+xml");
    const markup = decodeURIComponent(image?.href.replace("data:image/svg+xml;charset=utf-8,", "") ?? "");
    expect(markup).toContain(`xmlns="${SVG_XMLNS}"`);
    expect(markup).toContain("width=\"400\"");
  });

  it("serialises the svg itself when the plot element is the svg", async () => {
    const { container } = render(<svg width="10" height="10" />);
    const svg = container.querySelector("svg");
    if (svg === null) throw new Error("the rendered svg disappeared");
    const image = await exportPlotPng(svg, "spark");
    expect(image?.filename).toBe("spark.svg");
  });
});

/* ── the row ──────────────────────────────────────────────────────────────── */

describe("ChartToolbar", () => {
  it("renders the four controls R5.6 names, in a named group under the title", () => {
    render(
      <ChartToolbar
        title="CPU"
        promql="avg(rate(pgsi_cpu_seconds_total[5m]))"
        window={HOUR}
        onWindowChange={() => undefined}
        csv={TABLE}
      >
        <svg width="400" height="120" />
      </ChartToolbar>,
    );

    expect(screen.getByRole("heading", { name: "CPU" })).toBeInTheDocument();
    const group = screen.getByRole("group", { name: "CPU chart toolbar" });
    // Four controls, and the count is the requirement's, not a layout detail.
    expect(group.querySelectorAll('[data-role="zoom"]').length).toBe(1);
    expect(group.querySelectorAll('[data-role="download-png"]').length).toBe(1);
    expect(group.querySelectorAll('[data-role="download-csv"]').length).toBe(1);
    expect(group.querySelectorAll('[data-role="deep-link"]').length).toBe(1);
    expect(group.querySelectorAll("button, a").length).toBe(4);
  });

  it("disables every control it cannot act on and names what each one needs", () => {
    // The all-inert state: no promql, no rows, no way to change the window, no
    // plot. This is the state the placeholder row used to render as three
    // disabled buttons, and it is the state R10.12 governs.
    render(<ChartToolbar title="Disk" promql="" window={HOUR} />);
    const group = screen.getByRole("group", { name: "Disk chart toolbar" });

    const zoom = group.querySelector<HTMLButtonElement>('[data-role="zoom"]');
    const png = group.querySelector<HTMLButtonElement>('[data-role="download-png"]');
    const csv = group.querySelector<HTMLButtonElement>('[data-role="download-csv"]');
    const link = group.querySelector('[data-role="deep-link"]');

    expect(zoom?.disabled).toBe(true);
    expect(zoom?.title).toBe(`Drag to zoom: disabled, needs ${ZOOM_NEEDS}.`);
    expect(png?.disabled).toBe(true);
    expect(png?.title).toBe(`Download PNG: disabled, needs ${PNG_NEEDS}.`);
    expect(csv?.disabled).toBe(true);
    expect(csv?.title).toBe(`Download CSV: disabled, needs ${CSV_NEEDS}.`);
    // An anchor has no `disabled` attribute, so its inert form is a span that
    // says the same thing in the same shape.
    expect(link?.tagName).toBe("SPAN");
    expect(link?.getAttribute("aria-disabled")).toBe("true");
    expect(link?.getAttribute("title")).toBe(
      `${DEEP_LINK_LABEL}: disabled, needs ${DEEP_LINK_NEEDS}.`,
    );
  });

  it("links out to the target built from the panel's PromQL", () => {
    render(
      <ChartToolbar
        title="CPU"
        promql="avg(rate(pgsi_cpu_seconds_total[5m]))"
        window={HOUR}
        onWindowChange={() => undefined}
        grafanaBase="https://g.example"
        csv={TABLE}
      />,
    );
    const link = screen.getByRole("link", { name: DEEP_LINK_LABEL });
    expect(link).toHaveAttribute("href", `https://g.example/${grafanaExplore("avg(rate(pgsi_cpu_seconds_total[5m]))", HOUR)}`);
    expect(link).toHaveAttribute("target", "_blank");
    expect(link).toHaveAttribute("rel", "noopener noreferrer");
  });

  it("downloads the CSV the panel was given", () => {
    const downloads: Download[] = [];
    render(
      <ChartToolbar
        title="CPU"
        promql="up"
        window={HOUR}
        onWindowChange={() => undefined}
        csv={TABLE}
        onDownload={(d) => downloads.push(d)}
      >
        <svg width="400" height="120" />
      </ChartToolbar>,
    );

    click(screen.getByRole("button", { name: "Download CSV" }));

    expect(downloads).toEqual([
      { href: csvHref(toCsv(TABLE)), filename: "cpu.csv" },
    ]);
  });

  it("waits for the fetcher form and downloads what it resolves to", async () => {
    const downloads: Download[] = [];
    render(
      <ChartToolbar
        title="CPU"
        promql="up"
        window={HOUR}
        onWindowChange={() => undefined}
        fetchCsv={async () => "time,value\r\n"}
        onDownload={(d) => downloads.push(d)}
      >
        <svg width="400" height="120" />
      </ChartToolbar>,
    );

    click(screen.getByRole("button", { name: "Download CSV" }));
    expect(downloads).toEqual([]); // the rows are one request away, not in hand

    await waitFor(() => expect(downloads).toHaveLength(1));
    expect(downloads[0]).toEqual({ href: csvHref("time,value\r\n"), filename: "cpu.csv" });
  });

  it("downloads nothing when the plot has no image to hand back", async () => {
    const downloads: Download[] = [];
    render(
      <ChartToolbar
        title="CPU"
        promql="up"
        window={HOUR}
        onWindowChange={() => undefined}
        csv={TABLE}
        exportPng={async () => null}
        onDownload={(d) => downloads.push(d)}
      >
        <svg width="400" height="120" />
      </ChartToolbar>,
    );

    click(screen.getByRole("button", { name: "Download PNG" }));
    await waitFor(() => expect(downloads).toEqual([]));
  });

  it("asks the plot's own exporter and names the file after the chart", async () => {
    const seen: [Element | null, string][] = [];
    const downloads: Download[] = [];
    const png = { href: "data:image/png;base64,AAAA", filename: "cpu.png", mime: "image/png" };
    render(
      <ChartToolbar
        title="CPU"
        promql="up"
        window={HOUR}
        onWindowChange={() => undefined}
        csv={TABLE}
        exportPng={async (el, stem) => {
          seen.push([el, stem]);
          return png;
        }}
        onDownload={(d) => downloads.push(d)}
      >
        <svg width="400" height="120" />
      </ChartToolbar>,
    );

    click(screen.getByRole("button", { name: "Download PNG" }));
    await waitFor(() => expect(downloads).toEqual([png]));
    // The plot it was handed is the toolbar's own frame, and the stem is the title.
    expect(seen).toHaveLength(1);
    expect(seen[0]?.[0]).toBe(plot());
    expect(seen[0]?.[1]).toBe("cpu");
  });

  it("arms the gesture, draws the selection, and zooms to what it covers", () => {
    const changes: TimeWindow[] = [];
    // The range lives in the caller, not in the toolbar: the toolbar asks for a
    // new one and the page decides. The test plays both sides — it records what
    // the toolbar asks for and hands it back, which is what a page does.
    const toolbarFor = (win: TimeWindow): ReactElement => (
      <ChartToolbar
        title="CPU"
        promql="up"
        window={win}
        fullWindow={HOUR}
        onWindowChange={(w) => changes.push(w)}
        csv={TABLE}
      >
        <svg width="400" height="120" />
      </ChartToolbar>
    );
    const { rerender } = render(toolbarFor(HOUR));
    const frame = plot();
    layOut(frame, 100, 400);
    const zoom = screen.getByRole("button", { name: "Drag to zoom" });

    click(zoom);
    expect(zoom).toHaveAttribute("aria-pressed", "true");
    expect(zoom).toHaveAccessibleName("Cancel drag");
    expect(frame.getAttribute("data-armed")).toBe("true");
    // Arming alone draws nothing: a band with no drag has no width.
    expect(frame.querySelector('[data-role="zoom-selection"]')).toBeNull();

    fireEvent.mouseDown(frame, { clientX: 200 });
    fireEvent.mouseMove(frame, { clientX: 300 });
    const band = frame.querySelector('[data-role="zoom-selection"]');
    expect(band).not.toBeNull();
    expect(band).toHaveStyle({ left: "100px", width: "100px" });

    fireEvent.mouseUp(frame, { clientX: 300 });

    // 100px..200px of a 400px plot showing one hour is the second quarter of it.
    expect(changes).toEqual([{ start: 1_700_000_900, end: 1_700_001_800 }]);
    expect(frame.querySelector('[data-role="zoom-selection"]')).toBeNull();
    // The drag is over, so the control is no longer armed — and once the page
    // hands the narrowed range back, the control's next action is the way back.
    // The label follows the props, never a memory of its own.
    rerender(toolbarFor(changes[0] ?? HOUR));
    expect(screen.getByRole("button", { name: "Reset zoom" })).toBeInTheDocument();
  });

  it("cancels a drag in flight without changing the window", () => {
    const changes: TimeWindow[] = [];
    render(
      <ChartToolbar
        title="CPU"
        promql="up"
        window={HOUR}
        onWindowChange={(w) => changes.push(w)}
        csv={TABLE}
      >
        <svg width="400" height="120" />
      </ChartToolbar>,
    );
    const frame = plot();
    layOut(frame, 100, 400);

    click(screen.getByRole("button", { name: "Drag to zoom" }));
    fireEvent.mouseDown(frame, { clientX: 200 });
    fireEvent.mouseMove(frame, { clientX: 300 });
    click(screen.getByRole("button", { name: "Cancel drag" }));

    expect(changes).toEqual([]);
    expect(frame.querySelector('[data-role="zoom-selection"]')).toBeNull();
    expect(screen.getByRole("button", { name: "Drag to zoom" })).toBeInTheDocument();
  });

  it("resets a zoomed chart back to the full window", () => {
    const changes: TimeWindow[] = [];
    const zoomed = { start: 1_700_000_900, end: 1_700_001_800 };
    render(
      <ChartToolbar
        title="CPU"
        promql="up"
        window={zoomed}
        fullWindow={HOUR}
        onWindowChange={(w) => changes.push(w)}
        csv={TABLE}
      >
        <svg width="400" height="120" />
      </ChartToolbar>,
    );

    click(screen.getByRole("button", { name: "Reset zoom" }));
    expect(changes).toEqual([HOUR]);
  });

  it("leaves the window alone when a drag maps to the range it already has", () => {
    const changes: TimeWindow[] = [];
    render(
      <ChartToolbar
        title="CPU"
        promql="up"
        window={HOUR}
        onWindowChange={(w) => changes.push(w)}
        csv={TABLE}
      >
        <svg width="400" height="120" />
      </ChartToolbar>,
    );
    const frame = plot();
    // No layout stubbed: the drag has no width to map, so it selects nothing and
    // the page is not told the range changed.
    click(screen.getByRole("button", { name: "Drag to zoom" }));
    fireEvent.mouseDown(frame, { clientX: 200 });
    fireEvent.mouseUp(frame, { clientX: 200 });

    expect(changes).toEqual([]);
  });

  it("shows the zoom status line only for a chart that can be zoomed", () => {
    const { rerender } = render(
      <ChartToolbar title="CPU" promql="up" window={HOUR} csv={TABLE}>
        <svg width="400" height="120" />
      </ChartToolbar>,
    );
    expect(document.querySelector('[data-role="zoom-status"]')).toBeNull();

    rerender(
      <ChartToolbar title="CPU" promql="up" window={HOUR} onWindowChange={() => undefined} csv={TABLE}>
        <svg width="400" height="120" />
      </ChartToolbar>,
    );
    expect(document.querySelector('[data-role="zoom-status"]')?.textContent).toContain(
      "Drag-to-zoom is a gesture on the plot",
    );
  });

  it("renders the card note and the empty-plot explanation it is given", () => {
    render(<ChartToolbar title="CPU" promql="up" window={HOUR} note="seconds · pg_stat_statements" emptyNote="Nothing here yet." />);
    expect(screen.getByText("seconds · pg_stat_statements")).toBeInTheDocument();
    expect(screen.getByText("Nothing here yet.")).toBeInTheDocument();
  });

  it("renders no note and no empty-plot sentence when given neither", () => {
    const { container } = render(<ChartToolbar title="CPU" promql="up" window={HOUR} />);
    // A note that describes a state the chart is not in is the same class of lie
    // as a chart that draws a value it does not have, so absence renders as
    // absence rather than as an empty paragraph.
    expect(container.querySelectorAll(".card-note").length).toBe(0);
    expect(container.querySelectorAll(".chart-empty").length).toBe(0);
  });
});
