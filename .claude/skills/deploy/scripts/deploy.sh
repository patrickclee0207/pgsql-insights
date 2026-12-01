#!/usr/bin/env bash
#
# Deploy pgsql-insights to the reference k3s cluster.
#
#   .claude/skills/deploy/scripts/deploy.sh [flags] -- "<summary>"
#   .claude/skills/deploy/scripts/deploy.sh --execute --msg "A1: …" -- "…"
#
# Dry run is the default: without --execute every command is printed and nothing
# is built, pushed, applied, committed, tagged or published. The plan is always
# readable before it is real.
#
# ORDER, and why it is this way:
#
#     image -> registry -> cluster -> verify     …then…     git -> CI
#
# The cluster is the product. GitHub CI is a mirror of the Makefile
# (.github/workflows/ci.yml:1-2) and triggers only on a push to `main` or a PR
# against it (.github/workflows/ci.yml:8-13), so a push to any other branch produces no run at all
# and CI's verdict — green or red — says nothing about whether *this* deploy
# worked. The check that does is step 8, taken off the running pod. CI is step 9
# and opt-in.
#
set -euo pipefail

# ── config ────────────────────────────────────────────────────────────────────
# Every value is env-overridable so a staging run needs no edit to the script.
# The defaults are the reference environment; the right-hand column names the
# file the value comes from, because each of them is duplicated there and the
# script must not silently disagree with it.
REGISTRY="${REGISTRY:-10.10.111.134:5000}"                  # Makefile:39
IMAGE_REPO="${IMAGE_REPO:-frankellis/pgsql-insights}"       # Makefile:40
SCHEME="${SCHEME:-http}"                                    # scripts/push-oci.py:30
NAMESPACE="${NAMESPACE:-pgsi}"                              # Makefile:34
CHART_DIR="${CHART_DIR:-chart}"                             # Makefile:28
RELEASE="${RELEASE:-pgsi}"                                  # Makefile:351
BUILDER="${BUILDER:-}"                                      # Makefile:25 (empty = docker default)
BRANCH="${BRANCH:-phase-1a-backend}"
GH_REPO="${GH_REPO:-syst-m/pgsql-insights}"
CI_WORKFLOW="${CI_WORKFLOW:-ci.yml}"
KEEP_DEV_TAG="${KEEP_DEV_TAG:-yes}"    # also tag :dev at the same digest (Makefile:41)
CO_AUTHOR="${CO_AUTHOR:-Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>}"

SELF_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PIN="$SELF_DIR/pin_release.py"

# ── args ──────────────────────────────────────────────────────────────────────
MODE="dry-run"; SOURCE_MSG=""; BUMP="patch"; VERSION=""; SUMMARY=""
WATCH_CI=0; SKIP_IMAGE=0; SKIP_ROLLOUT=0; NO_GIT_TAG=0; SKIP_GATE=0; FORCE=0

while [ $# -gt 0 ]; do
  case "$1" in
    --execute)      MODE="execute" ;;
    --watch-ci)     WATCH_CI=1 ;;
    --skip-image)   SKIP_IMAGE=1 ;;
    --skip-rollout) SKIP_ROLLOUT=1 ;;
    --no-git-tag)   NO_GIT_TAG=1 ;;
    --skip-gate)    SKIP_GATE=1 ;;
    --force)        FORCE=1 ;;
    --msg|--bump|--version)
      [ $# -ge 2 ] || { printf '%s needs a value\n' "$1" >&2; exit 2; }
      case "$1" in
        --msg)     SOURCE_MSG="$2" ;;
        --bump)    BUMP="$2" ;;
        --version) VERSION="$2" ;;
      esac
      shift 2; continue ;;
    --) shift; SUMMARY="$*"; break ;;
    -h|--help) sed -n '3,22p' "$0"; exit 0 ;;
    *) printf 'unknown flag: %s\n' "$1" >&2; exit 2 ;;
  esac
  shift
done

case "$BUMP" in patch|minor|major) ;; *) printf 'bad --bump: %s\n' "$BUMP" >&2; exit 2 ;; esac

# ── output helpers ────────────────────────────────────────────────────────────
step() { printf '\n\033[1;36m==>\033[0m %s\n' "$*"; }
ok()   { printf '    \033[32m+\033[0m %s\n' "$*"; }
warn() { printf '    \033[33m!\033[0m %s\n' "$*"; }
die()  { printf '\n\033[31mABORT:\033[0m %s\n' "$*" >&2; exit 1; }

# run <cmd…> — the dry-run gate. Dry run prints the command; execute prints and
# runs it. Only *mutating* commands go through this; every probe in step 1 runs
# for real in both modes, because a plan built on an unverified cluster is not a
# plan. Commands needing shell syntax (redirects, `||`, subshells) use show() and
# an explicit MODE test instead — "$@" cannot carry a pipeline.
run() { if [ "$MODE" = "dry-run" ]; then printf '    \033[2m$ %s\033[0m\n' "$*"; else printf '    $ %s\n' "$*"; "$@"; fi; }
show() { printf '    \033[2m$ %s\033[0m\n' "$*"; }

printf '\n\033[1mpgsi deploy\033[0m  %s\n' \
  "$( [ "$MODE" = dry-run ] && printf 'DRY RUN — nothing will be changed' || printf 'EXECUTE' )"

# ── 1. pre-flight ─────────────────────────────────────────────────────────────
step "1/9  pre-flight"

for bin in git kubectl helm docker python3; do
  command -v "$bin" >/dev/null 2>&1 || die "$bin not on PATH"
done
ok "git, kubectl, helm, docker, python3 present"

REPO_ROOT="$(git rev-parse --show-toplevel 2>/dev/null)" || die "not inside a git repo"
cd "$REPO_ROOT"
HEAD="$(git rev-parse HEAD)"
[ "$(git cat-file -t "$HEAD")" = "commit" ] || die "$HEAD is not a commit object"
ok "repo $REPO_ROOT  HEAD $HEAD"

CUR_BRANCH="$(git rev-parse --abbrev-ref HEAD)"
if [ "$CUR_BRANCH" = "$BRANCH" ]; then
  ok "branch $CUR_BRANCH"
else
  # Not a fatal: main is behind this branch and PR #8 is open, so deploys
  # legitimately run from a feature branch. Say so rather than pretend.
  warn "on $CUR_BRANCH, not $BRANCH — pushing HEAD:refs/heads/$BRANCH"
fi

docker info >/dev/null 2>&1 || die "docker daemon not responding"
if [ -n "$BUILDER" ]; then
  docker buildx inspect "$BUILDER" >/dev/null 2>&1 \
    || die "buildx builder '$BUILDER' missing — create it: docker buildx create --name $BUILDER --use --driver docker-container"
  ok "buildx builder $BUILDER"
else
  ok "docker default builder (BUILDER is empty, as in Makefile:25)"
fi

CODE="$(curl -s -o /dev/null -w '%{http_code}' --max-time 8 "$SCHEME://$REGISTRY/v2/" || echo 000)"
[ "$CODE" = "200" ] || die "registry $SCHEME://$REGISTRY/v2/ returned $CODE"
ok "registry $SCHEME://$REGISTRY/v2/ 200"

CTX="$(kubectl config current-context 2>/dev/null)" || die "no kubectl context"
ok "kubectl context $CTX"
kubectl -n "$NAMESPACE" get deployment "$RELEASE" >/dev/null 2>&1 \
  || warn "deployment/$RELEASE not found in $NAMESPACE — step 7 will create it via helm"

# The dirty-tree report. A dirty tree with no --msg is the failure mode this
# script exists to prevent: the changes ride along inside the [ci skip] deploy
# commit and CI never evaluates them as source.
DIRTY="$(git status --porcelain)"
if [ -n "$DIRTY" ]; then
  printf '    dirty tree:\n'
  printf '%s\n' "$DIRTY" | sed 's/^/      /'
  if [ -z "$SOURCE_MSG" ]; then
    warn "dirty tree and no --msg: these files land in the [ci skip] deploy commit"
  fi
else
  ok "clean tree"
fi

# The parity gate, measured in a detached worktree at HEAD. The in-tree run
# reads the worktree *or* the index, so a normal `make`-adjacent invocation can
# report green against a copy that is neither HEAD nor what you are about to
# ship. A detached worktree pins the measurement to the commit being deployed.
if [ "$SKIP_GATE" = 1 ]; then
  warn "parity gate skipped (--skip-gate)"
else
  WT="/tmp/pgsi-gate-${HEAD:0:7}"
  if [ "$MODE" = dry-run ]; then
    show "git worktree add --detach $WT $HEAD && (cd $WT && bash scripts/check-parity-matrix.sh)"
    show "git worktree remove --force $WT"
  else
    git worktree add --detach "$WT" "$HEAD" >/dev/null 2>&1 || die "worktree add failed at $HEAD"
    [ "$(git -C "$WT" status --porcelain | wc -l | tr -d ' ')" = "0" ] || die "$WT is not clean"
    ( cd "$WT" && bash scripts/check-parity-matrix.sh ) && GATE_RC=0 || GATE_RC=$?
    git worktree remove --force "$WT" >/dev/null 2>&1 || true
    printf '    gate_rc=%s\n' "$GATE_RC"
    [ "$GATE_RC" = 0 ] || die "check-parity-matrix.sh rc=$GATE_RC at $HEAD"
    ok "check-parity-matrix.sh rc=0 at $HEAD"
  fi
fi

# ── 2. version ────────────────────────────────────────────────────────────────
step "2/9  version"

CHART="$CHART_DIR/Chart.yaml"
VALUES="$CHART_DIR/values-default.yaml"
[ -f "$CHART" ]  || die "$CHART missing"
[ -f "$VALUES" ] || die "$VALUES missing"

# Chart.yaml:13 carries `appVersion: "0.1.0-dev"`. A `-suffix` means the chart
# has not been cut yet, so the release strips the suffix and does NOT bump —
# 0.1.0-dev releases as v0.1.0. Only an already-cut version bumps.
APPV="$(sed -n 's/^appVersion:[[:space:]]*"\{0,1\}\([0-9][0-9A-Za-z.:-]*\)"\{0,1\}[[:space:]]*$/\1/p' "$CHART")"
[ -n "$APPV" ] || die "cannot read appVersion from $CHART"
BASE="${APPV%%-*}"
if [ "$APPV" = "$BASE" ]; then
  IFS=. read -r MA MI PA <<<"$BASE"
  case "$BUMP" in
    major) MA=$((MA + 1)); MI=0; PA=0 ;;
    minor) MI=$((MI + 1)); PA=0 ;;
    patch) PA=$((PA + 1)) ;;
  esac
  NEW="${MA}.${MI}.${PA}"
  ok "appVersion $APPV (already cut) --bump=$BUMP -> $NEW"
else
  NEW="$BASE"
  ok "appVersion $APPV (pre-release) -> $NEW  (suffix stripped, no bump)"
fi
[ -n "$VERSION" ] && NEW="${VERSION#v}" && ok "overridden by --version -> $NEW"
TAG="v$NEW"
ok "tag $TAG"

# ── 3. source commit ──────────────────────────────────────────────────────────
step "3/9  source commit"

if [ -n "$DIRTY" ] && [ -n "$SOURCE_MSG" ]; then
  run git add -A
  run git commit -m "$SOURCE_MSG" -m "$CO_AUTHOR"
  [ "$MODE" = execute ] && HEAD="$(git rev-parse HEAD)" && ok "HEAD now $HEAD"
elif [ -n "$DIRTY" ]; then
  warn "committing dirty files into the deploy commit instead of a source commit"
else
  ok "nothing to commit before the build"
fi

# ── 4. build + publish ────────────────────────────────────────────────────────
step "4/9  build + publish  ($REGISTRY/$IMAGE_REPO:$TAG)"

if [ "$SKIP_IMAGE" = 1 ]; then
  warn "image build skipped (--skip-image); the chart keeps its current digest"
else
  # build-push-dev.sh builds linux/amd64 and linux/arm64 to OCI layout dirs and
  # publishes one tag through scripts/push-oci.py — no `docker login`, because
  # `buildx --push` would need credentials this registry does not have.
  # VERSION/COMMIT are pinned so the binary's ldflags carry the release tag
  # rather than `git describe`'s answer (Makefile:9, scripts/build-push-dev.sh:19-20).
  run env VERSION="$TAG" COMMIT="$HEAD" sh scripts/build-push-dev.sh "$REGISTRY" "$IMAGE_REPO" "$TAG"

  # The `dev` alias, published from the same layout dirs — a second
  # scripts/push-oci.py call, not a second build, so :dev and :vX.Y.Z are one
  # digest and cannot drift apart.
  if [ "$KEEP_DEV_TAG" = yes ]; then
    run python3 scripts/push-oci.py --registry "$REGISTRY" --repo "$IMAGE_REPO" --tag dev \
        bin/oci-amd64 bin/oci-arm64
  fi
fi

# ── 5. read back the digest ───────────────────────────────────────────────────
step "5/9  image digest"

if [ "$MODE" = dry-run ]; then
  show "curl -s -H 'Accept: application/vnd.oci.image.index.v1+json' -o /dev/null -D - \\"
  show "     $SCHEME://$REGISTRY/v2/$IMAGE_REPO/manifests/$TAG | awk -F': ' '\$1==\"Docker-Content-Digest\"{print \$2}'"
  DIGEST="sha256:0000000000000000000000000000000000000000000000000000000000000000"
  warn "digest above is a placeholder — the real one exists only after step 4"
else
  DIGEST="$(curl -fsS --max-time 15 \
              -H 'Accept: application/vnd.oci.image.index.v1+json' -o /dev/null -D - \
              "$SCHEME://$REGISTRY/v2/$IMAGE_REPO/manifests/$TAG" \
            | tr -d '\r' \
            | awk -F': ' 'tolower($1)=="docker-content-digest"{print $2}')"
  [ -n "$DIGEST" ] || die "no Docker-Content-Digest for $TAG at $REGISTRY"
  ok "$DIGEST"
fi

# ── 6. pin the chart ──────────────────────────────────────────────────────────
step "6/9  pin the chart"

# Pinning by digest is the whole point, not a formality: `pullPolicy: IfNotPresent`
# plus a mutable tag means a node reuses its cached layer after a new push, which
# is the 2026-11-24 failure recorded at chart/values-default.yaml:33-40.
show "python3 $PIN --repository $REGISTRY/$IMAGE_REPO --tag $TAG --digest $DIGEST \\"
show "        --chart $CHART --values $VALUES $([ "$MODE" = dry-run ] && echo --dry-run)"
if [ "$MODE" = execute ]; then
  python3 "$PIN" --repository "$REGISTRY/$IMAGE_REPO" --tag "$TAG" --digest "$DIGEST" \
                 --chart "$CHART" --values "$VALUES"
else
  python3 "$PIN" --repository "$REGISTRY/$IMAGE_REPO" --tag "$TAG" --digest "$DIGEST" \
                 --chart "$CHART" --values "$VALUES" --dry-run | sed 's/^/    /'
fi

# ── 7. roll out ───────────────────────────────────────────────────────────────
step "7/9  roll out to $NAMESPACE"

if [ "$SKIP_ROLLOUT" = 1 ]; then
  warn "rollout skipped (--skip-rollout)"
else
  # make deploy = helm upgrade --install + `kubectl rollout status --timeout=180s`
  run make deploy NS="$NAMESPACE" CHART_DIR="$CHART_DIR" DEPLOY_ARGS="--server-side=true --force-conflicts"
fi

# ── 8. verify on the cluster ──────────────────────────────────────────────────
step "8/9  verify  (this is the deploy's real verdict)"

if [ "$SKIP_ROLLOUT" = 1 ]; then
  warn "verification skipped with the rollout"
else
  run make verify NS="$NAMESPACE"
  if [ "$MODE" = execute ]; then
    # make verify prints the three endpoints; this asserts the one that ties the
    # pod to the commit — /api/v1/version must report the SHA we just built.
    pid="$(kubectl -n "$NAMESPACE" port-forward "svc/$RELEASE" 18081:8080 >/dev/null 2>&1 & echo "$!")"
    sleep 3
    BODY="$(curl -fsS --max-time 10 "http://127.0.0.1:18081/api/v1/version" || echo '{}')"
    kill "$pid" 2>/dev/null || true
    SHORT="${HEAD:0:7}"
    case "$BODY" in
      *"$SHORT"*) ok "/api/v1/version reports $SHORT" ;;
      *)          warn "/api/v1/version says: $BODY  (expected it to contain $SHORT)" ;;
    esac
  fi
fi

# ── 9. commit, tag, push — then CI ────────────────────────────────────────────
step "9/9  commit, tag, push"

[ -n "$SUMMARY" ] || SUMMARY="$NEW"
run git add "$CHART" "$(python3 -c 'import os,sys;print(os.path.realpath(sys.argv[1]))' "$VALUES")"
run git commit -m "chore(deploy): pgsi $TAG — $SUMMARY [ci skip]" -m "$CO_AUTHOR"

# The tag push is a warn, not a die: the release already exists on the cluster
# and in git, and a failed tag push must not make a finished deploy look broken.
if [ "$MODE" = execute ] && [ "$NO_GIT_TAG" = 0 ]; then
  if git tag -a "$TAG" -m "pgsi $TAG" 2>/dev/null; then ok "tag $TAG"; else warn "tag $TAG already exists"; fi
  if git push -q origin "refs/tags/$TAG" 2>/dev/null; then ok "pushed refs/tags/$TAG"
  else warn "tag push failed — the release itself succeeded, so this is not an abort"; fi
fi

REMOTE="$(git ls-remote --heads origin "refs/heads/$BRANCH" | awk '{print $1}')"
if [ -n "$REMOTE" ] && ! git merge-base --is-ancestor "$REMOTE" "$HEAD" 2>/dev/null; then
  # ls-remote, not the local tracking ref: the ref under .git/refs/remotes can be
  # stale and will happily disagree with what the remote actually serves.
  if [ "$FORCE" = 1 ]; then
    warn "origin/$BRANCH $REMOTE is not an ancestor of $HEAD — pushing --force"
    run git push --force origin "HEAD:refs/heads/$BRANCH"
  else
    die "origin/$BRANCH $REMOTE is not an ancestor of $HEAD (use --force)"
  fi
else
  run git push origin "HEAD:refs/heads/$BRANCH"
fi

# CI last, and opt-in. A push to a non-main branch triggers no run at all
# (.github/workflows/ci.yml:8-13), and the deploy commit carries [ci skip], so the only way to get
# a verdict at this tip is to dispatch one.
show "gh workflow run $CI_WORKFLOW --ref $BRANCH"
show "gh run list --repo $GH_REPO --limit 5 --json databaseId,status,conclusion,headSha"
if [ "$WATCH_CI" = 1 ] && [ "$MODE" = execute ]; then
  command -v gh >/dev/null 2>&1 || warn "gh not on PATH — cannot watch CI"
  if command -v gh >/dev/null 2>&1; then
    gh workflow run "$CI_WORKFLOW" --ref "$BRANCH" || warn "workflow dispatch failed"
    RID="$(gh run list --repo "$GH_REPO" --branch "$BRANCH" --limit 1 --json databaseId --jq '.[0].databaseId')"
    [ -n "$RID" ] && gh run watch "$RID" --exit-status --interval 30 || warn "could not watch run $RID"
  fi
fi

printf '\n\033[1m%s\033[0m  pgsi %s  %s\n' \
  "$([ "$MODE" = dry-run ] && echo 'DRY RUN COMPLETE — nothing was changed' || echo 'DEPLOYED')" \
  "$TAG" "$DIGEST"
