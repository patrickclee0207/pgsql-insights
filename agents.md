# agents.md

Start here. This file is a **router**, not the spec: it exists so a developer opening the repo
cold — or a session resuming after an interruption — learns in one screen which files hold the
agent setup, what the current cap is, and how a change actually reaches `main`.

Three files hold the agent setup. If they disagree, the precedence is stated in each one:

| File | Holds | Authority over |
|---|---|---|
| `.claude/agents/` | one definition file per slot — the `name`, `description`, `model` frontmatter the Agent tool loads | spawn mechanics |
| `docs/agents.md` | the charter: the cap and its amendment history, each slot's remit, the shared operating contract, the coordinator's duty to verify | what each slot is *for* |
| `docs/HANDOFF.md` | live state: the current tip, phase status, open work, the push recipe, known gotchas | what is *done right now* |

This file is authoritative over none of them. It is the table of contents, and it is deliberately
free of `path:line` citations — a routing file that cites line numbers goes stale the first, and
the file doing the routing is the one nobody thinks to check.

## The cap, as it stands today

**One opus slot plus two or three sonnet slots, spawned; the coordinator session is not counted.**
That is the fourth amendment, made 2026-12-16. `docs/agents.md` §1 carries all four amendments
verbatim, with dates — read it before spawning anything, because the number has changed four times
and the rule attached to it has never changed once:

> Once the slots exist, all further work is *reuse*. New work goes to an existing slot by message,
> never to a fresh spawn.

Two consequences that are easy to lose:

- **The roster table is not the running set.** Six slots are *listed*; which are *live* is state,
  and it changes without the table changing. Read the commit log to see who is actually committing.
- **A completed subagent resumes by message. A killed one does not.** If a spawn was stopped, its
  work survives in its scratch worktree under `/tmp/pgsi-*` — check `git worktree list` and
  `git -C <worktree> status --porcelain` *before* re-spawning, or the replacement rebuilds work
  that already exists.

## The six slots

Remit in one line each; `docs/agents.md` §3 and §4 are the wording of record.

| Slot | Model | Owns |
|---|---|---|
| A1 | opus | `cmd/pgsi`, `internal/api/server.go`, `internal/api/dto/`, `internal/collector/`, discovery/kube |
| A2 | sonnet | `internal/api/*.go` except `server.go` and `dto/`, `api/`, `internal/metrics/`, root `Makefile`, `.github/workflows/ci.yml`, `.golangci.yml` |
| A3 | opus | `docs/agents.md` §3, `docs/implementation/**`, `docs/reviews/finding-index.md`, `IMPLEMENTATION.md`, `scripts/check-parity-matrix.py`, `requirements.md` §7.1–§7.2 |
| A4 | sonnet | `web/`, `chart/`, packaging, docs, `release.yml` |
| A5 | opus | `internal/query/`, `internal/store/`, the pg_stat_statements collector |
| A6 | sonnet | `web/src/pages`, `web/src/components` |

**Only A3 may flip a phase status or close a finding row.** Every other slot reports; A3 rules.
A slot that needs a file outside its pathspec stops and reports rather than editing it.

## Resuming an interrupted session

1. `git log -1 --format=%H` for the tip — do not trust a tip quoted in a brief, it moves in minutes.
2. Read `docs/HANDOFF.md`. Its §3 is the open-work list and its §4 says how to restart each slot.
3. Resume a slot that has already reported by message; wait for the one that has not. A running
   spawn has no result worth guessing at.
4. Nothing in a state file is the user's approval of anything. The standing authorizations are the
   push policy and the cap; every other decision needs asking.

## Getting a change onto `main`

`docs/HANDOFF.md` §5 is the recipe of record, and it is short but not optional. The shape: read the
old tip **first**, build in a detached worktree at that rev, run the gates *inside it*, prove the
commit is a descendant of `main`, push it unpiped to `refs/heads/main`, then move the local ref as
a compare-and-set. Never force-push. If the CAS fails, rebuild onto the new tip and **re-derive the
`gates:` line at the new base** — a gates line copied from the failed build is wrong at the new one.

Four ways this has already cost commits, all of them recorded in `docs/HANDOFF.md` §5 and §8:

- **No git identity is configured.** Every commit needs `-c user.name=... -c user.email=...` inline.
- **The `gates:` line is the checker's own emitted line**, appended verbatim. It already begins with
  `gates: `, so adding your own prefix yields `gates: gates: …` and the gate fails on the fix.
- **Plain `git commit` for the first commit, `--amend` for every later iteration.** An `--amend` on
  the first pass rewrites the *parent*, and a plain commit inside the loop stacks empty commits.
- **`Blast radius:` needs blank lines on both sides.** It contains a space, so it is not a parseable
  git trailer on its own; it needs its own paragraph, with `Co-Authored-By:` and `gates:` following
  it with no blank between those two.
