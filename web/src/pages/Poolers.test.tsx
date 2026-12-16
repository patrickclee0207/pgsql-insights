/* R10.11's poolers page — the page whose requirement asks for two things from
 * two routes, and where the charter's R10.22 bar actually bites.
 *
 * `ClientAddresses.test.tsx` is the structural precedent (a rollup page with one
 * payload and one fetcher); `Queries.test.tsx` is the chart precedent. This file
 * copies their layout — table, cells, header, R10.12 states, params, fetch
 * envelope — because the contract each suite states is the same one, and a
 * fourth spelling of it is a fourth place for the rules to drift.
 *
 * What is this file's alone comes from two requirements. R10.11
 * (`../../../requirements.md:208`) asks for "pgbouncer utilisation and stats
 * charts *beside* R6.5's configuration", so the suite asserts the pairing as a
 * layout (`PoolerSection` renders both, in that order) and the chart set as an
 * inventory (the nine families, in the order the route's
 * `d72e464:api/openapi.yaml:1320-1323`/`:1334-1338` catalogue lists them, because R6.2
 * and R6.3 name exactly those nine and a tenth chart would be the page's own
 * idea). And R10.22's banner test has a named case the charter records as having
 * been missed once for being tested only in its easy form: *truncated* and
 * *partial* together. `./ClientAddresses.test.tsx:359-391` carries both that
 * case and the "truncated alone" case; this file carries both too, with the
 * poolers noun, because `POOLER_NOUN` (`../api/envelope.ts:1535`) is what the
 * composed sentence counts here and a copy of the fleet's string would pass a
 * test about the wrong noun.
 *
 * Rendered directly, not through `<App>`, for the reason
 * `./ClientAddresses.test.tsx:26-29` gives: the mount is `routes.test.tsx`'s to
 * assert, and `PageProps<T>` exists so a page test can pass the props the shell
 * will without routing.
 */

import { act, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { ClientConfig, PoolersParams } from "../api/client";
import { FIXTURE_METRICS_SYSTEM, FIXTURE_POOLERS } from "../api/fixtures";
import type { Envelope, PoolerView, PromQLQueryResponse, PromQLSeries } from "../api/types";
import { buildPath } from "../routes";
import { DEFAULT_STATE, TIME_RANGES, type TimeRange, type UrlState } from "../state/urlState";
import { formatDurationMs, formatSize, formatTimestamp } from "../lib/format";
import {
  POOLER_CHARTS,
  POOLER_METRICS_QUERY,
  PoolerConfigPanel,
  PoolersPage,
  poolerMetricsParamsFrom,
  poolersKey,
  poolersParamsFrom,
  seriesFor,
  seriesOf,
  usePoolersFetch,
  type PoolersPageProps,
} from "./Poolers";

const CFG: ClientConfig = { source: "fixture", apiBase: "", fixture: "fleet", delayMs: 0 };
const HTTP: ClientConfig = { source: "http", apiBase: "", fixture: "fleet", delayMs: 0 };
const CLUSTER_ID = "ai-api-gateway/rev-proxy-pg";

/** The unstubbed fetch, so the http-arm suite can put it back. */
const realFetch = globalThis.fetch;

/** The URL this page is mounted from: `web/src/routes.ts:313`'s
 *  `/c/:ns/:name/poolers`. */
const URL_STATE: UrlState = { ...DEFAULT_STATE, page: "poolers", cluster: CLUSTER_ID };

/** The fixture's one pooler, named because six tests read it. */
const POOLER = FIXTURE_POOLERS.data[0]!;

/** Every render starts from the documented default column set — the reason is
 *  `./ClientAddresses.test.tsx:69-77`'s: a persisted selection from an earlier
 *  test outranks `DEFAULTS`, so a suite that drove a menu would leak it here. */
beforeEach(() => {
  try {
    globalThis.localStorage?.clear();
  } catch {
    // Accessing the property itself threw: storage is absent.
  }
});

function renderPage(overrides: Partial<PoolersPageProps> = {}) {
  const onPatch = vi.fn();
  const props: PoolersPageProps = {
    state: URL_STATE,
    onPatch,
    cfg: CFG,
    fixtureOverride: FIXTURE_POOLERS,
    metricsOverride: FIXTURE_METRICS_SYSTEM,
    ...overrides,
  };
  return { ...render(<PoolersPage {...props} />), onPatch };
}

/** The fixture with its payload replaced. `meta` carries over so a test about
 *  one row does not also change the header stamp. */
function envelopeWith(data: PoolerView[]): Envelope<PoolerView> {
  return { ...FIXTURE_POOLERS, data };
}

/* ── 1. the layout R10.11 specifies ────────────────────────────────────────── */

describe("PoolersPage — R10.11's layout", () => {
  it("renders the shell for a cluster URL", () => {
    const { container } = renderPage();
    expect(container.querySelector('[data-page="poolers"]')).not.toBeNull();
    // The exact `web/src/routes.ts:312` title, which `routes.test.tsx`'s
    // `R10_3_TITLES` asserts for the nav and this asserts for the page.
    expect(screen.getByRole("heading", { level: 1, name: "Poolers" })).toBeInTheDocument();
  });

  it("renders one section per pooler, keyed by name", () => {
    const { container } = renderPage();
    const sections = [...container.querySelectorAll("section[data-pooler]")].map((s) =>
      s.getAttribute("data-pooler"),
    );
    expect(sections).toEqual(FIXTURE_POOLERS.data.map((p) => p.name));
    expect(sections).toEqual(["rev-proxy-pg-pooler"]);
  });

  it("puts the nine charts beside the configuration, in that order", () => {
    // R10.11's wording is "charts *beside* the configuration", and the page's
    // answer is `.pooler-layout` with `.pooler-charts` first and the config
    // panel second. Asserting the order is the only way to test "beside": a
    // page that stacked them vertically renders the same two blocks, and a test
    // that only looks for both cannot tell that apart from a page that put the
    // panel first.
    const { container } = renderPage();
    const layout = container.querySelector(".pooler-layout");
    expect(layout).not.toBeNull();
    const kids = [...(layout?.children ?? [])];
    expect(kids.map((k) => k.className)).toEqual(["pooler-charts", "pooler-config"]);
    // Nine figures, one per family — the requirement's inventory, not the
    // page's selection.
    expect(container.querySelectorAll(".pooler-charts .small-multiple")).toHaveLength(9);
  });

  it("renders the R6.5 configuration panel beside them", () => {
    const { container } = renderPage();
    const panel = container.querySelector('[data-panel="config"]');
    expect(panel).not.toBeNull();
    expect(panel?.textContent).toContain("Configuration");
    // R6.5's five named fields, verbatim, in the order the requirement lists
    // them. A rename here is a field the requirement names that the UI lost.
    const labels = [...(panel?.querySelectorAll("dt") ?? [])].map((dt) => dt.textContent);
    expect(labels.slice(0, 5)).toEqual([
      "Pool mode",
      "Type",
      "default_pool_size",
      "max_client_conn",
      "min_pool_size",
    ]);
  });
});

/* ── 2. the chart inventory (R6.2 + R6.3) ──────────────────────────────────── */

describe("POOLER_CHARTS — the nine families", () => {
  it("declares the four pools_* and five stats_total_* families, in catalogue order", () => {
    // `d72e464:api/openapi.yaml:1320-1323` lists the four `pgbouncer_pools_*` families
    // and `:1334-1338` the five `pgbouncer_stats_total_*` ones. R6.2 owns the
    // first four and R6.3 the last five, so this list is two requirements'
    // metric sets and the order is the document's.
    expect(POOLER_CHARTS.map((c) => c.metric)).toEqual([
      "pgsi_pgbouncer_pools_cl_waiting",
      "pgsi_pgbouncer_pools_client_server_ratio",
      "pgsi_pgbouncer_pools_saturation",
      "pgsi_pgbouncer_pools_sv_active",
      "pgsi_pgbouncer_stats_total_query_count",
      "pgsi_pgbouncer_stats_total_received",
      "pgsi_pgbouncer_stats_total_sent",
      "pgsi_pgbouncer_stats_total_wait_time",
      "pgsi_pgbouncer_stats_total_xact_count",
    ]);
    expect(new Set(POOLER_CHARTS.map((c) => c.metric)).size).toBe(9);
  });

  it("formats each family in its own unit, not a shared one", () => {
    // Nine families in five units (a count, a ratio, a boolean, a byte count, a
    // duration). One formatter for all nine is the R16.8 bug class on the chart
    // side: `stats_total_received` rendered as `8,412,093` where the pooler
    // means 8.4 MB, and `wait_time` — microseconds in the family, milliseconds
    // in `formatDurationMs` — rendered as `1,042 ms` where it means 1.04 ms.
    const byMetric = new Map(POOLER_CHARTS.map((c) => [c.metric, c.format]));
    expect(byMetric.get("pgsi_pgbouncer_pools_cl_waiting")!(7)).toBe("7");
    // Two decimals, because the ratio is the one value the fixture carries at
    // that precision and a `formatNumber(x)` would round 4.10 to 4.
    expect(byMetric.get("pgsi_pgbouncer_pools_client_server_ratio")!(4.10)).toBe("4.10");
    // The boolean family renders yes/no, not 1/0: a `1` in a chart titled
    // "Saturation" reads as a count.
    expect(byMetric.get("pgsi_pgbouncer_pools_saturation")!(1)).toBe("yes");
    expect(byMetric.get("pgsi_pgbouncer_pools_saturation")!(0)).toBe("no");
    expect(byMetric.get("pgsi_pgbouncer_stats_total_received")!(8412093)).toBe(
      formatSize(8412093),
    );
    // The family is in microseconds (the exporter's HELP line, at
    // `web/src/pages/Poolers.tsx:177`); `formatDurationMs` takes ms, so the chart
    // divides. A formatter that multiplied would render "17m 23s" for 1.04 ms.
    expect(byMetric.get("pgsi_pgbouncer_stats_total_wait_time")!(1042.5)).toBe(
      formatDurationMs(1042.5 / 1000),
    );
  });

  it("asks for all nine in one query, and the query names exactly those nine", () => {
    // One request, not nine: `/metrics/query` and `/metrics/system` take a
    // single `query` param, and a `{__name__=~"a|b|c"}` selector is how nine
    // families go into one request. The alternation is derived from the list,
    // so a tenth chart adds itself to the query — and a chart added to the
    // query without being added to the list (or the reverse) fails here.
    expect(POOLER_METRICS_QUERY).toBe(
      `{__name__=~"${POOLER_CHARTS.map((c) => c.metric).join("|")}"}[^:]*`,
    );
    for (const chart of POOLER_CHARTS) {
      expect(POOLER_METRICS_QUERY).toContain(chart.metric);
    }
  });
});

/* ── 3. seriesFor — distributing one response over nine charts ─────────────── */

describe("seriesOf / seriesFor", () => {
  /** A response with one series carrying `metric` and either `value` or
   *  `values`. */
  function responseWith(series: PromQLSeries[]): PromQLQueryResponse {
    return { promqlResult: { resultType: "matrix", result: series } };
  }

  const waiting = POOLER_CHARTS[0]!;
  const sent = POOLER_CHARTS[6]!;

  it("reads the result array out of the polymorphic `result` field", () => {
    // `../api/types.ts:1150` types `result` as `PromQLSeries[] | number |
    // string`; a page that indexes it unconditionally is a page that compiles
    // and crashes on a scalar answer.
    const one: PromQLSeries = { metric: { __name__: waiting.metric }, values: [[1795194720, "1"]] };
    expect(seriesOf(responseWith([one]))).toEqual([one]);
    expect(seriesOf({ promqlResult: { resultType: "scalar", result: 42 } })).toEqual([]);
    expect(seriesOf({ promqlResult: null })).toEqual([]);
    expect(seriesOf(undefined)).toEqual([]);
  });

  it("matches a chart to its own series by __name__", () => {
    const all = FIXTURE_METRICS_SYSTEM;
    const first = seriesFor(all, waiting, POOLER);
    const second = seriesFor(all, sent, POOLER);
    expect(first).toHaveLength(6);
    expect(second).toHaveLength(6);
    // The two charts read two different series, not the first one twice — the
    // failure mode of a `seriesFor` that ignores `chart.metric`.
    expect(first[0]![1]).toBe("0");
    expect(second[0]![1]).toBe("20411788");
  });

  it("prefers the series whose `pooler` label matches the row", () => {
    // Two poolers in one response, and each pooler's section must draw its own
    // series. Without the pooler arm, every section on a two-pooler cluster
    // renders the first pooler's charts.
    const other: PromQLSeries = {
      metric: { __name__: waiting.metric, pooler: "other-pooler", namespace: "ns", cluster: "c" },
      values: [[1795194720, "99"]],
    };
    const mine: PromQLSeries = {
      metric: { __name__: waiting.metric, pooler: POOLER.name, namespace: POOLER.namespace, cluster: POOLER.cluster! },
      values: [[1795194720, "7"], [1795198320, "3"]],
    };
    expect(seriesFor(responseWith([other, mine]), waiting, POOLER)).toEqual(mine.values);
    expect(seriesFor(responseWith([mine, other]), waiting, POOLER)).toEqual(mine.values);
  });

  it("falls back to the lone series when it has no __name__", () => {
    // The two published examples (`d72e464:api/openapi.yaml:1258-1262`, `:1378-1383`)
    // omit `__name__`, so a one-series response with no name is the shape the
    // contract actually publishes; every chart in that case draws the same
    // series, which is what the fixture's own docblock says to do.
    const nameless: PromQLSeries = { metric: { namespace: "ns" }, value: [1795194720, "5"] };
    const r = responseWith([nameless]);
    expect(seriesFor(r, waiting, POOLER)).toEqual([[1795194720, "5"]]);
  });

  it("reads `value` when a series has no `values`", () => {
    // The instant-vector arm: `value` is `[ts, "x"]`, `values` is the array form,
    // and both are optional on `PromQLSeries` so one type serves both result
    // types. A page that reads only `values` renders an empty chart for every
    // vector answer.
    const vector: PromQLQueryResponse = {
      promqlResult: { resultType: "vector", result: [{ metric: { __name__: waiting.metric }, value: [1795194720, "3"] }] },
    };
    expect(seriesFor(vector, waiting, POOLER)).toEqual([[1795194720, "3"]]);
  });

  it("returns nothing for a family the response has no series for", () => {
    // R10.13's rule: no series is an explanation, not a blank box. The page
    // renders `.chart-empty` for this case, and the empty array is what makes
    // that branch reachable rather than a zero-length sparkline.
    const r = responseWith([
      { metric: { __name__: "pgsi_cnpg_pg_status", namespace: "ns" }, value: [1795194720, "1"] },
    ]);
    expect(seriesFor(r, waiting, POOLER)).toEqual([]);
  });

  it("renders the empty-chart explanation for every family when metrics are absent", () => {
    // The state the fixture's `metricsOverride` hides: a page with a pooler list
    // and no metrics answer. Nine explanations, not nine empty boxes.
    const { container } = renderPage({ metricsOverride: undefined, cfg: { ...CFG, delayMs: 60_000 } });
    const empties = [...container.querySelectorAll("[data-testid^='chart-empty-']")];
    expect(empties).toHaveLength(9);
    expect(empties[0]?.getAttribute("data-testid")).toBe(
      `chart-empty-${POOLER_CHARTS[0]!.metric}`,
    );
  });
});

/* ── 4. R6.5's panel, and the optionals the DTO omits ──────────────────────── */

describe("PoolerConfigPanel", () => {
  it("renders every field the fixture sends", () => {
    const { container } = render(<PoolerConfigPanel pooler={POOLER} />);
    const rows = new Map(
      [...container.querySelectorAll("dl.rl-grid > dt")].map((dt, i) => [
        dt.textContent,
        container.querySelectorAll("dl.rl-grid > dd")[i]?.textContent,
      ]),
    );
    expect(rows.get("Pool mode")).toBe("transaction");
    expect(rows.get("Type")).toBe("rw");
    expect(rows.get("default_pool_size")).toBe("20");
    expect(rows.get("max_client_conn")).toBe("400");
    expect(rows.get("min_pool_size")).toBe("4");
    expect(rows.get("Namespace")).toBe("ai-api-gateway");
    expect(rows.get("Cluster")).toBe("rev-proxy-pg");
    expect(rows.get("Service")).toBe("rev-proxy-pg-pooler");
    expect(rows.get("Image")).toBe("ghcr.io/cloudnative-pg/pgbouncer:1.25.1");
    expect(rows.get("Metrics URL")).toBe("http://10.42.1.222:9127");
  });

  it("renders the em-dash for every optional the DTO omits", () => {
    // `PoolerView.type`, `poolMode` and `parameters` are all optional
    // (`web/src/api/types.ts:325-340`). An omitted field renders `—`, never `0` or
    // `""`: a blank cell is indistinguishable from a zero, which is the R16.8
    // bug class in its smallest form.
    const sparse: PoolerView = { name: "p", namespace: "ns", instances: 0, readyInstances: 0 };
    const { container } = render(<PoolerConfigPanel pooler={sparse} />);
    const dts = [...container.querySelectorAll("dl.rl-grid > dt")];
    const dds = [...container.querySelectorAll("dl.rl-grid > dd")];
    expect(dts).toHaveLength(dds.length);
    const rows = dts.map((dt, i) => [dt.textContent, dds[i]!] as const);
    expect(rows).toHaveLength(10);
    for (const [label, dd] of rows) {
      // `Namespace` is the one row the DTO always has (`PoolerView.namespace` is
      // the only required string besides `name`), so a sparse pooler leaves
      // exactly one value with something to show and nine with nothing.
      if (label === "Namespace") continue;
      expect(dd.textContent, `${label} renders the em-dash`).toBe("—");
      // The em-dash cell drops the `num` class: `—` is not a number and
      // right-aligning it under a column of numbers is how a missing value
      // starts looking like a zero.
      expect(dd.getAttribute("class"), `${label} is not marked num`).toBeNull();
    }
    // The one always-present row keeps its `num` class even though a namespace is
    // not a number: `FragmentRow` (`Poolers.tsx:486`) keys the class off the
    // *value*, not off the field's type, so `num` means "there is something here"
    // and the em-dash arm above is the complete statement of the rule.
    expect(rows.find(([label]) => label === "Namespace")![1].getAttribute("class")).toBe("num");
  });
});

/* ── 5. the header (R10.21, R10.15) ────────────────────────────────────────── */

describe("PoolersPage — the header", () => {
  it("stamps the payload's own generatedAt, local-zone with UTC on hover (R10.21)", () => {
    const { container } = renderPage();
    const meta = container.querySelector(".page-meta");
    const generatedAt = FIXTURE_POOLERS.meta.generatedAt;
    expect(meta?.textContent).toContain(`Data as of ${formatTimestamp(generatedAt)}`);
    expect(meta?.getAttribute("title")).toBe(`${generatedAt} UTC`);
  });

  it("offers the five R10.15 presets and patches the URL on change", () => {
    // `PoolersParams` takes `from`/`to` (`web/src/api/client.ts:582`), so the window
    // is part of what this page asks for and R10.15's five presets are the only
    // vocabulary for stating one.
    const { onPatch } = renderPage();
    const select = screen.getByLabelText<HTMLSelectElement>("Range");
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
    expect(link).not.toBeNull();
    expect(link?.textContent).toBe(CLUSTER_ID);
  });
});

/* ── 6. the states R10.12 names, and R10.22's named case ──────────────────── */

describe("PoolersPage — R10.12's named states", () => {
  it("renders the poolers empty copy, not the fleet's", () => {
    const { container } = renderPage({ fixtureOverride: envelopeWith([]), metricsOverride: undefined });
    const panel = container.querySelector('.state-panel[data-state="empty"]');
    expect(panel).not.toBeNull();
    // The exact `POOLER_COPY.empty.title` (`web/src/components/StatePanel.tsx:885`).
    // `StatePanel`'s `copy` defaults to `FLEET_COPY`, so a page that forgets to
    // pass its own table renders the fleet's wording over an empty pooler list.
    expect(panel?.textContent).toContain("No poolers in this namespace");
    expect(panel?.textContent).not.toContain("No client addresses in this window");
    expect(container.querySelector("section[data-pooler]")).toBeNull();
  });

  it("renders the unavailable screen when no pooler has a metricsURL", () => {
    // R1.10's exporter is per-pooler and optional, so this page can say
    // `unavailable` from its own payload rather than from a prop. The check runs
    // *after* the empty check — a list with no rows has no rows to lack a URL —
    // and the two states have different copy, so the ordering is testable only
    // by giving the page a non-empty list whose rows all lack one.
    const noUrl: PoolerView = {
      name: "rev-proxy-pg-pooler",
      namespace: "ai-api-gateway",
      instances: 2,
      readyInstances: 2,
    };
    const { container } = renderPage({
      fixtureOverride: envelopeWith([noUrl]),
      metricsOverride: undefined,
    });
    const panel = container.querySelector('.state-panel[data-state="unavailable"]');
    expect(panel).not.toBeNull();
    expect(panel?.textContent).toContain("No pgbouncer metrics source");
    expect(container.querySelector("section[data-pooler]")).toBeNull();
  });

  it("renders the composed banner when the response is truncated *and* partial", () => {
    // R10.22's named case, and the one the charter records as having been missed
    // for being tested only in its easy form: a response that is *both*
    // truncated (more pages exist, R8.10) and partial (a namespace has not
    // reported). The two conditions compose into one sentence, and a fixture
    // with only one of each cannot show the composition — which is exactly why
    // the fleet suite's banner test passed while reading `meta.total` wrong.
    const { container } = renderPage({
      fixtureOverride: {
        ...FIXTURE_POOLERS,
        meta: {
          ...FIXTURE_POOLERS.meta,
          truncated: true,
          nextCursor: "eyJvZmZzZXQiOjF9",
          loading: ["ai-api-gateway"],
        },
      },
    });
    const banner = container.querySelector(".banner");
    expect(banner).not.toBeNull();
    expect(banner?.textContent).toContain("Partial results");
    // `POOLER_NOUN` is what the sentence counts. The fixture has one row, so the
    // singular arm is what renders — and a page that passed `CLUSTER_NOUN` here
    // would say "1 cluster served", which is a true sentence about the wrong
    // subject.
    expect(banner?.textContent).toContain("1 pooler served, more pages available");
    expect(banner?.textContent).not.toContain("1 cluster served");
    expect(banner?.textContent).toContain(
      "1 namespace still in the first discovery pass (ai-api-gateway)",
    );
    expect(container.querySelector("section[data-pooler]")).not.toBeNull();
  });

  it("does not read meta.truncated alone as a partial render", () => {
    // R8.10: `truncated` means there is another page — a paging affordance, not
    // a warning. Without this case, a page that banners on every truncated
    // response passes the test above.
    const { container } = renderPage({
      fixtureOverride: {
        ...FIXTURE_POOLERS,
        meta: { ...FIXTURE_POOLERS.meta, truncated: true, nextCursor: "eyJvZmZzZXQiOjF9" },
      },
    });
    expect(container.querySelector(".banner")).toBeNull();
    expect(container.querySelector("section[data-pooler]")).not.toBeNull();
  });

  it("renders the contract fixture while the first fetch is in flight", () => {
    // `props.fixtureOverride ?? data.poolers ?? FIXTURE_POOLERS`: with no
    // override and a slow client the payload on screen is the contract fixture,
    // so the page never blanks mid-fetch.
    const { container } = renderPage({
      fixtureOverride: undefined,
      metricsOverride: undefined,
      cfg: { ...CFG, delayMs: 60_000 },
    });
    expect(container.querySelector("section[data-pooler]")).not.toBeNull();
  });

  it("shows the fixture under the partial copy when the first fetch fails", async () => {
    // `derivePoolersPanelState`'s `phase === "error"` arm returns `"error"` only
    // when the payload is `null`, and the page's `?? FIXTURE_POOLERS` fallback
    // means it never is — so a failed fetch renders the fixture rows under the
    // partial copy. The banner is the assertion, not the error panel: a page
    // that replaced the table with an error screen on a failed *refresh* is the
    // R10.22 bug this covers.
    globalThis.fetch = () => Promise.reject(new Error("GET /api/v1/poolers/ai-api-gateway/rev-proxy-pg: 500"));
    try {
      const { container } = renderPage({
        fixtureOverride: undefined,
        metricsOverride: undefined,
        cfg: HTTP,
      });
      const banner = await waitFor(() => {
        const found = container.querySelector(".banner");
        expect(found).not.toBeNull();
        return found!;
      });
      expect(banner.textContent).toContain("Partial results");
      expect(container.querySelectorAll("section[data-pooler]")).toHaveLength(1);
    } finally {
      globalThis.fetch = realFetch;
    }
  });
});

/* ── 7. a URL that names no cluster ────────────────────────────────────────── */

describe("PoolersPage — a URL that names no cluster", () => {
  it("renders the no-cluster frame instead of the page", () => {
    // `web/src/routes.ts:311` is `scope: "cluster"`; the route takes a
    // namespace/cluster pair, so there is no fleet-wide form to fall back to —
    // which is what the frame's own sentence says, naming the route.
    const { container, onPatch } = renderPage({
      state: { ...DEFAULT_STATE, page: "poolers" },
      fixtureOverride: undefined,
      metricsOverride: undefined,
    });
    expect(container.querySelector('[data-page="poolers"]')).toBeNull();
    expect(screen.getByText(/This URL does not name a cluster\./)).toBeInTheDocument();
    expect(
      screen.getByText(/GET \/api\/v1\/poolers\/\{ns\}\/\{name\} takes a namespace/),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Back to Fleet" }));
    expect(onPatch).toHaveBeenCalledWith({ page: "fleet", cluster: null });
  });

  it("names a malformed cluster instead of hiding it", () => {
    const { container } = renderPage({
      state: { ...DEFAULT_STATE, page: "poolers", cluster: "rev-proxy-pg" },
      fixtureOverride: undefined,
      metricsOverride: undefined,
    });
    expect(container.querySelector('[data-page="poolers"]')).toBeNull();
    expect(screen.getByText(/“rev-proxy-pg” is not a namespace\/name pair\./)).toBeInTheDocument();
  });
});

/* ── 8. the params ─────────────────────────────────────────────────────────── */

describe("poolersParamsFrom / poolerMetricsParamsFrom", () => {
  const NOW = new Date("2026-11-23T12:00:00Z");

  it("splits the cluster pair into namespace and cluster", () => {
    const params = poolersParamsFrom({ ...DEFAULT_STATE, page: "poolers", cluster: CLUSTER_ID }, NOW);
    expect(params).not.toBeNull();
    expect(params?.namespace).toBe("ai-api-gateway");
    expect(params?.cluster).toBe("rev-proxy-pg");
  });

  it("turns each preset into the window it names", () => {
    // The five `TIME_RANGES` and the seconds each is worth, from one fixed
    // `now` — the clock is a parameter precisely so this is assertable.
    const expected: Record<TimeRange, string> = {
      "1h": "2026-11-23T11:00:00Z",
      "6h": "2026-11-23T06:00:00Z",
      "1d": "2026-11-22T12:00:00Z",
      "7d": "2026-11-16T12:00:00Z",
      "30d": "2026-10-24T12:00:00Z",
    };
    for (const range of TIME_RANGES) {
      const params = poolersParamsFrom(
        { ...DEFAULT_STATE, page: "poolers", cluster: CLUSTER_ID, range },
        NOW,
      );
      expect(params?.from).toBe(expected[range]);
      expect(params?.to).toBe("2026-11-23T12:00:00Z");
    }
  });

  it("rejects every cluster string that is not a namespace/name pair", () => {
    for (const cluster of ["noslash", "ns/", "/name", ""]) {
      expect(
        poolersParamsFrom({ ...DEFAULT_STATE, page: "poolers", cluster }, NOW),
        `"${cluster}" is not a pair`,
      ).toBeNull();
    }
    expect(
      poolersParamsFrom({ ...DEFAULT_STATE, page: "poolers", cluster: null }, NOW),
    ).toBeNull();
  });

  it("derives the metrics params from the poolers params", () => {
    // The two routes scope their subject differently: the envelope routes take
    // `namespace`/`cluster` params, `/metrics/system` takes one `parent` string
    // (`5f660ba:api/openapi.yaml:4048-4062`). A page that built the second from
    // the first by hand is where that difference gets silently flattened.
    const params = poolersParamsFrom({ ...DEFAULT_STATE, page: "poolers", cluster: CLUSTER_ID }, NOW)!;
    const metrics = poolerMetricsParamsFrom(params);
    expect(metrics?.parent).toBe("namespaces/ai-api-gateway/clusters/rev-proxy-pg");
    expect(metrics?.promqlQuery).toBe(POOLER_METRICS_QUERY);
    // The window carries over from the poolers params, whose range is
    // `DEFAULT_STATE.range` — `"1d"` (`../state/urlState.ts:94`) — so the start
    // is 24h before `now`. Asserting the carried value rather than re-deriving
    // it is the point: a metrics request that dropped `from` and asked for the
    // default window would agree with the poolers request only by accident.
    expect(metrics?.startTime).toBe("2026-11-22T12:00:00Z");
    expect(metrics?.endTime).toBe("2026-11-23T12:00:00Z");
    // `resource` is the label list the route also takes; the page wants every
    // pooler's series in one response, so it stays unset.
    expect(metrics?.resource).toBeUndefined();
  });
});

/* ── 9. usePoolersFetch — the R10.22 envelope (S96/S97) ────────────────────── */

describe("usePoolersFetch — the R10.22 envelope (S96/S97)", () => {
  const NOW = new Date("2026-11-23T12:00:00Z");
  const PARAMS_A: PoolersParams = poolersParamsFrom(URL_STATE, NOW)!;
  const PARAMS_B: PoolersParams = { namespace: "postgres-operator", cluster: "postgres-operator-pg" };

  /** A fetch that answers each route with its own fixture and counts its calls.
   *  The counter is the only instrument for S96, because the render is
   *  byte-identical at one fetch and at forty-six. */
  function countingFetch(): () => number {
    let calls = 0;
    globalThis.fetch = (input: RequestInfo | URL) => {
      calls += 1;
      const url = String(input);
      const body: unknown = url.includes("/metrics/system")
        ? FIXTURE_METRICS_SYSTEM
        : FIXTURE_POOLERS;
      const text = JSON.stringify(body);
      return Promise.resolve({
        ok: true,
        status: 200,
        statusText: "OK",
        text: async () => text,
        json: async () => JSON.parse(text) as unknown,
      } as unknown as Response);
    };
    return () => calls;
  }

  /** A fetch whose answers the test hands over by hand, so the in-flight frame
   *  between a request and its response is observable. */
  function holdFetch(): { resolve: (n: number, body: unknown, ok?: boolean, status?: number) => void } {
    const open: ((res: Response) => void)[] = [];
    globalThis.fetch = () =>
      new Promise<Response>((resolve) => {
        open.push(resolve);
      });
    return {
      resolve: (n, body, ok = true, status = 200) => {
        const text = JSON.stringify(body);
        open[n]!(
          {
            ok,
            status,
            statusText: ok ? "OK" : "Internal Server Error",
            text: async () => text,
            json: async () => JSON.parse(text) as unknown,
          } as unknown as Response,
        );
      },
    };
  }

  afterEach(() => {
    globalThis.fetch = realFetch;
  });

  it("keys on the cluster pair and nothing else", () => {
    expect(poolersKey(PARAMS_A)).toBe("ai-api-gateway/rev-proxy-pg");
    // The window is a query parameter, not the subject: changing the range
    // refetches the same cluster, and the rows belonging to that cluster are the
    // ones worth holding while the new frame is in flight.
    expect(poolersKey({ ...PARAMS_A, from: "2026-11-23T11:00:00Z" })).toBe(poolersKey(PARAMS_A));
    expect(poolersKey(PARAMS_B)).toBe("postgres-operator/postgres-operator-pg");
  });

  it("fetches once per params change, not once per render (S96)", () => {
    const calls = countingFetch();
    const { rerender } = renderHook(
      ({ cfg, params }: { cfg: ClientConfig; params: PoolersParams | null }) =>
        usePoolersFetch(cfg, params),
      { initialProps: { cfg: HTTP, params: PARAMS_A } },
    );
    // Two requests per load — the poolers list and the metrics query — and the
    // pair is what `Promise.all` guarantees. Three renders, still two requests.
    expect(calls()).toBe(2);
    rerender({ cfg: HTTP, params: PARAMS_A });
    rerender({ cfg: HTTP, params: PARAMS_A });
    expect(calls()).toBe(2);
    rerender({ cfg: HTTP, params: PARAMS_B });
    expect(calls()).toBe(4);
  });

  it("holds both payloads while a same-subject refetch is in flight (R10.22)", async () => {
    // The half of R10.22 a single-payload page can fake: this page holds *two*
    // payloads together, so a refetch that swaps in a new pooler list over the
    // old cluster's series — or vice versa — renders a pairing that never
    // existed. `Promise.all` is what makes the swap atomic, and the held pair is
    // what makes the in-flight frame non-blank.
    const hold = holdFetch();
    const { result, rerender } = renderHook(
      ({ params }: { params: PoolersParams }) => usePoolersFetch(HTTP, params),
      { initialProps: { params: PARAMS_A } },
    );
    await act(async () => {
      hold.resolve(0, FIXTURE_POOLERS);
      hold.resolve(1, FIXTURE_METRICS_SYSTEM);
    });
    expect(result.current.state.phase).toBe("ready");
    expect(result.current.state.poolers).toEqual(FIXTURE_POOLERS);
    expect(result.current.state.metrics).toEqual(FIXTURE_METRICS_SYSTEM);

    // The page memoises `params` with `useMemo(..., [state])`, so patching any
    // *other* URL param hands over a new object for the same cluster. Both
    // payloads must stay put while the new pair is in flight — one swapped and
    // one held is a chart drawn from the wrong pooler.
    rerender({ params: { ...PARAMS_A, from: "2026-11-22T12:00:00Z" } });
    expect(result.current.state.phase).toBe("ready");
    expect(result.current.state.refreshing).toBe(true);
    expect(result.current.state.poolers).toEqual(FIXTURE_POOLERS);
    expect(result.current.state.metrics).toEqual(FIXTURE_METRICS_SYSTEM);
    await act(async () => {
      hold.resolve(2, FIXTURE_POOLERS);
      hold.resolve(3, FIXTURE_METRICS_SYSTEM);
    });
    expect(result.current.state.refreshing).toBe(false);
  });

  it("drops the other cluster's payloads while the new subject is in flight (S97)", async () => {
    // The `key` half of the ref: navigating to a second cluster must blank, not
    // keep drawing the first cluster's poolers under the second cluster's title.
    const hold = holdFetch();
    const { result } = renderHook(
      ({ params }: { params: PoolersParams }) => usePoolersFetch(HTTP, params),
      { initialProps: { params: PARAMS_B } },
    );
    expect(result.current.state.phase).toBe("loading");
    expect(result.current.state.poolers).toBeNull();
    expect(result.current.state.metrics).toBeNull();
    await act(async () => {
      hold.resolve(0, FIXTURE_POOLERS);
      hold.resolve(1, FIXTURE_METRICS_SYSTEM);
    });
    expect(result.current.state.phase).toBe("ready");
  });

  it("keeps the last good payloads and reports the message when a refresh fails", async () => {
    // R10.22's rule: a failed *refresh* over a good frame is ready-with-a-banner,
    // not an error screen replacing a table that still has data in it. The
    // payload asserted is the one from the first load, and `error` is the
    // `ApiError`'s own line (`../api/client.ts:964`'s `super(message)`), which is
    // what the page renders in its banner — a hook that stringified the error
    // object would say `[object Object]` here (the R16.8 half).
    const hold = holdFetch();
    const { result } = renderHook(() => usePoolersFetch(HTTP, PARAMS_A));
    await act(async () => {
      hold.resolve(0, FIXTURE_POOLERS);
      hold.resolve(1, FIXTURE_METRICS_SYSTEM);
    });
    const good = result.current.state.poolers;

    // Both legs of the refresh fail, so `Promise.all` rejects and the pair is
    // what the catch sees; a hook that resolved per-leg would set one payload and
    // clear the other.
    act(() => result.current.refresh());
    await act(async () => {
      hold.resolve(2, {}, false, 503);
      hold.resolve(3, {}, false, 503);
    });
    expect(result.current.state.phase).toBe("ready");
    expect(result.current.state.poolers).toEqual(good);
    expect(result.current.state.metrics).toEqual(FIXTURE_METRICS_SYSTEM);
    expect(result.current.state.error).toBe("GET → 503 Internal Server Error");
    expect(result.current.state.refreshing).toBe(false);
  });

  it("aborts the in-flight request when the params change", () => {
    // A slow response for the cluster you navigated away from must not overwrite
    // the one you are on. The abort is the mechanism; the signal is the evidence.
    const signals: AbortSignal[] = [];
    globalThis.fetch = (_input: RequestInfo | URL, init?: RequestInit) => {
      const signal = init?.signal ?? undefined;
      if (signal !== undefined) signals.push(signal);
      return new Promise<Response>(() => {});
    };
    const { rerender } = renderHook(
      ({ cfg, params }: { cfg: ClientConfig; params: PoolersParams | null }) =>
        usePoolersFetch(cfg, params),
      { initialProps: { cfg: HTTP, params: PARAMS_A } },
    );
    expect(signals).toHaveLength(2);
    expect(signals[0]!.aborted).toBe(false);
    rerender({ cfg: HTTP, params: PARAMS_B });
    expect(signals[0]!.aborted).toBe(true);
    expect(signals).toHaveLength(4);
  });

  it("goes idle without fetching when there is no cluster", () => {
    const calls = countingFetch();
    const { result } = renderHook(() => usePoolersFetch(HTTP, null));
    expect(result.current.state.phase).toBe("idle");
    expect(result.current.state.poolers).toBeNull();
    expect(calls()).toBe(0);
  });
});

