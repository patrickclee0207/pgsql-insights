/* R10.3's tenth page — and the one page in the R3.7 family whose requirement
 * says *don't* format anything.
 *
 * `components/RollupTable.test.tsx` owns the shared nine columns, the formatter
 * routing and the windowing math; `Databases.test.tsx` is the fullest of the
 * three page suites and states the general contract. What is this file's alone
 * comes from the route's third requirement id: `routes.ts:276`'s entry reads
 * `requirement: "R10.3 · R3.7 · R6.4"`, and R6.4 — pooler attribution — is a
 * rule about what the *page must not do*.
 *
 * R6.4's problem: on a cluster behind a pooler, the `client_addr` Postgres
 * reports is the pooler's address, not the client's, so a naive rollup collapses
 * every connection into two or three rows and the page is wrong in a way that
 * looks like a short payload rather than a wrong one. The spec resolves it on
 * the *server*, and `client.ts:833`'s docblock states the fetcher's half as
 * "the envelope and nothing else: no address parsing, no CIDR grouping, no
 * `local` special case." The page inherits that wording rule, and it is the one
 * thing here a page can violate silently — a `cell` that renders
 * `::ffff:10.44.1.19` as `10.44.1.19`, or labels the literal `local` as
 * "Unix socket", renders a *plausible* table and disagrees with the server's
 * attribution model. So the cell suite pins the string through byte-for-byte for
 * the three shapes the field takes in practice: an IPv4 from the fixture, the
 * IPv4-mapped IPv6 form, and the literal `local`.
 *
 * Rendered directly, not through `<App>`, for the reason `Tags.test.tsx:29-32`
 * gives: the mount is `routes.test.tsx`'s to assert, and `PageProps<T>` exists
 * so a page test can pass the props the shell will without routing.
 */

import { act, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { isValidElement, type ReactElement } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { ClientAddressesParams, ClientConfig } from "../api/client";
import { FIXTURE_CLIENT_ADDRESSES } from "../api/fixtures";
import type { Envelope, ClientAddressView } from "../api/types";
import { DEFAULTS } from "../components/ColumnMenu";
import { buildPath } from "../routes";
import { DEFAULT_STATE, TIME_RANGES, type TimeRange, type UrlState } from "../state/urlState";
import { formatDurationMs, formatPercent, formatTimestamp } from "../lib/format";
import {
  CLIENT_ADDRESS_COLUMNS,
  ClientAddressesPage,
  cell,
  clientAddressesKey,
  clientAddressesParamsFrom,
  useClientAddressesFetch,
  type ClientAddressesPageProps,
} from "./ClientAddresses";

const CFG: ClientConfig = { source: "fixture", apiBase: "", fixture: "fleet", delayMs: 0 };
const CLUSTER_ID = "open-webui/open-webui-pg";

/** The unstubbed fetch, so the http-arm suite below can put it back. */
const realFetch = globalThis.fetch;

/** The URL this page is mounted from: `routes.ts:279`'s
 *  `/c/:ns/:name/client-addresses`. The hyphenated page id is the one
 *  `routes.ts` uses and `ColumnMenu.DEFAULTS` keys on. */
const URL_STATE: UrlState = { ...DEFAULT_STATE, page: "client-addresses", cluster: CLUSTER_ID };

/** The fixture's three rows, first one named because four tests read it. */
const ADDR_19 = FIXTURE_CLIENT_ADDRESSES.data[0]!;

/** Every render starts from the documented default column set — the reason is
 *  `Tags.test.tsx:74-95`'s: `useColumnVisibility` prefers a persisted selection
 *  to `DEFAULTS`, so a test that drove the menu would leak it into later tests. */
beforeEach(() => {
  try {
    globalThis.localStorage?.clear();
  } catch {
    // Accessing the property itself threw: storage is absent. `ThemeToggle.tsx:61`'s
    // own fallback.
  }
});

function renderPage(overrides: Partial<ClientAddressesPageProps> = {}) {
  const onPatch = vi.fn();
  const props: ClientAddressesPageProps = {
    state: URL_STATE,
    onPatch,
    cfg: CFG,
    fixtureOverride: FIXTURE_CLIENT_ADDRESSES,
    ...overrides,
  };
  return { ...render(<ClientAddressesPage {...props} />), onPatch };
}

/** The fixture with its payload replaced, for the states the shipped fixture
 *  cannot show. `meta` carries over so a test about one row does not also change
 *  the header stamp. */
function envelopeWith(data: ClientAddressView[]): Envelope<ClientAddressView> {
  return { ...FIXTURE_CLIENT_ADDRESSES, data };
}

/** The same fixture row wearing a different address — how the cell suite tests
 *  the other shapes `client_addr` takes without inventing a whole row. */
function addressRow(clientAddress: string): ClientAddressView {
  return { ...ADDR_19, clientAddress };
}

/* ── 1. the table ──────────────────────────────────────────────────────────── */

describe("ClientAddressesPage — the table (R10.3's tenth page)", () => {
  it("renders the shell for a cluster URL", () => {
    const { container } = renderPage();
    expect(container.querySelector('[data-page="client-addresses"]')).not.toBeNull();
    // The exact `routes.ts:275` title — two words, capital A — which
    // `routes.test.tsx:50-67`'s `R10_3_TITLES` asserts for the nav and this
    // asserts for the page.
    expect(
      screen.getByRole("heading", { level: 1, name: "Client Addresses" }),
    ).toBeInTheDocument();
    expect(container.querySelector('[data-testid="client-addresses-table"]')).not.toBeNull();
  });

  it("renders one row per address, keyed by clientAddress", () => {
    const { container } = renderPage();
    // `data-rollup-row` carries what `ClientAddresses.tsx`'s `rowKey` returns —
    // `row.clientAddress`, the whole identity of a row on this page.
    const keys = [...container.querySelectorAll("tbody tr[data-rollup-row]")].map((tr) =>
      tr.getAttribute("data-rollup-row"),
    );
    expect(keys).toEqual(FIXTURE_CLIENT_ADDRESSES.data.map((r) => r.clientAddress));
    expect(keys).toEqual(["10.44.1.19", "10.44.2.7", "10.44.0.51"]);
    expect(keys).toHaveLength(3);
  });

  it("renders the five documented default columns, not all ten", () => {
    const { container } = renderPage();
    const heads = [...container.querySelectorAll("thead th")].map((th) => th.textContent?.trim());
    expect(heads).toEqual([
      "Client address",
      "Load by total time",
      "Avg exec time",
      "Times called",
      "Load by lock wait",
    ]);
    // The count on the menu button is the visible proof the other five are
    // reachable rather than absent (R10.20: a default set is a documented
    // choice, not a limit).
    expect(screen.getByText("5/10")).toBeInTheDocument();
  });

  it("keeps every DEFAULTS key backed by a ColumnDef", () => {
    // `normalizeSelection` (`ColumnMenu.tsx:216`) drops unknown keys silently,
    // so a typo in `DEFAULTS["client-addresses"]` is a column that quietly stops
    // rendering. The key is hyphenated here and the view field is camelCase —
    // two spellings of the same page id, which is exactly the pair a typo lives in.
    const declared = new Set(CLIENT_ADDRESS_COLUMNS.map((c) => c.key));
    const defaults = DEFAULTS["client-addresses"] ?? [];
    expect(defaults.length).toBeGreaterThan(0);
    for (const key of defaults) {
      expect(
        declared.has(key),
        `DEFAULTS["client-addresses"] names "${key}", which CLIENT_ADDRESS_COLUMNS does not declare`,
      ).toBe(true);
    }
    // `ClientAddressView` is `LoadColumns`' eight + `clientAddress` +
    // `lockWaitMs` (`api/types.ts`), so ten is the number the DTO says and the
    // number a rename or a new field turns into a failing assertion here.
    expect(CLIENT_ADDRESS_COLUMNS).toHaveLength(10);
    expect(new Set(CLIENT_ADDRESS_COLUMNS.map((c) => c.key)).size).toBe(10);
  });
});

/* ── 2. the cells, and R6.4's don't-touch-it rule ──────────────────────────── */

describe("ClientAddressesPage — cell", () => {
  it("renders the address byte-for-byte for every shape the field takes", () => {
    // R6.4's rule, and the only test in this file that can fail in a way that
    // still looks like a correct table. `cell`'s identity branch is a plain
    // `{row.clientAddress}` with no formatter, and it must stay that way:
    //
    //  - an IPv4 from the fixture — the common case;
    //  - the IPv4-mapped IPv6 form Postgres emits for a v4 connection on a
    //    v6-enabled socket. Normalising it to `10.44.1.19` would merge two rows
    //    the server kept apart, which is a second attribution model in the
    //    client and exactly what R6.4 forbids;
    //  - the literal `local`, what a Unix-socket connection yields. Labelling it
    //    "Unix socket" is the `local` special case `client.ts:833` names.
    //
    // All three go through the same assertion so a future `formatAddress()`
    // cannot satisfy the test by handling one of them.
    const shapes = [
      ADDR_19.clientAddress,
      "::ffff:10.44.1.19",
      "local",
      "::1",
      "10.44.0.51",
    ];
    for (const address of shapes) {
      const node = cell(addressRow(address), "clientAddress");
      expect(isValidElement(node), `"${address}" renders as an element`).toBe(true);
      const el = node as ReactElement<{ className: string; title: string; children: string }>;
      expect(el.props.className, `"${address}" keeps the trunc bound`).toBe("trunc");
      expect(el.props.title, `"${address}" keeps the full string in the tooltip`).toBe(address);
      expect(el.props.children, `"${address}" rendered unchanged`).toBe(address);
    }
  });

  it("renders the fixture's three addresses in the table exactly as the API sent them", () => {
    // The same rule checked through the render path rather than the helper, so a
    // page that special-cased an address in `cell` but not in the table (or the
    // reverse) cannot pass both suites.
    const { container } = renderPage();
    const cells = [...container.querySelectorAll("tbody tr[data-rollup-row] td")]
      .filter((td) => td.getAttribute("class") !== "num")
      .map((td) => td.textContent);
    expect(cells).toEqual(FIXTURE_CLIENT_ADDRESSES.data.map((r) => r.clientAddress));
  });

  it("routes every load column through the shared formatter", () => {
    // The page's own contribution to a load cell is *nothing* — it delegates to
    // `RollupTable.loadCellFor`, which `RollupTable.test.tsx` covers per key.
    // This asserts the delegation, so a page that formats one column itself
    // (the R16.8 bug class on the render side) fails here.
    expect(cell(ADDR_19, "loadByTotalTime")).toBe(formatPercent(ADDR_19.loadByTotalTime));
    expect(cell(ADDR_19, "avgExecTimeMs")).toBe(formatDurationMs(ADDR_19.avgExecTimeMs));
    expect(cell(ADDR_19, "lockWaitMs")).toBe(formatDurationMs(ADDR_19.lockWaitMs));
  });
});

/* ── 3. the header ─────────────────────────────────────────────────────────── */

describe("ClientAddressesPage — the header", () => {
  it("stamps the payload's own generatedAt, local-zone with UTC on hover (R10.21)", () => {
    const { container } = renderPage();
    const meta = container.querySelector(".page-meta");
    const generatedAt = FIXTURE_CLIENT_ADDRESSES.meta.generatedAt;
    expect(meta?.textContent).toContain(`Data as of ${formatTimestamp(generatedAt)}`);
    expect(meta?.getAttribute("title")).toBe(`${generatedAt} UTC`);
  });

  it("offers the five R10.15 presets and patches the URL on change", () => {
    // `ClientAddressesParams` takes `from`/`to` (`client.ts:822`), so the window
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

/* ── 4. the states R10.12 names ────────────────────────────────────────────── */

describe("ClientAddressesPage — R10.12's named states", () => {
  it("renders the client-addresses empty copy, not the fleet's", () => {
    const { container } = renderPage({ fixtureOverride: envelopeWith([]) });
    const panel = container.querySelector('.state-panel[data-state="empty"]');
    expect(panel).not.toBeNull();
    // The exact `CLIENT_ADDRESSES_COPY.empty.title`. `StatePanel`'s `copy`
    // parameter defaults to `FLEET_COPY`, so a page that forgets to pass its own
    // table renders the fleet's wording over an empty address list — the bug the
    // parameter exists to prevent, catchable only by asserting this page's string.
    expect(panel?.textContent).toContain("No client addresses in this window");
    expect(panel?.textContent).not.toContain("No users in this window");
    // R6.4's half of the copy: the body says the row count follows the pooler
    // topology as much as the connections, which is the only place the UI tells a
    // reader why a pooled cluster has three rows for three hundred connections.
    expect(panel?.textContent).toContain("R6.4 decides what an address is");
    expect(container.querySelector('[data-testid="client-addresses-table"]')).toBeNull();
  });

  it("renders the contract fixture while the first fetch is in flight", () => {
    // `props.fixtureOverride ?? data.clientAddresses ?? FIXTURE_CLIENT_ADDRESSES`:
    // with no override and a slow client the payload on screen is the contract
    // fixture, so the page never blanks mid-fetch.
    const { container } = renderPage({
      fixtureOverride: undefined,
      cfg: { ...CFG, delayMs: 60_000 },
    });
    expect(container.querySelector('[data-testid="client-addresses-table"]')).not.toBeNull();
    expect(container.querySelectorAll("tbody tr[data-rollup-row]")).toHaveLength(3);
  });

  it("shows the fixture under the partial copy when the first fetch fails", async () => {
    // `deriveClientAddressesPanelState:451`'s `phase === "error"` arm returns
    // `"error"` only when the payload is `null`, and the page's
    // `?? FIXTURE_CLIENT_ADDRESSES` fallback means it never is — so a failed
    // fetch renders the fixture rows under the partial copy. Same shape as
    // `Databases.test.tsx`'s equivalent test, and the reason it asserts the
    // banner rather than an error panel.
    const real = globalThis.fetch;
    globalThis.fetch = () =>
      Promise.reject(new Error("GET /api/v1/insights/client-addresses: 500"));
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
      expect(container.querySelectorAll("tbody tr[data-rollup-row]")).toHaveLength(3);
    } finally {
      globalThis.fetch = real;
    }
  });

  it("renders the R10.27 screen when the extension is absent", () => {
    // The other reading of an empty payload. `extensionInstalled` is a prop
    // because the envelope carries no presence field — see the page header — and
    // an explicit `false` is the only thing that reaches here.
    const { container } = renderPage({
      fixtureOverride: envelopeWith([]),
      extensionInstalled: false,
    });
    expect(container.querySelector('[data-testid="client-addresses-table"]')).toBeNull();
    const panel = container.querySelector('.state-panel[data-state="unavailable"]');
    expect(panel).not.toBeNull();
    expect(panel?.textContent).toContain("pg_stat_statements is not installed");
    // The prop the page passes is `params.cluster` — the name half of the pair,
    // not the `namespace/name` string the URL carries — so that is what the
    // screen names, and asserting the full pair would fail.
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

  it("renders the partial banner in client-address nouns (R10.22)", () => {
    // `copyFor` composes the sentence from the response rather than using
    // `CLIENT_ADDRESSES_COPY.partial`'s fixed body, and the noun is the page's
    // own — the sentence counts addresses, not the clusters the fleet's copy
    // counts. The noun comes from `web/src/api/envelope.ts:1525-1528`'s `CLIENT_ADDRESS_NOUN`
    // (`{one: "client address", many: "client addresses"}`), so "3 client
    // addresses" here is also the assertion that the page passed a noun at all.
    const { container } = renderPage({
      fixtureOverride: {
        ...FIXTURE_CLIENT_ADDRESSES,
        meta: {
          ...FIXTURE_CLIENT_ADDRESSES.meta,
          truncated: true,
          nextCursor: "eyJvZmZzZXQiOjN9",
          loading: ["open-webui"],
        },
      },
    });
    const banner = container.querySelector(".banner");
    expect(banner).not.toBeNull();
    expect(banner?.textContent).toContain("Partial results");
    expect(banner?.textContent).toContain("3 client addresses served, more pages available");
    expect(banner?.textContent).toContain(
      "1 namespace still in the first discovery pass (open-webui)",
    );
    expect(container.querySelector('[data-testid="client-addresses-table"]')).not.toBeNull();
  });

  it("does not read meta.truncated alone as a partial render", () => {
    // R8.10: `truncated` means there is another page — a paging affordance, not
    // a warning. Without this case, a page that banners on every truncated
    // response passes both banner tests above.
    const { container } = renderPage({
      fixtureOverride: {
        ...FIXTURE_CLIENT_ADDRESSES,
        meta: { ...FIXTURE_CLIENT_ADDRESSES.meta, truncated: true },
      },
    });
    expect(container.querySelector(".banner")).toBeNull();
    expect(container.querySelector('[data-testid="client-addresses-table"]')).not.toBeNull();
  });
});

/* ── 5. a URL that names no cluster ────────────────────────────────────────── */

describe("ClientAddressesPage — a URL that names no cluster", () => {
  it("renders the no-cluster frame instead of the page", () => {
    // `routes.ts:280` is `scope: "cluster"`; the route takes a namespace/cluster
    // pair, so there is no fleet-wide form to fall back to — which is what the
    // frame's own sentence says, naming the route so the reader can check it.
    const { container, onPatch } = renderPage({
      state: { ...DEFAULT_STATE, page: "client-addresses" },
      fixtureOverride: undefined,
    });
    expect(container.querySelector('[data-page="client-addresses"]')).toBeNull();
    expect(screen.getByText(/This URL does not name a cluster\./)).toBeInTheDocument();
    expect(
      screen.getByText(/GET \/api\/v1\/insights\/client-addresses takes a namespace/),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Back to Fleet" }));
    expect(onPatch).toHaveBeenCalledWith({ page: "fleet", cluster: null });
  });

  it("names a malformed cluster instead of hiding it", () => {
    // A page that says "no cluster" about a URL that clearly names something
    // sends the reader to the wrong bug, so the frame quotes the string.
    const { container } = renderPage({
      state: { ...DEFAULT_STATE, page: "client-addresses", cluster: "open-webui-pg" },
      fixtureOverride: undefined,
    });
    expect(container.querySelector('[data-page="client-addresses"]')).toBeNull();
    expect(
      screen.getByText(/“open-webui-pg” is not a namespace\/name pair\./),
    ).toBeInTheDocument();
  });
});

/* ── 6. clientAddressesParamsFrom ──────────────────────────────────────────── */

describe("clientAddressesParamsFrom", () => {
  const NOW = new Date("2026-11-23T12:00:00Z");

  it("splits the cluster pair into namespace and cluster", () => {
    const params = clientAddressesParamsFrom(
      { ...DEFAULT_STATE, page: "client-addresses", cluster: CLUSTER_ID },
      NOW,
    );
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
      const params = clientAddressesParamsFrom(
        { ...DEFAULT_STATE, page: "client-addresses", cluster: CLUSTER_ID, range },
        NOW,
      );
      expect(params?.from).toBe(expected[range]);
      expect(params?.to).toBe("2026-11-23T12:00:00Z");
    }
  });

  it("maps two of the eight params and leaves the rest unmapped", () => {
    // All three rollup param types declare the same eight fields (`client.ts:733`,
    // `:779`, `:822`) and none of them is an address — the address is the row
    // key, not a filter — so there is nothing address-shaped to map here. `db`
    // and `sort` are unmapped for the reasons `Databases.tsx:305-313` gives, and
    // `limit`/`cursor` are paging, which no page owns yet.
    const params = clientAddressesParamsFrom(
      { ...DEFAULT_STATE, page: "client-addresses", cluster: CLUSTER_ID, sort: "tps" },
      NOW,
    );
    expect(params?.sort).toBeUndefined();
    expect(params?.db).toBeUndefined();
    expect(Object.keys(params!).sort()).toEqual(["cluster", "from", "namespace", "to"]);
  });

  it("rejects every cluster string that is not a namespace/name pair", () => {
    for (const cluster of ["noslash", "ns/", "/name", ""]) {
      expect(
        clientAddressesParamsFrom({ ...DEFAULT_STATE, page: "client-addresses", cluster }, NOW),
        `"${cluster}" is not a pair`,
      ).toBeNull();
    }
    expect(
      clientAddressesParamsFrom({ ...DEFAULT_STATE, page: "client-addresses", cluster: null }, NOW),
    ).toBeNull();
  });
});

/* ── 7. useClientAddressesFetch — the R10.22 envelope (S96/S97) ────────────── */

describe("useClientAddressesFetch — the R10.22 envelope (S96/S97)", () => {
  const NOW = new Date("2026-11-23T12:00:00Z");
  /** The http arm, because the fixture arm returns a const without fetching —
   *  every rule in this block is invisible to a `CFG`-based render. */
  const HTTP: ClientConfig = { source: "http", apiBase: "", fixture: "fleet", delayMs: 0 };
  // Annotated `ClientAddressesParams`, not the narrower return type of
  // `clientAddressesParamsFrom`: `renderHook` infers its Props from
  // `initialProps`, and the narrower type makes every later `rerender` with a
  // plain `ClientAddressesParams` an assignment error for a reason that has
  // nothing to do with the test.
  const PARAMS_A: ClientAddressesParams = clientAddressesParamsFrom(URL_STATE, NOW)!;
  const PARAMS_B: ClientAddressesParams = {
    namespace: "postgres-operator",
    cluster: "postgres-operator-pg",
  };

  /** A fetch that answers with `body` and counts its calls — the only instrument
   *  for S96, because the render is byte-identical at one fetch and at forty-six.
   *  `stub` from `state/useActiveQueries.test.ts:30-46`. */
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
    // The subject is the cluster, so the window and the limit must not change the
    // key — they change the query, not whose rows these are.
    expect(clientAddressesKey(PARAMS_A)).toBe("open-webui/open-webui-pg");
    expect(clientAddressesKey({ ...PARAMS_A, limit: 50, sort: "cpu" })).toBe(
      clientAddressesKey(PARAMS_A),
    );
    expect(clientAddressesKey(PARAMS_B)).not.toBe(clientAddressesKey(PARAMS_A));
  });

  it("fetches once per params, not once per render (S96)", async () => {
    const calls = countingFetch(FIXTURE_CLIENT_ADDRESSES);
    const { result } = renderHook(() => useClientAddressesFetch(HTTP, PARAMS_A));

    await waitFor(() => expect(result.current.state.phase).toBe("ready"));
    // One fetch — and the payload it returned is the one on screen, so a hook
    // that fetched once and dropped the body would not pass on the count alone.
    expect(calls()).toBe(1);
    expect(result.current.state.clientAddresses?.data).toEqual(
      FIXTURE_CLIENT_ADDRESSES.data,
    );
  });

  it("is idle and never fetches when the URL names no cluster", () => {
    const calls = countingFetch(FIXTURE_CLIENT_ADDRESSES);
    const { result } = renderHook(() => useClientAddressesFetch(HTTP, null));

    expect(result.current.state).toEqual({
      phase: "idle",
      clientAddresses: null,
      error: null,
      refreshing: false,
    });
    expect(calls()).toBe(0);
  });

  it("drops the other cluster's rows while the new subject is in flight (S97)", async () => {
    const held = holdFetch();
    const { result, rerender } = renderHook(
      ({ params }: { params: ClientAddressesParams }) => useClientAddressesFetch(HTTP, params),
      { initialProps: { params: PARAMS_A } },
    );

    await act(async () => {
      held.resolve(0, envelopeWith([ADDR_19]));
    });
    expect(result.current.state.clientAddresses?.data[0]?.clientAddress).toBe(
      ADDR_19.clientAddress,
    );

    // Navigate to cluster b with b's answer still open. Before the key existed
    // `held` was `state.clientAddresses`, so cluster a's rows stayed on screen
    // for the whole in-flight window under cluster b's title. The abort pair
    // stops a's response from *overwriting* b's; only the key stops a's from
    // *displaying*.
    rerender({ params: PARAMS_B });
    expect(result.current.state.phase).toBe("loading");
    expect(result.current.state.clientAddresses).toBeNull();

    await act(async () => {
      held.resolve(1, envelopeWith([FIXTURE_CLIENT_ADDRESSES.data[1]!]));
    });
    expect(result.current.state.clientAddresses?.data[0]?.clientAddress).toBe(
      FIXTURE_CLIENT_ADDRESSES.data[1]!.clientAddress,
    );
  });

  it("holds the rows and flags refreshing when the same subject refetches", async () => {
    // The other half of the key. The page memoises `params` with
    // `useMemo(..., [state])`, so patching any *other* URL param hands over a new
    // object for the same cluster; that must refetch without blanking the table.
    const held = holdFetch();
    const { result, rerender } = renderHook(
      ({ params }: { params: ClientAddressesParams }) => useClientAddressesFetch(HTTP, params),
      { initialProps: { params: PARAMS_A } },
    );
    await act(async () => {
      held.resolve(0, envelopeWith([ADDR_19]));
    });

    rerender({ params: { ...PARAMS_A, limit: 50 } });
    expect(result.current.state.phase).toBe("ready");
    expect(result.current.state.refreshing).toBe(true);
    expect(result.current.state.clientAddresses?.data[0]?.clientAddress).toBe(
      ADDR_19.clientAddress,
    );
  });

  it("keeps the last good frame and the banner when a refresh fails (R10.22)", async () => {
    const held = holdFetch();
    const { result } = renderHook(() => useClientAddressesFetch(HTTP, PARAMS_A));
    await act(async () => {
      held.resolve(0, envelopeWith([ADDR_19]));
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
    expect(result.current.state.clientAddresses?.data[0]?.clientAddress).toBe(
      ADDR_19.clientAddress,
    );
    expect(result.current.state.error).not.toBeNull();
    expect(result.current.state.refreshing).toBe(false);
  });
});
