//go:build integration

// integration_test.go is R16.2's second and third artifacts in one file: the
// `//go:build integration` tag that docs/implementation/phases/phase-2.md:189
// records no tracked .go file carries, and the tests that tag exists to carry.
//
// Why the tag is itself an artifact rather than a formality. The repo's test entry
// points run in-process — `go test ./... -count=1` in the Makefile and the
// `test` job at .github/workflows/ci.yml:138-139 — so a test that dials a
// Postgres cannot join them without every unit run growing a server start. Behind
// a build constraint it is compiled only when the invocation asks for it:
// `go build ./...` and `go test ./...` skip the file entirely, and
// `go test -tags integration ./internal/collector` selects it. That is also why
// this file is verified with `go vet -tags integration ./...` — without the tag
// the compiler never reads the file, so an untagged build cannot catch a typo in
// it and a green `go build ./...` says nothing about it.
//
// Why package collector_test and not collector. pgxopener.go:49 imports
// internal/collector, so an in-package test file cannot import pgxopener back: Go
// rejects it as a test import cycle. naming_catalogue_test.go:9 is this
// directory's existing external test package and its header gives the same reason
// for internal/api. The external package is also the honest vantage here: the test
// reaches the collectors through their exported constructors and reaches the
// server through another package's exported opener, which is the way cmd/pgsi does
// it (cmd/pgsi/main.go:1324-1333).
//
// What this file deliberately does not contain is artifact (1), the harness.
// requirements.md:306 offers "testcontainers or a kind-hosted CNPG" and go.mod
// requires neither; taking the dependency is a go.mod edit, and go.mod is not this
// change's pathspec. So the servers are named by environment variables rather
// than started by the test, which works under either harness once one exists (a
// testcontainers Postgres reports a mapped host and port; a kind-hosted CNPG
// yields one through `kubectl port-forward`), and which keeps the file inert —
// skipped, not failing — while no server is configured. Artifact (4), the
// Makefile/CI `integration` target, is the other half outside the pathspec:
// without it nothing invokes this file, and the row says so rather than implying
// the runner exists.
package collector_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"github.com/syst-m/pgsql-insights/internal/collector"
	"github.com/syst-m/pgsql-insights/internal/collector/pgversion"
	"github.com/syst-m/pgsql-insights/internal/collector/pgxopener"
)

// integrationTimeout is the context budget for one server's worth of queries.
//
// It is not R2.1's round timeout (a Descriptor field) and not R2.7's
// statement_timeout (which the opener applies inside the transaction —
// pgxopener.go:562 renders the default as `SET LOCAL statement_timeout TO 5000`).
// It is the test's own guard against a dial that hangs: a DSN naming a host that
// accepts TCP but never answers would otherwise stall the run until go test's own
// ten-minute default.
const integrationTimeout = 30 * time.Second

// integrationServer is one Postgres the environment names, in the two shapes the
// SQL half needs: a collector.Target for the address and a collector.ConnConfig
// for the credential.
type integrationServer struct {
	major   int
	tgt     collector.Target
	connCfg collector.ConnConfig
}

// integrationServers returns the servers the environment names, one per major.
//
// The variables are per-major rather than one shared DSN because the pair is the
// requirement: "on PG 16 and PG 17, the two majors in the reference environment"
// (requirements.md:306). A single DSN cannot say which major it is, and
// Target.PGMajor is the input the whole version matrix branches on, so the major
// has to be part of the input rather than inferred.
//
// PGI_PG16_HOST and PGI_PG17_HOST gate their majors: unset means that major is not
// reachable and the test skips it rather than failing it, so a harness with one of
// the two up still runs half the matrix. The remaining variables map one-to-one
// onto the fields the opener needs — PGI_*_PORT (default 5432) and
// PGI_*_USER/PGI_*_PASSWORD/PGI_*_SSLMODE into collector.ConnConfig — so the DSN
// under test is the one pgxopener.DSN builds rather than one the test parses and
// hands back to it.
//
// The user is required, not defaulted, because R12.4 forbids connecting as the
// superuser and conn.go:341 rejects the literal "postgres" — the default account
// of a stock container. The harness must name an application role (CNPG's
// <cluster>user, or the POSTGRES_USER of a container started for this purpose),
// and a missing variable is a configuration mistake the test reports instead of
// papering over with a credential the code refuses.
func integrationServers(t *testing.T) []integrationServer {
	t.Helper()

	var out []integrationServer
	for _, major := range []int{16, 17} {
		p := fmt.Sprintf("PGI_PG%d", major)
		host := os.Getenv(p + "_HOST")
		if host == "" {
			continue
		}
		port := os.Getenv(p + "_PORT")
		if port == "" {
			port = "5432"
		}
		user := os.Getenv(p + "_USER")
		if user == "" {
			t.Errorf("%s_USER is required when %s_HOST is set (R12.4 forbids connecting as the superuser, so a container's default `postgres` account is not a usable credential)", p, p)
			continue
		}

		tgt := collector.Target{
			Namespace: "pgsi-integration",
			Cluster:   fmt.Sprintf("pg%d", major),
			Pod:       fmt.Sprintf("pg%d-0", major),
			Role:      "primary",
			Address:   net.JoinHostPort(host, port),
			Source:    collector.SourceSQL,
			PGMajor:   major,
		}
		if !tgt.Valid() {
			t.Fatalf("%s: target %+v fails Target.Valid (R2.1: a target needs a cluster, a namespace and a known source)", p, tgt)
		}
		out = append(out, integrationServer{
			major: major,
			tgt:   tgt,
			connCfg: collector.ConnConfig{
				Username: user,
				Password: os.Getenv(p + "_PASSWORD"),
				SSLMode:  os.Getenv(p + "_SSLMODE"),
			},
		})
	}
	return out
}

// integrationSecrets is the pgxopener.Secrets the test opener is built with.
//
// Everything answers "no": Exists is false and both readers error. With
// ConnConfig.Secret empty and ConnConfig.Username set, R1.8's chain lands on its
// third level (conn.go:219), which names no secret; SSLModeFor therefore names no
// <cluster>-ca either, so pgxopener.go:513 returns a nil certificate without
// calling ReadCA. The stub exists because pgxopener.go:182-184 refuses a nil
// Secrets outright — "an opener that cannot read a credential cannot connect" —
// and this one has a credential that needs no reading.
type integrationSecrets struct{}

func (integrationSecrets) Exists(string, string) bool { return false }

func (integrationSecrets) Read(context.Context, string, string) (string, string, error) {
	return "", "", errors.New("integration_test: no secret to read (the credential is the configured one)")
}

func (integrationSecrets) ReadCA(context.Context, string, string) (string, error) {
	return "", errors.New("integration_test: no CA secret to read (the sslmode comes from the environment)")
}

// integrationOpener builds the production opener for one server.
//
// pgxopener.New, not NewWithOpen: New is the constructor cmd/pgsi uses, so the
// connection the test exercises is the real driver's pool and not a test seam.
func integrationOpener(t *testing.T, s integrationServer) *pgxopener.Opener {
	t.Helper()
	op, err := pgxopener.New(s.connCfg, integrationSecrets{})
	if err != nil {
		t.Fatalf("PG %d: pgxopener.New: %v", s.major, err)
	}
	return op
}

// installedExtensions asks one server which extensions it has, using the matrix's
// own pg_extension SQL.
//
// The query is not written here: pgversion.Query(pgversion.ViewExtension, major)
// is the same string the settings collector issues, so the probe is itself one of
// the queries R16.2 asks about rather than a helper that dodges the question.
func installedExtensions(t *testing.T, op *pgxopener.Opener, s integrationServer) map[string]bool {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), integrationTimeout)
	defer cancel()
	tx, err := op.Begin(ctx, s.tgt, collector.SQLConfig{})
	if err != nil {
		t.Fatalf("PG %d: begin read-only transaction: %v", s.major, err)
	}
	defer func() { _ = tx.Rollback() }()

	query, ok := pgversion.Query(pgversion.ViewExtension, s.major)
	if !ok {
		t.Fatalf("PG %d: pgversion.Query(pg_extension) returned no SQL", s.major)
	}
	rows, err := tx.Query(ctx, query)
	if err != nil {
		t.Fatalf("PG %d: query pg_extension: %v", s.major, err)
	}
	out := make(map[string]bool, len(rows))
	for _, r := range rows {
		out[r["extname"]] = true
	}
	return out
}

// extensionGated names the extension a matrix view belongs to, or "" for the views
// that are plain pg_catalog relations.
//
// Two of the matrix's views are pg_stat_statements's rather than pg_catalog's, and
// they exist only when the extension is installed. R16.2's SQL is the matrix's
// SQL, so a server without that extension cannot answer the question for those two
// views; the test reports the skip instead of failing a requirement the server,
// not the code, is missing.
func extensionGated(view pgversion.View) string {
	switch view {
	case pgversion.ViewStatStatements, pgversion.ViewStatStatementsInfo:
		return "pg_stat_statements"
	}
	return ""
}

// viewsThatMustReturnRows is the subset of the matrix whose queries cannot
// legitimately come back empty on a running server, and so the subset where
// R16.2's clause can be checked with a row count rather than only with an error.
//
// The four are chosen by construction: pg_database lists the connected database,
// pg_settings has hundreds of rows on any server, pg_stat_activity contains the
// backend running the query, and pg_stat_database has a row for the connected
// database. Every other view can be legitimately empty — pg_stat_replication on a
// standalone instance, pg_stat_statements on a server where nothing has run,
// pg_locks on a server holding no locks — so for those the test asserts the query
// executed and logs the count.
var viewsThatMustReturnRows = map[pgversion.View]bool{
	pgversion.ViewDatabase:     true,
	pgversion.ViewSettings:     true,
	pgversion.ViewStatActivity: true,
	pgversion.ViewStatDatabase: true,
}

// TestIntegrationSQLExecutes is R16.2's clause at its most literal: for each of
// the two majors the requirement names, every query string the version matrix
// produces for that major is run on a server of that major and must not error.
//
// This is the assertion no other test in the repo reaches. The fake-opener unit
// tests under internal/collector hand each collector a canned row set and assert
// the projection; R16.3's recorded fixtures do the same against captured JSON.
// Both test the Go around the SQL. A query string naming a column the server does
// not have — the failure mode a version matrix can produce, and the one R16.2
// exists to catch — passes every one of those and fails here, because the server
// is the only thing that can say whether a projection is real.
func TestIntegrationSQLExecutes(t *testing.T) {
	for _, s := range skipIfNoServers(t) {
		t.Run(fmt.Sprintf("pg%d", s.major), func(t *testing.T) {
			op := integrationOpener(t, s)
			installed := installedExtensions(t, op, s)

			ctx, cancel := context.WithTimeout(context.Background(), integrationTimeout)
			defer cancel()
			tx, err := op.Begin(ctx, s.tgt, collector.SQLConfig{})
			if err != nil {
				t.Fatalf("PG %d: begin read-only transaction: %v", s.major, err)
			}
			defer func() { _ = tx.Rollback() }()

			var executed, skipped int
			for _, view := range pgversion.Views(s.major) {
				query, ok := pgversion.Query(view, s.major)
				if !ok {
					t.Errorf("PG %d: pgversion.Query(%s) returned no SQL, though pgversion.Views(%d) listed it", s.major, view, s.major)
					continue
				}
				if ext := extensionGated(view); ext != "" && !installed[ext] {
					t.Logf("PG %d %s: skipped (extension %s not installed on this server)", s.major, view, ext)
					skipped++
					continue
				}
				rows, err := tx.Query(ctx, query)
				if err != nil {
					t.Errorf("R16.2: PG %d view %s: %v\nSQL: %s", s.major, view, err, query)
					continue
				}
				if viewsThatMustReturnRows[view] && len(rows) == 0 {
					t.Errorf("R16.2: PG %d view %s: executed and returned 0 rows, want >= 1\nSQL: %s", s.major, view, query)
				}
				executed++
			}
			t.Logf("PG %d: %d matrix queries executed, %d skipped", s.major, executed, skipped)
		})
	}
}

// integrationCollector is one entry of the table TestIntegrationCollectorsRun
// walks: a collector's §3.3 name, the extension its SQL needs (empty when it needs
// none), and a constructor so the table can hold nine different concrete types.
type integrationCollector struct {
	name  string
	needs string
	build func(opener collector.SQLOpener, cfg collector.SQLConfig) collector.Collector
}

// matrixSQLCollectors builds the nine matrix-backed SQL collectors on one opener.
//
// The set is nine of the ten builds at cmd/pgsi/main.go:1324-1333. The tenth,
// pooler-clients, is excluded and the reason is its query:
// pooler_clients.go:63's showClientsQuery is `SHOW CLIENTS`, which
// pooler_clients.go:47-49 documents as "a literal and not a Project() result" —
// pgbouncer's admin command, with no FROM clause and no column set, so it is not
// version-branched at all. R16.2 asks for "the SQL collectors … asserting the
// version-branched SQL actually executes"; running that query against a Postgres
// answers a question about pgbouncer on a server that is not pgbouncer. The row at
// docs/implementation/phases/phase-2.md:189 counts it among the ten, and this file
// covers the nine whose SQL the matrix branches and names the tenth's reason
// rather than dropping it silently.
//
// The statement collector is built without its plan sampler
// (statements.go:927's WithPlanSampler, which cmd/pgsi/main.go:1332 does add):
// statements.go:926 states that a collector built without one "captures no plans
// and issues no extra queries", so the round here is the SQL the requirement asks
// about and nothing else.
func matrixSQLCollectors(opener collector.SQLOpener) []integrationCollector {
	return []integrationCollector{
		{collector.CollectorActivity, "", func(o collector.SQLOpener, c collector.SQLConfig) collector.Collector {
			return collector.NewActivityCollector(o, c)
		}},
		{collector.CollectorBloat, "", func(o collector.SQLOpener, c collector.SQLConfig) collector.Collector {
			return collector.NewBloatCollector(o, c)
		}},
		{collector.CollectorDatabase, "", func(o collector.SQLOpener, c collector.SQLConfig) collector.Collector {
			return collector.NewDatabaseCollector(o, c)
		}},
		{collector.CollectorIO, "", func(o collector.SQLOpener, c collector.SQLConfig) collector.Collector {
			return collector.NewIOCollector(o, c)
		}},
		{collector.CollectorLocks, "", func(o collector.SQLOpener, c collector.SQLConfig) collector.Collector {
			return collector.NewLocksCollector(o, c)
		}},
		{collector.CollectorReplication, "", func(o collector.SQLOpener, c collector.SQLConfig) collector.Collector {
			return collector.NewReplicationCollector(o, c)
		}},
		{collector.CollectorSettings, "", func(o collector.SQLOpener, c collector.SQLConfig) collector.Collector {
			return collector.NewSettingsCollector(o, c)
		}},
		{collector.CollectorStatement, "pg_stat_statements", func(o collector.SQLOpener, c collector.SQLConfig) collector.Collector {
			return collector.NewStatementsCollector(o, c)
		}},
		{collector.CollectorWAL, "", func(o collector.SQLOpener, c collector.SQLConfig) collector.Collector {
			return collector.NewWALCollector(o, c)
		}},
	}
}

// TestIntegrationCollectorsRun is the row's "(3) The tests. One per SQL collector
// against each of the two majors" (docs/implementation/phases/phase-2.md:189):
// each collector is built the way cmd/pgsi builds it — on the production opener —
// and asked to run one round.
//
// The assertion is that Collect returns no error, plus the round's own accounting
// logged. RoundTrips > 0 is what makes "no error" mean something: a collector that
// built no SQL would return an empty Result and no error, and the count is the
// difference between "the SQL ran on a real server" and "there was no SQL to run".
func TestIntegrationCollectorsRun(t *testing.T) {
	for _, s := range skipIfNoServers(t) {
		t.Run(fmt.Sprintf("pg%d", s.major), func(t *testing.T) {
			op := integrationOpener(t, s)
			installed := installedExtensions(t, op, s)

			for _, ic := range matrixSQLCollectors(op) {
				if ic.needs != "" && !installed[ic.needs] {
					t.Logf("PG %d %s: skipped (extension %s not installed on this server)", s.major, ic.name, ic.needs)
					continue
				}
				ctx, cancel := context.WithTimeout(context.Background(), integrationTimeout)
				res, err := ic.build(op, collector.SQLConfig{}).Collect(ctx, s.tgt)
				cancel()
				if err != nil {
					t.Errorf("R16.2: PG %d collector %s: Collect: %v", s.major, ic.name, err)
					continue
				}
				if res.RoundTrips == 0 {
					t.Errorf("R16.2: PG %d collector %s: Collect returned no error with 0 round-trips, want > 0 (a round that issued no SQL does not prove the SQL executes)", s.major, ic.name)
				}
				t.Logf("PG %d %-10s round_trips=%d samples=%d", s.major, ic.name, res.RoundTrips, len(res.Samples))
			}
		})
	}
}
