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
 * The states are asserted as rendered strings, not as class names: "No matches
 * for “zzzz”" quoting the actual query, and the error state naming which sources
 * failed. An empty result set and a broken index render different sentences, and
 * only the string tells them apart.
 */

import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import type { ClientConfig } from "../api/client";
import type { SearchEntry, SearchTarget } from "../lib/search";
import { CommandPalette, isPaletteKey, optionId, type CommandPaletteProps } from "./CommandPalette";

const FLEET_CFG: ClientConfig = { source: "fixture", apiBase: "", fixture: "fleet", delayMs: 0 };
const CLUSTER = "open-webui/open-webui-pg";
const HTTP_CFG: ClientConfig = { source: "http", apiBase: "http://api.test", fixture: "fleet", delayMs: 0 };

/** The fixture row the "cook" query finds, as the row that renders it. */
const COOKBOOK_FP = "598d96801cda150e453b14e4da9a86cf41b5b30572e9adc99c52448941620ca8";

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
 *  `delay()` is a `setTimeout` even at `delayMs: 0` (client.ts:193), and
 *  `collectCorpus` runs four of them through `Promise.all`. `await act(...)`
 *  flushes the render but not that timer, so a test that reads the list on the
 *  next line sees the dialog without its rows and fails with "unable to find
 *  role option" — a flake that reads exactly like the feature being missing.
 *  Waiting on the footer is the check that the corpus settled: it renders only
 *  from `corpus`, so a non-empty one means the fetch resolved and was rendered.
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

/** Type a query into the field (a controlled input, so via `change`). */
function type(value: string): void {
  fireEvent.change(field(), { target: { value } });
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
      type("cook");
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
      // fleet fixture and a cluster selected, the first eight clusters, six
      // databases, five users and seven queries are all reachable by arrow keys.
      renderPalette();
      await open();
      const kinds = rows().reduce<Record<string, number>>((acc, row) => {
        acc[row.kind] = (acc[row.kind] ?? 0) + 1;
        return acc;
      }, {});
      expect(kinds).toEqual({ cluster: 4, database: 6, user: 5, query: 7 });
    });

    it("filters to the matching entries, with the fields each row renders", async () => {
      renderPalette();
      await open();
      type("cook");
      // One assertion over the whole result set: which entries matched, in what
      // order, and what each row shows. The database/user pair sharing the name
      // `cookbook` with the cluster is the id-collision case, and the SQL row is
      // the one whose title is the statement rather than an identifier.
      expect(rows()).toEqual([
        {
          id: "palette-option-cluster-cookbook-cookbook-pg",
          kind: "cluster",
          title: "cookbook-pg",
          subtitle: "cookbook",
          selected: true,
        },
        {
          id: "palette-option-database-open-webui-open-webui-pg-cookbook",
          kind: "database",
          title: "cookbook",
          subtitle: CLUSTER,
          selected: false,
        },
        {
          id: "palette-option-user-open-webui-open-webui-pg-cookbook",
          kind: "user",
          title: "cookbook",
          subtitle: CLUSTER,
          selected: false,
        },
        {
          id: `palette-option-query-cookbook-cookbook-pg-${COOKBOOK_FP}`,
          kind: "query",
          title: "SELECT recipe_id, count(*) FROM ratings GROUP BY recipe_id HAVING count(*) > $1",
          subtitle: "cookbook/cookbook-pg · cookbook",
          selected: false,
        },
      ]);
    });

    it("says there are no matches, quoting the query, and renders no options", async () => {
      // The no-results case, and the string is the one that distinguishes it from
      // the error state and from the empty state. Quoting the query is what makes
      // a test of the wrong query fail.
      renderPalette();
      await open();
      type("zzzz");
      expect(screen.queryAllByRole("option")).toEqual([]);
      expect(screen.getByRole("listbox").textContent).toBe("No matches for “zzzz”");
    });

    it("names the failed sources when the index could not be built", async () => {
      // Every route 503s. The palette must render the error state — naming the
      // sources and their codes — and not the "no matches" string, which is the
      // `?? []` defect in UI form: an index that could not be built is not an
      // index with nothing in it.
      stubFetch(503, { error: { code: "Unavailable", message: "prometheus is not reachable" } });
      renderPalette({ cfg: HTTP_CFG, cluster: null });
      await open();
      expect(screen.queryAllByRole("option")).toEqual([]);
      expect(screen.getByRole("listbox").textContent).toBe(
        "Search index unavailable (Clusters: Unavailable, Queries: Unavailable)",
      );
    });

    it("renders an empty fleet as empty, not as broken", async () => {
      // `?fixture=empty`: zero clusters. The report still says `indexed`, so the
      // palette draws the seven queries the other route did return and says
      // nothing about emptiness — and, crucially, does not fall back to the
      // error string, which is where a `raw.clusters ?? []` regression would
      // hide: it would render the same zero cluster rows and label the index
      // unavailable.
      renderPalette({ cfg: { ...FLEET_CFG, fixture: "empty" }, cluster: null });
      await open();
      expect(rows().map((row) => row.kind)).toEqual(Array(7).fill("query"));
      expect(document.querySelector(".palette-state")).toBeNull();
      expect(footerText()).toBe(
        "Indexed: 0 Clusters · 7 Queries · Databases: select a cluster — this route answers per cluster · Users: select a cluster — this route answers per cluster",
      );
    });

    it("says there is nothing to search when every route indexed zero rows", async () => {
      // The other empty state: not one cluster, but nothing at all. The fleet
      // fixture always has seven queries, so this needs the http arm — one empty
      // envelope answers all four routes (the extra `pgStatStatements` key is
      // what the queries route requires on top of R8.4's envelope).
      stubFetch(200, { data: [], meta: { total: 0, truncated: false, generatedAt: "2026-11-20T09:12:00Z" }, pgStatStatements: [] });
      renderPalette({ cfg: HTTP_CFG, cluster: null });
      await open();
      expect(screen.queryAllByRole("option")).toEqual([]);
      expect(screen.getByRole("listbox").textContent).toBe("Nothing to search yet");
      expect(footerText()).toBe(
        "Indexed: 0 Clusters · 0 Queries · Databases: select a cluster — this route answers per cluster · Users: select a cluster — this route answers per cluster",
      );
    });
  });

  describe("keyboard selection", () => {
    it("wires the combobox to the listbox and to the selected option", async () => {
      renderPalette();
      await open();
      type("cook");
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
      type("cook");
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
      expect(field().getAttribute("aria-activedescendant")).toBe(ids[3]);
    });

    it("leaves the selection alone when there is nothing to select", async () => {
      // The negative: ArrowDown with no results must not invent an
      // `aria-activedescendant` pointing at an option that isn't there.
      renderPalette();
      await open();
      type("zzzz");
      fireEvent.keyDown(field(), { key: "ArrowDown" });
      expect(field().getAttribute("aria-activedescendant")).toBeNull();
    });

    it("resets the selection when the query changes", async () => {
      renderPalette();
      await open();
      type("cook");
      fireEvent.keyDown(field(), { key: "ArrowDown" });
      const second = rows()[1]?.id;
      expect(field().getAttribute("aria-activedescendant")).toBe(second);
      type("cookbook");
      // The new query matches fewer rows; the highlight returns to the first
      // rather than pointing at a row that no longer exists.
      expect(field().getAttribute("aria-activedescendant")).toBe(rows()[0]?.id);
    });

    it("opens the selected result on Enter and closes", async () => {
      const view = renderPalette();
      await open();
      type("cook");
      const first = rows()[0];
      fireEvent.keyDown(field(), { key: "Enter" });
      // The router contract: choosing a result is a patch of that entry's target
      // — nothing else happens, and the palette gets out of the way.
      expect(view.patches).toEqual([{ page: "cluster", cluster: "cookbook/cookbook-pg", row: null }]);
      expect(screen.queryByRole("dialog")).toBeNull();
      expect(first?.selected).toBe(true);
    });

    it("does nothing on Enter when there is no selection", async () => {
      const view = renderPalette();
      await open();
      type("zzzz");
      fireEvent.keyDown(field(), { key: "Enter" });
      expect(view.patches).toEqual([]);
      // Still open — an Enter that selects nothing must not close the palette.
      expect(screen.getByRole("dialog")).toBeTruthy();
    });

    it("selects a row on click", async () => {
      const view = renderPalette();
      await open();
      type("cook");
      const target = screen.getAllByRole("option")[1];
      if (target === undefined) throw new Error("no option to click");
      fireEvent.click(target);
      expect(view.patches).toEqual([{ page: "databases", cluster: CLUSTER, row: null }]);
      expect(screen.queryByRole("dialog")).toBeNull();
    });
  });

  describe("the footer", () => {
    it("accounts for the index it built", async () => {
      renderPalette();
      await open();
      // R10.22's rule, rendered: the counts are what the routes returned, and
      // `meta.total` appears only where a page was truncated (below).
      expect(footerText()).toBe("Indexed: 4 Clusters · 6 Databases · 5 Users · 7 Queries");
    });

    it("shows a truncated page as a fraction, never as its total", async () => {
      // `?fixture=truncated-partial` serves 2 of 4 clusters. The row count the
      // palette prints is 2; the 4 is the denominator of "2 of 4", which is the
      // only place R8.10's `meta.total` is allowed to appear.
      renderPalette({ cfg: { ...FLEET_CFG, fixture: "truncated-partial" }, cluster: null });
      await open();
      expect(footerText()).toBe(
        "Indexed: 2 of 4 Clusters · 7 Queries · Databases: select a cluster — this route answers per cluster · Users: select a cluster — this route answers per cluster",
      );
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
