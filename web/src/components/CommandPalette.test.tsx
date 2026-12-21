/* R10.17's palette surface: the chord, the keystrokes the dialog owns, and the
 * four states R10.12 requires of it.
 *
 * The index's own behaviour is `lib/search.test.ts`'s; what is this file's is the
 * half a unit test of a pure function cannot reach — that the *binding* is the
 * one the requirement names (⌘K on macOS, Ctrl+K elsewhere) and, just as much,
 * the keys it must not steal. R10.25 owns `j`/`k` for row movement and its
 * handler declines every modified key, which is the sentence that leaves ⌘K free
 * here; a palette that opened on a bare `k` would eat that behaviour, and the
 * only way to catch it is to press a bare `k` and assert nothing happened. Every
 * "does not open" case below is that class of test — a suite that only presses
 * the keys that work passes for the wrong reason.
 *
 * The second half is the ARIA pairing. `aria-activedescendant` naming an id that
 * is not rendered announces nothing and fails nothing, so the tests read the
 * attribute and the option list together and assert they agree, and the row ids
 * come from `optionId()` — the same function the component uses, so the pair
 * cannot drift without failing.
 *
 * Both of those have to be watched while the term underneath them moves, which is
 * the third thing here: the palette debounces the caret into `term`
 * (`SEARCH_DEBOUNCE_MS`) and ranks the index against the term the *route* echoed
 * rather than the term the caret holds, so every `type()` below has to outlast the
 * debounce before the list it reads is the list the word asked for. A helper that
 * did not wait would still type into the field, and the assertion on the next line
 * would read the previous word's rows.
 *
 * And what the palette searches is the search fixture's own four sections — one
 * cluster, one database, one user and two fingerprints — because the index comes out
 * of `GET /api/v1/search` and its fixture arm has exactly one body. So every count
 * below is that fixture's; the fleet's counts are what the palette used to search
 * before the route answered.
 *
 * The states are asserted as rendered strings, not as class names: "No matches
 * for “zzzz”" quoting the actual query, and the error state naming which sources
 * failed. An empty result set and a broken index render different sentences, and
 * only the string tells them apart.
 */

import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import type { ClientConfig } from "../api/client";
import { FIXTURE_SEARCH, FIXTURE_TRUNCATED_PARTIAL } from "../api/fixtures";
import { NO_CLUSTER_ATTRIBUTION } from "../lib/search";
import type { SearchEntry, SearchTarget } from "../lib/search";
import { CommandPalette, isPaletteKey, optionId, SEARCH_DEBOUNCE_MS, type CommandPaletteProps } from "./CommandPalette";

const FLEET_CFG: ClientConfig = { source: "fixture", apiBase: "", fixture: "fleet", delayMs: 0 };
const CLUSTER = "open-webui/open-webui-pg";
const HTTP_CFG: ClientConfig = { source: "http", apiBase: "http://api.test", fixture: "fleet", delayMs: 0 };

/** The search fixture's two query rows, as the fingerprints that key them: a query
 *  row's id is `query:<cluster>/<fingerprint>`, and a 64-character digest typed by
 *  hand is a digest that can be wrong. Read out of the fixture by the template it
 *  holds, so the pair cannot drift from the body the palette is served. */
const ROUTES_FP = FIXTURE_SEARCH.queries.queries.find((row) => row.query.startsWith("SELECT id FROM routes"))?.fingerprint;
const ACTIVITY_FP = FIXTURE_SEARCH.queries.queries.find((row) => row.query.startsWith("SELECT * FROM"))?.fingerprint;

/** R8.4's envelope at zero rows: what each of the search route's four sections
 *  takes when there is nothing in it. */
const EMPTY_META = { total: 0, truncated: false, generatedAt: "2026-11-20T09:12:00Z" };

function renderPalette(over: Partial<CommandPaletteProps> = {}) {
  const patches: SearchTarget[] = [];
  const view = render(
    <CommandPalette
      cfg={FLEET_CFG}
      cluster={CLUSTER}
      onSelect={(target) => {
        patches.push(target);
      }}
      {...over}
    />,
  );
  return { ...view, patches };
}

/** Press ⌘K and wait for the palette to be *drawn*, not merely opened.
 *
 *  The dialog renders on the keystroke; the index arrives a timer later —
 *  `delay()` is a `setTimeout` even at `delayMs: 0` (client.ts:193), and every
 *  fetch the palette makes waits out one. `await act(...)` flushes the render but
 *  not that timer, so a test that reads the list on the next line sees the dialog
 *  without its rows and fails with "unable to find role option" — a flake that
 *  reads exactly like the feature being missing. Waiting on the footer is the
 *  check that the corpus settled: it renders only from `corpus`, so a non-empty
 *  one means the fetch resolved and was rendered.
 */
async function open(): Promise<void> {
  await pressChord();
  await waitFor(() => expect(document.querySelector(".palette-sources")?.textContent ?? "").not.toBe(""));
}

/** ⌘K with nothing waited for — for the tests that press the chord while the
 *  palette is already open, where the footer disappears on the keystroke and
 *  `open()`'s settle-check would be waiting for something that never returns. */
async function pressChord(): Promise<void> {
  await act(async () => {
    fireEvent.keyDown(document.body, { key: "k", metaKey: true });
  });
}

/** The palette's field, typed as the input it is. */
function field(): HTMLInputElement {
  const el = screen.getByRole("combobox");
  if (!(el instanceof HTMLInputElement)) throw new Error("the combobox is not an input");
  return el;
}

/** Let the caret's word become the index's term.
 *
 *  Real time and then one empty `act`, rather than one long `act`: an update an
 *  `act` scope collects is not applied until that scope ends, so a single 150 ms
 *  scope would spend its whole wait collecting the `setTerm` and apply it after
 *  the caller had read the list. Outside a scope React applies the update as it
 *  arrives — the term moves at 150 ms, the fetch the moved term starts answers
 *  a moment later, and the trailing scope is the flush that closes both. */
async function settle(): Promise<void> {
  await new Promise((resolve) => setTimeout(resolve, SEARCH_DEBOUNCE_MS + 40));
  await act(async () => {});
}

/** Type a query into the field (a controlled input, so via `change`), and let the
 *  debounce elapse.
 *
 *  The field moves on the keystroke and the index answers 150 ms later, so a
 *  caller that read the list here would be reading the answer to the *previous*
 *  word. The one test that must not use this helper is the one that asserts the
 *  lag is there. */
async function type(value: string): Promise<void> {
  fireEvent.change(field(), { target: { value } });
  await settle();
}

/** Every rendered option, as the component's own contract: id, kind, the two
 *  text slots, and whether it is the selected one. */
function rows(): { id: string; kind: string; title: string; subtitle: string; selected: boolean }[] {
  return screen.getAllByRole("option").map((option) => ({
    id: option.id,
    kind: option.getAttribute("data-kind") ?? "",
    title: option.querySelector(".palette-title")?.textContent ?? "",
    subtitle: option.querySelector(".palette-subtitle")?.textContent ?? "",
    selected: option.getAttribute("aria-selected") === "true",
  }));
}

/** The footer's index account, or null when the footer is not rendered. */
function footerText(): string | null {
  return document.querySelector(".palette-sources")?.textContent ?? null;
}

describe("isPaletteKey", () => {
  it("is ⌘K or Ctrl+K, and nothing else", () => {
    // The predicate the component's whole binding reduces to, asserted directly
    // so the negatives are one table rather than five renders.
    const chord = (key: string, over: Partial<{ metaKey: boolean; ctrlKey: boolean; altKey: boolean; shiftKey: boolean }>) => ({
      key,
      metaKey: false,
      ctrlKey: false,
      altKey: false,
      shiftKey: false,
      ...over,
    });
    expect(isPaletteKey(chord("k", { metaKey: true }))).toBe(true);
    expect(isPaletteKey(chord("k", { ctrlKey: true }))).toBe(true);
    expect(isPaletteKey(chord("K", { metaKey: true, shiftKey: true }))).toBe(false);
    expect(isPaletteKey(chord("k", { metaKey: true, altKey: true }))).toBe(false);
    expect(isPaletteKey(chord("k", { ctrlKey: true, altKey: true }))).toBe(false);
    expect(isPaletteKey(chord("j", { metaKey: true }))).toBe(false);
    // The key R10.25 owns outright: no modifier at all.
    expect(isPaletteKey(chord("k", {}))).toBe(false);
    expect(isPaletteKey(chord("j", {}))).toBe(false);
  });
});

describe("CommandPalette", () => {
  const realFetch = globalThis.fetch;
  afterEach(() => {
    globalThis.fetch = realFetch;
  });

  /** Serve every route one body, so a cfg can be pointed at a known payload. */
  function stubFetch(status: number, body: unknown): void {
    const text = JSON.stringify(body);
    globalThis.fetch = () =>
      Promise.resolve({
        ok: status >= 200 && status < 300,
        status,
        statusText: status >= 200 && status < 300 ? "OK" : "Error",
        text: async () => text,
        json: async () => JSON.parse(text) as unknown,
      } as unknown as Response);
  }

  describe("opening and closing", () => {
    it("renders nothing until the chord is pressed", () => {
      // The closed palette draws no chrome at all — which is what keeps R10.17
      // from moving a single pixel of the 24 R16.7 baselines, and what makes the
      // e2e suite's screenshot tests safe while the trigger-button follow-up is
      // still open.
      const { container } = renderPalette();
      expect(container.innerHTML).toBe("");
      expect(screen.queryByRole("dialog")).toBeNull();
    });

    it("opens on ⌘K and puts the caret in the field", async () => {
      renderPalette();
      await open();
      expect(screen.getByRole("dialog")).toBeTruthy();
      // A palette opened by the keyboard is used by the keyboard: focus has to
      // be in the field on the same keystroke that opened it.
      expect(document.activeElement).toBe(field());
    });

    it("opens on Ctrl+K", async () => {
      renderPalette();
      await act(async () => {
        fireEvent.keyDown(document.body, { key: "k", ctrlKey: true });
      });
      expect(screen.getByRole("dialog")).toBeTruthy();
    });

    it("does not open on a bare k, which is R10.25's", () => {
      // The negative the whole keyboard layer rests on. Rendered with the
      // palette mounted, a `k` with no modifier must add no dialog — otherwise
      // the two layers fight over the key R10.25 documents for row movement.
      const { container } = renderPalette();
      fireEvent.keyDown(document.body, { key: "k" });
      expect(container.innerHTML).toBe("");
    });

    it("closes on ⌘K while it is open", async () => {
      renderPalette();
      await open();
      expect(screen.getByRole("dialog")).toBeTruthy();
      // The second press is the toggle half of the binding, so it is pressed
      // without waiting for the index again — the palette is gone by then.
      await pressChord();
      expect(screen.queryByRole("dialog")).toBeNull();
    });

    it("closes on Escape and clears what was typed", async () => {
      renderPalette();
      await open();
      await type("cook");
      expect(field().value).toBe("cook");
      fireEvent.keyDown(field(), { key: "Escape" });
      expect(screen.queryByRole("dialog")).toBeNull();
      await open();
      // Reopening shows the suggested list, not the last half-typed word.
      expect(field().value).toBe("");
    });

    it("closes when the scrim is clicked, without selecting anything", async () => {
      const view = renderPalette();
      await open();
      const scrim = document.querySelector(".palette-scrim");
      if (scrim === null) throw new Error("no scrim");
      fireEvent.click(scrim);
      expect(screen.queryByRole("dialog")).toBeNull();
      expect(view.patches).toEqual([]);
    });
  });

  describe("results", () => {
    it("shows a suggested list before anything is typed", async () => {
      // The empty state is the index's own front page, not a blank box: with the
      // search fixture and a cluster selected, the one cluster, the one database,
      // the one user and the two fingerprints it answers with are all reachable by
      // arrow keys — `perKind` is eight, so nothing is capped away.
      renderPalette();
      await open();
      const kinds = rows().reduce<Record<string, number>>((acc, row) => {
        acc[row.kind] = (acc[row.kind] ?? 0) + 1;
        return acc;
      }, {});
      expect(kinds).toEqual({ cluster: 1, database: 1, user: 1, query: 2 });
    });

    it("filters to the matching entries, with the fields each row renders", async () => {
      renderPalette();
      await open();
      await type("gateway");
      // One assertion over the whole result set: which entries matched, in what
      // order, and what each row shows. The database and the user share the name
      // `gateway`, which is the id-collision case — the `kind:` prefix is the only
      // thing keeping the two ids apart — and both are rows whose title *is* the
      // term, so they rank first; the cluster and the two queries match only
      // inside their haystack and follow. The pair of SQL rows is ordered by
      // title, `*` before `i`.
      expect(rows()).toEqual([
        {
          id: "palette-option-database-open-webui-open-webui-pg-gateway",
          kind: "database",
          title: "gateway",
          subtitle: CLUSTER,
          selected: true,
        },
        {
          id: "palette-option-user-open-webui-open-webui-pg-gateway",
          kind: "user",
          title: "gateway",
          subtitle: CLUSTER,
          selected: false,
        },
        {
          id: "palette-option-cluster-ai-api-gateway-rev-proxy-pg",
          kind: "cluster",
          title: "rev-proxy-pg",
          subtitle: "ai-api-gateway",
          selected: false,
        },
        {
          id: `palette-option-query-ai-api-gateway-rev-proxy-pg-${ACTIVITY_FP}`,
          kind: "query",
          title: "SELECT * FROM pg_catalog.pg_stat_activity x",
          subtitle: "ai-api-gateway/rev-proxy-pg · gateway",
          selected: false,
        },
        {
          id: `palette-option-query-ai-api-gateway-rev-proxy-pg-${ROUTES_FP}`,
          kind: "query",
          title: "SELECT id FROM routes WHERE service_id IN ($1, $2, $3)",
          subtitle: "ai-api-gateway/rev-proxy-pg · gateway",
          selected: false,
        },
      ]);
    });

    it("lags the caret by the debounce, and answers the settled word while it does", async () => {
      // Typed and read on the same tick — the one place a caller must not go
      // through `type()`. Two things are being pinned and either half would fail
      // on its own: the list is still the *previous* word's answer while the field
      // already holds the new one, which is the debounce; and it is not the old
      // index re-ranked against the new caret word, which is `corpus?.query ??
      // query` in the component. Remove either and the second assertion below
      // reads an empty list, i.e. the answer to the word that was not asked for.
      renderPalette();
      await open();
      await type("gateway");
      expect(rows()).toHaveLength(5);

      fireEvent.change(field(), { target: { value: "zzzz" } });
      expect(field().value).toBe("zzzz");
      expect(rows()).toHaveLength(5);

      await settle();
      expect(screen.queryAllByRole("option")).toEqual([]);
      expect(screen.getByRole("listbox").textContent).toBe("No matches for “zzzz”");
    });

    it("says there are no matches, quoting the query, and renders no options", async () => {
      // The no-results case, and the string is the one that distinguishes it from
      // the error state and from the empty state. Quoting the query is what makes
      // a test of the wrong query fail.
      renderPalette();
      await open();
      await type("zzzz");
      expect(screen.queryAllByRole("option")).toEqual([]);
      expect(screen.getByRole("listbox").textContent).toBe("No matches for “zzzz”");
    });

    it("names the failed sources when the index could not be built", async () => {
      // The route 503s. The palette must render the error state — naming the
      // sources and their codes — and not the "no matches" string, which is the
      // `?? []` defect in UI form: an index that could not be built is not an
      // index with nothing in it. All four kinds fail together now, because one
      // request answers all four sections; the list it used to name was two long.
      stubFetch(503, { error: { code: "Unavailable", message: "prometheus is not reachable" } });
      renderPalette({ cfg: HTTP_CFG, cluster: null });
      await open();
      expect(screen.queryAllByRole("option")).toEqual([]);
      expect(screen.getByRole("listbox").textContent).toBe(
        "Search index unavailable (Clusters: Unavailable, Databases: Unavailable, Users: Unavailable, Queries: Unavailable)",
      );
    });

    it("answers whatever `?fixture=` names, and accounts for the two unattributable kinds", async () => {
      // `?fixture=empty` used to serve an empty fleet and the palette drew the
      // seven queries a second route returned beside them. The index comes out of
      // one route now and its fixture arm has one body, so the named state is the
      // fleet the palette can search — and what the fleet page *does* say is the
      // reason the other two kinds are absent: their rows name no cluster, and no
      // cluster is selected to attribute them to.
      renderPalette({ cfg: { ...FLEET_CFG, fixture: "empty" }, cluster: null });
      await open();
      expect(rows().map((row) => row.kind)).toEqual(["cluster", "query", "query"]);
      expect(document.querySelector(".palette-state")).toBeNull();
      expect(footerText()).toBe(
        `Indexed: 1 Clusters · 2 Queries · Databases: ${NO_CLUSTER_ATTRIBUTION} · Users: ${NO_CLUSTER_ATTRIBUTION}`,
      );
    });

    it("says there is nothing to search when every section indexed zero rows", async () => {
      // The other empty state: not one cluster, but nothing at all. The search
      // fixture always has rows in every section, so this needs the http arm —
      // one body whose four sections are each an empty envelope (the extra
      // `pgStatStatements` key is what the queries section requires on top of
      // R8.4's envelope). A cluster is selected so all four can be *indexed*:
      // zero rows with `state: "indexed"` is a fact the case above cannot state for
      // two of them, since the fleet page has no cluster to attribute them to.
      stubFetch(200, {
        query: "",
        clusters: { data: [], meta: EMPTY_META },
        databases: { data: [], meta: EMPTY_META },
        users: { data: [], meta: EMPTY_META },
        queries: { data: [], meta: EMPTY_META, pgStatStatements: [] },
      });
      renderPalette({ cfg: HTTP_CFG, cluster: CLUSTER });
      await open();
      expect(screen.queryAllByRole("option")).toEqual([]);
      expect(screen.getByRole("listbox").textContent).toBe("Nothing to search yet");
      expect(footerText()).toBe("Indexed: 0 Clusters · 0 Databases · 0 Users · 0 Queries");
    });
  });

  describe("keyboard selection", () => {
    it("wires the combobox to the listbox and to the selected option", async () => {
      renderPalette();
      await open();
      await type("gateway");
      const listbox = screen.getByRole("listbox");
      const selected = rows().find((row) => row.selected);
      // The pair that cannot drift: `aria-controls` names the listbox that is
      // rendered, and `aria-activedescendant` names an option that is rendered.
      expect(field().getAttribute("aria-controls")).toBe(listbox.id);
      expect(field().getAttribute("aria-expanded")).toBe("true");
      expect(selected).toBeDefined();
      expect(field().getAttribute("aria-activedescendant")).toBe(selected?.id);
      expect(rows().filter((row) => row.selected)).toHaveLength(1);
    });

    it("moves the selection with ArrowDown and ArrowUp, wrapping at both ends", async () => {
      renderPalette();
      await open();
      await type("gateway");
      const ids = rows().map((row) => row.id);
      expect(field().getAttribute("aria-activedescendant")).toBe(ids[0]);

      fireEvent.keyDown(field(), { key: "ArrowDown" });
      expect(field().getAttribute("aria-activedescendant")).toBe(ids[1]);

      // One more ArrowUp from index 1 returns to index 0 …
      fireEvent.keyDown(field(), { key: "ArrowUp" });
      expect(field().getAttribute("aria-activedescendant")).toBe(ids[0]);

      // … and one more wraps to the last option, which is what makes ArrowUp a
      // reverse of ArrowDown instead of a key that stops.
      fireEvent.keyDown(field(), { key: "ArrowUp" });
      expect(field().getAttribute("aria-activedescendant")).toBe(ids[ids.length - 1]);
    });

    it("leaves the selection alone when there is nothing to select", async () => {
      // The negative: ArrowDown with no results must not invent an
      // `aria-activedescendant` pointing at an option that isn't there.
      renderPalette();
      await open();
      await type("zzzz");
      fireEvent.keyDown(field(), { key: "ArrowDown" });
      expect(field().getAttribute("aria-activedescendant")).toBeNull();
    });

    it("resets the selection when the query changes", async () => {
      renderPalette();
      await open();
      await type("gateway");
      fireEvent.keyDown(field(), { key: "ArrowDown" });
      const second = rows()[1]?.id;
      expect(field().getAttribute("aria-activedescendant")).toBe(second);
      await type("select");
      // A narrower word: two rows, both SQL, and the highlight is back on the
      // first rather than pointing at a row that is no longer there.
      expect(rows().map((row) => row.kind)).toEqual(["query", "query"]);
      expect(field().getAttribute("aria-activedescendant")).toBe(rows()[0]?.id);
    });

    it("opens the selected result on Enter and closes", async () => {
      const view = renderPalette();
      await open();
      await type("rev");
      const first = rows()[0];
      fireEvent.keyDown(field(), { key: "Enter" });
      // The router contract: choosing a result is a patch of that entry's target
      // — nothing else happens, and the palette gets out of the way. The word
      // reaches the cluster by name rather than through a database it owns, so
      // the first row is the cluster's and the patch is the cluster page.
      expect(view.patches).toEqual([{ page: "cluster", cluster: "ai-api-gateway/rev-proxy-pg", row: null }]);
      expect(screen.queryByRole("dialog")).toBeNull();
      expect(first?.selected).toBe(true);
    });

    it("does nothing on Enter when there is no selection", async () => {
      const view = renderPalette();
      await open();
      await type("zzzz");
      fireEvent.keyDown(field(), { key: "Enter" });
      expect(view.patches).toEqual([]);
      // Still open — an Enter that selects nothing must not close the palette.
      expect(screen.getByRole("dialog")).toBeTruthy();
    });

    it("selects a row on click", async () => {
      const view = renderPalette();
      await open();
      await type("gateway");
      // The second row is the user named `gateway`, not the database of the same
      // name: the two share a title, a subtitle and a cluster, and only the
      // page in the patch tells them apart.
      const target = screen.getAllByRole("option")[1];
      if (target === undefined) throw new Error("no option to click");
      fireEvent.click(target);
      expect(view.patches).toEqual([{ page: "users", cluster: CLUSTER, row: null }]);
      expect(screen.queryByRole("dialog")).toBeNull();
    });
  });

  describe("the footer", () => {
    it("accounts for the index it built", async () => {
      renderPalette();
      await open();
      // R10.22's rule, rendered: the counts are what the route returned — one
      // cluster, one database, one user and two fingerprints — and `meta.total`
      // appears only where a page was truncated (below).
      expect(footerText()).toBe("Indexed: 1 Clusters · 1 Databases · 1 Users · 2 Queries");
    });

    it("shows a truncated page as a fraction, never as its total", async () => {
      // The route answers with two of four clusters — the search route has no
      // named `?fixture=` states to read, so the body borrows the truncated-
      // partial envelope the palette used to be pointed at by name. The row count
      // the palette prints is 2; the 4 is the denominator of "2 of 4", which is
      // the only place R8.10's `meta.total` is allowed to appear.
      stubFetch(200, {
        query: "",
        clusters: {
          data: FIXTURE_TRUNCATED_PARTIAL.clusters,
          meta: FIXTURE_TRUNCATED_PARTIAL.meta,
        },
        databases: { data: [], meta: EMPTY_META },
        users: { data: [], meta: EMPTY_META },
        queries: { data: [], meta: EMPTY_META, pgStatStatements: [] },
      });
      renderPalette({ cfg: HTTP_CFG, cluster: CLUSTER });
      await open();
      expect(footerText()).toBe("Indexed: 2 of 4 Clusters · 0 Databases · 0 Users · 0 Queries");
    });

    it("names the key it was opened with", async () => {
      renderPalette();
      await open();
      expect(document.querySelector(".palette-keys")?.textContent).toBe("↑↓↵ openesc close");
    });
  });

  describe("optionId", () => {
    it("is the one function the row and the attribute share", () => {
      // `SearchEntry.id` carries `:` and `/`; the option id folds them to `-` so
      // the same name is a valid id and a valid selector. Asserted directly
      // because the component uses it twice (the option, the attribute) and a
      // divergence between those two is invisible to every other assertion here.
      const entry: SearchEntry = {
        kind: "cluster",
        id: "cluster:cookbook/cookbook-pg",
        title: "cookbook-pg",
        subtitle: "cookbook",
        target: { page: "cluster", cluster: "cookbook/cookbook-pg", row: null },
        haystack: "cookbook cookbook-pg",
      };
      expect(optionId(entry)).toBe("palette-option-cluster-cookbook-cookbook-pg");
    });
  });
});
