---
name: deploy
description: >
  Ship pgsql-insights to the reference k3s cluster: build the multi-arch image,
  publish it to the local registry, pin the Helm chart to the resulting digest,
  roll the deployment, and verify it through the Service. Use for "deploy",
  "ship it", "release", "roll out", "publish a new version", "cut v0.1.1", "is it
  running on the cluster?", or any change to the chart's image pin. Not for
  implementing a spec (that's `spec-implement`), not for ruling on the spec (that's
  A3), and not for waiting on GitHub CI — CI is step 9 here and opt-in.
---

# Deploy

One rule explains the whole ordering:

> **The cluster is the product; GitHub CI is a mirror of it.**
> `.github/workflows/ci.yml` runs the Makefile targets, and `on:` covers only a
> push to `main`, a PR against `main`, and `workflow_dispatch`
> (`.github/workflows/ci.yml:8-13`) — so a push to any other branch produces no
> run at all. CI's verdict, green or red, never tells you whether *this* deploy
> worked. Step 8 does, because it is taken off the running pod.

So the order is `image → registry → cluster → verify`, and only then `git → CI`.
Anything that reads the other way round — landing a commit, watching a workflow,
then wondering whether it deployed — has the pipeline upside down.

## When to use

| Situation | Use |
|---|---|
| Code landed and needs to reach the cluster | this skill |
| The chart's `digest:` is empty or points at a stale build | this skill |
| Cut a version (`v0.1.0` → `v0.1.1`) and publish it | this skill |
| Something on the cluster is broken and you don't know if it's the deploy | this skill, dry run first |
| A spec item needs implementing | `spec-implement` |
| `check-parity-matrix.sh` is red | fix the cites first; this skill's step 1 will abort otherwise |

## Files

| File | Role |
|---|---|
| `scripts/deploy.sh` | the whole run, 9 steps, dry-run by default |
| `scripts/pin_release.py` | rewrites the image pin; the only file allowed to edit the chart's `image:` block |
| `Makefile:291` `push-local` | what step 4 wraps (`sh scripts/build-push-dev.sh …`) |
| `Makefile:350` `deploy` | what step 7 wraps (`helm upgrade --install` + `rollout status`) |
| `Makefile:356` `verify` | what step 8 wraps (pods + port-forward + the three endpoints) |
| `chart/values-default.yaml` | the runtime config; `:25` opens the `image:` block this skill pins |
| `chart/Chart.yaml` | `version:` `:10` and `appVersion:` `:13`, both written from the release tag |

`deploy.sh` never invents a value that already has a home. Registry, repo, tag,
namespace, chart dir and builder all default to the Makefile's own (`Makefile:39`,
`Makefile:40`, `Makefile:41`, `Makefile:34`, `Makefile:28`, `Makefile:25`) and are
env-overridable, so a staging run needs no edit to the script.

## Protocol

**Plan.** Run with no `--execute`. It prints all nine steps — every command it
would run, the version it would cut, the pin diff — and changes nothing. This is
the default precisely so that reading the plan costs nothing.

**Confirm.** If the user already said "deploy it" and the plan is what they
expected, that is the go-ahead; don't re-ask. Re-ask when the plan disagrees with
the conversation: a different version than the one discussed, a dirty tree with no
`--msg`, a registry that answers non-200.

**Execute.** `--execute`. Steps 1–8 run in order and any failure aborts before the
git step, so a broken build never produces a deploy commit.

```bash
.claude/skills/deploy/scripts/deploy.sh --execute --msg "A1: <subject>" -- "<one-line release summary>"
```

## Flags

| Flag | Effect |
|---|---|
| *(none)* | dry run: print everything, mutate nothing |
| `--execute` | actually do it |
| `--msg "…"` | commit message for the dirty tree, committed **before** the build so the image is built from a commit that contains the change |
| `--bump patch\|minor\|major` | version arithmetic; default `patch` |
| `--version 1.2.3` | override the computed version entirely |
| `--skip-image` | skip steps 4–5; re-roll the chart at its current digest |
| `--skip-rollout` | skip steps 7–8; publish and pin without touching the cluster |
| `--no-git-tag` | publish and commit, but don't create/push the `v…` tag |
| `--skip-gate` | skip the parity gate (step 1) — for when the gate is red for an unrelated reason |
| `--force` | allow a non-fast-forward push of `HEAD:refs/heads/$BRANCH` |
| `--watch-ci` | after the push, dispatch `ci.yml` and block on it; default is to print the command |
| `-- -h` | print the header comment |

## What it does

1. **Pre-flight.** Binaries on PATH; `git cat-file -t HEAD` is `commit` (never
   trust a sha you typed — a fabricated one otherwise surfaces three steps later as
   a failed push); branch; `docker info`; the buildx builder the Makefile names;
   the registry over the scheme `scripts/push-oci.py:30` uses (`http` — `https://`
   on this host is curl exit 35, not a cert problem); the kubectl context; whether
   `deployment/$RELEASE` exists; the dirty tree. Then the parity gate, run in a
   **detached worktree at HEAD** (`.claude/skills/deploy/scripts/deploy.sh:162`) —
   an in-tree run reads the worktree *or* the index and will happily report green
   against a copy that is neither HEAD nor what you are shipping.
2. **Version.** Reads `appVersion` from `chart/Chart.yaml:13`. A `-dev` suffix means
   the chart has not been cut, so the release strips the suffix and does **not**
   bump — `0.1.0-dev` releases as `v0.1.0`. Only an already-cut version bumps
   (`chart/Chart.yaml:10` is bumped by the release pipeline, never by hand).
3. **Source commit.** Dirty tree + `--msg` → commit it here, then rebuild `HEAD`, so
   the image carries the SHA whose tree contains your change. Dirty tree with no
   `--msg` → warn: those files land inside the `[ci skip]` deploy commit, where CI
   never evaluates them as source.
4. **Build + publish.** `env VERSION=$TAG COMMIT=$HEAD sh scripts/build-push-dev.sh`
   — both platforms to OCI layout dirs, one tag published through
   `scripts/push-oci.py`, no `docker login` (see `Makefile:291`). `VERSION`/`COMMIT`
   are pinned so the binary's ldflags carry the release tag rather than
   `git describe`'s answer (`scripts/build-push-dev.sh:19-20`). Then, if
   `KEEP_DEV_TAG=yes`, a **second `push-oci.py` call on the same layout dirs** tags
   `:dev` — not a second build, so `:dev` and `:vX.Y.Z` are one digest and cannot
   drift apart.
5. **Digest.** Read `Docker-Content-Digest` back off the registry for the tag just
   pushed. In dry run this prints the curl and uses a placeholder, because the real
   digest does not exist until step 4 has run.
6. **Pin the chart.** `scripts/pin_release.py` writes `repository`/`tag`/`digest`
   inside the `image:` block only
   (`.claude/skills/deploy/scripts/pin_release.py:38`). Pinning is the point, not a
   formality: `pullPolicy: IfNotPresent` plus a mutable tag means a node reuses its
   cached layer after a new push — the failure recorded at
   `chart/values-default.yaml:33-40`. The file has a second `repository:` at
   `chart/values-default.yaml:349` (the curl sidecar) that a whole-file `sed` would
   also rewrite; the script scopes the edit to the block instead of the pattern.
7. **Roll out.** `make deploy` — `helm upgrade --install` (with
   `--server-side=true --force-conflicts`, so it can take fields a prior `kubectl`
   apply owns) plus `kubectl rollout status --timeout=180s` (`Makefile:350`).
8. **Verify.** `make verify` (`Makefile:356`) prints pods, `/healthz`,
   `/api/v1/version`, `/metrics`. Then the assertion that actually matters:
   `/api/v1/version` must report the SHA built in step 4 — the proof that the pod
   answering is the one you just shipped, not one that was already running.
9. **Commit, tag, push — then CI.** `chore(deploy): pgsi v0.1.0 — <summary> [ci skip]`.
   The tag push is a `warn`, not a `die`: the release already exists on the cluster
   and in git, and a failed tag push must not make a finished deploy look broken.
   The branch push checks `git ls-remote --heads origin` — not the local tracking
   ref, which can be stale and disagree with what the remote serves — and refuses a
   non-fast-forward without `--force`. CI is printed, not run; `--watch-ci` opts in.

## Traps

- **A green `check-parity-matrix.sh` is one of ~20 CI steps** (`.github/workflows/ci.yml`).
  It gates cites, statuses and table widths — not Go, not Helm. Say "the parity
  matrix is rc=0", not "CI is green", unless you ran CI.
- **`--execute` on a dirty tree with no `--msg`** folds your work into the
  `[ci skip]` commit. The build then ships a tree whose changes CI never saw as source.
- **The digest must come from the registry, not from the build.** `docker buildx
  inspect` and the OCI layout's index digest are not the manifest digest the registry
  serves for a multi-arch tag. Step 5 asks the registry.
- **`https://` on this registry is not a TLS misconfiguration.** It is
  `SCHEMA = "http"` (`scripts/push-oci.py:30`); probing https gets curl exit 35 and
  looks like a dead registry.
- **Amending a pushed commit breaks the next push** (non-fast-forward). Land the
  fix as a new commit; use `--force` only when you mean a rewrite.
- **`helm upgrade` failing with `exists and cannot be imported` or an SSA
  `conflict with "kubectl-create"`** means the namespace was built by the plain-yaml
  `kubectl apply` path, not by Helm. Step 7 passes `--force-conflicts` to take those
  fields; a resource missing the `meta.helm.sh/release-*` annotations also needs
  `kubectl annotate`/`label` to adopt it first — the 2026-11-30 v0.1.0 roll hit both
  on the ServiceMonitor.

## Rollback

The chart pin is the rollback. `git revert` the deploy commit and `make deploy`
re-rolls the previous digest, because the previous digest is still in the registry —
tags are never deleted, and `:dev` always points at the newest build. To roll back
*forward* to an older build without reverting: `--skip-image` plus
`--version <old>` re-pins the chart to a tag that already exists.

## Degraded modes

| Situation | Invocation |
|---|---|
| Registry down, code needs to land | `--skip-image --skip-rollout` — commit and push only |
| Image built already | `--skip-image` — read the digest, pin, roll, verify |
| Cluster unreachable | `--skip-rollout` — publish and pin; step 9 still lands the commit |
| Gate red for an unrelated reason | `--skip-gate` — and say so in the commit message |
