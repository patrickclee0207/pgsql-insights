// R3.10's requested plan — GET /api/v1/explain.
//
// R8.2's catalogue (requirements.md:164) lists `/explain` as one of the twenty
// core endpoints, and R3.10 (requirements.md:101) is the requirement that says
// what it serves. The row is one sentence with three obligations, and each
// becomes a different line here:
//
//   - "EXPLAIN ANALYZE is **never** run automatically (it executes the
//     statement)" — the default answer is a plain EXPLAIN. `analyze` is absent
//     from the request, the handler asks for `analyze=false`, and nothing in
//     this file can execute a statement on its own initiative. R3.10's word is
//     *never*, so a route that inferred ANALYZE from a cluster setting or from
//     the caller's role would violate the requirement while answering 200.
//   - "it is available on explicit user request" — the request's `?analyze=true`
//     is that explicitness. It is a query parameter and not a second path
//     because R8.2 counts one route here (`/explain`), and minting
//     `/explain/analyze` would be a second name for the route R8.2 names once —
//     the same reason R4.5's confirmation is `?confirm=true` on the route R8.2
//     lists rather than a `/confirm` path (sessions.go:219 gives that argument).
//   - "and only for `SELECT`s unless --allow-analyze-write=true" — the gate,
//     and the section below is this file's half of it.
//
// # The route is R8.2's, the type is the dto's, and neither is restated
//
// The body is a bare `dto.PlanSampleView`. Not `dto.Envelope[dto.PlanSampleView]`
// — which exists, is spelled `QueryPlansEnvelope`, and belongs to
// /insights/queries/{fingerprint}/plans. Reusing it here would document this
// route's single plan as a one-element page under a name that says *query
// plans*, and a page of one is the shape R8.4's envelope exists for but is not
// required to be: `dto.Envelope[T]` has exactly `data` and `meta`, and neither
// means anything about a plan the caller asked for by name. The precedent for a
// response type that is not an envelope is the one search.go:31 names for its own
// route — `server.go`'s `VersionResponse`, `dto.TerminateResponse` beside
// sessions.go, `dto.QueryDetailView` beside query_detail.go — a body declared in
// the dto and served by the route that names it. Here the declaration already
// exists, so this file adds no type at all: `ExplainSource` returns
// `dto.PlanSampleView`, the handler encodes that value, and api/openapi.yaml's
// entry for this path `$ref`s `#/components/schemas/PlanSampleView` — the schema
// the emitter renders from the struct rather than a second authored description of
// it (R16.8, and R8.1b's generator rule that a document derived from the dto
// stays in step with the types `web/src/api/` imports).
//
// # The gate, and the one fact the request cannot carry
//
// R3.10 splits the rule in two and the repo splits it the same way: `?analyze` is
// the request's half (server.go:547) and `Config.AllowAnalyzeWrite`
// (server.go:130-152, A1's `2b8cf35`) is the process's. server.go:547 used to
// rule that "the handler refuses analyze=true on a non-SELECT while that flag is
// false"; A3's S403 deleted that design and made both halves parameters of Explain.
//
// Implementing that literally runs into a fact about the request: it names a
// fingerprint, and R3.4 makes a fingerprint a hash. The handler has
// `namespace`, `cluster` and `fingerprint` — three identifiers — and no statement
// text, so it cannot tell a SELECT from an UPDATE without asking something. The
// only component that can answer is the source, which is the one that reads the
// row and opens the connection. So the split is the one R4.5's replica refusal
// already uses (sessions.go:107's `ErrNotPrimary`: "the source decides and the
// handler maps"), and `ErrNotSelect` below is its twin for the same reason and
// for the same documented reason — an exported sentinel so an implementation
// returns a value the handler can switch on with `errors.Is` rather than a string
// that happens to contain "not a select".
//
// The handler's decision table, and where the flag does work in it:
//
//	analyze   --allow-analyze-write   source answers        response
//	false     any                     a plain EXPLAIN       200
//	true      true                    a MethodAnalyze plan  200
//	true      false, SELECT           a MethodAnalyze plan  200
//	true      false, not a SELECT     ErrNotSelect          403 Unsupported
//
// The flag is load-bearing in the last row and only there, and since A3's S403 it is
// load-bearing inside the source rather than in this switch: the handler passes
// s.cfg.AllowAnalyzeWrite to Explain (server.go:557) and the source folds it
// into the answer it returns. A source answering `ErrNotSelect` while the flag
// is true has refused something the process permits, and it still maps to 403
// rather than to a silent 200 whose `method` contradicts the request — which is
// what A3's S400's removal of `&& !s.cfg.AllowAnalyzeWrite` from the case settled.
//
// The route is *not* gated by R12.8's `Config.Actions`. That list is "the
// mutations the product performs: pg_terminate_backend (R4.5), the
// spec.parameters patch (R3.15), and any future action" (server.go:113), and
// EXPLAIN ANALYZE is not in it — R3.10 gave it its own flag rather than routing
// it through the action set, and the two flags answer different questions
// (server.go:140: "Actions says which mutations a caller may cause at all
// (R12.8), this says whether an explain request may execute the statement it is
// explaining"). Reading `Actions` here would make a read-only deployment unable
// to EXPLAIN anything, which is not what R12.8's "off by default so a read-only
// product cannot become a mutation surface by surprise" says: a plain EXPLAIN is
// not a mutation, and R3.10's own gate is the one that decides when it becomes
// one.
//
// # Routing
//
// `/api/v1/explain` is a literal pattern sharing no prefix with any other route:
// it is not under `/insights/`, not under `/clusters/`, and it has no path
// parameters, so nothing about registering it changes how another pattern
// resolves. It is registered in server.go beside `QueryPlansPath` rather than in
// path order between `/api/v1/events` and `/api/v1/insights/queries`, because
// server.go's own `Explain` field docblock places the two together — "It sits
// beside QueryPlans because the two are R3.10's pair: that field serves the plans
// the collector captured, this one serves the plan the user asks for" — and the
// registration block's stated rule is that a requirement group stays together
// when path order would split its work across the file.
package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/syst-m/pgsql-insights/internal/api/dto"
)

// ExplainPath is R8.2's `/explain` route (requirements.md:164), named once so
// server.go's registration, this handler, explain_test.go and the generated
// document all spell it identically — the pattern ActiveQueriesPath,
// QueryPlansPath, SessionsTerminatePath and SearchPath set for their routes.
//
// The spelling is the catalogue's own (`/explain`, under the `/api/v1` prefix
// every documented path carries), and it is the string
// api/x-planned-paths.yaml carried under r8.2-catalogue until this commit moved
// it up to `paths`. The two lists are disjoint by construction — that is what
// makes R14.7 checkable, and what makes TestExplainRouteIsDocumented fail if the
// handler and the document are moved apart in different commits.
const ExplainPath = "/api/v1/explain"

// ErrNoExplainSource is emptyExplainSource's answer: this process has no explain
// producer, so the route exists and declines.
//
// server.go:233-259 rules the answer for a nil `Explain` field and rules it
// against the other keyed default: "It is not a 404 either — an unwired source
// knows nothing about the fleet, so it cannot say the query has no plan, only
// that it cannot ask. That is a 503 Unavailable naming which source is missing,
// the way errNoTerminateSource answers R4.5's unwired case, and it is the answer
// A2's explain.go applies from its own accessor."
//
// That is deliberately not what the two keyed *query* defaults do.
// emptyQueryDetailSource and emptyQueryPlansSource answer 404, because their
// question is answerable from the store alone: name a row, and a store that has
// read the fleet can say whether the row exists. This route's question is not
// answerable from the store at all — an EXPLAIN runs on a Postgres instance, and
// a process with no connection cannot distinguish "this query has no plan" from
// "this query has a plan I cannot read", so the honest answer names the missing
// dependency. The message names it, which is the part the brief's "naming which
// source is missing" asks for and the part a bare `err != nil` branch loses.
var errNoExplainSource = errors.New("no explain source configured for this process")

// ErrNotSelect is the source's answer to an ANALYZE request on a statement that
// is not a SELECT, in a process where --allow-analyze-write is false.
//
// R3.10's "only for `SELECT`s unless --allow-analyze-write=true" is a fact about
// the statement, and the request carries a fingerprint rather than the statement
// (R3.4's normalisation hash), so the handler cannot evaluate the clause from the
// URL. The source can: it is the component that reads the row's raw first-seen
// text — the text R3.10's (a) says is the one that gets EXPLAINed — and it is the
// component the flag is threaded to (server.go:147: "cmd/pgsi's flag is the
// carrier … and this field is where the resolved value lands for the API to read
// per request").
//
// It is exported for the reason sessions.go:105 gives for ErrNotPrimary, which is
// the same shape of problem: "an unexported error would leave a second
// implementation free to invent its own", and then the handler's switch stops
// matching. A source that returns `errors.New("not a select")` is a source whose
// 403 this handler cannot produce.
var ErrNotSelect = errors.New("statement is not a SELECT: EXPLAIN ANALYZE executes it and --allow-analyze-write is false (R3.10)")

// emptyExplainSource is the default, and its answer is that this process cannot
// explain anything.
//
// It follows emptyTerminateSource (sessions.go:164) rather than
// emptyQueryPlansSource (query_plans.go:130), and the reason is the one server.go
// gives for the field above: the two keyed query defaults answer 404 because a
// store can answer a keyed query question, and this route's question needs a
// connection. The default exists so the route is registered and answering — R14.7
// forbids a documented route that 404s for the wrong reason — on a process that
// serves the API without collecting, which is D9's reserved `api` role.
type emptyExplainSource struct{}

// Explain implements ExplainSource by refusing every request with
// errNoExplainSource. The five parameters are not validated here for the reason
// emptyTerminateSource gives: a default that knows nothing about the fleet cannot
// distinguish "no such query" from "no connection", and guessing in a default is
// more expensive than answering with the one fact it does have.
func (emptyExplainSource) Explain(context.Context, string, string, string, bool, bool) (dto.PlanSampleView, error) {
	return dto.PlanSampleView{}, errNoExplainSource
}

// explainSource is cfg.Explain with the default applied, so a Config that sets
// nothing still serves the documented route. The accessor exists rather than a
// default inside New for the reason every sibling gives — the field is read at
// request time, so assigning a source after New takes effect without rebuilding
// the server — and carries their shared typed-nil caveat (2b63f1e):
// `cfg.Explain = (*collector.Explainer)(nil)` is not == nil, so the accessor
// hands back the typed nil and the implementation must answer on a nil receiver.
func (s *Server) explainSource() ExplainSource {
	if s.cfg.Explain == nil {
		return emptyExplainSource{}
	}
	return s.cfg.Explain
}

// handleExplain is R3.10's requested plan: the parameters, the readiness gate,
// the call, and the answer.
//
// The order is the one sessions.go:213 states for the route that has a config
// gate in front of its source — parameters, then the permanent property of the
// process, then the transient one, then the call — with one difference that the
// shape of this gate forces. R4.5's gate is a pure function of the config
// (`actionFor(s.cfg.Actions, …)`), so it can be evaluated before the request
// reaches the source. R3.10's gate needs the statement's kind, which the request
// does not carry, so the half the handler can evaluate alone — `analyze` absent,
// which is R3.10's "never run automatically" — short-circuits to a plain EXPLAIN,
// and the half that needs the statement is answered by the source's error and
// mapped here. Read with the decision table in this file's header: rows 1 and 2
// are decided before the call, rows 3 and 4 are decided by the source and mapped
// by the handler.
func (s *Server) handleExplain(w http.ResponseWriter, r *http.Request) {
	// --- parameters -------------------------------------------------------
	//
	// All three scope values are required, and none of them is a path segment:
	// R8.2 spells the route `/explain` with no parameters, so the triple arrives
	// whole in the query string. The reason each is required is R3.4's, stated in
	// full on query_plans.go:172 and inherited here rather than restated — a
	// fingerprint is canonical *within* a cluster, so the pair plus the hash is the
	// row, and a request that names only the hash names two possible rows.
	q := r.URL.Query()
	fingerprint := strings.TrimSpace(q.Get("fingerprint"))
	if fingerprint == "" {
		writeErrorBody(w, http.StatusBadRequest, dto.NewError(dto.ErrInvalidRequest,
			"fingerprint is required (R3.10): the route has no path parameter, so the query "+
				"whose plan this is must be named in the query string"))
		return
	}
	namespace, cluster := strings.TrimSpace(q.Get("namespace")), strings.TrimSpace(q.Get("cluster"))
	if namespace == "" || cluster == "" {
		writeErrorBody(w, http.StatusBadRequest, dto.NewError(dto.ErrInvalidRequest,
			"namespace and cluster are required (R3.4): a fingerprint is canonical within a cluster, "+
				"so the same normalised statement in two clusters is two queries"))
		return
	}

	// `analyze` is R3.10's explicit-user-request half. Absent means false, which
	// is the requirement's "never run automatically" expressed as a default: the
	// only way this route ever executes a statement is a caller writing the word
	// down. ParseBool rather than a `== "true"` comparison because this is a
	// boolean parameter and not a confirmation — R4.5's `confirm` accepts only the
	// literal `true` because any other value is a *refusal to confirm*
	// (sessions.go:245), whereas `analyze=0` and `analyze=false` and `analyze=False`
	// all mean the same boolean here, and a value that means neither is a
	// malformed parameter, which is the class R8.5's InvalidRequest covers.
	analyze := false
	if v := strings.TrimSpace(q.Get("analyze")); v != "" {
		parsed, err := strconv.ParseBool(v)
		if err != nil {
			writeErrorBody(w, http.StatusBadRequest, dto.NewError(dto.ErrInvalidRequest,
				fmt.Sprintf("invalid analyze flag %q (R3.10): EXPLAIN ANALYZE executes the statement, "+
					"so the request must state it with a boolean — true only runs it when the "+
					"--allow-analyze-write gate permits it", v)))
			return
		}
		analyze = parsed
	}

	if !s.readiness.Ready() {
		writeErrorBody(w, http.StatusServiceUnavailable,
			dto.NewError(dto.ErrNotReady, "discovery has not completed its first sync"))
		return
	}

	// --- the call ---------------------------------------------------------
	plan, err := s.explainSource().Explain(r.Context(), namespace, cluster, fingerprint, analyze, s.cfg.AllowAnalyzeWrite)
	switch {
	case errors.Is(err, errNoExplainSource):
		// The keyed-route answer server.go:246 rules: 503 Unavailable, naming
		// which source is missing. Not 404 — an unwired source cannot say the
		// query has no plan, only that it cannot ask.
		writeErrorBody(w, http.StatusServiceUnavailable,
			dto.NewError(dto.ErrUnavailable, fmt.Sprintf("explain is not available: %v", err)))
		return

	case analyze && errors.Is(err, ErrNotSelect):
		// R3.10's SELECT-only refusal. `analyze` is in the condition because
		// R3.10 restricts ANALYZE and nothing else: a plain EXPLAIN of a write is
		// not a write, so an ErrNotSelect arriving on a request that did not ask
		// for ANALYZE is a source refusing something the requirement never asked
		// it to refuse, and that belongs in the generic branch below rather than
		// in this one. Leaving `analyze` out would let the handler answer 403 for
		// a request that asked for the one thing the requirement always permits.
		//
		// The flag is not in the condition, and A3's S400 is the ruling that removed
		// it from here: the case used to read `&& !s.cfg.AllowAnalyzeWrite`, so an
		// ErrNotSelect arriving while the flag was true fell through to the 503
		// below — a source refusing a statement the process permits became an
		// outage. A3's S403 then moved the flag into the call above as Explain's sixth
		// parameter, which is where R3.10's conjunction is evaluated: the source
		// holds the statement text and now holds the flag, so the mapping keys on
		// the source's answer and not on a handler's copy of one of its inputs.
		//
		// 403 Unsupported is the code dto/clusters.go:117 defines as
		// "feature gated off by config", which is literally what
		// --allow-analyze-write=false is, and it is the code sessions.go:262
		// gives R4.5's config gate for the argument that file gives at length:
		// minting an eleventh code for one requirement's two refusals "buys a
		// distinction nobody acts on", and the message is where R8.5 puts the
		// detail. The message is err.Error(), which names the flag — on a
		// flag-on request the source's own text claims the flag is false, which
		// is the source's inaccuracy, not this switch's.
		writeErrorBody(w, http.StatusForbidden, dto.NewError(dto.ErrUnsupported, err.Error()))
		return

	case err != nil:
		// Two things land here, and both are 503 Unavailable for the same reason
		// query_plans.go:195 gives: the dependency did not answer, which is a
		// different fact from "there is no plan" and must not be reported as one.
		// The second is an ErrNotSelect arriving on a request that did not ask
		// for ANALYZE — the contract violation the `analyze` term above keeps out
		// of the 403, and since A3's S400 every other ErrNotSelect is answered there.
		writeErrorBody(w, http.StatusServiceUnavailable,
			dto.NewError(dto.ErrUnavailable, fmt.Sprintf("explain is not available: %v", err)))
		return
	}

	s.logDebug("explain served",
		"route", ExplainPath,
		"namespace", namespace,
		"cluster", cluster,
		"fingerprint", fingerprint,
		"analyze", analyze,
		"method", plan.Method,
	)
	writeJSON(w, http.StatusOK, plan)
}
