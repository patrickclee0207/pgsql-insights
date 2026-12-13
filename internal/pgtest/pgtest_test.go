//go:build integration

// pgtest_test.go is the half of this package that answers S242's second point.
//
// docs/reviews/finding-index.md:362's S242 says of A1's tagged file: "with the tag
// set and no env vars both tests iterate zero times and PASS (`grep -c t.Skip` on
// the file prints 0)". A test that loops over an empty set and returns is not a
// passing test, it is an unrun one reported as passing, and the finding's fix is
// the form this file uses: the tests that need a live server call a helper that
// t.Skip()s with a reason naming the command that would provide one. `go test
// -tags integration ./...` on a machine with no Docker then reports one PASS and
// one SKIP for this package, and the skip line itself says why — which is the
// distinguishability S242 asks for, since a skip is counted separately from a pass
// by `go test -v` and by the `-json` output ci.yml parses.
//
// The pure tests (EnvPrefix, Env, SetEnv, Start's major gate, Stop's
// no-container case) run in both worlds: they assert the contract the harness
// offers and need no container to do it, so a machine without Docker still gets
// real coverage of the harness's own logic rather than only a skip.
package pgtest_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/syst-m/pgsql-insights/internal/pgtest"
)

// startTimeout bounds the container startup. It is generous because the first run
// on a machine pulls two ~150MB images and the pull, not Postgres's boot, is what
// takes minutes; a tight timeout turns a cold cache into a failure that reads like
// a broken harness.
const startTimeout = 10 * time.Minute

// servers holds what TestMain started: the pair when the containers came up, and
// nil when they did not. Every test that needs a live server reads it through
// requireServers, which is what makes the no-servers case a skip rather than a
// silent pass.
var servers []pgtest.Server

func TestMain(m *testing.M) {
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()

	started, err := pgtest.StartBoth(ctx)
	if err != nil {
		// The harness is unavailable, not broken: StartBoth's error says which image
		// it could not start, and that is the diagnostic a reader needs to decide
		// whether to fix the Docker daemon or accept the skips. m.Run() still runs
		// the pure tests, so a machine without Docker gets the package's logic
		// covered and the rest skipped rather than the whole package failing.
		fmt.Fprintf(os.Stderr, "pgtest: TestMain: no servers started: %v\n", err)
		os.Exit(m.Run())
	}

	for _, s := range started {
		if err := s.SetEnv(); err != nil {
			_ = pgtest.StopAll(ctx, started)
			fmt.Fprintf(os.Stderr, "pgtest: TestMain: %v\n", err)
			os.Exit(1)
		}
	}
	servers = started

	code := m.Run()

	if err := pgtest.StopAll(ctx, servers); err != nil {
		// A failing teardown is printed, not turned into a non-zero exit: the tests
		// already reported their own verdict, and a leaked container that fails the
		// run would be attributed to the tests that passed.
		fmt.Fprintf(os.Stderr, "pgtest: TestMain: teardown: %v\n", err)
	}
	os.Exit(code)
}

// requireServers is S242's fix in one function: a test that cannot run because the
// environment has no Postgres says so and skips, instead of looping over nothing
// and passing.
func requireServers(t *testing.T) []pgtest.Server {
	t.Helper()
	if len(servers) == 0 {
		t.Skip("pgtest: no Postgres servers in this environment (TestMain could not start containers and no PGI_PG*_* vars were set); run `make test-integration` to get them")
	}
	return servers
}

// TestMajors pins the pair to the one requirements.md:306 names. It reads as a
// restatement of the var, and it is written anyway for the reason every such
// assertion exists: the day someone adds 18 to the var, this test is the thing that
// makes them say why in a diff instead of silently changing what "the two majors"
// means.
func TestMajors(t *testing.T) {
	want := []int{16, 17}
	if len(pgtest.Majors) != len(want) {
		t.Fatalf("Majors = %v, want %v", pgtest.Majors, want)
	}
	for i, want := range want {
		if pgtest.Majors[i] != want {
			t.Errorf("Majors[%d] = %d, want %d", i, pgtest.Majors[i], want)
		}
	}
}

// TestEnvPrefix pins the env-var spelling to the one
// internal/collector/integration_test.go:100 builds with
// `fmt.Sprintf("PGI_PG%d", major)`. The expected values here are literals, not a
// call to EnvPrefix, so the test compares two independent spellings of the name
// rather than a function against itself: change either side and this fails.
func TestEnvPrefix(t *testing.T) {
	for _, tc := range []struct {
		major int
		want  string
	}{
		{16, "PGI_PG16"},
		{17, "PGI_PG17"},
	} {
		if got := pgtest.EnvPrefix(tc.major); got != tc.want {
			t.Errorf("EnvPrefix(%d) = %q, want %q", tc.major, got, tc.want)
		}
	}
}

// TestServerEnv pins the five variable names one server publishes. The list is
// written out per major rather than derived from Env(), for the same reason
// TestEnvPrefix hardcodes its strings: the collector's helper reads exactly these
// five names, and a test that built the expectation from the same function that
// builds the answer could not detect a rename on either side.
func TestServerEnv(t *testing.T) {
	for _, major := range pgtest.Majors {
		s := pgtest.Server{
			Major:    major,
			Host:     "127.0.0.1",
			Port:     "55432",
			User:     "pgsi",
			Password: "pgsi-integration",
			SSLMode:  "disable",
		}
		p := fmt.Sprintf("PGI_PG%d", major)
		want := map[string]string{
			p + "_HOST":     "127.0.0.1",
			p + "_PORT":     "55432",
			p + "_USER":     "pgsi",
			p + "_PASSWORD": "pgsi-integration",
			p + "_SSLMODE":  "disable",
		}

		got := s.Env()
		if len(got) != len(want) {
			t.Errorf("pg%d Env() returned %d keys, want %d: %v", major, len(got), len(want), got)
		}
		for k, want := range want {
			if got[k] != want {
				t.Errorf("pg%d Env()[%s] = %q, want %q", major, k, got[k], want)
			}
		}
	}
}

// withServerEnv exports s's variables for one test and puts the environment back
// afterwards. "Back" is LookupEnv-and-restore, not Unsetenv, and the difference is a
// bug this file shipped with: TestSetEnv's first version unregistered its variables
// by deleting them, which deleted the values TestMain had exported for the real
// servers, so the last test in the file read an empty PGI_PG16_HOST and failed on a
// machine with Docker and passed on one without it. A test that mutates
// process-global state has to restore the state it found, including "it was set to
// something else before me".
func withServerEnv(t *testing.T, s pgtest.Server) map[string]string {
	t.Helper()
	env := s.Env()

	prev := make(map[string]string, len(env))
	had := make(map[string]bool, len(env))
	for k := range env {
		prev[k], had[k] = os.LookupEnv(k)
	}
	t.Cleanup(func() {
		for k, v := range prev {
			if had[k] {
				_ = os.Setenv(k, v)
			} else {
				_ = os.Unsetenv(k)
			}
		}
	})

	if err := s.SetEnv(); err != nil {
		t.Fatalf("SetEnv: %v", err)
	}
	return env
}

// TestSetEnv checks the export step itself: after SetEnv, every one of the five
// names is readable from the process environment with the value the Server carries.
// The Server is built by hand so this needs no container.
func TestSetEnv(t *testing.T) {
	s := pgtest.Server{
		Major:    16,
		Host:     "10.0.0.1",
		Port:     "5432",
		User:     "pgsi",
		Password: "pgsi-integration",
		SSLMode:  "disable",
	}
	for k, want := range withServerEnv(t, s) {
		if got := os.Getenv(k); got != want {
			t.Errorf("os.Getenv(%s) = %q, want %q", k, got, want)
		}
	}
}

// TestSetEnvDerivesNamesFromMajor checks the export for a major outside the pair.
// It is not a repeat of TestSetEnv: that one's Server has Major 16, so it would
// still pass if Env() hardcoded the two prefixes it knows instead of deriving them
// from the field. A major of 0 has no hardcoded spelling anywhere, so the five
// names that come back can only have come from Major — which is the property the
// two-file contract depends on.
//
// Start rejects 0 with an error; SetEnv has no reason to, and the asymmetry is
// deliberate: the gate belongs where a container is about to be started, not in the
// string-building half. os.Setenv's own error branch (an empty or invalid name) is
// unreachable through Env() for any Major, so this test does not claim to cover it —
// Stop's no-container case is the error path that is reachable.
func TestSetEnvDerivesNamesFromMajor(t *testing.T) {
	s := pgtest.Server{Major: 0, Host: "h", Port: "1", User: "u", Password: "p", SSLMode: "disable"}
	env := withServerEnv(t, s)
	if len(env) != 5 {
		t.Fatalf("Env() for major 0 returned %d keys, want 5: %v", len(env), env)
	}
	if _, ok := env["PGI_PG0_HOST"]; !ok {
		t.Fatalf("Env() for major 0 has no PGI_PG0_HOST key: %v", env)
	}
	for k, want := range env {
		if got := os.Getenv(k); got != want {
			t.Errorf("os.Getenv(%s) = %q, want %q", k, got, want)
		}
	}
}

// TestStartRejectsUnknownMajor covers Start's gate without Docker: a major outside
// the pair the requirement names must be refused before any container call, so the
// error is about the argument rather than about the daemon.
func TestStartRejectsUnknownMajor(t *testing.T) {
	for _, major := range []int{0, 12, 15, 18, 99} {
		got, err := pgtest.Start(context.Background(), major)
		if err == nil {
			t.Errorf("Start(%d) err = nil, want a refusal", major)
			continue
		}
		if got.Major != 0 {
			t.Errorf("Start(%d) returned Server{Major:%d} alongside an error, want the zero value", major, got.Major)
		}
	}
}

// TestStopWithoutContainer is the other no-Docker path: a Server that never came
// from Start has no container to terminate, and Stop must say so instead of
// nil-punning into a panic or reporting success for a container it never had.
func TestStopWithoutContainer(t *testing.T) {
	err := pgtest.Server{Major: 16}.Stop(context.Background())
	if err == nil {
		t.Fatal("Stop on a container-less Server = nil, want an error")
	}
}

// TestStopAllEmptyIsNil pins StopAll's behaviour on an empty set: nothing to
// terminate, nothing to report. StartBoth relies on this — its failure path calls
// StopAll with the partial list, which is empty when the first start fails.
func TestStopAllEmptyIsNil(t *testing.T) {
	if err := pgtest.StopAll(context.Background(), nil); err != nil {
		t.Fatalf("StopAll(nil) = %v, want nil", err)
	}
}

// TestServersPublishEveryMajor is the test that needs the containers: it asserts
// that for each major the harness claims, the five variables are present and
// non-empty in the environment. On a machine with containers it is a real check
// that StartBoth's SetEnv ran; without them it skips with the reason S242 asks for.
func TestServersPublishEveryMajor(t *testing.T) {
	got := requireServers(t)

	if len(got) != len(pgtest.Majors) {
		t.Fatalf("TestMain started %d servers, Majors names %d", len(got), len(pgtest.Majors))
	}
	for _, s := range got {
		for k, v := range s.Env() {
			if v == "" {
				t.Errorf("pg%d: %s is empty", s.Major, k)
			}
			if env := os.Getenv(k); env != v {
				t.Errorf("pg%d: os.Getenv(%s) = %q, want %q", s.Major, k, env, v)
			}
		}
	}
}
