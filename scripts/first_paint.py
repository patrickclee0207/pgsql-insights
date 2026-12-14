#!/usr/bin/env python3
"""R10.14's measurement artifact: first contentful paint against a running deployment.

R10.14 (requirements.md:211) reads, in full:

    The initial page load must render from cached API data in **< 1.5 s**
    on-cluster (R13.3), which requires the API to serve pre-aggregated rollups
    (R8.11) rather than making the browser compute them.

R13.3 (requirements.md:268) restates the same number as its own second clause —
"first UI paint **< 1.5 s** (R10.14)" — and `scripts/latency-check.py`, the
artifact for R13.3's *first* clause, cannot answer it either: it times HTTP
round-trips with urllib and opens no browser, so it produces no paint entry. Its
`--json` block for the clause (`scripts/latency-check.py:646-651`) used to say
`measured: false` and explain why; it now says `measured: true` with
`by: scripts/first_paint.py`, which is this file.

**Which routes.** The routes measured here are the *browser's* routes, and the
browser's route table is `web/src/routes.ts:186` (`ROUTES`) — A4's single
registration point for every page — parsed here rather than retyped. It cannot
come from `scripts/latency-check.py`'s `ENDPOINTS`: that table lists the API
surface (`GET /api/v1/clusters`, method-qualified), and R10.14's subject is a
document, not an endpoint. The module is imported anyway, for the four things it
is the only copy of: `open_port_forward` (the Service-forwarding recipe
`Makefile:356`'s `verify` uses), `probe_live`/`fixture_values` (live-first,
fixture-second values for the path parameters routes.ts spells `:ns`/`:name`),
`percentile` — whose docblock at `scripts/latency-check.py:428-440` records the
`-(-pct // 100 * n)` bug that made the first version report `p50 == p95` on
every row, a bug worth keeping in one file rather than two — and the two
document parsers `--check-table` needs (`documented_paths`, `planned_paths`), so
the API-side comparison is the same instrument `scripts/latency-check.py
--check-table` runs and not a second regex over the same yaml.

**One measurement of `/`, and fourteen routes that are printed but not gated.**
R10.14's subject is singular — "the initial page load" — and R8.6
(requirements.md:168) makes it exactly one artifact: the SPA served from the
binary by `go:embed`, `/` → `index.html`. Chromium agrees: a
`first-contentful-paint` entry belongs to a *document*, and a client-side
navigation — which is what every click inside the SPA is — creates no new
document and therefore no new paint entry. So "per route" can only mean loading
each route as its own document, which yields fifteen FCP numbers of which
exactly one is the load R10.14 budgets. The other fourteen also measure the
shell rather than their page: FCP fires at the first paint of *anything*, and on
the reference deployment that is the nav bar at 176 ms while the route's own
fetch is still in flight. The script therefore gates `fleet` (`/`,
`web/src/routes.ts:187-197`) and prints every other route beside it with
`gated: false` — the same shape `latency-check.py` uses when it gates the
`cached` rows and prints the `proxy` and `infra` ones. The row gets one number
to cite and one place to get it from; it cannot answer "which route did you
mean" two ways.

**The extraction, and why a naive read returns the wrong number.** The first
version of this script read `performance.getEntriesByType('paint')` immediately
after `page.goto()` returned and got `[]` — not because the page never paints
but because `goto` resolves at the `load` event while paint entries are recorded
on a later frame. A script that reported that as `0 ms` would have published a
paint faster than any paint that ever happened, and one that stopped polling at
the *first* entry would have reported `first-paint` (the document background) as
the contentful one: on the reference deployment those are 136 ms and 176 ms, and
on `/?fixture=fleet` they are 76 ms and 92 ms. So the poll waits for the entry
named `first-contentful-paint` specifically, up to `--paint-budget` (default
15 s), and a load with no such entry reports `fcp_ms: null` and fails the gate.
A missing entry and a zero are different answers, and only one of them is a
measurement.

**The gate statistic: the worst sample, not the median.** R13.3 names a
percentile for the API half ("p50 **< 100 ms** … p95 **< 400 ms**") and none for
this clause — it says the load must render in under 1.5 s, which reads as every
load. With no percentile to obey, the strictest reading is also the one that
cannot be gamed: the gate is the maximum over `--samples` cold loads, with
p50/p95/min printed beside it so a future ruling can move the gate to a
percentile without changing the instrument. `--samples` defaults to 5 — a paint
entry costs a whole page load, so latency-check's 30 would make the target take
minutes — and `PGSI_PAINT_SAMPLES` overrides it the way `Makefile:390`'s
`$${PGSI_SAMPLES:-30}` does for the API artifact.

**Cold cache per sample.** `internal/api/spa.go:60-64` serves `index.html`
`no-cache` and every asset `public, max-age=300`, so a second load in the same
browser context refetches a 538-byte document and takes 471 KB of JavaScript
from cache. R10.14 budgets the *initial* load, so every sample gets a fresh
`browser.new_context()` and refetches everything.

**What it does not measure.** FCP is a paint timestamp, not a render-complete
timestamp: it fires when the shell paints, before the route's API response
arrives, so it cannot distinguish a page that renders from R8.11's rollups from
one that renders from a bundled fixture. The visual suite's screens all append
`?fixture=` (`web/e2e/fleet.spec.ts:47-49`), which makes the app render a bundled
payload and issue no fetch at all — measuring that would time a page that is not
using the API — so this script never appends it. The server-side number for the
same load is `scripts/latency-check.py`'s; the two are complementary, one being
the browser's clock and the other the server's.

Usage:
  first_paint.py [--base-url URL] [--namespace NS] [--samples N] [--route PAGE]
                 [--paint-budget S] [--json] [--check-table]

Exit code is non-zero when a gated route has no FCP entry, when its worst sample
exceeds the parsed limit, or when `--check-table` finds a UI route whose backing
API route is in neither `api/openapi.yaml`'s `paths` block nor its
`x-planned-paths` manifest (R14.7).
"""

from __future__ import annotations

import argparse
import importlib.util
import json
import os
import re
import sys
import time
import urllib.parse
import urllib.request
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

HERE = Path(__file__).resolve().parent
REQUIREMENTS = "requirements.md"
R10_14_LINE = 211  # the row read_limits() parses; R13.3's agreement is checked at :268
ROUTES_TS = "web/src/routes.ts"
ROUTES_ARRAY_LINE = 186  # `export const ROUTES: readonly Route[] = [`
GATED_PAGE = "fleet"  # the route R10.14's singular subject names; see the header
VIEWPORT = {"width": 1440, "height": 900}  # web/playwright.config.ts:42's `use.viewport`

# The JS the browser is asked for, as two one-liners so a failure names the
# expression rather than a multi-line string nobody can point at.
PAINT_JS = (
    "() => performance.getEntriesByType('paint')"
    ".map(e => ({name: e.name, startTime: e.startTime}))"
)
NAV_JS = (
    "() => performance.getEntriesByType('navigation')"
    ".map(e => ({loadEventEnd: e.loadEventEnd, duration: e.duration,"
    " encodedBodySize: e.encodedBodySize, transferSize: e.transferSize}))"
)


def load_latency_check() -> Any:
    """Import `scripts/latency-check.py` despite its hyphenated filename.

    It is a script, not a package module, so `import latency_check` cannot find
    it and importlib has to load it by path. Importing it at all is the point:
    the header lists the four things this script would otherwise have to copy,
    and a second copy of a percentile function is how the `p50 == p95` bug ends
    up living in two files.
    """
    path = HERE / "latency-check.py"
    try:
        spec = importlib.util.spec_from_file_location("latency_check", path)
        if spec is None or spec.loader is None:
            raise OSError(f"no importable spec for {path}")
        module = importlib.util.module_from_spec(spec)
        # Register before exec_module: @dataclass resolves its own module through
        # sys.modules[cls.__module__], and an unregistered module loaded this way
        # raises AttributeError inside dataclasses on the first @dataclass line.
        sys.modules[spec.name] = module
        spec.loader.exec_module(module)
    except (OSError, ValueError) as exc:
        raise SystemExit(f"first-paint: cannot import {path}: {exc}") from exc
    return module


def read_limit(path: str = REQUIREMENTS) -> tuple[float, str]:
    """R10.14's 1.5 s, parsed from the spec — and cross-checked against R13.3's.

    A literal `LIMIT_MS = 1500` would be a second copy of a number the spec
    publishes twice: R10.14 (requirements.md:211) and R13.3's second clause
    (requirements.md:268). Both rows are read and both numbers must agree; a
    disagreement is a spec defect reported as a failure rather than one of the
    two numbers being quietly preferred. `scripts/latency-check.py:99` (`read_limits`)
    does the same job for the API clause and for the same reason.
    """
    try:
        lines = Path(path).read_text(encoding="utf-8").splitlines()
    except OSError as exc:
        raise SystemExit(f"first-paint: cannot read {path}: {exc}") from exc

    def row(prefix: str, line_no: int) -> str:
        for line in lines:
            if line.startswith(prefix):
                return line
        raise SystemExit(
            f"first-paint: no `{prefix}` row in {path} — the requirement this "
            f"script implements is gone or reworded; it was last at line {line_no}"
        )

    r10_14 = row("| R10.14 |", R10_14_LINE)
    r13_3 = row("| R13.3 |", 268)
    m10 = re.search(r"cached API data in \*\*< ([\d.]+) s\*\*", r10_14)
    m13 = re.search(r"first UI paint \*\*< ([\d.]+) s\*\*", r13_3)
    if not m10:
        raise SystemExit(
            "first-paint: the R10.14 row no longer states its threshold in the "
            f"form `**< N s**`; row read:\n  {r10_14}".replace("{r10_14}", r10_14)
        )
    if not m13:
        raise SystemExit(
            "first-paint: the R13.3 row no longer states its paint threshold in "
            f"the form `first UI paint **< N s**`; row read:\n  {r13_3}".replace(
                "{r13_3}", r13_3
            )
        )
    if m10.group(1) != m13.group(1):
        raise SystemExit(
            f"first-paint: requirements.md:{R10_14_LINE} says {m10.group(1)} s and "
            f"requirements.md:268 says {m13.group(1)} s — the two rows that name "
            "this budget disagree, and which one governs is a ruling, not a default"
        )
    return float(m10.group(1)), r10_14


@dataclass(frozen=True)
class UIRoute:
    """One entry of `web/src/routes.ts`'s ROUTES array, as far as a paint matters."""

    page: str  # "fleet", "cluster", "query-detail", …
    title: str  # nav label, R10.3's own wording
    requirement: str  # the requirement(s) the row names, e.g. "R10.3 · R3.7 · R8.2"
    endpoint: str  # the API route that serves it, as routes.ts spells it
    phase: str  # §9's spelling ("1b", "6b", "8")
    path: str  # browser path pattern: "/", "/c/:ns/:name", "/c/:ns/:name/queries"
    implemented: bool  # routes.ts's statusOf(): component !== null
    component: str  # the component name, or "null" while the page is planned


def _field(block: str, key: str) -> str:
    """One `key: value` line of a routes.ts entry, quoted or bare.

    `page`/`title`/`endpoint`/`path` are quoted strings; `component` is a bare
    identifier (`FleetPage`) or the bare literal `null`. Both forms are tried so
    a future entry that quotes a field this file currently leaves bare — or the
    reverse — is still parsed instead of being skipped.
    """
    m = re.search(rf"^\s*{key}: \"([^\"]*)\"", block, re.M)
    if m:
        return m.group(1)
    m = re.search(rf"^\s*{key}: ([^\n,]+)", block, re.M)
    if not m:
        raise SystemExit(
            f"first-paint: a routes.ts entry has no `{key}` field:\n{block}"
        )
    return m.group(1).strip()


def parse_routes(path: str = ROUTES_TS) -> list[UIRoute]:
    """Every entry in the ROUTES array, parsed from the file that declares them.

    The array is flat — one object per page, no nested braces — so an entry is
    the lines between a `  {` and its `  },`. Parsing beats restating: a second
    list of routes is a second contract, and the unchecked one is the one that
    ends up wrong. `web/src/routes.ts:19-24` states the rule for the UI side —
    "this file is the single registration point for every page" — and
    `scripts/latency-check.py:36-45` states it for the API side, where the
    authored table is "a checked-in list the tool reads and never regenerates, so
    the authored half is visible as authored instead of looking like output".
    """
    try:
        src = Path(path).read_text(encoding="utf-8")
    except OSError as exc:
        raise SystemExit(f"first-paint: cannot read {path}: {exc}") from exc
    if "export const ROUTES" not in src:
        raise SystemExit(
            f"first-paint: no `export const ROUTES` in {path} (last seen at "
            f":{ROUTES_ARRAY_LINE}) — the route table this script measures is gone"
        )
    body = src[src.index("export const ROUTES") : src.index("\n];", src.index("export const ROUTES"))]
    routes: list[UIRoute] = []
    cur: list[str] | None = None
    for line in body.splitlines():
        if line.strip() == "{":
            cur = [line]
        elif cur is None:
            continue
        else:
            cur.append(line)
            if line.strip() not in ("}", "},"):
                continue
            block = "\n".join(cur)
            cur = None
            component = _field(block, "component")
            routes.append(
                UIRoute(
                    page=_field(block, "page"),
                    title=_field(block, "title"),
                    requirement=_field(block, "requirement"),
                    endpoint=_field(block, "endpoint"),
                    phase=_field(block, "phase"),
                    path=_field(block, "path"),
                    component=component,
                    implemented=component != "null",
                )
            )
    if not routes:
        raise SystemExit(f"first-paint: ROUTES parsed to zero entries in {path}")
    return routes


def browser_url(base: str, route: UIRoute, values: dict[str, dict[str, str]]) -> tuple[str, bool]:
    """Concrete URL for a UI route, and whether every path parameter has a value.

    `:ns` and `:name` come from the clusters row. Query Detail is the exception:
    its path names a cluster *and* a fingerprint, and taking the pair from two
    collections yields a combination that exists in neither fixture — the exact
    mistake `scripts/latency-check.py:356-359` records on the API side
    ("pairing a queries fingerprint with a clusters name produced a
    namespace/cluster pair that exists in neither fixture, and a URL like that
    measures a 404"). The queries row carries namespace, cluster and fingerprint
    together, so that route takes all three from it.
    """
    if route.page == "query-detail":
        src = values.get("queries", {})
        params = {
            "ns": src.get("namespace", ""),
            "name": src.get("cluster", ""),
            "fingerprint": src.get("fingerprint", ""),
        }
    else:
        src = values.get("clusters", {})
        params = {"ns": src.get("namespace", ""), "name": src.get("name", "")}

    names = re.findall(r":(\w+)", route.path)
    if [n for n in names if not params.get(n)]:
        return "", False
    path = re.sub(
        r":(\w+)", lambda m: urllib.parse.quote(params[m.group(1)], safe=""), route.path
    )
    return base.rstrip("/") + path, True


@dataclass(frozen=True)
class Load:
    """One page load, and everything the browser's timing API said about it.

    `fcp_ms` and `first_paint_ms` are kept apart rather than collapsed into one
    "paint" number: they are two different entries with two different meanings
    (the document background vs the first content), and the header explains why
    reading the wrong one is a 56 ms lie. `document_bytes` is the sibling of
    `latency-check.py`'s `bytes` column — the size of the document the server
    actually returned, so a load that measured a 404 page cannot pass as a load
    of the app.
    """

    url: str
    fcp_ms: float | None
    first_paint_ms: float | None
    load_ms: float | None  # navigation loadEventEnd, for context only
    document_bytes: int | None
    entries: tuple[str, ...] = ()  # every paint entry name the browser reported
    error: str = ""  # set when the navigation itself failed, and why


def one_load(browser: Any, url: str, budget: float, pw_error: type[Exception]) -> Load:
    """One cold load of `url`, and the paint entries it produced.

    A fresh context per load — see the header's "Cold cache per sample". The poll
    is the whole instrument: `page.goto()` resolves at `load`, and the paint
    entries land on a later frame, so the read is repeated until the entry named
    `first-contentful-paint` appears or `budget` seconds pass. Returning
    `fcp_ms=None` after the budget is the answer for "the browser never painted
    anything contentful here", which is a failure, not a zero.
    """
    ctx = browser.new_context(viewport=VIEWPORT)
    try:
        page = ctx.new_page()
        try:
            page.goto(url, wait_until="load")
        except pw_error as exc:  # connection refused, a 4xx body, a timeout
            return Load(url=url, fcp_ms=None, first_paint_ms=None, load_ms=None,
                        document_bytes=None, error=str(exc).splitlines()[0][:200])
        deadline = time.monotonic() + budget
        paints: list[dict[str, Any]] = []
        while time.monotonic() < deadline:
            paints = page.evaluate(PAINT_JS)
            if any(p.get("name") == "first-contentful-paint" for p in paints):
                break
            time.sleep(0.05)
        nav: list[dict[str, Any]] = page.evaluate(NAV_JS)
    finally:
        ctx.close()

    def value(entries: list[dict[str, Any]], name: str) -> float | None:
        for entry in entries:
            if entry.get("name") == name:
                return float(entry.get("startTime", float("nan")))
        return None

    return Load(
        url=url,
        fcp_ms=value(paints, "first-contentful-paint"),
        first_paint_ms=value(paints, "first-paint"),
        load_ms=value(nav, "loadEventEnd") if nav else None,
        document_bytes=int(nav[0].get("encodedBodySize", 0)) if nav else None,
        entries=tuple(str(p.get("name", "?")) for p in paints),
    )


def measure_route(
    browser: Any, route: UIRoute, url: str, samples: int, budget: float,
    gated: bool, lc: Any, pw_error: type[Exception],
) -> dict[str, Any]:
    """`samples` cold loads of one route, reduced to one row.

    The row carries the count of loads that produced an FCP beside the count it
    was asked for, so a route measured 5 times with 3 paint entries prints that
    rather than averaging away the two that never painted.
    """
    loads = [one_load(browser, url, budget, pw_error) for _ in range(samples)]
    fcp = [l.fcp_ms for l in loads if l.fcp_ms is not None]
    fps = [l.first_paint_ms for l in loads if l.first_paint_ms is not None]
    sizes = [l.document_bytes for l in loads if l.document_bytes is not None]
    row: dict[str, Any] = {
        "page": route.page,
        "title": route.title,
        "requirement": route.requirement,
        "phase": route.phase,
        "status": "implemented" if route.implemented else "planned",
        "endpoint": route.endpoint,
        "path": route.path,
        "url": url,
        "gated": gated,
        "requested": samples,
        "loads": len(loads),
        "fcp_samples": len(fcp),
        "fcp_min_ms": None,
        "fcp_p50_ms": None,
        "fcp_p95_ms": None,
        "fcp_max_ms": None,
        "first_paint_max_ms": None,
        "document_bytes": None,
        "errors": sorted({l.error for l in loads if l.error}),
    }
    if fcp:
        row.update(
            fcp_min_ms=round(min(fcp), 1),
            fcp_p50_ms=round(lc.percentile(fcp, 50), 1),
            fcp_p95_ms=round(lc.percentile(fcp, 95), 1),
            fcp_max_ms=round(max(fcp), 1),
        )
    if fps:
        row["first_paint_max_ms"] = round(max(fps), 1)
    if sizes:
        row["document_bytes"] = int(lc.percentile([float(s) for s in sizes], 50))
    return row


def fetch_version(base: str) -> dict[str, str]:
    """`/api/v1/version` from the target, so the report names the build it measured.

    The deployed bundle is not necessarily this commit's — the reference cluster
    runs the image its last deploy pushed — and a paint number taken from one
    bundle and cited in a commit that ships another is the substrate mistake
    `scripts/latency-check.py:21-29` spends a paragraph on ("a fixture would
    produce a number belonging to nothing"). Naming it here costs one GET.
    """
    try:
        with urllib.request.urlopen(base.rstrip("/") + "/api/v1/version", timeout=10) as r:
            payload = json.loads(r.read().decode("utf-8"))
    except (OSError, ValueError):
        return {}
    return payload if isinstance(payload, dict) else {}


def measure(
    base: str, routes: list[UIRoute], samples: int, budget: float,
    gated_pages: set[str], lc: Any,
) -> tuple[list[dict[str, Any]], dict[str, str]]:
    """Every route's row, plus the target's own version block."""
    values = lc.probe_live(base)  # live-first, fixture-second param values
    version = fetch_version(base)
    sync_playwright, pw_error = _playwright()
    rows: list[dict[str, Any]] = []
    with sync_playwright() as pw:
        browser = pw.chromium.launch()
        try:
            for route in routes:
                url, addressable = browser_url(base, route, values)
                gated = route.page in gated_pages
                if not addressable:
                    rows.append({
                        "page": route.page, "title": route.title,
                        "requirement": route.requirement, "phase": route.phase,
                        "status": "implemented" if route.implemented else "planned",
                        "endpoint": route.endpoint, "path": route.path, "url": "",
                        "gated": gated, "requested": samples, "loads": 0,
                        "fcp_samples": 0, "fcp_min_ms": None, "fcp_p50_ms": None,
                        "fcp_p95_ms": None, "fcp_max_ms": None,
                        "first_paint_max_ms": None, "document_bytes": None,
                        "errors": ["no value for a path parameter: the live target "
                                   "and testdata/api/*.json both came back empty"],
                    })
                    continue
                rows.append(measure_route(browser, route, url, samples, budget,
                                          gated, lc, pw_error))
        finally:
            browser.close()
    return rows, version


def _playwright() -> tuple[Any, type[Exception]]:
    """`(sync_playwright, Error)`, imported lazily.

    Lazy so `--check-table` and `--help` run on a machine with no browser
    installed — the table check is a file comparison and needs nothing but
    Python, the way `latency-check.py --check-table` does.
    """
    try:
        from playwright.sync_api import Error as PlaywrightError
        from playwright.sync_api import sync_playwright
    except ImportError as exc:
        raise SystemExit(
            "first-paint: the `playwright` python package is not installed "
            f"({exc}). Install it with `pip install playwright` and the browser "
            "with `playwright install chromium` (web/package.json's "
            "`@playwright/test` is the npm package and does not provide this "
            "import; the Makefile target's comment names the dependency)."
        ) from exc
    return sync_playwright, PlaywrightError


def _shape(path: str) -> str:
    """`/api/v1/clusters/{ns}/{name}` -> `/api/v1/clusters/{}/{} `.

    routes.ts and api/openapi.yaml spell the same route's placeholders
    differently (`{ns}` vs `{namespace}`), so the comparison is on the shape and
    the spelling is reported separately rather than becoming a false "not
    documented".
    """
    return re.sub(r"\{[^{}]*\}", "{}", path)


def check_table(lc: Any) -> int:
    """Cross-check the UI route table against the API contract (R14.7).

    R14.7's rule is that a route in code and a route in the document are one
    list; `latency-check.py --check-table` enforces it for the API half. This is
    the same question one level over: every page in routes.ts names the API route
    that serves it (`UIRoute.endpoint`), and that string is a *second* copy of a
    route the API already publishes, so it can drift — and it has, in two of
    fifteen rows, which is what the `{ns}`/`{namespace}` notes below report. A
    page whose backing route is in neither `paths` nor `x-planned-paths` is the
    same defect class as an endpoint measured under a name the spec does not
    have, and it fails.
    """
    try:
        documented = set(lc.documented_paths())
        planned = set(lc.planned_paths())
    except OSError as exc:
        print(f"check-table: cannot read the api contract: {exc}", file=sys.stderr)
        return 1

    routes = parse_routes()
    known: dict[str, set[str]] = {}
    for path in documented | planned:
        known.setdefault(_shape(path), set()).add(path)

    missing: list[str] = []
    notes: list[str] = []
    for route in routes:
        method, _, path = route.endpoint.partition(" ")
        if not path or method not in ("GET", "POST", "PUT", "PATCH", "DELETE"):
            notes.append(f"{route.page}: endpoint is not `METHOD /path`: {route.endpoint!r}")
            continue
        spellings = known.get(_shape(path))
        if spellings is None:
            missing.append(f"{route.page}: {route.endpoint}")
        elif path not in spellings:
            notes.append(
                f"{route.page}: routes.ts writes {path}, the contract writes "
                f"{sorted(spellings)[0]}"
            )

    print(f"check-table: {len(routes)} routes in {ROUTES_TS}:{ROUTES_ARRAY_LINE}, "
          f"{len(documented)} documented + {len(planned)} planned api routes")
    print(f"  {len(routes) - len(missing)} of {len(routes)} UI routes name a "
          f"documented api route")
    for line in notes:
        print(f"  spelling differs from the contract: {line}")
    for line in missing:
        print(f"  no documented api route: {line}")
    return 0 if not missing else 1


def main() -> int:
    ap = argparse.ArgumentParser(
        description="R10.14's first-paint artifact: FCP per route against the 1.5 s budget",
    )
    ap.add_argument("--base-url", default="",
                    help="target URL; omit to open a kubectl port-forward (Makefile:356's recipe)")
    ap.add_argument("--namespace", default="pgsi",
                    help="namespace for the port-forward (Makefile:34's NS)")
    ap.add_argument("--samples", type=int,
                    default=int(os.environ.get("PGSI_PAINT_SAMPLES", 5)),
                    help="cold loads per route (default 5, or PGSI_PAINT_SAMPLES)")
    ap.add_argument("--route", default="",
                    help="measure one page by id (e.g. `fleet`); default: every route in routes.ts")
    ap.add_argument("--paint-budget", type=float, default=15.0,
                    help="seconds to wait for a FCP entry per load before calling it missing")
    ap.add_argument("--json", action="store_true", help="emit JSON instead of the table")
    ap.add_argument("--check-table", action="store_true",
                    help="only cross-check routes.ts against the api contract")
    args = ap.parse_args()

    lc = load_latency_check()
    if args.check_table:
        return check_table(lc)

    limit_s, row = read_limit()
    limit_ms = limit_s * 1000.0

    routes = parse_routes()
    if args.route:
        chosen = [r for r in routes if r.page == args.route]
        if not chosen:
            raise SystemExit(
                f"first-paint: no page {args.route!r} in {ROUTES_TS}; pages are "
                f"{', '.join(sorted(r.page for r in routes))}"
            )
        routes = chosen
    # The gate follows the measured set: `fleet` is R10.14's subject, and a route
    # named with --route is gated because asking for its number is asking to be
    # judged on it. Everything else is reported with gated=false and never fails
    # the build — the same standing latency-check.py gives its `proxy` rows.
    gated_pages = {GATED_PAGE} if not args.route else {r.page for r in routes}

    proc = None
    base = args.base_url
    if not base:
        proc, base = lc.open_port_forward(args.namespace)
    try:
        rows, version = measure(base, routes, args.samples, args.paint_budget,
                                gated_pages, lc)
    finally:
        if proc is not None:
            proc.terminate()
            proc.wait(timeout=10)

    gated_rows = [r for r in rows if r["gated"]]
    failures = [
        r for r in gated_rows
        if r["fcp_max_ms"] is None or r["fcp_max_ms"] > limit_ms
    ]

    if args.json:
        json.dump(
            {
                "requirement": "R10.14",
                "row": row,
                "limit_ms": limit_ms,
                "limit_source": f"requirements.md:{R10_14_LINE}, confirmed by requirements.md:268",
                "base_url": base,
                "deployed_version": version,
                "samples_per_route": args.samples,
                "paint_budget_s": args.paint_budget,
                "gated_page": GATED_PAGE if not args.route else args.route,
                "routes": rows,
                "failures": [r["page"] for r in failures],
                "pass": not failures,
            },
            sys.stdout,
            indent=2,
        )
        print()
        return 1 if failures else 0

    print(f"R10.14 — first contentful paint (requirements.md:{R10_14_LINE}: "
          f"< {limit_s:g} s; requirements.md:268 states the same number)")
    ver = version.get("version", "unknown")
    commit = version.get("commit", "unknown")
    print(f"target {base}   deployed {ver} @ {commit[:9]}   "
          f"{args.samples} cold loads per route, chromium")
    print()
    print(f"{'gate':5}  {'status':11}  {'fcp_max':>8}  {'fcp_p50':>8}  "
          f"{'fcp_p95':>8}  {'fp_max':>8}  {'bytes':>7}  {'n':>3}  page")
    for r in rows:
        f_max = "-" if r["fcp_max_ms"] is None else f"{r['fcp_max_ms']:8.1f}"
        f_50 = "-" if r["fcp_p50_ms"] is None else f"{r['fcp_p50_ms']:8.1f}"
        f_95 = "-" if r["fcp_p95_ms"] is None else f"{r['fcp_p95_ms']:8.1f}"
        fp = "-" if r["first_paint_max_ms"] is None else f"{r['first_paint_max_ms']:8.1f}"
        nb = "-" if r["document_bytes"] is None else f"{r['document_bytes']:>7}"
        print(f"{'yes' if r['gated'] else 'no':5}  {r['status']:11}  {f_max}  "
              f"{f_50}  {f_95}  {fp}  {nb}  {r['loads']:>3}  {r['page']}")
    print()
    for r in rows:
        for err in r["errors"]:
            print(f"note    {r['page']}: {err}")
    if failures:
        for r in failures:
            detail = ("no FCP entry in any of "
                      f"{r['requested']} loads" if r["fcp_max_ms"] is None
                      else f"fcp max {r['fcp_max_ms']} ms")
            print(f"FAIL    {r['page']} ({r['path']}): {detail} against {limit_ms:g} ms")
        return 1
    if not gated_rows:
        print("FAIL    no gated route was measured — the gate has nothing to check, "
              "which is reported as a failure rather than a pass")
        return 1
    worst = max(gated_rows, key=lambda r: r["fcp_max_ms"])
    print(f"pass    {worst['page']} fcp max {worst['fcp_max_ms']} ms against "
          f"{limit_ms:g} ms ({len(gated_rows)} gated route"
          f"{'' if len(gated_rows) == 1 else 's'}, "
          f"{sum(r['fcp_samples'] for r in gated_rows)}/{sum(r['requested'] for r in gated_rows)} "
          "loads produced a paint entry)")
    print()
    print("R13.3's other clause — API p50/p95 — is scripts/latency-check.py's; its "
          "`--json` carries r10_14_first_paint.measured=true and points here.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
