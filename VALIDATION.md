# Validation — review gaps

Branch `cursor/review-gaps-1bb9`, based on `phase-1a-backend`. Each gap is its own commit. This file records what was run in this environment and what still needs a CloudNativePG cluster.

## What was tested

| Check | Command | Result |
|---|---|---|
| Collector, API, and `cmd/pgsi` unit tests | `go test ./internal/collector/ ./internal/api/ ./cmd/pgsi/ -count=1` | pass (see the commit that adds this file) |
| Full module tests | `go test ./... -count=1` | pass |
| `go vet` | `go vet ./...` | pass |
| golangci-lint | `go install github.com/golangci/golangci-lint/cmd/golangci-lint@v1.64.8` then `golangci-lint run --config .golangci.yml ./internal/collector/... ./internal/api/... ./cmd/pgsi/...` | pass. The prebuilt v1.64.8 binary is built with Go 1.24 and refuses go 1.26; CI's `go install` rebuilds it, which is what was run here. |
| Parity gate | `bash scripts/check-parity-matrix.sh` | rc 0 |
| OpenAPI | `python3 scripts/check-openapi.py` | rc 0 (27 paths, 29 operations) |
| Live PostgreSQL 16 | `PGSI_TEST_DSN=... go test ./internal/collector/ -run TestReviewGapsOnPostgres -v` | pass, details below |

`go test ./...` skips `TestReviewGapsOnPostgres` when `PGSI_TEST_DSN` is unset, so CI without a server stays green.

## Live PostgreSQL

PostgreSQL 16 from the distro packages, not Docker and not kind. `policy-rc.d` blocked the package's own start; it was started with `pg_ctlcluster`. `max_prepared_transactions=10` and `wal_level=logical` were set so a prepared transaction and a logical slot could be created. `shared_preload_libraries` was empty, which is the stock setting and the case R3.16 is about.

```sh
sudo sed -i 's/^#max_prepared_transactions = 0/max_prepared_transactions = 10/' /etc/postgresql/16/main/postgresql.conf
sudo sed -i 's/^#wal_level = replica/wal_level = logical/' /etc/postgresql/16/main/postgresql.conf
sudo sed -i 's/peer$/trust/; s/scram-sha-256$/trust/; s/md5$/trust/' /etc/postgresql/16/main/pg_hba.conf
sudo pg_ctlcluster 16 main start
PGSI_TEST_DSN='postgres://postgres@127.0.0.1:5432/postgres?sslmode=disable' \
  go test ./internal/collector/ -count=1 -run TestReviewGapsOnPostgres -v
```

Observed on that run:

- **Sequences.** `orders_id_seq` (`AS integer`, `setval` to 2000000000 of max 2147483647) produced `sequence_near_max{sequencename="orders_id_seq",data_type="integer"} = 1`.
- **xmin holders.** With the production threshold lowered to 0 for the test (a brand-new transaction is only a few xids old; the 1 000 000 default is covered by `TestXminCollectHolders`):
  - `backend` — the held-open `txid_current()` transaction, age 2, `active postgres`
  - `prepared` — `PREPARE TRANSACTION 'pgsi_gap'`, age 1
  - `replication_slot` — inactive logical slot `pgsi_gap_logical`, `catalog_xmin` age 2
- **Setup.** Settings collector: `statements_setup{datname="postgres",state="not_preloaded"}`. Statements collector: no error, one sample `state=not_installed` (the view is missing and that round does not re-read the GUC; the settings sample is the specific one). `statement_timeout` of 5s was the value the test opener applied inside the read-only transaction.

## Not run here

- **A CloudNativePG replica.** This VM has no Docker and no kind cluster, so there is no `-ro` Service and no hot standby. Replica behaviour is the unit test `TestApplicableHonoursPrimaryScope`: a `ScopePrimary` collector is not paired with `instance_role=replica`, and a `ScopeAny` collector is. `hot_standby_feedback` is in the xmin SQL and in `TestXminCollectHolders`'s fake row; it was not produced by a real standby.
- **The web bundle.** No `web/` file changed, so `make test-web` was not required. The findings route is API-only; the Queries page still uses R3.1's presence flag and does not render these rows yet. `make lint` also runs the OpenAPI and cardinality checks and `go vet` on the whole module; the commands above are the pieces that were run, not a second copy of the Makefile target.

## How to split this for upstream

Four commits, each able to be its own PR onto `phase-1a-backend`:

1. `A1: collect per instance and skip primary-only stats on replicas` — R2.10, `Descriptor.Scope`.
2. `A1: detect int4 sequences nearing their type maximum` — R5.11.
3. `A1: name what is holding the xmin horizon` — R5.12.
4. `A1: classify a missing pg_stat_statements instead of erroring` — R3.16.
5. The findings route and this file sit on top of those four and should be the last PR, or folded into (2)–(4) if upstream wants each finding's HTTP row in the same PR as its collector.

R3.15 still owns patching `shared_preload_libraries`. These commits only detect and describe the gap. R7.6's recommendation object is not used; R7.5's finding clause still waits on R7.1.
