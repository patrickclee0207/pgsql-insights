# Session handoff

The state of the build as of **2026-12-18**, and the instructions another developer needs
to pick it up. Read the root `agents.md` for the routing, then `docs/agents.md` for the
roster, then `docs/implementation/README.md` for per-phase status.

| | |
|---|---|
| `refs/heads/main` | The chain in §7. This file is authored in a detached worktree and lands through the push recipe, so it cannot name its own sha — `git rev-parse refs/heads/main` is authoritative. |
| Working branch | `phase-1a-backend` at `f2fc83f` (159 commits behind `main`; it is a historical branch, not the active one) |
| Deployed | `pgsi` **v0.1.2**, image `sha256:b370e8b293268536de7efb668882d2b09cd67eeccad3aa13950a90c9605a180f`, namespace `pgsi` on the k3s reference cluster |
| Release tags | `v0.1.0`, `v0.1.1`, `v0.1.2` — all published, all with GitHub Releases |
| Gate | `bash scripts/check-parity-matrix.sh`, pasted verbatim as this commit's `gates:` line — read the rc there, not here: the message tier grades the very message this row sits in, so any number copied into this row goes stale the moment the message changes. `make lint` and `make render-check` used to have no rc to report on this host because `make` was not on PATH; it is on PATH now, and §5 records when, so both run as real targets — `make lint` exits 0, and `make render-check` exits 0 under the helm CI pins and 2 under the v3.19.0 this host has, a pinning gap §5 records — while §5 still holds that a green `make lint` is not the recipe. |
| Agents | The cap is **one opus and two or three sonnets, the coordinator session not counted** — the fourth amendment, 2026-12-16, which raises the sonnet side above the single slot the third amendment set. **No spawn is live right now:** `a1-backend` (opus) reported and landed `2487ab3`, and `a3-review` (opus) and `a4-frontend` (sonnet) landed before it, as did the two `a2-api-metrics` instances before them, so every §3 entry now describes landed work rather than an in-flight spawn. §4 is the roster; the cap admits a subset of it, and which slots are live is state that §3 carries. |

**Citation convention in this file.** Every path here is written **without a line number**.
A backticked `path:N` is a graded citation and the parity matrix resolves it on every push,
so a file that cites line numbers has to keep them all true forever. This file is in that
scan set — the checker reads every tracked `.md`, `.yml`, `.go` and `.css` file rather than a
named list — so the rule is enforced here, not merely stated: the one violation the file
carried is visible in the checker's citation count, and removing it is what proves the
sentence above is true rather than aspirational. This file states locations, not offsets, and
therefore mints zero citations.

---

## 1. What exists

**Specification.** `requirements.md` at the root (v0.3.0) is the shell — §4 decisions, §6
deviations, §7 the roster — with the other eight sections decomposed into
`docs/requirements/`. It decomposes Cloud SQL Query Insights + System Insights into
numbered requirements (R1–R16) and maps each to a phase and an owning slot. This is the
contract; the gate grades it.

**Documentation.** `README.md` (product front door), `docs/architecture.md` (the high-level
design, as-built vs target), `docs/ENVIRONMENT.md` (the reference k3s + CNPG cluster),
`docs/research/` (the three research documents), `docs/reviews/` (the two round-1 reviews
plus the v0.3.0 review and the 337-row finding index), `docs/runbooks/` (27 runbooks — the
directory's 28th entry is its own `README.md`, the index, not a runbook),
`docs/compatibility-matrix.md`, `docs/licenses/` (the regenerated license audit), and
`docs/implementation/` (one file per phase, the decisions log, the deviations ledger, the
conventions file).

**Code.** `cmd/pgsi` (the binary), `internal/` — `api` (HTTP handlers + DTOs + OpenAPI
annotations), `collector` (the CNPG/PG collectors + registry + sink), `query` (normalizer,
fingerprints, top-N), `store` (in-memory + SQLite query store, retention, rollups),
`kube` (discovery), `metrics` (the Prometheus export), `pgtest` (the harness) — `api/`
(the OpenAPI document + `embed.go` + the planned-paths manifest), `web/` (the React + TS +
Vite SPA, embedded into the binary via `go:embed`), `chart/` (the Helm chart +
`values-default.yaml` + `values-lab.yaml` + the PrometheusRule + the ServiceMonitor),
`deploy/plain-yaml/` (the rendered golden), `.github/workflows/` (`ci.yml`, `release.yml`,
`dependabot.yml`), `Makefile`, `.golangci.yml`, the root `agents.md` (`960c31a`), `scripts/` (the parity checker, the
OpenAPI checker, the license generator, the pin tool).

**Skills.** `.claude/skills/deploy/` (the nine-step publish-and-rollout script) and
`.claude/skills/spec-implement/` (the spec-tracking and phase-implementation protocol).

## 2. Phase status

The authoritative table is `docs/implementation/README.md`; the root `IMPLEMENTATION.md`
is its shell. Legend: ⬜ not started · 🔄 in progress · ✅ done · ⚠️ done with deviations.

| Phase | Scope | Owner | Status |
|---|---|---|---|
| 0 | Packaging, `go.mod`, Makefile, multi-arch Dockerfile, chart skeleton, CI, license audit | A4 | ⚠️ |
| 1a | Discovery + kube client + `/api/v1/clusters` + `/healthz` + `/readyz` | A1 | ⚠️ |
| 1b | Embedded SPA + Fleet page + the visual-regression harness | A4 | ⚠️ |
| 2 | Collector framework, PG version matrix, the collectors, `/metrics` v1, scheduler budget | A1 | 🔄 |
| 3 | `pg_stat_statements` collector, normalizer, query store, top-N API, rollups | A5 | ✅ |
| 4 | ServiceMonitor/PodMonitor, PrometheusRule, cardinality assertion, live scrape | A2 + A4 | ✅ |
| 5 | Full API surface, OpenAPI, auth, the PromQL pair, Cluster Overview page | A2 + A4 | 🔄 |
| 6a | Active queries, blocking chain, wait events, terminate, their pages | A1 | ⚠️ |
| 6b | Query Insights UI, percentiles, plan capture, tags, load graphs | A6→A4 | 🔄 |
| 7 | System Insights: OS + DB families, summary cards, compare, export, log source | A2 | 🔄 |
| 8 | Pooler insights, bloat/autovacuum/TXID recommenders, events timeline | A1 | 🔄 |
| 9 | Docs site, runbooks, README, screenshots, lab profile, the release | A4 | ✅ |

Three phases are ✅ — **3**, **4** and **9** — and four are ⚠️ (done with deviations,
recorded in `docs/implementation/deviations.md`): **0**, **1a**, **1b** and **6a**. The
remaining five — 2, 5, 6b, 7 and 8 — are 🔄. Every cell above is A3's ruling; the four
flips this revision carries (1a→⚠️, 4→✅, 6a→⚠️, 9→✅) come from the commit that added
S306–S319.

## 3. Open work

**Live now.** Nothing is spawned; both sides of the cap are idle. The chain since the last revision is `0d2b03f` (A1's dto half of A3's R8.4 third amendment — the `(namespace, cluster)` pair onto the five ruled row types), `5882fd8` (A2's api half, making the pair the five rows' key) and `6217a1a` (A5's store half, putting the pair on the five views the store builds); the tip this file now lands on is `6217a1a`, and this commit is the web half — the TypeScript mirror of the same pair. A5's `search` route, which the previous revision still listed as dispatchable, is no longer open work: it landed in `33c8834` on 2026-12-15.
**To resume after an interruption:** read `git log -1 --format=%H` for the tip, then this section; resume a slot that has reported by message rather than re-spawning it, and wait for the notification from one that has not — a running spawn has no result worth guessing at.
Nothing here is the user's approval of anything: the standing authorizations are the push policy and the cap that §5 and §4 record, and every other decision needs asking. The bullets below are the 2026-12-15 round's deliveries, kept as the record of what each slot closed.
The §2 table is A3's own state rather than a transcription of the other slots' reports — A3 owns the only hand that may flip a phase status or close a finding row — and its commit ruled the four phases above and added the 14 rows S306–S319.

- **A1** — R13.2's fleet artifact landed in `d829a55` under §4-D26, and `2487ab3` adds the
  inventory collector that gives R5.9's four dead event kinds — phase-transition, fencing,
  promotion, backup — a producer, which also repairs the report-only cite the `metrics.prefix`
  commit orphaned in `cmd/pgsi/sink_bundle_test.go`. R9.6's blocker is closed (the `cmd/pgsi`
  assignment landed in `dff8232`) and Phase 1a's validation rows are closed; Phase 8's R5.9 row
  stays A3's to flip, and A1 flags that file's cite for it as stale.
- **A2** — R9.2/R9.3 `metrics.prefix` is **done** and landed in this chain: a `Hub.prefix`
  field, a `WithPrefix` option, a `Hub.Prefix()` accessor, `BuildInfoWithPrefix` with
  `BuildInfo()` delegating to it, and a `RenderContext` threading one resolved value through
  all seven argument-taking renders. Every renderer maps the empty prefix to
  `collector.DefaultPrefix`, so an unconfigured hub emits byte-identical output. The
  `/api/v1/explain` handler is **landed** — `2b8cf35` brought the `--allow-analyze-write`
  flag and the `ExplainSource` type, `5f660ba` the handler itself. Phase 7's half stands.
- **A3** — **delivered**, and the work spans more than its own pathspec. The `Makefile`
  lint-target ruling is filed as S306: the parser counts 40 cited lines above the
  `helm-package` comment, not the 50 the comment claimed, and the `:21 … :317` list it
  carried was hand-typed against a Makefile that ended at :317. The four phase rulings are
  in §2. The 14 rows S306–S319 include one **blocking** finding (S319) and three defects in
  A3's own prior work, all self-reported. S319 is the substantive one: `is_done` compared a
  label against a tuple of glyphs, so it returned False for every glyph and the release
  branch could never read `✅ done` — fixed by making the tuple hold labels, which is the
  only value that site can take. The `Makefile` edit itself sits in A2's pathspec, not
  A3's: comment-only, and it implements a ruling the coordinator commissioned, but the
  roster's pathspec rule does not license it.
- **A4** — the `web/dist` rebuild and the plain-yaml golden regeneration are **done**, and
  both turned out to be defects rather than scheduled work: the goldens still rendered the
  0.1.1 chart after the 0.1.2 bump, which made `make render-check` red — visible in CI only
  once a commit without `[ci skip]` landed — and `web/dist` was three commits behind
  `web/src`, so the published v0.1.2 image embedded a bundle with no R4.7 link in it. Phase
  6b's `web/` half and Phase 8's rendering were **already built** at `75c0b6e` and
  `7531f5e`, not at `02f9cca` — that sha is the v0.1.2 deploy commit, and the phase-6.md
  prose this file said was still unbuilt had already been corrected. R10.17's
  command palette, the last item on its list, landed in `0bc4cb3`, its cite repairs in `f70756e`.
- **A5** — Phase 5's three remaining R8.2 routes: `recommendations` (needs R7.1, Post-0.1 and
  unscheduled) and `explain` (needs A1 + A2 files) stay blocked; `search` **landed** in `33c8834`
  on 2026-12-15. Its Phase 8 ask — the `Events` store method — is closed, and `6217a1a` puts the
  `(namespace, cluster)` pair on the five views this package builds.

## 4. The roster, and how to restart it

The cap is **one opus and two or three sonnets, spawned, with the coordinator session not
counted** (the fourth amendment, 2026-12-16; `docs/agents.md` §1 records all four). That
supersedes the 2026-12-05 rule this file restated until now — four agents including the
session — which itself superseded the 2026-11-22 "6 total, 3 sonnet + 3 opus". Because the
session is no longer counted, "max N" now means **N spawns**, not **N−1**: three or four
processes run, the session plus one opus and two to three sonnet spawns. The roster the table lists is the one the earlier cap
filled:

| Slot | Model | Owns (the commit pathspec) |
|---|---|---|
| Coordinator | sonnet (this session) | runs the push recipe; may commit any path |
| A1 | opus | `cmd/pgsi`, `internal/api/server.go`, `internal/api/dto`, `internal/collector/`, discovery/kube |
| A2 | sonnet | `internal/api/*.go` except `server.go` and `dto/`, `api/`, `internal/metrics/`, `ci.yml`, root `Makefile`, `.golangci.yml` |
| A3 | opus | `docs/agents.md` §3, `docs/implementation/**`, `docs/reviews/finding-index.md`, `IMPLEMENTATION.md`, `scripts/check-parity-matrix.py` |
| A4 | sonnet | `web/`, `chart/`, packaging incl. root `Dockerfile`, docs, `release.yml` |
| A5 | opus | `internal/query/`, `internal/store/`, the `pg_stat_statements` collector |
| A6 | sonnet | `web/src/pages`, `web/src/components` |

The table is the roster, not the running set: the cap admits **two** of the six spawned slots at a time,
so which two are live is state, recorded in §3. The 2026-12-15 marking of **A1**, **A2** and **A5** as
*vacated, not merged* has lapsed — all three have committed since, as have A4 and A6. **A slot is a
standing role, not a process**, so the roster survives any turn and work resumes by continuing it.

Two ownership axes exist and they are not the same list: a slot's **Now owns** column is the
commit pathspec (who may commit a path), while `requirements.md` §7.2's **Owner** column is
the requirement owner. The practical consequence: **only A3 may flip a phase status or close
a finding row.** A1/A2/A4/A5 produce evidence and route it to A3; they cannot grade their
own work.

**To restart the process on another machine:**

```bash
git clone git@github.com:syst-m/pgsql-insights.git && cd pgsql-insights
git checkout main                      # 02f9cca or whatever main is then
claude                                 # the coordinator session
```

Then, from the coordinator session, spawn the two the cap allows — `a3-review` (opus) and
`a4-frontend` (sonnet) — with the `Agent` tool, each in its own detached worktree at main:

```bash
git worktree add --detach /tmp/pgsi-aN-<sha7> <sha>
```

and dispatch each one a task that names its pathspec, its attribution line, and the gate
recipe. To resume a slot that already ran, `SendMessage` to its **task id** — that restores
its context; a new `Agent` call starts a fresh window. The type string is not a send address.

This instruction used to read "spawn the five slots … `subagent_type: a1-backend |
a2-api-metrics | a3-review | a4-frontend | a5-query-store`" — the spawn set of the
2026-11-22 cap, two amendments behind the one in force. `a6-insights-ui` folded into
`a4-frontend` on 2026-12-05 and A1, A2 and A5 were vacated 2026-12-15, so all six
definitions are still in `.claude/agents/` and exactly two of them are spawnable. S367
named the header's Agents row and §4's cap paragraph; this paragraph is the third instance
of the same stale count, which the finding missed.

**Attribution is the committing model's own**, not a fixed string:
`Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>` from an opus slot,
`Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>` from a sonnet one. A
cherry-pick or amend preserves the authoring slot's line, so a coordinator landing an opus
slot's commit signs it as opus.

## 5. The push recipe and the gate set

**Never commit directly onto a dirty shared tree.** The recipe is: build the commit in a
detached worktree at the target rev, run the gates **inside** that worktree, and push only
on rc=0.

```bash
h=<sha>
git worktree add --detach "/tmp/pgsi-x-${h:0:7}" "$h"
cd "/tmp/pgsi-x-${h:0:7}" && bash scripts/check-parity-matrix.sh   # capture rc
git merge-base --is-ancestor refs/heads/main "$h"                  # ancestry, before pushing
git push origin "${h}:refs/heads/main"                             # unpiped — never pipe it
git update-ref refs/heads/main "$h" <old>                          # CAS: fails if main moved
# Clear the index artefact the update-ref leaves behind, scoped to this commit's own paths.
# Never `.`: a bare checkout reverts every other slot's in-flight work to HEAD. (S404)
git -C <main checkout> show --name-only --format= "$h" > "/tmp/pgsi-x-${h:0:7}.paths"
git -C <main checkout> restore --staged --worktree --pathspec-from-file="/tmp/pgsi-x-${h:0:7}.paths"
git worktree remove --force "/tmp/pgsi-x-${h:0:7}"
```

On a CAS failure, **never force-push**. Rebuild the commit on top of the new main (the
"redo clause") — force-pushing discards whoever moved the ref.

**`<old>` is the ref's value read before the commit is built, not after it** (A3's S404, Ruling 3).
A slot that commits in the shared checkout moves `refs/heads/main` as a side effect of `git commit`, so
reading `<old>` afterwards turns the CAS into `update-ref main "$h" "$h"` — a compare against a value the
commit itself produced, which cannot fail. Building in the detached worktree, as the block above says, is
what keeps the two apart; a slot that commits in place has to read the ref first (or reset it back to the
parent before pushing, which is what `5c0fb31` did) for the assertion to mean anything. **Ruling 4 (`419a799`, this round): the unpiped push on line 203 is the stronger guard — a non-forced push the remote accepts *is* the remote's own compare-and-set, and it checks a ref the local `update-ref` cannot see — so Ruling 3's reason (ii) retires and the worktree stands on reason (i) alone.**

**A commit's tree is not its subject.** `git commit` records the **index**, and a linked
worktree's index can hold a different rev's content than the HEAD it is detached at — so a
commit whose subject names one file can carry eleven paths and silently revert work that had
already landed. This happened: the commit that added the deploy skill's no-docker section also
reverted the two roster commits preceding it, while its own blast-radius line still read "one
file". After committing, and before pushing, compare `git show --numstat --format= HEAD` with
the blast-radius line you just wrote. The parity tier grades that line's presence and shape and
never its truth (the finding index's S341), and it reads only HEAD's message — so while the
commit is HEAD the mismatch passes, and once anything lands above it, it is uncatchable.

**The seven gates** the recipe runs: the parity matrix, `golangci-lint`, `go build`,
`go vet`, `gofmt`, `licenses-check`, `check-openapi`. Two traps:

- `make lint` is **not** the recipe. The root `Makefile`'s `lint` target expands it to `vet lint-go openapi-check
  cardinality-check sha-check as-built-check palette-check` — four checks the recipe skips,
  and the parity matrix is not in it. A green `make lint` is not a green push, and vice versa.
- **The toolchain this file described went stale on 2026-12-16, and A4's push narrowed it.** It
  claimed `make` is not on PATH and that `make lint`, `make render-check`, `make licenses-check`
  and `make deploy` each exit rc=127; `/home/cmux/.local/bin/make` (GNU Make 4.3) and `helm`
  v3.19.0 both appeared that morning, and all four now exit 0 (`make deploy` on a dry run) —
  except `make render-check`, which the Makefile leaves unpinned: 2 on helm v3.19.0, 0 on v4.3.1.
- **`golangci-lint` is not installed here either.** The two paths this file used to name —
  `~/go/bin/golangci-lint` (v1.64.8) and `/tmp/gobin/golangci-lint` (v2.14.0, which exits rc=3
  on a v1 config) — are another host's; neither exists in the sandbox image. Install the
  Makefile's own pin, `GOLANGCI_LINT_VERSION` = v1.64.8, the version `.golangci.yml` is written
  for, into a throwaway `GOBIN` rather than into a shared `~/go/bin` that other slots may own.
- **`make licenses-check`'s missing-binary rc is 1, not 2.** The `return 1` in
  `scripts/gen-licenses.py`'s missing-binary branch is what the "go-licenses is not on PATH"
  cause line prints from. This file said rc=2, so a slot that reads rc=1 reports a mismatch
  instead of recognising the branch it is standing in. (This sentence used to cite the file
  with a line number, which the convention above forbids; the line number is dropped, not
  corrected — it was right.)

**The commit message is itself a gate input.** The final paragraph must be valid git
trailers, which means a `Blast radius:` line (which contains a space and so is not a valid
trailer token) gets its **own** paragraph with blank lines on both sides, and only then
`Co-Authored-By:` + `gates:` as the closing paragraph. The `gates:` line must be the
**literal key pasted verbatim from the checker's own emit** — a prose summary of it is a
claim about the check, not the check. And because the message tier reads commit messages,
the pre-commit emit goes stale the moment your own message adds citations: the working
method is commit → re-run → amend with the emitted line → re-run to confirm a fixed point.

## 6. Deploying

Use the skill: `.claude/skills/deploy/scripts/deploy.sh`. No flag = dry run; `--execute`
runs it. Nine steps: pre-flight → version → source commit → build+publish → digest → pin
the chart → roll out → verify → commit/tag/push. **CI is secondary** — the primary
artifacts are the image in the registry and the pod running on k3s; CI is printed, not run
(`--watch-ci` opts in).

Three things the flags table does not show:

- **`BRANCH` defaults to `phase-1a-backend`.** In a detached worktree
  `git rev-parse --abbrev-ref HEAD` returns the literal string `HEAD`, which never matches,
  so the script falls back to its default and pushes the release to a stale feature branch
  while `main` stays behind. Always run `BRANCH=main .claude/skills/deploy/scripts/deploy.sh --execute`.
- **`CO_AUTHOR` is the only lever on the deploy commit's message.** The stock template emits
  a subject plus a `Co-Authored-By:` line and **no `Blast radius:` paragraph**, which fails
  the S184 tier. Write the paragraph into `CO_AUTHOR` and keep it **unbackticked** — a path
  without `:N` is not a citation, so the prose mints zero graded cites and cannot go red.
- **`--skip-gate`** is the documented remedy when the gate is red for an unrelated reason,
  and the skill requires saying so in the commit message. The deploy commit carries
  `[ci skip]`, so CI never grades its message — verify the skip by running the checker at
  the *new* commit yourself.

## 7. Git state

One branch is local — `main` — and `origin/main` sits at the same rev, which is what the
push recipe's CAS `update-ref` guarantees. Before this commit landed on it the tip was
`6217a1a`, and the three commits beneath it — `0d2b03f`, `5882fd8`, `6217a1a` — are the
dto/api/store halves of A3's R8.4 third amendment; this commit is the web half. The other
five rows below are remote-only refs
(`refs/remotes/origin/*`, no local counterpart), so the sentence this replaces — "Every
local branch is pushed" — now describes exactly one branch and says nothing about the five
labels the table goes on to enumerate. The remote also carries refs the table does not list
(the Dependabot branches and `docs/industry-landscape`); the table's subject is the
project's own branches, not everything the remote holds. What each listed ref is:

| Branch | Rev | What it holds |
|---|---|---|
| `main` | — | The live branch. The push recipe keeps the local ref and `origin/main` equal through a CAS `update-ref`, so neither drifts without the other. |
| `phase-1a-backend` | `f2fc83f` | The historical working branch, 159 behind `main` (the same measure as the header's, `git rev-list --count f2fc83f..refs/heads/main`). Superseded; kept for the record. |
| `pre-split-backup` | `b43fbdf` | A pre-split snapshot. Its two commits are both content-present on `main` — `b43fbdf` patch-identical, `4e10ed4` re-committed as `3c18f45` + `362e8d3` (documented at `docs/agents.md`'s over-inclusion rule). Kept as the backup its name says it is. |
| `a4-s261-s266` | `a9b591f` | A label on a commit already in `main` (0 commits ahead). |
| `push-a4` | `e0c88e9` | A label on a commit already in `main` (0 commits ahead). |
| `push-a5` | `701bc44` | A label on a commit already in `main` (0 commits ahead). |

Worktrees are per-task and transient, not a standing inventory, and listing them here is
what made the last two inventories wrong: six paths were named and the main checkout was
described as being on `phase-1a-backend`, while the branch had already moved to `main`. The
durable half is the rule, not the list — one detached worktree per slot at
`/tmp/pgsi-<slot>-<sha7>`, created at the rev the commit is cut from, and collapsed the
moment its commit lands: `git worktree remove --force <path>`. A detached worktree is a
checkout, not a rev — `git rev-parse --abbrev-ref HEAD` there returns the literal string
`HEAD`, which is what breaks the deploy script's branch detection (§6).

## 8. Known gotchas

The failure modes that have actually cost time on this repo, in one place:

- **zsh eats `:w`.** `"$M:web/src/…"` fails because `:w` is a zsh modifier; brace it as
  `"${M}:web/src/…"`. `:d` is not a modifier, so `"$M:docs/…"` works — which is why the bug
  looks intermittent.
- **`head` truncates, and `cmd 2>/dev/null | head` makes `$?` head's.** Never capture an rc
  through a pipe.
- **BSD sed needs `sed -i ''`** on macOS; GNU `head -n -N` does not exist here.
- **`awk -F'|'` on a `| a | b |` row leaves `$NF` empty** — the last cell is `$(NF-1)`.
  Reading `$NF` yields an empty status for every markdown table row, which reads as "nothing
  is open" rather than as a broken extraction.
- **`git show HEAD:path` reads the checked-out branch, not `main`.** Resolve first:
  `M=$(git rev-parse refs/heads/main)`, then `git show "$M:path"`.
- **A case-sensitive grep for `queryId` misses `queryID` and `queryid`.**
- **A commit message wraps at ~80 columns**, so a scripted `.replace()` whose search string
  spans a wrap must include the newline in the string.
- **The message tier is a window, not a census** — it reads the last 40 commit messages, so
  landing a commit adds its citations *and evicts the oldest message's*.
- **A citation's range must cover its claim**, and a range's end moves with its start —
  `515-510` (end before start) is its own failure mode, reported on its own line.
