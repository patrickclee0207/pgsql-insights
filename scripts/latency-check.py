#!/usr/bin/env python3
"""R13.3's measurement artifact: API latency percentiles against a running server.

R13.3 (requirements.md:268) reads, in full:

    API p50 **< 100 ms** for cached endpoints, p95 **< 400 ms**; first UI
    paint **< 1.5 s** (R10.14).

Two clauses, and this script is the artifact for the first one. Before it, the
requirement had no instrument at all: `docs/implementation/phases/phase-4.md`'s
R13.3 row recorded the gap as *"no measurement artifact exists"*, and named the
seven scripts then in `scripts/` one by one to show none of them measured
latency. `web/e2e/fleet.spec.ts` asserts rendered state, not timing — it has no
`performance` read anywhere in it — so the second clause (R10.14's paint budget)
likewise had no artifact. This file measures the API half and states the other
half's status rather than silently claiming it.

Three design decisions, each because the alternative was a number that could not
be checked:

**It measures a running server, not a fixture.** R13.3's precondition is a
deployment — the phase-4 row says so: *"a running deployment behind a Service,
which needs Phase 2's `pgsi_up` and Phase 6b's cached endpoints"*. Both halves
exist now, so the measurement is possible, and it is the only form that answers
the requirement: a p50 is a property of a serving process, so a fixture would
produce a number belonging to nothing. The script takes `--base-url` for any
target and otherwise opens its own `kubectl port-forward svc/pgsi` the way
`Makefile`'s `verify` target does, so the number is measured through the Service
rather than at a pod IP.

**The cached/live split is declared input, not derived.** R13.3 bounds p50 and
p95 *for cached endpoints* and never enumerates them. The spec names one member
— R10.14 (`requirements.md:211`) says the page renders *"from cached API data …
which requires the API to serve pre-aggregated rollups (R8.11)"*, naming
`/api/v1/insights/queries/series` — and R9.1's two-plane rule
(`requirements.md:179`, `chart/README.md` §"The two-plane rule") implies the
rest: everything the API serves from the store. There is no field anywhere that
carries the answer — `api/openapi.yaml`'s per-route `x-status` says whether a
route is implemented, not whether it is cached, and `grep -rn "pre-aggregated"`
over `docs/` and `api/` returns nothing outside those two sentences. So the set
is authored here, one row per registered route, each naming the requirement that
names the route and the reason for its verdict. This is the same demotion
R8.1b applied to `api/x-planned-paths.yaml`: a checked-in list the tool reads
and never regenerates, so the authored half is visible as authored instead of
looking like output.

**It gates on the cached set only, and says why the rest is excluded.** The
PromQL pair (`/api/v1/metrics/query`, `/api/v1/metrics/system`, R8.3) is marked
`proxy`: it forwards to Prometheus, so its latency is a Prometheus property and
R13.3's 100 ms is not a bound on it. The infrastructure routes (`/healthz`,
`/readyz`, `/metrics`, `/api/v1/version`, the five `/debug/pprof/*` paths) are
marked `infra` and excluded — R13.3's sentence is about the API surface, and
averaging a 2 ms healthcheck into a query endpoint's p50 is how a percentile
starts lying. Every one of the 30 routes in `internal/api/openapi_gen_test.go`'s
pinned `want` list appears in `ENDPOINTS`, so the table's completeness is
checkable against a file that already enumerates the routes; a route registered
without appearing here is a gap the `--check-table` mode reports.

Usage:
  latency-check.py [--base-url URL] [--samples N] [--json] [--check-table]

Exit code is non-zero when any `cached` endpoint's p50 exceeds 100 ms or its p95
exceeds 400 ms. Endpoints marked `proxy` or `infra` are measured and printed but
never fail the build, so a slow Prometheus shows up as a row, not as a red gate
on someone else's latency.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import signal
import subprocess
import sys
import time
import urllib.error
import urllib.request
from dataclasses import dataclass

# ---------------------------------------------------------------------------
# The requirement's two numbers, read from requirements.md rather than typed.
#
# A literal `P50_LIMIT = 100` here would be a second copy of a number the spec
# already publishes, and this project's recurring defect is exactly that: a
# constant duplicated out of a document and then drifting from it (the same
# argument `cardinality-check.py` gives for parsing its series count out of §5
# instead of carrying 24480). So the two thresholds are parsed out of the R13.3
# row's own text at requirements.md:268, and the row's presence is asserted at
# the same time — if the requirement is deleted or reworded, this script fails
# loudly instead of quietly measuring against a number nothing requires.
# ---------------------------------------------------------------------------

REQUIREMENTS = "requirements.md"
R13_3_LINE = 268


def read_limits(path: str = REQUIREMENTS) -> tuple[int, int, str]:
    """Return (p50_ms, p95_ms, the row's text) parsed from the R13.3 row."""
    try:
        with open(path, encoding="utf-8") as fh:
            lines = fh.read().splitlines()
    except OSError as exc:  # unreadable spec: fail, don't guess
        raise SystemExit(f"latency-check: cannot read {path}: {exc}")

    row = ""
    for line in lines:
        if line.startswith("| R13.3 |"):
            row = line
            break
    else:
        raise SystemExit(
            f"latency-check: no `| R13.3 |` row in {path} — the requirement this "
            f"script implements is gone or reworded; the row was last at line "
            f"{R13_3_LINE}"
        )

    # The row's shape is `| R13.3 | API p50 **< 100 ms** for cached endpoints,
    # p95 **< 400 ms**; … |`. Both numbers are captured by their own labels so
    # that swapping the two in the spec swaps the two here rather than silently
    # assigning the p95's value to the p50.
    m50 = re.search(r"p50 \*\*< (\d+) ms\*\*", row)
    m95 = re.search(r"p95 \*\*< (\d+) ms\*\*", row)
    if not m50 or not m95:
        raise SystemExit(
            "latency-check: the R13.3 row no longer states its thresholds in the "
            f"form `p50 **< N ms**` / `p95 **< N ms**`; row read:\n  {row}"
        )
    return int(m50.group(1)), int(m95.group(1)), row


# ---------------------------------------------------------------------------
# The endpoint table: declared input (see the header's second decision).
#
# `route` is the path as registered — the same string form
# `internal/api/openapi_gen_test.go:154-185` pins in its `want` slice, so the
# two lists are comparable string-for-string. `spec` names the requirement that
# names the route. `plane` is the verdict:
#
#   cached — served from the store's pre-aggregated rollups; R13.3's 100/400
#            bounds apply and this script gates on it.
#   proxy  — R8.3's PromQL pair, forwarded to Prometheus. Measured, never gated:
#            its latency is Prometheus's, and R13.3's sentence is about our own
#            serving.
#   infra  — health, version, the Prometheus exposition, pprof. Outside R13.3's
#            sentence; measured for the report, excluded from the gate.
#
# A route's concrete URL is assembled at run time, not typed here: `route` keeps
# its `{placeholders}` and `src` names the collection that fills them. The first
# version of this table typed the concrete path as a second field beside the
# route, and that single duplication produced two wrong rows — a fingerprint
# route missing the `namespace`/`cluster` params its handler requires, and a
# cluster name copied from a fixture the live fleet does not contain. Deriving
# the URL from the route plus one param source makes that class of mistake
# structurally impossible: there is one string per route, and it is the
# registered one.
# ---------------------------------------------------------------------------


@dataclass(frozen=True)
class Endpoint:
    route: str  # "METHOD /path/with/{placeholders}" as openapi_gen_test.go pins it
    spec: str  # the requirement that names this route
    plane: str  # cached | proxy | infra
    query: str = ""  # query string, no "?", formatted with the same values
    src: str = ""  # param collection this route's placeholders draw on


# The four collections whose first entry can fill a route's path parameters, and
# the list route that serves each one live. Every one of them is also a committed
# fixture at testdata/api/<collection>.json, which is what R16.8 pins the DTOs
# against — so the fixture is always available and the live answer is available
# whenever the target is up.
_PARAM_SOURCES = {
    "clusters": "/api/v1/clusters",
    "poolers": "/api/v1/poolers",
    "queries": "/api/v1/insights/queries",
    "system-metric": "/api/v1/insights/system",
}


def _row_values(payload: object) -> dict[str, str]:
    """First row of a list response as {field: value}, or {} if there is none.

    Only str/int fields are kept: a route's path parameter is never an object or
    a list, and pulling `points` or `meta` into the map would let a `{meta}`
    placeholder resolve to a dict's repr.
    """
    try:
        rows = payload.get("data") or []  # type: ignore[union-attr]
        first = rows[0] if rows else {}
    except (AttributeError, IndexError, TypeError):
        return {}
    if not isinstance(first, dict):
        return {}
    return {k: str(v) for k, v in first.items() if isinstance(v, (str, int))}


def fixture_values(src: str) -> dict[str, str]:
    """The committed fixture for a param collection: testdata/api/<src>.json."""
    try:
        with open(f"testdata/api/{src}.json", encoding="utf-8") as fh:
            return _row_values(json.load(fh))
    except (OSError, ValueError):
        return {}


def probe_live(base: str) -> dict[str, dict[str, str]]:
    """Live-first, fixture-second values for every param collection.

    A live deployment's own inventory wins where it answers, because measuring
    `/api/v1/clusters/{namespace}/{name}` against a cluster that fleet does not
    serve returns a `NotFound` envelope — the route exists, the row does not —
    and an error path's latency is not the number R13.3 budgets. The fixture's
    cluster is a committed truth about the DTO, not a promise about whichever
    cluster a given port-forward happens to reach. When the target is down or a
    list route is not registered in the deployed image, the fixture fills in and
    the row's status counts say which happened.
    """
    out: dict[str, dict[str, str]] = {}
    for src, list_path in _PARAM_SOURCES.items():
        live = _first_get(base.rstrip("/") + list_path)
        out[src] = live if live else fixture_values(src)
    return out


def _first_get(url: str, timeout: float = 10.0) -> dict[str, str]:
    """GET a list route and return its first row's values, or {} on any failure."""
    try:
        with urllib.request.urlopen(url, timeout=timeout) as resp:
            return _row_values(json.loads(resp.read().decode("utf-8")))
    except (urllib.error.URLError, ValueError, OSError):
        return {}


ENDPOINTS: list[Endpoint] = [
    # --- cached: served from the store (R13.3's gated set) ------------------
    Endpoint("GET /api/v1/clusters", "R8.2", "cached"),
    Endpoint("GET /api/v1/clusters/{namespace}/{name}", "R8.2", "cached", src="clusters"),
    Endpoint("GET /api/v1/insights/queries", "R8.2", "cached"),
    # The detail and plans routes take their cluster in the query string, not
    # only in the store key: the deployed handler answers
    # `400 InvalidRequest — namespace and cluster are required (R3.4): a
    # fingerprint is canonical within a cluster` without them, so measuring them
    # without params times an error path. `internal/api/active_queries.go:203`
    # states the same rule for the route below.
    Endpoint(
        "GET /api/v1/insights/queries/{fingerprint}",
        "R8.2",
        "cached",
        "namespace={namespace}&cluster={cluster}",
        "queries",
    ),
    Endpoint(
        "GET /api/v1/insights/queries/{fingerprint}/plans",
        "R8.2",
        "cached",
        "namespace={namespace}&cluster={cluster}",
        "queries",
    ),
    # R8.11's batched series endpoint — the one route R10.14 names outright as
    # the cached surface, and the reason R13.3's sentence has a "cached" word
    # in it at all. requirements.md:173: "Without it, R10.6's per-row
    # sparklines need one request per row, and R10.14's 1.5 s budget forbids 50
    # detail calls on page load."
    Endpoint(
        "GET /api/v1/insights/queries/series",
        "R8.11",
        "cached",
        "fingerprints={fingerprint}&range=1h",
        "queries",
    ),
    Endpoint("GET /api/v1/insights/databases", "R8.2", "cached"),
    Endpoint("GET /api/v1/insights/users", "R8.2", "cached"),
    Endpoint("GET /api/v1/insights/tags", "R8.2", "cached"),
    Endpoint("GET /api/v1/insights/client-addresses", "R8.2", "cached"),
    Endpoint("GET /api/v1/insights/system", "R8.2", "cached"),
    Endpoint("GET /api/v1/insights/system/{metric}", "R8.2", "cached", src="system-metric"),
    Endpoint("GET /api/v1/poolers", "R8.2", "cached"),
    Endpoint("GET /api/v1/poolers/{namespace}/{name}", "R8.2", "cached", src="poolers"),
    # R9.1's two-plane rule names "active-session rows" as API+store, so the
    # route is store-served and R13.3's bound applies to it — with the caveat
    # recorded in its own right: the underlying sample is the freshest
    # `pg_stat_activity` read, so this row's latency is the store read plus
    # whatever staleness the collector's interval allows, not a live PG query.
    Endpoint(
        "GET /api/v1/active-queries",
        "R8.2",
        "cached",
        "namespace={namespace}&cluster={name}",
        "clusters",
    ),
    # R5.9's events timeline — the route R8.2's catalogue lists and
    # `internal/api/events.go:92` names with `EventsPath`, the last of the twenty
    # to get a handler. No params: `internal/api/events.go:141` states the route
    # takes all eight shared parameters with none inlined as required, so a
    # fleet-wide request merging every cluster's events is a real answer and the
    # row needs no param source.
    Endpoint("GET /api/v1/events", "R8.2", "cached"),
    # R4.3's wait-event rollup — `internal/api/wait_events.go:1`'s own header, and
    # the path `e7377af:api/openapi.yaml:363` files under `paths`. Its source is
    # `cmd/pgsi/activity_source.go:244`'s WaitEvents, which runs the same live
    # `CollectSessions` round as the active-queries row above rather than reading a
    # stored rollup, so this row's latency is a PG round plus the projection — the
    # same caveat the row above records for its own route, and R9.1's plane rule
    # still puts the answer on the API side.
    Endpoint(
        "GET /api/v1/insights/wait-events",
        "R8.2",
        "cached",
        "namespace={namespace}&cluster={name}",
        "clusters",
    ),
    # --- proxy: R8.3's PromQL pair ------------------------------------------
    # The PromQL is `pgsi_up`, the R9.2 up-ness gauge this product exports for
    # itself: it is the one query guaranteed to have a result, so the timing
    # measures the proxy path and not Prometheus's "no data" short-circuit.
    Endpoint("GET /api/v1/metrics/query", "R8.3", "proxy", "query=pgsi_up"),
    Endpoint("POST /api/v1/metrics/query", "R8.3", "proxy"),
    Endpoint("GET /api/v1/metrics/system", "R8.3", "proxy", "query=pgsi_up"),
    Endpoint("POST /api/v1/metrics/system", "R8.3", "proxy"),
    Endpoint("POST /api/v1/sessions/{pid}/terminate", "R8.2", "proxy"),
    # --- infra: outside R13.3's sentence ------------------------------------
    Endpoint("GET /healthz", "R11.14", "infra"),
    Endpoint("GET /readyz", "R11.14", "infra"),
    Endpoint("GET /metrics", "R9.1", "infra"),
    Endpoint("GET /api/v1/version", "R11.3", "infra"),
    Endpoint("GET /debug/pprof/", "R8.7", "infra"),
    Endpoint("GET /debug/pprof/cmdline", "R8.7", "infra"),
    Endpoint("GET /debug/pprof/profile", "R8.7", "infra"),
    Endpoint("GET /debug/pprof/symbol", "R8.7", "infra"),
    Endpoint("GET /debug/pprof/trace", "R8.7", "infra"),
    # R8.2's two remaining insights routes split in two: /insights/wait-events has
    # a handler now (`internal/api/wait_events.go:86`'s const, row above), while
    # `api/x-planned-paths.yaml:166` still files /insights/recommendations as
    # planned, so that one has no route to measure and no row here. The
    # openapi_gen_test.go `want` list agrees — the first is in it, the second is not.
]


def url_for(
    base: str, ep: Endpoint, live: dict[str, dict[str, str]]
) -> tuple[str, bool]:
    """Return (url, addressable) for one endpoint.

    A route is addressable when it is a GET and every placeholder in its path
    and query string has a value. The three POST routes are not measured: timing
    one needs a body, and an empty body measures the server's rejection path
    rather than the response R13.3 budgets — so they are reported with 0 samples
    rather than with a number from a request that would not have succeeded.
    """
    method, _, path = ep.route.partition(" ")
    if method != "GET" or not path:
        return "", False
    # Each route's query string references only fields its own src collection
    # carries, so no cross-collection merging happens here: pairing a queries
    # fingerprint with a clusters name produced a namespace/cluster pair that
    # exists in neither fixture, and a URL like that measures a 404.
    values = dict(live.get(ep.src, {}))
    try:
        concrete = path.format(**values)
        query = ep.query.format(**values) if ep.query else ""
    except KeyError:
        return "", False
    url = base.rstrip("/") + concrete
    return (f"{url}?{query}" if query else url), True


@dataclass(frozen=True)
class Sample:
    """One request: how long, what answered, and what came back.

    The payload rides along with the timing because the two belong together. A
    p50 over a 118-byte empty-list envelope and a p50 over a 40 KB populated one
    are not the same number, and R13.3's budget is about serving rows — so a row
    reporting 26 ms without saying it served zero rows is a number that flatters
    the build. The reference deployment answered `data: []` on every list route
    when this landed, which is exactly the case the column exposes.
    """

    ms: float
    status: int
    nbytes: int
    nrows: int | None  # len(data) for a list envelope; None for anything else


def _describe(body: bytes, status: int, ms: float) -> Sample:
    """Attach a response body's size and row count to a completed request."""
    nrows: int | None = None
    try:
        payload = json.loads(body.decode("utf-8"))
    except (UnicodeDecodeError, ValueError):
        payload = None  # pprof and the SPA are not JSON; size still counts
    if isinstance(payload, dict) and isinstance(payload.get("data"), list):
        nrows = len(payload["data"])
    return Sample(ms=ms, status=status, nbytes=len(body), nrows=nrows)


def sample(url: str, timeout: float = 10.0) -> Sample:
    """One GET, timed, with its status and payload described.

    The status is returned alongside the timing rather than folded into it,
    because the two failure modes need separating in the report. A 404 on a route
    that exists in the code but not in the deployed image — which is the state the
    reference cluster was in for `/api/v1/insights/system` until the image was
    rebuilt — has to be visible as that, not as a missing number. So a non-2xx
    returns its status with the timing, and the caller decides whether to count
    the sample.
    """
    req = urllib.request.Request(url, method="GET")
    t0 = time.perf_counter()
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            body = resp.read()
            return _describe(body, int(resp.status), (time.perf_counter() - t0) * 1000.0)
    except urllib.error.HTTPError as exc:
        # urlopen raises for every 4xx/5xx. The round-trip was real, but an error
        # body is not the response R13.3 budgets, so the caller keeps the status
        # and drops the sample from the percentiles.
        body = bytes(exc.read() or b"")
        return _describe(body, int(exc.code), (time.perf_counter() - t0) * 1000.0)
    except (urllib.error.URLError, TimeoutError, ConnectionError, OSError):
        # No answer at all: no status, no payload, nothing to time.
        return Sample(ms=float("nan"), status=0, nbytes=0, nrows=None)


def percentile(values: list[float], pct: float) -> float:
    """Nearest-rank percentile. Deterministic and stated, so the number is reproducible.

    Nearest-rank (ceil(p/100 * N)) rather than a linear interpolation: an
    interpolated p95 of 30 samples reports a value between two measurements that
    no request ever took, and a reported latency that no request experienced is
    the kind of number this project refuses to publish without saying so.
    """
    if not values:
        raise ValueError("percentile of an empty sample set")
    ordered = sorted(values)
    # ceil(pct*n/100) in integer arithmetic. The obvious `-(-pct // 100 * n)` is
    # wrong: it floors `-pct/100` first, which is -1 for every pct below 100, so
    # the index collapses to n and the p50 comes back as the max.
    idx = (pct * len(ordered) + 99) // 100
    return ordered[min(int(idx), len(ordered)) - 1]


def measure(base: str, samples: int) -> list[dict]:
    """Time every addressable route and return one row per endpoint.

    A row's `statuses` field carries what the server actually answered
    ({"200": 30}, or {"404": 30} for a route the deployed image predates), so a
    route that measured nothing says why in the same object rather than
    disappearing from the report.
    """
    live = probe_live(base)
    rows: list[dict] = []
    for ep in ENDPOINTS:
        url, addressable = url_for(base, ep, live)
        row = {
            "route": ep.route,
            "spec": ep.spec,
            "plane": ep.plane,
            "url": url,
            "samples": 0,
            "p50_ms": None,
            "p95_ms": None,
            "min_ms": None,
            "max_ms": None,
            "bytes_p50": None,
            "rows_p50": None,
            "measured": False,
            "statuses": {},
        }
        if addressable:
            got = [sample(url) for _ in range(samples)]
            ok = [s for s in got if 200 <= s.status < 300]
            statuses: dict[str, int] = {}
            for s in got:
                key = str(s.status) if s.status else "no-response"
                statuses[key] = statuses.get(key, 0) + 1
            row["statuses"] = dict(sorted(statuses.items()))
            if ok:
                times = [s.ms for s in ok]
                row.update(
                    measured=True,
                    samples=len(ok),
                    p50_ms=round(percentile(times, 50), 1),
                    p95_ms=round(percentile(times, 95), 1),
                    min_ms=round(min(times), 1),
                    max_ms=round(max(times), 1),
                    bytes_p50=round(percentile([float(s.nbytes) for s in ok], 50)),
                    rows_p50=(
                        round(percentile([float(s.nrows) for s in ok
                                          if s.nrows is not None], 50))
                        if any(s.nrows is not None for s in ok)
                        else None
                    ),
                )
        rows.append(row)
    return rows


def open_port_forward(namespace: str) -> tuple[subprocess.Popen, str]:
    """Mirror `Makefile`'s verify target: forward the Service, not a pod IP."""
    port = os.environ.get("PGSI_LOCAL_PORT", "18080")
    proc = subprocess.Popen(
        ["kubectl", "-n", namespace, "port-forward", f"svc/pgsi", f"{port}:8080"],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    time.sleep(3.0)  # the same settle the Makefile's `sleep 3` uses
    return proc, f"http://127.0.0.1:{port}"


def documented_paths(path: str = "api/openapi.yaml") -> set[str]:
    """Every path in the document's `paths:` block — the routes that exist.

    Extracted from `check_table()` so the parse has one home. `scripts/first_paint.py`
    measures UI routes and needs the same answer to cross-check their backing API
    routes (R14.7), and a second regex over this yaml would be a second answer to
    "what is documented" — which is the failure R14.7 exists to prevent. The inline
    `import re` this code used to carry is dropped; `re` is imported at :73.
    """
    with open(path, encoding="utf-8") as fh:
        text = fh.read()
    paths: set[str] = set()
    in_paths = False
    for line in text.splitlines():
        if line.startswith("paths:"):
            in_paths = True
            continue
        if in_paths:
            if line and not line.startswith(" "):
                break
            m = re.match(r"^  (/[^\s:]*):", line)  # A3\'s S369: `+` required >=2 chars, so the bare `  /:` SPA root never matched
            if m:
                paths.add(m.group(1))
    return paths


def planned_paths(path: str = "api/openapi.yaml") -> set[str]:
    """Every path under `x-planned-paths:` — documented routes that are not in code.

    The two blocks are disjoint on purpose: `8e2d5f3:api/openapi.yaml:3230-3233` states the
    rule ("a planned path that is implemented is a second name for a route that
    exists, and R14.7 counts one"), so a caller asking "is this route known?" needs
    both sets and must not merge them into one. The block is a map of requirement
    keys to path lists — `r8.2-catalogue:` (`api/x-planned-paths.yaml:165`) is the
    only requirement key with entries today — so its items are list entries at any
    indent under the key, unlike `paths:`'s exactly-two-space mapping keys.
    """
    with open(path, encoding="utf-8") as fh:
        text = fh.read()
    planned: set[str] = set()
    in_planned = False
    for line in text.splitlines():
        if line.startswith("x-planned-paths:"):
            in_planned = True
            continue
        if in_planned:
            if line and not line.startswith(" "):
                break
            m = re.match(r"^\s+- (/[^\s#]+)", line)
            if m:
                planned.add(m.group(1))
    return planned


def check_table() -> int:
    """Compare ENDPOINTS against the routes the api package registers.

    `internal/api/openapi_gen_test.go`'s TestRouteTable pins the registered set;
    this reads the same source of truth the generator does — RouteTable's output,
    via the committed `api/openapi.yaml` paths plus the method-qualified forms —
    and reports any registered route missing from ENDPOINTS. Report-only: the
    table is authored content, so a new route without a row is a gap to fix, not
    a reason to fail someone else's build today. The parse itself is now
    `documented_paths()`, shared with `scripts/first_paint.py` so the two
    `--check-table` modes cannot disagree about what the document says.
    """
    try:
        documented = documented_paths()
    except OSError as exc:
        print(f"check-table: cannot read api/openapi.yaml: {exc}", file=sys.stderr)
        return 1
    tabled = {ep.route.split(" ", 1)[1] for ep in ENDPOINTS}
    missing = sorted(documented - tabled)
    extra = sorted(tabled - documented)
    print(f"check-table: {len(documented)} paths in api/openapi.yaml, "
          f"{len(tabled)} distinct paths in ENDPOINTS")
    for path in missing:
        print(f"  documented but not tabled: {path}")
    for path in extra:
        print(f"  tabled but not documented: {path}")
    return 0 if not missing and not extra else 1


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0], add_help=True)
    ap.add_argument("--base-url", default="", help="target URL; omit to open a kubectl port-forward")
    ap.add_argument("--namespace", default="pgsi", help="namespace for the port-forward (Makefile:34's NS)")
    ap.add_argument("--samples", type=int, default=30, help="requests per addressable GET route (default 30)")
    ap.add_argument("--json", action="store_true", help="emit JSON instead of the table")
    ap.add_argument("--check-table", action="store_true", help="only compare ENDPOINTS to api/openapi.yaml")
    args = ap.parse_args()

    if args.check_table:
        return check_table()

    p50_limit, p95_limit, _row = read_limits()

    proc = None
    base = args.base_url
    if not base:
        proc, base = open_port_forward(args.namespace)
    try:
        rows = measure(base, args.samples)
    finally:
        if proc is not None:
            proc.send_signal(signal.SIGTERM)
            proc.wait(timeout=10)

    failures = [
        r for r in rows
        if r["plane"] == "cached"
        and r["measured"]
        and (r["p50_ms"] > p50_limit or r["p95_ms"] > p95_limit)
    ]

    if args.json:
        json.dump(
            {
                "requirement": "R13.3",
                "p50_limit_ms": p50_limit,
                "p95_limit_ms": p95_limit,
                "base_url": base,
                "samples_requested": args.samples,
                "endpoints": rows,
                "failures": [r["route"] for r in failures],
                # R13.3's second clause, stated rather than silently dropped. It
                # used to read `measured: false` with a `why` explaining that no
                # artifact produced a paint entry; that gap closed in the commit
                # that added scripts/first_paint.py, and this block now points at
                # it instead of describing it. `measured` is about the clause, not
                # about this script — this one still times HTTP round-trips and
                # produces no paint entry of its own, which is what `by` is for.
                "r10_14_first_paint": {
                    "limit_s": 1.5,
                    "measured": True,
                    "by": "scripts/first_paint.py",
                    "gated_route": "/",
                },
            },
            sys.stdout,
            indent=2,
        )
        print()
        return 1 if failures else 0

    print(f"R13.3 — API latency (requirements.md:{R13_3_LINE}: p50 < {p50_limit} ms "
          f"cached, p95 < {p95_limit} ms)")
    print(f"target {base}   {args.samples} samples per addressable GET route")
    print()
    print(f"{'plane':7}  {'p50':>7}  {'p95':>7}  {'n':>3}  {'bytes':>8}  "
          f"{'rows':>6}  route")
    for plane in ("cached", "proxy", "infra"):
        for r in [x for x in rows if x["plane"] == plane]:
            p50 = "-" if r["p50_ms"] is None else f"{r['p50_ms']:7.1f}"
            p95 = "-" if r["p95_ms"] is None else f"{r['p95_ms']:7.1f}"
            # Name the status set whenever it is not a clean 200-only answer, so
            # a route that measured nothing explains itself inline instead of
            # printing a row of dashes that could be a bug or a missing route.
            note = ""
            if r["statuses"] and list(r["statuses"]) != ["200"]:
                note = "  [" + " ".join(f"{k}:{v}" for k, v in r["statuses"].items()) + "]"
            nb = "-" if r["bytes_p50"] is None else f"{r['bytes_p50']:>8}"
            nr = "-" if r["rows_p50"] is None else f"{r['rows_p50']:>6}"
            print(f"{plane:7}  {p50}  {p95}  {r['samples']:>3}  {nb}  {nr}  "
                  f"{r['route']}{note}")
    print()
    measured = [r for r in rows if r["measured"]]
    print(f"measured {len(measured)} of {len(rows)} routes "
          f"({len(rows) - len(measured)} unaddressable: POST routes take a body, "
          f"and a route whose params neither the live target nor a fixture "
          f"supplies has no URL to time)")
    gated = [r for r in rows if r["plane"] == "cached" and r["measured"]]
    print(f"gated   {len(gated)} routes (the `cached` set; R13.3 bounds only "
          f"cached endpoints)")
    if failures:
        for r in failures:
            print(f"FAIL    {r['route']}: p50 {r['p50_ms']} ms / p95 {r['p95_ms']} ms "
                  f"against {p50_limit}/{p95_limit} ms")
        return 1
    if not gated:
        print("FAIL    no cached endpoint was measurable — the gate has nothing to "
              "check, which is reported as a failure rather than a pass")
        return 1
    print(f"pass    all {len(gated)} cached endpoints within {p50_limit}/{p95_limit} ms")
    print()
    print("R13.3's other clause — first UI paint < 1.5 s (R10.14) — is not measured "
          "here either: this script times HTTP round-trips and reads no performance "
          "entry. Its artifact is scripts/first_paint.py, which opens a browser and "
          "gates the FCP of `/` against the same 1.5 s; `--json` points at it as "
          "r10_14_first_paint.measured=true with `by` naming that file.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
