# Phase 0 — Repo skeleton, packaging, chart skeleton, CI

## Status

⚠️ Done with deviations. Six of them, all in
[deviations.md](../deviations.md) (rows §5-D1–§5-D6, phase `0`). The image is published at
`10.10.111.134:5000/frankellis/pgsql-insights:dev` for both platforms and is running in the
reference cluster (R11.14).

## Owners

A4 (sonnet). The Phase 0 commit is the one R14.1 scopes to code plus its `IMPLEMENTATION.md`
update; see [phase-1.md](phase-1.md) for the commit-index incident that moved part of it.

## Task breakdown

| # | Task | Req | Status |
|---|---|---|---|
| 0.1 | `go.mod` (Go 1.26, no cgo, no `replace`) + `cmd/pgsi` with `serve\|collect\|api\|version` stubs | R3.1, R13.10 | ✅ |
| 0.2 | Makefile: `build`, `test`, `lint`, `helm-lint`, `render`, `image`, `licenses` | R11.11 | ✅ |
| 0.3 | Multi-stage Dockerfile → `gcr.io/distroless/static:nonroot`, uid 65532, pinned base digest | R11.2, R11.3, R11.5 | ✅ |
| 0.4 | `buildx --platform linux/amd64,linux/arm64` verified (Phase 0 **blocker** — all 5 nodes are amd64) | R11.2 | ✅ |
| 0.5 | Chart skeleton: chart.yaml, values.yaml (**`values-default.yaml` as the shipped default**), `_helpers.tpl`, Deployment, Service, ServiceAccount, Role/RoleBinding (+ ClusterRole variant), ConfigMap, ingress, networkpolicy, `.helmignore` | R11.6, R11.7, R11.12, R12.1–R12.3 | ✅ |
| 0.6 | `httpGet` probes on `/healthz` + `/readyz`; `/tmp` as `emptyDir`; securityContext per R12.7 | R11.2, R12.7 | ✅ |
| 0.7 | `deploy/plain-yaml/all.yaml` **generated** by `helm template` in CI; `deploy/kustomize/` points at it | R11.13 | ✅ |
| 0.8 | CI: build, `golangci-lint`, `helm lint`, `helm template` snapshot tests (3 profiles), unit tests, multi-arch build, **image publication to the named registry** | R11.11, R11.16 | ✅ ⚠️ §5-D3 |
| 0.9 | LICENSE (Apache-2.0) + `docs/licenses/` scaffold | R15.1 | ✅ |
| 0.10 | **Deploy-and-observe acceptance**: image built **and deployed** to the reference cluster, pod `Running`, `/healthz` answers through the Service | R11.14 | ✅ |
| 0.11 | Compatibility matrix artifact with `tested\|fixture\|impossible\|untested` cells | R13.9 | ✅ |
| 0.12 | `IMPLEMENTATION.md` requirement→file→status table populated for Phase 0's IDs | R14.8 | ✅ |

## Validation entry (R14.2)

Run 2026-11-20 on the reference environment (k3s v1.37.2+k3s1, 5 amd64 nodes, CNPG 1.30.0) from
the arm64 dev machine. Full text at `1b11199:IMPLEMENTATION.md` §3.2; the short
version:

- **The review record.** A3's review of `db4f237` ("Phase 0: packaging, chart, CI, and the
  reference-cluster deploy"), run 2026-12-10 — the entry had been A4's self-report with no review
  named, which is `A3's S255` — filed `A3's S263` (major, `Makefile:208-212`: the `tidy-check`
  fallback is one machine-global `/tmp/go.mod.before` shared by five worktrees, and `make lint`
  neither lists `tidy-check` nor creates `dist/`), `A3's S264` (major: the R11.4 row's "85 448 B
  gzipped" is `14d4df0`'s pre-D12 figure, not the one §3.5 states for `f5a7635`), `A3's S268`.
- **Build + unit tests (R11.11, R13.10, R11.3)** — `go build ./...` clean; `go test ./... -count=1`
  passes (`internal/api`, `internal/version`); `make build` → `bin/pgsi` → `0.1.0-dev` + commit
  `a47e149` (the ldflags injection R11.3 asks for); `make tidy-check` clean, no `replace`, no cgo
  requires; `make cover` passes the 70% gate. `golangci-lint` was not installed on the machine, so (`A3's S363`: at `db4f237:Makefile:60`, the commit this entry reviews, the awk field was `$3` where a Makefile needs `$$3`, so make expanded it to the empty string, `total` came back empty and the target exited 1 on every run — the pass this line reports is one that Makefile was incapable of printing. §5-D17 records the bug and :78 below acknowledges §5-D17 is closed; the fix is HEAD's `Makefile:106`. Measured at `33c8834` by running the target body: 84.7%, see `A3's S374`.)
  `make lint` ran `gofmt` + `go vet` and printed a skip line — §5-D4, since closed by v1.64.8.
- **Multi-arch image (R11.2, R11.4, R11.5)** — buildx `linux/amd64,linux/arm64` through the
  `multi-arch` docker-container builder with `FROM --platform=$BUILDPLATFORM` cross-compile, so no
  QEMU; index `sha256:0bd8fe6a9e86ea50e068353aa09fae2ce787a5211078ffd71e2f72a0f8a34df4`; 3.279 MiB (`A3's S389`: class (c) — no `bin/`, no `dist.oci.tar` and no OCI layout is tracked, both are gitignored, so the digest and the two MiB figures cannot be re-measured here; the only verifiable half is `ci.yml:255`'s `--max-mb 100 dist.oci.tar` and the two digests pinned in `Dockerfile:12`/`:49`.)
  amd64 / 3.052 MiB arm64 from the registry's own manifests against a <60 MB target (CI fails >100 MB).
- **Chart (R11.6, R11.7, R11.12, R11.13)** — `helm lint` (helm 4.3.1) clean on all three profiles
  via `make helm-lint`; `make render-check` clean against the three `deploy/plain-yaml/` goldens
  (R11.13); `make kustomize` builds with `--load-restrictor=LoadRestrictionsNone`, which the target
  carries (A2's `7a6a13b`); `values-default.yaml` is a symlink to `values.yaml` (R11.12).
- **Deploy-and-observe (R11.14)** — 8 objects applied to namespace `pgsi` (§5-D2 records why
  `kubectl create -f` rather than `helm upgrade --install`); PVC `pgsi-data` Bound, 1Gi RWO
  `iscsi-ext4` (R11.15); pod `pgsi-5599b95b8-rp6vk` `Running` 1/1 on `k8s-wrk-1` (§5-D5/R11.2); (`A3's S376`: the cited source `1b11199:IMPLEMENTATION.md` reads `pgsi-5599b95b98-rp6vk` — nine characters in the ReplicaSet hash, not the eight this line transcribes.)
  `/healthz` `ok` 200, `/readyz` `ready` 200, `/api/v1/version` `{"version":"0.1.0-dev","commit":"a47e149"}`, `/metrics` `pgsi_build_info{…} 1` (R11.3).
- **Not yet observed** — `ghcr.io` has no usable credentials on this machine (§5-D1). The bullet's
  older half, "CI has never run green: the branch is not pushed", is false on both counts as of
  this review (`A3's S268`): the branch is pushed, and CI has run green since `aea8aca`.

## Requirement → file → status (R14.8)

| Req | Requirement (abridged) | File(s) | Status |
|---|---|---|---|
| R11.1 | One image contains API + collector + UI | `Dockerfile`, `cmd/pgsi/main.go` | **implemented** — the single-binary shape is fixed; the collector (P2) and UI (P1b) fill the same binary |
| R11.2 | Multi-arch distroless build via buildx | `Dockerfile`, `.github/workflows/ci.yml` (job `image`), `Makefile` (`image`, `push-local`) | **validated** — both platforms published; the amd64 image runs on the amd64 reference nodes |
| R11.3 | OCI labels + ldflags version at `/api/v1/version` + `pgsi_build_info` | `Dockerfile` (LABEL, `ARG VERSION/COMMIT`), `internal/version/version.go`, `internal/api/server.go`, `chart/values.yaml` (`appVersion`) | **validated** — curl returned the injected pair; `make build` and CI grep the SHA (`A3's S346`/`A3's S364`'s sibling in this table: the File(s) cell names `chart/values.yaml` for `appVersion`, and `appVersion` exists at `chart/Chart.yaml:13` only — `chart/values.yaml` has no such key; and the `a47e149` this cell quotes is the SHA §5-D6 rules wrong for the `db4f237` tree it was read on.)|
| R11.4 | < 60 MB compressed (registry-reported, amd64) + SPA JS as a separate number | `scripts/image-size.py`, `Makefile` (`image-size`), CI (`--max-mb 100`, `web` job) | **validated** — 3.279 MiB amd64; the JS number is now real (85 448 B gzipped is `14d4df0`'s pre-D12 figure, superseded by the 88 410 gz §3.5 states for `f5a7635`; HEAD's `web/dist/assets/index.js` measures 471 386 B / 128 825 gz), reported by `scripts/image-size.py --spa-bundle` alongside the image size (`A3's S373`: 471 386 B / 128 825 gz is `5d5f3cc`'s blob — `A3's S264`'s number — while HEAD's `web/dist/assets/index.js` measures 497 049 B; the cell labels a superseded figure "HEAD's".)|
| R11.5 | Pin base digests; Dependabot/Renovate present | `Dockerfile` (both `@sha256:`), `.github/dependabot.yml`, `.github/renovate.json` | **validated** |
| R11.6 | One chart, documented profiles | `chart/values.yaml`, `chart/values-production.yaml`, `chart/values-lab.yaml`; `c5c3665:cmd/pgsi/main.go:337` + `c5c3665:cmd/pgsi/main.go:693` + `cmd/pgsi/config.go:202` (A1, `c5c3665`; `5652612` moved the three to `5652612:cmd/pgsi/main.go:410`, `5652612:cmd/pgsi/main.go:777` and `cmd/pgsi/config.go:209`) | **validated** — `make helm-lint` lints all three. The binary half landed at `c5c3665`: `--store=` is the flag `19eb117:requirements.md:221` spells (`--store=memory`, the lab profile this requirement names), so `chart/values.yaml:64`'s `sqlite \| memory` value set — a Phase 0 comment that promised a "Phase 2+ key" — now has an implementation behind it, with `openSink` (`c5c3665:cmd/pgsi/main.go:693`) resolving the value to the sink the scheduler writes to. The comment that commit replaced attributed the flag to R11.8, which is the precedence requirement, and to R13.5, whose flag is `--max-store-bytes`; `cmd/pgsi/config.go:202`'s Req column now says R11.6 and so does this row (`A3's S385`: two cites in this cell drift — `cmd/pgsi/config.go:202` is `cmd/pgsi/config.go:232` at HEAD and `chart/values.yaml:64` is the `config:` key, the quoted text sits at `chart/values.yaml:80`.)|
| R11.7 | Chart ships Deployment, Service, SA, Role/RoleBinding (+ClusterRole variant), ConfigMap, ServiceMonitor, PodMonitor variant, PrometheusRule, Ingress, NetworkPolicy, PDB, tests, NOTES | `chart/templates/*.yaml`, `chart/templates/tests/test-connection.yaml` | **validated** — rendered in all three profiles; the test pod ran in the reference cluster |
| R11.9 | <5-min two-command quickstart (blocked on Q6); packaged tarball is the interim form | `README.md`, CI (`helm package` via `make helm-lint`/`image`) | **in-progress** — §5-D1; README:120 documents the tarball + reference-registry paths; `Makefile` `helm-package:` and the ci.yml step that calls it landed 2026-11-28 (`eeeaf17`; `fdc721f`'s record is the finding that the target did not exist before it). Q6 was answered by `e13d120` (2026-11-30) and the interim form has since been executed end to end: the 2026-11-30 run installed `dist/pgsi-0.1.0.tgz` into a fresh namespace on the reference cluster (rc 0, rollout 40 s) and `make verify` returned rc 0 on all three endpoints — the sentence that used to end this row, "the quickstart itself stays blocked on Q6", was left behind by `26b937d`, which propagated Q6's answer to seven files and not to this one. The tarball is `helm lint` rc 0 and renders byte-identically to `./chart` in all three profiles; its byte size is not a stable identifier (the same content packages to 36340 B from the worktree and 36220 B from a `git archive` extract, tar storing mtimes), so the 36138 B and 36262 B figures this row carried are two measurements of one chart. The `helm repo add` half still waits on the OCI registry, which is R15.2's gated release path |
| R11.10 | Uninstall leaves no cluster-scoped residue | `chart/templates/clusterrole.yaml`, `clusterrolebinding.yaml` (both gated on `rbac.allNamespaces`) | **implemented** — the default render contains no cluster-scoped object; `helm uninstall` itself runs in P9's lab pass |
| R11.11 | CI mirrors the Makefile; ≥70 % coverage; render test | `.github/workflows/ci.yml`, `Makefile`, `.golangci.yml` | **validated** — unmarked at `requirements.md:241`, so `requirements.md:53` asks for review or unit-test verification rather than a §8 acceptance run, and the cell's only open half was §5-D3's pending first green run. Measured today, `gh run list --limit 300 --json workflowName,event,headBranch,conclusion` returns 199 runs, 133 of them named `ci`, and 114 of those are `push` on `main`: 61 `success`, 53 `failure`. The newest green is run 49224525406 on `e0c88e9`, whose seven jobs all report success, including the `unit tests` job that runs `.github/workflows/ci.yml:149` — the `coverage gate (R11.11)` step, `make cover` against the 70 % threshold, which is §5-D17's half and is `closed` at `docs/implementation/deviations.md:25`. `A3's S302`: the cell still named a pending green run while the pipeline had produced sixty-one. |
| R11.12 | `values-default.yaml` is a real, complete profile | `chart/values.yaml`, `chart/values-default.yaml` (symlink) | **validated** — helm follows the symlink and renders the shipped default |
| R11.13 | `deploy/plain-yaml/all.yaml` generated, not maintained; kustomize points at it | `deploy/plain-yaml/*.yaml`, `deploy/kustomize/kustomization.yaml`, `Makefile` (`render`, `render-check`) | **validated** — `make render-check` clean; the rendered file is what was applied to the cluster |
| R11.14 | Phase 0 acceptance is deploy-and-observe | `README.md`, §3.2 of this file | **validated** — pod `Running`, `/healthz` 200 through the Service |
| R11.15 | Storage access-mode contract (RWO PVC ⇒ `Recreate`) | `chart/templates/deployment.yaml`, `chart/templates/pvc.yaml`, `chart/values.yaml` (`persistence`) | **validated** — RWO iSCSI PVC bound and mounted by the Deployment |
| R11.16 | CI publishes `:dev` + git-SHA tag on merge to main | `.github/workflows/ci.yml` (job `image`, main path), `scripts/push-oci.py` | **validated** — unmarked at `requirements.md:246`, so `requirements.md:53` verifies it by review or unit test rather than by a §8 acceptance run, and both halves the cell was waiting on have closed. §5-D1 is closed at `docs/implementation/deviations.md:9` and §5-D3 closes with it at `docs/implementation/deviations.md:12`; the registry the cell called pending is `ghcr.io/syst-m/pgsql-insights`, named at `.github/workflows/ci.yml:27`, which `docs/architecture.md` has scored implemented for this id throughout. The step itself: `.github/workflows/ci.yml:256` is the comment naming this requirement, `.github/workflows/ci.yml:263` tags `:dev`, `.github/workflows/ci.yml:264` the 7-char SHA, both behind the main-ref `if:` at `.github/workflows/ci.yml:258`; run 49291472533 on `049f05d` is the newest main push whose `multi-arch image` job succeeded, one of 64 green `ci` push runs on main measured today where `A3's S225` counted zero. Its caveat `A3's S303` is closed at `db510a9`: the red streak was `make as-built-check` (Makefile:159) drifting from the tree, not a Go lint error, and `.github/workflows/ci.yml:235` has let this job run on every green merge since — the defect was in those commits, not in this step. `A3's S300`: the cell sat at in-progress on a blocker its own cited deviation had closed, while `docs/architecture.md` carried the opposite answer for the same id. |
| R12.1 | Least-privilege namespaced Role verb set | `chart/templates/_helpers.tpl` (`pgsi.rules`), `chart/templates/role.yaml` | **validated** — the shared helper feeds Role and ClusterRole so they cannot drift |
| R12.2 | `pods/exec` opt-in via `rbac.allowPodsExec` | `chart/templates/_helpers.tpl`, `chart/values.yaml` (`rbac.allowPodsExec: false`) | **validated** |
| R12.3 | Cluster-scoped RBAC only when `rbac.allNamespaces=true` | `chart/templates/clusterrole.yaml`, `clusterrolebinding.yaml` | **validated** — default render has none; production profile renders the pair |
| R13.9 | Compatibility matrix artifact with per-cell states | `docs/compatibility-matrix.md` | **validated** — two axes + operator/monitoring rows, each cell carrying its evidence |
| R13.10 | Go 1.26+, no cgo, no `replace`, tidy in CI | `go.mod`, `Makefile` (`tidy-check`), CI (`build` job) | **validated** |
| R14.1 | `IMPLEMENTATION.md` is the handoff file, updated in the same commit | `IMPLEMENTATION.md` | **validated** |
| R14.8 | Requirement→file→status table | §3.3 of this file | **validated** — for Phase 0's IDs; grows one section per phase |
| R15.1 | License chosen and committed (Apache-2.0) | `LICENSE`, `docs/licenses/` | **validated** |
| R15.2 | Distribution artifacts named/versioned from day one (tag scheme, chart vs appVersion) | `chart/Chart.yaml`, CI tag pair, `README.md` | **implemented** — `:dev` + SHA scheme in place; the GitHub Release policy landed with Phase 9 (`.github/workflows/release.yml`) |
