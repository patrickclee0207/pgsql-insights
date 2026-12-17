package main

// Tests for sinkBundle's one-object invariant and for the R9.5 seam that consumes
// it.
//
// The gap these close is narrow and worth stating precisely, because
// TestOpenSinkProfiles (`cmd/pgsi/main_test.go:240`) already exercises both
// constructors. What it checks is that each field is non-nil and of the right
// type — and two different *store.Store values satisfy every one of those
// assertions. That is the exact failure sinkBundle's own docblock names
// (`cmd/pgsi/main.go:1171-1172`: "a process that fills them with three different
// objects reports the size of one store while serving queries from another"), so
// the property the type exists to enforce was the property no test checked.
// TestSinkBundleFieldsResolveToOneStore compares each field against the bundle's
// own store field, which makes identity — not type — the thing under test.
//
// The second half is `cmd/pgsi/main.go:913`, `cfg.PerQueryMetrics = bundle.perQuery`.
// Nothing tested either side of that assignment: the field existed, but no test
// built an api.Config from a bundle and read the result back.
// TestPerQueryMetricsFieldFeedsTheHub seeds rows, renders the bundle's family,
// and asserts the same bytes come out of api.New's /metrics — which is the only
// observable proof that the field named on that line is the field the hub
// composes. It has to seed first: internal/store/perquery.go renders "" for a
// store with no rows, so an empty bundle's assignment is indistinguishable from
// the nil one the memory profile ships.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syst-m/pgsql-insights/internal/api"
	"github.com/syst-m/pgsql-insights/internal/collector"
	"github.com/syst-m/pgsql-insights/internal/metrics"
	"github.com/syst-m/pgsql-insights/internal/store"
)

// bundleAt opens a SQLite bundle at path, failing the calling test rather than
// returning an error so both tests read as assertions about the bundle.
func bundleAt(t *testing.T, path string) sinkBundle {
	t.Helper()

	b, err := openStoreFile(path, store.Config{})
	if err != nil {
		t.Fatalf("openStoreFile(%q) = %v", path, err)
	}
	t.Cleanup(func() {
		if b.close != nil {
			_ = b.close()
		}
	})
	return b
}

// sameValue reports whether got and want are the same value of one interface type.
//
// The generic parameter is the point. A table of {name string; got, want any}
// would compare an api.QueryListSource against an api.QuerySeriesSource as two
// different dynamic types and report them unequal forever, so each row needs both
// sides declared as the field's own type. Inferring T from the pair keeps that
// per-row typing without twelve separate if blocks.
//
// The constraint is `comparable`, not `any`: `!=` needs it, and an interface type
// satisfies it (since Go 1.20) while a bare `any` parameter does not — the
// compiler rejects `got != want` for T constrained by any with "incomparable
// types in type set".
func sameValue[T comparable](t *testing.T, field string, got, want T) {
	t.Helper()

	if got != want {
		t.Errorf("sinkBundle.%s is not the bundle's own *store.Store", field)
	}
}

// TestSinkBundleFieldsResolveToOneStore is R9.5/R13.5's one-store rule as an
// assertion: every api.Config-shaped field in sinkBundle must be the same object,
// not merely a compatible type.
func TestSinkBundleFieldsResolveToOneStore(t *testing.T) {
	b := bundleAt(t, filepath.Join(t.TempDir(), "bundle.db"))

	st := b.store
	if st == nil {
		t.Fatal("sinkBundle.store is nil for a SQLite profile; runRetention would have no store to purge")
	}

	// The three metrics-plane fields: the scheduler's write sink, R13.5's size
	// gauge, and the two catalogue families. Each conversion is also a compile-time
	// check that *store.Store still implements the field's interface — the same
	// check the field declaration makes, restated here so the test names the
	// pairing rather than only the type.
	sameValue(t, "sink", b.sink, collector.Sink(st))
	sameValue(t, "storeSize", b.storeSize, metrics.StoreSizer(st))
	sameValue(t, "perQuery", b.perQuery, metrics.PerQueryFamily(st))
	sameValue(t, "tagMetrics", b.tagMetrics, metrics.TagFamily(st))

	// The nine read-side views. These are the fields whose absence made a
	// SQLite-backed process answer documented routes with api's empty sources
	// while holding the rows it serves.
	sameValue(t, "queries", b.queries, api.QueryListSource(st))
	sameValue(t, "series", b.series, api.QuerySeriesSource(st))
	sameValue(t, "detail", b.detail, api.QueryDetailSource(st))
	sameValue(t, "tags", b.tags, api.TagsSource(st))
	sameValue(t, "databases", b.databases, api.DatabasesSource(st))
	sameValue(t, "users", b.users, api.UsersSource(st))
	sameValue(t, "clientAddresses", b.clientAddresses, api.ClientAddressesSource(st))
	sameValue(t, "events", b.events, api.EventsSource(st))
	sameValue(t, "queryPlans", b.queryPlans, api.QueryPlansSource(st))
}

// TestPerQueryMetricsFieldFeedsTheHub covers the assignment at
// `cmd/pgsi/main.go:913` from the other side: it builds an api.Config the way
// buildConfig does, serves /metrics, and requires the body to carry the bundle's
// own render.
//
// Comparing rendered bytes rather than "the response mentions pgsi_query" is
// what makes this a test of the wiring. The hub appends the family's RenderPerQuery
// output verbatim (`internal/metrics/metrics.go:481`), so a body that contains
// exactly those bytes could only have got them from the object the config field
// names — a server configured with a different store, or with no family at all,
// renders a body that does not contain them.
func TestPerQueryMetricsFieldFeedsTheHub(t *testing.T) {
	b := bundleAt(t, filepath.Join(t.TempDir(), "r95.db"))
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Second)
	err := b.store.PutSnapshot(ctx, collector.Snapshot{
		Source: collector.QuerySource{
			Target: collector.Target{
				Namespace: "prod",
				Cluster:   "pg",
				Pod:       "pg-1",
				Role:      "primary",
				Address:   "10.0.0.1:5432",
				Source:    collector.SourceSQL,
				PGMajor:   16,
			},
			Datname: "appdb",
		},
		CapturedAt: now,
		IngestedAt: now,
		StatsReset: now,
		Rows: []collector.StatementRow{
			{
				QueryID:          "7412998903323649404",
				SQL:              "SELECT id FROM orders WHERE state = 1",
				Usename:          "app",
				Calls:            3,
				TotalExecTimeMs:  12.5,
				RowsReturned:     9,
				SharedBlocksHit:  40,
				SharedBlocksRead: 2,
			},
		},
	})
	if err != nil {
		t.Fatalf("PutSnapshot = %v", err)
	}

	// Rendered with the hub's own two arguments — collector.DefaultTopN and the
	// empty prefix — so the string compared below is byte-identical to the one
	// metrics.New will produce for the same family.
	want, err := b.perQuery.RenderPerQuery(ctx, collector.DefaultTopN, "")
	if err != nil {
		t.Fatalf("RenderPerQuery = %v", err)
	}
	if strings.TrimSpace(want) == "" {
		t.Fatal("RenderPerQuery returned no bytes for a store with a row; the fixture did not reach query_source")
	}

	rec := httptest.NewRecorder()
	api.New(api.Config{Listen: "127.0.0.1:0", PerQueryMetrics: b.perQuery}).
		Handler().
		ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics = %d, want 200", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, want) {
		t.Error("GET /metrics does not contain the bundle's per-query render; api.Config.PerQueryMetrics is not fed by this bundle")
	}
}
