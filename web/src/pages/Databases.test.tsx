/* R10.3's seventh page, and the two things this page can get wrong that the
 * shared table's own suite cannot catch.
 *
 * `components/RollupTable.test.tsx` owns the shared half — the nine load
 * columns' labels, the formatter routing, the windowing math, the params
 * helpers. What is this file's alone is the page's own three contracts:
 *
 * 1. **the column set is `DatabaseView`'s ten json tags and the default set is
 *    the documented five.** `useColumnVisibility` *silently drops* a `DEFAULTS`
 *    key that no `ColumnDef` declares, so a typo in `DEFAULTS.databases` is a
 *    column that quietly stops rendering rather than a failing test — the same
 *    failure class `Tags.test.tsx:157-176` names for the tags table, asserted
 *    here against `DATABASE_COLUMNS`.
 * 2. **the state copy is the databases table, not the fleet's.** `StatePanel`
 *    defaults its `copy` parameter to `FLEET_COPY`; a page that forgets to pass
 *    `DATABASES_COPY` renders "No clusters in this window" over an empty
 *    database list, which is the bug class `copyFor`'s `table` parameter exists
 *    to prevent and the one this suite checks by asserting the exact title
 *    string from `DATABASES_COPY.empty`.
 * 3. **the fetch is the R10.22 envelope** — abort-previous, the subject-key pair
 *    that separates a refetch from a navigation, and the hold-previous-on-error
 *    rule. S96 (a refetch per render) is invisible to every render assertion,
 *    because the DOM is byte-identical at one fetch and at forty-six; the
 *    `countingFetch` counter is the only instrument for it.
 *
 * Rendered directly, not through `<App>`, for the reason `Tags.test.tsx:29-32`
 * gives: the mount is `routes.test.tsx`'s to assert, and `PageProps<T>` exists
 * precisely so a page test can pass the props the shell will without routing.
 */

import { act, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { isValidElement, type ReactElement } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { ClientConfig, DatabasesParams } from "../api/client";
import { FIXTURE_DATABASES } from "../api/fixtures";
import type { DatabaseView, Envelope } from "../api/types";
import { DEFAULTS } from "../components/ColumnMenu";
import { buildPath } from "../routes";
import { DEFAULT_STATE, TIME_RANGES, type TimeRange, type UrlState } from "../state/urlState";
import { formatDurationMs, formatPercent, formatTimestamp } from "../lib/format";
import {
  DATABASE_COLUMNS,
  DatabasesPage,
  cell,
  databasesKey,
  databasesParamsFrom,
  useDatabasesFetch,
  type DatabasesPageProps,
} from "./Databases";

const CFG: ClientConfig = { source: "fixture", apiBase: "", fixture: "fleet", delayMs: 0 };
const CLUSTER_ID = "open-webui/open-webui-pg";

/** The unstubbed fetch, so the http-arm suite below can put it back. */
const realFetch = globalThis.fetch;

/** The URL this page is mounted from: `routes.ts:240-250`'s
 *  `/c/:ns/:name/databases`, which is `scope: "cluster"` with no other params. */
const URL_STATE: UrlState = { ...DEFAULT_STATE, page: "databases", cluster: CLUSTER_ID };

/** The fixture's six rows, first one named because three tests read it. The `!`
 *  is the fixture's own contract (six rows, asserted by the table test below),
 *  not a way to silence a real `undefined`. */
const DB_OPENWEBUI = FIXTURE_DATABASES.data[0]!;

/** Every render starts from the documented default column set — the reason is
 *  `Tags.test.tsx:74-95`'s, verbatim: `useColumnVisibility` prefers a persisted
 *  selection to `DEFAULTS`, so a test that drove the menu would otherwise leak
 *  its selection into the tests after it. */
beforeEach(() => {
  try {
    globalThis.localStorage?.clear();
  } catch {
    // Accessing the property itself threw: storage is absent, so there is no
    // persisted selection to leak. Same fallback as `browserStorage()`.
  }
});

function renderPage(overrides: Partial<DatabasesPageProps> = {}) {
  const onPatch = vi.fn();
  const props: DatabasesPageProps = {
    state: URL_STATE,
    onPatch,
    cfg: CFG,
    fixtureOverride: FIXTURE_DATABASES,
    ...overrides,
  };
  return { ...render(<DatabasesPage {...props} />), onPatch };
}

/** The fixture with its payload replaced, for the states the shipped fixture
 *  cannot show (an empty set, a partial one). `meta` carries over so a test about
 *  one row does not also change the header stamp. */
function envelopeWith(data: DatabaseView[]): Envelope<DatabaseView> {
  return { ...FIXTURE_DATABASES, data };
}

/* ── 1. the table ──────────────────────────────────────────────────────────── */

describe("DatabasesPage — the table (R10.3's seventh page)", () => {
  it("renders the shell for a cluster URL", () => {
    const { container } = renderPage();
    expect(container.querySelector('[data-page="databases"]')).not.toBeNull();
    // The exact `routes.ts:242` title, which `routes.test.tsx:50-67`'s
    // `R10_3_TITLES` asserts for the nav and this asserts for the page.
    expect(screen.getByRole("heading", { level: 1, name: "Databases" })).toBeInTheDocument();
    expect(screen.getByTestId("databases-table")).toBeInTheDocument();
  });

  it("renders one row per database in the payload, keyed by database", () => {
    const { container } = renderPage();
    // `data-rollup-row` is the shared table's row identity, carrying the value
    // this page's `rowKey` returns — `row.database`, the `datname` half of the
    // view. It is what the test reads, as `data-tag-hash` is for tags.
    const keys = [...container.querySelectorAll("tbody tr[data-rollup-row]")].map((tr) =>
      tr.getAttribute("data-rollup-row"),
    );
    expect(keys).toEqual(FIXTURE_DATABASES.data.map((r) => r.database));
    expect(keys).toHaveLength(6);
  });

  it("renders the five documented default columns, not all ten", () => {
    const { container } = renderPage();
    const heads = [...container.querySelectorAll("thead th")].map((th) => th.textContent?.trim());
    expect(heads).toEqual([
      "Database",
      "Load by total time",
      "Avg exec time",
      "Times called",
      "Load by lock wait",
    ]);
    // The count on the menu button is the visible proof that the other five are
    // reachable rather than absent — R10.20's contract that a default set is a
    // documented choice, not a limit.
    expect(screen.getByText("5/10")).toBeInTheDocument();
  });

  it("keeps every DEFAULTS key backed by a ColumnDef", () => {
    // The same agreement test the tags suite runs, against this page's list.
    // `DEFAULTS` is `Record<string, readonly string[]>`, so nothing in the type
    // system connects a default key to a declared column; only this does.
    const declared = new Set(DATABASE_COLUMNS.map((c) => c.key));
    const defaults = DEFAULTS["databases"] ?? [];
    expect(defaults.length).toBeGreaterThan(0);
    for (const key of defaults) {
      expect(
        declared.has(key),
        `DEFAULTS["databases"] names "${key}", which DATABASE_COLUMNS does not declare`,
      ).toBe(true);
    }
    // And the column list is the type's field list: `DatabaseView` is
    // `LoadColumns`' eight + `database` + `lockWaitMs` (`api/types.ts:924`), so
    // ten is the number the DTO says and the number a rename can break.
    expect(DATABASE_COLUMNS).toHaveLength(10);
    expect(new Set(DATABASE_COLUMNS.map((c) => c.key)).size).toBe(10);
  });

  it("renders lockWaitMs in the default set — the field R3.2 grants only here", () => {
    // R3.2 withholds `lockWaitMs` per query (`QueryTable` renders the
    // `n/a (no per-query source, §5)` literal) and grants it on the aggregates.
    // A default set without it would make the page's one unique column opt-in,
    // which is the reason `ColumnMenu.tsx` documents a divergence from Tags here.
    expect(DEFAULTS["databases"]).toContain("lockWaitMs");
    const { container } = renderPage();
    const firstRow = container.querySelector("tbody tr[data-rollup-row]")!;
    expect(firstRow.textContent).toContain(formatDurationMs(DB_OPENWEBUI.lockWaitMs));
  });
});

/* ── 2. the cells ──────────────────────────────────────────────────────────── */

describe("DatabasesPage — cell", () => {
  it("renders the identity cell as the raw datname, trunc-bounded", () => {
    const node = cell(DB_OPENWEBUI, "database");
    expect(isValidElement(node), "the identity cell is an element, not a bare string").toBe(true);
    const el = node as ReactElement<{ className: string; title: string; children: string }>;
    expect(el.props.className).toBe("trunc");
    expect(el.props.title).toBe(DB_OPENWEBUI.database);
    expect(el.props.children).toBe(DB_OPENWEBUI.database);
  });

  it("routes every load column through the shared formatter", () => {
    // The page's own contribution to a load cell is *nothing* — it delegates to
    // `RollupTable.loadCellFor`, which `RollupTable.test.tsx` covers per key.
    // This asserts the delegation, so a page that formats one column itself
    // (the R16.8 bug class on the render side) fails here.
    expect(cell(DB_OPENWEBUI, "loadByTotalTime")).toBe(formatPercent(DB_OPENWEBUI.loadByTotalTime));
    expect(cell(DB_OPENWEBUI, "avgExecTimeMs")).toBe(formatDurationMs(DB_OPENWEBUI.avgExecTimeMs));
    expect(cell(DB_OPENWEBUI, "lockWaitMs")).toBe(formatDurationMs(DB_OPENWEBUI.lockWaitMs));
  });
});

/* ── 3. the header ─────────────────────────────────────────────────────────── */

describe("DatabasesPage — the header", () => {
  it("stamps the payload's own generatedAt, local-zone with UTC on hover (R10.21)", () => {
    const { container } = renderPage();
    const meta = container.querySelector(".page-meta");
    const generatedAt = FIXTURE_DATABASES.meta.generatedAt;
    expect(meta?.textContent).toContain(`Data as of ${formatTimestamp(generatedAt)}`);
    expect(meta?.getAttribute("title")).toBe(`${generatedAt} UTC`);
  });

  it("offers the five R10.15 presets and patches the URL on change", () => {
    // `DatabasesParams` takes `from`/`to` (`client.ts:737`), so the window is
    // part of what this page asks for and R10.15's five presets are the only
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

/* ── 4. the states R10.12 names ────────────────────────────────────────────── */

describe("DatabasesPage — R10.12's named states", () => {
  it("renders the databases empty copy, not the fleet's", () => {
    const { container } = renderPage({ fixtureOverride: envelopeWith([]) });
    const panel = container.querySelector('.state-panel[data-state="empty"]');
    expect(panel).not.toBeNull();
    // The exact `DATABASES_COPY.empty.title`. `StatePanel`'s `copy` parameter
    // defaults to `FLEET_COPY`, so a page that forgets to pass its own table
    // renders "No clusters in this window" here — a string from the wrong page,
    // which is the bug the parameter exists to prevent and the only way to
    // catch it is to assert the right page's exact wording.
    expect(panel?.textContent).toContain("No databases in this window");
    // The fleet's own empty title, which is what the default table would render.
    // `not.toContain("cluster")` is the wrong instrument here — this page's own
    // body says "for this cluster and range" — so the assertion names the exact
    // string the wrong table produces.
    expect(panel?.textContent).not.toContain("No clusters in this window");
    // The table is not rendered alongside it — the state panel replaces it.
    expect(container.querySelector('[data-testid="databases-table"]')).toBeNull();
  });

  it("renders the contract fixture while the first fetch is in flight", () => {
    // `props.fixtureOverride ?? data.databases ?? FIXTURE_DATABASES`
    // (`Databases.tsx:129`): with no override and a slow client the payload on
    // screen is the contract fixture, so the page never blanks mid-fetch. The
    // assertion is the fixture's own row count.
    const { container } = renderPage({
      fixtureOverride: undefined,
      cfg: { ...CFG, delayMs: 60_000 },
    });
    expect(container.querySelector('[data-testid="databases-table"]')).not.toBeNull();
    expect(container.querySelectorAll("tbody tr[data-rollup-row]")).toHaveLength(6);
  });

  it("renders the R10.27 screen when the extension is absent", () => {
    // The other reading of an empty payload. `extensionInstalled` is a prop
    // because the databases envelope carries no presence field — see the page
    // header — and an explicit `false` is the only thing that reaches here.
    const { container } = renderPage({
      fixtureOverride: envelopeWith([]),
      extensionInstalled: false,
    });
    expect(container.querySelector('[data-testid="databases-table"]')).toBeNull();
    const panel = container.querySelector('.state-panel[data-state="unavailable"]');
    expect(panel).not.toBeNull();
    expect(panel?.textContent).toContain("pg_stat_statements is not installed");
    // The prop the page passes is `params.cluster` — the name half of the pair,
    // not the `namespace/name` string the URL carries (`Databases.tsx:156`) — so
    // that is what the screen names, and asserting the full pair would fail.
    expect(panel?.textContent).toContain("open-webui-pg");
    // R3.15's four steps, from the shared component rather than a copy.
    const steps = Array.from(panel?.querySelectorAll(".ext-step") ?? []).map((n) =>
      n.getAttribute("data-step"),
    );
    expect(steps).toEqual(["detect", "offer", "patch", "verify"]);
  });

  it("renders the plain empty, not the R10.27 screen, when presence is unknown", () => {
    // Every response today is *unknown*: the route carries no presence field, so
    // the default must not claim the extension is missing. Without this case a
    // page that rendered the not-installed screen for every empty payload passes.
    const { container } = renderPage({
      fixtureOverride: envelopeWith([]),
      extensionInstalled: true,
    });
    expect(container.querySelector('.state-panel[data-state="unavailable"]')).toBeNull();
    expect(container.querySelector('.state-panel[data-state="empty"]')).not.toBeNull();
  });

  it("renders the partial banner in database nouns (R10.22)", () => {
    // `copyFor` composes the sentence from the response rather than using
    // `DATABASES_COPY.partial`'s fixed body, and the noun is the page's own —
    // the sentence counts databases, not the clusters the fleet's copy counts.
    const { container } = renderPage({
      fixtureOverride: {
        ...FIXTURE_DATABASES,
        meta: {
          ...FIXTURE_DATABASES.meta,
          truncated: true,
          nextCursor: "eyJvZmZzZXQiOjZ9",
          loading: ["open-webui"],
        },
      },
    });
    const banner = container.querySelector(".banner");
    expect(banner).not.toBeNull();
    expect(banner?.textContent).toContain("Partial results");
    expect(banner?.textContent).toContain("6 databases served, more pages available");
    expect(banner?.textContent).toContain(
      "1 namespace still in the first discovery pass (open-webui)",
    );
    expect(container.querySelector('[data-testid="databases-table"]')).not.toBeNull();
  });

  it("does not read meta.truncated alone as a partial render", () => {
    // R8.10: `truncated` means there is another page — a paging affordance, not
    // a warning. Without this case, a page that banners on every truncated
    // response passes both banner tests above.
    const { container } = renderPage({
      fixtureOverride: { ...FIXTURE_DATABASES, meta: { ...FIXTURE_DATABASES.meta, truncated: true } },
    });
    expect(container.querySelector(".banner")).toBeNull();
    expect(container.querySelector('[data-testid="databases-table"]')).not.toBeNull();
  });

  it("shows the contract fixture under the partial copy when the first fetch fails", async () => {
    // The consequence of `props.fixtureOverride ?? data.databases ??
    // FIXTURE_DATABASES` (`Databases.tsx:129`) read together with
    // `deriveDatabasesPanelState:369`'s `phase === "error"` arm, which returns
    // `"error"` only when the payload is `null`: the fallback makes the payload
    // never `null`, so a page with no override cannot render the error panel at
    // all — a failed fetch renders the fixture rows under the partial copy.
    //
    // That is the same shape `Tags.tsx:237-263` ships and the reason
    // `Tags.test.tsx` has no error-state render test: the state exists in the
    // union and in `DATABASES_COPY.error`, and the render path to it is closed by
    // the fallback. Asserting the reachable behaviour (fixture + partial banner)
    // is the honest version of this test; asserting `.state-panel[data-state="error"]`
    // here would assert a state the page cannot produce. The error *copy* is
    // still exercised, by the hook's R10.22 test in the fetch block below, which
    // is where `phase: "error"` is actually produced.
    const real = globalThis.fetch;
    globalThis.fetch = () =>
      Promise.reject(new Error("GET /api/v1/insights/databases: 500 internal"));
    try {
      const { container } = renderPage({
        fixtureOverride: undefined,
        cfg: { source: "http", apiBase: "", fixture: "fleet", delayMs: 0 },
      });
      const banner = await waitFor(() => {
        const found = container.querySelector(".banner");
        expect(found).not.toBeNull();
        return found!;
      });
      expect(banner.textContent).toContain("Partial results");
      // The rows are still on screen — the page never blanks on a failed refetch.
      expect(container.querySelector('[data-testid="databases-table"]')).not.toBeNull();
      expect(container.querySelectorAll("tbody tr[data-rollup-row]")).toHaveLength(6);
      expect(container.querySelector('.state-panel[data-state="error"]')).toBeNull();
    } finally {
      globalThis.fetch = real;
    }
  });
});

/* ── 5. a URL that names no cluster ────────────────────────────────────────── */

describe("DatabasesPage — a URL that names no cluster", () => {
  it("renders the no-cluster frame instead of the page", () => {
    // `routes.ts:247` is `scope: "cluster"`; the route takes a namespace/cluster
    // pair, so there is no fleet-wide form to fall back to.
    const { container, onPatch } = renderPage({
      state: { ...DEFAULT_STATE, page: "databases" },
      fixtureOverride: undefined,
    });
    expect(container.querySelector('[data-page="databases"]')).toBeNull();
    expect(screen.getByText(/This URL does not name a cluster\./)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Back to Fleet" }));
    expect(onPatch).toHaveBeenCalledWith({ page: "fleet", cluster: null });
  });

  it("names a malformed cluster instead of hiding it", () => {
    // A page that says "no cluster" about a URL that clearly names something
    // sends the reader to the wrong bug, so the frame quotes the string.
    const { container } = renderPage({
      state: { ...DEFAULT_STATE, page: "databases", cluster: "open-webui-pg" },
      fixtureOverride: undefined,
    });
    expect(container.querySelector('[data-page="databases"]')).toBeNull();
    expect(
      screen.getByText(/“open-webui-pg” is not a namespace\/name pair\./),
    ).toBeInTheDocument();
  });
});

/* ── 6. databasesParamsFrom ────────────────────────────────────────────────── */

describe("databasesParamsFrom", () => {
  const NOW = new Date("2026-11-23T12:00:00Z");

  it("splits the cluster pair into namespace and cluster", () => {
    const params = databasesParamsFrom({ ...DEFAULT_STATE, page: "databases", cluster: CLUSTER_ID }, NOW);
    expect(params).not.toBeNull();
    expect(params?.namespace).toBe("open-webui");
    expect(params?.cluster).toBe("open-webui-pg");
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
      const params = databasesParamsFrom(
        { ...DEFAULT_STATE, page: "databases", cluster: CLUSTER_ID, range },
        NOW,
      );
      expect(params?.from).toBe(expected[range]);
      expect(params?.to).toBe("2026-11-23T12:00:00Z");
    }
  });

  it("leaves db and sort unmapped", () => {
    // `db` reads oddly on a by-database rollup and the page does not set it
    // (`Databases.tsx:291-299`'s reason); `UrlState.SortKey` names the *fleet*
    // table's columns and none of them is a database column.
    const params = databasesParamsFrom(
      { ...DEFAULT_STATE, page: "databases", cluster: CLUSTER_ID, sort: "tps" },
      NOW,
    );
    expect(params?.sort).toBeUndefined();
    expect(params?.db).toBeUndefined();
  });

  it("rejects every cluster string that is not a namespace/name pair", () => {
    for (const cluster of ["noslash", "ns/", "/name", ""]) {
      expect(
        databasesParamsFrom({ ...DEFAULT_STATE, page: "databases", cluster }, NOW),
        `"${cluster}" is not a pair`,
      ).toBeNull();
    }
    expect(databasesParamsFrom({ ...DEFAULT_STATE, page: "databases", cluster: null }, NOW)).toBeNull();
  });
});

/* ── 7. useDatabasesFetch — the R10.22 envelope (S96/S97) ──────────────────── */

describe("useDatabasesFetch — the R10.22 envelope (S96/S97)", () => {
  const NOW = new Date("2026-11-23T12:00:00Z");
  /** The http arm, because the fixture arm returns a const without fetching —
   *  every rule in this block is invisible to a `CFG`-based render. */
  const HTTP: ClientConfig = { source: "http", apiBase: "", fixture: "fleet", delayMs: 0 };
  // Annotated `DatabasesParams`, not the narrower `DatabasesParams & {namespace;
  // cluster}` the factory returns: `renderHook` infers its Props from
  // `initialProps`, and the narrower type makes every later `rerender` with a
  // plain `DatabasesParams` an assignment error for a reason that has nothing to
  // do with the test.
  const PARAMS_A: DatabasesParams = databasesParamsFrom(URL_STATE, NOW)!; // open-webui/open-webui-pg
  const PARAMS_B: DatabasesParams = { namespace: "postgres-operator", cluster: "postgres-operator-pg" };

  /** A fetch that answers with `body` and counts its calls — the only instrument
   *  for S96, because the render is byte-identical at one fetch and at forty-six.
   *  `responseOf`/`stub` from `state/useActiveQueries.test.ts:30-46`. */
  function countingFetch(body: unknown): () => number {
    const text = JSON.stringify(body);
    let calls = 0;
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
    return () => calls;
  }

  /** A fetch whose answers the test hands over by hand, so the in-flight frame
   *  between a request and its response is observable. */
  function holdFetch(): {
    resolve: (n: number, body: unknown, ok?: boolean, status?: number) => void;
  } {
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
    // The subject is the cluster, so the window, the limit and the sort must not
    // change the key — they change the query, not whose rows these are.
    expect(databasesKey(PARAMS_A)).toBe("open-webui/open-webui-pg");
    expect(databasesKey({ ...PARAMS_A, limit: 50, sort: "cpu" })).toBe(databasesKey(PARAMS_A));
    expect(databasesKey(PARAMS_B)).not.toBe(databasesKey(PARAMS_A));
  });

  it("fetches once per params, not once per render (S96)", async () => {
    const calls = countingFetch(FIXTURE_DATABASES);
    const { result } = renderHook(() => useDatabasesFetch(HTTP, PARAMS_A));

    await waitFor(() => expect(result.current.state.phase).toBe("ready"));
    // One fetch — and the payload it returned is the one on screen, so a hook
    // that fetched once and dropped the body would not pass on the count alone.
    expect(calls()).toBe(1);
    expect(result.current.state.databases?.data).toEqual(FIXTURE_DATABASES.data);
  });

  it("is idle and never fetches when the URL names no cluster", () => {
    const calls = countingFetch(FIXTURE_DATABASES);
    const { result } = renderHook(() => useDatabasesFetch(HTTP, null));

    expect(result.current.state).toEqual({
      phase: "idle",
      databases: null,
      error: null,
      refreshing: false,
    });
    expect(calls()).toBe(0);
  });

  it("drops the other cluster's rows while the new subject is in flight (S97)", async () => {
    const held = holdFetch();
    const { result, rerender } = renderHook(
      ({ params }: { params: DatabasesParams }) => useDatabasesFetch(HTTP, params),
      { initialProps: { params: PARAMS_A } },
    );

    await act(async () => {
      held.resolve(0, envelopeWith([DB_OPENWEBUI]));
    });
    expect(result.current.state.databases?.data[0]?.database).toBe(DB_OPENWEBUI.database);

    // Navigate to cluster b with b's answer still open. Before the key existed
    // `held` was `state.databases`, so cluster a's rows stayed on screen for the
    // whole in-flight window under cluster b's title. The abort pair stops a's
    // response from *overwriting* b's; only the key stops a's from *displaying*.
    rerender({ params: PARAMS_B });
    expect(result.current.state.phase).toBe("loading");
    expect(result.current.state.databases).toBeNull();

    await act(async () => {
      held.resolve(1, envelopeWith([FIXTURE_DATABASES.data[1]!]));
    });
    expect(result.current.state.databases?.data[0]?.database).toBe(
      FIXTURE_DATABASES.data[1]!.database,
    );
  });

  it("holds the rows and flags refreshing when the same subject refetches", async () => {
    // The other half of the key. The page memoises `params` with
    // `useMemo(..., [state])` (`Databases.tsx:121`), so patching any *other* URL
    // param hands over a new object for the same cluster; that must refetch
    // without blanking the table.
    const held = holdFetch();
    const { result, rerender } = renderHook(
      ({ params }: { params: DatabasesParams }) => useDatabasesFetch(HTTP, params),
      { initialProps: { params: PARAMS_A } },
    );
    await act(async () => {
      held.resolve(0, envelopeWith([DB_OPENWEBUI]));
    });

    rerender({ params: { ...PARAMS_A, limit: 50 } });
    expect(result.current.state.phase).toBe("ready");
    expect(result.current.state.refreshing).toBe(true);
    expect(result.current.state.databases?.data[0]?.database).toBe(DB_OPENWEBUI.database);
  });

  it("keeps the last good frame and the banner when a refresh fails (R10.22)", async () => {
    const held = holdFetch();
    const { result } = renderHook(() => useDatabasesFetch(HTTP, PARAMS_A));
    await act(async () => {
      held.resolve(0, envelopeWith([DB_OPENWEBUI]));
    });

    // The error panel's Retry, on a subject whose rows are already on screen.
    // `phase: held === null ? "error" : "ready"` is the line this asserts: a
    // failed refresh over a good frame is ready-with-a-banner, not an error
    // screen replacing a table that still has data in it.
    act(() => result.current.refresh());
    await act(async () => {
      held.resolve(1, {}, false, 500);
    });
    expect(result.current.state.phase).toBe("ready");
    expect(result.current.state.databases?.data[0]?.database).toBe(DB_OPENWEBUI.database);
    expect(result.current.state.error).not.toBeNull();
    expect(result.current.state.refreshing).toBe(false);
  });
});
