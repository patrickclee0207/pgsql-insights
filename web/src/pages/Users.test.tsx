/* R10.3's eighth page — and the one field on it that a page can silently get
 * wrong in two different ways at once.
 *
 * `components/RollupTable.test.tsx` owns the shared nine columns, the formatter
 * routing and the windowing math; `Databases.test.tsx` is the fullest of the
 * three page suites and states the general contract (the DEFAULTS-vs-ColumnDef
 * agreement, the per-page copy table, the R10.22 fetch envelope). What is this
 * file's alone is the `userName` pair the page header exists to keep honest:
 *
 * 1. **the row's identity field is `userName`, and `user` does not exist.**
 *    `api/types.ts:935`'s `UserView` has `userName`; `client.ts:780`'s
 *    `UsersParams` has `userName`; `client.ts:790`'s docblock is one long
 *    warning that `user` is the *other* vocabulary's spelling (Postgres says
 *    `rolname`) and that "a caller that passes `{ user: "app" }` to this route
 *    sends a param the server ignores". Both failure modes are silent — `row.user`
 *    is `undefined`, which renders as an empty cell, and `{ user: … }` is a param
 *    the server drops, which renders an unfiltered table — so the suite asserts
 *    the rendered identity cell against the fixture's own `userName` values *and*
 *    that `cell(row, "user")` falls through to the `—` marker rather than to a
 *    value. A rename in either file turns both red.
 * 2. **the copy table is the users table.** `StatePanel`'s `copy` parameter
 *    defaults to `FLEET_COPY`; the assertion is `USERS_COPY.empty.title`'s exact
 *    string, which is the only way to notice a page that forgot to pass its own.
 *
 * Rendered directly, not through `<App>`, for the reason `Tags.test.tsx:29-32`
 * gives: the mount is `routes.test.tsx`'s to assert, and `PageProps<T>` exists
 * so a page test can pass the props the shell will without routing.
 */

import { act, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { isValidElement, type ReactElement } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { ClientConfig, UsersParams } from "../api/client";
import { FIXTURE_USERS } from "../api/fixtures";
import type { Envelope, UserView } from "../api/types";
import { DEFAULTS } from "../components/ColumnMenu";
import { buildPath } from "../routes";
import { DEFAULT_STATE, TIME_RANGES, type TimeRange, type UrlState } from "../state/urlState";
import { NULL_VALUE, formatDurationMs, formatPercent, formatTimestamp } from "../lib/format";
import {
  USER_COLUMNS,
  UsersPage,
  cell,
  usersKey,
  usersParamsFrom,
  useUsersFetch,
  type UsersPageProps,
} from "./Users";

const CFG: ClientConfig = { source: "fixture", apiBase: "", fixture: "fleet", delayMs: 0 };
const CLUSTER_ID = "open-webui/open-webui-pg";

/** The unstubbed fetch, so the http-arm suite below can put it back. */
const realFetch = globalThis.fetch;

/** The URL this page is mounted from: `routes.ts:259`'s `/c/:ns/:name/users`. */
const URL_STATE: UrlState = { ...DEFAULT_STATE, page: "users", cluster: CLUSTER_ID };

/** The fixture's five rows, first one named because four tests read it. */
const USER_APP_RW = FIXTURE_USERS.data[0]!;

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

function renderPage(overrides: Partial<UsersPageProps> = {}) {
  const onPatch = vi.fn();
  const props: UsersPageProps = {
    state: URL_STATE,
    onPatch,
    cfg: CFG,
    fixtureOverride: FIXTURE_USERS,
    ...overrides,
  };
  return { ...render(<UsersPage {...props} />), onPatch };
}

/** The fixture with its payload replaced, for the states the shipped fixture
 *  cannot show. `meta` carries over so a test about one row does not also change
 *  the header stamp. */
function envelopeWith(data: UserView[]): Envelope<UserView> {
  return { ...FIXTURE_USERS, data };
}

/* ── 1. the table ──────────────────────────────────────────────────────────── */

describe("UsersPage — the table (R10.3's eighth page)", () => {
  it("renders the shell for a cluster URL", () => {
    const { container } = renderPage();
    expect(container.querySelector('[data-page="users"]')).not.toBeNull();
    // The exact `routes.ts:253` title, which `routes.test.tsx:50-67`'s
    // `R10_3_TITLES` asserts for the nav and this asserts for the page.
    expect(screen.getByRole("heading", { level: 1, name: "Users" })).toBeInTheDocument();
    expect(container.querySelector('[data-testid="users-table"]')).not.toBeNull();
  });

  it("renders one row per user, keyed by userName", () => {
    const { container } = renderPage();
    // `data-rollup-row` carries what `Users.tsx:158`'s `rowKey` returns —
    // `row.userName`, the field the header spends a paragraph on.
    const keys = [...container.querySelectorAll("tbody tr[data-rollup-row]")].map((tr) =>
      tr.getAttribute("data-rollup-row"),
    );
    expect(keys).toEqual(FIXTURE_USERS.data.map((r) => r.userName));
    expect(keys).toEqual(["app_rw", "openwebui", "gateway", "frank", "cookbook"]);
    expect(keys).toHaveLength(5);
  });

  it("renders the five documented default columns, not all ten", () => {
    const { container } = renderPage();
    const heads = [...container.querySelectorAll("thead th")].map((th) => th.textContent?.trim());
    expect(heads).toEqual([
      "User name",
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
    // so a typo in `DEFAULTS.users` is a column that quietly stops rendering.
    const declared = new Set(USER_COLUMNS.map((c) => c.key));
    const defaults = DEFAULTS["users"] ?? [];
    expect(defaults.length).toBeGreaterThan(0);
    for (const key of defaults) {
      expect(
        declared.has(key),
        `DEFAULTS["users"] names "${key}", which USER_COLUMNS does not declare`,
      ).toBe(true);
    }
    // `UserView` is `LoadColumns`' eight + `userName` + `lockWaitMs`
    // (`api/types.ts:935`), so ten is the number the DTO says and the number a
    // rename or a new field turns into a failing assertion here.
    expect(USER_COLUMNS).toHaveLength(10);
    expect(new Set(USER_COLUMNS.map((c) => c.key)).size).toBe(10);
  });
});

/* ── 2. the cells, and the userName/user pair ──────────────────────────────── */

describe("UsersPage — cell", () => {
  it("renders the identity cell as the raw userName, trunc-bounded", () => {
    const node = cell(USER_APP_RW, "userName");
    expect(isValidElement(node), "the identity cell is an element, not a bare string").toBe(true);
    const el = node as ReactElement<{ className: string; title: string; children: string }>;
    expect(el.props.className).toBe("trunc");
    expect(el.props.title).toBe(USER_APP_RW.userName);
    expect(el.props.children).toBe(USER_APP_RW.userName);
  });

  it("has no `user` column, and renders the marker instead of a value for one", () => {
    // The second half of the header's warning. `cell(row, "user")` cannot
    // compile-check itself — `cell`'s second parameter is a `string`, not
    // `keyof UserView` — so a page that asked for `row.user` would render an
    // empty cell and pass every other test in this file. `loadCellFor`'s
    // fallthrough to `NULL_VALUE` is what makes the mistake visible, and this
    // asserts it: an unrecognised key is `—`, never a value and never "".
    expect(cell(USER_APP_RW, "user")).toBe(NULL_VALUE);
    expect(cell(USER_APP_RW, "rolname")).toBe(NULL_VALUE);
  });

  it("routes every load column through the shared formatter", () => {
    // The page's own contribution to a load cell is *nothing* — it delegates to
    // `RollupTable.loadCellFor`, which `RollupTable.test.tsx` covers per key.
    // This asserts the delegation, so a page that formats one column itself
    // (the R16.8 bug class on the render side) fails here.
    expect(cell(USER_APP_RW, "loadByTotalTime")).toBe(
      formatPercent(USER_APP_RW.loadByTotalTime),
    );
    expect(cell(USER_APP_RW, "avgExecTimeMs")).toBe(formatDurationMs(USER_APP_RW.avgExecTimeMs));
    expect(cell(USER_APP_RW, "lockWaitMs")).toBe(formatDurationMs(USER_APP_RW.lockWaitMs));
  });
});

/* ── 3. the header ─────────────────────────────────────────────────────────── */

describe("UsersPage — the header", () => {
  it("stamps the payload's own generatedAt, local-zone with UTC on hover (R10.21)", () => {
    const { container } = renderPage();
    const meta = container.querySelector(".page-meta");
    const generatedAt = FIXTURE_USERS.meta.generatedAt;
    expect(meta?.textContent).toContain(`Data as of ${formatTimestamp(generatedAt)}`);
    expect(meta?.getAttribute("title")).toBe(`${generatedAt} UTC`);
  });

  it("offers the five R10.15 presets and patches the URL on change", () => {
    // `UsersParams` takes `from`/`to` (`client.ts:783`), so the window is part of
    // what this page asks for and R10.15's five presets are the only vocabulary
    // for stating one.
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

describe("UsersPage — R10.12's named states", () => {
  it("renders the users empty copy, not the fleet's", () => {
    const { container } = renderPage({ fixtureOverride: envelopeWith([]) });
    const panel = container.querySelector('.state-panel[data-state="empty"]');
    expect(panel).not.toBeNull();
    // The exact `USERS_COPY.empty.title`. `StatePanel`'s `copy` parameter
    // defaults to `FLEET_COPY`, so a page that forgets to pass its own table
    // renders the fleet's wording over an empty user list — the bug the parameter
    // exists to prevent, catchable only by asserting the right page's string.
    expect(panel?.textContent).toContain("No users in this window");
    expect(panel?.textContent).not.toContain("No databases in this window");
    expect(container.querySelector('[data-testid="users-table"]')).toBeNull();
  });

  it("renders the contract fixture while the first fetch is in flight", () => {
    // `props.fixtureOverride ?? data.users ?? FIXTURE_USERS` (`Users.tsx:103`):
    // with no override and a slow client the payload on screen is the contract
    // fixture, so the page never blanks mid-fetch.
    const { container } = renderPage({
      fixtureOverride: undefined,
      cfg: { ...CFG, delayMs: 60_000 },
    });
    expect(container.querySelector('[data-testid="users-table"]')).not.toBeNull();
    expect(container.querySelectorAll("tbody tr[data-rollup-row]")).toHaveLength(5);
  });

  it("shows the fixture under the partial copy when the first fetch fails", async () => {
    // `deriveUsersPanelState:404`'s `phase === "error"` arm returns `"error"`
    // only when the payload is `null`, and the page's `?? FIXTURE_USERS`
    // fallback means it never is — so a failed fetch renders the fixture rows
    // under the partial copy. Same shape as `Databases.test.tsx`'s equivalent
    // test, and the reason it asserts the banner rather than an error panel.
    const real = globalThis.fetch;
    globalThis.fetch = () => Promise.reject(new Error("GET /api/v1/insights/users: 500"));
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
      expect(container.querySelectorAll("tbody tr[data-rollup-row]")).toHaveLength(5);
    } finally {
      globalThis.fetch = real;
    }
  });

  it("renders the R10.27 screen when the extension is absent", () => {
    // The other reading of an empty payload. `extensionInstalled` is a prop
    // because the users envelope carries no presence field — see the page
    // header — and an explicit `false` is the only thing that reaches here.
    const { container } = renderPage({
      fixtureOverride: envelopeWith([]),
      extensionInstalled: false,
    });
    expect(container.querySelector('[data-testid="users-table"]')).toBeNull();
    const panel = container.querySelector('.state-panel[data-state="unavailable"]');
    expect(panel).not.toBeNull();
    expect(panel?.textContent).toContain("pg_stat_statements is not installed");
    // The prop the page passes is `params.cluster` — the name half of the pair,
    // not the `namespace/name` string the URL carries (`Users.tsx:126`) — so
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

  it("renders the partial banner in user nouns (R10.22)", () => {
    // `copyFor` composes the sentence from the response rather than using
    // `USERS_COPY.partial`'s fixed body, and the noun is the page's own — the
    // sentence counts users, not the clusters the fleet's copy counts. The
    // singular/plural pair comes from `envelope.ts:1222`'s `USER_NOUN`, so
    // "5 users" here is also the assertion that the page passed a noun at all.
    const { container } = renderPage({
      fixtureOverride: {
        ...FIXTURE_USERS,
        meta: {
          ...FIXTURE_USERS.meta,
          truncated: true,
          nextCursor: "eyJvZmZzZXQiOjV9",
          loading: ["open-webui"],
        },
      },
    });
    const banner = container.querySelector(".banner");
    expect(banner).not.toBeNull();
    expect(banner?.textContent).toContain("Partial results");
    expect(banner?.textContent).toContain("5 users served, more pages available");
    expect(banner?.textContent).toContain(
      "1 namespace still in the first discovery pass (open-webui)",
    );
    expect(container.querySelector('[data-testid="users-table"]')).not.toBeNull();
  });

  it("does not read meta.truncated alone as a partial render", () => {
    // R8.10: `truncated` means there is another page — a paging affordance, not
    // a warning. Without this case, a page that banners on every truncated
    // response passes both banner tests above.
    const { container } = renderPage({
      fixtureOverride: { ...FIXTURE_USERS, meta: { ...FIXTURE_USERS.meta, truncated: true } },
    });
    expect(container.querySelector(".banner")).toBeNull();
    expect(container.querySelector('[data-testid="users-table"]')).not.toBeNull();
  });
});

/* ── 5. a URL that names no cluster ────────────────────────────────────────── */

describe("UsersPage — a URL that names no cluster", () => {
  it("renders the no-cluster frame instead of the page", () => {
    // `routes.ts:258` is `scope: "cluster"`; the route takes a namespace/cluster
    // pair, so there is no fleet-wide form to fall back to — which is what the
    // frame's own sentence says, naming the route so the reader can check it.
    const { container, onPatch } = renderPage({
      state: { ...DEFAULT_STATE, page: "users" },
      fixtureOverride: undefined,
    });
    expect(container.querySelector('[data-page="users"]')).toBeNull();
    expect(screen.getByText(/This URL does not name a cluster\./)).toBeInTheDocument();
    expect(screen.getByText(/GET \/api\/v1\/insights\/users takes a namespace/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Back to Fleet" }));
    expect(onPatch).toHaveBeenCalledWith({ page: "fleet", cluster: null });
  });

  it("names a malformed cluster instead of hiding it", () => {
    // A page that says "no cluster" about a URL that clearly names something
    // sends the reader to the wrong bug, so the frame quotes the string.
    const { container } = renderPage({
      state: { ...DEFAULT_STATE, page: "users", cluster: "open-webui-pg" },
      fixtureOverride: undefined,
    });
    expect(container.querySelector('[data-page="users"]')).toBeNull();
    expect(
      screen.getByText(/“open-webui-pg” is not a namespace\/name pair\./),
    ).toBeInTheDocument();
  });
});

/* ── 6. usersParamsFrom ────────────────────────────────────────────────────── */

describe("usersParamsFrom", () => {
  const NOW = new Date("2026-11-23T12:00:00Z");

  it("splits the cluster pair into namespace and cluster", () => {
    const params = usersParamsFrom(
      { ...DEFAULT_STATE, page: "users", cluster: CLUSTER_ID },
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
      const params = usersParamsFrom(
        { ...DEFAULT_STATE, page: "users", cluster: CLUSTER_ID, range },
        NOW,
      );
      expect(params?.from).toBe(expected[range]);
      expect(params?.to).toBe("2026-11-23T12:00:00Z");
    }
  });

  it("leaves db and sort unmapped", () => {
    // `UsersParams` (`client.ts:779`) declares the eight uniform params and has
    // no `userName` field at all — the route has one, the TS type does not, so
    // there is nothing here to map (`Users.tsx:253-258`'s paragraph). `db` reads
    // oddly on a by-user rollup and `UrlState.SortKey` names the *fleet* table's
    // columns, none of which is a user column.
    const params = usersParamsFrom(
      { ...DEFAULT_STATE, page: "users", cluster: CLUSTER_ID, sort: "tps" },
      NOW,
    );
    expect(params?.sort).toBeUndefined();
    expect(params?.db).toBeUndefined();
    // And the field the page renders is not a field the page sends.
    expect((params as Record<string, unknown>)?.userName).toBeUndefined();
    expect((params as Record<string, unknown>)?.user).toBeUndefined();
  });

  it("rejects every cluster string that is not a namespace/name pair", () => {
    for (const cluster of ["noslash", "ns/", "/name", ""]) {
      expect(
        usersParamsFrom({ ...DEFAULT_STATE, page: "users", cluster }, NOW),
        `"${cluster}" is not a pair`,
      ).toBeNull();
    }
    expect(usersParamsFrom({ ...DEFAULT_STATE, page: "users", cluster: null }, NOW)).toBeNull();
  });
});

/* ── 7. useUsersFetch — the R10.22 envelope (S96/S97) ──────────────────────── */

describe("useUsersFetch — the R10.22 envelope (S96/S97)", () => {
  const NOW = new Date("2026-11-23T12:00:00Z");
  /** The http arm, because the fixture arm returns a const without fetching —
   *  every rule in this block is invisible to a `CFG`-based render. */
  const HTTP: ClientConfig = { source: "http", apiBase: "", fixture: "fleet", delayMs: 0 };
  // Annotated `UsersParams`, not the narrower return type of `usersParamsFrom`:
  // `renderHook` infers its Props from `initialProps`, and the narrower type
  // makes every later `rerender` with a plain `UsersParams` an assignment error
  // for a reason that has nothing to do with the test.
  const PARAMS_A: UsersParams = usersParamsFrom(URL_STATE, NOW)!; // open-webui/open-webui-pg
  const PARAMS_B: UsersParams = { namespace: "postgres-operator", cluster: "postgres-operator-pg" };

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
    expect(usersKey(PARAMS_A)).toBe("open-webui/open-webui-pg");
    expect(usersKey({ ...PARAMS_A, limit: 50, sort: "cpu" })).toBe(usersKey(PARAMS_A));
    expect(usersKey(PARAMS_B)).not.toBe(usersKey(PARAMS_A));
  });

  it("fetches once per params, not once per render (S96)", async () => {
    const calls = countingFetch(FIXTURE_USERS);
    const { result } = renderHook(() => useUsersFetch(HTTP, PARAMS_A));

    await waitFor(() => expect(result.current.state.phase).toBe("ready"));
    // One fetch — and the payload it returned is the one on screen, so a hook
    // that fetched once and dropped the body would not pass on the count alone.
    expect(calls()).toBe(1);
    expect(result.current.state.users?.data).toEqual(FIXTURE_USERS.data);
  });

  it("is idle and never fetches when the URL names no cluster", () => {
    const calls = countingFetch(FIXTURE_USERS);
    const { result } = renderHook(() => useUsersFetch(HTTP, null));

    expect(result.current.state).toEqual({
      phase: "idle",
      users: null,
      error: null,
      refreshing: false,
    });
    expect(calls()).toBe(0);
  });

  it("drops the other cluster's rows while the new subject is in flight (S97)", async () => {
    const held = holdFetch();
    const { result, rerender } = renderHook(
      ({ params }: { params: UsersParams }) => useUsersFetch(HTTP, params),
      { initialProps: { params: PARAMS_A } },
    );

    await act(async () => {
      held.resolve(0, envelopeWith([USER_APP_RW]));
    });
    expect(result.current.state.users?.data[0]?.userName).toBe(USER_APP_RW.userName);

    // Navigate to cluster b with b's answer still open. Before the key existed
    // `held` was `state.users`, so cluster a's rows stayed on screen for the
    // whole in-flight window under cluster b's title. The abort pair stops a's
    // response from *overwriting* b's; only the key stops a's from *displaying*.
    rerender({ params: PARAMS_B });
    expect(result.current.state.phase).toBe("loading");
    expect(result.current.state.users).toBeNull();

    await act(async () => {
      held.resolve(1, envelopeWith([FIXTURE_USERS.data[1]!]));
    });
    expect(result.current.state.users?.data[0]?.userName).toBe(
      FIXTURE_USERS.data[1]!.userName,
    );
  });

  it("holds the rows and flags refreshing when the same subject refetches", async () => {
    // The other half of the key. The page memoises `params` with
    // `useMemo(..., [state])` (`Users.tsx:97`), so patching any *other* URL param
    // hands over a new object for the same cluster; that must refetch without
    // blanking the table.
    const held = holdFetch();
    const { result, rerender } = renderHook(
      ({ params }: { params: UsersParams }) => useUsersFetch(HTTP, params),
      { initialProps: { params: PARAMS_A } },
    );
    await act(async () => {
      held.resolve(0, envelopeWith([USER_APP_RW]));
    });

    rerender({ params: { ...PARAMS_A, limit: 50 } });
    expect(result.current.state.phase).toBe("ready");
    expect(result.current.state.refreshing).toBe(true);
    expect(result.current.state.users?.data[0]?.userName).toBe(USER_APP_RW.userName);
  });

  it("keeps the last good frame and the banner when a refresh fails (R10.22)", async () => {
    const held = holdFetch();
    const { result } = renderHook(() => useUsersFetch(HTTP, PARAMS_A));
    await act(async () => {
      held.resolve(0, envelopeWith([USER_APP_RW]));
    });

    // The error panel's Retry, on a subject whose rows are already on screen.
    // `phase: held === null ? "error" : "ready"` (`Users.tsx:362`) is the line
    // this asserts: a failed refresh over a good frame is ready-with-a-banner,
    // not an error screen replacing a table that still has data in it.
    act(() => result.current.refresh());
    await act(async () => {
      held.resolve(1, {}, false, 500);
    });
    expect(result.current.state.phase).toBe("ready");
    expect(result.current.state.users?.data[0]?.userName).toBe(USER_APP_RW.userName);
    expect(result.current.state.error).not.toBeNull();
    expect(result.current.state.refreshing).toBe(false);
  });
});
