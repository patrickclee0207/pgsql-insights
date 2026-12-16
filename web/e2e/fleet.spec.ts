/* R16.7 — the visual regression suite.
 *
 * One screenshot per R10.12 state that exists at this phase, each reached the
 * way the app itself reaches it: a URL. `?fixture=<name>` selects the named
 * payload (web/src/api/client.ts), so the suite never needs a live API and
 * every screenshot is reproducible — the fixture's `generatedAt` is a constant,
 * which is what stops the "Data as of" stamp from making every run differ.
 *
 * The interaction tests below the screenshots cover the half a picture cannot:
 * that a sort click rewrites the URL, that the back button undoes it, and that
 * the theme toggle writes the attribute the CSS keys off (R10.13).
 */

import { expect, test, type Page } from "@playwright/test";

// `import type` so this import is erased: a value import of `client.ts` would
// pull `fixtures.ts` into the spec's runtime, and `fixtures.ts`'s JSON imports
// carry no `with { type: "json" }` attribute, which Node's ESM loader (the
// runtime Playwright transpiles specs into) refuses. The type is what the
// SCREENS table needs; the payload itself is never called here.
import type { FixtureName } from "../src/api/client";
// The R16.8 contract file, imported rather than retyped — see the query-detail
// entry below. The attribute is what makes the same import work in Node and in
// Vite; `fixtures.ts:92` (`FIXTURE_QUERY_DETAIL`) is the app-side alias for it.
import apiQueryDetailJson from "../../testdata/api/query-detail.json" with { type: "json" };

/** One screenshot target: the name the baseline png is keyed on, and the URL
 *  that reaches it. */
interface Screen {
  readonly name: string;
  readonly url: string;
}

/** Build a screen URL so the `?fixture=` half is typed rather than typed out.
 *
 *  `fixture` is `FixtureName` (`web/src/api/client.ts:109` (`FixtureName`)) — the
 *  client's own union, the one `urlState.ts`'s `fixtureFlag` parses a URL into.
 *  Naming a fixture the API layer doesn't have used to be a string this file
 *  could get wrong in silence: the app falls back to a default payload, the
 *  screenshot matches the baseline it was cut from, and the test stays green
 *  while screenshotting a state it thinks it deleted. With the union imported —
 *  and `web/tsconfig.json` (`include`) covering this directory, which is what
 *  makes the import load-bearing rather than decorative, since Playwright
 *  transpiles specs with esbuild and typechecks nothing — a fixture name that
 *  is not in the contract is a `tsc` error.
 */
const screen = (name: string, path: string, fixture: FixtureName, extra = ""): Screen => ({
  name,
  url: `${path}?fixture=${fixture}${extra}`,
});

/** Every route `web/src/routes.ts` (`ROUTES`) has a component for, plus the
 *  R10.12 named states of the fleet route, plus one placeholder. Which routes
 *  have components is the route table's answer, so this list names routes and
 *  never restates a count (docs/agents.md §5 rule 10). */
const SCREENS: readonly Screen[] = [
  screen("fleet", "/", "fleet"),
  screen("empty", "/", "empty"),
  screen("partial", "/", "partial"),
  screen("unavailable", "/", "unavailable"),
  // `?delay=` holds the fetch open so the loading panel is on screen when the
  // screenshot is taken; without it the fixture resolves in 60ms and the
  // capture races it.
  screen("loading", "/", "fleet", "&delay=60000"),
  screen("detail", "/c/freeidp/freeidp-pg", "fleet"),
  // R10.6's page, screenshotted now that routes.ts mounts a component there.
  // The page reads a QueryResponse and takes its own fixture when the URL names
  // none, so `?fixture=fleet` here is for the shell's benefit — the nav and the
  // theme — not the page's.
  screen("queries", "/c/freeidp/freeidp-pg/queries", "fleet"),
  // R10.7's page. The fingerprint is the fixture's own, imported rather than
  // retyped: `web/src/api/client.ts:408` (`fetchQueryDetail`) answers every
  // fingerprint on the fixture arm with `FIXTURE_QUERY_DETAIL`, so a stale copy
  // of the string here would still render — the URL would name one query and the
  // page would show another, which is a screenshot of a state nobody asked for.
  // The cluster is the fixture's too (open-webui/open-webui-pg), because the
  // detail route's (namespace, cluster, fingerprint) triple is the key.
  screen(
    "query-detail",
    `/c/open-webui/open-webui-pg/queries/${apiQueryDetailJson.fingerprint}`,
    "fleet",
  ),
  // R10.8's active-queries page (Phase 6a) and R10.9's tag browser (Phase 5).
  // Both have components now, and both ignore their params on the fixture arm
  // (`web/src/api/client.ts:636` (`fetchActiveQueries`),
  // `web/src/api/client.ts:543` (`fetchTags`)), so the cluster here is the one
  // the rest of the suite uses rather than one the fixtures name.
  screen("active", "/c/freeidp/freeidp-pg/active", "fleet"),
  screen("tags", "/c/freeidp/freeidp-pg/tags", "fleet"),
  // R10.3's page set is fourteen pages; the ones with components render, the
  // rest render the placeholder, and R16.7 screenshots one placeholder so the
  // shell itself is covered — the nav's links and the card that names the phase.
  // Which routes are planned is `routes.ts`'s answer, so this file names a URL
  // rather than restating a count (docs/agents.md §5 rule 10); the URL has to be
  // a route still without a component, which is why it moved off `/queries`
  // when that page got one. routes.test.tsx renders every planned route;
  // screenshotting near-identical cards would grow the matrix, not the coverage.
  screen("planned", "/c/freeidp/freeidp-pg/databases", "fleet"),
];

/** Screenshot tolerance, measured not guessed. Two ubuntu CI runs of byte-identical
 *  `web/` (48711979139 vs 48714869017) differ 0.0189 on chromium and 0.0178 on webkit —
 *  cross-runner font rasterization, the class D10 records. 0.01 sat under that floor, so
 *  a screen passed on which runner drew it; 0.05 clears the ~2% spread with headroom and
 *  still catches a missing column or a wrong colour, which repaint whole regions, not 2%. */
const SHOT = { fullPage: true, maxDiffPixelRatio: 0.05 } as const;

/** Navigate to `url`, wait until the page has actually painted, then screenshot
 *  it to `<name>.png`.
 *
 *  The paint gate is the fix for the webkit flake, not decoration. `main` is
 *  visible the instant the HTML parses, and on webkit the linked stylesheet can
 *  still be applying when `toHaveScreenshot` fires -- the capture then shows
 *  the unstyled document: grayscale, and taller than the styled shell because
 *  nothing constrains it to the viewport. That is a different image from the
 *  styled baseline in colour and size at once, so the assertion fails on both
 *  axes. Chromium applies the sheet before first paint and never loses the
 *  race; webkit does, which is why only the webkit project ever flaked. The
 *  `length > 0` guard is not redundant -- `[].every()` is vacuously true, so an
 *  empty `styleSheets` (the `<link>` not yet parsed) must not pass the gate.
 */
const renderPage = async (page: Page, url: string, name: string): Promise<void> => {
  await page.goto(url);
  await expect(page.locator("main")).toBeVisible();
  await page.waitForFunction(() =>
    document.styleSheets.length > 0 &&
    [...document.styleSheets].every((s) => {
      try {
        return s.cssRules.length > 0;
      } catch {
        return false;
      }
    }),
  );
  await expect(page).toHaveScreenshot(`${name}.png`, SHOT);
};

for (const entry of SCREENS) {
  test(`renders the ${entry.name} state`, async ({ page }) => {
    await renderPage(page, entry.url, `fleet-${entry.name}`);
  });
}

test("renders the fleet in dark mode (R10.13)", async ({ page }) => {
  // The media-query path, not the [data-theme] path: this is the theme a user
  // with a dark OS gets without touching the toggle, and it is the half of
  // R10.13 that a light-only screenshot cannot prove.
  await page.emulateMedia({ colorScheme: "dark" });
  await renderPage(page, "/?fixture=fleet", "fleet-dark");
});

test.describe("interactions", () => {
  test("a sort click rewrites the URL and reorders the rows", async ({ page }) => {
    await page.goto("/?fixture=fleet");
    // Default sort is health/descending, which puts the down cluster first.
    await expect(page.locator("table.data tbody tr").first()).toContainText("freeidp-pg");

    await page.getByRole("button", { name: "Cluster", exact: true }).click();
    await expect(page).toHaveURL(/\/\?sort=name&dir=asc&fixture=fleet/);
    // Alphabetical, not health-ordered: cookbook-pg now leads instead of the
    // down cluster freeidp-pg.
    await expect(page.locator("table.data tbody tr").first()).toContainText("cookbook-pg");
    // The fixture selection survives the navigation.
    await expect(page).toHaveURL(/fixture=fleet/);
  });

  test("the back button restores the previous view (R10.16)", async ({ page }) => {
    await page.goto("/?fixture=fleet");
    await page.getByRole("button", { name: "Cluster", exact: true }).click();
    await expect(page).toHaveURL(/sort=name/);
    await page.goBack();
    await expect(page).toHaveURL(/\/\?fixture=fleet$/);
    await expect(page.locator("th[aria-sort]")).toHaveText(/Health/);
  });

  test("the theme toggle writes the attribute the CSS keys off (R10.13)", async ({ page }) => {
    await page.goto("/?fixture=fleet");
    await expect(page.locator("html")).not.toHaveAttribute("data-theme");
    await page.getByRole("radio", { name: "Dark" }).click();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    await page.getByRole("radio", { name: "System" }).click();
    await expect(page.locator("html")).not.toHaveAttribute("data-theme");
  });

  test("a row link opens that cluster's detail page", async ({ page }) => {
    await page.goto("/?fixture=fleet");
    await page.getByRole("link", { name: /cookbook-pg/ }).click();
    await expect(page).toHaveURL(/\/c\/cookbook\/cookbook-pg/);
    await expect(page.getByRole("heading", { level: 1, name: /cookbook-pg/ })).toBeVisible();
  });

  test("the nav reaches the R10.3 routes from a cluster page", async ({ page }) => {
    await page.goto("/c/freeidp/freeidp-pg?fixture=fleet");
    const nav = page.getByRole("navigation", { name: "Primary" });
    // The nav is the route table rendered, so the current page is marked…
    await expect(nav.getByRole("link", { name: "Cluster Overview", exact: true })).toHaveAttribute(
      "aria-current",
      "page",
    );
    // …and any other route is one click away, planned or not.
    await nav.getByRole("link", { name: "Wait Events", exact: true }).click();
    await expect(page).toHaveURL(/\/c\/freeidp\/freeidp-pg\/wait-events\?fixture=fleet$/);
    await expect(page.getByRole("heading", { level: 1, name: "Wait Events" })).toBeVisible();
    // Back to the fleet: the route changes, the cluster selection clears, and
    // the `?fixture=` flag still rides along so the data source doesn't switch.
    await nav.getByRole("link", { name: "Fleet", exact: true }).click();
    await expect(page).toHaveURL(/\/\?fixture=fleet$/);
  });

  test("the health chart's legend table matches the bar (R10.23's non-colour channel)", async ({ page }) => {
    await page.goto("/?fixture=fleet");
    const legend = page.locator("table.legend-table");
    await expect(legend.getByRole("row").nth(1)).toContainText("Healthy");
    await expect(legend.getByRole("row").nth(1)).toContainText("3");
    await expect(legend.getByRole("row").nth(3)).toContainText("Down");
    await expect(legend.getByRole("row").nth(3)).toContainText("1");
  });

  // An interaction test and not a screenshot, on purpose. The closed palette
  // renders `null`, so R10.17 costs the 24 baselines not one pixel; an *open*
  // palette would need a 25th, and a 25th can only be cut by a commit that
  // launches a browser and re-cuts the other 24 alongside it — so it ships with
  // the trigger-button follow-up that `CommandPalette.tsx` already scopes.
  // Everything the screenshot would prove about the open palette — that it draws,
  // that it focuses, that its rows are the payload's — is asserted here instead,
  // and the rest is `CommandPalette.test.tsx`'s.
  test("⌘K / Ctrl+K opens the palette and choosing a result navigates (R10.17)", async ({ page }) => {
    // A cluster page and not the fleet, and the difference is the test's subject:
    // the databases and users rows name no cluster of their own, so
    // `collectCorpus` attributes them only when there is a cluster selected to
    // attribute them to. On `/?fixture=fleet` the palette indexes two of the
    // requirement's four classes; here it indexes all four.
    await page.goto("/c/ai-api-gateway/rev-proxy-pg?fixture=fleet");
    await expect(page.locator("main")).toBeVisible();
    const dialog = page.getByRole("dialog", { name: "Search" });
    await expect(dialog).toHaveCount(0);

    // The negative first, because it is the one the two keyboard layers need:
    // a bare `k` belongs to R10.25's row movement, so it must not open anything.
    await page.keyboard.press("k");
    await expect(dialog).toHaveCount(0);

    // Playwright's `Control+k` carries `key: "k", ctrlKey: true` — the chord
    // `isPaletteKey` accepts on every platform but macOS. (The browser's own
    // Ctrl+K is what `event.preventDefault()` in the handler exists to suppress;
    // a real browser is the only place that claim can be tested at all.)
    await page.keyboard.press("Control+k");
    await expect(dialog).toBeVisible();
    // A palette opened by the keyboard is used by the keyboard: the caret has to
    // be in the field on the keystroke that opened it, not behind the scrim.
    await expect(page.locator(".palette-input")).toBeFocused();

    // R10.17's four classes as one list. The search fixture answers with the
    // `ai-api-gateway/rev-proxy-pg` cluster, its `gateway` database and user,
    // and the two fingerprints of that cluster — five rows, two of them queries.
    await expect(dialog.getByRole("option")).toHaveCount(5);
    for (const [kind, count] of [["cluster", 1], ["database", 1], ["user", 1], ["query", 2]] as const) {
      await expect(dialog.locator(`.palette-row[data-kind="${kind}"]`)).toHaveCount(count);
    }

    // The debounce is what makes this count move at all. The caret's word and the
    // term the index answers for are two pieces of state, and this is the half a
    // user feels: one word in, five rows out, then one — and the one that is left
    // answers the term the server matched rather than the string in the field.
    await page.locator(".palette-input").fill("pg_catalog");
    await expect(dialog.getByRole("option")).toHaveCount(1);
    await expect(dialog.getByRole("option")).toContainText("pg_stat_activity");

    await page.keyboard.press("Enter");
    // Choosing a result is a router patch, so the URL is the proof: the query the
    // row named, on the cluster it belongs to, with the fixture flag intact. The
    // fingerprint half is a shape and not a string typed here, for the reason
    // `apiQueryDetailJson` is imported at the top of the file — the query-detail
    // page answers every fingerprint on the fixture arm, so a copy that had gone
    // stale would still render, and the URL would name a query the page never
    // showed.
    await expect(page).toHaveURL(/\/c\/ai-api-gateway\/rev-proxy-pg\/queries\/[0-9a-f]{64}\?fixture=fleet$/);
    await expect(dialog).toHaveCount(0);
  });
});
