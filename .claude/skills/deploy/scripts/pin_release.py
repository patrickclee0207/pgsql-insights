#!/usr/bin/env python3
"""Rewrite the chart's image pin (and version) for a release.

  pin_release.py --repository R --tag v0.1.0 --digest sha256:… [--dry-run]

Two files, four keys, one rule: inside `chart/values-default.yaml` only the keys
under the top-level `image:` block (`chart/values-default.yaml:25`) are touched.
The file has a second `repository:` further down — the curl sidecar at
`chart/values-default.yaml:349` — that a whole-file sed pass would also rewrite,
and the comment block at `chart/values-default.yaml:33-40` is the documentation
for *why* the digest key exists at all: it records the 2026-11-24 incident where a
fresh `:dev` push could not be rolled out because `pullPolicy: IfNotPresent` reused
the node's cached layer. Both survive because the edit is scoped to the block.

`--dry-run` prints a unified diff and writes nothing.
"""

import argparse
import difflib
import re
import sys


def rewrite_image(text, repository, tag, digest, label):
    """Replace repository/tag/digest inside the top-level `image:` block only."""
    m = re.search(r"(?m)^image:[ \t]*\n", text)
    if not m:
        sys.exit(f"{label}: no top-level `image:` block")
    rest = text[m.end():]
    # The block ends at the next column-0 key. Indented keys (`  pullPolicy:`) and
    # indented comments (`  # R11.16 / Q6: …`) are inside it, not after it.
    nxt = re.search(r"(?m)^[A-Za-z0-9_.-]+:", rest)
    end = m.end() + (nxt.start() if nxt else len(rest))
    body = text[m.end():end]
    # The tag is quoted because that is the form the file already uses (`tag: ""`);
    # repository and digest are not, matching `repository: ghcr.io/…` and `digest: ""`'s
    # non-empty rendering.
    for key, val in (("repository", repository), ("tag", f'"{tag}"'), ("digest", digest)):
        body, n = re.subn(rf"(?m)^([ \t]+{key}:)[ \t]*.*$", rf"\g<1> {val}", body, count=1)
        if n == 0:
            sys.exit(f"{label}: image block has no `{key}:` key")
    return text[:m.end()] + body + text[end:]


def rewrite_chart(text, version, label):
    """Set `version:` and `appVersion:` to the release version."""
    text, n = re.subn(r"(?m)^(version:)[ \t]*.*$", rf"\g<1> {version}", text, count=1)
    if not n:
        sys.exit(f"{label}: no `version:` key")
    text, n = re.subn(r"(?m)^(appVersion:)[ \t]*.*$", rf'\g<1> "{version}"', text, count=1)
    if not n:
        sys.exit(f"{label}: no `appVersion:` key")
    return text


def apply(path, new, dry_run):
    old = open(path).read()
    if new == old:
        print(f"    = {path} unchanged")
        return
    if dry_run:
        sys.stdout.writelines(
            difflib.unified_diff(
                old.splitlines(keepends=True), new.splitlines(keepends=True),
                fromfile=f"a/{path}", tofile=f"b/{path}",
            )
        )
    else:
        with open(path, "w") as fh:
            fh.write(new)
        print(f"    + wrote {path}")


def main():
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("--repository", required=True, help="image repository, e.g. host:5000/org/app")
    ap.add_argument("--tag", required=True, help="release tag, e.g. v0.1.0 (the `v` is stripped for Chart.yaml)")
    ap.add_argument("--digest", required=True, help="sha256:… — the immutable reference")
    ap.add_argument("--chart", default="chart/Chart.yaml")
    ap.add_argument("--values", default="chart/values-default.yaml")
    ap.add_argument("--no-chart", action="store_true", help="leave Chart.yaml's version alone")
    ap.add_argument("--dry-run", action="store_true", help="print a diff, write nothing")
    a = ap.parse_args()

    if not re.fullmatch(r"sha256:[0-9a-f]{64}", a.digest):
        sys.exit(f"--digest must look like sha256:<64 hex>, got {a.digest!r}")

    apply(a.values, rewrite_image(open(a.values).read(), a.repository, a.tag, a.digest, a.values), a.dry_run)

    if not a.no_chart:
        version = a.tag[1:] if a.tag.startswith("v") else a.tag
        apply(a.chart, rewrite_chart(open(a.chart).read(), version, a.chart), a.dry_run)


if __name__ == "__main__":
    main()
