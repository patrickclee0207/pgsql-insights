# Validation — findings on upstream `main`

Base is `syst-m/pgsql-insights` `main` at `b4a1404` (`A3: retarget the post-S11 cites, correct four rows, rule on R9.7's family set`). The fork's `main` was already at that commit, so it did not need a sync push. This branch does not contain `phase-1a-backend`.

All four gaps fit the scaffolding `main` already has: `Descriptor`, `applicable()`, the settings and statements collectors, per-pod S2 targets in `cmd/pgsi/targets.go`, the OpenAPI generator, and `scripts/check-parity-matrix.sh`. Nothing was dropped.

Adaptations, so the port stays on this tree:

- `newRegistry` still builds `collector.SQLConfig{}` inline. The new collectors take that same config. The phase-1a signature change that threads a flag-built config is not here.
- `cmd/pgsi/budget_test.go` does not exist on `main`, and was not added. Each new collector's own test asserts one round-trip.
- `docs/requirements/cardinality.md` does not exist on `main`. §5's family table was left as published. These families are capped findings (50 sequences, 20 xmin holders, one setup gauge per probed database), not new always-on series, and `scripts/cardinality-check.py` still reports the documented 24,080 series.
- `sql.go` does not export a literal-quoting helper. `xmin.go` quotes `application_name` locally (`xminQuote`).
- The four requirement rows were inserted at the end of §4, immediately before the `---` that closes it, and the §7.3 index plus the phase-2 requirement cell name them. `scripts/check-parity-matrix.py`'s `WIDTH_EXEMPT` lines moved with that insertion (old 844–852, now 848–856). The §11 rows themselves were not rewritten.

## Commands

Run from this branch, Go 1.26:

| Command | Result |
|---|---|
| `go test ./... -count=1` | pass (every package; the live test skips without `PGSI_TEST_DSN`) |
| `go vet ./...` | pass |
| `python3 scripts/check-openapi.py` | pass — `api/openapi.yaml`, 24 paths, 26 operations |
| `bash scripts/check-parity-matrix.sh` | pass — 181 §4 ids, 181 indexed, 0 bad path cites, 0 table-width mismatches |
| `python3 scripts/cardinality-check.py --quiet` | pass — 24,080 series, 1.56 GB over 30 d |
| `golangci-lint` v1.64.8 built with go1.26.11, `run ./...` | exit 1, same findings as `b4a1404` (revive, unused, gofmt, gosimple, prealloc, staticcheck, unparam, unconvert), all in files this branch did not introduce. `settings.go`'s prealloc finding moved with the setup-sample return. No new finding. |
| `PGSI_TEST_DSN=postgres://postgres@127.0.0.1:5432/postgres?sslmode=disable go test ./internal/collector/ -run TestReviewGapsOnPostgres -count=1 -v` | pass, 0.15s |

The server is Debian/Ubuntu PostgreSQL 16 (`pg_lsclusters`: 16/main, port 5432). Package start is blocked by `policy-rc.d`; it was started with `sudo pg_ctlcluster 16 main start`. For the run, `max_prepared_transactions=10`, `wal_level=logical`, `pg_hba` trust, and `shared_preload_libraries` empty.

## Live PostgreSQL 16

`TestReviewGapsOnPostgres` (`internal/collector/review_integration_test.go`):

- **R5.11.** `orders_id_seq` created `AS integer MAXVALUE 2147483647`, `setval` to 2000000000. `sequence_near_max` for `sequencename=orders_id_seq`, `data_type=integer` was 1. The opener recorded `statement_timeout` of 5s, which is `SQLConfig`'s default on this tree.
- **R5.12.** With the test threshold at 0 so every holder is exported: a backend (`active`, age 2), prepared transaction `pgsi_gap` (age 1), and replication slot `pgsi_gap_logical` `catalog_xmin` (`inactive`, age 2). The logical slot is created before the held transaction and `PREPARE TRANSACTION`, because slot creation waits for open transactions. `hot_standby_feedback` was not exercised: this host has no standby.
- **R3.16.** Settings classified database `postgres` as `not_preloaded`. The statements collector returned `state=not_installed` and a nil error, so the missing view is not counted as a collector failure.

## Not exercised

- No CloudNativePG cluster, so no replica pod. `ScopePrimary` is covered by `TestTargetScopeRunsOn` and `TestApplicableHonoursPrimaryScope` (a replica target drops a primary-scoped collector; an empty role still runs). Instance-local collectors stay `ScopeAny`.
- Two comment cites in `web/src/components/LoadBars.tsx` and `ExtensionNotInstalled.tsx` moved with the §4 insertion. No component behaviour changed, so the SPA was not rebuilt.
- `make lint-go` is already red on `b4a1404` for the findings listed above. This branch does not clear them.
