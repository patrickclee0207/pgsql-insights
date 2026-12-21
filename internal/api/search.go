// R8.2's `/search?q=` route, which is R10.17's ⌘K palette served over HTTP.
//
// WHAT THE ROUTE IS. R8.2's catalogue lists `/search?q=` (requirements.md:164)
// and R10.17 (requirements.md:214) names what it is for in one sentence: "Global
// search / ⌘K palette over clusters, databases, users and query fingerprints,
// backed by `GET /api/v1/search?q=`". The four classes that sentence names are
// the four classes this handler reads, and every one of them already has a route,
// a DTO and a source — so what this route adds is a *query*, not a fifth row
// shape and not a fifth source.
//
// WHY THE BODY IS FOUR ENVELOPES AND NOT A `SearchResult`. The obvious body is a
// flat list of `{kind, id, title, subtitle}` rows, because that is what the
// palette renders. It is rejected for the reason web/src/api/types.ts's header
// states as doctrine — a wire type mirrors the Go DTO field-for-field — and
// because `SearchEntry` (web/src/lib/search.ts:108) is a *presentation* type: its
// `id` is `cluster:${namespace}/${name}`, its `target` is a `UrlState` triple
// (`{page, cluster, row}`), its `haystack` is the joined-and-lowercased matching
// text (web/src/lib/search.ts:422). All three are derived client-side from the
// four DTO views by `buildIndex` (web/src/lib/search.ts:350), and a Go struct
// copying them would be a second copy of a contract the DTOs already state — this
// slot's named failure, authored in the wrong direction. Composing the four
// existing envelope types instead *imports* the row shapes rather than restating
// them, and it is the server-side form of the client's own `Corpus` type
// (web/src/lib/search.ts:187) minus the two fields that are client bookkeeping:
// `sources` (per-fetch state/code/reason, which a handler answering from four
// in-process sources has nothing to report) and `rollupCluster` (the parsed
// `namespace/name` the client needs to build a `database:${cluster}/${db}` id —
// the server knows it per row already, in the row).
//
// The precedent for a response type that is not `dto.Envelope[T]` is
// server.go:815's `VersionResponse`: a body declared beside the handler that
// serves it, documented as `api.VersionResponse`, and openapi_schemas.go carries
// the entry for it in the same table. R8.2's search route needs the same shape
// for the same reason R8.2's `/active-queries` does (openapi_annotations.go:2273
// gives that route's argument at length): one response carrying more than one
// list cannot be one envelope, and widening the shared generic with a
// search-only field would put a per-route field in the shared type.
//
// WHY THERE IS NO `SearchSource` INTERFACE. Every answer such an interface could
// give is one of the four routes' answers, so a fifth interface would be a second
// name for four existing methods — and the Config field that carries it would
// have to be populated from all four, which is the wiring the four accessors
// already do (clusters.go:211, databases.go:208, users.go:171, queries.go:273).
// Reading them directly also means the route answers with real data on a binary
// that already wires those four, which is every `cmd/pgsi` process that serves
// the API: a `SearchSource` left unset while the other four are set would give a
// documented, registered route that always answers four empty pages.
//
// SORT AND CURSOR, stated rather than skipped. R8.4's `?sort=` vocabulary is
// per-route and the four classes have four vocabularies (clusters.go:41,
// databases.go:86, users.go:62, queries.go:67), so no single `sort` value means
// something different-but-valid in all four — except `name`, which is the one key
// every class's sort-key function resolves to that class's own name or identity:
// clusters.go:103 has an explicit `case SortName`, and for the other three the
// key function's default *is* the identity (databases.go:115's
// `databaseIdentity`, users.go:97's `userIdentity`, queries.go:122's
// `queryIdentity`). So `searchQuerySpec` declares exactly one key, and the
// docblock in paging.go:145's `QuerySpec` — "a key the parser accepts but the
// switch omits does not fail to compile, it sorts on the identity alone" — is
// why it declares one it can honour in all four rather than the union of four
// vocabularies where three quarters of the combinations would be no-ops.
//
// The cursor is the harder half, because R8.10's cursor is per-page and this
// response is four pages at once. `?cursor=` is accepted and applied to every
// class, which is what one parameter carrying one key mechanically means: it
// advances the class that minted it and cuts the other three at the same key. A
// client that wants to walk one class forward uses that class's own route —
// `/api/v1/insights/databases?cursor=…` — because each envelope's
// `meta.nextCursor` is that route's cursor, byte-identical to the one the route
// itself mints for the same rows. That is also why the palette does not page:
// `DEFAULT_SEARCH_OPTIONS` (web/src/lib/search.ts:438) caps at 8 per kind and 32
// total, and `collectCorpus` (web/src/lib/search.ts:290) fetches bounded pages
// and ranks them in memory.
//
// MATCHING. Case-insensitive substring, per class, over the fields that identify
// a row — the same fields the client's `haystackOf` joins (web/src/lib/search.ts:
// 422, called at :365, :378, :390, :402): a cluster's name and namespace, a
// database's name and the cluster it was measured in, a user's name and its cluster,
// and a query's fingerprint, normalised text, database and cluster. An empty `q`
// matches everything, which is not a special case here either — it is the same
// behaviour `searchEntries` documents at web/src/lib/search.ts:470 ("the empty
// string is a prefix of every title") and it means the route answers R10.17's
// "jump to…" list with the same code path it answers a typed query with. The
// palette's four-tier relevance ranking (web/src/lib/search.ts:451) stays
// client-side: it ranks a *merged* list across kinds, and a server that returned four
// separate pages has no merged list to rank — that ordering is presentation, and
// R16.8's wire/presentation line is where it belongs.

package api

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/syst-m/pgsql-insights/internal/api/dto"
)

// SearchPath is R8.2's search route (requirements.md:164), named once so
// server.go's registration, api/openapi.yaml's `paths` key and search_test.go's
// pairing test cannot spell it four ways (R14.7) — and so the
// `mux.HandleFunc("GET "+SearchPath, h)` shape openapi_gen.go:476's RouteTable
// walks resolves to a string rather than to nothing.
const SearchPath = "/api/v1/search"

// SearchResponse is the body of GET /api/v1/search (R8.2).
//
// It is declared beside its handler rather than in internal/api/dto for the
// reason server.go:815's VersionResponse is: the dto package is A1's pathspec and
// holds one type per *resource*, while this type is one response — and the four
// types it composes are already in dto and are imported here rather than
// restated. Each field is exactly the body the matching route serves, so the
// route's own envelope cannot disagree with the search route's copy of it:
// clusters.go:141's return type, databases.go:74's DatabasesEnvelope, users.go:57's
// UsersEnvelope and queries.go:219's dto.QueriesResponse (which is R3.2's rows
// plus R3.1's `pgStatStatements`, and is the queries route's body type rather
// than `dto.Envelope[dto.QueryView]` for the reason queries.go:213 gives).
type SearchResponse struct {
	// Query is the term the request asked for, echoed back trimmed of the
	// whitespace the client trimmed too. It is in the body because a palette
	// rendering four columns of results from a debounced input needs to know
	// which keystroke a response answers, and because an empty `q` is a real
	// answer (the browse-all list) rather than an absent one.
	Query string `json:"query"`

	Clusters  dto.Envelope[dto.ClusterView] `json:"clusters"`
	Databases DatabasesEnvelope             `json:"databases"`
	Users     UsersEnvelope                 `json:"users"`
	Queries   dto.QueriesResponse           `json:"queries"`
}

// searchQuerySpec is this route's sort vocabulary: one key. See the header's
// "SORT AND CURSOR" for why one, and why that one is `name` — it is the existing
// clusters.go:42 const, not a new name, and every class's key function resolves
// it to that class's own name or identity.
var searchQuerySpec = QuerySpec{
	Sorts:   []string{SortName},
	Default: SortName,
}

// SearchQuery is the parsed query string of GET /api/v1/search.
//
// It embeds ListQuery rather than restating it — the same argument clusters.go:64
// makes for `type ClusterQuery = ListQuery` ("R8.4's parameter set is uniform
// across list endpoints by design, so a per-route struct would be a second copy
// of a contract the spec states once") — and adds the one parameter R8.2's route
// actually names: `q`. Embedding rather than aliasing is the honest form, because
// this route's parameter set is R8.4's *plus* `q`, and an alias could not carry
// the extra field.
type SearchQuery struct {
	ListQuery

	// Q is R8.2's `?q=`, lowercased for matching. The header explains why an
	// empty value is a real query rather than a missing one.
	Q string
}

// parseSearchQuery validates the request through the shared parser and reads `q`.
//
// The three lines are the whole reason the route keeps a named wrapper: everything
// R8.4 and R8.10 validate (namespace, cluster, db, from, to, limit, sort, cursor)
// is validated by paging.go:149's parseListQuery against searchQuerySpec, so a
// limit above MaxLimit is an InvalidRequest here exactly as it is on the other
// four routes, and `q` is the only rule this file gets to have.
func parseSearchQuery(q url.Values) (SearchQuery, error) {
	lq, err := parseListQuery(q, searchQuerySpec)
	if err != nil {
		return SearchQuery{}, err
	}
	raw := q.Get("q")
	return SearchQuery{
		ListQuery: lq,
		// Trimmed then lowercased, which is what the client does to its own
		// query before ranking (web/src/lib/search.ts:479) — the two sides
		// have to normalise identically or a term the palette would match and
		// the server would not is a bug neither side can see.
		Q: strings.ToLower(strings.TrimSpace(raw)),
	}, nil
}

// searchMatch reports whether a row's identifying text contains the term.
//
// `haystack` is the caller's joined identifying fields and both sides are
// lowercased here, so this is one Contains call and no per-class normalisation
// logic. Lowercasing the term is not left to the caller even though
// parseSearchQuery already does it for the response's `query` field: a matcher
// that matched only against a term its caller remembered to normalise would
// answer 0 rows for `?q=PG`, and the four call sites are four places to forget
// it. The joining is per-class and lives in the four functions below, because
// which fields identify a row is the resource's answer, not the matcher's — the
// same split paging.go:20 makes between the shared pager and each route's
// sortKey.
func searchMatch(haystack, q string) bool {
	return q == "" || strings.Contains(strings.ToLower(haystack), strings.ToLower(q))
}

// searchClusters keeps the clusters whose name or namespace match. The two fields
// are the ones web/src/lib/search.ts:365 joins into a cluster entry's haystack,
// and R8.4's identity pair, so there is no third field to argue about.
func searchClusters(rows []dto.ClusterView, q string) []dto.ClusterView {
	out := make([]dto.ClusterView, 0, len(rows))
	for _, c := range rows {
		if searchMatch(c.Name+" "+c.Namespace, q) {
			out = append(out, c)
		}
	}
	return out
}

// searchDatabases keeps the databases whose name — or the (namespace, cluster) pair
// R8.4's third amendment gave the row (dto/dimensions.go:69) — matches. The pair joins
// the haystack the way the client's `buildIndex` joins a database row's `rollup`.
func searchDatabases(rows []dto.DatabaseView, q string) []dto.DatabaseView {
	out := make([]dto.DatabaseView, 0, len(rows))
	for _, v := range rows {
		if searchMatch(v.Database+" "+v.Namespace+"/"+v.Cluster, q) {
			out = append(out, v)
		}
	}
	return out
}

// searchUsers keeps the roles whose name — or the pair R8.4 gave the row — matches.
func searchUsers(rows []dto.UserView, q string) []dto.UserView {
	out := make([]dto.UserView, 0, len(rows))
	for _, v := range rows {
		if searchMatch(v.UserName+" "+v.Namespace+"/"+v.Cluster, q) {
			out = append(out, v)
		}
	}
	return out
}

// searchQueries keeps the queries whose fingerprint, normalised text, database or
// cluster match — the four fields web/src/lib/search.ts:402 joins into a query
// entry's haystack. R10.17 names "query fingerprints" as the searchable class and
// a fingerprint alone is unfindable by eye, so the text and the two scope fields
// are in the haystack too.
func searchQueries(rows []dto.QueryView, q string) []dto.QueryView {
	out := make([]dto.QueryView, 0, len(rows))
	for _, v := range rows {
		if searchMatch(v.Fingerprint+" "+v.Query+" "+v.Database+" "+v.Namespace+"/"+v.Cluster, q) {
			out = append(out, v)
		}
	}
	return out
}

// handleSearch serves GET /api/v1/search.
//
// The order of the checks is the one every list route uses and for the stated
// reason (databases.go:215 gives it): parameters first, so a malformed request is
// a 400 whether or not the server has data; readiness second, through the same
// Readiness /readyz answers from (R8.7(i)), because a server that has not synced
// cannot answer "no matches" for a fleet it has not read; then the four reads.
//
// Each read's failure is its own 503 Unavailable naming its own class, which is
// what the four routes each answer with — and here it is also the only answer
// that keeps the response honest: SearchResponse has four required fields, so
// serving a 200 with three populated sections and one silently empty one would
// report "no databases" for a store that could not be read, the exact lie every
// list route's docblock argues a 503 prevents. The one exception is the queries
// section's *second* read (R3.1's presence rows), which degrades to the empty
// list on error exactly as queries.go:386 does, for the reason that file gives: a
// caption-sized field must not 503 a working list.
func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q, err := parseSearchQuery(r.URL.Query())
	if err != nil {
		writeErrorBody(w, http.StatusBadRequest, dto.NewError(dto.ErrInvalidRequest, err.Error()))
		return
	}
	if !s.readiness.Ready() {
		writeErrorBody(w, http.StatusServiceUnavailable,
			dto.NewError(dto.ErrNotReady, "discovery has not completed its first sync"))
		return
	}
	ctx := r.Context()
	now := time.Now().UTC()

	var resp SearchResponse
	resp.Query = q.Q

	// Clusters. No error path, because fleetInventory() answers the empty
	// inventory for a server with no fleet source (clusters.go:211) and
	// handleClusters has no source-error branch either. The inventory is copied
	// through searchClusters before pageClusters sees it, so the term filter runs
	// first and pageClusters' own namespace/cluster filter then narrows within the
	// matches — the order pageClusters:141 documents ("meta.total counts *matching*
	// rows"), with "matching" now meaning "matching *and* matched by q".
	inv := s.fleetInventory()
	inv.Clusters = searchClusters(inv.Clusters, q.Q)
	resp.Clusters = pageClusters(inv, q.ListQuery)

	// Databases.
	rows, err := s.databasesSource().Databases(ctx, q.ListQuery)
	if err != nil {
		writeErrorBody(w, http.StatusServiceUnavailable,
			dto.NewError(dto.ErrUnavailable, fmt.Sprintf("databases are not readable: %v", err)))
		return
	}
	resp.Databases = pageDatabases(searchDatabases(rows, q.Q), q.ListQuery, now)

	// Users.
	urows, err := s.usersSource().Users(ctx, q.ListQuery)
	if err != nil {
		writeErrorBody(w, http.StatusServiceUnavailable,
			dto.NewError(dto.ErrUnavailable, fmt.Sprintf("users are not readable: %v", err)))
		return
	}
	resp.Users = pageUsers(searchUsers(urows, q.Q), q.ListQuery, now)

	// Queries, and the presence read beside it. The presence error degrades rather
	// than 503s, for the reason queries.go:386 gives.
	qrows, err := s.querySource().QueryList(ctx, q.ListQuery)
	if err != nil {
		writeErrorBody(w, http.StatusServiceUnavailable,
			dto.NewError(dto.ErrUnavailable, fmt.Sprintf("queries are not readable: %v", err)))
		return
	}
	presence, perr := s.presenceSource().ExtensionPresence(ctx, q.ListQuery)
	if perr != nil {
		s.logDebug("extension presence unreadable, serving empty pgStatStatements",
			"route", SearchPath,
			"error", perr.Error(),
		)
		presence = nil
	}
	resp.Queries = pageQueries(searchQueries(qrows, q.Q), q.ListQuery, now, presence)

	s.logDebug("search served",
		"route", SearchPath,
		"query", q.Q,
		"namespace", q.Namespace,
		"cluster", q.Cluster,
		"clusters", len(resp.Clusters.Data),
		"databases", len(resp.Databases.Data),
		"users", len(resp.Users.Data),
		"queries", len(resp.Queries.Data),
	)
	writeJSON(w, http.StatusOK, resp)
}
