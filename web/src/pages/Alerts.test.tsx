/* R10.26's alerts surface — the page whose states belong to its *rows*, and the
 * page whose fixture is built rather than written.
 *
 * `./ClientAddresses.test.tsx` is the structural precedent and this file copies
 * its layout — table, cells, header, R10.12 states, no-cluster frame, params,
 * fetch envelope — for the reason `web/src/pages/Poolers.test.tsx:11-16` gives: the contract
 * each suite states is the same one, and a fifth spelling of it is a fifth place
 * for the rules to drift.
 *
 * What is this file's alone comes from R10.26's wording
 * (`requirements.md:223`: "firing and pending alerts for a cluster,
 * each with its `runbook_url` linked") and from the one thing that wording
 * forces. Every other page's R10.12 states describe a *fetch*; here they describe
 * a *rule*, and there are sixteen of them on screen at once. So the state matrix
 * here is per-row (`./Alerts.tsx:278`'s `AlertView`) and the suite asserts all
 * four values a row can take — firing, pending, inactive, unavailable — from one
 * fixture, because a fixture that carried only firing rows would leave the
 * `for:` comparison, the empty-result arm and the null-result arm each untested
 * while the suite still went green. `../api/fixtures.ts:458-463` is the table
 * that pins them; this file is the check that the page reads it the same way.
 *
 * Rendered directly, not through `<App>`, for the reason
 * `./ClientAddresses.test.tsx:26-29` gives.
 */

import { act, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { ClientConfig, MetricsQueryParams } from "../api/client";
import { FIXTURE_ALERT_METRICS } from "../api/fixtures";
import type { PromQLQueryResponse } from "../api/types";
import type { AlertState } from "../components/StatusGlyph";
import { StatePanel } from "../components/StatePanel";
import { buildPath } from "../routes";
import { DEFAULT_STATE, type UrlState } from "../state/urlState";
import { formatDurationMs, formatTimestamp, NULL_VALUE } from "../lib/format";
import {
  ALERT_COLUMNS,
  ALERT_RULES,
  ALERTS_COPY,
  AlertTable,
  AlertsPage,
  FIXTURE_ALERT_NOW,
  FIXTURE_ALERTS,
  alertQueryFor,
  alertViewFor,
  buildAlerts,
  deriveAlertState,
  deriveAlertsPanelState,
  useAlertsFetch,
  type AlertRule,
  type AlertsPageProps,
  type AlertsResponse,
} from "./Alerts";

const CFG: ClientConfig = { source: "fixture", apiBase: "", fixture: "fleet", delayMs: 0 };
const HTTP: ClientConfig = { source: "http", apiBase: "", fixture: "fleet", delayMs: 0 };
const CLUSTER_ID = "ai-api-gateway/rev-proxy-pg";

/** The unstubbed fetch, so the http-arm suite can put it back. */
const realFetch = globalThis.fetch;

/** The URL this page is mounted from: `web/src/routes.ts:356`'s `/c/:ns/:name/alerts`. */
const URL_STATE: UrlState = { ...DEFAULT_STATE, page: "alerts", cluster: CLUSTER_ID };

/** The instant the fixture's answers are judged at — `FIXTURE_GENERATED_AT`,
 *  2026-11-20T09:12:00Z, epoch 1795194720. Every derivation test uses it so the
 *  firing/pending split is arithmetic, not a clock reading. */
const NOW = FIXTURE_ALERT_NOW;
// Derived, not remembered: `Alerts.tsx:341`'s own `Math.floor(Date.parse(now) /
// 1000)`. A literal here is how the fixture's eight-hour epoch bug survived a
// green suite — the test and the fixture agreed on a number that was not the
// instant either of them claimed to use.
const NOW_EPOCH = Math.floor(Date.parse(NOW) / 1000);

function renderPage(overrides: Partial<AlertsPageProps> = {}) {
  const onPatch = vi.fn();
  const props: AlertsPageProps = { state: URL_STATE, onPatch, cfg: CFG, ...overrides };
  return { ...render(<AlertsPage {...props} />), onPatch };
}

/** A fixture payload of the caller's own rows, so a test about one row does not
 *  also change the rule set. */
function responseWith(alerts: AlertsResponse["alerts"]): AlertsResponse {
  return { alerts };
}

/* ── 1. the table R10.26 describes ─────────────────────────────────────────── */

describe("AlertTable — the columns and the rows", () => {
  it("renders the seven columns in the requirement's order of interest", () => {
    const { container } = render(<AlertTable alerts={FIXTURE_ALERTS.alerts} cursor={null} />);
    const table = container.querySelector('[data-testid="alerts-table"]');
    expect(table).not.toBeNull();
    expect([...(table?.querySelectorAll("thead th") ?? [])].map((th) => th.textContent)).toEqual([
      ...ALERT_COLUMNS,
    ]);
    // The list is exported because R10.26's sentence names five of the seven
    // outright (rule, state, severity, `for`, `runbook_url`) and the other two —
    // the value and the instant — are what makes the first two checkable. A
    // column added here without being named, or dropped from there, fails above.
    expect(ALERT_COLUMNS).toContain("Runbook");
    expect(ALERT_COLUMNS).toContain("Severity");
    // Every header is a scoped `<th>`: a `<div>` grid has no header cells to
    // scope, which is why the table is a table.
    expect(
      [...(table?.querySelectorAll("thead th") ?? [])].every((th) => th.getAttribute("scope") === "col"),
    ).toBe(true);
  });

  it("renders one row per rule, in the rule set's order", () => {
    const { container } = render(<AlertTable alerts={FIXTURE_ALERTS.alerts} cursor={null} />);
    const rows = [...container.querySelectorAll("tr[data-alert-row]")].map((tr) =>
      tr.getAttribute("data-alert-row"),
    );
    expect(rows).toEqual(ALERT_RULES.map((rule) => rule.name));
    expect(rows).toHaveLength(16);
  });

  it("marks every row as a keyboard row", () => {
    // R10.25's row track: the page hands `useKeyboardShortcuts` the rule list,
    // and `data-shortcut-row` is the attribute the hook's cursor is matched
    // against. A row that renders without it is a row the arrow keys skip.
    const { container } = render(<AlertTable alerts={FIXTURE_ALERTS.alerts} cursor={null} />);
    const rows = [...container.querySelectorAll("tr[data-shortcut-row]")];
    expect(rows).toHaveLength(ALERT_RULES.length);
    expect(rows.every((tr) => tr.getAttribute("aria-selected") === null)).toBe(true);
  });

  it("marks the row the cursor is on", () => {
    const first = FIXTURE_ALERTS.alerts[0]!;
    const { container } = render(
      <AlertTable alerts={FIXTURE_ALERTS.alerts} cursor={first.rule} />,
    );
    const selected = [...container.querySelectorAll('tr[aria-selected="true"]')];
    expect(selected).toHaveLength(1);
    expect(selected[0]?.getAttribute("data-alert-row")).toBe(first.rule);
  });

  it("gives the table an accessible caption", () => {
    const { container } = render(<AlertTable alerts={FIXTURE_ALERTS.alerts} cursor={null} />);
    expect(container.querySelector("caption")?.textContent).toContain("R9.11's alert rules");
  });
});

/* ── 2. the four states a row can have ─────────────────────────────────────── */

describe("AlertTable — R10.26's four row states", () => {
  /** One row per state, taken from the fixture so the cells are the fixture's
   *  own values rather than values this test invented. */
  const FIRING = FIXTURE_ALERTS.alerts.find((a) => a.state === "firing")!;
  const PENDING = FIXTURE_ALERTS.alerts.find((a) => a.state === "pending")!;
  const INACTIVE = FIXTURE_ALERTS.alerts.find((a) => a.state === "inactive")!;
  const UNAVAILABLE = FIXTURE_ALERTS.alerts.find((a) => a.state === "unavailable")!;

  it("has a fixture row for each of the four states", () => {
    // The assertion is on the fixture, and it comes first because the four tests
    // below are each only as good as the row they read. R10.12's states are a
    // property of a row here and not of a fetch, so a fixture with only firing
    // rows would leave three of the four arms unexercised while the suite still
    // passed — the failure the charter records for the banner test, in table form.
    const states = new Set(FIXTURE_ALERTS.alerts.map((a) => a.state));
    expect([...states].sort()).toEqual(["firing", "inactive", "pending", "unavailable"]);
    expect(FIXTURE_ALERTS.alerts).toHaveLength(ALERT_RULES.length);
  });

  it.each([
    ["firing", FIRING],
    ["pending", PENDING],
    ["inactive", INACTIVE],
    ["unavailable", UNAVAILABLE],
  ] as const)("renders a %s row with glyph and label", (_name, alert) => {
    const { container } = render(<AlertTable alerts={[alert]} cursor={null} />);
    const row = container.querySelector(`tr[data-alert-row="${alert.rule}"]`);
    expect(row).not.toBeNull();
    // R10.23's non-colour rule, applied per row: the chip carries the shape and
    // the word, so a row is never identified by hue alone.
    const chip = row?.querySelector('[data-alert-state]');
    expect(chip?.getAttribute("data-alert-state")).toBe(alert.state);
    expect(chip?.querySelector("svg")).not.toBeNull();
    expect(chip?.textContent).toBe(
      { firing: "Firing", pending: "Pending", inactive: "Inactive", unavailable: "No answer" }[
        alert.state as AlertState
      ],
    );
  });

  it("links every row's runbook to the rule's own URL", () => {
    // R10.26 names the link outright, so the cell is an `<a>` whose `href` is
    // `AlertRule.runbookUrl` verbatim — never a URL built from the rule name.
    const { container } = render(<AlertTable alerts={FIXTURE_ALERTS.alerts} cursor={null} />);
    for (const rule of ALERT_RULES) {
      const row = container.querySelector(`tr[data-alert-row="${rule.name}"]`);
      const link = row?.querySelector("a");
      expect(link?.getAttribute("href"), rule.name).toBe(rule.runbookUrl);
    }
    // The reason a name-derived URL would be wrong: two of the sixteen rules
    // share one runbook, so `…/pgsi-api-latency-high.md` — the URL a name
    // derivation produces — is not the one the chart publishes for that rule.
    const critical = ALERT_RULES.find((r) => r.name === "PGSIAPILatencyCritical")!;
    const high = ALERT_RULES.find((r) => r.name === "PGSIAPILatencyHigh")!;
    expect(high.runbookUrl).toBe(critical.runbookUrl);
    expect(high.runbookUrl).not.toBe(
      "https://github.com/syst-m/pgsql-insights/blob/main/docs/runbooks/pgsi-api-latency-high.md",
    );
  });

  it("renders the `For` cell from the rule's own seconds, not from the sample", () => {
    // `for` is the rule's threshold and `activeAt` is the sample's instant; a
    // cell that showed the second as the first would make every rule look like it
    // had been firing for exactly its own `for`.
    const { container } = render(<AlertTable alerts={[FIRING]} cursor={null} />);
    const cells = [...container.querySelectorAll("tr[data-alert-row] td")];
    expect(cells[3]?.textContent).toBe(formatDurationMs(FIRING.forSeconds * 1000));
    expect(cells[3]?.getAttribute("class")).toBe("num");
  });

  it("shows the sample's value and instant for the states that have one", () => {
    const { container } = render(<AlertTable alerts={[FIRING]} cursor={null} />);
    const cells = [...container.querySelectorAll("tr[data-alert-row] td")];
    // The value is Prometheus's own string, unformatted: sixteen rules in
    // sixteen units do not have a shared formatter, and `formatNumber` applied to
    // a ratio of 0.62 is how a ratio becomes a count.
    expect(cells[4]?.textContent).toBe(FIRING.value);
    expect(cells[4]?.getAttribute("class")).toBe("num");
    expect(cells[5]?.textContent).toBe(formatTimestamp(FIRING.activeAt!));
    // R10.21's rule: the visible string is local-zone, the `title` carries the
    // UTC instant it was derived from.
    expect(cells[5]?.getAttribute("title")).toBe(`${FIRING.activeAt} UTC`);
  });

  it("shows the em-dash for the states with no sample", () => {
    // `inactive` and `unavailable` differ in *why* there is no value — the query
    // matched nothing versus the query did not answer — and the two cells say so
    // in the `State` column while both leave value and instant blank. A blank
    // rendered as `0` would make an inactive rule look like a healthy reading.
    const { container } = render(<AlertTable alerts={[INACTIVE, UNAVAILABLE]} cursor={null} />);
    for (const alert of [INACTIVE, UNAVAILABLE]) {
      const cells = [
        ...container.querySelectorAll(`tr[data-alert-row="${alert.rule}"] td`),
      ];
      expect(cells[4]?.textContent, alert.rule).toBe(NULL_VALUE);
      expect(cells[5]?.textContent, alert.rule).toBe(NULL_VALUE);
      expect(cells[5]?.getAttribute("title"), alert.rule).toBeNull();
    }
  });
});

/* ── 3. the derivation ─────────────────────────────────────────────────────── */

describe("deriveAlertState / alertViewFor", () => {
  const RULE: AlertRule = {
    name: "TestRule",
    group: "pgsi.warning",
    severity: "warning",
    forSeconds: 300,
    expr: "up == 0",
    runbookUrl: "https://example.invalid/runbooks/test-rule.md",
  };

  /** A vector answer whose sample is at `at` with `value`. */
  const vector = (at: number, value: string): PromQLQueryResponse => ({
    promqlResult: { resultType: "vector", result: [{ metric: {}, value: [at, value] }] },
  });

  it("fires when the sample is exactly `for` old", () => {
    // The boundary is `held >= for`, and the fixture's own firing rows sit on it
    // (`../api/fixtures.ts:471-476`), so the comparison is tested at the value
    // where `>` and `>=` disagree rather than only far from it.
    expect(deriveAlertState(RULE, vector(NOW_EPOCH - 300, "1"), NOW)).toBe("firing");
  });

  it("is pending one second short of `for`", () => {
    expect(deriveAlertState(RULE, vector(NOW_EPOCH - 299, "1"), NOW)).toBe("pending");
    expect(deriveAlertState(RULE, vector(NOW_EPOCH, "1"), NOW)).toBe("pending");
  });

  it("is unavailable when there is no answer, and inactive when the answer is empty", () => {
    // The two absences are different values in `sampleOf` (`Alerts.tsx:311`)
    // because they mean different things: `promqlResult: null` is "not an
    // answer", `result: []` is "the query ran and matched nothing". Collapsing
    // them is how an unavailable rule ends up looking like an inactive one.
    expect(deriveAlertState(RULE, { promqlResult: null }, NOW)).toBe("unavailable");
    expect(deriveAlertState(RULE, undefined, NOW)).toBe("unavailable");
    expect(deriveAlertState(RULE, { promqlResult: { resultType: "vector", result: [] } }, NOW)).toBe(
      "inactive",
    );
  });

  it("treats a scalar answer as no answer", () => {
    // `../api/types.ts:1150` types `result` as `PromQLSeries[] | number |
    // string`. A scalar has no sample and is not a rule's reading, so it joins
    // the unavailable group rather than becoming a fourth case.
    expect(deriveAlertState(RULE, { promqlResult: { resultType: "scalar", result: 42 } }, NOW)).toBe(
      "unavailable",
    );
  });

  it("reads a matrix series' first sample", () => {
    // The route answers alert rules as vectors and matrices alike; a page that
    // read only `value` renders every matrix answer as unavailable.
    const matrix: PromQLQueryResponse = {
      promqlResult: {
        resultType: "matrix",
        result: [{ metric: {}, values: [[NOW_EPOCH - 600, "3"], [NOW_EPOCH - 300, "4"]] }],
      },
    };
    expect(deriveAlertState(RULE, matrix, NOW)).toBe("firing");
    expect(alertViewFor(RULE, matrix, NOW).value).toBe("3");
    expect(alertViewFor(RULE, matrix, NOW).activeAt).toBe(new Date((NOW_EPOCH - 600) * 1000).toISOString());
  });

  it("carries the rule's own fields onto the row", () => {
    // The row is the rule plus its verdict, and nothing else: no computed
    // severity, no derived runbook.
    const view = alertViewFor(RULE, vector(NOW_EPOCH - 600, "7"), NOW);
    expect(view).toEqual({
      rule: RULE.name,
      state: "firing",
      severity: RULE.severity,
      forSeconds: RULE.forSeconds,
      runbookUrl: RULE.runbookUrl,
      value: "7",
      activeAt: new Date((NOW_EPOCH - 600) * 1000).toISOString(),
    });
  });

  it("leaves value and activeAt off a row with no sample", () => {
    const view = alertViewFor(RULE, { promqlResult: null }, NOW);
    expect(view.value).toBeUndefined();
    expect(view.activeAt).toBeUndefined();
  });
});

/* ── 4. the rule set ───────────────────────────────────────────────────────── */

describe("ALERT_RULES", () => {
  it("declares sixteen uniquely named rules", () => {
    expect(ALERT_RULES).toHaveLength(16);
    expect(new Set(ALERT_RULES.map((r) => r.name)).size).toBe(16);
  });

  it("uses only the two severities the chart's groups use", () => {
    // `AlertSeverity` (`Alerts.tsx:92`) is a two-member union because
    // `chart/templates/prometheusrule.yaml` publishes two groups and no third
    // severity; a rule that carried `info` would render a cell the type forbids.
    const severities = new Set(ALERT_RULES.map((r) => r.severity));
    expect([...severities].sort()).toEqual(["critical", "warning"]);
  });

  it("gives every rule an expr, a group, a `for` and a runbook", () => {
    for (const rule of ALERT_RULES) {
      expect(rule.expr, rule.name).not.toBe("");
      expect(rule.group, rule.name).not.toBe("");
      expect(rule.forSeconds, rule.name).toBeGreaterThan(0);
      expect(rule.runbookUrl, rule.name).toMatch(/^https:\/\//);
    }
  });

  it("has a fixture answer for every rule, and none for a rule it does not declare", () => {
    // The two directions of the same contract. Forward: a rule with no fixture
    // entry renders `unavailable` rather than disappearing, and this asserts the
    // fixture covers all sixteen so the page's own table is never short a rule.
    // Backward: an answer for a rule the chart no longer declares would be a
    // fixture ahead of the chart, and `buildAlerts` would never read it.
    for (const rule of ALERT_RULES) {
      expect(FIXTURE_ALERT_METRICS[rule.name], rule.name).not.toBeUndefined();
    }
    expect(Object.keys(FIXTURE_ALERT_METRICS).sort()).toEqual(
      ALERT_RULES.map((r) => r.name).sort(),
    );
  });

  it("builds one row per rule from a partial answers record", () => {
    // `buildAlerts` iterates the rule list and looks answers up, not the reverse
    // (`Alerts.tsx:366-370`): a rule with no answer must still have a row.
    const one = ALERT_RULES[0]!;
    const rows = buildAlerts({ [one.name]: { promqlResult: null } }, NOW);
    expect(rows).toHaveLength(ALERT_RULES.length);
    expect(rows[0]?.state).toBe("unavailable");
    expect(rows[1]?.state).toBe("unavailable");
  });
});

/* ── 5. the states R10.12 names ────────────────────────────────────────────── */

describe("AlertsPage — R10.12's named states", () => {
  /** Every state, from the inputs that produce it. A table rather than six
   *  `it`s because the function is one expression per arm and the arms are what
   *  the requirement enumerates. */
  const CASES: readonly [string, Parameters<typeof deriveAlertsPanelState>[0], string][] = [
    ["idle with nothing", { phase: "idle", alerts: null }, "loading"],
    ["loading with nothing", { phase: "loading", alerts: null }, "loading"],
    ["ready with no payload", { phase: "ready", alerts: null }, "loading"],
    ["loading over a held payload", { phase: "loading", alerts: FIXTURE_ALERTS }, "partial"],
    ["error with no payload", { phase: "error", alerts: null, error: "boom" }, "error"],
    ["error over a held payload", { phase: "error", alerts: FIXTURE_ALERTS, error: "boom" }, "partial"],
    ["ready with no rules", { phase: "ready", alerts: responseWith([]) }, "empty"],
    [
      "ready with every rule answered",
      {
        phase: "ready",
        alerts: responseWith(FIXTURE_ALERTS.alerts.filter((a) => a.state !== "unavailable")),
      },
      "ready",
    ],
    ["ready with one rule unanswered", { phase: "ready", alerts: FIXTURE_ALERTS }, "partial"],
  ];

  it.each(CASES)("derives %s as %s", (_name, input, expected) => {
    expect(deriveAlertsPanelState(input)).toBe(expected);
  });

  it("renders the fixture as a partial render, not a ready one", () => {
    // The fixture's sixteen rows include one `unavailable` rule
    // (`../api/fixtures.ts:549-553`), so mounting it exercises R10.22's partial
    // state and not only the easy `ready` one — the state the charter records as
    // having been missed once, for being tested only in its easy form.
    const { container } = renderPage();
    const banner = container.querySelector(".banner");
    expect(banner).not.toBeNull();
    expect(banner?.getAttribute("role")).toBe("status");
    expect(banner?.textContent).toContain(ALERTS_COPY.partial.title);
    expect(banner?.textContent).toContain(ALERTS_COPY.partial.body);
    // The banner is additive: the table is still there under it. A page that
    // swapped the table for a notice on a partial render is the R10.22 bug.
    expect(container.querySelector('[data-testid="alerts-table"]')).not.toBeNull();
  });

  it("uses the fixed partial copy, since the payload has no meta to compose from", () => {
    // R10.22's composed banner reads an `Envelope`'s `meta` (`failed[]`,
    // `loading[]`, `truncated`) and `PromQLQueryResponse` has none
    // (`Alerts.tsx:451-456` says so). So the page calls `copyFor` without a
    // `source`, and the string that renders is the table's own — not a composed
    // "N alerts served" sentence that would be this page inventing a count the
    // route never returned.
    const { container } = renderPage();
    const body = container.querySelector(".banner span")?.textContent ?? "";
    expect(body).toBe(ALERTS_COPY.partial.body);
    expect(body).not.toMatch(/served|more pages available/);
  });

  it("renders the empty copy, not the fleet's", () => {
    // `copyFor`'s `table` argument defaults to `FLEET_COPY`, so a page that
    // forgets to pass `ALERTS_COPY` renders the fleet's wording over an empty
    // alert table.
    const { container } = renderPage({ fixtureOverride: responseWith([]) });
    const panel = container.querySelector('.state-panel[data-state="empty"]');
    expect(panel).not.toBeNull();
    expect(panel?.textContent).toContain(ALERTS_COPY.empty.title);
    expect(panel?.textContent).not.toContain("No client addresses in this window");
    expect(container.querySelector('[data-testid="alerts-table"]')).toBeNull();
  });

  it("renders the fixture rows under the partial banner while the fetch is in flight", () => {
    // `resp` is `props.fixtureOverride ?? data.alerts ?? FIXTURE_ALERTS`
    // (`Alerts.tsx:458`), so with no override and a client that has not answered,
    // the payload on screen is the derived fixture — and a fixture with an
    // unanswered rule renders the partial banner over it. The page never blanks
    // mid-fetch, which is the R10.22 rule in its plainest form.
    const { container } = renderPage({ cfg: { ...CFG, delayMs: 60_000 }, fixtureOverride: undefined });
    expect(container.querySelector('[data-testid="alerts-table"]')).not.toBeNull();
    expect(container.querySelector(".banner")?.textContent).toContain(ALERTS_COPY.partial.title);
  });

  it("keeps the rows and adds the banner when the fetch fails", async () => {
    // `deriveAlertsPanelState`'s `phase === "error"` arm returns `"error"` only
    // when the payload is `null`, and the `?? FIXTURE_ALERTS` fallback above means
    // it never is — so a failed fetch renders the fixture rows under the partial
    // copy. A page that replaced the table with an error screen on a failed
    // *refresh* is the R10.22 bug this covers.
    globalThis.fetch = () => Promise.reject(new Error("GET /api/v1/metrics/query: 500"));
    try {
      const { container } = renderPage({ cfg: HTTP, fixtureOverride: undefined });
      const banner = await waitFor(() => {
        const found = container.querySelector(".banner");
        expect(found).not.toBeNull();
        return found!;
      });
      expect(banner.textContent).toContain(ALERTS_COPY.partial.title);
      expect(container.querySelectorAll("tr[data-alert-row]")).toHaveLength(ALERT_RULES.length);
    } finally {
      globalThis.fetch = realFetch;
    }
  });

  it("renders the loading and error copy the table defines", () => {
    // The two states the page itself cannot reach with a payload present (see the
    // test above), so their copy is asserted through `StatePanel` directly: the
    // requirement is that every state in the table has copy, and a page that
    // defines four of the five keys compiles but renders `undefined`.
    for (const state of ["loading", "error"] as const) {
      const { container } = render(<StatePanel state={state} copy={ALERTS_COPY} />);
      expect(container.textContent).toContain(ALERTS_COPY[state].title);
      expect(container.textContent).toContain(ALERTS_COPY[state].body);
    }
    // `error` is the one state with an action, and the action is the fetch's
    // Retry — the string `StatePanel` renders as the button.
    expect(ALERTS_COPY.error.action).toBe("Retry");
  });
});

/* ── 6. the header ─────────────────────────────────────────────────────────── */

describe("AlertsPage — the header", () => {
  it("renders the shell for a cluster URL", () => {
    const { container } = renderPage();
    expect(container.querySelector('[data-page="alerts"]')).not.toBeNull();
    // The exact `web/src/routes.ts:352` nav label, which `routes.test.tsx`'s
    // `R10_3_TITLES` asserts for the nav and this asserts for the page.
    expect(screen.getByRole("heading", { level: 1, name: "Alerts" })).toBeInTheDocument();
  });

  it("links the breadcrumb back to the cluster the URL names", () => {
    const { container } = renderPage();
    const link = container.querySelector<HTMLAnchorElement>(
      `a.cluster-link[href="${buildPath("cluster", CLUSTER_ID, null)}"]`,
    );
    expect(link).not.toBeNull();
    expect(link?.textContent).toBe(CLUSTER_ID);
  });

  it("has no time-range control", () => {
    // R10.15's five presets apply to a query over a window, and an alert rule's
    // answer is its current value (`web/src/pages/Alerts.tsx:654-655`): the rule's own `for:`
    // is the window, and it is inside the rule. So this page has no `.page-actions`
    // block at all — the same choice Active Queries and Wait Events make, and the
    // reason this asserts its absence rather than its contents.
    const { container } = renderPage();
    expect(container.querySelector(".page-actions")).toBeNull();
    expect(container.querySelector("select")).toBeNull();
  });
});

/* ── 7. a URL that names no cluster ────────────────────────────────────────── */

describe("AlertsPage — a URL that names no cluster", () => {
  it("renders the no-cluster frame instead of the page", () => {
    // `web/src/routes.ts:352` is `scope: "cluster"`; R10.26's alerts are "for a
    // cluster", so there is no fleet-wide form to fall back to — which is what
    // the frame's own sentence says.
    const { container, onPatch } = renderPage({ state: { ...DEFAULT_STATE, page: "alerts" } });
    expect(container.querySelector('[data-page="alerts"]')).toBeNull();
    expect(screen.getByText(/This URL does not name a cluster\./)).toBeInTheDocument();
    expect(screen.getByText(/R10\.26's alerts are "firing and pending alerts \*for a cluster\*"/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Back to Fleet" }));
    expect(onPatch).toHaveBeenCalledWith({ page: "fleet", cluster: null });
  });

  it("names a malformed cluster instead of hiding it", () => {
    const { container } = renderPage({
      state: { ...DEFAULT_STATE, page: "alerts", cluster: "rev-proxy-pg" },
    });
    expect(container.querySelector('[data-page="alerts"]')).toBeNull();
    expect(screen.getByText(/“rev-proxy-pg” is not a namespace\/name pair\./)).toBeInTheDocument();
  });
});

/* ── 8. the query params ───────────────────────────────────────────────────── */

describe("alertQueryFor", () => {
  const RULE: AlertRule = ALERT_RULES[0]!;
  const PAIR = { namespace: "ai-api-gateway", cluster: "rev-proxy-pg" };

  it("scopes the rule's expr to R8.3's parent form", () => {
    // `parent` is `namespaces/<ns>/clusters/<name>`
    // (`../../../api/openapi.yaml:4048-4062`), not two params: `/metrics/query`
    // and `/metrics/system` scope their subject with one string where the
    // envelope routes use two, and a page that built it by hand is where that
    // difference gets flattened.
    const params: MetricsQueryParams = alertQueryFor(PAIR, RULE);
    expect(params.promqlQuery).toBe(RULE.expr);
    expect(params.parent).toBe("namespaces/ai-api-gateway/clusters/rev-proxy-pg");
  });

  it("leaves the window unset, because the rule's `for:` is the window", () => {
    const params = alertQueryFor(PAIR, RULE);
    expect(params.startTime).toBeUndefined();
    expect(params.endTime).toBeUndefined();
  });
});

/* ── 9. useAlertsFetch — the R10.22 envelope (S96/S97) ─────────────────────── */

describe("useAlertsFetch — the R10.22 envelope (S96/S97)", () => {
  const PAIR = { namespace: "ai-api-gateway", cluster: "rev-proxy-pg" };
  const OTHER = { namespace: "postgres-operator", cluster: "postgres-operator-pg" };

  /** A fetch that answers every `/metrics/query` with one vector and counts its
   *  calls. The counter is the only instrument for S96, because the render is
   *  byte-identical at one fetch and at sixteen. */
  function countingFetch(): () => number {
    let calls = 0;
    globalThis.fetch = (_input: RequestInfo | URL) => {
      calls += 1;
      const text = JSON.stringify({
        promqlResult: { resultType: "vector", result: [{ metric: {}, value: [NOW_EPOCH, "1"] }] },
      });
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

  /** A fetch whose answers the test hands over by index, so the in-flight frame
   *  between a request group and its response is observable. */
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

  it("issues exactly one query per rule, each with the rule's own expr", () => {
    // The route takes one `query` param, so sixteen rules cannot share one
    // request the way Poolers' nine families can (`Poolers.tsx:194`'s
    // `{__name__=~"a|b"}` selector). The set of `query=` params is therefore the
    // set of rule exprs — and a hook that queried one rule for all sixteen rows,
    // or dropped a rule, fails here rather than rendering a plausible table.
    const urls: string[] = [];
    globalThis.fetch = (input: RequestInfo | URL) => {
      urls.push(String(input));
      const text = JSON.stringify({
        promqlResult: { resultType: "vector", result: [{ metric: {}, value: [NOW_EPOCH, "1"] }] },
      });
      return Promise.resolve({
        ok: true,
        status: 200,
        statusText: "OK",
        text: async () => text,
        json: async () => JSON.parse(text) as unknown,
      } as unknown as Response);
    };
    const { result } = renderHook(() => useAlertsFetch(HTTP, PAIR));
    expect(result.current.state.phase).toBe("loading");
    expect(urls).toHaveLength(ALERT_RULES.length);
    const queries = urls.map((u) => new URL(u, "http://x").searchParams.get("promqlQuery"));
    expect(new Set(queries)).toEqual(new Set(ALERT_RULES.map((r) => r.expr)));
    // Every leg is scoped to the same cluster, and to nothing else.
    for (const u of urls) {
      expect(new URL(u, "http://x").searchParams.get("parent")).toBe(
        "namespaces/ai-api-gateway/clusters/rev-proxy-pg",
      );
    }
  });

  it("renders the answers it gets, and marks the rest", async () => {
    const hold = holdFetch();
    const { result } = renderHook(() => useAlertsFetch(HTTP, PAIR));
    // Answer fifteen of the sixteen and leave the last one open: `Promise.all`
    // needs every leg, so nothing renders until the sixteenth lands.
    await act(async () => {
      for (let i = 0; i < ALERT_RULES.length - 1; i += 1) {
        hold.resolve(i, { promqlResult: { resultType: "vector", result: [] } });
      }
    });
    expect(result.current.state.phase).toBe("loading");
    await act(async () => {
      hold.resolve(ALERT_RULES.length - 1, {
        promqlResult: { resultType: "vector", result: [{ metric: {}, value: [NOW_EPOCH, "1"] }] },
      });
    });
    expect(result.current.state.phase).toBe("ready");
    expect(result.current.state.alerts?.alerts).toHaveLength(ALERT_RULES.length);
    // The fifteen empty answers are inactive rows and the one vector is firing —
    // the pairing between the fetch and the rows, asserted once.
    const states = result.current.state.alerts?.alerts.map((a) => a.state);
    expect(states?.filter((s) => s === "inactive")).toHaveLength(ALERT_RULES.length - 1);
    expect(states?.filter((s) => s === "firing")).toHaveLength(1);
  });

  it("keeps the last good table and reports the message when a refresh fails", async () => {
    // R10.22's rule, and the R16.8 half of it: the message is
    // `err instanceof Error ? err.message : String(err)` (`Alerts.tsx:745`), so
    // an `ApiError` surfaces as its own sentence and not as `[object Object]`.
    const hold = holdFetch();
    const { result } = renderHook(() => useAlertsFetch(HTTP, PAIR));
    await act(async () => {
      for (let i = 0; i < ALERT_RULES.length; i += 1) {
        hold.resolve(i, { promqlResult: { resultType: "vector", result: [] } });
      }
    });
    const good = result.current.state.alerts;
    expect(result.current.state.phase).toBe("ready");

    act(() => result.current.refresh());
    expect(result.current.state.refreshing).toBe(true);
    await act(async () => {
      for (let i = ALERT_RULES.length; i < ALERT_RULES.length * 2; i += 1) {
        hold.resolve(i, {}, false, 503);
      }
    });
    expect(result.current.state.phase).toBe("ready");
    expect(result.current.state.alerts).toEqual(good);
    expect(result.current.state.error).toBe("GET → 503 Internal Server Error");
    expect(result.current.state.refreshing).toBe(false);
  });

  it("aborts the in-flight group when the cluster changes", () => {
    // A slow answer for the cluster you navigated away from must not overwrite
    // the one you are on. The abort is the mechanism; the signals are the
    // evidence — sixteen of them, one per leg.
    const signals: AbortSignal[] = [];
    globalThis.fetch = (_input: RequestInfo | URL, init?: RequestInit) => {
      const signal = init?.signal ?? undefined;
      if (signal !== undefined) signals.push(signal);
      return new Promise<Response>(() => {});
    };
    const { rerender } = renderHook(
      ({ cluster }: { cluster: { namespace: string; cluster: string } | null }) =>
        useAlertsFetch(HTTP, cluster),
      { initialProps: { cluster: PAIR } },
    );
    expect(signals).toHaveLength(ALERT_RULES.length);
    expect(signals[0]?.aborted).toBe(false);
    rerender({ cluster: OTHER });
    expect(signals.slice(0, ALERT_RULES.length).every((s) => s.aborted)).toBe(true);
    expect(signals).toHaveLength(ALERT_RULES.length * 2);
  });

  it("goes idle without fetching when there is no cluster", () => {
    const calls = countingFetch();
    const { result } = renderHook(() => useAlertsFetch(HTTP, null));
    expect(result.current.state.phase).toBe("idle");
    expect(result.current.state.alerts).toBeNull();
    expect(calls()).toBe(0);
  });
});
