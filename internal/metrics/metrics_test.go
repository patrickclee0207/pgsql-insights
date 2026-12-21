package metrics_test

// Tests for the R9.8 hub. The package's job is composition, so most of what is
// pinned here is about what the hub does *not* emit: an empty family, a second
// copy of a line its source already renders, or a family in an order R9.8 does
// not list.
//
// internal/api/server_test.go keeps TestBuildInfoMetricMatchesHandler, which
// compares the /metrics response to BuildInfo from the handler side. This file
// is the package side: the family's own bytes, the nil sources, and the
// composition order.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/syst-m/pgsql-insights/internal/collector"
	"github.com/syst-m/pgsql-insights/internal/collector/pgversion"
	"github.com/syst-m/pgsql-insights/internal/metrics"
	"github.com/syst-m/pgsql-insights/internal/store"
	"github.com/syst-m/pgsql-insights/internal/version"
)

// The interface's whole risk is drift: metrics declares a method signature and
// the real provider is A5's store method, in a package the hub cannot import.
// An external test package can, so this is the compile-time proof that the
// declared shape and the provided one are still the same signature — if
// internal/store/perquery.go:278 changes, this line stops compiling rather than
// silently leaving the hub with a family nothing satisfies.
var _ metrics.PerQueryFamily = (*store.Store)(nil)

// withVersion sets the two ldvars the way the test binary's defaults do not:
// every test here needs a known pair, and R11.3's acceptance is that the metric
// carries exactly the values the linker set.
func withVersion(t *testing.T, v, c string) {
	t.Helper()
	prevV, prevC := version.Version, version.Commit
	version.Version, version.Commit = v, c
	t.Cleanup(func() { version.Version, version.Commit = prevV, prevC })
}

// TestBuildInfoRendersTheMovedFamily pins the byte-for-byte body of
// pgsi_build_info: the three lines internal/api/server.go used to return, now
// from this package. An exact-equality assertion rather than three Contains
// calls, because the family's whole contract is its exact exposition — a second
// HELP line, a reordered label, or a missing trailing newline all parse as
// different output, and the api handler test compares this string against a
// response body with ==.
func TestBuildInfoRendersTheMovedFamily(t *testing.T) {
	withVersion(t, "9.9.9-test", "deadbee")

	const want = "# HELP pgsi_build_info Build metadata of the running pgsi binary.\n" +
		"# TYPE pgsi_build_info gauge\n" +
		"pgsi_build_info{version=\"9.9.9-test\",commit=\"deadbee\"} 1\n"

	if got := metrics.BuildInfo(); got != want {
		t.Fatalf("BuildInfo()\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestBuildInfoLabelSetIsR9_8sPair checks the label set rather than the values.
// R9.8 fixes this family as pgsi_build_info{version,commit}; R9.3's normative
// identity labels (namespace, cluster, pod, instance_role) belong to
// per-instance series, and a hub that added them here would create a second
// series per build and break every query written against the documented shape.
func TestBuildInfoLabelSetIsR9_8sPair(t *testing.T) {
	withVersion(t, "1.2.3", "abc123")

	body := metrics.BuildInfo()
	line, ok := strings.CutPrefix(strings.SplitN(body, "\n", 3)[2], "pgsi_build_info")
	if !ok {
		t.Fatalf("sample line is not pgsi_build_info: %q", body)
	}
	labels, _, ok := strings.Cut(line, " ")
	if !ok {
		t.Fatalf("sample line has no value: %q", line)
	}
	const want = `{version="1.2.3",commit="abc123"}`
	if labels != want {
		t.Errorf("labels = %s, want %s (R9.8's pair and nothing else)", labels, want)
	}
}

// TestBuildInfoReadsTheLdvarsAtRenderTime pins the reason BuildInfo is a
// function and not a package-level string: R11.3's acceptance is that the
// metric, the /api/v1/version body and the OCI label agree, and a value cached
// at init could drift from the endpoint the moment either is set later.
func TestBuildInfoReadsTheLdvarsAtRenderTime(t *testing.T) {
	withVersion(t, "0.0.1", "aaaaaaa")
	first := metrics.BuildInfo()

	version.Version, version.Commit = "0.0.2", "bbbbbbb"
	second := metrics.BuildInfo()

	if first == second {
		t.Fatalf("render did not change after the ldvars did:\n%s", second)
	}
	if !strings.Contains(second, `version="0.0.2"`) || !strings.Contains(second, `commit="bbbbbbb"`) {
		t.Errorf("render does not carry the new pair:\n%s", second)
	}
}

// TestBuildInfoWithPrefix is R9.2's half of the build family: the metric's name
// is prefix + "build_info", so a configured prefix renames it in lockstep with
// every family it sits next to in the exposition, and the two spellings of the
// default — BuildInfo() and BuildInfoWithPrefix("") — are one contract rather
// than two strings that happen to agree. The third assertion names the constant
// instead of restating "pgsi_", for the reason
// TestHubPerQueryFamilyGetsR9_5sDefaults gives for topN: a literal here would be
// a second copy of the default it is checking.
func TestBuildInfoWithPrefix(t *testing.T) {
	withVersion(t, "9.9.9-test", "deadbee")

	const want = "# HELP acme_build_info Build metadata of the running pgsi binary.\n" +
		"# TYPE acme_build_info gauge\n" +
		"acme_build_info{version=\"9.9.9-test\",commit=\"deadbee\"} 1\n"
	if got := metrics.BuildInfoWithPrefix("acme_"); got != want {
		t.Errorf("BuildInfoWithPrefix(\"acme_\")\ngot:\n%s\nwant:\n%s", got, want)
	}
	if got := metrics.BuildInfoWithPrefix(""); got != metrics.BuildInfo() {
		t.Errorf("BuildInfoWithPrefix(\"\")\ngot:\n%s\nwant:\n%s", got, metrics.BuildInfo())
	}
	if got := metrics.BuildInfoWithPrefix(collector.DefaultPrefix); got != metrics.BuildInfo() {
		t.Errorf("BuildInfoWithPrefix(collector.DefaultPrefix)\ngot:\n%s\nwant:\n%s",
			got, metrics.BuildInfo())
	}
}

// TestHubOnEmptySourcesRendersBuildInfoOnly is the composition rule for a
// server that has collected nothing: the two empty sources contribute no bytes,
// so the exposition is exactly the build family. This is the invariant
// internal/api's TestBuildInfoMetricMatchesHandler relies on, and the reason
// neither source's nil branch needed special-casing in the hub.
func TestHubOnEmptySourcesRendersBuildInfoOnly(t *testing.T) {
	withVersion(t, "9.9.9-test", "deadbee")

	want := metrics.BuildInfo()
	if got := metrics.New(nil, nil).Render(); got != want {
		t.Errorf("New(nil, nil).Render()\ngot:\n%s\nwant:\n%s", got, want)
	}

	// The nil hub is the same case reached a different way: no sources at all.
	var zero *metrics.Hub
	if got := zero.Render(); got != want {
		t.Errorf("(*Hub)(nil).Render()\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestHubPrefixAccessors pins the four ways a hub can have an R9.2 prefix and
// the one expression that answers for all of them: WithPrefix's value when one
// was set, collector.DefaultPrefix otherwise — including for the two ways of
// having no configuration at all, a hub built by New alone and a `var h *Hub`.
// That single resolution is what lets RenderContext pass one value to the seven
// argument-taking renders instead of seven sites each deciding what "" means.
func TestHubPrefixAccessors(t *testing.T) {
	if got := metrics.New(nil, nil).Prefix(); got != collector.DefaultPrefix {
		t.Errorf("New(nil, nil).Prefix() = %q, want collector.DefaultPrefix", got)
	}
	if got := metrics.New(nil, nil, metrics.WithPrefix("acme_")).Prefix(); got != "acme_" {
		t.Errorf("New(nil, nil, WithPrefix(\"acme_\")).Prefix() = %q, want \"acme_\"", got)
	}
	// An explicit empty value answers the same as no option at all, and it is
	// resolved in Prefix() rather than in the option, so the two cannot drift
	// apart into two different defaults.
	if got := metrics.New(nil, nil, metrics.WithPrefix("")).Prefix(); got != collector.DefaultPrefix {
		t.Errorf("New(nil, nil, WithPrefix(\"\")).Prefix() = %q, want collector.DefaultPrefix", got)
	}
	var zero *metrics.Hub
	if got := zero.Prefix(); got != collector.DefaultPrefix {
		t.Errorf("(*Hub)(nil).Prefix() = %q, want collector.DefaultPrefix", got)
	}
}

// TestHubComposesFamiliesInR9_8Order is the hub's actual job: every available
// family present, once each, in the order R9.8 lists them. Duplicated HELP
// lines are the failure mode this checks for as much as a missing one —
// promtool reports a repeated HELP/TYPE pair as a duplicate, which is why
// collector.Stats renders one pair per family with every collector underneath
// and why the hub concatenates rather than looping.
func TestHubComposesFamiliesInR9_8Order(t *testing.T) {
	withVersion(t, "9.9.9-test", "deadbee")

	stats := collector.NewStats()
	stats.ObserveDuration("database", 0.012)
	stats.IncError("settings", "pg", "db")

	up := collector.NewUpTracker()
	up.Track([]collector.Target{{
		Namespace: "db",
		Cluster:   "pg",
		Pod:       "pg-1",
		Role:      "primary",
		Address:   "10.0.0.1:5432",
		Source:    collector.SourceSQL,
		PGMajor:   16,
	}})

	body := metrics.New(stats, up).Render()

	order := []string{
		"# HELP pgsi_build_info ",
		"# HELP pgsi_collector_duration_seconds ",
		"# HELP pgsi_collector_errors_total ",
		"# HELP pgsi_up ",
	}
	prev := -1
	for _, help := range order {
		n := strings.Count(body, help)
		if n != 1 {
			t.Errorf("%q appears %d times, want 1\nbody:\n%s", help, n, body)
		}
		i := strings.Index(body, help)
		if i < prev {
			t.Errorf("%q is out of R9.8's order\nbody:\n%s", help, body)
		}
		prev = i
	}

	for _, sample := range []string{
		`pgsi_build_info{version="9.9.9-test",commit="deadbee"} 1`,
		"pgsi_collector_errors_total{cluster=\"pg\",collector=\"settings\",namespace=\"db\"} 1",
		`pgsi_up{cluster="pg",instance_role="primary",namespace="db",pod="pg-1"} 0`,
	} {
		if !strings.Contains(body, sample) {
			t.Errorf("body missing %q\nbody:\n%s", sample, body)
		}
	}
}

// TestWithPrefixRenamesEveryRenderedFamily is R9.2's "prefix all exported
// metrics" read from the configured side: with the prefix set to acme_ and every
// source that can take one given it, the exposition contains no pgsi_ string at
// all. The check is the negation plus the set rather than a per-family byte
// comparison — the failure mode is one family left at the default while its
// neighbours moved, and `!Contains("pgsi_")` catches that wherever it appears,
// including in a sample line a HELP-name loop would read past.
//
// collector.Stats is the one source the hub cannot restamp, because its prefix is
// a constructor argument (collector.NewStatsWithPrefix); the fixture builds it
// that way, which is exactly what a caller with R11.8's resolved value must do,
// and it is the reason New takes a *Stats rather than a rendered string.
func TestWithPrefixRenamesEveryRenderedFamily(t *testing.T) {
	withVersion(t, "9.9.9-test", "deadbee")

	const prefix = "acme_"

	stats := collector.NewStatsWithPrefix(prefix)
	stats.ObserveDuration("database", 0.012)

	up := collector.NewUpTracker()
	up.Track([]collector.Target{{
		Namespace: "db",
		Cluster:   "pg",
		Pod:       "pg-1",
		Role:      "primary",
		Address:   "10.0.0.1:5432",
		Source:    collector.SourceSQL,
		PGMajor:   16,
	}})

	reqs := metrics.NewHTTPRequests()
	reqs.Observe("GET", "/api/v1/clusters", 200, 0.03)

	body := metrics.New(stats, up,
		metrics.WithPrefix(prefix),
		metrics.WithHTTPRequests(reqs),
	).Render()

	if strings.Contains(body, collector.DefaultPrefix) {
		t.Errorf("a configured prefix left %q in the exposition\nbody:\n%s",
			collector.DefaultPrefix, body)
	}

	want := []string{
		"acme_build_info",
		"acme_collector_duration_seconds",
		"acme_up",
		"acme_http_request_duration_seconds",
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(body, "\n") {
		const help = "# HELP "
		if !strings.HasPrefix(line, help) {
			continue
		}
		name := strings.SplitN(line[len(help):], " ", 2)[0]
		seen[name] = true
		if !strings.HasPrefix(name, prefix) {
			t.Errorf("# HELP %q does not start with %q\nbody:\n%s", name, prefix, body)
		}
	}
	for _, name := range want {
		if !seen[name] {
			t.Errorf("missing # HELP %s\nbody:\n%s", name, body)
		}
	}
}

// TestHubOmitsAnAbsentFamilyWithoutOmittingItsNeighbour is the half of the
// "no empty families" rule that a single-source test cannot reach: a Stats with
// a duration but no errors renders the duration family and not the errors one,
// and the hub must not fill the gap. A hub that emitted a bare HELP/TYPE pair
// for the empty family is what `promtool check metrics` reports as the
// empty-family shape, and it is the reason each source decides its own absence.
func TestHubOmitsAnAbsentFamilyWithoutOmittingItsNeighbour(t *testing.T) {
	withVersion(t, "9.9.9-test", "deadbee")

	stats := collector.NewStats()
	stats.ObserveDuration("database", 0.012)

	body := metrics.New(stats, nil).Render()

	if !strings.Contains(body, "# HELP pgsi_collector_duration_seconds ") {
		t.Errorf("duration family missing, though a collector was observed\nbody:\n%s", body)
	}
	if !strings.Contains(body, "pgsi_collector_duration_seconds_count{collector=\"database\"} 1") {
		t.Errorf("duration series missing\nbody:\n%s", body)
	}
	if strings.Contains(body, "pgsi_collector_errors_total") {
		t.Errorf("errors family present though no error was counted\nbody:\n%s", body)
	}
	if strings.Contains(body, "pgsi_up{") {
		t.Errorf("pgsi_up present though the tracker is nil\nbody:\n%s", body)
	}
}

// stubPerQuery is a test double for the one store method the hub composes. It
// records its arguments so a test can pin what the hub passes, not just what it
// prints: topN and prefix are the hub's R9.5/R9.2 choices, and an error return
// is a policy decision rather than a string, so both need a fake to be
// observable.
type stubPerQuery struct {
	body string
	err  error

	gotCtx    context.Context
	gotTopN   int
	gotPrefix string
	calls     int
}

func (s *stubPerQuery) RenderPerQuery(ctx context.Context, topN int, prefix string) (string, error) {
	s.calls++
	s.gotCtx, s.gotTopN, s.gotPrefix = ctx, topN, prefix
	return s.body, s.err
}

// stubPerQueryBody is the stub's exposition body. The metric name is derived
// from collector.MetricName the way internal/store/perquery.go:305 derives every
// name in the real family, not typed here: the first version of this line said
// `pgsi_query_execution_time_total`, which is neither the table's name
// (naming.go:160: `pgsi_query_execution_time_seconds_total`) nor what the
// fallback spelling would produce, and a hand-typed name in a test double is a
// second copy of a contract with nothing checking it (R16.8).
var stubPerQueryBody = func() string {
	name := collector.DefaultPrefix + collector.MetricName(pgversion.ViewStatStatements, "total_exec_time")
	return "# HELP " + name + " Cumulative execution time of the statement (R9.5 per-query family).\n" +
		"# TYPE " + name + " counter\n" +
		name + `{cluster="pg",fingerprint="0a1b2c3d"} 1.25` + "\n"
}()

// TestHubPerQueryFamilyGetsR9_5sDefaults pins the two arguments the hub passes
// and where the family lands. topN is collector.DefaultTopN — R9.5's default of
// 50, whose single home is the constant in collector/statements.go, so the
// assertion here is against the constant and not the number 50 — and prefix is
// the hub's resolved R9.2 prefix, which for a hub with no WithPrefix option is
// collector.DefaultPrefix itself (asserted against the constant, not the string
// "pgsi_", for the same reason topN is asserted against its constant). The
// exact-equality form also
// pins placement: catalogue families come after the eight, so a hub that
// interleaved them would fail here.
func TestHubPerQueryFamilyGetsR9_5sDefaults(t *testing.T) {
	withVersion(t, "9.9.9-test", "deadbee")

	stub := &stubPerQuery{body: stubPerQueryBody}
	got := metrics.New(nil, nil, metrics.WithPerQuery(stub)).Render()

	if want := metrics.BuildInfo() + stubPerQueryBody; got != want {
		t.Errorf("New(nil, nil, WithPerQuery(stub)).Render()\ngot:\n%s\nwant:\n%s", got, want)
	}
	if stub.calls != 1 {
		t.Fatalf("family rendered %d times, want 1", stub.calls)
	}
	if stub.gotTopN != collector.DefaultTopN {
		t.Errorf("topN = %d, want collector.DefaultTopN", stub.gotTopN)
	}
	if stub.gotPrefix != collector.DefaultPrefix {
		t.Errorf("prefix = %q, want collector.DefaultPrefix", stub.gotPrefix)
	}
}

// TestHubRenderContextPlumbsItsContext is the reason Render exists in two forms:
// the per-query family reads the store, so the caller's context has to reach it.
// Render's own body is one line of delegation, and this is the line's test.
func TestHubRenderContextPlumbsItsContext(t *testing.T) {
	withVersion(t, "9.9.9-test", "deadbee")

	stub := &stubPerQuery{body: stubPerQueryBody}
	ctx := context.WithValue(context.Background(), ctxKey{}, "req")
	metrics.New(nil, nil, metrics.WithPerQuery(stub)).RenderContext(ctx)

	if stub.gotCtx != ctx {
		t.Errorf("RenderContext passed %v, want the caller's ctx", stub.gotCtx)
	}
	if got, want := metrics.New(nil, nil, metrics.WithPerQuery(stub)).Render(), ""; got == want {
		t.Error("Render() with no args rendered nothing")
	}
}

type ctxKey struct{}

// TestHubOmitsPerQueryFamilyWhenItErrors is the error policy Render documents:
// a family that fails contributes no bytes, and the rest of the exposition is
// unaffected. The assertion is exact equality with BuildInfo so a partial write
// (the body written before the error was known) fails the test — the hub must
// not emit half a family, which is the same reason a nil source emits nothing.
func TestHubOmitsPerQueryFamilyWhenItErrors(t *testing.T) {
	withVersion(t, "9.9.9-test", "deadbee")

	stub := &stubPerQuery{body: stubPerQueryBody, err: errors.New("database is closed")}
	got := metrics.New(nil, nil, metrics.WithPerQuery(stub)).Render()

	if want := metrics.BuildInfo(); got != want {
		t.Errorf("an errored family still wrote bytes\ngot:\n%s\nwant:\n%s", got, want)
	}
	if stub.calls != 1 {
		t.Errorf("family rendered %d times, want 1", stub.calls)
	}
}

// TestHubOmitsAnEmptyPerQueryFamily covers the third of the three states — the
// store is open but has no rows, so store returns ("", nil). R9.5's family is
// absent then, and the hub must not turn "" into a blank line between families.
func TestHubOmitsAnEmptyPerQueryFamily(t *testing.T) {
	withVersion(t, "9.9.9-test", "deadbee")

	got := metrics.New(nil, nil, metrics.WithPerQuery(&stubPerQuery{})).Render()
	if want := metrics.BuildInfo(); got != want {
		t.Errorf("empty family wrote bytes\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestHubRendersHTTPFamily is the half of R9.8's HTTP family that lives in the
// hub rather than in http.go: the option has to reach the exposition, and a nil
// *HTTPRequests has to contribute no bytes rather than an empty family. The
// family's own bytes are pinned by TestHTTPRenderExact, so this compares against
// the same value rather than re-checking them.
func TestHubRendersHTTPFamily(t *testing.T) {
	m := metrics.NewHTTPRequests()
	m.Observe("GET", "/api/v1/clusters", 200, 0.03)

	got := metrics.New(nil, nil, metrics.WithHTTPRequests(m)).Render()
	if want := metrics.BuildInfo() + m.Render(""); got != want {
		t.Errorf("hub with the HTTP option =\n%s\nwant\n%s", got, want)
	}
	if got := metrics.New(nil, nil, metrics.WithHTTPRequests(nil)).Render(); got != metrics.BuildInfo() {
		t.Errorf("hub with a nil HTTP option =\n%s\nwant\n%s", got, metrics.BuildInfo())
	}
}

// stubTags is the test double for R9.6's provider. Its body is deliberately an
// opaque string rather than a derived metric name: the per-query stub above
// derives its name from collector.MetricName because that family's names have a
// code-side home to derive from (naming.go, via the R9.5 table), and R9.6's do
// not — the names are provisional and live only in TagFamily's docblock until
// the provider exists, so a name typed here would be a second copy of a contract
// with no implementation yet (R16.8). The hub's contract is "concatenate whatever
// the provider returns", so any string exercises it.
type stubTags struct {
	body string
	err  error

	gotCtx    context.Context
	gotPrefix string
	calls     int
}

func (s *stubTags) RenderTags(ctx context.Context, prefix string) (string, error) {
	s.calls++
	s.gotCtx, s.gotPrefix = ctx, prefix
	return s.body, s.err
}

// Compile-time proof that the double matches the declared interface, mirroring the
// PerQueryFamily one at :32. The provider-side assertion
// `var _ metrics.TagFamily = (*store.Store)(nil)` cannot be written yet —
// internal/store has no RenderTags method — so it is flagged here rather than
// invented, and it lands with the provider.
var _ metrics.TagFamily = (*stubTags)(nil)

const stubTagsBody = "# HELP pgsi_tag_rows_total Stub R9.6 per-tag family.\n" +
	"# TYPE pgsi_tag_rows_total counter\n" +
	"pgsi_tag_rows_total{cluster=\"pg\",tag_hash=\"0a1b\"} 3\n"

// TestHubRendersTagFamily is R9.6's composition test: the option reaches the
// exposition, the prefix argument is the hub's resolved R9.2 prefix (here
// collector.DefaultPrefix, asserted against the constant), and the
// family's bytes are the provider's verbatim. Exact equality rather than Contains,
// for the reason TestHubPerQueryFamilyGetsR9_5sDefaults gives — a reordered label
// or a missing newline is a different exposition, and the api handler compares this
// string with ==.
func TestHubRendersTagFamily(t *testing.T) {
	withVersion(t, "9.9.9-test", "deadbee")

	stub := &stubTags{body: stubTagsBody}
	got := metrics.New(nil, nil, metrics.WithTags(stub)).Render()

	if want := metrics.BuildInfo() + stubTagsBody; got != want {
		t.Errorf("New(nil, nil, WithTags(stub)).Render()\ngot:\n%s\nwant:\n%s", got, want)
	}
	if stub.calls != 1 {
		t.Fatalf("per-tag family rendered %d times, want 1", stub.calls)
	}
	if stub.gotPrefix != collector.DefaultPrefix {
		t.Errorf("prefix = %q, want collector.DefaultPrefix", stub.gotPrefix)
	}
}

// TestHubRendersBothCatalogueFamiliesInOrder pins the catalogue section's order now
// that it has two members: R9.5's then R9.6's, both after the eight. The options
// are passed in the opposite order on purpose — WithTags first — so the assertion
// fails if the order ever comes from option application rather than from
// RenderContext's own sequence.
func TestHubRendersBothCatalogueFamiliesInOrder(t *testing.T) {
	withVersion(t, "9.9.9-test", "deadbee")

	query := &stubPerQuery{body: stubPerQueryBody}
	tags := &stubTags{body: stubTagsBody}
	got := metrics.New(nil, nil, metrics.WithTags(tags), metrics.WithPerQuery(query)).Render()

	if want := metrics.BuildInfo() + stubPerQueryBody + stubTagsBody; got != want {
		t.Errorf("catalogue section order\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestWithPrefixThreadsToCatalogueFamilies is the catalogue pair's share of the
// threading: both providers take the prefix as an argument, and with WithPrefix
// set they receive the configured value rather than the default. The stubs'
// bodies stay pgsi_-named on purpose — a provider stamps its own names and the
// hub concatenates whatever comes back, which is what stubTagsBody's docblock
// gives as the reason for the opaque string — so what the hub owes here is the
// argument, and that is what this asserts.
func TestWithPrefixThreadsToCatalogueFamilies(t *testing.T) {
	withVersion(t, "9.9.9-test", "deadbee")

	query := &stubPerQuery{body: stubPerQueryBody}
	tags := &stubTags{body: stubTagsBody}
	metrics.New(nil, nil,
		metrics.WithPrefix("acme_"),
		metrics.WithPerQuery(query),
		metrics.WithTags(tags),
	).Render()

	if query.gotPrefix != "acme_" {
		t.Errorf("per-query family got prefix %q, want \"acme_\"", query.gotPrefix)
	}
	if tags.gotPrefix != "acme_" {
		t.Errorf("per-tag family got prefix %q, want \"acme_\"", tags.gotPrefix)
	}
}

// TestHubOmitsTagFamilyWhenItErrors is R9.6's copy of the error policy Render
// documents: the family contributes no bytes and the rest of the exposition is
// unaffected. Exact equality with BuildInfo rules out a half-written family.
func TestHubOmitsTagFamilyWhenItErrors(t *testing.T) {
	withVersion(t, "9.9.9-test", "deadbee")

	stub := &stubTags{body: stubTagsBody, err: errors.New("tags not enabled")}
	if got, want := metrics.New(nil, nil, metrics.WithTags(stub)).Render(), metrics.BuildInfo(); got != want {
		t.Errorf("an errored per-tag family still wrote bytes\ngot:\n%s\nwant:\n%s", got, want)
	}
	if stub.calls != 1 {
		t.Errorf("per-tag family rendered %d times, want 1", stub.calls)
	}
}

// TestHubRenderContextPlumbsItsContextToTags is R9.6's half of the two-form Render
// contract: the per-tag family reads the store too, so the caller's context has to
// reach it as well. TestHubRenderContextPlumbsItsContext pins the per-query side;
// the two renders are separate statements in RenderContext, so each needs its own.
func TestHubRenderContextPlumbsItsContextToTags(t *testing.T) {
	withVersion(t, "9.9.9-test", "deadbee")

	stub := &stubTags{body: stubTagsBody}
	ctx := context.WithValue(context.Background(), ctxKey{}, "req")
	metrics.New(nil, nil, metrics.WithTags(stub)).RenderContext(ctx)

	if stub.gotCtx != ctx {
		t.Errorf("RenderContext passed %v to RenderTags, want the caller's ctx", stub.gotCtx)
	}
}
