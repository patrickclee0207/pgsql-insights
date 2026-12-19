# Agent specification

The rules for how this project uses subagents, written down so a future run reproduces the same
setup instead of rediscovering it. The constraint comes from the original brief; everything after
§2 is practice that the first run earned and that is easy to lose.

**Machine-readable definitions live in [`.claude/agents/`](../.claude/agents)** — one file per
slot, with the frontmatter (`name`, `description`, `model`) the Agent tool needs to spawn them.
This document is the *why* and the *expectations*; those files are the *what gets loaded*. If the
two disagree, the frontmatter wins on spawn mechanics and this file wins on charter.

---

## 1. The cap (from the brief, amended by the user on 2026-11-22, on 2026-12-05, on 2026-12-15 and on 2026-12-16)

The brief's original wording:

> *"you shall spread the work throughout this WHOLE process amongst a maximum of 4 subagents —
> two opus and two sonnet — a total of 4 subagents at maximum."*

The user's first amendment (2026-11-22), verbatim:

> *"let's bump up to 6 total subagents max- 3 sonnet, 3 opus - going forward"*

The user's second amendment (2026-12-05) set it at **four agents in parallel including the
coordinator session (sonnet) plus `a1-backend` (opus), `a3-review` (opus) and
`a4-frontend` (sonnet)**. The third (2026-12-15) sets it at **two spawned subagents — one
opus and one sonnet — with the session not counted**, so three processes in parallel. The **fourth (2026-12-16)** raises the sonnet side to **two or three sonnets** beside the single opus slot, the session still uncounted, so an instance may be spawned per task at a disjoint pathspec rather than queued behind one slot.

**Consequence worth stating plainly:** once the slots exist, all further work is *reuse*. New
work goes to an existing slot via `SendMessage`, never to a fresh `Agent` spawn — the
amendments changed the number, never the rule.

## 2. Saturation (the cap is a floor, not just a ceiling)

Respecting the cap and using it are different things. A run where one agent works and the rest wait
is *compliant and wasteful* — the budget is being spent on serialization. This was called out on
2026-11-21 (*"you should try to scale out the work more to max of 4 total subagents"*) after Phase
1a was progressing through one agent while three sat idle, and again on 2026-11-22
(*"be sure to keep the 4 slots active"*) — which is what led to the cap being raised to six rather
than the idleness being fixed. Six idle-capable slots serialising through one is worse, not better,
than four doing it.

**The rule:** before starting work, enumerate which slots are active, and dispatch to the idle ones
*in the same turn*. This matters most when the critical path is narrow — Phase 1a → 2 → 3 is a
single chain, so only one agent can be *on* it, and the answer is to pull work off the chain
(the chart half, the docs half, the review queue), not to wait.

**And check the roster before addressing a message.** Sending a phase brief to the wrong slot
produces two agents on one phase and one idle — which happened once (a Phase 4 brief went to A4,
who owns frontend/Helm/docs, when the phase is assigned to A2).

## 3. The six slots

| Slot | Name | Model | Spawned for | Now owns |
|---|---|---|---|---|
| **Coordinator** | *(the session itself)* | sonnet | *(the parent session — not counted against the 2026-12-16 cap of one opus and two-or-three sonnets; it was one of the four under the 2026-12-05 rule)* | Dispatch, verification before forwarding, the shared-tree commit gates |
| **A1** | `a1-backend` | opus | **vacated 2026-12-15, not merged** — Cloud SQL Query/System Insights research | Go backend: discovery, collector framework, PG version matrix, `cmd/pgsi`, `api/dto`, `internal/api/server.go` |
| **A2** | `a2-api-metrics` | sonnet | **vacated 2026-12-15, not merged** — CNPG research (done) | API surface: `internal/api/*.go` except `server.go` and `dto/` (the handlers, `auth.go`, `cors.go`, `spa.go`), the OpenAPI document, `internal/metrics/` and the PromQL pair; plus `ci.yml` and the root `Makefile` (D6's pairing). Phases 5 and 7 per §7.2 |
| **A3** | `a3-review` | opus | Round-1 adversarial architecture review | Architecture, spec maintenance, per-phase validation, review of every spec change |
| **A4** | `a4-frontend` | sonnet | Round-1 adversarial product review | `web/` shell + build (`App.tsx`, `routes.ts`, `web/src/api/`, `web/src/lib/`, `web/src/state/`, `styles/`, `dist`, `e2e`, `web/src/test/`, and the `web/*.config.*` + `embed.go` at the `web/` root), `web/src/pages/**` + `web/src/components/**` (folded from A6 on 2026-12-05), Helm chart, packaging, docs |
| **A5** | `a5-query-store` | opus | **vacated 2026-12-15, not merged** — *(added with the 2026-11-22 cap raise)* | `internal/query/` (normalizer, fingerprints, top-N), `internal/store/` (SQLite query store, retention, rollups), and the `pg_stat_statements` collector; Phase 3 per §7.2, taken from A1 |

**The cap's history, and the 2026-12-15 amendment.** The cap went 4 → 6 on 2026-11-22 (the
amendment quoted in §1), back to 4 on 2026-12-05 — counting the coordinator session as one of
the four, two opus (`a1-backend`, `a3-review`) and two sonnet (the session, `a4-frontend`) —,
back to 6 on 2026-12-11 ("6 — full roster"), and to **2** on 2026-12-15: *"Instead of max 6,
let's keep it to max 2 (one sonnet model and one opus model based subagents of whatever
specification you think is best for the task at hand)."* That wording enumerates *subagents*, so
the session is not one of the two: the cap is two spawns (`a3-review` opus, `a4-frontend`
sonnet) beside the coordinator, three processes in parallel. A1, A2 and A5 are **vacated, not
merged** — the form the 2026-12-11 refill used for the 2026-12-05 vacancies — and their rows
stay above so the pathspecs and the exempted `D6` mention keep their home; A6 stays folded.

Phase → slot assignment is authoritative in [`requirements.md` §7.2](../requirements.md), not here.
This table is the *who*; §7.2 is the *what*. The roster table in
[`IMPLEMENTATION.md` §2](../IMPLEMENTATION.md) no longer exists -- §2 keeps its heading and defers
here (`IMPLEMENTATION.md:43-46`) -- so this table and [`requirements.md` §7.1](../requirements.md)
are the two copies left, and §7.1 is the one that must not diverge from it. **Owner of this section
(ruled A3, 2026-12-11, on the coordinator's question): A3's** -- the grounds are in
[`requirements.md` §7.1](../requirements.md) and restated at §8's table below.

**What dispatching a vacated slot means (ruled A3, 2026-12-15).** The three
`vacated 2026-12-15, not merged` markers in the table above are correct and stay: the roles were
vacated, not merged, and dispatching one does not re-activate it. What the coordinator has been
dispatching this session are per-task instances of those roles -- a brief written to A1's, A2's or
A5's pathspec, executed, committed, and attributed to that slot for ownership purposes -- and the
marker survives each one, because what was vacated is the standing slot, not the file set. The
corollary is the part a coordinator gets wrong: an instance's work is still graded against the
vacated row's pathspec, so an A2 instance editing `internal/api/server.go` is an ownership
question this table has to answer rather than a file nobody owns.

**Registration-only edits to another slot's file (ruled A3, 2026-12-15; second instance after
`A3's S236`).** A2's `33c8834` added 14 lines to `internal/api/server.go`, which the table above
assigns to A1 and withholds from A2 by name ("`internal/api/*.go` except `server.go` and `dto/`").
Ruled: a **standing carve-out**. A non-owning slot may make a *registration-only* edit to a file
another slot owns -- one that adds a field, a parameter, or a call site wiring something the
owning slot already built, and changes no behaviour that lives in the file itself. The grounds:
the alternative is that every mount of a new component queues behind the owner, and both
precedents this slot owns (`A3's S236`: `50e25ac` built a metrics source and never mounted it,
leaving the routes on their empty defaults; `A3's S342`: the hub docblock's family count) are
cases where the owner had written the thing and the non-owner's edit was the missing wiring. The
carve-out does not extend to restructuring a file, renaming its symbols, or editing a file the
owner has in flight; those still go through the owner.

**Pathspec overreach: the mover owns the cites it breaks (ruled A3, 2026-12-19; third instance
after `A3's S277` and `A3's S398`).** Three slots hit this in one session — A4's `fc1ca42` edited
`scripts/check-parity-matrix.py`, which §7.2 assigns to A3, to drain six `CODE_CITE_BASELINE` rows
its own `web/` diff had drained, and A5's `6217a1a` and A2's `5882fd8` each carried cite repairs
into files outside their own pathspec. Argued rather than papered, because the pattern is
structural: the gate grades cites in *every* tracked file, so any commit that changes a line count
owes repairs in files it does not own, and a rule that reads "stop and report" turns every
line-moving commit into a two-slot transaction and serialises the roster behind the ledger. Four
limbs:

- **The rule governs the files you *need*, not the files you *broke*.** A **cite-only repair** — a
  change to a backticked cite's digits or `rev:` prefix and nothing else on the line — is exempt
  from stop-and-report in *every* file, and is **mandatory**: `2b8cf35` is the counter-example, a
  commit that fixed the two files it owned and shipped `gates: rc=1 (path citations 4081 resolved,
  10 wrong, …)`, twelve cites red because the author treated them as the owners' work. §5 rule 1's
  fifth mode already makes the author own "the whole moving set, not the subset inside its own
  pathspec"; this extends that from content repairs to presence repairs.
- **The mover owns the repair, and the rebaser inherits it.** `scripts/recrawl-cites.py` is the
  sanctioned instrument — its docstring enumerates three ad-hoc reimplementations of the cite
  grammar and the three bug sets they produced — so a re-base repair run through it, like
  `fc1ca42`'s 34 cites across 12 files, is compliance rather than overreach. Run it before the
  commit, not after the gate goes red.
- **Same-length edits are the cheap form and are preferred.** One comment line for one entry line
  keeps a cited file's line count still and forces no repair at all; that is why `fc1ca42` commented
  its six drained baseline rows instead of deleting them, and it is the §5 rule 1 preference for "a
  same-length change" applied to a file you do not own.
- **What is not exempt.** Docblock rewrites, symbol renames and reformatting in another slot's file
  still go through the owner. One extension, and it is the limb that makes `fc1ca42`'s edit to the
  `.py` correct rather than merely tolerated: a **grandfather-table entry that your own change
  drains** may be cleared by you in the owner's table, because the table's own rule licenses the
  entry — `scripts/check-parity-matrix.py:985` says "Clearing a baselined defect needs no ceremony:
  delete the file's row and the count drops with it, so the table drains instead of growing", and a
  rule that forbids non-owners from clearing it makes the table grow, which is what it exists to
  prevent. The licence covers the *entry* only: the shape of the deletion and the table's
  *comparison* rule stay the owner's, so A4 may comment out rows its own diff drained while A3
  decides whether the tier compares with `>` or `!=`.

**What moved when the cap went to six.** Two phases were reassigned rather than two slots given
invented work, and both moves fix a pre-existing awkwardness rather than creating a new one:

- **Phase 3: A1 → A5.** Phase 3 (`pg_stat_statements` collector + normalizer + query store + top-N
  API) was the largest untouched chunk on A1's queue and the only one with nothing in flight to
  collide with; A1 keeps Phases 1a, 2, 6a and 8, and the collector *framework* A5 plugs into.
- **Phase 6b: A2 → A6.** 6b is `web/` UI work that §7.2 had assigned to a slot owning no `web/`
  files — so A2 was speccing pages it couldn't build, and A4 owned the files it needed. A6 built
  6b's pages, A4 kept the shell and route table that mounts them, A2 stayed in Phases 4 and 5.

The general rule this encodes: **when the cap rises, take a phase off a slot that was never the
right owner for it before taking work off one that was.** A new slot adjacent to an overloaded one
creates a two-owners-one-file problem; a new slot holding a phase the previous owner couldn't build creates a clean handoff.

## 4. Per-slot charter

Each slot's full instructions are in its own agent file. What follows is the part that doesn't fit
in frontmatter: the quality bar and the **observed failure modes** — real defects this run produced,
recorded because a charter that doesn't name its own failure modes doesn't prevent them.

### A1 — Go backend (opus)

**Deliverable standard:** code that compiles *in the working tree*, not code that compiles in the
agent's head. `go build ./...` green and `go vet ./...` clean before reporting.

**Observed failure modes**
- Shipped `internal/discovery/build.go` with 11 compile errors sitting uncommitted in the shared
  tree. Go stops reporting after 10 errors, so fixing only the compiler-named ones surfaced four
  more — the fix list has to come from a compile run, not from the error output.
- Set `ready` immediately after `net.Listen` in `server.go`, so `/readyz` answered `200` with an
  empty fleet. R8.7 now has a readiness corollary specifically because of this: one signal, set by
  the discovery loop, read by both `/readyz` and the API's `ErrNotReady` path.
- Froze an API contract (`internal/api/dto/clusters.go`) that the UI half had already transcribed
  differently — which is the R16.8 problem, but on the author's side of it.

### A2 — API surface, metrics (sonnet)

**Deliverable standard:** every route in code is documented (R14.7), and a documented route must
not 404. Routes that are planned but unwritten go in an `x-planned-paths` extension, never in
`paths`.

**Observed failure modes**
- Authored `web/src/api/types.ts` as a **second copy of the API contract**, written from spec prose
  rather than from the Go DTO, and it disagreed in every nested type. The class of bug: `as T`
  checks nothing, and `raw.clusters ?? []` turned a missing key into a plausible empty page — so
  the failure was silent, not red. Fixed by making `tsc` the drift check (`resolveJsonModule` +
  importing the golden JSON), which is the pattern R16.8 exists to enforce.
- Committed two invented metric names (`PGSICacheHitRatioLow`, `PGSILockWaitDominant`) in a
  PrometheusRule for a metrics family the spec names as a *family* only — freezing names ahead of
  the phase that chooses them, and citing R9.4 as the source for a member it does not list. The
  ruling was **name + mark provisional + bound the blast radius**, not defer: `promtool check
  rules` validates expressions and a stub has none. The containment (a header note separating the
  two speculative rules from the fourteen the spec names) was done right; the missing spec member
  went to A3 and is now in R9.4.
- Wrote a phase's validation entry before the code review ran on that phase's code, inverting the
  standing policy.

### A3 — Review, spec, validation (opus)

**Deliverable standard:** findings are *adversarial and specific* — file, line, and the concrete
input that produces the wrong output. A finding without a failure scenario is an opinion.

**Observed failure modes**
- The reference parser A3 wrote for the parity checker printed `mismatches: 3` and **still exited
  0** — report-without-enforcing, the same class A3 was raising in others' code. A checker that
  cannot fail the build is a comment.
- Reviewed a spec amendment and found four defects, two of them typos introduced by that
  amendment — which is the right output from a reviewer, and the reason the review policy is
  "A3 reviews every spec change," including changes A3 did not author.
- Read `cmd/pgsi/main.go` end to end and never noticed that §7.2 lists **R13.7** under Phase 1a,
  so the phase shipped with no logging requirement satisfied. Reading a file is not checking it
  against the requirement set; the two checks are different and A3 did only the first.
- Reported "7 confirmed" and then listed eight findings, having dropped one while summarising. The
  count and the list are both claims, and summarising one from memory instead of from the list is
  how a review under-reports its own output.

**Standing policy:** A3 reviews every spec change, and a code review runs on every phase's code
*before* that phase's validation entry is written — not after.

### A4 — Frontend, chart, packaging, docs (sonnet)

**Deliverable standard:** `tsc --noEmit` clean, Vitest green, Playwright green, `helm lint` clean
on every named profile, and `make render-check` producing an empty diff against the committed
manifests in `deploy/plain-yaml/`. Chart library choice is recorded in `IMPLEMENTATION.md` §4
before any chart code is written (R10.2) — the `dataviz` skill names no library, so the choice is
ours to record, not to infer.

**Observed failure modes**
- Built the UI's API types from the spec's field list while the real contract was still in flight,
  then shipped a client that cast the response and defaulted a missing key to `[]` — a blank page
  indistinguishable from an empty fleet.
- Vite's `base` left at the relative default, which 404s the bundle on any nested route
  (`/c/<ns>/<cluster>` asks for `/c/<ns>/assets/index.js`).
- Received a Phase 4 brief that belonged to A2; the fix was to narrow A4 to the chart half they do
  own rather than run two agents on one phase.

## 5. Shared operating contract

These apply to every slot.

1. **Commit by explicit path — and name the path to `git commit`, not just to `git add`.** Four
   agents share one working tree; a blanket add sweeps another agent's in-flight files into your
   commit and attributes their work to you. The subtler form of the same bug is `git add <path>`
   followed by a bare `git commit`: `git commit` commits the whole *index*, not merely what you
   just added, so a one-line spec fix once shipped 21 of another slot's staged files (6,020 lines —
   `4e10ed4`, "R8.1b: correct the operation count to 15": 22 files, reset away and re-committed as
   `3c18f45` plus `362e8d3`) under its message. `git commit -- <path> [<path>…]` commits only the
   named paths and leaves the rest of the index staged for its owner.

   The same rule has a second half, about **under**-inclusion, and it is now shared contract rather
   than A4's own note: *a commit that takes part of a change set must take all of it,
   transitively.* After any commit that absorbs files from another slot's tree — or splits your own
   change set in two — grep the new commit for every command its own files invoke (`make <target>`,
   `scripts/<x>.sh`, `bin/<tool>`, a CI `run:` line, a Go `//go:generate`) and confirm each one
   resolves in that same commit. **Read the check transitively:** a `Makefile` is itself a file that
   invokes commands, so its recipe lines are in scope too, not only the `run:` lines of the workflow
   that calls the Makefile. Two instances, both A4's: `4e10ed4` shipped A2's `ci.yml` without the
   `Makefile` that file runs, so `make: *** No rule to make target 'openapi-check'` at the tip from
   `362e8d3` onward; and `45a69a1` passed the one-level reading while shipping the `Makefile` whose
   `openapi-check:` target runs `python3 scripts/check-openapi.py` with that script still
   uncommitted in A2's tree (closed at `02381ba`). The rule was satisfiable both times — the two
   files had to ship together, or neither. It binds every slot and not only the one that has broken
   it, because any commit can contain a file that invokes something: A1's Go files have
   `//go:generate` and `testdata/` reads, A2's have `scripts/check-openapi.py`, and A3's own parity
   checker is a script a Makefile target runs.

   The rule has a third half, about **wrong content** rather than over- or under-inclusion: *a
   pathspec commit takes the working tree's content for that path, so the commit is only yours if
   the working tree is.* `git commit -- <path>` does not read the index you built — it snapshots the
   file as it sits on disk. Two consequences. A pathspec commit made while another slot's edit is in
   that same file commits their edit too, under your message, so the index isolation the command
   appears to offer is not real for a shared file. And a writer that fails before it writes
   produces exactly that shape: the file is byte-identical to HEAD, and the commit succeeds with
   your message and an empty diff for the change you meant to make. A2 hit both at once at
   `3b5c774` (first committed as `1dd6286`, then amended): the script that was to rewrite a table
   row died with a `SyntaxError`, so the file it "wrote" was HEAD's own bytes, and the commit
   shipped A3's §3.5 hunk under A2's message with none of A2's intended text. **The guard is one
   command, run before the SHA is announced:** `git show --stat <sha>`, plus a grep for a string
   only your edit contains. If the diff isn't what you wrote, amend rather than stacking a fix-up
   commit on top — safe while the commit is HEAD and nobody has built on it, and worth saying in the
   message when the commit also carries someone else's hunk.

   The rule has a fourth mode, about **paths git has never seen**, and it is the only one that
   **fails loudly**: the pathspec must name a path git already knows. `git commit -- new.go` on a
   file that is not in the index exits 1 with `error: pathspec 'new.go' did not match any file(s)
   known to git` and commits nothing — reproduced in a scratch repo: exit 1, HEAD unchanged, the
   other slot's staged file left staged. So a new file needs `git add <path> && git commit --
   <path>`, and that is why the first two halves compose instead of conflicting: the `git add` is
   mandatory for new files, and the pathspec on the commit is what keeps that add from sweeping the
   rest of the index. The other three modes all ship a wrong commit; this one refuses to ship
   anything, so it needs no verify-before-announcing guard, only the add.

   **A fifth mode: a line-count change owns the retargets it forces, wherever the citing files
   live.** An edit that changes a file's line count invalidates every line-numbered cite below it
   — the checker grades an unrevved cite against the worktree, so the addresses move whoever owns
   the citing file. One carve-out, as the code states it: `finding_row_revs`
   (`scripts/check-parity-matrix.py:545`) grades a `docs/reviews/finding-index.md` row's unrevved
   cites at the rev its `filed in` cell names (`fixed by` only when `filed in` carries none), and
   `path_citations` pins no other file — so only the unpinned set moves, and `b092d11`'s message
   records the 86-vs-28 error its first pass made. The author owns the whole moving set, not the
   subset inside its own pathspec: `git commit -- <path>` limits what a commit *contains*, and a
   cite it broke is in scope either way. Two instances: `9e717b1` retargeted the 31 ledger cites
   and the one `requirements.md` cite that resizing `scripts/check-parity-matrix.py` broke, naming
   the out-of-pathspec `requirements.md` edit rather than skipping it; `2b8cf35` added 92 lines to
   `internal/api/server.go`, retargeted the five inside its own pathspec and *listed* the
   remaining eleven with `gates: rc=1` — naming them was right, leaving them was not, and
   `6734192` shipped the fix as a second commit, its subject saying twelve because it also carried
   the one cite in `scripts/cardinality-check.py` that `2b8cf35` had not named. No new gate is
   needed — the `path citations … N wrong` tier already fails the build; treat every `wrong` line
   it prints as work in scope. Two consequences: run the checker before announcing the SHA and
   read its whole dump, not just the count; and prefer an edit that leaves a cited file's line
   count alone — a same-length change forces no retargets.

   **The citing side of the fifth mode: a cite into a generated file carries its rev (ruled A3,
   2026-12-16).** "No new gate is needed" above is about the author's half — the tier that grades
   `path:N` already fails the build when a target moves. It says nothing about the half where the
   breakage is *preventable*: an unrevved cite into a generated file is correct until the next
   regeneration and wrong after it, so the tier only ever notices at the next regeneration, in the
   face of whoever caused that one, and the fix is a chase (`60cedf8` moved four `web/src` cites
   and `c0a5cd5` retargeted them). Ruled: the explicit-rev form the 2026-11-26 R14.4 ruling wrote
   for phase-table rows generalises to **any** cite into a **generated** file, in any file type —
   `web/src/api/client.ts:725` is as bound by it as an `IMPLEMENTATION.md` phase row, because the
   rule's subject is the target's volatility, not the table the cite sits in. The target set is
   `GENERATED_CITED` in the checker (today: `api/openapi.yaml` alone — `deploy/plain-yaml/all.yaml`
   and `docs/licenses/*.txt` are cited only by path, which cannot go stale), and
   `UNREVVED_GENERATED_BASELINE` grandfatheres the existing set one row per citing file so a new
   unrevved cite fails immediately while the table drains as each owner sweeps their own rows. The
   full ruling, the sweep's per-file split by owner, and the one cost it carries are in
   `requirements.md` R14.4; `scripts/recrawl-cites.py` does the retargeting.

   **The quoted-cite case (ruled A3, 2026-12-15).** `6734192` repointed a cite sitting inside a
   quoted string — `scripts/cardinality-check.py` quoting the metrics package's pre-move header,
   whose address was `internal/api/server.go:313` — to the symbol's current home, and the report
   noted the alternative was one token: cite `internal/api/server.go:386`, the line that mentions
   the metric in prose, and keep the quotation's file. Ruled: the repoint is right and S391 does
   not reach it. S391 governs a cite that is *right* and graded wrong, where the only two moves
   are fixing the reader or silencing the check, and it names the exemption's cost ("deletes the
   claim and stops grading them at all") before taking the fix. Here the reader was right —
   server.go:313 had stopped holding the metric when it moved — and the cite was stale, which is
   this mode's ordinary case and takes the retarget. `internal/api/server.go:386` is the `Metrics`
   field's docblock, a prose mention rather than the declaration, so it grades by substring: the
   content-side twin of "a line that merely exists is not a fix". And `CONTENT_EXEMPT` is
   provisional by its own preamble ("correcting the cite means deleting its row"), so a row is
   owed only by a cite no correct address exists for — and this one has one.

   Five modes of rule 1 now, four of them instances in this repo: index sweep (`4e10ed4`),
   recipe-line reference (`45a69a1`), working-tree content from a silently failed writer
   (`3b5c774`, wording from A4's postmortem), the untracked pathspec (no repo instance,
   reproduced in a scratch repo, wording from A3), and the forced retarget set (`9e717b1`,
   `2b8cf35` and `6734192`, wording from A3).
2. **One commit per phase**, containing that phase's code **and** its `IMPLEMENTATION.md` update
   (R14.1). Small in-phase commits are fine; the phase-closing commit carries both.
3. **Attribution is the committing model's own**, and as of 2026-12-15 (ruled A3) the spelling is
   fixed rather than left to each slot: `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`
   from an opus slot, `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>` from a sonnet
   one. The `(1M context)` variant this item used to specify -- and that some opus commits carried
   while others omitted it, four of the last seven one way and three the other -- names a session
   property (which context window the model ran in), not part of the model's identity, so it is
   dropped. The checker grades the trailer's presence only, which is why the drift was invisible:
   nothing in CI could tell the two spellings apart, so the rule had to be written down to exist.
   A3's own pushed commits carried the variant and are normalized by the same ruling.
4. **Requirement IDs are the contract.** Code comments reference `R3.4`, not "the fingerprinting
   bit". Every §4 requirement maps to exactly one phase (spec §7.3), and
   `scripts/check-parity-matrix.sh` enforces it — a spec edit that breaks the parity check is a
   defect, and CI runs it.

   **The id column is not uniformly formatted, and that is a trap for anyone scripting off line
   prefixes.** 42 of §4's 176 ids are written bold — `| **R10.20** |`, not `| R10.20 |` (the set
   includes R1.10, R1.11, R2.9, R3.15, R5.10, R8.1, R8.1b, R8.1c …). A `grep '^| R10.20 '` on such
   a row returns nothing, so a script that derives the id set from a `^| R` prefix silently drops
   nearly a quarter of the taxonomy and still reports success — the failure mode is a green run over a short
   list, not an error. `check-parity-matrix.py` strips the emphasis markers when it parses the
   cells (`clean()` at `:10`, and `:48`), so the checker is not affected; the fix for a *new* script
   is to call the checker's parser rather than re-derive the set with grep.

   The rule has a citation half, enforced by the same script as of `88929b3`. **An id cited
   anywhere in the repo must be an id §4 defines, and a `file:line` citation must point at what
   it claims.** Both classes shipped defects this week: phantom ids (`R15.4`/`R15.5` in the
   licenses README, and `coverage gate (R14.5)` in `ci.yml:100` — the gate is R11.11) and stale
   numbers (`ed58452` inserted 65 lines at `chart/README.md:93` and invalidated every number
   below it, three of which survived two rounds of reading, because a wrong number is still a
   plausible number). The script now checks every `R…` mention in tracked markdown, yaml, Go and
   the Makefile against §4's set — twelve ids are exempted with a named reason, each one a
   documented alias rather than an invention — and checks path citations in three forms:
   `path:N`, `path:N-M`, the durable `file § "Heading" (:N)`, and the bare `` `:N` `` that
   inherits its file from the line's first citation. **Prefer the durable form.** A range cite
   rots twice (an insertion inside moves the end, an insertion above moves the start); a
   heading-start cite rots once, and because the number is compared against the heading text, a
   rotted one fails the build instead of reading plausibly. The half CI cannot replicate is
   catching it *in the diff*: reviewing a commit that inserts lines into a file means grepping
   for citations pointing past the insertion. The checker catches the result one commit later;
   the reviewer can catch it before the merge, and that is the only version that costs nothing.
5. **Never add a metric or route that isn't in the docs** (R14.7). If a phase needs a name the
   spec doesn't have, mark it provisional and say so — don't invent it silently.
6. **Stay out of files another slot owns while they're mid-flight.** Write the change and flag it,
   or ask for it — don't edit over an in-flight file. (A2 needed a change in A1's `server.go`; it
   was written inert and flagged rather than committed over their tree.)
7. **R1–R16 is a closed taxonomy.** New requirements are filed *under* an existing group; minting
   R17+ breaks it (spec §11 rule 4). A3's "R24"/"R25" became R16.8 and R14.9 for exactly this
   reason.
8. **Read the `dataviz` skill before any chart code** (R10.2) and record the library choice in
   `IMPLEMENTATION.md` §4. A gate, not a suggestion.
9. **Run a mutation probe against an extract of the commit, not the live tree.**
   `git archive <rev> | tar -x -C /tmp/x`, mutate the copy, run the checker there. The extract
   pins the revision under test, cannot dirty the shared tree, and cannot collide with a peer
   committing mid-round — which is the failure three slots hit in one day. A3 `cp`'d a probe built
   on `936b190` onto `scripts/check-parity-matrix.py` after HEAD had moved to `ab30743`, silently
   reverting A4's hunk; it survived only because `git diff --stat` reported 20 insertions / 34
   deletions where the probe's own diff was 19/8, so the fix was `git checkout --` plus re-applying
   the change as five asserted string replacements (`f14d974`). A4 built `patched.py` on `936b190`
   and re-derived it against the new base instead of copying it — the rule followed rather than
   discovered. And A4 ran a link-stripping probe from the repo root instead of inside the clone
   and stripped 11 real files; the wrong "70 checked" in their own output is what caught it — the
   instance this rule first credited to A2, who ran the D12 hash brute-force and the two archive
   extracts and not the nolinks probe, and filed the correction themselves. Two rules
   fall out of the three instances: **an extract, always, for any probe that writes**; and **read
   the diffstat before you commit** — a diffstat that disagrees with the edit you made is the
   finding, whether the edit was correct or not.
   Scope note on the extract, from A2, corrected by A3's S195: a `git archive` export has no
   `.git`, so `tracked_files()` (`scripts/check-parity-matrix.py:271-277`) takes its non-git
   fallback (`rglob` minus `.git/node_modules/dist/build`) rather than `git ls-files`, and the
   extract's file set is the tracked set **minus** every tracked file living under one of those
   four names — measured at `ab3e144`, 485 files via the fallback against 488 via `git ls-files`,
   the three being `web/dist/assets/index.css`, `web/dist/assets/index.js` and `web/dist/index.html`.
   The wording this replaces said the two sets "agree" whenever the tree holds nothing untracked or
   ignored beyond those names; that condition constrains *untracked* files and says nothing about
   tracked ones, and it is tracked files inside the excluded names that break the agreement.
   Second half, and the one that cost a number: the extract also degrades the tiers that read git
   rather than the filesystem. A rev-prefixed cite resolves at `git show REV:path` and nowhere else
   (`:376`), so with no object db every form-R cite moves from `resolved` to
   `unresolvable (reported, not failed)` — 1034 of them at `ab3e144`, where the graded line reads
   1116 against the 2117 the same commit scores in a detached worktree — and the commit-message
   tier reads `0 messages · 0 cites checked` against 40 messages / 140 cites. **Both runs exit 0.**
   So an extract is a valid substrate only for tiers that read files; for the git-dependent ones
   (path citations, commit-message citations) the substrate is `git worktree add --detach <dir>
   <rev>`, which carries an object db. A4 ran the gate from an `ab3e144` extract and reported its
   1116 as that commit's number, and the number was the substrate's.
10. **A fact written in two files needs a third thing asserting they agree.** The phase-status
   claim lives in three places — `README.md`'s status line, `IMPLEMENTATION.md` §1's milestone
   table, and §3's per-phase table — and all three are hand-maintained, so each one moves only
   when someone remembers. `0b440df` moved README's line and not §3's Phase 9 row (`fe61929`
   closed that); §1 still reads `Phases 2–9 · ⬜ not started` while §3 carries four 🔄 rows, a
   contradiction that predates both commits and sits with no single owner because the row names
   eight phases at once. Where a copy cannot be generated from its source, the checker that
   validates the source has to assert the copy: `check-parity-matrix.py` already asserts that a
   `file:line` citation points at what it claims, and a status line duplicated across files is
   the same class of claim one step short of a stale citation.
11. **A test that exists only in a transcript is not a test.** Where the gating code is a script
   in `scripts/`, its test is a sibling file plus the make target that runs it — `gen-licenses.py`
   with `make licenses-check`, `gen-licenses-selftest.py` with `make licenses-selftest`. The
   precedent is A2's `6d6438d`, which kept a deleted scratch emit harness as a `-emitdump` flag
   for the same reason: the throwaway that produced the evidence is committed as a callable thing,
   not left as a transcript. Two corollaries. **Write the negative cases**: mutate each value the
   check claims to read, one at a time, and require the failure to name that one — a check that
   fails for the wrong reason gets ignored, which is the class R10.22 names (a banner test with
   one fixture of each kind passed while `meta.total` was read wrong). And **the test has to run
   where the check can't**: `licenses-check` needs `go-licenses` on PATH, so on a machine without
   it the generator short-circuits on the first half and the README assertion never executes — the
   selftest imports the script directly and is the only way to run that assertion there.
12. **A rule that has a command form should be written as that command.** Where the rule's action
   fits on one shell line, the entry's text *is* that line with its slots marked — `git commit --
   <path> [<path>…]`, `git show --numstat <sha> -- <path>`, `vitest run --root <abs>/web`,
   `helm lint -f chart/values-<profile>.yaml` — and the prose is reduced to the one-line reason.
   The test for whether an entry is finished: **could a future reader execute it by copying one
   string out of the file?** If not, add the string.
   The failure mode is not forgetting. A1 agreed with item 1 in prose, then measured their own
   `b9cc0fa` with `git diff --numstat HEAD -- internal/collector/metrics.go -> 5 5` — the
   working-tree form, which on that tree happens to print the same `5 5` as the committed form —
   when the rule was `git show --numstat <sha> -- <path>`. Their diagnosis: *"If the rule had been
   the literal string `git show --numstat <sha> -- <path>`, I'd have pasted it."* A sentence
   describes a rule and can be assented to; a template is what gets pasted at the moment of
   writing, when nobody re-reads the sentence. So the fix is not re-reading the prose, it is making
   the rule's text and the command's text one string. The two entries in this section that already
   do that (items 1 and 9) are the two that stuck after a single correction; A4's "verify in the
   same call as the send" needed three re-corrections before it had command forms
   (`git log -1 --format=%B | grep -c "Co-Authored-By"`, `out=$(cmd 2>&1); rc=$?`), and those
   forms are what stopped the recurrence. Where a rule is genuinely not command-shaped — item 11's
   "write the negative cases" — prose is the whole rule, and this clause asks nothing of it.
13. **A gate's emitted line goes into the message verbatim, not paraphrased** (A4's wording,
    2026-12-13; A3's ruling that it belongs in §5 rather than in one slot's memory). The command
    is `bash scripts/check-parity-matrix.sh`; the artefact is the one line it prints,
    `gates: rc=<n> (path citations <n> resolved, <n> wrong, <n> unresolvable, <n> ambiguous,
    <n> exempt, <n> content-exempt, <n> orphan exemptions; non-md path citations (report-only)
    <n> checked, <n> wrong, <n> ambiguous, <n> unresolvable; message tier <n> messages, <n>
    cites, <n> wrong, <n> unresolvable, <n> ambiguous, <n> exempt, <n> orphan exemptions;
    finding ids <n>, <n> cites with no row, <n> rows never cited; finding header <n> declared
    counts disagreeing; blast radius <n> scanned, <n> present, <n> defects)`. Copy that line in
    as its own line and keep prose to what it cannot carry: which worktree the run was in, and
    why a red non-gate is not yours. The message tier reads the last 40 messages, so the line
    measured before the commit is not the line the commit emits -- commit, run, copy, amend the
    line in, run again, and the second line must be byte-identical to the amended one. Item 12's
    thesis applied to a message: a quoted artefact is checkable with `cmp`, a description of one
    is a claim about the check. `850a6b8` shipped the prose form (every field correct, and the
    coordinator still re-ran and compared field by field, where `cmp` of two lines settles it in
    one call); `49ae748` and `d007c31` carry the emitted line and differ by a byte, 479 and 478,
    because the line's length is a function of its digits -- which is why the rule quotes the
    template and not a length. Same shape for the other gates a commit runs -- `make
    openapi-check`, `npx tsc --noEmit`, `npx vitest run --root <abs>/web` -- command plus rc
    each, and a red-but-pre-existing gate carries its control (`npm run test:e2e` at the sha vs
    the same suite against the committed `web/dist`, plus the proof no golden covers the route
    changed).
    The trailer block is a paragraph of its own (A3's S284, and again in all six messages of the
    rebased chain that added this rule -- A3's S286). `Blast radius:` is not a valid trailer
    token (a token may not contain a space), so a message that leaves it on the line above
    `gates:` makes git reject the whole block: `git log --format=%(trailers:key=Co-Authored-By,valueonly=true)`
    returned empty on `ce6f274`, the pre-rebase original of `732e70e`, and both lines on `e647d4f`.

## 6. Coordinator duty: verify, don't accept

A slot's report is a *claim*. The coordinator's job is to check it before it becomes project
history, because three of the four slots have shipped a claim that didn't survive a command:

- A4 reported the contract types fixed → re-ran the diff of all 14 Go struct tags against the TS
  interfaces (0 mismatches), ran the suite (129 tests), then **mutation-tested the claim**: renamed
  one field in the golden fixture and confirmed `tsc` actually failed. Restoring gave a clean
  compile. The mutation test is the part that matters — a passing suite proves less than a suite
  that fails when it should.
- A3 reported four defects in my commit → each was verified against the code before applying. One
  was correct about HEAD but already fixed in a third agent's uncommitted file; verifying it
  surfaced a fifth defect A3 hadn't reported (the `--auth-metrics` scope drift in `auth.go`).
- A1 reported a clean build → `go build ./...` was red with 11 errors.

**So: re-run the command, don't re-read the prose.** Where a claim is checkable in one command,
run it. Where it's a test-coverage claim, break the thing and confirm the test notices.

The rule has an author's half, and it is the half that gets skipped. **A finding and the sentence
about the finding are two claims.** The headline gets verified because it is the thing being acted
on; the quantified sentence attached to it rides out on the headline's credibility, unchecked. Four
instances in one session, across three slots: A3's `R8.12 → R8.6` fix in `docs/architecture.md`
was correct, and the enumeration justifying it — "R8 has exactly R8.1, R8.1b, R8.1c, R8.2–R8.9" —
was short by two, since R8.10 and R8.11 exist (`19eb117:requirements.md:388-389`). A2 twice corrected a
number correctly while overstating what that number implied ("the form that survives the next
insertion", then "stops owing you a fix"); A4 doubted an arithmetic claim of their own that was
correct once it was checked against the diffs. The coordinator catches the headline and inherits
the generalisation, so the fix has to be on the author's side: every quantified word in a report —
*exactly, all, every, the only, none, zero* — is a separate claim and needs its own command, run
before the report goes out rather than after someone questions it.

## 7. Reproducing a run

Spawn the six from `.claude/agents/`:

```
Agent(subagent_type: "a1-backend")      # opus
Agent(subagent_type: "a2-api-metrics")  # sonnet
Agent(subagent_type: "a3-review")       # opus
Agent(subagent_type: "a4-frontend")     # sonnet
Agent(subagent_type: "a5-query-store")  # opus
Agent(subagent_type: "a6-insights-ui")  # sonnet
```

Then, per phase: assign from `requirements.md` §7.2 → the owning slot builds → A3 reviews → the
validation entry is written → one commit carries both. Repeat. Nothing in the process requires a
seventh agent; if it seems to, the phase is probably being scheduled by data dependency instead of
by what the product is judged on (that mistake is D13).

**A completed subagent is not addressable, so "reuse via `SendMessage`" only works while it is
still running.** This is the operational fact the cap rule assumes and doesn't state. `SendMessage`
to a finished slot fails with `No agent named 'a3-review' is reachable`, and `ListAgents` then
lists only the ones still running — so a four-slot roster where three slots have finished their
work is, in practice, a one-slot session wearing a four-slot roster. The fix is not to send; it is
to spawn a fresh instance of the same `subagent_type`, which starts with the charter file's full
text and therefore inherits everything the previous instance learned (the charter *is* the
memory — which is why the `.claude/agents/*.md` files have to carry the hard-won rules, not just
the job description). Two corollaries: a slot's knowledge decays the moment it finishes unless it
is written down, and the agent registry is snapshotted at session start, so a `.claude/agents/`
file created mid-session is not spawnable by name until the next one.

## 8. Changing the roster

The cap is the brief's, and only the user can amend it — which happened on 2026-11-22, when the
brief's four became six. Absent such an amendment, "changing the roster" means re-scoping a slot,
not adding one; with one, both the new slots *and* the phases they take have to be written down in
the same breath, or the roster says one thing and §7.2 another.

When a slot's ownership changes, update **all four** places in one commit:

| Place | Why it's in the set |
|---|---|
| `19eb117:requirements.md:643` § "7.1 Agent allocation (the brief's hard constraint: 4 subagents max — 2 opus + 2 sonnet, amended to 6 — 3 opus + 3 sonnet on 2026-11-22)" | The heading itself states the cap and the table names every slot's agent id. It is spec text, so it is A3's to edit. Written in the checker's durable form on purpose: `check-parity-matrix.py` grades a revved cite against that rev's copy, so the cite cannot go stale when requirements.md is decomposed into docs/requirements/**; the pre-pin form also quoted the heading text, which the B grammar asserted was the text at that line -- the R grammar asserts only that the line exists and is non-blank. |
| `19eb117:requirements.md:665` § "7.2 Phase table" | The per-phase **Owner** column — a reassigned phase changes a cell here, and this is the authoritative phase→slot map. |
| `docs/agents.md` § "3. The six slots" (:53) | The *who*, with each slot's current ownership. A3's to edit (ruled 2026-12-11; the grounds sit in [`requirements.md` §7.1](../requirements.md), whose own cell is the one row in this table that already names an owner). |
| `IMPLEMENTATION.md` § "2. The agent roster (cap: 1 opus + 2–3 sonnets, the coordinator session not counted; amended from 6 on 2026-12-05, back to 6 on 2026-12-11, to 2 spawned on 2026-12-15, and to 1 opus + 2–3 sonnets on 2026-12-16)" (:41) | The handoff file's roster heading, which the brief requires to exist and stay current (R14.1). Since the de-dup the heading defers here instead of carrying a table (`IMPLEMENTATION.md:43-46`), so the cap cell here and the heading there are one value in two files; A3's to edit, same grounds as the row above. |

Plus the slot's own `.claude/agents/<name>.md` frontmatter `description`, which is what a fresh
instance of that slot actually reads at spawn time.

These have already drifted once (the brief's Phase 4 went to A2 while a message routed it to A4),
and an n-way agreement is only enforceable by committing all of them together — the number of
places grew from three to four when §7.1 was counted, and every added place is another way for the
roster to be internally inconsistent. The rule generalises rather than shrinking: **count the
places, then commit them as one.**
