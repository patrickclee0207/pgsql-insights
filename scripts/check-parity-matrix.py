import re, sys, pathlib, subprocess, inspect
if len(sys.argv) < 2:
    # The runner is scripts/check-parity-matrix.sh, which passes requirements.md. Called
    # bare, this raised IndexError and exited 1 -- a usage error wearing the exit code of a
    # failed gate, which is how a green tree got reported red (the coordinator ran
    # `python3 scripts/check-parity-matrix.py` with no argument on 2026-11-24 and read the
    # traceback as a gate failure). Usage exits 2, the code the GUARD paths already use for
    # "the table shape changed, not a pass"; 1 means the gate ran and found something; 0
    # means it ran and found nothing. Three states, three codes.
    print("USAGE: scripts/check-parity-matrix.sh"
          "  (or: python3 scripts/check-parity-matrix.py requirements.md)")
    sys.exit(2)
src = pathlib.Path(sys.argv[1]).read_text().splitlines()

def dump(items, render, cap=20):
    """Print at most `cap` rendered lines for `items`, then say how many it withheld.

    The finding-index line printed "25 rows never cited" and enumerated 20 of them with no
    line saying five were withheld, so the summary and the list under it disagreed and the
    output gave no hint (coordinator's finding, 2026-11-24). The cause was a bare
    `for t in uncited_f[:20]:` sitting under a summary that printed `len(uncited_f)`: a
    silent slice. The file had fifteen of them, measured at `e6a4921` (A3's S82: the row and this docstring
    both said seventeen, which is the number of data sets routed through `dump()`, not the number of
    bare slices; eighteen is the number of `dump()` call sites including the self-lint) -- and
    exactly one, `cite_bad`, which had
    its own `if len(cite_bad) > 40: print("  ... more")` two lines -- printed the remainder;
    the other sixteen truncated without saying so. This is that one line, generalised, and
    SLICE_LOOP_RE at the bottom fails the build on any new bare slice so the convention
    cannot rot back to one site out of seventeen.
    """
    items = list(items)
    # Arity dispatch: the converted call sites pass either a one-parameter lambda (the item is
    # the value: a finding id, an exemption key) or a lambda with one parameter per tuple field
    # (a citation is (file, line, id)). render(x) on a 3-tuple raises TypeError, and at the
    # commit that added this helper every multi-parameter site had an empty set, so the loop
    # body never ran and the crash waited until the first non-empty path_bad two commits later.
    # A helper whose broken branches are the ones no data exercised is the same failure as the
    # silent slice it replaced: the shape that is never executed is the one that is untested.
    n = len(inspect.signature(render).parameters)
    for x in items[:cap]:
        print(render(*x) if n > 1 else render(x))
    if len(items) > cap:
        print(f"  \u2026 {len(items) - cap} more not listed")

def split_row(line):
    if not line.startswith("|"): return None
    return [c.strip() for c in line.strip().strip("|").split("|")]

def clean(tok):
    tok = re.sub(r"\([^)]*\)", "", tok)   # drop (...) annotations
    return tok.replace("*", "").strip()   # drop emphasis markers

def split_tokens(cell):
    out, buf, depth = [], "", 0
    for ch in cell:
        if ch == "(": depth += 1
        elif ch == ")": depth = max(0, depth - 1)
        if depth == 0 and ch in ",·":
            out.append(buf); buf = ""
        else:
            buf += ch
    out.append(buf)
    return [t for t in (x.strip() for x in out) if t]

def expand(cell):
    out = []
    for tok in split_tokens(cell):
        tok = clean(tok)
        m = re.match(r"^(\d+)\.(\d+)([a-z])$", tok)          # 1.9b
        if m: out.append(f"{m.group(1)}.{m.group(2)}{m.group(3)}"); continue
        m = re.match(r"^(\d+)\.(\d+)$", tok)                  # 1.9
        if m: out.append(f"{m.group(1)}.{m.group(2)}"); continue
        m = re.match(r"^(\d+)\.(\d+)[–-](\d+)$", tok)         # 11.1-11.7 (same group)
        if m:
            for i in range(int(m.group(2)), int(m.group(3)) + 1): out.append(f"{m.group(1)}.{i}")
            continue
        m = re.match(r"^(\d+)\.(\d+)[–-](\d+)\.(\d+)$", tok)  # 1.1-1.9 (explicit group)
        if m and m.group(1) == m.group(3):
            for i in range(int(m.group(2)), int(m.group(4)) + 1): out.append(f"{m.group(1)}.{i}")
    return out

# §4 defined ids (def4: "8.6"-style) and the bare group ids they imply (groups: "R8")
in4, def4, groups = False, set(), set()
for line in src:
    if line.startswith("## 4."): in4 = True; continue
    if in4 and line.startswith("## ") and not line.startswith("## 4."): break
    if not in4: continue
    c = split_row(line)
    if c and re.match(r"^R\d+\.\d+[a-z]?$", c[0].replace("*", "")):
        tok = c[0].replace("*", "")
        def4.add(tok[1:])
        groups.add(tok.split(".")[0])   # "R8.6" -> "R8" (tok keeps the R; def4 strips it)

# §7.3 index  id -> set(phase-token)
def phase_tokens(phase):
    phase = clean(phase).replace("**", "")
    t = set()
    if "post-0.1" in phase: t.add("post-0.1"); phase = phase.replace("post-0.1", "")
    if "every phase" in phase: t.add("every phase")
    t |= set(re.findall(r"\b(\d+[ab]?)\b", phase))
    return t

index, in73 = {}, False
for line in src:
    if line.startswith("### 7.3"): in73 = True; continue
    if in73 and line.startswith("## ") and not line.startswith("### "): break
    if not in73: continue
    c = split_row(line)
    if not c or len(c) < 2 or not re.match(r"^R\d+$", c[0]): continue
    for part in re.split(r"[·]", c[1]):
        if "→" not in part: continue
        ids, phase = part.split("→", 1)
        ph = phase_tokens(phase)
        if not ph: continue
        for fid in expand(ids): index.setdefault(fid, set()).update(ph)

# §6 rows: id -> set(phase)  (per-id pairing keyed by ID, not by phase)
rows, in6 = [], False
for line in src:
    if line.startswith("## 6."): in6 = True; continue
    if in6 and line.startswith("## ") and not line.startswith("## 6."): break
    if not in6: continue
    c = split_row(line)
    if not c or len(c) != 5: continue
    if c[0] in ("Cloud SQL capability",) or set(c[0]) <= set("-"): continue
    rows.append((c[0], c[3], c[4]))

bad = []
for cap, reqcell, phasecell in rows:
    if reqcell in ("—", "") or phasecell in ("—", ""): continue
    reqs = re.findall(r"R\d+\.\d+[a-z]?", reqcell)
    if not reqs: continue
    per_id = {}
    for ph, rid in re.findall(r"(\d+[a-z]?)\s*\((R\d+\.\d+[a-z]?)\)", phasecell):
        per_id.setdefault(rid, set()).add(ph)
    tmp = phasecell
    bare = set()
    if "post-0.1" in tmp: bare.add("post-0.1"); tmp = tmp.replace("post-0.1", "")
    tmp = re.sub(r"\(R\d+\.\d+[a-z]?\)", "", tmp)
    bare |= set(re.findall(r"\b(\d+[ab]?)\b", tmp))
    for r in reqs:
        own = index.get(r[1:])
        if own is None:
            bad.append((cap, r, "NOT IN §7.3 INDEX", sorted(bare))); continue
        want = per_id.get(r, bare)
        if not want: continue
        if not (own & want or "every phase" in own):
            bad.append((cap, r, f"§7.3 {sorted(own)}", f"§6 {sorted(want)}"))

print(f"§4 defines {len(def4)} ids · §7.3 indexes {len(index)} ids · §6 rows {len(rows)}")
print("in §4 not in §7.3:", sorted(def4 - set(index)))
print("in §7.3 not in §4:", sorted(set(index) - def4))
# --- A3-Q1.2: the annotated-ID list, generated (was hand-maintained in §7.3's prose) ---
annotated = {}
# A3's S39: the list used to be print-only -- assigned, populated, printed, read by no check
# and not by the exit line, so a note the parser cannot read just made the line shorter.
# text_notes is the source side of the same count: every parenthesised note the §7.3
# cells contain, whether or not the parser managed to attach it to an id. A note in the
# text that reaches no id is now a failure rather than a shorter print.
text_notes = set()
a_line = False   # A3's S40: was assigned-only; the two reads added with it need an init
for line in src:
    if line.startswith("### 7.3"): a_line = True; continue
    # A3's S40: a_line used to be assigned and never read, so this loop walked every
    # `^R\d+$` row in the document -- Appendix A's change-log rows included, which
    # is why `(A3-M10)` at requirements.md:924 was being reported as a §7.3 note.
    # The two sibling parsers (:63 for §7.3's index, :77 for §6's rows) both close
    # their section with the same two lines; this one now does too.
    if a_line and line.startswith("## ") and not line.startswith("### "): break
    if not a_line: continue
    c = split_row(line)
    if not c or not re.match(r"^R\d+$", c[0]): continue
    for part in re.split(r"[·]", c[1]):
        if "→" not in part: continue
        ids, phase = part.split("→", 1)
        # Two placements, and the two forms name them differently. A scope-split attaches
        # the note to an id (`10.4 *(inventory columns)*`, `9.7 (partial)`); a re-validation
        # attaches it to the phase (`→ **1a** *(partial)*`) and applies to every id in the
        # part. The first version ran one findall over the whole part and applied every note
        # to every id, so `10.1, 10.2, 10.4 *(inventory columns)*, 10.12, 10.16 *(page,
        # sort)*` recorded `page, sort` on R10.1 and `inventory columns` on R10.16 -- a
        # cross product, not an attribution. Splitting on `·` alone wasn't enough either:
        # the ids side is comma-separated and `*(page, sort)*` contains a comma, so the
        # token boundary has to respect paren depth, which is what split_tokens does. The
        # first patch tried to do that with a regex over the whole ids string and matched
        # `4` where it meant `10.4` -- `\d+` gave back `10` at the first position that let
        # the rest of the pattern match, because the optional `(?:\.\d+[a-z])?` demands a
        # letter after the minor number and `10.4 ` has a space there.
        for tok in split_tokens(ids):
            m = re.search(r"\(([^)]*)\)", tok)
            note = m.group(1).strip() if m else ""
            if note:
                # Recorded before the expand() loop, so a note on a token that expands
                # to zero ids is still counted as present in the text -- which is the
                # only way the coverage check below can see it.
                text_notes.add(note)
                for fid in expand(tok):
                    annotated.setdefault(fid, set()).add(note)
        for note in (n.strip() for n in re.findall(r"\(([^)]*)\)", phase)):
            if not note: continue
            text_notes.add(note)
            for fid in expand(ids):
                annotated.setdefault(fid, set()).add(note)
print("annotated ids (generated):", ", ".join(f"{k}:{'/'.join(sorted(v))}" for k, v in sorted(annotated.items())) or "none")
gen_notes = {n for v in annotated.values() for n in v}
unbound_notes = sorted(text_notes - gen_notes)
print(f"annotation coverage: {len(text_notes)} notes in \u00a77.3 \u00b7 {len(gen_notes)} "
      f"attached to an id \u00b7 {len(unbound_notes)} unbound")
dump(unbound_notes, lambda n: f"  ({n}) is written in \u00a77.3 and attached to no id -- the parser cannot read it", cap=10)
print(f"mismatches: {len(bad)}")
for b in bad: print("  ", b)

# --- enforcement (added to A3's reference impl, which printed but always exited 0) ---
missing = sorted(def4 - set(index)) + sorted(set(index) - def4)
if not rows:
    print("GUARD: §6 parsed 0 rows — the table shape changed, not a pass")
    sys.exit(2)
if not def4:
    print("GUARD: §4 parsed 0 ids — the table shape changed, not a pass")
    sys.exit(2)

# --- citation check (A2's suggestion, accepted) --------------------------------------
# §5.1 rule 4 says requirement ids are the contract and that this script enforces it, but
# the enforcement only covered §4 vs §7.3 vs §6: an id cited anywhere *else* in the repo
# could be invented and nothing would notice. Two phantoms in one week — "R15.4"/"R15.5"
# in docs/licenses/README.md, and `coverage gate (R14.5)` in ci.yml (the gate is R11.11) —
# were both caught by reading, and reading is not a gate. So every R-id in the repo's
# tracked docs and config must be an id §4 defines, or a bare group id that §4 implies.
CITE_EXTS = {".md", ".yml", ".yaml", ".go", ".css"}
CITE_NAMES = {"Makefile", "makefile"}
# A6's ask, ruled report-only: path citations are parsed from more than .md. Kept separate
# from CITE_EXTS above (which gates the R-id scan) and from FINDING_EXTS below (the ledger
# scan) because the three scans have different scopes on purpose; .py is here so this file's
# own docstring cites get checked -- the gap A3's S118 names.
PATH_CITE_EXTS = CITE_EXTS | {".tsx", ".ts", ".py", ".json", ".sh"}
# Ids that are not §4 ids but are not inventions either, each with the reason it is exempt.
EXEMPT = {
    "R17": "§11 rule 4's ceiling — 'R17+' is the ban on minting past R16, not an id",
    "R18": "round-1 review numbering, folded into R1–R16",
    "R19": "round-1 review numbering, folded into R1–R16",
    "R20": "round-1 review numbering, folded into R1–R16",
    "R21": "round-1 review numbering, folded into R1–R16",
    "R22": "round-1 review numbering, folded into R1–R16",
    "R23": "A3's pre-taxonomy numbering; shipped as R11.16 (requirements.md:459)",
    "R24": "A3's pre-taxonomy numbering; shipped as R16.8",
    "R25": "A3's pre-taxonomy numbering; shipped as R14.9",
    "R9.9b": "retired letter-suffix alias of R9.11 (A3-N2); the spec's alias table at :902 lists it",
    "R10.4a": "v0.3.0 review's proposed split of R10.4; shipped unsplit",
    "R10.4b": "v0.3.0 review's proposed split of R10.4; shipped unsplit",
    "R15.4": "cited in docs/licenses/README.md only to record that it never existed",
    "R15.5": "cited in docs/licenses/README.md only to record that it never existed",
    # The same treatment the licenses README gets, applied to the sentence that describes it:
    # docs/agents.md §6 cites R8.12 to say it was a phantom, and the checker correctly refuses
    # to let an undefined id through just because the sentence about it is an apology.
    "R8.12": "cited in docs/agents.md §6 only to record that it never existed (shipped as R8.6)",
}
# \d{1,2} on both halves, not \d+: without the bound, the Cloud SQL research note's
# POSTGRES_$version.R20250727.00_14 reads as an id (the prototype's one false positive).
CITE_RE = re.compile(r"\bR(\d{1,2})(?:\.(\d{1,2})([a-z])?)?\b")

_tracked_cache = {}
def tracked_files(root):
    """Every tracked path, with a non-git fallback so the script still runs in an export.

    Memoized per root -- the S170 fix applied to the third cache. impl_docs()/spec_docs() are
    now called from eight sites and every call was a fresh `git ls-files` subprocess; the
    answer is constant for the life of the process either way.
    """
    key = str(root)
    if key not in _tracked_cache:
        try:
            out = subprocess.run(["git", "-C", str(root), "ls-files", "-z"],
                                 capture_output=True, check=True).stdout
            _tracked_cache[key] = [p for p in out.decode("utf-8", "replace").split("\0") if p]
        except Exception:
            _tracked_cache[key] = [str(p.relative_to(root)) for p in root.rglob("*")
                                   if p.is_file()
                                   and not {".git", "node_modules", "dist", "build"} & set(p.parts)]
    return _tracked_cache[key]

def cited_tokens(files):
    """(file, lineno, token) for every R-id-shaped string in the tracked files in scope."""
    out = []
    for rel in files:
        p = root / rel
        if not p.is_file(): continue
        if p.suffix not in CITE_EXTS and p.name not in CITE_NAMES: continue
        for n, line in enumerate(p.read_text(errors="replace").splitlines(), 1):
            for m in CITE_RE.finditer(line):
                out.append((rel, n, f"R{m.group(1)}"
                            + (f".{m.group(2)}{m.group(3) or ''}" if m.group(2) else "")))
    return out

root = pathlib.Path(sys.argv[1]).resolve().parent
files_all = tracked_files(root)
defined = {"R" + x for x in def4} | groups
cited = cited_tokens(files_all)
if not cited:
    print("GUARD: citation check found 0 ids — file discovery broke, not a pass")
    sys.exit(2)
cited_ids = {t for _, _, t in cited}
cite_bad = sorted({(f, n, t) for f, n, t in cited if t not in defined and t not in EXEMPT})
# An EXEMPT id that nobody cites is a dead exemption. The table is read at exactly one site —
# the filter above — so a key matching nothing is otherwise invisible and the table still looks
# populated while the check it performs has quietly stopped running. Failing here is the
# assertion form of the rule check_paths applies to PATH_EXEMPT: an exemption that would expire
# silently now leaves a red line saying so.
id_orphans = sorted(set(EXEMPT) - cited_ids)
print(f"citations: {len(cited_ids)} distinct ids across "
      f"{len({f for f, _, _ in cited})} files · {len(cite_bad)} not defined by §4 · "
      f"{len(id_orphans)} orphan exemptions")
dump(cite_bad, lambda f, n, t: f"  {f}:{n}: {t}", cap=40)
dump(id_orphans, lambda k: f"  orphan exemption: {k} — {EXEMPT[k]}")

# --- path citations (A4's chart/README.md find, generalised) -------------------------
# A `path:N` citation is only as durable as the file's line count. `ed58452` inserted 65
# lines at chart/README.md:93 and silently invalidated every number below the insertion;
# three of them survived two rounds of reading before A4's audit caught them, because a
# wrong number is still a plausible number. Three citation forms exist in the repo's prose
# and all three are checked:
#   A  `path:123` / `path:123-456`    — the number is attached to the path
#   B  `path` § "Heading" (:158-253)  — the durable form: the number must point at that heading
#   C  `:197`                         — bare, inherits the file from the line's first citation
# What fails the build: a resolvable path whose number is past the file's end (A, C), and a
# durable-form citation whose quoted heading is not the text at that line (B). An
# unresolvable path is reported but not failed — external file, deleted file and typo are
# not separable without a human. An ambiguous one (2+ matches) fails: len(r) >= 2 proves the
# name exists in the tree, so it cannot be external, and the defect is the cite itself. That is
# the same rule the orphan-exemption check states at :410-413, applied to the case it left out
# -- A3's S117, filed against e2c042b's statements.go:487 (no backticks: the cite is an exhibit, and unqualified `statements.go` is ambiguous between internal/collector and internal/store). docs/research/ is excluded from this half
# entirely: those notes cite the upstream projects' own files (postgres_exporter's
# README.md:310-321), which this repo's file list cannot resolve.
PATH_SKIP_DIRS = ("docs/research/",)
# Cited paths that are known-not-to-resolve, keyed on the (citing file, cited path) pair with
# the reason, mirroring EXEMPT above. Keyed on the pair, not the bare path string, and applied
# only while the path fails to resolve -- which since the ambiguity gate means 0 matches OR
# 2+ matches, not just 0: a quoted exhibit of a fixed ambiguous cite is unresolvable by
# design and needs the same keyed reason, or the gate fails on the row that documents the fix
# (A3's S116). If the repo ever gains a real references/components.md, IMPLEMENTATION.md's
# cite of it becomes checkable and gets checked, rather than being silently exempted forever.
# Without self-expiry the table is a standing warning that outlives its own reason -- how
# real findings get skipped.
PATH_EXEMPT = {
    ("docs/reviews/finding-index.md", "statements.go"):
        "S116's exhibit: the row quotes the bad cite verbatim to document the fix, and that basename "
        "matches internal/collector/statements.go and internal/store/statements.go, so the quoted "
        "form is unresolvable by design while the live reference at 1b11199:IMPLEMENTATION.md:1066 is now spelled and checked",
    ("IMPLEMENTATION.md", "references/components.md"):
        "the dataviz skill bundle's own file; the bundle is cited by absolute path + sha256 in the same cell (D12), so the relative form there refers outside this repo",
    ("docs/reviews/finding-index.md", "finding-index.md"):
        "S280's exhibit: S185's row quotes the cite verbatim as the one 41bc1a3 broke, and a basename is unresolvable at a rev (git show 41bc1a3:finding-index.md matches nothing; the file at that rev is docs/reviews/finding-index.md, which the same row spells out), so the quoted form is unresolvable by design while the live reference is checked",
    ("docs/implementation/decisions.md", "references/components.md"): "the dataviz bundle's own file, cited by absolute path + digest in the D12 cell; the bundle is empty as of 2026-11-28 (4934d59), so the path resolves to 0 permanently",
}
# The cited-path pattern, consumed by CITE_A and CITE_B below and by the link-label search in
# check_links; the dot-less names come from CITE_NAMES above, the same table that gates which
# files cited_tokens and finding_cites scan. Before this, P required a dot-extension, so
# `Makefile:58` was not citable -- registered for scanning but not for citing -- and the 8
# such citations in IMPLEMENTATION.md, requirements.md and docs/reviews/finding-index.md
# counted as nothing while the rows that contain them reported as resolving: A3's S113, whose
# block cited :328/:332/:486, the pre-edit positions of the three consumers named above.
P = ("(?:" + r"[A-Za-z0-9_./-]+\.(?:md|go|mod|sum|ya?ml|tsx?|json|sh|py|js|css)"
     + "|" + "|".join(re.escape(n) for n in sorted(CITE_NAMES)) + ")")
CITE_A = re.compile(r"`(" + P + r"):(\d+)(?:\s*[-–]\s*(\d+))?`")
# The colon inside the parens is part of the form (`… (:254)`), and it is load-bearing: the
# first version of this regex allowed only `(254)` and so matched none of the five citations
# that exist — a tier that could not fail, which is the defect this script exists to catch.
CITE_B = re.compile(r"`(" + P + r")`\s*§\s*\"([^\"]+)\"\s*\(\s*:(\d+)(?:\s*[-–]\s*(\d+))?")
CITE_C = re.compile(r"`:(\d+)(?:\s*[-–]\s*(\d+))?`")
# A3's S132: a cite can pin its line numbers to a commit -- `74485a4:cmd/pgsi/main.go:434`; 10 of
# them at `f3d319c` (9 in docs/reviews/finding-index.md, 1 in IMPLEMENTATION.md; 24 in this tree,
# as S132's own row cites six more). CITE_A requires the backtick immediately before the path, so
# the rev prefix consumed it and each counted as nothing while the row containing it reported as
# resolving. The prose spelling "`path:N` at `REV`" is a different case and was never blind: CITE_A
# matches its `path:N` half at the same offset (29 of 29 in this tree), so it is gated -- against
# HEAD's file rather than the rev the sentence names, and honouring that rev needs a fourth arm. A
# rev-prefixed cite is checked at `git show REV:path` and nowhere else: the worktree/index/HEAD
# disjunction exists to answer "which current version does this mean", and a cite that names a rev
# has answered it.
CITE_R = re.compile(r"`([0-9a-f]{7,40}):(" + P + r"):(\d+)(?:\s*[-–]\s*(\d+))?`")

_lines = {}
def lines_of(root, rel):
    # S170 (A5): keyed by (root, rel), not by rel. Every check takes root as a parameter and the
    # module runs main() at import, so a process that imports the checker from repo A and calls
    # it with root=B was grading A's content for every path B shares -- measured against this
    # file at 388c476: check_d_ids(root=<worktree at ebd286c>) returned (65, [], 171, []), A's
    # tuple, where that rev measured directly gives (61, [], 137, []); S172: 11/85 is the md subset.
    key = (str(root), rel)
    if key not in _lines:
        _lines[key] = (root / rel).read_text(errors="replace").splitlines()
    return _lines[key]

# --- the document set, per role -----------------------------------------------------------
# The two role documents are being decomposed into docs/ (the user's ruling, 2026-11-26):
# IMPLEMENTATION.md (1564 lines) splits into docs/implementation/** and requirements.md
# (940 lines) into docs/requirements/**. Every check that used to name one of those two files
# now asks one of these two resolvers instead, so the move itself needs no edit in this file.
#
# Union semantics is what makes this commit a no-op today: neither directory exists yet, so
# each resolver returns exactly its one root file and every number this script prints is
# byte-identical before and after (verified by diffing the gate's output at the parent commit).
# Union is also what makes it correct afterwards -- a phase file added under either directory is
# scanned the moment `git add` makes it tracked, with no registration step here to forget, which
# is the class of defect this whole file exists to catch (a check that quietly stops covering
# the thing it checks).
IMPL_ROOT_DOC, IMPL_DIR = "IMPLEMENTATION.md", "docs/implementation/"
SPEC_ROOT_DOC, SPEC_DIR = "requirements.md", "docs/requirements/"

def _doc_set(root, root_doc, prefix):
    """`root_doc` plus every tracked file under `prefix`: sorted, deduped, unreadable tolerated.

    A path that is listed but not on disk is dropped rather than raising, because `lines_of`
    would otherwise turn a half-finished `git mv` into a traceback -- exit 1, indistinguishable
    from a failed gate, which is the S119 usage-error class again.
    """
    tracked = set(tracked_files(root))
    cands = {root_doc} | {p for p in tracked if p.startswith(prefix)}
    return sorted(p for p in cands if p in tracked or (root / p).is_file())

def impl_docs(root):
    """Every document with the implementation role: IMPLEMENTATION.md + docs/implementation/**."""
    return _doc_set(root, IMPL_ROOT_DOC, IMPL_DIR)

def spec_docs(root):
    """Every document with the requirements role: requirements.md + docs/requirements/**."""
    return _doc_set(root, SPEC_ROOT_DOC, SPEC_DIR)

def _impl_lines(root):
    """[(path, lines)] for every implementation doc -- the shape all six impl-side checks want.

    One helper rather than six `try: lines_of(...)` blocks, so "missing files tolerated" is
    written once.
    """
    out = []
    for rel in impl_docs(root):
        try:
            out.append((rel, lines_of(root, rel)))
        except OSError:
            continue
    return out

# Cite-map. When a doc is decomposed, prose written while it was one file still cites the old
# path (requirements.md:459 -- unbackticked on purpose: S120's rule is that a backticked
# path:N inside a scanned file is itself a live cite, and this one is an example rather than a
# claim, so backticking it would add a number to the report-only tier and turn it red the day
# requirements.md shrinks below 459 lines), and so do ~40 commit messages. The dict maps a
# retired path to its successors; resolve_path consults it after the exact and same-directory
# arms and before the suffix scan, so a cite to a path that no longer exists still resolves to
# the file that inherited it. Seeded empty because nothing has been decomposed yet -- and it
# must stay empty until the move: an alias for a path that still exists is dead weight, since
# the exact arm answers that path first.
#
# A path with 2+ listed successors resolves to all of them, which check_paths grades as
# *ambiguous* and fails -- the honest answer for one line number that cannot live in two files
# at once. So the table maps each retired path to the single successor that carries the cited
# lines; where a doc splits into many, the move rewrites the cites (this table is for the
# residue), and the message tier gets MSG_CITE_DIR_EXEMPT below instead of an alias per path.
DOC_ALIASES = {}

# A3's S121: `lines_of` reads the worktree, so a cite whose target another slot has moved but
# not committed reads as blank -- a state no commit has ever had (observed three times in one
# hour: openapi_emit.go:163, pgxopener.go:135, database.go:236/240). `target_versions` returns
# every shippable version of a path -- worktree, index (`git show :path`), HEAD
# (`git show HEAD:path`) -- and check_paths accepts a cite that resolves in any of them. On a
# clean checkout the three are byte-identical, so this is a no-op in CI; it only stops a local
# run from reporting a transient. Called lazily from the content checks, so a cite that passes
# on the worktree costs no git call and the fast path is exactly as fast as before.
_git = {}
def _git_show(root, arg):
    key = (str(root), arg)  # S170: root is part of the key, same reason as lines_of
    if key not in _git:
        try:
            out = subprocess.run(["git", "-C", str(root), "show", arg],
                                 capture_output=True, check=True).stdout
            _git[key] = out.decode("utf-8", "replace").splitlines()
        except Exception:
            _git[key] = None
    return _git[key]

def target_versions(root, rel):
    """Every shippable version of a cited path: worktree, index, HEAD. Deduped by content."""
    vs = []
    try:
        vs.append(lines_of(root, rel))
    except OSError:
        pass
    for arg in (f":{rel}", f"HEAD:{rel}"):
        v = _git_show(root, arg)
        if v is not None and v not in vs:
            vs.append(v)
    return vs

def _norm_join(d, path):
    """`d` joined to `path` with `.` and `..` folded; "" when the join escapes the repo root.

    A3's S392: the same-directory candidate used to be only the string concatenation
    `f"{d}/{path}"`, which is what `git ls-files` prints for a sibling -- but `./x.tsx` became
    `web/src/pages/./x.tsx` and `../api/x.ts` became `web/src/pages/../api/x.ts`, and neither
    string is ever a key of `tracked_set`, because git prints normalised paths. So every
    relative-form cite fell through to the unique-suffix arm and resolved to nothing: 82 of the
    84 unresolvable non-md cites measured at `97ab5d5` were that one line, and each was a
    *correct* cite the parser could not resolve rather than a defect its owner could fix.

    `pathlib.PurePosixPath` is not enough -- it folds `.` and `//` but leaves `..` verbatim, so
    it fixes only the `./x` half of the class. This folds both, and returns "" for a join that
    walks above the root (`web/src/pages/../../../requirements.md`, which is not a path in the
    repo and must stay unresolvable rather than collapsing to `requirements.md`).
    """
    parts = []
    for p in (f"{d}/{path}" if d != "." else path).split("/"):
        if p in ("", "."):
            continue
        if p == "..":
            if not parts: return ""
            parts.pop()
        else:
            parts.append(p)
    return "/".join(parts)

def resolve_path(tracked, tracked_set, citing, path):
    """Exact, then same-directory (normalised, then raw), then unique suffix.

    [] = unresolvable, 2+ = ambiguous. The normalised candidate is checked ahead of the raw
    concatenation and the suffix scan, and it can only ever return a single path, so adding it
    turns `[]` into `[x]` without ever narrowing a 2+ suffix set the old code already returned
    -- which is what keeps the md tier's `0 ambiguous` intact while 82 cites stop being
    unresolvable. See A3's S392 above.
    """
    if path in tracked_set: return [path]
    d = str(pathlib.PurePosixPath(citing).parent)
    if d != ".":
        norm = _norm_join(d, path)
        if norm and norm in tracked_set: return [norm]
    cand = path if d == "." else f"{d}/{path}"
    if cand in tracked_set: return [cand]
    return [p for p in tracked if p.endswith("/" + path)]

FINDING_DOC = "docs/reviews/finding-index.md"
FINDING_ROW_RE = re.compile(r"^\|\s*(S\d{1,3})\s*\|")
REV_CELL_RE = re.compile(r"`([0-9a-f]{7,40})`")

def split_row_esc(line):
    return [c.strip() for c in re.split(r"(?<!\\)\|", line.strip().strip("|"))]

def finding_row_revs(root):
    """{lineno: rev} for every ledger row whose `filed in`/`fixed by` cells name a commit.

    A3's S121: the header freezes a row's cites at the rev the row names -- `filed in` first,
    `fixed by` only when `filed in` carries no rev -- and check_paths implemented none of it,
    reading the worktree for every tracked file. Defined here rather than in the finding
    section further down because check_paths calls path_citations long before that section.
    """
    out = {}
    try:
        lines = lines_of(root, FINDING_DOC)
    except OSError:
        return out
    for n, line in enumerate(lines, 1):
        if not FINDING_ROW_RE.match(line): continue
        cells = split_row_esc(line)
        for idx in (1, 4):                     # `filed in`, then `fixed by`
            if len(cells) > idx:
                r = REV_CELL_RE.findall(cells[idx])
                if r: out[n] = r[0]; break     # first cell with a rev wins
    return out

# The per-line grammar, factored out of path_citations by A3's S51 so the commit-message tier
# (check_commit_citations) grades the same four forms with one parser instead of a second copy
# that can drift. The tuple is (offset, kind, cited_path, start, end, heading, rev): `offset` is
# the match position in the line, kept so the C arm can take the line's *first* anchored cite the
# way CITE_C's rule requires; `heading` is populated only by form B, which asserts the target
# line's text; `rev` is the commit the cite pins its numbers to, or None for "the current file".
# Ordering is load-bearing: anchored matches sorted by offset, then the C matches, because
# check_paths' dump order -- and therefore the report a reviewer diffs -- follows this list.
def cites_in_line(line, row_rev=None):
    """Every citation on one line, as (offset, kind, cited_path, start, end, heading, rev).

    `row_rev` is A3's S121 inheritance: the rev a ledger row names in its `filed in`/`fixed by`
    cells, applied to that row's unrevved cites so a row documenting a fix is graded at the commit
    the row is about rather than at a file that has since moved. Cite forms that carry their own
    rev win over it.
    """
    a_matches = list(CITE_A.finditer(line))
    anchored = [(m.start(), "B", m.group(1), int(m.group(3)),
                 int(m.group(4) or m.group(3)), m.group(2), None)
                for m in CITE_B.finditer(line)]
    anchored += [(m.start(), "A", m.group(1), int(m.group(2)),
                  int(m.group(3) or m.group(2)), None, None)
                 for m in a_matches]
    # R: `REV:path:N`, added only where CITE_A did not already match the same backtick
    # pair, so the two arms cannot double-count one citation.
    a_spans = [(m.start(), m.end()) for m in a_matches]
    anchored += [(m.start(), "R", m.group(2), int(m.group(3)),
                  int(m.group(4) or m.group(3)), None, m.group(1))
                 for m in CITE_R.finditer(line)
                 if not any(m.start() < e and s < m.end() for s, e in a_spans)]
    anchored.sort()
    if row_rev is not None:            # A3's S121: the row's rev pins its unrevved cites
        anchored = [(o, k, p, s, e, h, rv if rv is not None else row_rev)
                    for o, k, p, s, e, h, rv in anchored]
    out = list(anchored)
    if anchored:                       # C: bare `:N` inherits the line's first path+rev
        first = anchored[0]
        out += [(m.start(), "C", first[2], int(m.group(1)),
                 int(m.group(2) or m.group(1)), None, first[6])
                for m in CITE_C.finditer(line)]
    return out

def path_citations(root, tracked):
    """(file, lineno, kind, cited_path, start, end, heading, rev, offset) for every citation
    in scope. The trailing offset (A3's S257) is the character index the cite starts at in its
    line, so the content tier can bind a claim to the one cite being graded instead of to
    every cite on the line.

    `rev` is the commit a cite pins its line numbers to, or None when it means "the current
    file". A3's S132: CITE_C used to inherit only the *path* from the line's first anchored cite,
    so on a row whose `filed in` column pins the rev, the bare `:N` cites were checked against
    HEAD -- and a row documenting a fix that deleted the line it quotes went red the moment any
    commit shifted that file. The rev is now inherited with the path.

    A3's S121, the other half of the same rule: a cite on a ledger row with no rev of its own
    inherits the rev its own row names, so `check_paths` checks the row at the commit the row
    was filed against instead of at the worktree. Rows that name no rev at all (S33, S51) get
    None and keep being checked against the current file, which is what "the author's word"
    means when there is no commit to pin them to."""
    out = []
    row_revs = finding_row_revs(root) if FINDING_DOC in set(tracked) else {}
    for rel in tracked:
        if pathlib.PurePosixPath(rel).suffix not in PATH_CITE_EXTS or rel.startswith(PATH_SKIP_DIRS): continue
        for n, line in enumerate(lines_of(root, rel), 1):
            for off, k, p, s, e, h, rv in cites_in_line(
                    line, row_revs.get(n) if rel == FINDING_DOC else None):
                out.append((rel, n, k, p, s, e, h, rv, off))
    return out

# The content checks, factored out of check_paths by A3's S51 so a cite in a commit message is
# graded by the same code as a cite in a markdown file. `target` is the resolved path (or
# `rev:path` for a rev-pinned cite) named in the failure string; `vs` is every readable version of
# it, which is one version for a rev-pinned cite and up to three for an unrevved one.
def grade_cite(kind, path, s, e, head, target, vs, claims=()):
    """Why this cite is wrong, or "" when it is right.

    Three offset checks, in this order: a range whose end precedes its start (A3's S133 -- the two
    content checks were `e > len(v)` and `v[s-1]` non-blank, so cmd/pgsi/main.go:790-756
    (de-backticked per S120: a backticked path:N in a checked file is itself a live cite, and this
    one is the exhibit, not a reference) passed on both numbers existing and nothing
    compared the two; that form is a collapsed moved-address pair, S52 wants two cites each with
    its own rev, and the assertion makes the collapse fail), then the end line existing in every
    version, then A3's S118 blank-start rule -- a blank line cannot be what a cite names. Form B
    additionally asserts the target line's heading text, which is the whole point of the durable
    form; a B cite that matches the grammar but quotes the wrong heading is a wrong cite, not a
    formatting nit.

    A3's S257 adds the fourth check, for form A only: `claims` is the set of strings the citing
    text asserts live at `path:s`, and the cited lines have to contain one of them. Until now form
    A -- 3164 of the repo's 3091-ish path cites -- was graded on offsets alone, so a number that
    pointed at a real, non-blank, unrelated line was a pass; that is the class S254 rows are made
    of, and `Makefile:372` citing `release.yml:190` for a step at :207 stayed green on every tree
    that carried it. `claims` is empty for a cite the grammar binds to no claim (see `claims_for`),
    which is what stops the tier over-rejecting prose cites: the tiering is what lets the check be
    strict without being wrong.
    """
    if s > e:
        return f"{path}:{s}-{e} — end precedes start"
    if not vs:
        return f"{path}: no readable version"
    for v in vs[:1]:                           # A3's S275: grade the current copy only
        if e > len(v):
            why = f"{path}:{s}-{e} — {target} has {len(v)} lines"
        elif not v[s - 1].strip():             # A3's S118: a blank line cannot be what a cite names
            why = f"{path}:{s} is blank"
        elif kind == "B":                      # the durable form asserts the heading
            actual = re.sub(r"^#+\s*", "", v[s - 1]).strip()
            if not v[s - 1].startswith("#"):
                why = f"{path}:{s} is not a heading ({actual[:48]!r})"
            elif actual != head.strip():
                why = f"quotes {head!r}, {path}:{s} reads {actual!r}"
            else:
                why = ""; break
        else:
            why = ""
            # A3's S257: the offsets are right, so grade what the citing text claims is there.
            if claims and not any(tok in "\n".join(v[s - 1:e]) for tok in claims):
                why = (f"{path}:{s}-{e} — cited lines hold none of "
                       f"{', '.join(claims[:3])} (S257 content tier)")
            break
    return why

# A3's S257: which strings a citing line asserts live at the cite it just wrote.
#
# The grammar binds a claim to a *specific* cite in exactly two shapes, and both are the shapes
# the repo already uses to name a symbol: a backticked parenthetical after it (`client.ts:88`
# (`FixtureName`)) and a backticked span immediately before it (`dto.QueriesResponse` at
# `internal/api/dto/queries.go:248`). Everything else on a line -- a sha, an R-id, a finding id, a slot name, a
# bare path, prose -- is graded by its own tier (check_id_cites, FINDING_CITE_RE, check_links),
# so re-grading it here would duplicate coverage, not add it. A cite with no bound claim abstains
# and keeps offset-only grading: 2388 of the 3164 form-A cites, measured over the whole tree. The
# header route's own ruling is why the parenthetical is worth checking at all -- `docs/agents.md`
# records that the annotation "adds a claim the checker never verifies", and this is the checker
# starting to verify it.
CLAIM_PAREN = re.compile(r"^\s*\(([^()\n]{2,80})\)")
CLAIM_ADJ = re.compile(r"(?:`([^`\n]{3,})`|\"([^\"\n]{3,})\")[ ,()]*$")
IDENT_SHAPE = re.compile(r"^[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*(?:\(\))?$")
# A3's S391: `MAP["key"]` -- a claim that names a member of a map by subscript. IDENT_SHAPE
# cannot carry it (brackets and quotes are outside its grammar), so _claim_forms needs its own.
SUBSCRIPT_CLAIM = re.compile(r'^([A-Za-z_][A-Za-z0-9_]*)\[\s*["\']([^"\']+)["\']\s*\]$')
SHA_ONLY = re.compile(r"^[0-9a-f]{7,40}$")
RID_ONLY = re.compile(r"^R\d+(?:\.\d+)?$")
# S257/S272's third arm, and the fix for the seven content failures the form-C patch produced that
# were the checker's fault rather than the prose's. CLAIM_ADJ's suffix class is `[ ,()]*`, which lets
# the match walk *through* a closing paren into a parenthetical that belongs to the previous cite:
# `internal/collector/events_test.go:157` (`d.Name` vs `CollectorK8sEvents`), `:160` ... binds
# `CollectorK8sEvents` to `:160`, whose own line is a comment about `d.Interval` -- and
# `K8sEventsInterval`, imported the same way for `:164`, exists nowhere in the file, so no address
# could ever have satisfied it. A parenthetical is the preceding cite's annotation, never the next
# cite's claim, so the spans come out of the prefix before the adjacent-string search runs. That
# fixes `:160`/`:164`/`:168`/`:174` (S243), `:105`/`:113` (S59 -- the first bound the revish
# `985383d^`, which SHA_ONLY misses because of the caret), and `:178` (R4.6). Stripping them with a
# regex then over-corrected one cite in the other direction -- `docs/reviews/finding-index.md:364`'s
# `internal/kube/client.go:300` sits *inside* a parenthetical, and cutting the nested
# `(kc.GetDirect, ...)` out of the quoted call expression left the bare
# `collector.NewEventsCollector`, a string that belongs to the earlier `cmd/pgsi/main.go:1330` -- so
# the parens come out only where they are not inside a quoted string.
def _adj_source(line, start):
    """The text CLAIM_ADJ may read as the claim of the cite that starts at `start`.

    One rule, two shapes: a parenthetical annotates the cite it follows and never the one it
    precedes, so a closed span left of a cite is stripped before the adjacent-string search -- but a
    parenthesis inside a backtick-quoted string is part of that string, not a span, and stripping it
    there shortens the string instead of removing it (a call expression `f(a)` becomes the bare name
    `f`, which then gets bound to whichever cite follows). The walk rebuilds the prefix, skipping
    every `(...)` it finds outside a quoted region and keeping quoted regions whole.
    """
    out = []
    i = 0
    quoted = False
    while i < start:
        c = line[i]
        if c == "`":
            quoted = not quoted
            out.append(c)
            i += 1
            continue
        if not quoted and c == "(":
            j = line.find(")", i + 1, start)
            if j != -1:
                i = j + 1                      # a closed span: it annotates an earlier cite
                continue
        out.append(c)
        i += 1
    return "".join(out)
FID_ONLY = re.compile(r"^(?:A[1-6]'s\s+)?S\d+$|^A[1-6]$")
PATH_ONLY = re.compile(rf"^(?:{P})$")

# A3's S257: cites whose offsets are right but whose bound claim the cited lines cannot satisfy.
# PATH_EXEMPT cannot hold these -- it is keyed (citing file, cited path) and exempts a cite
# wholesale, so a key there would also stop grading the *offsets* of every other cite between the
# same pair. This table is keyed (citing file, cited path, "start-end"): one row per cite, and a
# row silences the content check only (check_paths passes claims=() for it and grades the offsets
# as usual). Generated from the tier's own measurement rather than hand-written, the way
# MSG_CITE_EXEMPT was (S155's rule), each row naming why the claim cannot be met at the line the
# cite names; correcting the cite means deleting its row.
CONTENT_EXEMPT = {
    ("docs/reviews/finding-index.md", "chart/values.yaml", "31-31"):
        "the row's `REPO` is the env var the finding discusses, not a key in the chart: the string "
        "is nowhere in chart/values.yaml at 2fbe806, whose :31 is `# Empty → Chart.AppVersion. CI "
        "sets this to the git SHA tag (R11.16).`",
    ("requirements.md", "internal/api/promql_catalogue.go", "60-60"):
        "the spec's metric-name template `system.<metric>` has no single site in the catalogue: :60 "
        "declares `FamilySystem = \"system\"`, the family half of the template, and the metric names "
        "are assembled per metric from it",
    # The nine rows below are cites in files this slot does not own -- the roster doc, the phase
    # records, the deviations mirror -- so they are exempted here rather than retargeted, and each
    # reason names the line the cite should carry so the owner's fix deletes the row.
    ("IMPLEMENTATION.md", "internal/api/dto/queries.go", "235-235"):
        ":235 is the quoted alias line `// `QueriesEnvelope = Envelope[QueryView]` up to the commit "
        "that adopted this`; the type the row names, `dto.QueriesResponse`, is declared at :219",
    ("docs/implementation/deviations.md", "internal/api/dto/queries.go", "235-235"):
        "the same cite as IMPLEMENTATION.md:259's row and the same reason: the alias line at :235, "
        "the type at :219",
    ("docs/agents.md", "scripts/check-parity-matrix.py", "271-277"):
        "the roster doc cites `tracked_files()` at a range that is now the body of another function "
        "(`:271` is `try:`); the declaration is `def tracked_files(root):` at :262",
    ("docs/implementation/phases/phase-2.md", "cmd/pgsi/main.go", "1313-1313"):
        ":1313 is `// SQLConfig.withDefaults: correct defaults, unreachable by config, which is`; the "
        "cited `newRegistry` is declared at :1324",
    ("docs/implementation/phases/phase-2.md", "internal/collector/events_test.go", "164-164"):
        ":164 is `// the old one silently passed.`; the cited `SourceK8sEvents` is at :113 "
        "(`Source:    SourceK8sEvents,`) and nowhere near :164",
    ("docs/implementation/phases/phase-3.md", "internal/store/store.go", "151-208"):
        "the range opens on `// ApplicationTagSource is R3.13's `--application-tag-source`` while the "
        "claim is `RecordClientAddress`, declared at :145 and :149 -- the range is six lines late",
    ("docs/implementation/phases/phase-4.md", "internal/api/dto/queries.go", "624-624"):
        "the string `TagsSource` exists nowhere in internal/api/dto/queries.go at the worktree (grep "
        "count 0), so no line of that file can satisfy the claim; :624 is `type TagView struct {`",
    ("docs/implementation/phases/phase-6-record-r3.10.md", "internal/collector/statements.go", "511-511"):
        "the record's `COMMIT` is SQL uppercase and the file has no uppercase COMMIT token (grep count "
        "0); :511 is `// R3.10: plans are captured here, on this transaction and before the commit`, "
        "which says the word in prose and in lowercase",
    ("docs/implementation/phases/phase-8.md", "internal/collector/bloat.go", "258-258"):
        ":258 is `Cost:      CostStandard,`; the claim is the lowercase string `standard`, which the "
        "identifier does not contain (capital S) and the file writes only in comments (:23)",
}

def _claim_forms(sp):
    """Every spelling the same claim takes at its target.

    `dto.QueriesResponse` written at a call site is declared `QueriesResponse` (the `dto.` is the
    caller's package qualifier, absent from the declaration), `Envelope<UserView>` contains the
    two names it composes, and `tracked_files()` is the call form of a declaration written
    `tracked_files(root)`. Without the expansion the tier rejects correct cites for the shape of
    how they were written, which is the over-rejection half of S257's failure scenario.
    """
    forms = {sp}
    if "<" in sp:
        forms |= {g.strip() for g in re.split(r"[<>]", sp) if g.strip()}
    for g in list(forms):
        if g.endswith("()"):
            forms |= {g[:-2] + "(", g[:-2]}
        if IDENT_SHAPE.match(g) and "." in g:
            forms.add(g.rsplit(".", 1)[-1])
        # A3's S391: `DEFAULTS["active-queries"]` is the map-qualified spelling of the *key*,
        # exactly as `dto.QueriesResponse` is the package-qualified spelling of the declaration
        # `QueriesResponse` and `Envelope<UserView>` is the composite spelling of its members.
        # Without this arm the tier grades the cite against the whole subscript string, which
        # no line of web/src/components/ColumnMenu.tsx contains -- the map is declared at :56
        # and each key sits on its own line (`"active-queries": [`) -- so two correct cites
        # (web/src/pages/ActiveQueries.test.tsx:89, web/src/pages/WaitEvents.tsx:87) were
        # graded wrong for the shape of how they were written. Ruled on A4's routing: the
        # citations are right and the extractor was the defect; the alternative was a
        # CONTENT_EXEMPT row, which deletes the claim and stops grading them at all.
        m = SUBSCRIPT_CLAIM.match(g)
        if m:
            forms.add(m.group(2))
    return sorted(forms)

def claims_for(line, off, kind, path, s):
    """The claim the text at `line[off:]` makes about the cite it starts there -- () for none; A3's S401 rules the else arm below."""
    if kind == "A":
        m = CITE_A.match(line, off)
        if m is None or m.group(1) != path or int(m.group(2)) != s:
            return ()                    # the offset no longer addresses this cite: nothing to bind
    elif kind == "C":
        # S257. Form C used to end its grading at the offset: `cites_in_line` hands it a path and a
        # rev inherited from the line's first anchored cite, grade_cite checked the three offset rules
        # against that target, and the claim sitting next to it was never read -- so `:110`
        # (`DefaultPlanRetention`) passed on a non-blank line 110 whatever the parentheses claimed.
        # B still asserts a heading and is graded there, not here.
        m = CITE_C.match(line, off)
        if m is None or int(m.group(1)) != s:
            return ()                    # the offset no longer addresses this cite: nothing to bind
    else:
        return ()                        # B asserts a heading, graded by the heading arm of grade_cite
    out = []
    g = CLAIM_PAREN.match(line[m.end():])
    if g:
        sp = g.group(1).strip().strip("`").strip()
        if (IDENT_SHAPE.match(sp) and not SHA_ONLY.match(sp)
                and not RID_ONLY.match(sp) and not FID_ONLY.match(sp)):
            out = _claim_forms(sp)
    if not out:
        g = CLAIM_ADJ.search(_adj_source(line, m.start()))
        if g:
            sp = (g.group(1) or g.group(2)).strip()
            # A slash makes the string a directory, not a symbol: PATH_ONLY cannot catch it (the
            # pattern requires an extension) and this tier cannot grade it (a directory's contents
            # are not lines of the cited file), so `requirements.md:78`'s `internal/collector/`
            # ahead of `activity.go:272` was an over-rejection -- the cite is right and the string
            # names a package. check_links owns link targets; this tier owns symbol names.
            if (":" not in sp and "/" not in sp and not SHA_ONLY.match(sp)
                    and not RID_ONLY.match(sp) and not PATH_ONLY.match(sp)
                    and " " not in sp):
                out = _claim_forms(sp)
    return tuple(out)

def check_paths(root, tracked):
    checked, code_checked, bad, unresolved, ambiguous, exempt = 0, 0, [], [], [], 0
    pairs = set()                                  # every (citing file, cited path) it found
    # S257's orphan rule for the content table: a key that matches no citation is a dead exemption.
    # Collected from the cite itself, before the resolution branches, so a cite that fails to
    # resolve still keeps its content key alive.
    content_pairs = set()
    tset = set(tracked)
    for rel, n, kind, path, s, e, head, rev, off in path_citations(root, tracked):
        pairs.add((rel, path))
        ck = (rel, path, f"{s}-{e}")               # per-cite key of CONTENT_EXEMPT
        if ck in CONTENT_EXEMPT:
            content_pairs.add(ck)
        # A3's S257: the citing line, which path_citations read to find this cite in the first
        # place (lines_of is memoized, so this is a dict hit, not a second read).
        citing = lines_of(root, rel)[n - 1]
        if rev is not None:
            # A3's S132: a rev-prefixed cite names its own version, so the tracked-set resolution
            # and the worktree/index/HEAD disjunction both do not apply -- the path is taken
            # verbatim and read at that commit only.
            target = f"{rev}:{path}"
            v = _git_show(root, target)
            if v is None:
                # A3's S120/S121: the exemption table used to be consulted only in the else
                # branch, so a path that is exempt because it is ambiguous stopped being exempt
                # the moment it gained a rev. S120's statements.go:487 (de-backticked per the S120 precedent for this exact mention) is exempted for naming
                # two files (internal/collector and internal/store); inheriting `aa41bac` from
                # its row made the cite read `aa41bac:statements.go`, which exists at no rev.
                if (rel, path) in PATH_EXEMPT:
                    exempt += 1; continue
                unresolved.append((rel, n, kind, target, 0)); continue
            vs = [v]
        else:
            r = resolve_path(tracked, tset, rel, path)
            if (rel, path) in PATH_EXEMPT and len(r) != 1:
                exempt += 1; continue          # exempt only while it still fails to resolve
            if len(r) == 0:
                unresolved.append((rel, n, kind, path, 0)); continue
            if len(r) > 1:                     # the cite under-specified a path the repo has 2+ of
                ambiguous.append((rel, n, kind, path, len(r))); continue
            target = r[0]
            # A3's S121: resolve the target across every shippable version, not just the worktree.
            vs = target_versions(root, r[0])
        checked += rel.endswith(".md"); code_checked += not rel.endswith(".md")
        # A CONTENT_EXEMPT cite loses its claim and nothing else: the offsets still get graded, so
        # an exemption can never hide a wrong line number (S257).
        why = grade_cite(kind, path, s, e, head, target, vs,
                         () if ck in CONTENT_EXEMPT else claims_for(citing, off, kind, path, s))
        if why:
            bad.append((rel, n, kind, why))
    return checked, code_checked, bad, unresolved, ambiguous, exempt, pairs, content_pairs

# A4's L1, applied to this half too: gate on the file set, not on the per-half count. A repo
# with markdown but zero path citations is legal, and "file discovery broke" is false when
# discovery worked and simply found nothing to check.
scanned_md = sum(1 for rel in files_all
                 if rel.endswith(".md") and not rel.startswith(PATH_SKIP_DIRS))
if not scanned_md:
    print("GUARD: no scannable markdown — file discovery broke, not a pass")
    sys.exit(2)
_c, _cc, _bad, _unres, _amb, _ex, cited_pairs, content_pairs = check_paths(root, files_all)
# A6's ask, ruled report-only first: .md cites gate the build exactly as before; .go/.ts/
# .tsx/.py/.yaml/.json cites are parsed, counted and printed but kept out of the exit tuple
# -- the shape `unresolved` had before `ambiguous` was promoted (S117's fix), which is how a
# check gets proven against real data before it gets to fail a build.
# A3's S343 promoted it at `3e898a0`: the tier is graded now, against the baseline table below,
# so "report-only" no longer describes it and the label says `baselined, graded`.
_md = lambda xs: [x for x in xs if x[0].endswith(".md")]
_code = lambda xs: [x for x in xs if not x[0].endswith(".md")]
checked_path, code_checked = _c, _cc
path_bad, code_bad = _md(_bad), _code(_bad)
# A3's S196: this line used to read `unresolved, code_unres = _unres, _code(_unres)`, so the
# graded line's `unresolvable` column was the global list while its two neighbours were md-only
# -- 33 non-md unresolved cites inflated the md count at `ab3e144`'s extract (1034 printed where
# the md-only value is 1001) and the non-md line, which had no unresolvable column, never showed
# them. Measured and filed by A4; the fix makes the column mean what its neighbours mean.
unresolved, code_unres = _md(_unres), _code(_unres)
ambiguous, code_amb = _md(_amb), _code(_amb)
exempt_path = _ex

# A PATH_EXEMPT key that matches no citation is a dead exemption — the table is read at one
# site, so an orphan key is invisible and the check it performs has quietly stopped running.
# Unlike an external path (reported, not failed: external/deleted/typo aren't separable), an
# orphan key is unambiguous, so it fails.
path_orphans = sorted(set(PATH_EXEMPT) - cited_pairs)
# S257's table gets the same rule: a (file, path, "s-e") key that matches no citation is dead, and
# in a table generated from a measurement that means the cite was corrected without deleting row.
content_orphans = sorted(set(CONTENT_EXEMPT) - content_pairs)
print(f"path citations: {checked_path} resolved · {len(path_bad)} wrong · "
      f"{len(unresolved)} unresolvable (reported, not failed) · "
      f"{len(ambiguous)} ambiguous (failed) · {exempt_path} exempt · "
      f"{len(content_pairs)} content-exempt · "
      f"{len(path_orphans)} orphan exemptions")
dump(path_bad, lambda f, n, kind, msg: f"  {f}:{n} [{kind}] {msg}")
# A3's S196: the unresolvable column is new here. Before it, a non-md cite that failed to
# resolve appeared only in the graded line -- where it was counted as if it were an md cite --
# and in the dump below, capped at 10.
# A3's S343: this tier could not fail a build. `code_bad`, `code_amb` and `code_unres` were
# computed, printed and then left out of the rc expression, so the line read `55 wrong` at
# `3e898a0` while the gate printed rc=0 -- a checker that cannot go red is a comment, and the
# class of defect it hides is exactly the one this slot exists to file. The fix grades the tier
# instead of narrowing what the tool parses: CODE_CITE_BASELINE freezes the per-file counts
# measured at `3e898a0` (55 wrong / 2 ambiguous / 84 unresolvable across 135 files) and a file
# whose count exceeds its row -- or that has a defect and no row -- is a new defect and fails.
# Same grandfathering shape as WIDTH_EXEMPT at :1242 ("holds the pre-existing rows the first run
# found, so the check gates on new") and the same staging as S117's `unresolved` (print, prove,
# promote). Narrowing the parser instead -- dropping .go/.ts/.tsx/.py/.json/.sh from
# FINDING_CITE_RE/CITE_EXTS -- would have thrown away the 1 331 citations that tier checks to
# hide 141 bad ones, and 141 is the number a docs-only commit cannot fix in files owned by A1,
# A2 and A6. Clearing a baselined defect needs no ceremony: delete the file's row and the count
# drops with it, so the table drains instead of growing (A3's S407's exact rule, applied here).
CODE_CITE_BASELINE = {
    # api/openapi.yaml's (0, 1, 0) row drained: its one ambiguous cite now resolves.
    # scripts/cardinality-check.py: (1, 0, 0) row drained; measured (0, 0, 0) 2026-12-18.
    # scripts/check-parity-matrix.py: (0, 1, 0) drained -- the :694 cite now names its package.
    "scripts/recrawl-cites.py": (0, 0, 2),
    # web/src/pages/Alerts.test.tsx: (2, 0, 0) row drained; measured (0, 0, 0) 2026-12-18.
    # web/src/pages/Alerts.tsx: (3, 0, 0) row drained; measured (0, 0, 0) 2026-12-18.
    # web/src/pages/EventsTimeline.test.tsx: (4, 0, 0) row drained; measured (0, 0, 0).
    # web/src/pages/Poolers.test.tsx: (2, 0, 0) row drained; measured (0, 0, 0) 2026-12-18.
    # web/src/pages/Poolers.tsx: (4, 0, 0) row drained: this commit's POOLER_LABELS cite.
}

def _code_counts(bad, amb, unres):
    out = {}
    for xs, i in ((bad, 0), (amb, 1), (unres, 2)):
        for t in xs:
            row = list(out.get(t[0], [0, 0, 0]))
            row[i] += 1
            out[t[0]] = tuple(row)
    return out

_code_actual = _code_counts(code_bad, code_amb, code_unres)
code_new = sorted(f for f, a in _code_actual.items() if a != CODE_CITE_BASELINE.get(f, (0, 0, 0)))
print(f"  non-md path citations (baselined, graded): {code_checked} checked · "
      f"{len(code_bad)} wrong · {len(code_amb)} ambiguous · "
      f"{len(code_unres)} unresolvable · {len(code_new)} file(s) above baseline (failed)")
dump(code_bad, lambda f, n, kind, msg: f"  {f}:{n} [{kind}] {msg}", cap=10)
dump(code_new, lambda f: f"  {f}: {_code_actual[f]} actual vs {CODE_CITE_BASELINE.get(f, (0, 0, 0))} baselined", cap=10)
dump(unresolved, lambda f, n, kind, path, n_alt: f"  {f}:{n} [{kind}] unresolved: {path} ({n_alt} match{'es' if n_alt != 1 else ''})", cap=10)
dump(ambiguous, lambda f, n, kind, path, n_alt: f"  {f}:{n} [{kind}] ambiguous: {path} ({n_alt} matches)", cap=10)
dump(code_amb, lambda f, n, kind, path, n_alt: f"  {f}:{n} [{kind}] ambiguous: {path} ({n_alt} matches)", cap=10)
dump(code_unres, lambda f, n, kind, path, n_alt: f"  {f}:{n} [{kind}] unresolved: {path} ({n_alt} match{'es' if n_alt != 1 else ''})", cap=10)
dump(path_orphans, lambda k: f"  orphan path exemption: {k[0]} -> {k[1]} — {PATH_EXEMPT[k]}")
dump(content_orphans,
     lambda k: f"  orphan content exemption: {k[0]}:{k[2]} -> {k[1]} — {CONTENT_EXEMPT[k]}")

# A3's S402 (ruled 2026-12-16, prose under requirements.md R14.4): a cite into a *generated*
# file carries its rev, in every file type, and this is the tier that enforces it. The rule's
# author-side half was rule 1's fifth mode (`docs/agents.md:258`) and the phase-row half was the
# 2026-11-26 R14.4 ruling; neither reached a cite in a `.ts` or a `.go`, so `60cedf8` added ~100
# lines to `api/openapi.yaml` and broke four cites in `web/src` that `c0a5cd5` then had to chase.
# That chase is the recurring cost being paid here: an unrevved cite into a generated file is
# correct until the next regeneration and wrong after it, and the `path citations ... N wrong` tier
# only notices at the *next* regeneration, in the face of whoever caused that one. This tier moves
# the failure to the commit that writes the cite.
#
# The target set is a table, not an inference. `api/openapi.yaml` is the only generated artefact
# in the tree with line-numbered cites at all: `deploy/plain-yaml/all.yaml` (11 commits) has 12
# cites and none carries a line number, `docs/licenses/go-dependencies.txt` and
# `web-dependencies.txt` are cited 3 times, all path-only, and `web/dist/assets/index.js` (45
# commits) is never cited by line -- a path-only cite cannot go stale, so those need no rev and
# this table correctly says nothing about them. A generated file gains a row here when someone
# first cites it by number, which is the moment the exposure becomes real rather than theoretical.
GENERATED_CITED = {"api/openapi.yaml": "generated from internal/api/openapi_annotations.go"}

# Grandfathered, measured, and draining -- the CODE_CITE_BASELINE shape one tier over: existing
# unrevved cites are counted per file and a file whose measured actual is not exactly its row
# fails, so the rule binds new cites immediately while the existing set shrinks as each owner
# sweeps. A3's S415: the claim that the ledger needs no row was false -- `finding_row_revs`
# pins only rows whose `filed in`/`fixed by` cells carry a sha, so a row reading `this review`
# or `this commit` yields none and its cites into a generated target land here unrevved.
# A3's S407: a row above the actual is silent, so the seven drained entries (A4's five from
# `7e18f33`, A6's two from `5c0fb31`) are deleted. A3's S408: resolve the path before matching.
UNREVVED_GENERATED_BASELINE = {
    "cmd/pgsi/main.go": 3,                              # A1
    "scripts/latency-check.py": 0,                      # A3 (S402 sweep; was 2)
    "web/src/pages/Poolers.tsx": 0,                     # A6, relative spelling (S408)
    "web/src/pages/Alerts.tsx": 0,                      # A6, relative spelling (S408)
    "web/src/pages/Poolers.test.tsx": 0, "web/src/pages/Alerts.test.tsx": 0,   # A6 (S408)
    "docs/reviews/finding-index.md": 1,                 # A3 (S412 row; S409 revved by dfd1d3a)
}
ug_actual = {}
for _f, _n, _k, _p, _s, _e, _h, _rv, _off in path_citations(root, files_all):
    _t = resolve_path(files_all, set(files_all), _f, _p)
    if _t and _t[0] in GENERATED_CITED and _rv is None:
        ug_actual[_f] = ug_actual.get(_f, 0) + 1
ug_new = sorted(f for f in set(ug_actual) | set(UNREVVED_GENERATED_BASELINE)
                if ug_actual.get(f, 0) != UNREVVED_GENERATED_BASELINE.get(f, 0))
print(f"generated-target cite form (baselined, graded): {sum(ug_actual.values())} unrevved cites "
      f"into {len(GENERATED_CITED)} generated target(s) · {len(ug_new)} file(s) whose row "
      f"disagrees with the measured actual (failed)")
dump(ug_new, lambda f: f"  {f}: {ug_actual.get(f, 0)} unrevved vs {UNREVVED_GENERATED_BASELINE.get(f, 0)} baselined", cap=10)

# --- commit-message citations (A3's S51) ---
# Every tier above checks cites that live in a file. A commit message is the last place a
# `path:N` gets written and never checked, and it is the message most likely to quote a line
# number: the message that ships a fix quotes the line it changed, and the change is what moves
# it. Measured at `b603e63` with an empty exemption table: 137 cites across the last 40 messages,
# 11 of them failing across 9 (message, path) keys, and the table below is that measurement
# generated from the tier's own output rather than hand-written. The classes, from the same run:
# start-line-blank (27e1a45's checker cites at :1284 and :1295, 16a2ee5's finding-index cite,
# 7dfd6e2's finding-index cite, 10d0021's server.go cite, 0628717's client.test.ts:1288 -- whose
# claim spans :1286-1288 -- and client.ts:426): the message quotes the pre-change line and the
# commit deletes it, so the number is right at the parent and blank inside the commit, which is
# the finding rather than a fixable typo -- grading at the writing commit is what makes the
# sentence mean what it says; end-past-end-of-file (10d0021's two spa_test.go cites, :528-530 and
# :599-601 in a 154-line file); a collapsed range (3c07757 cmd/pgsi/main.go:790-756, S133's
# class); an under-specified basename (0628717's series.go:96, S116's class).
#
# The window exists because cost does: the tier costs one `git show` per cite plus one `git
# ls-tree` per message, measured at ~30ms per commit, so all 628 commits would add ~15s to a gate
# that costs ~8s without it; 40 messages costs ~1.2s. The consequence is that a message ages out
# of the check after 40 more commits, so an exemption for an aged-out message cannot be an orphan
# -- `orphans` is computed over keys inside the window only, which is the difference between a
# dead exemption and a historical record.
#
# Key granularity, inherited from PATH_EXEMPT in shape but not by lookup: a key is (message, cited
# path), so exempting one bad cite on a path exempts that message's other cites to the same path:
# 21 cites sit behind the 9 keys, 11 failing and 10 passing; a key per line number would exempt only
# the 11, and the md tier is as coarse though nobody asked it to be finer. The class the shape cannot
# inherit: a commit that documents a PATH_EXEMPT path names it in its own message -- 83d0c33's key.
MSG_CITE_WINDOW = 40
MSG_CITE_EXEMPT = {
    ("06287170a90ab9309f228270a317051918499be6", "client.test.ts"): "start line blank at the commit that wrote it",
    ("06287170a90ab9309f228270a317051918499be6", "client.ts"): "start line blank at the commit that wrote it",
    ("06287170a90ab9309f228270a317051918499be6", "series.go"): "under-specified path (S116's class)",
    ("10d0021d35e8aa8c01c2c31ae47f42add2fdd0df", "internal/api/server.go"): "start line blank at the commit that wrote it",
    ("10d0021d35e8aa8c01c2c31ae47f42add2fdd0df", "internal/api/spa_test.go"): "end past end of the file at that rev",
    ("16a2ee5f11098775b1b5022daf4a830ad4d818bb", "finding-index.md"): "start line blank at the commit that wrote it",
    ("27e1a45dc3e2edaedfbf03b87235869c9aa56d0d", "scripts/check-parity-matrix.py"): "start line blank at the commit that wrote it",
    ("28faaf884786a655bab47f28217b66ad713b9487", "sink.go"): "under-specified path (S116's class)",
    ("3c077573479d6cb8824b17b65fc4e9b8f0cc6744", "cmd/pgsi/main.go"): "collapsed range (S133's class)",
    # A3's S257 content tier, three keys from its own measurement. The class each one is: the
    # message's cite is real and its offsets are right, but the claim the grammar binds to it is an
    # annotation -- a theme name, a job name, a lint tool name -- not a symbol the cited file
    # declares. `light` is the theme selector at tokens.css:11, fifteen lines above the series-6
    # colour the message's `:44` actually names (its `:126`/`:175` dark cites are right); `lint-go`
    # is the job the sentence names next to `ci.yml:20`, whose line is `GOLANGCI_LINT_VERSION:
    # "v1.64.8"` and which contains the string `lint-go` nowhere; `errcheck` is the linter named in
    # the parenthetical at `client_test.go:474`, a line that reads `defer func() { _ =
    # resp.Body.Close() }()`. None of the three messages is amendable -- all are ancestors of the
    # commit the checker runs at -- so the table is the only place to record them.
    ("5ab4444588e4d7546256091992bad787d2212765", "web/src/styles/tokens.css"):
        "the `(light)` annotation belongs to the theme selector at :11; :44 is `--series-6: #008300`",
    ("7dfd6e2bc5c578038dbb7043d61aabd6e6bccddf", "docs/reviews/finding-index.md"): "start line blank at the commit that wrote it",
    ("83d0c33b8c76a0a19ea8f65c681400a4601ccb01", "references/components.md"): "the dataviz bundle's own file, named in the message that added its PATH_EXEMPT twin; outside this repo, so it resolves to 0 by design",
    ("f2fc83fca1bca5f1cec43bf18219dd92e504ee60", "ci.yml"):
        "the message names the `lint-go` job beside `ci.yml:20`, whose line is `GOLANGCI_LINT_VERSION: \"v1.64.8\"`; the string `lint-go` is nowhere in the file at that rev",
    ("f2fc83fca1bca5f1cec43bf18219dd92e504ee60", "internal/kube/client_test.go"):
        "the `(errcheck)` parenthetical names the linter, not a symbol: :474 is `defer func() { _ = resp.Body.Close() }()` and `errcheck` appears nowhere in the file at that rev",
}

# Directory-prefix form of the table above: a (sha, "docs/implementation/") key exempts every cite in that
# message whose path is under the prefix. The decomposition needs it -- ~40 historical messages cite
# `requirements.md:N`, and every one of them goes stale when that file becomes an index, so the move needs
# to exempt a directory per message instead of one (sha, path) key per cited path. Still seeded empty.
MSG_CITE_DIR_EXEMPT = {}
MSG_CITE_EXEMPT_ALL = {**MSG_CITE_EXEMPT, **MSG_CITE_DIR_EXEMPT}

def msg_exempt_lookup(exempt, sha, path):
    """((key, reason) for the exemption covering this cite) or None.

    Exact (sha, path) first, then each ancestor directory of `path` written with a trailing
    slash, so ("deadbeef", "docs/implementation/") matches a cite of
    docs/implementation/phases/phase-2.md made by that message. Returning the *key* is what lets
    check_commit_citations mark a prefix exemption as used: an ancestor key with no matching
    cite must still surface as an orphan exemption.
    """
    if (sha, path) in exempt:
        return (sha, path), exempt[(sha, path)]
    parts = path.split("/")
    for i in range(1, len(parts)):
        k = (sha, "/".join(parts[:i]) + "/")
        if k in exempt:
            return k, exempt[k]
    return None


_git_run_cache = {}
def _git_run(root, *args):
    """stdout of a git command, memoized per (root, args); None when the command exits non-zero."""
    key = ("run", str(root)) + tuple(args)  # S170: root is part of the key
    if key not in _git_run_cache:
        try:
            out = subprocess.run(["git", "-C", str(root), *list(args)],
                                 capture_output=True, check=True).stdout
            _git_run_cache[key] = out.decode("utf-8", "replace")
        except Exception:
            _git_run_cache[key] = None
    return _git_run_cache[key]

def _tree(root, sha):
    """Paths tracked at `sha` under `root`, or None if `sha` is not a commit. Memoized."""
    key = ("tree", str(root), sha)  # S170: root is part of the key
    if key not in _git_run_cache:
        out = _git_run(root, "ls-tree", "-r", "--name-only", sha)
        _git_run_cache[key] = None if out is None else [x for x in out.split("\n") if x]
    return _git_run_cache[key]

def check_commit_citations(root, n=MSG_CITE_WINDOW, exempt=None):
    """(checked, bad, unresolved, ambiguous, exempt, orphans, scanned) for cites in messages.

    The grammar and the grading are the markdown tier's -- `cites_in_line` for the four forms,
    `grade_cite` for what makes a number wrong -- so a message cannot pass a cite the same file
    would fail. `n=None` scans every reachable commit; `exempt` is injectable so the tier can be
    mutation-tested against a table that is not the shipped one.
    """
    exempt = MSG_CITE_EXEMPT_ALL if exempt is None else exempt
    shas = (_git_run(root, "log", "--format=%H") or "").split()
    if n is not None:
        shas = shas[:n]
    checked, ex = 0, 0
    bad, unresolved, ambiguous = [], [], []
    seen = set()
    for sha in shas:
        own = _tree(root, sha)
        if own is None:
            continue
        own_set = set(own)
        cites = []
        for line in (_git_run(root, "log", "-1", "--format=%B", sha) or "").split("\n"):
            # A3's S257: the line travels with the cite. The offset alone used to be discarded
            # here, so a message cite had no text to bind its claim to and the content tier could
            # not run on messages -- which is where S184's four paragraphs went missing.
            cites += [(c, line) for c in cites_in_line(line)]
        for (off, kind, path, s, e, head, rev), line in cites:
            key = (sha, path)
            seen.add(key)
            hit = msg_exempt_lookup(exempt, sha, path)
            if hit is not None:
                ex += 1
                seen.add(hit[0])          # a prefix key counts as used by any cite under it
                continue
            at = rev if rev is not None else sha          # the message's own commit is the default
            tree = own if at == sha else _tree(root, at)
            if tree is None:
                bad.append((sha[:7], kind, path, f"{path}:{s}-{e} — {at[:7]} is not a commit"))
                continue
            r = resolve_path(tree, set(tree), ".", path)  # a commit has no directory: "." cites
            if len(r) == 0:
                unresolved.append((sha[:7], kind, path, 0)); continue
            if len(r) > 1:
                ambiguous.append((sha[:7], kind, path, len(r))); continue
            v = _git_show(root, f"{at}:{r[0]}")
            checked += 1
            why = grade_cite(kind, path, s, e, head, f"{at[:7]}:{r[0]}",
                             [] if v is None else [v], claims_for(line, off, kind, path, s))
            if why:
                bad.append((sha[:7], kind, path, why))
    in_window = set(shas)
    orphans = sorted(k for k in set(exempt) - seen if k[0] in in_window)
    return checked, bad, unresolved, ambiguous, ex, orphans, len(shas)

(msg_checked, msg_bad, msg_unres, msg_amb, msg_ex, msg_orphans,
 msg_scanned) = check_commit_citations(root)
print(f"commit-message citations: {msg_scanned} messages · {msg_checked} cites checked · "
      f"{len(msg_bad)} wrong (failed) · {len(msg_unres)} unresolvable (reported, not failed) · "
      f"{len(msg_amb)} ambiguous (failed) · {msg_ex} exempt · {len(msg_orphans)} orphan exemptions")
dump(msg_bad, lambda s, kind, path, why: f"  {s} [{kind}] {why}", cap=10)
dump(msg_unres, lambda s, kind, path, n_alt: f"  {s} [{kind}] unresolved: {path} ({n_alt} match{'es' if n_alt != 1 else ''})", cap=10)
dump(msg_amb, lambda s, kind, path, n_alt: f"  {s} [{kind}] ambiguous: {path} ({n_alt} matches)", cap=10)
dump(msg_orphans, lambda k: f"  orphan message exemption: {k[0][:7]} {k[1]} — {MSG_CITE_EXEMPT_ALL[k]}", cap=10)

# --- relative markdown links (A4's docs/README.md find, generalised) ---
# The half above validates `path:N` citations and says nothing about `[text](path)` links,
# which are the other way a doc points at a file — and in an index like docs/README.md the
# only way. A rotting link there is worse than no index, because the index is the file
# people use to find things. http(s)/mailto and pure-`#anchor` targets are skipped; a
# `#fragment` is stripped before the path is resolved.
LINK_RE = re.compile(r"\[([^\]]*)\]\(([^()\s]+)\)")
FENCE_RE = re.compile(r"^\s*(`{3,}|~{3,})")

def code_free_lines(lines):
    r"""[(lineno, text)] with fenced code blocks dropped (A3's L2).

    A `[x](y)` written inside a ``` block is illustrative markdown, not a link the doc
    asserts exists, so resolving it can report a break the doc never made. The strict
    LINK_RE hides this today only because its `[^()\s]+` rejects the spaced code targets
    that the permissive form would match — a luck, not a guard. A closing fence must be
    the same character and at least as long as the opening run, which is what lets a
    4-backtick block print a 3-backtick block inside it.
    """
    fence, out = "", []
    for n, line in enumerate(lines, 1):
        m = FENCE_RE.match(line)
        if fence:
            if m and m.group(1)[0] == fence[0] and len(m.group(1)) >= len(fence):
                fence = ""
            continue
        if m:
            fence = m.group(1)
            continue
        out.append((n, line))
    return out

def check_links(root, tracked):
    """(checked, broken, label_bad) for every relative [text](path) link in markdown.

    The broken half resolves the target. The label half checks the bracket text, but only
    when that text *names* a file: the text is prose ("see the chart README"), so comparing
    it whole to the target false-positives on the repo's own fixed form —
    .claude/agents/a4-frontend.md:58 reads [`docs/agents.md` §5.1](../../docs/agents.md),
    whose text is "docs/agents.md` §5.1" and whose target is "docs/agents.md".

    The 18/0 figure, with its recipe, because the number is recipe-dependent and this docstring
    has now been wrong about its own numbers twice: f14d974 shipped "18 of the 70" with no
    command (A4's review could not rebuild it and listed five other whole-text variants), and
    ac6dfc2 added the command but attributed the neighbour numbers to the wrong recipes. The
    whole matrix, over the 70 links this function scans, text side x target side:

        raw text             vs full path 69   vs basename(path) 67   both basenamed 62
        strip-end backticks  vs full path 28   vs basename(path) 53   both basenamed 18
        strip-all backticks  vs full path 28   vs basename(path) 53   both basenamed 18

    The shipped label half is the token branch — re.search(P, text), then basename-vs-basename —
    which gives 0 on every one of those rows' link set; the whole-text rows are the counterfactual
    that justifies it. "strip-end" is .strip("`") (backticks at the ends only), "strip-all" is
    .replace("`", "") — identical numbers here, so the distinction is named rather than assumed.
    (The :58 cite here was :52 when f14d974 was written: the line moved in db41cbb. The
    path-citation half of this script checks .md files only, so a stale cite inside this .py
    docstring is invisible to the tool that exists to catch it.)
    """
    checked, broken, label_bad = 0, [], []
    for rel in tracked:
        if not rel.endswith(".md") or rel.startswith(PATH_SKIP_DIRS): continue
        d = (root / rel).parent
        for n, line in code_free_lines(lines_of(root, rel)):
            for m in LINK_RE.finditer(line):
                tgt, text = m.group(2), m.group(1)
                if tgt.startswith(("http://", "https://", "mailto:")): continue
                path = tgt.split("#")[0]
                if not path: continue              # pure #anchor: no file to resolve
                checked += 1
                if not (d / path).resolve().exists():
                    broken.append((rel, n, tgt))
                named = re.search(P, text)
                if named and named.group(0).rsplit("/", 1)[-1] != path.rsplit("/", 1)[-1]:
                    label_bad.append((rel, n, text, path))
    return checked, broken, label_bad

# ---------------------------------------------------------------------------
# R14.8's status column: the closed enum, asserted.
#
# requirements.md R14.8 names the status values; before this check existed the
# tables used twenty distinct spellings across 77 rows -- `satisfied (A4)`,
# `implemented, **provisional, not validated**`, `contract validated in Phase 1a`,
# `transferred to Phase 5`, `documented` -- which is why three agents quoted three
# different numbers for Phase 4 and why the coordinator reported overall progress
# to the user wrong twice. The enum was in the spec's prose, and prose is not a
# gate: this is. Every requirement row's last cell must be `**<enum>**`, optionally
# ` (A<n>)` for the R14.9 owner attribution, then ` -- <prose>`.
#
# split_row() at the top splits on every "|", which is wrong for a cell holding an
# escaped pipe (`--auth=none\|token\|kube-rbac-proxy` in §3.7's R8.8 row): the
# escape is exactly what makes that cell render as one cell, and a naive split turns
# it into three. This check splits on unescaped pipes only.
STATUS_ENUM = ("not-started", "in-progress", "implemented", "validated", "blocked", "tabled")
STATUS_CELL_RE = re.compile(
    r"^\*\*(" + "|".join(STATUS_ENUM) + r")(?: \((A[1-6])\))?\*\*(?: \u2014 .*)?$",
    re.S)
STATUS_ROW_ID_RE = re.compile(r"^R\d+\.\d+[a-z]?$")

def check_status_enum(root):
    """Every R-id row in the implementation docs' R14.8 tables, and its status cell.

    (rows, bad) summed over impl_docs(root), and bad carries the *real* path per row
    (path, lineno, id, cell) -- so a row in docs/implementation/phases/phase-2.md prints that
    path instead of inheriting the literal "IMPLEMENTATION.md" the single-file version printed.
    With one doc the printed line is character-for-character what it was.
    """
    rows, bad = 0, []
    for rel, lines in _impl_lines(root):
        for n, line in enumerate(lines, 1):
            if not line.startswith("| ") or re.match(r"^\|[\s:|-]+\|$", line):
                continue
            cells = split_row_esc(line)
            if not cells or not STATUS_ROW_ID_RE.match(cells[0]):
                continue
            rows += 1
            if not STATUS_CELL_RE.match(cells[-1]):
                bad.append((rel, n, cells[0], cells[-1][:60]))
    return rows, bad

status_rows, status_bad = check_status_enum(root)
print(f"status cells: {status_rows} requirement rows \u00b7 {len(status_bad)} non-canonical "
      f"(enum: {'|'.join(STATUS_ENUM)})")
dump(status_bad, lambda rel, n, rid, cell: f"  {rel}:{n} {rid}: {cell!r}")

# ---------------------------------------------------------------------------
# Table width: every row in a markdown table must carry its header's cell count.
#
# check_status_enum above reads cells[0] and cells[-1] and nothing in between, so a row with
# an unescaped pipe in its prose -- or, the way A3 shipped 1b11199:IMPLEMENTATION.md:710 at 5cb8c24,
# two literal `||` from concatenating three cell fragments that each carried their own pipes --
# passes the enum check and renders as six columns under a four-column header. The coordinator
# filed it; the gate could not have. The only length check in this file was `if len(cells) < 5`
# in the §3 phase-table parser -- a parse guard for one table, not a rule about tables.
#
# Tables are found structurally: a `|...|` line whose next line is a `|---|` separator is a
# header, and every `|...|` line after it, up to the first non-table line, is its row. An
# earlier attempt keyed on a vocabulary of header texts (`Req`, `#`, `Phase`, ...) and produced
# 16 false positives on tables whose header name it did not know -- the same failure as a
# linter that only checks the files it has heard of. Widths come from split_row_esc, so
# `--auth=none\|token` counts as one cell, which is how it renders.
#
# WIDTH_EXEMPT holds the pre-existing rows the first run found, so the check gates on new
# damage without turning this commit into a rewrite of prose it did not write. Entries are
# (file, line): a fix deletes its line, and so does any edit that moves the row -- an exemption
# that expires when the line moves re-reports the row instead of silently passing it, which is
# the direction worth failing in. The eight §11 rows at requirements.md:843-850 are missing a
# column outright (the Reviewer cell absorbed the Scope cell's `-> docs/reviews/...` suffix);
# :841, the ninth data row of that table, has five cells against its header's five and needs no
# exemption -- the count here said nine until A5 measured it, which is the cost of writing a
# number in a comment instead of deriving it from the set below. IMPLEMENTATION.md's D12 row was
# the ninth entry: three pipes whose role -- separator or text -- was a judgement, not a
# mechanical fix. The judgement is now made. All three are shell pipes inside one inline-code
# span (`find <bundle> -type f \| sort \| xargs shasum -a 256 \| shasum -a 256`), so they are
# text and the row escapes them, which is the outcome this comment's own rule prefers ("a fix
# deletes its line"). Measured 2026-11-24: the row sat at :867 at `aee9046` and at :1016 in the
# tree that added §3.12, and the line-keyed exemption expired on the move -- escaping the pipes
# ends that churn, where re-pointing the number would have restarted it on the next edit above
# the row. Re-keyed 2026-11-28 when §11 moved out of the root file: the nine rows are now # docs/requirements/review-log.md:7-15 (review-log.md line N is requirements.md line 838+N-1); the requirements.md:843-850 wording above is the pre-move address, kept as the exhibit it is.
WIDTH_EXEMPT = {
    ("docs/requirements/review-log.md", 7), ("docs/requirements/review-log.md", 8), ("docs/requirements/review-log.md", 9),
    ("docs/requirements/review-log.md", 10), ("docs/requirements/review-log.md", 11), ("docs/requirements/review-log.md", 12),
    ("docs/requirements/review-log.md", 13), ("docs/requirements/review-log.md", 14), ("docs/requirements/review-log.md", 15),
}
# WIDTH_DOC used to be the whole scan set -- four named files, not "the docs" generally. The
# two role documents moved out of the tuple into width_docs() below (they are being decomposed,
# so naming them there would put the move back in this file); the tuple now holds only the two
# fixed members, and the tuple is still the only thing that makes the gate's line not a
# statement about tables in general. The three round-1 documents
# (docs/reviews/round-1-architecture.md, round-1-product.md and v0.3.0-architecture-review.md)
# stay deliberately excluded: they are point-in-time review documents whose tables are
# prose-shaped the way the exempt §11 rows are, and their content is frozen at the round they
# name.
WIDTH_DOC = ("docs/reviews/finding-index.md", "docs/agents.md")

def width_docs(root):
    """The width tier's scan set: both role-doc sets, plus the two fixed docs in WIDTH_DOC."""
    return tuple(impl_docs(root)) + tuple(spec_docs(root)) + WIDTH_DOC
SEP_ROW_RE = re.compile(r"^\|[\s:|-]+\|$")

def check_table_widths(root):
    # (tables, rows, bad) -- bad rows are those whose width != their header's.
    tables = rows = 0
    bad = []
    for rel in width_docs(root):
        lines = lines_of(root, rel)
        i = 0
        while i < len(lines):
            line = lines[i].rstrip()
            nxt = lines[i + 1].strip() if i + 1 < len(lines) else ""
            if line.startswith("|") and SEP_ROW_RE.match(nxt):
                tables += 1
                width = len(split_row_esc(line))
                j = i + 2
                while j < len(lines):
                    row = lines[j].rstrip()
                    if not row.startswith("|") or SEP_ROW_RE.match(row.strip()):
                        break
                    rows += 1
                    n = len(split_row_esc(row))
                    if n != width and (rel, j + 1) not in WIDTH_EXEMPT:
                        bad.append((rel, j + 1, width, n,
                                    split_row_esc(row)[0][:24]))
                    j += 1
                i = j
            else:
                i += 1
    return tables, rows, bad

# ---------------------------------------------------------------------------
# id-vs-cite: a requirement id written next to a `path:N` cite has to be the
# requirement at line N. check_paths asserts a cited line exists (and, for a
# markdown heading target, that it is that heading) -- never that the line is the
# row the prose is talking about, so an off-by-one row cite is green. First run
# found one: 1b11199:IMPLEMENTATION.md:729 read "`scripts/validate-env.sh` is R16.5
# (`19eb117:requirements.md:523`)" and :521 is R16.4's row; R16.5 is at :522. The check
# ships with its own proof -- the tree one commit earlier makes it print 1 and
# exit 1 -- which is the standard this file holds itself to: a checker that
# cannot fail is a comment.
#
# Read the printed line as two denominators, not one coverage number. The
# adjacency count is a regression gate: it grows only when someone writes a *new*
# id+cite sentence, so a small value (1 at 460bf28) is not a weak check, and a
# large one is not a strong one -- it counts sentences written in a shape the
# regex recognises, and prose that cites a row without the connector ("see the
# table", "per requirements.md") is outside it by design. The row count is the
# census of every tracked .md file -- 53 files and 279 requirement rows at
# 80a09eb -- and it is NOT the four files in WIDTH_DOC. 8cdf27a scoped this
# sentence to WIDTH_DOC, which described a number this function never computes:
# check_table_widths iterates WIDTH_DOC (:563) and check_id_cites iterates
# tracked_files filtered to .md (:664), so the printed 279 is 268 from
# WIDTH_DOC's two .md files plus 11 from docs/reviews/round-1-product.md -- a
# file the WIDTH_DOC comment names as deliberately excluded from the width scan.
# The exclusion does not carry over, and the reason is the two checks' different
# failure modes: width-checking a frozen document can only produce exemptions,
# because its tables are prose-shaped the way the exempt §11 rows are, while
# cite-checking it can still find a live defect, because a wrong pairing is not
# frozen by the document being point-in-time. Four files is right for widths and
# every tracked .md is right for cites; the numbers each section prints are
# numbers about its own scan set and not about markdown in general.
#
# The two forms are not equally strong per line. Form 2 (the table row) is the
# stronger: a requirement row's first cell *is* the id, so the check needs no
# syntax to know what the cite should point at, and it validates 279 pairings for
# the cost of parsing rows the width check already parses. Form 1 (adjacency)
# exists only to cover prose outside a table, where the connector words are the
# only signal of what a cite is being claimed to be -- which is why its pattern is
# narrow and its count small, and why widening it further buys false positives
# before it buys coverage.
IDCITE_RX = re.compile(
    # "R16.5 (`19eb117:requirements.md:523`)", "R9.8 (requirements.md:401)", and the prose
    # forms "the R9.8 row at `requirements.md:403`" / "this R2.2 cell, in
    # `requirements.md:332`" -- the gap is capped at one short connector so a random
    # id and a random cite in the same sentence do not pair up.
    r"(?<![\w.])(?P<id>R\d+\.\d+[a-z]?)"
    r"(?:\s{0,2}|\s+(?:the|this|that|its)\s+(?:row|cell|entry|line|section|half|step|table|spec)\s+at\s+)"
    r"(?:\()?"
    r"(?:`(?P<p1>[\w./-]+\.md):(?P<n1>\d+)`"
    r"|\((?P<p2>[\w./-]+\.md):(?P<n2>\d+)\))")
IDCITE_ROW = re.compile(r"^\|\s*\*?\*?(R\d+\.\d+[a-z]?)\*?\*?\s*\|")

QUOTED_SPAN = re.compile(r'\"[^\"]*\"|\u201c[^\u201d]*\u201d')


def dequote(line):
    # Blank every quoted span before pairing ids with cites. A row that *documents*
    # a wrong cite has to quote it, and quoting is not asserting: S55's own row
    # quotes "R16.5 (`19eb117:requirements.md:523`)" -- the bad pairing it exists to record --
    # and the check flagged the quotation as a second instance of the defect.
    # Blank the quotations first and the check asks the right question: does the
    # prose *assert* a pairing, not does it contain the string.
    return QUOTED_SPAN.sub(lambda m: " " * len(m.group(0)), line)


def check_id_cites(root):
    # (md_checked, code_checked, rows, md_bad, code_bad) -- bad is a named id whose cited
    # line is another requirement's row. Two forms, both needing a requirement-table row on
    # the end to compare against (a .go/.yml line has no id column, so .md targets only):
    #   1. adjacency -- "R16.5 (`19eb117:requirements.md:523`)": the id written next to the
    #      cite must be the requirement at that line.
    #   2. table row -- a row whose first cell is an id (or "R9.2 / R9.3") may only
    #      cite lines belonging to one of its own ids; this catches a row citing a
    #      neighbouring requirement without naming it, which form 1 misses.
    #
    # A3's S185: the file set was `.md` only, so the class the check exists to catch was
    # invisible outside markdown. `cmd/pgsi/config.go:223` pairs R11.6 with
    # `requirements.md:219`, which is R10.22's row -- the S55 shape, written in a .go file
    # where the path tier counted the cite (PATH_CITE_EXTS at :235) and this check had the
    # comparison but not the file set. The scan now walks PATH_CITE_EXTS and splits the
    # result the way check_paths does below: .md pairs gate the build (md_bad), the rest is
    # report-only (code_bad) -- the staged shape `unresolved` had before `ambiguous` was
    # promoted (S117's fix), which is how a check gets proven against real data before it
    # gets to fail a build. The delta honours PATH_SKIP_DIRS, mirroring path_citations; the
    # .md arm keeps its pre-S185 selection exactly -- no skip, `endswith(".md")` -- so the
    # gated numbers this commit ships are byte-identical to the ones it replaces.
    counts = {"md": 0, "code": 0}
    bads = {"md": [], "code": []}
    rows = 0
    cache = {}

    def target(path):
        if path not in cache:
            try:
                cache[path] = lines_of(root, path)
            except OSError:
                # S119's rule, applied to the third reader of lines_of: a path that is
                # cited but not on disk is check_paths' verdict, not ours -- the same
                # answer the `n > len(tgt)` arm below gives. Without the try, the S185
                # extension turned `web/src/pages/Alerts.tsx:6`'s
                # `../../../requirements.md` (a relative path that resolves to nothing)
                # into a traceback with exit 1, indistinguishable from a failed gate.
                cache[path] = []
        return cache[path]

    for rel in tracked_files(root):
        is_md = rel.endswith(".md")
        if not is_md:
            # S185's report-only tier: the PATH_CITE_EXTS delta over the old .md set
            if (pathlib.PurePosixPath(rel).suffix not in PATH_CITE_EXTS
                    or rel.startswith(PATH_SKIP_DIRS)):
                continue
        side = "md" if is_md else "code"
        for i, line in enumerate(lines_of(root, rel), 1):
            line = dequote(line)
            # form 1: id adjacent to a cite
            for m in IDCITE_RX.finditer(line):
                idc = m.group("id")
                path = m.group("p1") or m.group("p2")
                n = int(m.group("n1") or m.group("n2"))
                counts[side] += 1
                tgt = target(path)
                if n > len(tgt):
                    continue  # out-of-bounds is check_paths' verdict, not ours
                r = IDCITE_ROW.match(tgt[n - 1])
                if r and r.group(1) != idc:
                    bads[side].append((rel, i, idc, path, n, r.group(1)))
            # form 2: a requirement row's own ids vs every .md cite in the row
            if not line.startswith("|"):
                continue
            seen_pairs = {(rel, m.group("p1") or m.group("p2"),
                           int(m.group("n1") or m.group("n2")))
                          for m in IDCITE_RX.finditer(line)}
            cells = split_row_esc(line)
            if not cells or not re.match(r"^\*?\*?R\d+\.\d+[a-z]?\*?\*?$",
                                         cells[0].strip()):
                continue
            own = set(re.findall(r"R\d+\.\d+[a-z]?", cells[0]))
            rows += 1
            for m in re.finditer(r"`([\w./-]+\.md):(\d+)`", line):
                path, n = m.group(1), int(m.group(2))
                if (rel, path, n) in seen_pairs:
                    continue  # already counted by form 1
                tgt = target(path)
                if n > len(tgt):
                    continue
                r = IDCITE_ROW.match(tgt[n - 1])
                if r and r.group(1) not in own:
                    bads[side].append((rel, i, ",".join(sorted(own)), path, n, r.group(1)))
    return counts["md"], counts["code"], rows, bads["md"], bads["code"]

width_tables, width_rows, width_bad = check_table_widths(root)
print(f"table widths: {width_tables} tables \u00b7 {width_rows} rows \u00b7 "
      f"{len(width_bad)} mismatched \u00b7 {len(WIDTH_EXEMPT)} exempt")
dump(width_bad, lambda rel, n, w, n2, first: f"  {rel}:{n}: {n2} cells under a {w}-cell header -- first cell {first!r}")

idc_checked, idc_code_checked, idc_rows, idc_bad, idc_code_bad = check_id_cites(root)
print(f"id-vs-cite: {idc_checked} id+path:N adjacencies \u00b7 {idc_rows} requirement rows' "
      f"own cites \u00b7 {len(idc_bad)} naming a different requirement's row")
dump(idc_bad, lambda rel, n, idc, path, ln, actual: f"  {rel}:{n}: names {idc} but {path}:{ln} is {actual}'s row")
# A3's S185: the same comparison over the non-md half of PATH_CITE_EXTS (.go/.yml/.yaml/
# .css/.tsx/.ts/.json/.sh). Report-only, and named in the gates line exactly as the non-md
# path-citation tier is, so a nonzero count here cannot be left out of a commit message the
# way S281 caught for the tier above it.
print(f"  non-md id-vs-cite (report-only): {idc_code_checked} id+path:N adjacencies \u00b7 "
      f"{len(idc_code_bad)} naming a different requirement's row")
dump(idc_code_bad, lambda rel, n, idc, path, ln, actual: f"  {rel}:{n}: names {idc} but {path}:{ln} is {actual}'s row", cap=10)

# ---------------------------------------------------------------------------
# §3's phase table and §1's milestone table: the phase-level status, derived.
#
# check_status_enum above gates the 77 R-id rows and nothing else -- it is keyed on
# STATUS_ROW_ID_RE, and neither `**Phase 0**` nor `Phases 2–9` is an R-id. The two
# tables that carry *phase* status were therefore unvalidated content in a file this
# script claims to gate. `0b440df` moved README's status line and left §3's Phase 9
# row at ⬜; `fe61929` moved §3's row and left §1 reading `Phases 2–9 · ⬜ not
# started`; `6af534c` fixed that cell by hand, which is the state that rots -- a
# corrected cell with no generator. docs/agents.md §5 item 10 is the rule; this is
# the generator A3's ruling asked for, and the §1 cells ship in the same commit as
# the check that pins them, because a check that ships red and a cell that ships
# ungenerated are the same failure wearing different clothes.
#
# Three tables, three vocabularies: §3.1's R-id rows use the word enum above, §3's
# phase table uses the bare glyph legend at :103, §1's milestone table uses glyph +
# label. The legend is the single source for the last two -- parsed, never hardcoded,
# so editing it moves both vocabularies the way STATUS_ENUM moves the first. It is
# split on ` · ` rather than matched as a character class because `⚠️` is two code
# points (0x26a0 0xfe0f) where the other three are one: a class like [⬜🔄✅⚠️]
# fullmatches the three singletons and rejects every ⚠️, so Phase 0 -- the row every
# rule about it is written for -- would fail at tokenisation, before any of them ran.

LEGEND_RE = re.compile(r"^Status legend:\s*(.+)$")
PHASE_TABLE_RE = re.compile(r"^\|\s*Phase\s*\|\s*Scope\s*\|")
MILESTONE_TABLE_RE = re.compile(r"^\|\s*Milestone\s*\|\s*Status\s*\|")
PHASE_TOKEN_RE = re.compile(r"^\*\*(\d+[ab]?)\*\*$")
MILESTONE_PHASE_RE = re.compile(r"^\*\*Phase (\d+[ab]?)\*\*")
MILESTONE_RANGE_RE = re.compile(r"^Phases (\d+)[–\-](\d+)$")
MILESTONE_RELEASE_RE = re.compile(r"^v\d+\.\d+\.\d+(?:-[A-Za-z]+)? release$")
SEPARATOR_RE = re.compile(r"^\|[\s:|-]+\|$")


def parse_legend(root):
    """({glyph: label}, path) from the first legend line in the implementation docs.

    The one place the phase-level vocabulary is written. Split on ` · `, not a character class,
    so multi-codepoint glyphs survive intact. The second value is the file the legend came from,
    which the caller puts in its GUARD line; with one doc it is IMPLEMENTATION.md, and the
    first-file-wins order is the sorted order impl_docs() gives, so nothing about today's answer
    changes when docs/implementation/ appears.
    """
    for rel, lines in _impl_lines(root):
        for line in lines:
            m = LEGEND_RE.match(line.strip())
            if not m:
                continue
            out = {}
            for entry in m.group(1).split(" · "):
                glyph, _, label = entry.strip().partition(" ")
                if glyph:
                    out[glyph] = label.strip()
            return out, rel
    return {}, None


def table_rows(root, header_re):
    """(path, cells) for every row of the first table matching header_re in each impl doc.

    Aggregated over impl_docs(root): with one doc this is the old answer row for row, and with
    many it is each file's own table instead of whichever file happens to sort first. The
    per-file rule is inherited from the single-file version (which returned the *first* matching
    table and stopped), so routing a decomposed doc set through it does not silently start
    reading a file's second Phase table as more phases. The path is returned with the cells so
    every caller's dump line can name the file a row came from.
    """
    out = []
    for rel, lines in _impl_lines(root):
        for i, line in enumerate(lines):
            if not header_re.match(line.strip()):
                continue
            j = i + 1
            if j < len(lines) and SEPARATOR_RE.match(lines[j].strip()):
                j += 1                              # skip the |---|---| row
            while j < len(lines) and lines[j].strip().startswith("|"):
                out.append((rel, split_row_esc(lines[j].strip())))
                j += 1
            break                                   # first table in this file only
    return out


def rollup(glyphs, by_label):
    """Phase-level glyph from the glyphs of that phase's rows: all not-started ->
    not-started, all done (either flavour) -> done, anything else -> in-progress.
    Needs the legend's *labels*, not just its glyphs -- the rule is about which glyph
    means 'done', and that is exactly what the legend says. A phase with one ✅ row
    and one 🔄 row resolves to 🔄, which is how Phase 1 reads."""
    ns, ip = by_label["not started"], by_label["in progress"]
    done = (by_label["done"], by_label["done with deviations"])
    if all(g == ns for g in glyphs):
        return ns
    if all(g in done for g in glyphs):
        return by_label["done"]
    return ip


def check_phase_and_milestone_status(root):
    """§3's phase table -> the phase-level status; §1's cells must equal what it says.

    Returns (phase_rows, phase_bad, ms_rows, ms_bad): §3's row count with its
    malformed status cells, and §1's in-scope row count with the cells that disagree
    with the derived value -- an ms_bad row's fourth field is the *set* §3 accepts for
    that row, not the single string it was before the release row needed two. A3's
    structure ruling is that this is its own function
    with its own printed line rather than an extension of check_status_enum -- that
    one is keyed on STATUS_ROW_ID_RE and speaks the word enum, and folding glyph rows
    into it would make the next person who needs to unblock CI revert a function that
    also gates the 77 R-id cells.
    """
    by_glyph, legend_src = parse_legend(root)
    if not by_glyph:
        print(f"GUARD: phase status check parsed 0 legend glyphs"
              f"{f' in {legend_src}' if legend_src else ''} -- the legend line "
              "moved, not a pass")
        sys.exit(2)
    by_label = {v: k for k, v in by_glyph.items()}
    DONE_LABELS = ("done", "done with deviations")  # A3's S319: was (by_label["done"], by_label["done with deviations"]) -- glyphs, while is_done below compares it to by_glyph[g], a label

    def cell_for(g):
        """§1's cell format, derived: the glyph plus the exact label the legend maps
        it to. Pinned from one place rather than typed per row, which is what lets
        `⬜ not started` (two words) and `✅ done` (one) both be correct without a
        word-count rule -- A3's P3, and the reason the existing STATUS_CELL_RE is
        not a template here: it pins `**word** (A1)` forms, not glyph+label pairs."""
        return f"{g} {by_glyph[g]}"

    def is_done(g):
        return by_glyph[g] in DONE_LABELS
    missing = [w for w in ("not started", "in progress", "done", "done with deviations")
               if w not in by_label]
    if missing:
        print(f"GUARD: legend has no glyph for {missing} -- not a pass")
        sys.exit(2)

    # §3's status cell is pinned, not scraped. Two of its twelve rows are not a bare
    # glyph -- `**4**` is `🔄 (§3.9 — one requirement transferred, recorded there)` --
    # and taking cell[4] verbatim makes Phase 4's derived value that whole string,
    # which can never equal §1's `🔄 in progress`: the check would ship red on a row
    # that is correct. glyph = the cell's first whitespace-delimited token, and the
    # rest of the cell must be a parenthesised note or the row is reported.
    glyph_alt = "|".join(re.escape(g) for g in sorted(by_glyph, key=len, reverse=True))
    phase_status_re = re.compile(r"^(%s)(?: \(.*\))?$" % glyph_alt, re.S)

    phase_rows, phase_bad, rows_by_token = 0, [], {}
    for rel, cells in table_rows(root, PHASE_TABLE_RE):
        m = PHASE_TOKEN_RE.match(cells[0])
        if not m:
            continue
        phase_rows += 1
        if len(cells) < 5:
            phase_bad.append((rel, cells[0], "<row has %d cells>" % len(cells)))
            continue
        sm = phase_status_re.match(cells[4])
        if not sm:
            phase_bad.append((rel, cells[0], cells[4][:60]))
            continue
        # Last file wins a duplicate token: with the doc set split per phase, two files can
        # both carry a `**2**` row, and the sorted order makes the root doc answer first and a
        # phase file override it -- which is the direction the move wants.
        rows_by_token[m.group(1)] = sm.group(1)

    ms_rows, ms_bad = 0, []
    for rel, cells in table_rows(root, MILESTONE_TABLE_RE):
        if len(cells) < 2:
            continue
        label, cell = cells[0], cells[1]
        # `accepted` is a set in every branch, never a string: a release-only special
        # case would leave two shapes in one function where one generalises, so the two
        # single-valued branches wrap their one string and the release branch below
        # lists the two tokens a not-done release may read.
        accepted = None
        m = MILESTONE_PHASE_RE.match(label)
        if m:
            # Single-phase row: compare to that exact §3 token, not to the phase
            # number's rollup -- §1 has a row per token, and the Phase 1a/1b pair is
            # the pair this catches (a rollup would hide 1a's 🔄 behind Phase 1).
            glyph = rows_by_token.get(m.group(1))
            accepted = {cell_for(glyph)} if glyph else None
        else:
            m = MILESTONE_RANGE_RE.match(label)
            if m:
                lo, hi = int(m.group(1)), int(m.group(2))
                nums = sorted({int(re.match(r"\d+", t).group(0))
                               for t in rows_by_token
                               if lo <= int(re.match(r"\d+", t).group(0)) <= hi})
                if nums:
                    glyphs = [rollup([rows_by_token[t] for t in rows_by_token
                                      if int(re.match(r"\d+", t).group(0)) == n],
                                     by_label) for n in nums]
                    g = rollup(glyphs, by_label)
                    n_open = sum(1 for x in glyphs if x != by_label["not started"])
                    accepted = {"%s (%d of %d)" % (cell_for(g), n_open, len(nums))}
            elif MILESTONE_RELEASE_RE.match(label):
                # The release ships at the end of Phase 9, so it is not started until
                # Phase 9 is done. The other ten §1 rows (the two Research rows, the
                # three requirements.md versions, the two reviews, this file, and the
                # two single-phase rows counted above) have no §3 counterpart.
                #
                # A status cell whose value a checker computes is not editable text:
                # "set the status to X" is an instruction to change the derivation, not
                # the cell. Measured at `1bbddcf:IMPLEMENTATION.md:37`, where the row's
                # prose already described the v0.1.0 tag as existing while the only token
                # this branch accepted was `⬜ not started` -- the state the row wanted
                # had no representation here, so no edit to the cell could express it and
                # the only fix was this derivation. A not-done release now reads either
                # `not started` or `in progress`; when Phase 9 closes, the is_done branch
                # takes over and the accepted set is `cell_for(g)` alone again.
                g = rows_by_token.get("9")
                if g is not None:
                    if is_done(g):
                        accepted = {cell_for(g)}
                    else:
                        accepted = {cell_for(by_label["not started"]),
                                    cell_for(by_label["in progress"])}
        if accepted is None:
            continue
        ms_rows += 1
        if cell not in accepted:
            ms_bad.append((rel, label, cell, accepted))
    return phase_rows, phase_bad, ms_rows, ms_bad


# --- §3's validation-entry headings vs §3's phase table ----------------------------------
#
# `## N.` section numbers are addresses: the README cites `IMPLEMENTATION.md §5-D14`, §3's
# phase rows cite §3.N headings, and R14.2's entries live under §3. Nothing asserted the
# heading set, so `97bd168` deleted `## 4. Decisions log` -- its insert site replaced the
# heading line -- and the file ran 1,2,3,5,6,7 for two commits with every gate green
# (A3's S129; A2 restored the line in `63e05bc`). The `§4 defines 177 ids` line reads
# requirements.md's §4, not this file's, which is why the deletion was invisible: the only
# §4 the tool parses is in the other file. The rule is contiguity from 1 -- the sorted
# numbers must be exactly 1..len(nums) -- which fires on a deletion (1,2,3,5 -> expected
# 1..4), on a duplicate, and on a renumbering, without hardcoding the count of sections.
H2_SECTIONS_RE = re.compile(r"^##\s+(\d+)\.")


def check_h2_sections(root):
    """([numbers], gaps) for the `## N.` headings of every implementation doc.

    Contiguity is checked per file, not across the union. A per-phase file has no `## 3.`
    heading, so a union-wide sort would report a phase-2 file's own [1,2,4,5] as a gap it does
    not have, and -- worse -- a root doc that lost a section can be hidden by numbers from
    another file that happen to fill the hole. numbers is the union (what the printed count is);
    gaps is one (path, sorted numbers found, sequence expected) per file whose own set is not
    exactly 1..len(its numbers). A file with no `## N.` heading at all contributes no gap: an
    index page is allowed to have none, and the union-empty GUARD below still fires when the
    whole doc set has nothing.
    """
    docs = _impl_lines(root)
    if not docs:
        print(f"GUARD: no readable implementation doc for {root} -- file discovery broke, "
              "not a pass")
        sys.exit(2)
    nums, gaps = [], []
    for rel, lines in docs:
        found = [int(m.group(1)) for line in lines
                 if (m := H2_SECTIONS_RE.match(line.strip()))]
        nums += found
        want = list(range(1, len(found) + 1))
        if found and sorted(found) != want:
            gaps.append((rel, sorted(found), want))
    if not nums:
        print(f"GUARD: 0 `## N.` headings parsed across {len(docs)} implementation "
              "doc(s) -- the heading shape moved, not a pass")
        sys.exit(2)
    return nums, gaps


#
# R14.2 makes a validation entry a phase's artifact and R14.9 splits it per owner, but
# nothing tied the entries to the table that is supposed to point at them. §3's phase table
# has a `Validation entry` column and the only rule ever written against its cells was the
# width rule -- so a cell could name any section number, and on the first run this rule was
# written, one did: Phase 2's cell named §3.10, which is `Task-level breakdown (Phase 2,
# expanded)`, while Phase 2's validation entry is §3.12. The cell was written when no Phase
# 2 entry existed and pointed at the nearest thing; `1be97e2` wrote the entry and left the
# cell behind (A3's S79). The coordinator's ask was exactly this -- "if §3.12's heading is
# the canonical address for the Phase 2 entry, that's the kind of fact the checker should be
# able to answer in one grep" -- and the answer is one grep now, plus the failure it needed.
#
# Two rules, one per direction:
#   dangling -- every §3.N written in a Validation entry cell names an existing `### 3.N`
#               heading of any kind (entry, requirement table, or task breakdown), so a
#               renumbered or deleted section can't be cited by a row that survived it;
#   orphan   -- every `### 3.N Phase X validation entry (R14.2)` heading is named by at
#               least one phase-table row, and every row that names it is a row for phase X.
#               The shared-entry case is R14.9's: a heading that says `Phase 1` is named by
#               the `1a` and `1b` rows, so a row token starting with the heading's phase
#               token counts as that phase, not as a mismatch.
#   address  -- a cell that has an address must have one that is a validation entry: the
#               cell's first §ref must name a `Phase X validation entry (R14.2)` heading,
#               not merely a heading (S127's rule 1, unblocked by A2's `63e05bc` writing
#               §3.16). Its sibling -- a non-⬜ row must have an address at all, which fires
#               on rows 1a and 9 -- is staged with the Phase 1a and Phase 9 entries and is
#               not implemented here, so a ⬜-or-empty cell like row 6a's is not reported.
# Both directions are needed and neither subsumes the other: the dangling rule is silent on
# §3.10-vs-§3.12 (both headings exist), and the orphan rule is silent on a cell citing a
# heading that was deleted. Zero headings parsed is a GUARD exit, not a pass.
H3_ANY_RE = re.compile(r"^###\s+(\d+\.\d+)\s+(.+?)\s*$")
H3_VENTRY_RE = re.compile(
    r"^###\s+(\d+\.\d+)\s+Phase\s+(\d+[ab]?)\s+validation entry \(R14\.2\)\s*$")
SEC_REF_RE = re.compile(r"\u00a7(\d+\.\d+)")


def check_validation_entries(root):
    """(headings, entries, rows, dangling, orphans, misaddressed).

    headings  -- every `### N.N <title>` across the implementation docs, {section: (title, path)}
    entries   -- the subset that are R14.2 validation entries, {section: (phase token, path)}
    rows      -- phase-table rows with a full six cells, counted
    dangling  -- (row path, phase token, §ref) for a cell citing a section with no heading
    misaddressed -- (row path, phase token, §ref, title) for a cell whose *address* is a
               heading that exists but is not an R14.2 validation entry (S127's rule 1)
    orphans   -- (entry path, section, phase, why) for an entry its phase row fails to name

    Headings are collected across the union of impl_docs(root), later files overwriting an
    earlier file's entry for the same `N.N` -- which for one doc is the same last-wins rule the
    single-file version already applied to a duplicate heading inside that file.
    """
    headings, entries = {}, {}
    for rel, lines in _impl_lines(root):
        for line in lines:
            m = H3_ANY_RE.match(line)
            if m:
                headings[m.group(1)] = (m.group(2), rel)
            v = H3_VENTRY_RE.match(line)
            if v:
                entries[v.group(1)] = (v.group(2), rel)
    if not headings:
        print(f"GUARD: 0 `### N.N` headings parsed across {len(_impl_lines(root))} "
              "implementation doc(s) -- the heading shape moved, not a pass")
        sys.exit(2)
    if not entries:
        print("GUARD: 0 `### N.N Phase X validation entry (R14.2)` headings parsed -- R14.2 "
              "requires them, so an empty set is the regex breaking, not a pass")
        sys.exit(2)

    # A cell's *address* is its first §ref; everything after it is annotation. Phase 2's
    # cell cites §3.11 (Phase 3's entry) in prose and Phase 3's cites §3.12 the same way,
    # so treating every §ref in the cell as a claim about the entry produced two false
    # orphans on a file with nothing wrong with them. The address is the cell's first ref;
    # the existence rule still applies to all of them.
    primary, rows, dangling, misaddressed = {}, 0, [], []
    for rel, cells in table_rows(root, PHASE_TABLE_RE):
        m = PHASE_TOKEN_RE.match(cells[0])
        if not m or len(cells) < 6:
            continue
        rows += 1
        refs = SEC_REF_RE.findall(cells[5])
        if refs:
            primary.setdefault(refs[0], set()).add(m.group(1))
            # S127's rule 1: the cell's address must be a validation-entry heading, not
            # merely an existing heading. Neither shipped rule can see this case -- the
            # dangling rule is satisfied because the heading exists, and the orphan rule
            # iterates entries, and a requirement table is not one. Phase 5's row was the
            # instance: it addressed §3.7, `Requirement -> file -> status (Phase 5, ...)`.
            # The phase-mismatch half (row 5 addressing Phase 4's entry) stays the orphan
            # rule's, so this fires only on the heading-kind gap and never double-reports.
            if refs[0] in headings and refs[0] not in entries:
                misaddressed.append((rel, m.group(1), refs[0], headings[refs[0]][0]))
        for ref in refs:
            if ref not in headings:
                dangling.append((rel, m.group(1), ref))

    orphans = []
    for sec, (phase, entry_rel) in sorted(entries.items()):
        named_by = primary.get(sec, set())
        valid = {t for t in named_by if t == phase or t.startswith(phase)}
        if not named_by:
            orphans.append((entry_rel, sec, phase,
                            "no phase-table row names it as its Validation entry"))
        for t in sorted(named_by - valid):
            orphans.append((entry_rel, sec, phase,
                            "named as the Validation entry of row **%s**, which is phase %s"
                            % (t, phase)))
    return len(headings), len(entries), rows, dangling, orphans, misaddressed


h2_nums, h2_gaps = check_h2_sections(root)
print(f"h2 sections: {len(h2_nums)} `## N.` headings \u00b7 {len(h2_gaps)} non-contiguous "
      f"numbering")
dump(h2_gaps, lambda rel, found, want:
     f"  {rel}: `## N.` numbers {found}, expected {want}")

phase_rows, phase_bad, ms_rows, ms_bad = check_phase_and_milestone_status(root)
print(f"phase cells: {phase_rows} §3 phase rows · {len(phase_bad)} malformed status "
      f"cells · {ms_rows} §1 phase rows · {len(ms_bad)} disagreeing with §3")
dump(ms_bad, lambda rel, label, cell, accepted: f"  {rel} §1 {label}: {cell!r}, §3 derives "
     + " or ".join(sorted(repr(a) for a in accepted)))
dump(phase_bad, lambda rel, token, cell: f"  {rel} §3 **{token}**: status cell {cell!r} is not a glyph")

ve_headings, ve_entries, ve_rows, ve_dangling, ve_orphans, ve_misaddressed = \
    check_validation_entries(root)
print(f"validation entries: {ve_headings} `### N.N` headings \u00b7 {ve_entries} of them "
      f"R14.2 entries \u00b7 {ve_rows} phase rows \u00b7 {len(ve_dangling)} dangling "
      f"\u00a7 refs \u00b7 {len(ve_orphans)} entries not named by their phase row \u00b7 "
      f"{len(ve_misaddressed)} rows whose address is not a validation entry")
dump(ve_misaddressed, lambda rel, token, ref, title:
     f"  {rel} \u00a73 row **{token}**: addresses \u00a7{ref} ({title}), which is "
     f"not a `Phase X validation entry (R14.2)` heading")
dump(ve_dangling, lambda rel, token, ref: f"  {rel} \u00a73 row **{token}**: \u00a7{ref} has no heading")
dump(ve_orphans, lambda rel, sec, phase, why: f"  {rel} \u00a7{sec} (Phase {phase} entry): {why}")



checked_links, links_bad, labels_bad = check_links(root, files_all)
if not scanned_md:
    print("GUARD: link check scanned 0 markdown files — file discovery broke, not a pass")
    sys.exit(2)
print(f"markdown links: {checked_links} checked \u00b7 {len(links_bad)} broken \u00b7 "
      f"{len(labels_bad)} label mismatches")
dump(links_bad, lambda f, n, tgt: f"  {f}:{n} -> {tgt}")
dump(labels_bad, lambda f, n, text, path: f"  {f}:{n} label {text!r} names {path.rsplit('/', 1)[-1]}, target is " f"{path!r}")

# --- finding ids (docs/reviews/finding-index.md, the S-ledger) -----------------------
# "A3's S26" is cited from internal/store/statements.go, and before the ledger existed the id
# was defined only inside a commit-message body -- a different repository object, so a reader
# could not check what the finding said, what fixed it, or whether the id was real at all. The
# ledger is now the definition and this is the gate. One direction fails the build: a cite
# naming an id with no row is a typo or a renumbering, which is what the R-id check above
# exists to catch, and the S-series has the same failure surface with none of the coverage.
# The other direction -- a row nothing cites -- was printed and never failed, on the grounds
# written here: S33 and S36 are findings that exist without being cited yet, and a hard rule
# there would force the table to invent citations to satisfy its own tool. That objection is
# now scoped instead of general (S229): it holds for `open` and `unresolvable` rows, where
# there is genuinely nothing to cite, and not for a `fixed` row whose fix names nothing. The
# grammar is UNCITED_EXEMPT_RE below the print, docs/reviews/finding-index.md's preamble states
# the same rule in prose, and S40's `fixed -- <reason>` row is the precedent being generalised.
# FINDING_DOC and FINDING_ROW_RE are defined above path_citations, which needs them (S121).
FINDING_CITE_RE = re.compile(r"\bA3's\s+(S\d{1,3})\b")
# Wider than CITE_EXTS on purpose. The R-id check scans .md/.yml/.go because an R-id in a
# .tsx file has to resolve against §4, and adding .tsx there would change what that check
# accepts. A finding id only has to resolve against the ledger, which is cheap and closed, so
# the six S-cites living in web/src/**.tsx -- S21, S22, S23 -- are in scope here.
# .py joined the set for A3's S164: PATH_CITE_EXTS (:235) has read .py since S118, so an
# `A3's S118` in this file's own comments was a fact the finding tier never counted --
# 10 of the 74 rows the gate called "never cited" are cited here.
FINDING_EXTS = CITE_EXTS | {".tsx", ".ts", ".py"}

def finding_rows(root):
    """{id: (line, status cell, cell count)} for every ledger row, first row per id (A3's S229).
    The third field is A3's S410: reading the status at the fixed index 5 graded a cell that is
    not the status column on any row of the wrong width -- seven rows did that, S383's yielding
    `69b101f` as both its status and its rev; the header's width is returned beside it so the
    caller names the width a row disagrees with instead of inventing one."""
    p = root / FINDING_DOC
    if not p.is_file():
        print(f"GUARD: {FINDING_DOC} missing -- it is the definition of every \"A3's S<NN>\" "
              f"cite in the tree; deleting it is not a pass")
        sys.exit(2)
    lines = p.read_text(errors="replace").splitlines()
    out = {}
    width = max([len(split_row_esc(l)) for l in lines if l.startswith("| id |")], default=0)
    for line in lines:
        m = FINDING_ROW_RE.match(line)
        if not m or m.group(1) in out: continue
        cells = split_row_esc(line)
        out[m.group(1)] = (line, cells[5] if len(cells) > 5 else "", len(cells))
    if not out:
        print(f"GUARD: {FINDING_DOC} parsed 0 finding ids -- the table shape changed, not a pass")
        sys.exit(2)
    return out, width

def finding_ledger():
    return set(finding_rows(root)[0])

def finding_cites():
    out = []
    for rel in files_all:
        p = root / rel
        if not p.is_file(): continue
        if p.suffix not in FINDING_EXTS and p.name not in CITE_NAMES: continue
        # A3's S165: the regex's \s+ spans a newline, so a cite written as
        # `A3's_newline_S97` matched only when the whole file was scanned at once; the
        # per-line loop split it in half and lost it. Scan the text, derive the line.
        text = p.read_text(errors="replace")
        for m in FINDING_CITE_RE.finditer(text):
            out.append((rel, text.count("\n", 0, m.start()) + 1, m.group(1)))
    return out

frows, fwidth = finding_rows(root)
ledger_ids = finding_ledger()
fcites = finding_cites()
cited_f = {t for _, _, t in fcites}
finding_bad = sorted({(f, n, t) for f, n, t in fcites if t not in ledger_ids})
uncited_f, row_width_bad = sorted(ledger_ids - cited_f, key=lambda s: int(s[1:])), sorted(t for t in frows if frows[t][2] != fwidth)
print(f"finding ids: {len(ledger_ids)} in {FINDING_DOC} · {len(cited_f)} cited across "
      f"{len({f for f, _, _ in fcites})} files · {len(finding_bad)} cites with no row · "
      f"{len(uncited_f)} rows never cited · {len(row_width_bad)} of the wrong width")
dump(finding_bad, lambda f, n, t: f"  {f}:{n}: {t} is cited but has no row in {FINDING_DOC}")
dump(uncited_f, lambda t: f"  {t} has a row and no cite -- its status column says whether that is expected")
dump(row_width_bad, lambda t: f"  {t} parses to {frows[t][2]} cells, the header has {fwidth}")

# The status column that sentence points at now has a documented vocabulary and a parser
# (A3's S229). An uncited row is legal only if its status grants the exemption: `open` and
# `unresolvable` are exempt by status -- an open row has nothing done in its name to carry a
# cite, and S33's unresolvable row exists to receive one -- while a `fixed`/`ruled` row has to
# write the reason in the two-form grammar below, generalised from S40's `fixed -- <reason>`.
# The artifact half of `cite owed in` must be a token the row itself names, so the reason
# cannot be invented; `msg-only` names the commit whose message carries the cite that the file
# scan does not count. A row WITH a cite needs neither form.
UNCITED_EXEMPT_RE = re.compile(
    r"^(fixed|ruled|rejected) -- (?:cite owed in `(?P<art>[^`]+)`|msg-only: `(?P<sha>[0-9a-f]{7,40})`)$")

def uncited_without_exemption(rows, cited):
    """Uncited rows whose status cell grants no exemption (A3's S229)."""
    bad = []
    for t in sorted(set(rows) - cited, key=lambda s: int(s[1:])):
        line, st, _ncells = rows[t]
        if st in ("open", "unresolvable"): continue
        m = UNCITED_EXEMPT_RE.match(st)
        if m and (m.group("art") is None or m.group("art") in line): continue
        bad.append(t)
    return bad

uncited_bad = uncited_without_exemption(frows, cited_f)
print(f"uncited exemptions (S229): {len(uncited_f)} uncited rows \u00b7 "
      f"{len(uncited_bad)} with no exemption (failed)")
dump(uncited_bad, lambda t: f"  {t} status {frows[t][1]!r} is neither an exempt status nor "
                            f"the annotated form")

# The header's declared counts are now checked against the parsed table instead of asserted
# in prose. The doc used to claim the number was "the same number
# `scripts/check-parity-matrix.py` prints as `finding ids:`, so a disagreement between the two
# is a stale header rather than a missing row" -- and nothing compared them: with the table at
# 85 rows, editing the sentence to `The table holds 84 rows` printed `finding ids: 85` and
# exited 0 (A3's S91). The sentence described a check rather than being one, which is S80's
# class in the header's own voice. Both declared forms are parsed now: the prose count, and the
# `N ids, S1-SNN` cell of the id-form table, whose range end is checked against the maximum
# parsed id as well as against the count.
HDR_PROSE_RE = re.compile(r"The table holds (\d+) rows")
HDR_FORM_RE = re.compile(r"^\| `A3's S<NN>` \| current \| this table \| (\d+) ids, S1[\u2013-]S(\d+) \|")
_ledger_text = (root / FINDING_DOC).read_text(errors="replace")
_max_id = max(int(x[1:]) for x in ledger_ids)
header_bad = []
_m = HDR_PROSE_RE.search(_ledger_text)
if not _m:
    header_bad.append("header prose: no `The table holds N rows` sentence -- the coverage "
                      "claim was deleted rather than updated")
elif int(_m.group(1)) != len(ledger_ids):
    header_bad.append(f"header prose: declares {_m.group(1)} rows, the table parses to "
                      f"{len(ledger_ids)}")
_forms = [line for line in _ledger_text.splitlines() if HDR_FORM_RE.match(line)]
if not _forms:
    header_bad.append("id-form table: no `| `A3\'s S<NN>` | current | this table | "
                      "N ids, S1-SNN |` row to check the count against")
for _row in _forms:
    _f = HDR_FORM_RE.match(_row)
    if int(_f.group(1)) != len(ledger_ids):
        header_bad.append(f"id-form table: declares {_f.group(1)} ids, the table parses to "
                          f"{len(ledger_ids)}")
    if int(_f.group(2)) != _max_id:
        header_bad.append(f"id-form table: declares the range ending at S{_f.group(2)}, the "
                          f"highest parsed id is S{_max_id}")
print(f"finding header: {len(header_bad)} declared counts disagreeing with the parsed table")
dump(header_bad, lambda t: f"  {t}")

# --- D-id space (A3's S155) ---------------------------------------------------------------
# requirements.md:503's R14.4 ruling is the grammar; this is the enforcement. The finding it
# rules on: IMPLEMENTATION.md's §4 Decisions log (22 ids) and §5 Deviations from the spec (20
# ids) share one D-id space, so twenty numbers address two rows each and a bare `D18` anywhere
# else in the repo means nothing on its own -- which row it means is reader memory. The tier
# parses the two tables separately, grades every `§4-D18`/`§5-D18` mention against the set that
# section actually defines (the R-id tier's `0 not defined by §4` shape), and grades a bare
# `D18` outside the tables as ambiguous when the number is in both sets. The dotted `D4.18` the
# finding proposed is rejected because `D4` is itself one of the twenty colliding ids, so the
# dotted form reads first as "D4's sub-item 18" and inherits the ambiguity it removes. The scan
# set is tracked .md outside PATH_SKIP_DIRS, the scope check_id_cites uses; a table row's own
# id cell is a definition, not a cite, so it is stripped before the line is scanned.
D_SECTION_RE = re.compile(r"^##\s+(\d+)\.\s")
D_ROW_ID_RE = re.compile(r"^\|\s*(?:\*\*)?D(\d{1,3})(?:\*\*)?\s*\|")
D_NS_RE = re.compile(r"\u00a7([45])[\u2011 \-]D(\d{1,3})\b")
D_BARE_RE = re.compile(r"(?<![A-Za-z0-9_\u00a7\u2011\-])D(\d{1,3})\b")
# Every (file, token) pair where the token is defined by *both* D tables, measured from the
# tree at the rev this tier landed -- generated, not hand-written, the way MSG_CITE_EXEMPT was.
# The table can only shrink: a new bare mention of a shared token fails until it is spelled
# `§4-D18`/`§5-D18` or added here with a reason, and a key whose mentions all get spelled
# becomes an orphan exemption, which also fails.
D_BARE_EXEMPT_KEYS = {
    ('.claude/agents/a2-api-metrics.md', 'D13'),
    ('.claude/agents/a3-review.md', 'D13'),
    ('.claude/agents/a3-review.md', 'D14'),
    ('.claude/agents/a3-review.md', 'D20'),
    ('.claude/agents/a4-frontend.md', 'D12'),
    ('CHANGELOG.md', 'D12'),
    ('CHANGELOG.md', 'D13'),
    ('CHANGELOG.md', 'D16'),
    ('CHANGELOG.md', 'D18'),
    ('CHANGELOG.md', 'D19'),
    ('CHANGELOG.md', 'D20'),
    ('IMPLEMENTATION.md', 'D12'),
    ('IMPLEMENTATION.md', 'D13'),
    ('IMPLEMENTATION.md', 'D16'),
    ('IMPLEMENTATION.md', 'D17'),
    ('IMPLEMENTATION.md', 'D6'),
    ('README.md', 'D9'),
    ('docs/agents.md', 'D12'),
    ('docs/agents.md', 'D13'),
    ('docs/agents.md', 'D6'),
    ('docs/requirements/open-questions.md', 'D3'), ('docs/requirements/review-log.md', 'D13'), ('docs/requirements/review-log.md', 'D14'), ('docs/requirements/review-log.md', 'D16'), ('docs/requirements/review-log.md', 'D18'),
    ('docs/reviews/finding-index.md', 'D1'),
    ('docs/reviews/finding-index.md', 'D14'),
    ('docs/reviews/finding-index.md', 'D18'),
    ('docs/reviews/finding-index.md', 'D19'),
    ('docs/reviews/finding-index.md', 'D20'),
    ('docs/reviews/finding-index.md', 'D3'),
    ('docs/reviews/finding-index.md', 'D4'),
    ('docs/reviews/finding-index.md', 'D5'),
    ('docs/reviews/v0.3.0-architecture-review.md', 'D12'),
    ('docs/reviews/v0.3.0-architecture-review.md', 'D13'),
    ('requirements.md', 'D1'),
    ('requirements.md', 'D12'),
    ('requirements.md', 'D13'),
    ('requirements.md', 'D14'),
    ('requirements.md', 'D18'),
    ('requirements.md', 'D19'),
    ('requirements.md', 'D2'),
    ('requirements.md', 'D20'),
    ('requirements.md', 'D3'),
    ('requirements.md', 'D4'),
    ('requirements.md', 'D5'),
    ('requirements.md', 'D9'),
}

D_GRANDFATHERED = "grandfathered by the S155 ruling (2026-11-26): the bare mention predates the tier"
D_BARE_EXEMPT = {k: D_GRANDFATHERED for k in D_BARE_EXEMPT_KEYS}


def check_d_ids(root, exempt=None):
    """(ns_checked, ns_bad, bare_total, bare_bad, orphans, d4, d5) for D-id citations.

    d4/d5 are the id sets the implementation docs' two D tables define, unioned over
    impl_docs(root). ns_bad is every
    `§N-D<n>` mention whose number that section does not define; bare_bad is every bare
    `D<n>` mention outside the two tables that names nothing at all, or names a token defined
    by both tables without an entry in `exempt`; orphans is an exemption key with no mention
    left behind it. `exempt` is injectable so the tier can be mutation-tested against a table
    that is not the shipped one, the way check_commit_citations does it.
    """
    exempt = D_BARE_EXEMPT if exempt is None else exempt
    # The two D tables' rows, aggregated over every implementation doc: `cur` resets per
    # file, seeded from the filename for the two decomposed files (a `# Decisions log` H1
    # gives D_SECTION_RE no `## 4.` heading to read) and None for every other doc.
    tables = {}
    for _rel, impl in _impl_lines(root):
        cur = {"docs/implementation/decisions.md": 4, "docs/implementation/deviations.md": 5}.get(_rel)
        for line in impl:
            m = D_SECTION_RE.match(line)
            if m:
                cur = int(m.group(1))
                tables.setdefault(cur, [])
            elif cur is not None:
                tables[cur].append(line)
    d4 = {m.group(1) for line in tables.get(4, []) if (m := D_ROW_ID_RE.match(line))}
    d5 = {m.group(1) for line in tables.get(5, []) if (m := D_ROW_ID_RE.match(line))}
    if not d4 or not d5:
        print(f"GUARD: D-id tables parsed to \u00a74={len(d4)} ids \u00b7 \u00a75={len(d5)} ids "
              f"-- the row shape moved, not a pass")
        sys.exit(2)
    shared = d4 & d5

    ns_checked, ns_bad, bare_bad = 0, [], []
    bare_all = {}
    for rel in tracked_files(root):
        if not rel.endswith(".md") or any(rel.startswith(d) for d in PATH_SKIP_DIRS):
            continue
        for i, line in enumerate(lines_of(root, rel), 1):
            m = D_ROW_ID_RE.match(line)
            scan = line[m.end():] if m else line
            namespaced = list(D_NS_RE.finditer(scan))
            for cm in namespaced:
                ns_checked += 1
                sec, num = cm.group(1), cm.group(2)
                if num not in (d4 if sec == "4" else d5):
                    ns_bad.append((rel, i, cm.group(0), f"\u00a7{sec} does not define D{num}"))
            for cm in D_BARE_RE.finditer(D_NS_RE.sub("", scan)):
                key = (rel, "D" + cm.group(1))
                bare_all[key] = bare_all.get(key, 0) + 1

    for (rel, tok) in sorted(bare_all):
        num = tok[1:]
        if (rel, tok) in exempt:
            continue
        if num in shared:
            bare_bad.append((rel, tok, f"D{num} is defined by both \u00a74 and \u00a75"))
        elif num not in d4 and num not in d5:
            bare_bad.append((rel, tok, f"D{num} is defined by neither \u00a74 nor \u00a75"))
    orphans = [k for k in sorted(exempt) if k not in bare_all]
    return ns_checked, ns_bad, sum(bare_all.values()), bare_bad, orphans, d4, d5


d_ns_checked, d_ns_bad, d_bare_total, d_bad, d_orphans, d4_ids, d5_ids = check_d_ids(root)
print(f"d-ids: §4 defines {len(d4_ids)} ids · §5 defines {len(d5_ids)} ids · "
      f"{len(d4_ids & d5_ids)} shared · {d_ns_checked} namespaced cites · "
      f"{len(d_ns_bad)} unresolvable (failed) · {d_bare_total} bare mentions · "
      f"{len(d_bad)} not exempt (failed) · {len(d_orphans)} orphan exemptions")
dump(d_ns_bad, lambda rel, i, raw, why: f"  {rel}:{i}: `§{raw.split('§')[1]}` -- {why}", cap=10)
dump(d_bad, lambda rel, tok, why: f"  {rel}: `{tok}` -- {why}", cap=10)
dump(d_orphans, lambda k: f"  orphan D-id exemption: {k[0]} {k[1]} -- {D_BARE_EXEMPT[k]}", cap=10)


# --- blast-radius line (A3's S184) --------------------------------------------------------
# The convention 90 of the 744 reachable commits follow -- measured this session with the
# command the row names (`git log -1 --format=%B $r | grep -icE 'blast radius|strands no cite'`
# per rev), against the 73 of 137 the row itself pinned. S184's fix-owed is binary: run that
# command as a tier, or stop calling the line a convention. This is the tier.
#
# Scope is the window the cite tiers use (MSG_CITE_WINDOW), not HEAD alone -- A3's S341.
# The paragraph this replaces claimed the window "would need an exemption per historical
# message -- 25 of the last 40 have no line"; measured at fc1ca42 the window holds 40 lines
# and 0 gaps, so the grandfather table the widening needed is empty and a commit can no longer
# escape the tier by aging out of HEAD. Widening is free now and costs one row per stale or
# misstated message for as long as it is deferred, which is the ground S341 was filed on.
# The regex keeps the row's own two accepted phrasings: `blast radius` for the canonical
# 2ed6cd7 paragraph -- the file's line delta, the count of cites the delta moves, and
# which ones get fixed in the same commit -- and `strands no cite`, the efddd5b S188 form.
BLAST_RE = re.compile(r"blast radius|strands no cite", re.I)
# A3's S285: presence was the whole tier, so a message could misstate its own diff and still
# score rc=0. Measured two ways -- the first rebase of the ce6f274 chain produced six messages
# reading `2 paths, 2 insertions, 0 deletions` over a 2/2/2 diff (the builder summed numstat's
# deletions column into insertions and its path column into deletions) and all six scored
# rc=0 -- and over the last 40 reachable commits, 23 numeric lines match their
# `git show --numstat` while one, 3e70263 (`1 path, 1 insertion, 1 deletion` over a 1/22/2
# diff), does not, also at rc=0. The three numbers are now parsed and compared to the same
# commit's numstat; the `strands no cite` form has no numbers and merges have no numstat.
BLAST_NUMS_RE = re.compile(
    r"^Blast radius:\s*(\d+)\s+paths?,\s*(\d+)\s+insertions?,\s*(\d+)\s+deletions?",
    re.M | re.I,
)
# S285 also tightens *presence* from a substring match to a line match: S184's documented
# command is `grep -icE 'blast radius|strands no cite'`, which prose alone satisfies -- an
# amended message whose body mentions a blast radius but has no such line scored rc=0.
BLAST_LINE_RE = re.compile(r"^Blast radius:", re.M | re.I)
STRANDS_LINE_RE = re.compile(r"^\s*[-*]?\s*strands no cite\b", re.M | re.I)

def check_blast_radius(root):
    """(scanned, present, bad) over the last MSG_CITE_WINDOW messages; (0, 0, []) with no HEAD.

    The python form of the command in S184's prose, memoized through _git_run so the tier and
    the documented command cannot drift apart. `bad` carries, per message, the defects the tier
    can see there: the missing line (S184), numbers that disagree with that commit's numstat
    (A3's S285), and a trailer block git cannot parse (A3's S284). A3's S341 widened the scan
    from HEAD alone to the window the cite tiers walk: measured at fc1ca42 that window
    holds 40 messages, 40 lines and 0 misstated numbers -- an empty exemption table now.
    """
    shas = (_git_run(root, "log", "--format=%H") or "").split()[:MSG_CITE_WINDOW]
    bad, present = [], 0
    for head in shas:
        body = _git_run(root, "log", "-1", "--format=%B", head) or ""
        if not (BLAST_LINE_RE.search(body) or STRANDS_LINE_RE.search(body)):
            bad.append((head, "no `Blast radius:` paragraph and no `strands no cite` line"
                              + (" (the phrase occurs only in prose, or in the `gates:` line that "
                                 "quotes it -- S285)" if BLAST_RE.search(body) else "")))
            continue
        present += 1
        nums = BLAST_NUMS_RE.search(body)
        parents = (_git_run(root, "log", "-1", "--format=%P", head) or "").split()
        if nums and not parents[1:]:
            rows = [r.split("\t") for r in
                    (_git_run(root, "show", "--numstat", "--format=", head) or "").splitlines()
                    if r.strip()]
            actual = (len(rows),
                      sum(int(c[0]) for c in rows if c[0].isdigit()),
                      sum(int(c[1]) for c in rows if c[1].isdigit()))
            claimed = (int(nums.group(1)), int(nums.group(2)), int(nums.group(3)))
            if claimed != actual:
                bad.append((head, "line claims %d paths, %d insertions, %d deletions; "
                                  "`git show --numstat` is %d paths, %d insertions, %d "
                                  "deletions" % (claimed + actual)))
        trailer = (_git_run(root, "log", "-1",
                            "--format=%(trailers:key=Co-Authored-By,valueonly=true)", head) or "").strip()
        if not trailer:
            bad.append((head, "no parseable `Co-Authored-By:` trailer (S284's block grammar)"))
    return len(shas), present, bad


blast_scanned, blast_present, blast_bad = check_blast_radius(root)
print(f"blast-radius line (S184): {blast_scanned} messages scanned · "
      f"{blast_present} present · {len(blast_bad)} defects (failed)")
dump(blast_bad, lambda s, why: f"  {s[:7]}: {why}", cap=5)

# --- message finding-id cites (A3's S177) --------------------------------------------------
# `finding_cites()` (:1634) applies FINDING_CITE_RE to files from `git ls-files` only, so an id
# cited in a commit subject and nowhere else is never row-checked. Two live instances, both
# outside the file scan: `22c3a44`'s subject "(S173 follow-up)" named an id with no row anywhere,
# and `e28788b`'s "A4: fix S176" cited S176 four hours before S176's row existed. S177's own
# fix-owed -- "run FINDING_CITE_RE over the messages the message tier already parses" -- would
# have missed the first instance, because FINDING_CITE_RE requires the `A3's ` prefix and that
# subject carries a bare id. So this tier takes both forms: qualified `A3's S<NN>` anywhere, and
# bare `S<NN>` only for NN >= 12. The source-id namespace runs to S11, not S10 --
# `internal/collector/collector.go:98` is `SourceClusterStatus SourceID = "S1"` and
# `internal/collector/collector.go:150` is `SourceK8sEvents SourceID = "S11"`, R5.9's ruling
# (`requirements.md:133`, which also moves this doc's own collision bound from "source ids stop at
# S10, so S1-S10 are ambiguous" to S11) -- so a bare S11 names a source *and*
# `docs/reviews/finding-index.md:85`'s sql.go row, and the safe bare floor is one above the
# namespace. Measured over all 745 reachable messages with this pattern: 178 distinct ids >= 12,
# every one of them a finding id, 5 without rows (S15, S19, S20, S24, S173) -- no false positives.
# The qualified arm costs nothing at the boundary: no message in the history writes `A3's S11`.
# Scope is the window the path tier scans (MSG_CITE_WINDOW), not all history: the four older gaps
# are pre-existing holes the header already tolerates (it declares 190 ids spanning S1-S196 with
# 6 gaps), and widening the scan would make this commit author four rows it has no evidence for.
# The window's ids all have rows; S173 gets its row in the same commit because the row is what
# S177 owes, not because the tier needs it to pass.
MSG_FID_RE = re.compile(r"A3's\s+(S\d{1,3})\b|\bS(\d{1,3})\b")

def check_message_finding_cites(root, n=MSG_CITE_WINDOW, known=None):
    """(cited, missing) for finding ids in the scanned messages; `known` injectable for tests.

    `known=None` uses the parsed index. Passing a set mutation-tests the tier against a table
    that is not the shipped one -- the same seam `check_commit_citations` exposes with `exempt`.
    """
    shas = (_git_run(root, "log", "--format=%H") or "").split()
    if n is not None:
        shas = shas[:n]
    known = ledger_ids if known is None else known
    cited, missing = set(), []
    for sha in shas:
        for line in (_git_run(root, "log", "-1", "--format=%B", sha) or "").split("\n"):
            for m in MSG_FID_RE.finditer(line):
                if m.group(2) and int(m.group(2)) < 12:
                    continue          # ambiguous with the S1..S11 data-source ids
                gid = m.group(1) or f"S{m.group(2)}"
                if gid in cited:
                    continue
                cited.add(gid)
                if gid not in known:
                    missing.append((sha[:7], gid))
    return len(cited), sorted(missing, key=lambda x: (int(x[1][1:]), x[0]))


msg_fid_cited, msg_fid_bad = check_message_finding_cites(root)
print(f"message finding-id cites (S177): {msg_fid_cited} distinct ids cited in "
      f"{MSG_CITE_WINDOW} messages · {len(msg_fid_bad)} with no row (failed)")
dump(msg_fid_bad, lambda s, gid: f"  {s}: {gid}", cap=5)
# --- this file's own shape ---------------------------------------------------------------
# dump() is the only sanctioned way to print a capped enumeration, because it prints the
# withheld count: a summary line and the list under it cannot disagree (dump's docstring
# records the 25-vs-20 report that made this necessary). A bare `for x in things[:20]:` at
# module level is the shape there were seventeen of, and it now fails the build -- the rule
# has a source in code, not a comment saying "prefer a helper".
SELF = pathlib.Path(__file__).read_text(errors="replace").splitlines()
SELF_SLICE_RE = re.compile(r"^for .* in [A-Za-z_][A-Za-z0-9_]*\[:\d+\]:\s*$")
self_bad = [n for n, line in enumerate(SELF, 1) if SELF_SLICE_RE.match(line)]
print(f"checker self-lint: {len(self_bad)} bare capped loops "
      f"(dump() is the only sanctioned form)")
dump(self_bad, lambda n: f"  {__file__}:{n}: {SELF[n - 1]}", cap=5)

# A3's S281, round four: the commit-message gates line used to be hand-assembled from five
# printed lines, which let a message claim it matched the output while omitting the one line
# with nonzero failures -- the report-only non-md tier, 47 wrong at `5a36083`. The line is now
# emitted here from the same variables the tiers print, and the rc is computed once and shared
# with sys.exit so the line and the exit code cannot disagree.  A3's S417 renames the generated-target segment below from `above baseline` to `disagreeing`: the tier grades by equality now, so a row sitting *under* its baseline fails too, and `above` was the `>` era's word for the one direction it saw.
rc = 1 if (bad or missing or cite_bad or path_bad or ambiguous or links_bad or header_bad
              or id_orphans or path_orphans or content_orphans or labels_bad or status_bad
              or phase_bad or ms_bad or finding_bad or unbound_notes
              or width_bad or idc_bad or ve_dangling or ve_orphans or ve_misaddressed
              or h2_gaps or self_bad or msg_bad or msg_amb or msg_orphans
              or d_ns_bad or d_bad or d_orphans
              or blast_bad or msg_fid_bad or uncited_bad or code_new or ug_new or row_width_bad) else 0
print(f"gates: rc={rc} (path citations {checked_path} resolved, {len(path_bad)} wrong, "
      f"{len(unresolved)} unresolvable, {len(ambiguous)} ambiguous, {exempt_path} exempt, "
      f"{len(content_pairs)} content-exempt, {len(path_orphans)} orphan exemptions; "
      f"non-md path citations (baselined) {code_checked} checked, {len(code_bad)} wrong, "
      f"{len(code_amb)} ambiguous, {len(code_unres)} unresolvable, {len(code_new)} above baseline; "
      f"generated-target cite form (baselined) {sum(ug_actual.values())} unrevved, "
      f"{len(ug_new)} disagreeing; "
      f"non-md id-vs-cite (report-only) {idc_code_checked} checked, "
      f"{len(idc_code_bad)} wrong; "
      f"message tier {msg_scanned} messages, {msg_checked} cites, {len(msg_bad)} wrong, "
      f"{len(msg_unres)} unresolvable, {len(msg_amb)} ambiguous, {msg_ex} exempt, "
      f"{len(msg_orphans)} orphan exemptions; "
      f"finding ids {len(ledger_ids)}, {len(finding_bad)} cites with no row, "
      f"{len(uncited_f)} rows never cited, {len(row_width_bad)} of the wrong width; "
      f"finding header {len(header_bad)} declared counts disagreeing; "
      f"blast radius {blast_scanned} scanned, {blast_present} present, "
      f"{len(blast_bad)} defects)")

sys.exit(rc)

