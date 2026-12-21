//go:build integration

// pgtest.go is R16.2's artifact (1) — the harness — and it is the file that makes
// go.mod require testcontainers.
//
// requirements.md:306 offers two shapes, "testcontainers or a kind-hosted CNPG",
// and docs/implementation/phases/phase-2.md:189 records the choice as still
// unmade: "(1) The harness — owed. ... go.mod requires neither, so the file names
// its servers by environment variables ... instead of starting them". A1's own
// header says the same from the other side — internal/collector/integration_test.go:27-29
// is "requirements.md:306 offers \"testcontainers or a kind-hosted CNPG\" and
// go.mod requires neither; taking the dependency is a go.mod edit, and go.mod is
// not this change's pathspec". This file takes the dependency, and the phase-2
// row's (1) is what it closes.
//
// # Why testcontainers and not the kind-hosted CNPG
//
// The second option needs a cluster. The reference environment has one (k3s
// v1.37.2, the same cluster R1.1's watch reads and R13.10's chart deploys into),
// and reaching a CNPG instance from a test binary means a `kubectl port-forward`
// per instance plus a kubeconfig on the machine running the tests — which is not
// a laptop, and in CI is not a GitHub runner. The first option needs a Docker
// daemon, which every GitHub runner has and which the repo already depends on for
// nothing else. Between "needs a cluster and a kubeconfig" and "needs a Docker
// daemon", the second is the one that can run in the job that runs the tests, so
// it is the one chosen. A1's header anticipated exactly this reading: "a
// testcontainers Postgres reports a mapped host and port; a kind-hosted CNPG
// yields one through `kubectl port-forward`" (internal/collector/integration_test.go:30-31)
// — both harnesses produce the same two strings, which is why the contract below
// is a host and a port rather than a driver-specific handle.
//
// # The contract with the tests it feeds
//
// The harness does not hand a server to a test; it puts one in the environment.
// internal/collector/integration_test.go:99-104 reads `PGI_PG16_HOST` and its
// `PGI_PG17_HOST` sibling (built with `fmt.Sprintf("PGI_PG%d", major)`) and their
// `_PORT`, `_USER`, `_PASSWORD`, `_SSLMODE` siblings, and A1's header says that
// spelling "works under either harness once one exists". Env is the seam A1 chose,
// so this file writes exactly those names through EnvPrefix/Env rather than
// inventing a second spelling the tests would have to learn. The prefix is a
// function so the two files cannot drift: A1's builds it inline, this one builds
// it here, and pgtest_test.go asserts the two agree for both majors.
//
// The user is `pgsi`, never `postgres`. R12.4 forbids connecting as the superuser
// and internal/collector/conn.go:341-342 implements the ban — `isSuperuser`
// returns true for any case-folded `postgres` — so a container left at its default
// account hands the test a credential the code under test refuses. A1's header
// names the requirement on the harness: "The harness must name an application role
// (CNPG's <cluster>user, or the POSTGRES_USER of a container started for this
// purpose)" (internal/collector/integration_test.go:92-93). Setting
// POSTGRES_USER=pgsi is the container-side half of that sentence.
//
// # Why the file is tagged, and why that is what keeps the dependency
//
// `//go:build integration` is the tag the phase-2 row credits to A1's file as
// artifact (2) — "the first tracked `.go` file in the repo to do so". The tag has
// a consequence for go.mod that is worth stating because it is the reason this
// file has to exist as a file: `go mod tidy` drops a requirement nothing imports,
// and `make tidy-check` (Makefile:208, ci.yml:39) fails the commit that lets it.
// A requirement added to go.mod without an importer that tidy can see is therefore
// not a harness, it is a revert waiting to happen. This file is that importer.
//
// The same tag is why the package holds two files. pgtest.go is the library and
// carries no test; pgtest_test.go is the TestMain that starts the pair and the
// tests that assert the contract, so that importing the harness from a test binary
// (which is the only thing that ever imports it) does not drag a container start
// into a package with no tests of its own.
package pgtest

import (
	"context"
	"fmt"
	"os"
	"strconv"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// Majors is the pair the requirement names: "on PG 16 and PG 17, the two majors in
// the reference environment" (requirements.md:306). It is a var rather than a
// literal inside each caller because it is the one list both this package's tests
// and — through the env-var names it generates — the collector's tests read from.
var Majors = []int{16, 17}

// pgPort is the port every Postgres listens on inside its container. It is not
// configurable: the mapped host port is what varies, and that is what MappedPort
// reports.
const pgPort = "5432/tcp"

// appRole is POSTGRES_USER, and the reason it is not the image's default is
// R12.4's superuser ban — see the header. The same string is POSTGRES_DB, which is
// what the image creates for a custom user, and what pg_isready probes below.
const appRole = "pgsi"

// appPassword is the container's password. It is a constant rather than a secret:
// the container exists for one test run, the credential never leaves the machine,
// and A1's test reads it back out of the environment rather than out of a
// SecretRef, so there is no second copy to keep in sync.
const appPassword = "pgsi-integration"

// Server is one Postgres the harness started, in the shape the tagged tests read:
// a host, a port, and the credential that host answers with.
//
// It is a struct and not a DSN because the consumer's shape is five environment
// variables, not one string: internal/collector/integration_test.go:131-136 fills
// a collector.ConnConfig from PGI_*_USER/_PASSWORD/_SSLMODE and builds the DSN
// through pgxopener, and a harness that returned only a DSN would force the test to
// parse one string back into three fields to feed the code that builds that string.
type Server struct {
	Major    int
	Host     string
	Port     string
	User     string
	Password string
	SSLMode  string

	// c is the container behind the endpoint. It is kept so Stop can terminate
	// exactly the container this Server came from, and it is unexported because a
	// caller that starts using it directly has stopped using the harness and
	// started using testcontainers.
	c testcontainers.Container
}

// EnvPrefix returns the environment-variable prefix for one major: 16 →
// "PGI_PG16", so the host variable is "PGI_PG16_HOST".
//
// The spelling is not chosen here. internal/collector/integration_test.go:100
// builds it with `fmt.Sprintf("PGI_PG%d", major)` and reads its five variables off
// that prefix; this function is the same expression named, so the producer and the
// consumer of the names share one definition instead of two copies that can drift.
func EnvPrefix(major int) string {
	return "PGI_PG" + strconv.Itoa(major)
}

// Env returns the variables this Server fills, keyed by name. It returns the five
// variables the consumer reads and nothing else: the port, user, password and
// sslmode are the fields A1's helper reads alongside _HOST, and the major is not a
// variable because the prefix carries it.
func (s Server) Env() map[string]string {
	p := EnvPrefix(s.Major)
	return map[string]string{
		p + "_HOST":     s.Host,
		p + "_PORT":     s.Port,
		p + "_USER":     s.User,
		p + "_PASSWORD": s.Password,
		p + "_SSLMODE":  s.SSLMode,
	}
}

// SetEnv exports the server's five variables into the current process, which is
// what turns a container the harness started into a server the tagged tests can
// find.
//
// os.Setenv rather than a returned value is the point: the tests read the
// environment (that is the contract the header gives), and a TestMain that starts
// the containers must publish them before m.Run() starts the tests that read them.
func (s Server) SetEnv() error {
	for k, v := range s.Env() {
		if err := os.Setenv(k, v); err != nil {
			return fmt.Errorf("pgtest: set %s: %w", k, err)
		}
	}
	return nil
}

// Start brings up one Postgres of the given major and returns its endpoint.
//
// The image tag is the major alone (`postgres:16`), not a patch release, because
// the requirement is about majors: the version matrix in pgversion branches on
// `major`, and pinning a patch would test a point release the reference cluster is
// not on. The wait strategy is the pair a Postgres actually needs — the port
// listening *and* `pg_isready` answering — because a listening socket is not a
// ready database: postgres spends the first second of a container's life in
// initdb/boot, during which it accepts TCP and then closes it, which is the race
// the exec strategy exists to close.
func Start(ctx context.Context, major int) (Server, error) {
	if major != 16 && major != 17 {
		return Server{}, fmt.Errorf("pgtest: start: major %d is not one of the two the requirement names (%v)", major, Majors)
	}

	image := fmt.Sprintf("docker.io/library/postgres:%d", major)
	c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image: image,
			Env: map[string]string{
				"POSTGRES_USER":     appRole,
				"POSTGRES_PASSWORD": appPassword,
				"POSTGRES_DB":       appRole,
			},
			ExposedPorts: []string{pgPort},
			// The name carries the pid for a reason that only shows up when two test
			// binaries use the harness at once — which is what `go test -tags
			// integration ./...` does, since it runs the collector's and this package's
			// binaries in parallel and each calls StartBoth. A fixed name makes the
			// second call fail with Docker's "container name ... already in use", and
			// the failure looks like a broken harness rather than a collision; the first
			// run of this harness on a machine with Docker failed exactly that way and
			// skipped the collector's two integration tests. A pid suffix makes every
			// process's containers unique while still naming which binary a container
			// came from, which is what a fixed name was bought for.
			Name: fmt.Sprintf("pgsi-pgtest-pg%d-%d", major, os.Getpid()),
			WaitingFor: wait.ForAll(
				wait.ForListeningPort(pgPort),
				wait.ForExec([]string{"pg_isready", "--username", appRole, "--dbname", appRole}),
			),
		},
		Started: true,
	})
	if err != nil {
		return Server{}, fmt.Errorf("pgtest: start %s: %w", image, err)
	}

	host, err := c.Host(ctx)
	if err != nil {
		_ = c.Terminate(ctx)
		return Server{}, fmt.Errorf("pgtest: host of %s: %w", image, err)
	}
	port, err := c.MappedPort(ctx, pgPort)
	if err != nil {
		_ = c.Terminate(ctx)
		return Server{}, fmt.Errorf("pgtest: mapped port of %s: %w", image, err)
	}

	return Server{
		Major:    major,
		Host:     host,
		Port:     port.Port(),
		User:     appRole,
		Password: appPassword,
		// sslmode=disable is the container's actual state (the image ships ssl off
		// unless a cert is mounted) and the value the consumer's ConnConfig needs to
		// match it: pgx would otherwise attempt TLS, fail, and report a connection
		// error that describes the harness rather than the code under test.
		SSLMode: "disable",
		c:       c,
	}, nil
}

// StartBoth starts the pair the requirement asks for and returns them in Majors
// order. It terminates anything it started if a later start fails, so a run where
// PG 16 comes up and PG 17 does not leaves no container behind rather than leaking
// the first one.
func StartBoth(ctx context.Context) ([]Server, error) {
	out := make([]Server, 0, len(Majors))
	for _, major := range Majors {
		s, err := Start(ctx, major)
		if err != nil {
			_ = StopAll(ctx, out)
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// Stop terminates one server's container. The error is returned rather than
// swallowed because a TestMain that cannot tear down has left a container on the
// machine, which is a fact worth printing even when the test run itself passed.
func (s Server) Stop(ctx context.Context) error {
	if s.c == nil {
		return fmt.Errorf("pgtest: stop pg%d: no container (this Server came from the environment, not from Start)", s.Major)
	}
	if err := s.c.Terminate(ctx); err != nil {
		return fmt.Errorf("pgtest: terminate pg%d (%s): %w", s.Major, s.Host, err)
	}
	return nil
}

// StopAll terminates a set of servers, returning the first failure. It keeps going
// after one fails: a partial teardown that reports one leak and stops looking is
// worse than a full teardown that reports all of them.
func StopAll(ctx context.Context, servers []Server) error {
	var first error
	for _, s := range servers {
		if err := s.Stop(ctx); err != nil && first == nil {
			first = err
		}
	}
	return first
}
