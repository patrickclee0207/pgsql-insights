# Open questions

| # | Question | Answer |
|---|---|---|
| Q1 | Product name and binary name — `pgsql-insights` / `pgsi`? | **Resolved.** Repo is `pgsql-insights`; binary and metric prefix are `pgsi`. Recorded as D3 in `IMPLEMENTATION.md`. |
| Q2 | Ship the SPA embedded, or also as a standalone static bundle for CDN hosting? | Embedded only in v1 (R8.6); `--serve-ui=false` covers API-only. |
| Q3 | Do we need `kubectl pgsi` as a plugin surface, mirroring `kubectl cnpg`? | Post-0.1. The API is the contract; a plugin is a thin client over it. |
| Q4 | Multi-user auth (per-user) vs. one shared token? | Shared token in v1 (R8.8); per-user via OIDC post-0.1. **Consequence:** R10.6's saved views are shared/cluster-scoped until OIDC lands. |
| Q5 | Should the store be Postgres-backed by default on CNPG clusters (dogfooding)? | No — SQLite default keeps the install dependency-free; Postgres-backed is the documented scale-up path (R11.15). |
| Q6 | Is Apache-2.0 correct, and does the org exist for `ghcr.io/<org>/`? | **Settled 2026-11-30 by `e13d120`**: Apache-2.0 (R15.1), and the org is `syst-m`, so the image is `ghcr.io/syst-m/pgsql-insights` -- `.github/workflows/ci.yml:27` and `.github/workflows/release.yml:45` both carry it. The "still unresolved / Phase 0 blocker (A4-M9)" wording this cell carried was superseded by `2fbe806` (`A3's S224`, §5-D1 closed); `docs/implementation/deviations.md:9` holds the closure and this row never moved with it (`A3's S301`). |

---

