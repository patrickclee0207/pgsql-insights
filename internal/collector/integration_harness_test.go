//go:build integration

// integration_harness_test.go is the seam between A1's tagged tests and A5's
// harness — R16.2's artifact (1) meeting its artifact (3).
//
// A1's file states the problem it cannot solve from inside its own pathspec
// (internal/collector/integration_test.go:27-29): "What this file deliberately does
// not contain is artifact (1), the harness. requirements.md:306 offers
// \"testcontainers or a kind-hosted CNPG\" and go.mod requires neither; taking the
// dependency is a go.mod edit, and go.mod is not this change's pathspec." The
// harness now exists at internal/pgtest, and this file is what connects it: a
// TestMain that starts the pair before any test runs and publishes their endpoints
// through the PGI_PG*_* variables integrationServers reads.
//
// # Why a TestMain rather than a change to the test bodies
//
// The alternative is a helper each test calls, and that is what S242
// (docs/reviews/finding-index.md:362) is about: a helper that returns a slice lets
// a run with no servers return an empty one, and `for _, s := range nil` iterates
// zero times and passes. A TestMain cannot be skipped — it runs before the first
// test and its own failure fails the package — so the "did we get servers" question
// gets answered once, in a place that cannot silently return nothing, and the
// result is visible in the package's output whether it is a start, a skip, or a
// failure.
//
// It is in a separate file rather than appended to A1's because the file A1 wrote
// is theirs and this one is A5's: the harness's owner adds the harness's wiring. The
// two files compile together under the same tag and the same package, so A1's
// integrationServers needs no change to find the servers.
//
// # The precedence rule
//
// An environment that already names a server wins over the harness. A1's header
// says the variable spelling "works under either harness once one exists"
// (internal/collector/integration_test.go:31-32), and the other half of R16.2's
// sentence is a kind-hosted CNPG reached through `kubectl port-forward` — a setup
// where the variables are exported by a script and starting a container anyway
// would test a Postgres nobody asked for. So: variables present → use them, start
// nothing; variables absent → start the pair; containers unavailable → run anyway
// and let the tests skip with pgtest's reason.
package collector_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/syst-m/pgsql-insights/internal/pgtest"
)

// harnessStartTimeout bounds container startup for the collector's test binary. It
// matches pgtest's own TestMain constant rather than inventing a second number: the
// work being bounded is the same — two image pulls and two Postgres boots.
const harnessStartTimeout = 10 * time.Minute

func TestMain(m *testing.M) {
	if envNamesServers() {
		// The environment already exports the variables the tests read, so it is
		// telling us where its Postgres is. Starting containers on top of that would
		// replace a configured server with an unconfigured one.
		fmt.Fprintln(os.Stderr, "collector: TestMain: PGI_PG*_* already set, using the environment's servers and starting none")
		os.Exit(m.Run())
	}

	ctx, cancel := context.WithTimeout(context.Background(), harnessStartTimeout)
	defer cancel()

	servers, err := pgtest.StartBoth(ctx)
	if err != nil {
		// No Docker, no servers. m.Run() still runs: the tests find no servers and
		// skip with a reason, which is the distinguishable outcome S242 asks for.
		// The package reports PASS-with-SKIP rather than a bare PASS, and the line
		// above says which image could not start and why.
		fmt.Fprintf(os.Stderr, "collector: TestMain: pgtest started no servers: %v\n", err)
		os.Exit(m.Run())
	}

	for _, s := range servers {
		if err := s.SetEnv(); err != nil {
			_ = pgtest.StopAll(ctx, servers)
			fmt.Fprintf(os.Stderr, "collector: TestMain: %v\n", err)
			os.Exit(1)
		}
	}
	fmt.Fprintf(os.Stderr, "collector: TestMain: pgtest started %d servers (%s)\n",
		len(servers), describe(servers))

	code := m.Run()

	if err := pgtest.StopAll(ctx, servers); err != nil {
		fmt.Fprintf(os.Stderr, "collector: TestMain: teardown: %v\n", err)
	}
	os.Exit(code)
}

// skipIfNoServers is S242's fix, and it is the only line of A1's two test bodies
// this change touches.
//
// docs/reviews/finding-index.md:362's complaint is exact: "with the tag set and no
// env vars both tests iterate zero times and PASS (`grep -c t.Skip` on the file
// prints 0)". `for _, s := range integrationServers(t)` over a nil slice runs the
// loop body zero times and reports success, so a run that tested nothing is
// indistinguishable from a run that tested everything. Wrapping the call — rather
// than editing each body to add an if/t.Skip — keeps the fix one line per test, so
// the two lines A1 wrote at :251 and :361 change only their callee, and the skip
// message exists once instead of twice.
//
// It returns the servers instead of taking them, so the call site stays a range
// expression: a test that skips has already answered the question the loop would
// have asked, and there is nothing left to iterate.
func skipIfNoServers(t *testing.T) []integrationServer {
	t.Helper()
	servers := integrationServers(t)
	if len(servers) == 0 {
		t.Skip("collector: no Postgres servers in this environment (PGI_PG*_* unset and the pgtest harness started none); run `make test-integration` — an empty set means nothing was tested, not that the SQL is fine")
	}
	return servers
}

// envNamesServers reports whether the environment already exports at least one
// server. It checks presence, not completeness: A1's integrationServers tolerates a
// single-major environment (it `continue`s past a major with no _HOST, at
// internal/collector/integration_test.go:102-104), so a one-server environment is a
// valid answer and must not be overridden by a container start.
func envNamesServers() bool {
	for _, major := range pgtest.Majors {
		if os.Getenv(pgtest.EnvPrefix(major)+"_HOST") != "" {
			return true
		}
	}
	return false
}

// describe renders the started servers for the TestMain log line, so the output of
// an integration run names the endpoints the tests actually dialed rather than
// asserting that "servers were started" without saying which.
func describe(servers []pgtest.Server) string {
	out := ""
	for i, s := range servers {
		if i > 0 {
			out += ", "
		}
		out += fmt.Sprintf("pg%d@%s:%s", s.Major, s.Host, s.Port)
	}
	return out
}
