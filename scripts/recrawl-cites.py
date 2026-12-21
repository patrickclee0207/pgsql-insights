#!/usr/bin/env python3
"""recrawl-cites.py — re-derive every line cite after a file's lines move.

The parity gate grades `path:N` cites against the file they name, so any commit that adds
or removes lines invalidates every cite below the change -- in the changed file itself and
in every other file that cites it. `80fa691` shipped a `.py` change of +30/-10 and had to
carry a 28-token recrawl of `docs/reviews/finding-index.md` in the same commit to keep the
gate green; `55b84c1` shipped +1 line in `internal/collector/integration_test.go` and had
to move one reference in `internal/pgtest/pgtest.go`. Doing that by hand, or by a
throwaway script in /tmp, is where the bugs came from.

Three ad-hoc implementations, three bug sets, none of them caught by reading:

  * `range(ln, len(x))` where `range(ln-1, len(x))` was meant, so the search for the moved
    line started one line too low and never matched the cited line itself -- `:516-521`
    became `:1843-1067`, a range whose end precedes its start, on a cite above the edit
    region that cannot move at all;
  * a form-R cite rewritten from the inside: `aa20dae:scripts/check-parity-matrix.py:1859-1864`
    became `:1879-1884`, because CITE_A matches the `path:N-M` substring *inside* the
    rev-prefixed form and the pass treated it as an unrevved cite;
  * cites on a rev-pinned ledger row retargeted against HEAD, which graded them against a
    file other than the one their own row names -- the `finding-index.md:247` failure, where
    the "correct" HEAD numbers broke the gate because the row pins its cites to `aa20dae`.

`scripts/` already answers this pattern once: `mutation-sweep.py` exists so R14.10's probe
is not re-derived per commit. This file is the same argument applied to the recrawl.

The design constraint, and the one that matters most: **import the grammar from
`scripts/check-parity-matrix.py`, do not re-derive it.** Every bug above is a re-typed rule
the checker already owns -- `cites_in_line` already knows that a form-R cite's numbers
belong to the rev it names, and `finding_row_revs` already knows which ledger rows pin their
cites. A recrawl that re-implements either will drift from the checker, and the drift
becomes the next bug class. `load_checker` does the importing; its cost is documented there.

What it does, in order:
  1. Diff `--base` (default HEAD) against the worktree and build an old-line -> new-line map
     per changed file, by content (`line_map`), not by arithmetic.
  2. Enumerate every graded cite in the repo (`path_citations`) plus the unbackticked
     references the gate cannot see (`prose_cites`), and recompute each cite into a changed
     file from that map.
  3. Skip cites whose row pins them to a rev, never touch the numbers inside a form-R cite,
     and never move a cite that `CONTENT_EXEMPT`/`PATH_EXEMPT` already covers -- three rules
     the checker already encodes, all three learned the hard way. The content table's key is
     the literal `f"{s}-{e}"` string, so rewriting an exempt cite voids its key and the
     leftover is an orphan, which the tier fails on.
  4. Report-only for citing files outside CITE_EXTS (.py/.ts/.tsx/.json/.sh), so the writer's
     reach matches what the gate can actually fail on.
  5. Default to dry-run and print every rewrite; write only with `--write`. It is a writer
     over a gated file, so it inherits the push recipe's bias: show, then act.

Usage:
  python3 scripts/recrawl-cites.py                     # dry-run, base HEAD
  python3 scripts/recrawl-cites.py --base 80fa691      # dry-run against an older base
  python3 scripts/recrawl-cites.py --write             # apply
  python3 scripts/recrawl-cites.py --write --verify    # apply, then re-run the gate

Exit status follows `check-parity-matrix.py:2-11`'s three-code contract: 0 when the plan is
empty or applied cleanly, 1 when a **graded-layer** cite cannot be re-derived (the script does
not know how to fix it), 2 for a usage error. Prose-layer cites -- the unbackticked references
`prose_cites` finds, which no gate grades -- are counted and printed separately and never flip
the code (`A3's S273`). The rc answers the one question this tool can answer -- did *this run*
re-derive every cite it enumerated in the layer the gate can fail on -- and not the broader one
of whether the tree's cites are correct, which is `check-parity-matrix.py`'s verdict, already
captured by `load_checker` and printed by `--gate`; answering it here too would put one answer
in two tools, the drift the preamble names as the origin of every bug above.
"""

import argparse
import contextlib
import difflib
import importlib.util
import io
import pathlib
import re
import subprocess
import sys

DEFAULT_ROOT = pathlib.Path(__file__).resolve().parents[1]


def load_checker(root):
    """Import scripts/check-parity-matrix.py and return (module, captured_report).

    The import is the design. The module owns `P`, `CITE_A`, `CITE_B`, `CITE_C`, `CITE_R`,
    `CITE_EXTS`, `PATH_CITE_EXTS`, `PATH_SKIP_DIRS`, `FINDING_DOC`, `finding_row_revs`,
    `cites_in_line`, `path_citations`, `tracked_files`, `lines_of`, `_git_show` and
    `resolve_path`; every bug the ad-hoc recrawls carried came from re-typing one of those.

    The price is that the module has no `if __name__ == "__main__"` guard: importing it runs
    the entire gate and ends in `sys.exit()` (:2199). So this pins `sys.argv` -- root comes
    from `sys.argv[1]`'s parent (:294), and the argument the module wants is
    `requirements.md` -- captures the report it prints, and swallows the SystemExit. That is
    ~14s of gate runtime per invocation, which is what `--gate` prints and what `--verify`
    re-runs after a write.
    """
    script = root / "scripts" / "check-parity-matrix.py"
    saved = sys.argv[:]
    sys.argv = [str(script), str(root / "requirements.md")]
    buf = io.StringIO()
    try:
        spec = importlib.util.spec_from_file_location("parity_matrix", script)
        mod = importlib.util.module_from_spec(spec)
        with contextlib.redirect_stdout(buf):
            spec.loader.exec_module(mod)
    except SystemExit:
        pass
    finally:
        sys.argv = saved
    return mod, buf.getvalue()


def line_map(old, new):
    """{old_line_number: new_line_number}, 1-based, for two versions of one file.

    Content, not arithmetic. `difflib` gives the exact counterpart of every line that survives,
    which is the answer the caller needs: a line that no longer exists has no correct number,
    and inventing one is how a recrawl turns a fix into a wrong cite. Arithmetic (`+20`) is wrong for every file that grows in one
    place and shrinks in another, and forward-search is wrong whenever the answer is *above*
    the old line -- both bugs above.

    `autojunk=False` is load-bearing. The default heuristic treats lines occurring in more
    than 1% of the file as junk -- in a Go file that is `}` and `}`, exactly what a
    `:101-104`-style range cite lands on -- and a junked line stops being matched, so the map
    grows holes and every cite into one becomes "unmapped".

    `get_opcodes` rather than `get_matching_blocks`, because a *modified* line has no identity
    in the matching-block model and a modification is the one edit that never moves a line
    number. `55b84c1` modified one line of `docs/reviews/finding-index.md`, and four prose
    references to `finding-index.md:362` came back unmapped -- correct-by-arithmetic
    (`362 -> 362`) and reported as unknown. An equal-size replace block maps pairwise, which
    covers the single-line modification exactly; an unequal replace still maps to nothing,
    because there the lines genuinely merged or split.
    """
    out = {}
    for tag, i1, i2, j1, j2 in difflib.SequenceMatcher(None, old, new,
                                                       autojunk=False).get_opcodes():
        if tag == "equal" or (tag == "replace" and (i2 - i1) == (j2 - j1)):
            for k in range(i2 - i1):
                out[i1 + k + 1] = j1 + k + 1
    return out


def diff_files(root, base):
    """[(status, rel)] for every tracked path `base` differs from the worktree.

    `git diff --name-status BASE` compares BASE to the worktree for tracked files, which is
    the shape the tool needs: the right-hand side of the move is the tree being committed,
    not a commit that already contains the fix. A clean worktree at BASE yields an empty list
    (nothing moved), so the pure-commit case is `--base REV^` in a worktree at REV, and
    `--base HEAD` with pending edits is the case the tool exists for.
    """
    out = subprocess.run(["git", "-C", str(root), "diff", "--name-status", base],
                         capture_output=True, check=True).stdout.decode("utf-8", "replace")
    rows = []
    for line in out.splitlines():
        if not line.strip():
            continue
        parts = line.split("\t")
        status, rel = parts[0], parts[-1]
        if status[0] in "RC":                       # R100\told\tnew -- two paths, one status
            rows.append(("D", parts[1]))
            rows.append(("A", parts[2]))
        else:
            rows.append((status[0], rel))
    return rows


def prose_rx(cpm):
    """Unbackticked `path:N[-M]` references, built from the checker's own path grammar `P`.

    The gate grades a path cite only inside backticks -- CITE_A, CITE_B and CITE_R all
    require the literal backtick, and the index preamble's rule (a) says an unbackticked path
    is prose. `55b84c1` still had to move one: `internal/pgtest/pgtest.go:106` names
    `internal/collector/integration_test.go:130-135` in a comment with no backticks, so the
    commit that shifted the target by one line fixed a reference the checker never graded.
    A recrawl that rewrites only graded cites leaves that class to the reader, so it gets its
    own layer -- reported under its own prefix, written under the same rules, and never
    re-typed as a second grammar (this regex borrows `P` and nothing else).
    """
    return re.compile(r"(?<![`\w./-])(" + cpm.P + r"):(\d+)(?:-(\d+))?(?!\d)")


def prose_cites(cpm, rx, line):
    """Unbackticked references on one line, excluding anything inside a backticked cite.

    Without the exclusion, `80fa691:internal/x.go:111` yields a prose match at
    `internal/x.go:111` (CITE_R's own path+number span), and the same line gets one rewrite
    proposed twice -- the double-count that made the first recrawl rewrite inside a form-R
    cite. `cites_in_line` avoids it for graded cites with its `a_spans` overlap test; this is
    the same test, applied from the other side.
    """
    spans = [m.span() for rx2 in (cpm.CITE_A, cpm.CITE_B, cpm.CITE_R) for m in rx2.finditer(line)]
    out = []
    for m in rx.finditer(line):
        if any(m.start() < e and s < m.end() for s, e in spans):
            continue
        out.append(m)
    return out


def number_spans(cpm, line, off, kind, rx=None):
    """`(match_start, match_end, [number_spans])` for the cite that starts at `off`.

    Splicing the numbers is the only edit this script makes to a line. Rebuilding the cite
    string from the parse would lose the separator's spelling -- CITE_A accepts both `-` and
    an en-dash, with optional whitespace on either side, and the ledger uses both -- and would
    rewrite a cite the plan only half-changed. Re-matching the right regex at the recorded
    offset returns the number groups' own spans, so everything outside them survives byte for
    byte.
    """
    table = {"A": (cpm.CITE_A, 2, 3), "B": (cpm.CITE_B, 3, 4),
             "C": (cpm.CITE_C, 1, 2), "R": (cpm.CITE_R, 3, 4), "P": (rx, 2, 3)}
    if kind not in table:
        return None
    regex, gs, ge = table[kind]
    m = regex.match(line, off)
    if m is None or m.start() != off:
        return None
    spans = [m.span(gs)]
    if m.group(ge):
        spans.append(m.span(ge))
    return m.start(), m.end(), spans


def collect(root, base, cpm):
    """(rewrites, unmapped, stats) for every cite invalidated by base -> worktree.

    `unmapped` is the two layers concatenated. `stats["unmapped_graded"]` and
    `stats["unmapped_prose"]` are the halves, and only the graded half gates the exit code --
    see `main` and `A3's S273`.
    """
    rx = prose_rx(cpm)
    tracked = cpm.tracked_files(root)
    tset = set(tracked)

    changed, deleted = {}, set()
    for status, rel in diff_files(root, base):
        if status == "A":
            continue                                # new file: no old lines, nothing to remap
        old = cpm._git_show(root, f"{base}:{rel}")
        if old is None:
            continue
        if status == "D":
            deleted.add(rel)
            continue
        changed[rel] = (line_map(old, cpm.lines_of(root, rel)), len(old), len(cpm.lines_of(root, rel)))

    # Graded cites, straight from the checker: (rel, lineno, kind, path, start, end, heading,
    # rev, offset). Grouped by citing file so the writer can splice a whole file at once.
    graded = {}
    for rel, n, kind, path, s, e, _head, rev, off in cpm.path_citations(root, tracked):
        graded.setdefault(rel, []).append((n, kind, path, s, e, rev, off))

    # Unbackticked references, over the same file set path_citations walks (same two filters,
    # reused rather than restated).
    prose = {}
    for rel in tracked:
        if pathlib.PurePosixPath(rel).suffix not in cpm.PATH_CITE_EXTS:
            continue
        if rel.startswith(cpm.PATH_SKIP_DIRS):
            continue
        hits = []
        for n, line in enumerate(cpm.lines_of(root, rel), 1):
            for m in prose_cites(cpm, rx, line):
                hits.append((n, m.start(), m.group(1), int(m.group(2)),
                             int(m.group(3) or m.group(2))))
        if hits:
            prose[rel] = hits

    rewrites, unmapped_g, unmapped_p, pinned, exempt = [], [], [], 0, 0
    counts = {"unchanged": 0, "collapsed": 0}
    for rel, cites in graded.items():
        for n, kind, path, s, e, rev, off in cites:
            target = cpm.resolve_path(tracked, tset, rel, path)
            if len(target) != 1:
                continue                            # unresolvable/ambiguous: the gate's problem
            target = target[0]
            if target not in changed and target not in deleted:
                continue
            if kind == "R" or rev is not None:
                pinned += 1                         # rule: a rev-pinned cite is graded at its rev
                continue
            # `check-parity-matrix.py:814-817` -- "A CONTENT_EXEMPT cite loses its claim and
            # nothing else: the offsets still get graded, so an exemption can never hide a wrong
            # line number (S257)". The key is the *string* `f"{s}-{e}"`, so moving the numbers
            # voids the key and the leftover becomes an orphan, which the tier fails on
            # (`0 orphan exemptions`). An exemption the recrawl rewrites is a defect it creates.
            if (rel, path, f"{s}-{e}") in cpm.CONTENT_EXEMPT or (rel, path) in cpm.PATH_EXEMPT:
                exempt += 1
                continue
            status, rw = build(root, cpm, rx, rel, n, kind, path, s, e, off, target,
                               changed, "graded")
            if status == "rewrite":
                rewrites.append(rw)
            elif status == "unmapped":
                unmapped_g.append((rel, n, kind, path, s, e))
            else:
                counts[status] += 1

    # A line with a graded cite can still hold a second, unbackticked reference; prose_cites
    # excludes the backticked one, so the two layers never propose the same span twice.
    for rel, hits in prose.items():
        for n, off, path, s, e in hits:
            target = cpm.resolve_path(tracked, tset, rel, path)
            if len(target) != 1:
                continue
            target = target[0]
            if target not in changed and target not in deleted:
                continue
            if (rel, path, f"{s}-{e}") in cpm.CONTENT_EXEMPT or (rel, path) in cpm.PATH_EXEMPT:
                exempt += 1
                continue
            status, rw = build(root, cpm, rx, rel, n, "P", path, s, e, off, target,
                               changed, "prose")
            if status == "rewrite":
                rewrites.append(rw)
            elif status == "unmapped":
                unmapped_p.append((rel, n, "P", path, s, e))
            else:
                counts[status] += 1

    # `A3's S273`: the two layers gate differently. A graded-layer unmapped cite is one the path
    # tier grades, so it can fail the build and the exit code has to carry it. A prose-layer one
    # is a reference no gate reads -- reporting it is the point of the prose layer, letting it
    # flip the code is what made a clean plan exit 1. Concatenated here so `main` still has one
    # list to print, with the halves in `stats` for the rc.
    unmapped = unmapped_g + unmapped_p
    stats = {"changed": sorted(changed), "deleted": sorted(deleted),
             "pinned": pinned, "exempt": exempt, "counts": counts,
             "unmapped_graded": len(unmapped_g), "unmapped_prose": len(unmapped_p)}
    return rewrites, unmapped, stats


def build(root, cpm, rx, rel, n, kind, path, s, e, off, target, changed, layer):
    """`(status, Rewrite_or_None)` for one cite.

    `root` is unused for graded cites (the checker's caches hold the content) and is the read
    path for prose cites, which the checker never parses.

    The status is part of the return type because a bare `None` collapsed four different
    outcomes into one bucket, and the first version of this script reported all four as
    `unmapped` -- so a clean tree at `55b84c1` printed "86 unmapped" and exited 1 while
    proposing one rewrite, because 85 of those 86 were cites that had *nothing to fix*. An
    exit code has to distinguish "already correct" from "I cannot derive this", or the tool
    fails on the state it produced itself.
    """
    if target not in changed:
        return "unmapped", None                     # deleted target: no new number exists
    mapping, _old_n, _new_n = changed[target]
    ns, ne = mapping.get(s), mapping.get(e)
    if ns is None or ne is None:
        return "unmapped", None                     # replaced line: reported, never guessed
    if ns > ne:
        return "collapsed", None                    # a collapsed range is its own failure (S133)
    if (ns, ne) == (s, e):
        return "unchanged", None                    # this is what makes the tool idempotent
    line = cpm.lines_of(root, rel)[n - 1]
    spans = number_spans(cpm, line, off, kind, rx)
    if not spans:
        return "unmapped", None                     # the recorded offset no longer parses
    m_start, m_end, spans = spans
    edits = [((s0, e0), str(ns if i == 0 else ne))
             for i, (s0, e0) in enumerate(spans)
             if line[s0:e0] != str(ns if i == 0 else ne)]
    if not edits:
        return "unchanged", None
    old_cite = line[m_start:m_end]
    new_cite = old_cite
    for (s0, e0), text in sorted(edits, key=lambda x: -x[0][0]):
        new_cite = new_cite[:s0 - m_start] + text + new_cite[e0 - m_start:]
    return "rewrite", {"file": rel, "line": n, "kind": kind, "layer": layer,
                       "old": old_cite, "new": new_cite, "edits": edits,
                       "write": pathlib.PurePosixPath(rel).suffix in cpm.CITE_EXTS}


def main():
    ap = argparse.ArgumentParser(prog="scripts/recrawl-cites.py",
                                 description="Re-derive line citations after a file's lines move.",
                                 formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--root", default=str(DEFAULT_ROOT),
                    help="repo or worktree to operate on (default: the repo holding this script)")
    ap.add_argument("--base", default="HEAD",
                    help="left side of the diff whose line moves are propagated (default HEAD)")
    ap.add_argument("--write", action="store_true",
                    help="apply the plan; without it the script only prints it")
    ap.add_argument("--all-extensions", action="store_true",
                    help="also write files outside CITE_EXTS (.py/.ts/.tsx/.json/.sh), which the "
                         "gate grades report-only")
    ap.add_argument("--only", action="append", default=[], metavar="PATH",
                    help="restrict the write to PATH (repeatable); the plan still covers the repo")
    ap.add_argument("--gate", action="store_true", help="print the captured gate report")
    ap.add_argument("--verify", action="store_true",
                    help="with --write, re-run the gate afterwards and print its report")
    ap.add_argument("--max-show", type=int, default=40, metavar="N",
                    help="cap the printed plan at N rewrites (default 40)")
    args = ap.parse_args()

    root = pathlib.Path(args.root).resolve()
    if not (root / "requirements.md").is_file():
        print(f"error: {root} has no requirements.md -- the checker derives its root from it",
              file=sys.stderr)
        return 2
    try:
        cpm, report = load_checker(root)
    except Exception as exc:                         # noqa: BLE001 - a broken checker is a hard stop
        print(f"error: cannot import scripts/check-parity-matrix.py: {exc}", file=sys.stderr)
        return 2

    if args.gate:
        print("--- gate report (from the imported checker) ---")
        print(report.rstrip())
        print()

    rewrites, unmapped, stats = collect(root, args.base, cpm)

    print(f"base {args.base} -> worktree: "
          f"{len(stats['changed'])} changed, {len(stats['deleted'])} deleted")
    for rel in stats["changed"]:
        print(f"  changed  {rel}")
    for rel in stats["deleted"]:
        print(f"  deleted  {rel}")
    print(f"  {stats['pinned']} cites skipped as rev-pinned (graded at their own rev, not here)")
    print(f"  {stats['exempt']} cites skipped as exempt (CONTENT_EXEMPT/PATH_EXEMPT: moving a "
          f"keyed exemption orphans it, and an orphan fails the gate)")

    writable = [r for r in rewrites if r["write"] or args.all_extensions]
    skipped_ext = len(rewrites) - len(writable)
    if args.only:
        writable = [r for r in writable if r["file"] in set(args.only)]

    print(f"plan: {len(rewrites)} rewrites "
          f"({sum(1 for r in rewrites if r['layer'] == 'graded')} graded, "
          f"{sum(1 for r in rewrites if r['layer'] == 'prose')} prose), "
          f"{len(unmapped)} unmapped "
          f"({stats['unmapped_graded']} graded, {stats['unmapped_prose']} prose), "
          f"{stats['counts']['unchanged']} already correct, "
          f"{stats['counts']['collapsed']} collapsed, "
          f"{skipped_ext} report-only, {len(writable)} to write")
    for r in sorted(writable, key=lambda r: (r["file"], r["line"]))[:args.max_show]:
        tag = "W" if args.write else "w"
        print(f"  {tag} {r['file']}:{r['line']} [{r['layer']}] {r['old']} -> {r['new']}")
    if len(writable) > args.max_show:
        print(f"  ... {len(writable) - args.max_show} more (raise --max-show)")
    for rel, n, kind, path, s, e in unmapped[:10]:
        print(f"  U {rel}:{n} [{kind}] {path}:{s}-{e} -- target line not found in the new version")
    if len(unmapped) > 10:
        print(f"  ... {len(unmapped) - 10} more unmapped")

    if not args.write:
        # `A3's S273`: graded half only. Prose-layer unmapped entries are printed above and
        # counted in the plan line, but they gate nothing -- no gate reads them.
        return 1 if stats["unmapped_graded"] else 0

    by_file = {}
    for r in writable:
        by_file.setdefault(r["file"], []).append(r)
    for rel, items in sorted(by_file.items()):
        p = root / rel
        text = p.read_text(errors="replace")
        lines = text.split("\n")
        by_line = {}
        for r in items:
            by_line.setdefault(r["line"], []).extend(r["edits"])
        for n, edits in by_line.items():
            line = lines[n - 1]
            for (s0, e0), new in sorted(edits, key=lambda x: -x[0][0]):
                line = line[:s0] + new + line[e0:]
            lines[n - 1] = line
        p.write_text("\n".join(lines))
        print(f"wrote {rel} ({len(by_line)} lines)")
        cpm._lines.pop((str(root), rel), None)       # the checker's cache is now stale

    if args.verify:
        print("\n--- gate report after the write ---")
        print(load_checker(root)[1].rstrip())
    return 1 if stats["unmapped_graded"] else 0


if __name__ == "__main__":
    sys.exit(main())
