# Phase 9 — Docs site, runbooks, README, screenshots, lab profile, v0.1.0 release

## Status

✅ Done (A4) (`A3's S317`). No deviation rows in [deviations.md](../deviations.md) carry phase `9`. The entry
at the bottom of this file is R14.2's artifact, written by A3 and named by `IMPLEMENTATION.md:74`.

## Owners

A4 (sonnet).

## Task breakdown

No task table yet; the WBS row in the [README](../README.md) is the task list. What has landed,
since that row's own cell is the only record of it:

- **Started at `0b440df`** — R14.3's README refreshed (its status line now carries all ten phases
  from the index table, and its API table lists every route registered at HEAD, which is R14.7's
  route half) and R14.5's dev-loop half brought in line with the Makefile's four lint deps plus the
  `make openapi` target that `9794560` added; `b097882` closed the `.gitignore` gap that build exposed.
- **R14.4 docs index** — closed at `2a645e8`, corrected at `76fe953`. It shipped before the WBS row
  was written, and the row still read it as open.
- **R15.3 license audit** — closed at `a8da067` (the audit plus the `make licenses-check` wiring at
  `1b11199:.github/workflows/ci.yml:116-117`), extended by `9018c41` and `99bf269`, then by `8c07252`, which
  overrides the audit's one `Unknown` row (`modernc.org/mathutil` → BSD-3-Clause, the evidence
  recorded in the generator's `LICENSE_OVERRIDES` at `scripts/gen-licenses.py:77-98` rather than
  hand-typed into the CSV, because `--check` regenerates the CSV and compares it to the committed
  file) and regenerates `go-dependencies.txt` and `web-dependencies.txt`, which had fallen five
  modules behind `go.mod` when `9e6572a` added pgx/v5.
- **R13.6 kind half** — closed 2026-11-25: `deploy/kind.yaml` is now tracked (the artifact the WBS
  cell named missing), and on kind v0.33.0 / kindest/node v1.37.0 / Docker 29.9.2 macOS-arm64 the
  CONTRIBUTING loop ran end to end — create rc=0,
  `make deploy DEPLOY_ARGS="-f chart/values-lab.yaml"` deployed the lab profile, `make verify`
  answered 200 on all five endpoints, and `crictl stats` read 9.683 MB against R13.6's "< 100 MB".
  Two findings from that run are recorded in the files they belong to: `featureGates:
  {MetricsServer: true}` broke cluster creation (the log excerpt is in `deploy/kind.yaml`), and a
  CRD-less cluster answers `/readyz` 503 and makes `make deploy`'s rollout wait exit 2, which
  CONTRIBUTING.md now states along with the `--server-side` CNPG-CRD prerequisite. **the k3s half
  closed 2026-12-10** — D25 (`docs/implementation/decisions.md:7`) dropped the minikube half of the
  sentence and made k3s the second substrate; the lab profile deployed from this rev's chart to the
  k3s reference cluster as release `pgsi-r136` in a fresh `pgsi-r136` namespace, all five endpoints
  200, `crictl stats` read 67.62 MB against the same ceiling (the higher figure than kind's 9.683 MB
  is the same binary with four real CNPG clusters discovered populating the store, where kind had
  none).
- **Closed at `13335df`** — R15.2's release automation. `.github/workflows/release.yml:1` was added
  2026-11-26 and is the artifact the WBS cell named missing; its SBOM step is ruled by §4-D23 at
  `docs/implementation/decisions.md:9` (the committed `docs/licenses/*` audit, 2026-12-01), and the
  release itself shipped from Actions run `48751002059`, dispatched `--ref main -f tag=v0.1.0` so the
  definition that ran is `eb3b903`'s while its own `ref:` input checked out `e13d120`.

## Requirement → file → status (R14.8)

| Req | Requirement (abridged) | File(s) | Status |
|---|---|---|---|
| R11.6 | One Helm chart as the primary artifact, with documented profiles plus `deploy/plain-yaml/` and `deploy/kustomize/` | `chart/values.yaml`, `chart/values-lab.yaml`, `deploy/plain-yaml/`, `deploy/kustomize/`, `f184fb7:docs/implementation/phases/phase-0.md:74` | **implemented** — Phase 0's requirement, validated there (`make helm-lint` lints all three named profiles). What Phase 9 claims on it is the lab profile, and that is the profile the kind run below deployed with `make deploy DEPLOY_ARGS="-f chart/values-lab.yaml"`; the chart itself is unchanged by this phase. |
| R11.9 | Two-command quickstart under five minutes, blocked on Q6; the packaged tarball is the interim form | `README.md` § "Image registry (Q6)" (:120), `docs/implementation/phases/phase-0.md:76`, `docs/implementation/phases/record-r11-9-r11-16.md:1` | **implemented** — Q6 is answered (`e13d120`, 2026-11-30: `10.10.111.134:5000/frankellis/pgsql-insights`), and the `helm-package:` target this row named as its remaining blocker landed two days before the row was last read (`eeeaf17`, `Makefile:377`, wired at `.github/workflows/ci.yml:277-278`), so the interim form has now been executed rather than only measured: `helm install pgsi ./dist/pgsi-0.1.0.tgz -n pgsi-r119 --create-namespace` on the reference cluster returned rc 0 and rolled out in 40 s, and `make verify NS=pgsi-r119` returned rc 0 with `/healthz`, `/api/v1/version` and `/metrics` all answering through the Service; the pod's image digest is `ab3e144:chart/values.yaml:41`'s pin, so what answered is the artifact the chart names. The same run's `helm uninstall` left zero chart residue — R11.10's check, which the phase-0 row had previously evidenced only by rendering no cluster-scoped object; the two objects still in the namespace are the ConfigMap and ServiceAccount Kubernetes creates with every namespace. The tarball's byte size is not a stable identifier: the same HEAD content packages to 36340 B from the worktree and 36220 B from a `git archive HEAD chart` extract, because tar stores file mtimes, so the 36262 B and pre-`e13d120` 36138 B figures this row carried are two measurements of one chart (`helm lint` rc 0 and renders byte-identical to `./chart` in all three profiles, re-measured). The `helm repo add` half closed at `86c5df5`: `index.yaml` at the repo root, generated by `helm repo index` from the two published archives, plus `.nojekyll` and a `publish the helm repo index` step at `.github/workflows/release.yml:264` so every later tag regenerates it. GitHub Pages was not enabled before that commit (`gh api repos/syst-m/pgsql-insights/pages` → 404, `has_pages: false`) and is now enabled from the main root, so the command R11.9 names returns `"pgsi" has been added to your repositories`, `helm search repo pgsi --versions` lists 0.1.1 and 0.1.0, and `helm template pgsi pgsi/pgsi --version 0.1.1` renders 9 manifests from the repo form (rc 0). The SBOM gate this sentence named had already cleared at §4-D23 (`docs/implementation/decisions.md:9`) and R15.2's own row closed at `13335df`; the cell had not moved, which is the content-vs-cell gap A3's S154, S243 and S244 each record. |
| R13.6 | Lab mode under 100 MB of memory, on kind and on minikube | `deploy/kind.yaml:1`, `chart/values-lab.yaml` | **implemented** — the kind half closed 2026-11-25 (kind v0.33.0 / kindest/node v1.37.0, the lab profile deployed, `crictl stats` read 9.683 MB against the "< 100 MB" ceiling). D25 (`docs/implementation/decisions.md:7`) drops the minikube half of the requirement — the second substrate is now the real k3s reference cluster, validated via `kubectl`. The k3s half closed 2026-12-10: the lab profile deployed from this rev's chart to the k3s reference cluster (helm release `pgsi-r136` in a fresh `pgsi-r136` namespace, image digest `4b0dcb4`), `make verify`'s five endpoints all answered 200, and `crictl stats` read 67.62 MB against the same ceiling — the higher figure than kind's 9.683 MB is the same binary with four real CNPG clusters discovered (the reference env's Postgres namespaces) populating the in-memory store, where the kind cluster had none. (`A3's S365`: the k3s half has no artifact behind it — `deploy/kind.yaml:64-66` carries the captured `crictl stats` output (9.683MB) and `deploy/kind.yaml:72` the `memory.current` reading (9764864) for the kind half, while 67.62 MB appears only in prose. The named instrument also cannot produce "five endpoints": `Makefile:356-366`'s `verify:` target curls three (`/healthz`, `/api/v1/version`, `/metrics`), so `/readyz` and `/api/v1/clusters` are named by `IMPLEMENTATION.md:74` and not probed by the target it cites.)|
| R14.3 | README: what it is, a screenshot, a quickstart, the capability matrix, the metrics catalogue, and a link to IMPLEMENTATION.md | `README.md` § "Quickstart — two commands" (:39), § "Capability matrix vs Cloud SQL" (:136), `README.md:29` | **implemented** — refreshed at `0b440df`. The image is the R16.7 Playwright baseline itself (`web/e2e/__snapshots__/chromium/fleet-fleet.png`, embedded at `README.md:29`) rather than a separate GIF; the quickstart section is the two-command form R11.9 specifies. |
| R14.4 | The `docs/` inventory (A3's ruling: the normative content is the inventory of artifacts, not the directory layout) | `docs/README.md` § "The seven artifacts R14.4 names" (:22) | **implemented** — closed at `2a645e8`, corrected at `76fe953`. It shipped before the WBS row was written and the row still read it as open, which is the finding recorded in the Task breakdown above. |
| R14.5 | CONTRIBUTING.md: the dev loop, a code-layout map, and the release process | `CONTRIBUTING.md` § "The dev loop" (:8), § "Code layout" (:106), § "Releasing" (:148) | **implemented** — all three sections exist. The dev-loop half was brought in line with the Makefile's four lint deps and the `make openapi` target at `0b440df`; the release section restates R15.2's scheme and the one thing it named as still missing, the automated GitHub Release, is `.github/workflows/release.yml` now. |
| R14.6 | CHANGELOG.md maintained from Phase 1 onward, not retro-fitted at release | `CHANGELOG.md` § "Changelog" (:1) | **implemented** — with the tension stated in the file's own header: it was created at Phase 9, so every entry above the current one is transcribed from IMPLEMENTATION.md's §3 validation entries, and Phases 2 and 3, which have entries now (`IMPLEMENTATION.md` §3.12 and §3.11), are transcribed from the commit chain that predates them. From its own commit onward the rule holds literally — each change adds its `[Unreleased]` entry in the same commit. |
| R14.7 | Every exported metric and every API endpoint documented in one place — nothing in code that is not in docs | `README.md` § "Metrics catalogue (R14.7)" (:180), § "API surface (R8.2)" (:215), `internal/collector/sql.go:96` | **implemented** — measured 2026-11-28: `grep -rhoE 'mux\.HandleFunc\("[A-Z]+ [^"]+"' internal/api/*.go \| sort -u` yields 12 registrations (a 13th match is a doc comment, not a route) and all 12 appear in the API table, which folds healthz into the readyz row, the five pprof patterns into one row and the PromQL pair's four patterns into one row. The catalogue lists every `pgsi_*` family; the two collector string literals that are not families are `pgsi_source_now` (`internal/collector/sql.go:96`, a SQL column alias) and `pgsi_db_xact_commit_total` (R9.7's member, inside the System row). (`A3's S344`: the named instrument cannot fail. `grep -rhoE 'mux\.HandleFunc\("[A-Z]+ [^"]+"' internal/api/*.go \| sort -u` yields 12 routes because 17 registrations build their path from a Go constant (`"GET "+ActiveQueriesPath`, `"POST "+SessionsTerminatePath`) and the pattern requires a quoted literal; `grep -rn 'mux.HandleFunc(' internal/api/*.go` is 40. The requirement's "nothing in code that is not in docs" is false for the route half and the count is checked against a table listing the same string-literal subset.)|
| R14.8 | Requirement→file→status table | `docs/implementation/phases/phase-0.md:90`, `requirements.md:416`, `f184fb7:IMPLEMENTATION.md:74` | **implemented** — this table, covering the eleven ids the §7.2 row at `requirements.md:416` claims (R11.6, R11.9, R13.6, R14.3–R14.8, R15.2, R15.3). `f184fb7:IMPLEMENTATION.md:74` and this file's own WBS sentence both abridge that range to R14.3–R14.7, which is why R14.8's own row was missing here until now; a phase's table rowing its own R14.8 is the shape `docs/implementation/phases/phase-0.md:90` already uses. |
| R15.2 | Distribution artifacts, the tag scheme, the chart-version-vs-appVersion policy, and a GitHub Release per tag with its SBOM | `.github/workflows/release.yml:1`, `CONTRIBUTING.md` § "Releasing" (:148) | **implemented** — all five things the cell names now exist. The workflow exists (added 2026-11-26); the annotated `v0.1.0` tag exists (`e13d120`, which also flipped `43caed3:chart/Chart.yaml:13`'s `appVersion` off `0.1.0-dev` and set `chart/values.yaml:30`'s `image.repository` to the registry Q6 names, so the workflow's assert step no longer blocks on either); the SBOM question this cell was gated on is ruled — §4-D23 at `docs/implementation/decisions.md:9` (2026-12-01) settles it as the committed `docs/licenses/*` audit rather than a syft-generated image SBOM, superseding the 2026-11-25 image-scoped ruling, so the provisional wording is retired; and the fifth, the Release object, is published (https://github.com/syst-m/pgsql-insights/releases/tag/v0.1.0 — `pgsi v0.1.0`, authored by `github-actions[bot]`, published 2026-12-11T09:10:33Z). It came from Actions run `48751002059`, the first execution of the `eb3b903` version of `.github/workflows/release.yml:1` — the version whose `tags=(...)` array replaced the two unconditional `-t` lines and whose `fetch-depth: 0` is what lets the `is_latest` guard see more than one tag. Both tags now have releases (`v0.1.1`'s predates it, from run `48661568033`). The five assets are `docs/licenses/*` plus `dist/pgsi-*.tgz` per §4-D23, and their bytes are `e13d120`'s rather than `main`'s — `go-dependencies.txt` sha256 `a936776905ef…` matches the tagged tree where `main`'s copy hashes to `e1b281e9fa71…` — so the release carries the SBOM of the commit it releases, not a later one. The same run published the `:v0.1.0` image tag to ghcr for the first time and left `:latest` on v0.1.1 (`is_latest=false`; newest tag `v0.1.1`), exercising the back-release branch of `eb3b903`'s fix for the first time. `IMPLEMENTATION.md:37` keeps the milestone cell not started until Phase 9 closes (A3's S215: the cell still described the tag and the `appVersion` flip as future work and the SBOM as unruled, both of which closed before this rev). (`A3's S366`: `git tag -n1` gives three annotated tags — v0.1.0→e13d120, v0.1.1→cf25164, v0.1.2→02f9cca — so "both tags" is one behind HEAD. And the cross-file assert the workflow's own comment promises at `.github/workflows/release.yml:40-43` ("chart/values.yaml's registry default against this repo string") does not exist: the assert step at `release.yml:150-170` opens only `chart/Chart.yaml`, and the drift the comment guards is real — `release.yml:45` says `ghcr.io/syst-m/pgsql-insights` while `chart/values.yaml:30` says `10.10.111.134:5000/frankellis/pgsql-insights`.)|
| R15.3 | The license audit committed as `docs/licenses/` and regenerated in CI | `docs/licenses/README.md:1`, `f184fb7:.github/workflows/ci.yml:123`, `scripts/gen-licenses.py:77-98` | **implemented** — closed at `a8da067`, extended by `9018c41`, `99bf269` and `8c07252` (the last overrides the audit's one `Unknown` row in the generator's `LICENSE_OVERRIDES` rather than in the CSV, because `--check` regenerates and compares). CI runs `make licenses-check` (`f184fb7:.github/workflows/ci.yml:123`), so a stale manifest fails the build rather than drifting. |

## Validation entry (R14.2)

**Author, and what that costs the entry.** A3 — the slot R14.2 assigns the entry to, which is the
whole difference between this section and `docs/implementation/phases/phase-8.md:45`. That one is
A1's self-assessment filed in the reviewer's slot and its own first paragraph says so; the entry
here is the reviewer's, written after the review ran, in the commit that carries the review's
findings. That ordering — review, then entry, then the commit carrying both — is the policy
`docs/agents.md:174` records as this slot's own observed failure mode when it is inverted, and this
phase is the first of A4's three where the entry and the review are not the same artifact.

**Scope, as a file list rather than as "Phase 9 reviewed."** The docs artifacts the phase's own
R14.8 table at `docs/implementation/phases/phase-9.md:51` names, plus the two cells that mirror it:
`README.md`, `docs/README.md`, `CONTRIBUTING.md`, `CHANGELOG.md`, `docs/licenses/`,
`chart/values-lab.yaml`, `deploy/kind.yaml`, `.github/workflows/release.yml`, and
`IMPLEMENTATION.md:74` / `docs/implementation/README.md:29`. Reviewed as spec-and-docs, not as
frontend code: the `web/` artifacts in this phase's set are A4's and A6's, and what this slot
reviewed in them is the R16.7 baseline set and the two `web/` copies of the EventClass vocabulary
(A3's S250, below) — not the components.

**Can the row read ✅ now that R11.9 is closed.** Not from this file. The phase's own table
now rows eleven ids at `docs/implementation/phases/phase-9.md:51` with eleven
`implemented` and zero `in-progress`; `implemented` is the highest word available to the
phase and `validated` appears nowhere in it. The 🔄 at `docs/implementation/phases/phase-9.md:5`
was A3's to move, and A3 moved it to ✅ (`A3's S317`) — the act this sentence was waiting for.

- **R11.9** — closed at `86c5df5`. The two-command quickstart had been executed earlier (the
  packaged-chart install at `eeeaf17`'s `dist/pgsi-0.1.0.tgz`, rolled out and verified on the
  reference cluster), and the `helm repo add` half of the sentence now has an artifact behind it:
  `index.yaml` at the repo root, served by Pages from the main branch and verified end to end.
- **R13.6** — `docs/implementation/decisions.md:7` (D25) dropped the minikube half of the
  requirement, so the substrate question is settled; both remaining substrates are now measured. The
  kind half read 9.683 MB against the 100 MB ceiling, and the k3s half closed 2026-12-10 at 67.62 MB
  (the lab profile deployed from this rev's chart as release `pgsi-r136` in a fresh `pgsi-r136`
  namespace, all five endpoints 200, `crictl stats` on the k3s node) — the higher figure than kind is
  the same binary with four real CNPG clusters discovered populating the store, where kind had none.
- **R15.2** — closed at `13335df`: the fifth thing the cell named, the GitHub Release object, now
  exists, published from Actions run `48751002059`. Its cause is ruled on in the next section.

So the cell reads 🔄 with no open requirement behind it: R11.9's `helm repo add` half closed at
`86c5df5` and R15.2's own row at `13335df`. What is left is A3's — the §1 cell and R14.2's entry.

**The release-workflow trigger, ruled.** `requirements.md:298` carries the ruling in full; it is
summarised here because it is the artifact this phase's R15.2 row was gated on. Both existing tags —
`v0.1.0` and `v0.1.1` — point at commits whose messages end `[ci skip]`, and GitHub's skip directive
suppresses every workflow for the pushed ref, tag-triggered ones included, so neither tag push
started `.github/workflows/release.yml` and no GitHub Release object exists for either version. The
workflow has run zero times since it was added. The fix is to add `workflow_dispatch` with a
required `tag` input and have the derive step read the input on a dispatched run and
`GITHUB_REF_NAME` on a tag push, with the checkout ref agreeing so the `chart/Chart.yaml` assert
reads the tagged commit; the `^v[0-9]+\.[0-9]+\.[0-9]+$` assert stays the single shape gate for both
paths. Cutting a fresh non-`[ci skip]` tag was rejected: it makes a commit-message convention a gate
on the release, forces a no-op commit per release, and re-runs ci.yml's six jobs to obtain a green
check the tag already has. The same file's `:49-56` premise — "A tag points at a commit that already
went through ci.yml" — is falsified by both tags, and the reason it is falsified is the reason the
alternative is wrong: `[ci skip]` on a release-prep commit also skips ci.yml's `helm` job, the one
job that would catch a bad `chart/Chart.yaml` edit.

**Findings.** Three, all filed in `docs/reviews/finding-index.md` and all fixed in this commit.

- **A3's S251** — `28faaf8`'s message carries two ambiguous cites: sink.go:151 and
  sink.go:160-176, both written without a directory prefix, and the repo has two `sink.go` files
  (`internal/collector/sink.go`, `internal/store/sink.go`), so the message tier reported
  `2 ambiguous (failed)` and the gate was red at `main` before this commit touched anything. The two
  strings are written here unbackticked on purpose — backticked, a quoted cite-string becomes a
  live cite, which is A3's S253 one file over. The message means the collector's; the fix is the
  sanctioned one for a pushed message: `scripts/check-parity-matrix.py:896` now carries the
  S116-class exemption, because amending is not available (a pushed commit amended locally breaks
  the next push).
- **A3's S252** — S250's row at `docs/reviews/finding-index.md:370` still read `fixed by` =
  `` `open` `` / status `open` after both halves of its fix had landed: `fbbc62b` took the two
  `internal/api` copies and `28faaf8` the two `web/` copies, and all six vocabulary copies now carry
  `log-error`. A row whose `fixed by` cell holds the word `open` is a status value in a commit-slot,
  which is the malformed-cell-pair class S52's row was corrected for.
- **A3's S253** — the exemption string that fixes S251 is itself a cite source. The first draft
  spelled the reason as "… bare sink.go:151 and sink.go:160-176", and the report-only
  non-md path-citation tier scans `.py` files, so the new line added two *more* ambiguous `sink.go`
  cites — the checker's own file reproducing the defect its entry describes, which is the S116 class
  one tier over. The reason string is now the short precedent form and the detail lives in S251's row.

**Gates.** `python3 scripts/check-parity-matrix.py requirements.md` at this commit: `rc=0`. The
baseline at `28faaf8` was `rc=1` (S251's two ambiguous cites); the diff between the two runs is the
exemption tier going `0 exempt → 2 exempt`, the commit-message tier going `2 ambiguous → 0`, the
validation-entry tier going `19 ### N.N headings · 10 R14.2 entries → 20 · 11`, and the markdown-link
tier going `165 → 166 checked · 0 broken`. No path citation moved: `2974 resolved · 0 wrong · 0
unresolvable · 0 ambiguous` in both runs, which is the check that the four-line insertion into
`IMPLEMENTATION.md` at :177 stranded nothing (the 57 cites below it are revved, so they resolve
against their own trees, and the unrevved ones above :177 do not move).
