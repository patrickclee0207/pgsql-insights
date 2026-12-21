/* R10.17 — the ⌘K palette.
 *
 * `requirements.md:214`: "**Global search / ⌘K palette** over clusters,
 * databases, users and query fingerprints, backed by `GET /api/v1/search?q=`."
 * The requirement names a key and four entity classes; the *interface* it names
 * is the key, and the index behind it is `lib/search.ts`, which the route it
 * names feeds. This file is the surface: the binding, the dialog, the keystrokes
 * the dialog owns, and the states R10.12 requires of it.
 *
 * ## Why the closed palette renders `null`, and why there is no trigger button
 *
 * R10.17's interface is a key chord, so a closed palette has nothing to draw.
 * A visible "Search ⌘K" trigger in the topbar would be a nicer affordance, and
 * it is a *follow-up that has to ship with a baseline refresh in the same
 * commit*: R16.7's 24 baselines are full-page shots at `maxDiffPixelRatio:
 * 0.05`, and adding a control to the header shifts every screen that shares it
 * — the same rule that makes `web/dist` ship in the commit that changes
 * `web/src`, applied to screenshots. The e2e suite gets a non-screenshot
 * interaction test for the binding instead (`web/e2e/fleet.spec.ts`), which is
 * what proves the chord works in a real browser without touching a pixel.
 *
 * ## The two keyboard layers, and why they cannot double-fire
 *
 * R10.25's layer (`components/KeyboardShortcuts.tsx`) owns `j k Enter / t Esc ?`
 * and its handler returns at `:212` on any `metaKey`/`ctrlKey`/`altKey` — its own
 * comment lists `cmd+k` as "the browser's and the terminal's", which is what
 * leaves it free for R10.17. The two layers are therefore disjoint by
 * construction: this one acts *only* on a modified `k` (plus the keys the open
 * dialog handles), and that layer acts only on unmodified keys. `isPaletteKey`
 * is exported so that claim is testable rather than argued — a palette that
 * opened on a bare `k` would eat R10.25's row movement, and the test named in
 * the brief's "negative cases" is exactly that one.
 *
 * While the dialog is open its own keystrokes call `stopPropagation()`, because
 * React's root container sits below the `document` listener R10.25 attaches at:
 * an ArrowDown handled here would otherwise also move the page's cursor, giving
 * two selections for one keystroke.
 *
 * ## The debounce, and which term the ranking uses
 *
 * One request per keystroke is four requests per typed word, against the one route in
 * the API that composes four pages, so the caret's word and the term the index
 * answers for are two pieces of state: `query` is what the field holds, `term` is
 * what `collectCorpus` was last asked for, and a timer moves the second towards the
 * first after the last keystroke. The ranking then runs against `corpus.query`, the
 * term the route echoed, rather than against the caret — which is what the echo
 * exists for (`dfd1d3a:api/openapi.yaml:7120-7121` names the use): the two are
 * different strings for as long as the user is typing, and the rows on screen answer
 * the term the server matched. The line under an empty result names the caret's word,
 * because that is the word the user is looking at.
 *
 * ## ARIA
 *
 * The listbox pattern, not a native `select`: `input role="combobox"` +
 * `aria-controls` + `aria-activedescendant`, with every row an `option` whose id
 * comes from `optionId()` — one function used by both the option and the
 * attribute, because the pair drifting apart is the invisible half of this
 * pattern (an `aria-activedescendant` naming an id that isn't rendered
 * announces nothing and fails nothing).
 */

import { useEffect, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type ReactElement } from "react";

import type { ClientConfig } from "../api/client";
import { KIND_LABEL, buildIndex, collectCorpus, searchEntries } from "../lib/search";
import type { Corpus, SearchEntry, SearchTarget } from "../lib/search";

export interface CommandPaletteProps {
  /** The client config the shell resolved from the URL — the same object the
   *  routed page is handed, so `?fixture=empty` and `?apiBase=` reach the
   *  palette exactly as they reach the page (R10.16's single source of truth). */
  cfg: ClientConfig;
  /** The selected cluster, or `null` on the fleet page. Decides which sources
   *  `collectCorpus` can query; see the index's scoping rule in `lib/search.ts`. */
  cluster: string | null;
  /** What choosing a result does. `App.tsx` passes its `patch`, which is the
   *  router — the palette has no navigation of its own. */
  onSelect: (target: SearchTarget) => void;
}

/** Is this the R10.17 chord?
 *
 *  ⌘K (macOS) or Ctrl+K (everywhere else), with no other modifier and no Shift:
 *  ⇧⌘K and ⌥⌘K belong to the browser and the terminal, and a palette that
 *  claimed every `k` with any modifier would claim keys R10.25 already owns.
 *
 *  Exported for the same reason `SHORTCUTS` is: the rule has to be readable and
 *  assertable as one predicate, not inferred from a component's render. */
export function isPaletteKey(event: {
  key: string;
  metaKey: boolean;
  ctrlKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
}): boolean {
  if (!event.metaKey && !event.ctrlKey) return false;
  if (event.altKey || event.shiftKey) return false;
  // `key` is shift-sensitive ("K" under ⇧), so the comparison is case-folded.
  return event.key.toLowerCase() === "k";
}

/** The `option` id for an entry.
 *
 *  `SearchEntry.id` carries `:` and `/` (`cluster:ns/name`), which are legal in
 *  an HTML id but awkward in a selector; folding them to `-` keeps one
 *  reversible-by-construction name for the row, the attribute that points at it,
 *  and the test that reads both. */
export function optionId(entry: SearchEntry): string {
  return `palette-option-${entry.id.replace(/[^a-zA-Z0-9_-]/g, "-")}`;
}

/** The listbox's id — the combobox's `aria-controls` target. */
const LISTBOX_ID = "palette-listbox";

/** The state row's id — the combobox's `aria-describedby` target. */
const STATE_ID = "palette-state";
/** How long the caret must be still before the index is asked for the word in it.
 *
 *  A palette that fetches on every keystroke sends four requests for a four-letter
 *  word, against the one route in the API that composes four pages. 150 ms is the
 *  usual answer — long enough that a burst of typing is one request, short enough
 *  that the pause is not felt — and nothing else in the repo names one:
 *  `dfd1d3a:api/openapi.yaml:7120-7121` requires the echo and leaves the delay to the
 *  caller.
 *
 *  Exported because a debounce has no duration observable from outside, so the test
 *  that waits for an answer has to be told how long to wait. `isPaletteKey` and
 *  `optionId` are exported for the same reason. */
export const SEARCH_DEBOUNCE_MS = 150;

/** The one-line message for a corpus that produced no entries at all.
 *
 *  Distinguishing "the index is empty because every source failed" from "the
 *  index is empty because the fleet is" is the `?? []` defect class, and the
 *  palette is where it would hide: both render zero rows. `loadError` and the
 *  source reports are what tell the two apart, and this function is the only
 *  place that wording is decided. */
function emptyMessage(corpus: Corpus | null, loadError: string | null): string {
  if (loadError !== null) return `Search index unavailable: ${loadError}`;
  if (corpus === null) return "Search index empty";
  const failed = corpus.sources.filter((source) => source.state === "failed");
  if (failed.length > 0 && corpus.sources.every((source) => source.state !== "indexed")) {
    // The plural label: this names a *source* (a set of rows), not a row, which
    // is the label `sourceSummary` uses too — one kind cannot be "Users" in the
    // footer and "User" in the list.
    const codes = failed.map((source) => `${KIND_LABEL[source.kind].many}: ${source.code ?? "unavailable"}`);
    return `Search index unavailable (${codes.join(", ")})`;
  }
  return "Nothing to search yet";
}

/** The footer's account of the index: what was indexed, and what wasn't.
 *
 *  R10.22's rule applies verbatim — the count of what the palette has is
 *  `SourceReport.rows`, and `meta.total` appears only as the denominator of a
 *  truncation note ("50 of 120 queries"), never as a row count. */
function sourceSummary(corpus: Corpus): { indexed: string; gaps: string } {
  const indexed: string[] = [];
  const gaps: string[] = [];
  for (const source of corpus.sources) {
    const label = KIND_LABEL[source.kind].many;
    if (source.state === "indexed") {
      indexed.push(source.truncated ? `${source.rows} of ${source.total} ${label}` : `${source.rows} ${label}`);
    } else {
      gaps.push(
        `${label}: ${source.state === "failed" ? (source.code ?? "unavailable") : (source.reason ?? "not indexed")}`,
      );
    }
  }
  return { indexed: indexed.join(" · "), gaps: gaps.join(" · ") };
}

export function CommandPalette({ cfg, cluster, onSelect }: CommandPaletteProps): ReactElement | null {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [term, setTerm] = useState("");
  const [activeIndex, setActiveIndex] = useState(0);
  const [corpus, setCorpus] = useState<Corpus | null>(null);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const inputRef = useRef<HTMLInputElement | null>(null);

  // The R10.17 chord, on `document` — the same node R10.25's layer uses, so the
  // two listeners see the same events and `isPaletteKey` is what keeps them
  // apart. Mounted once, for as long as the shell is: the binding has to work
  // from every page, which is what makes this requirement "global".
  useEffect(() => {
    const onKeyDown = (event: globalThis.KeyboardEvent): void => {
      if (!isPaletteKey(event)) return;
      // Claim the chord: without this, Chrome/Firefox open their own ⌘K
      // (address bar / quick find) on top of the palette.
      event.preventDefault();
      // Toggle, not open-only: ⇧⌘K-to-close is the behaviour every palette has,
      // and a key that can only open needs Escape to undo it.
      setOpen((prev) => !prev);
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, []);

  // The caret and the term the index answers for are separate states, and this is
  // the only thing that moves one towards the other. Everything below reads `term`
  // and never `query`, which is what stops a burst of typing being four requests.
  useEffect(() => {
    const id = setTimeout(() => setTerm(query), SEARCH_DEBOUNCE_MS);
    return () => clearTimeout(id);
  }, [query]);

  // Fetch on open, on every settled keystroke, and abort on close. The corpus is
  // cached while closed so a reopen shows the previous index immediately and
  // refreshes it in place — the alternative (clear on close) makes every reopen
  // flash an empty list, which R10.12's loading state is supposed to prevent
  // rather than cause. The abort is also what makes the last request the only one
  // that lands: a slow answer to `tea` arrives after `team` was asked for, and
  // `alive` drops it rather than overwriting the newer one.
  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    let alive = true;
    setLoading(true);
    // `collectCorpus` reports per-source failures itself, so a rejection here is
    // the outside case: an aborted in-flight fetch, or a payload the client
    // rejected before it could be reported. Both become `loadError`.
    collectCorpus(cfg, cluster, term, { signal: controller.signal })
      .then((next) => {
        if (!alive) return;
        setCorpus(next);
        setLoadError(null);
      })
      .catch((err: unknown) => {
        if (!alive) return;
        setLoadError(err instanceof Error ? err.message : String(err));
      })
      .finally(() => {
        if (alive) setLoading(false);
      });
    return () => {
      alive = false;
      controller.abort();
    };
  }, [open, cfg, cluster, term]);

  // Focus the field on open: a palette opened by the keyboard is used by the
  // keyboard, and a dialog that opens without focus needs a Tab before it takes
  // a character.
  useEffect(() => {
    if (open) inputRef.current?.focus();
  }, [open]);

  const entries = useMemo(() => (corpus === null ? [] : buildIndex(corpus)), [corpus]);
  const results = useMemo(
    () => searchEntries(entries, corpus?.query ?? query),
    [entries, corpus, query],
  );

  // Clamp rather than reset: `setActiveIndex(0)` on every keystroke would work
  // too, but it moves the highlight under the caret on every character, and a
  // highlight that jumps is indistinguishable from a broken one. Clamping keeps
  // the selection where the user left it until the list shrinks past it.
  const activeEntry = results.length === 0 ? undefined : results[Math.min(activeIndex, results.length - 1)];

  if (!open) return null;

  const close = (): void => {
    setOpen(false);
    // Clearing both words on close is what makes reopening show the suggested
    // list rather than the last half-typed one. `term` has to go with it: a stale
    // term would ask the route for the word the caret no longer holds the moment
    // the palette opened again.
    setQuery("");
    setTerm("");
    setActiveIndex(0);
  };

  const choose = (entry: SearchEntry): void => {
    onSelect(entry.target);
    close();
  };

  const onFieldKeyDown = (event: ReactKeyboardEvent<HTMLInputElement>): void => {
    if (event.key === "Escape") {
      event.stopPropagation();
      close();
      return;
    }
    if (event.key === "Enter") {
      event.stopPropagation();
      if (activeEntry === undefined) return;
      choose(activeEntry);
      return;
    }
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.stopPropagation();
      if (results.length === 0) return;
      const current = Math.min(activeIndex, results.length - 1);
      const step = event.key === "ArrowDown" ? 1 : -1;
      // A ring, not a walk-and-stop: reaching the top from the bottom takes one
      // press, which is what makes ArrowUp usable as a reverse of ArrowDown.
      setActiveIndex((current + step + results.length) % results.length);
      return;
    }
    // Home/End/PageUp/PageDown belong to the text field while there is a query,
    // and R10.25's `j`/`k` belong to the page underneath — neither is the
    // palette's, so nothing is stopped here and both get their key back.
  };

  const { indexed, gaps } = sourceSummary(corpus ?? { query, sources: [] });
  // One joined string, not two conditional children: when every source failed
  // there is no "Indexed:" part to prefix, and rendering ` · ${gaps}` after a
  // `null` left a footer that began with a separator.
  const account = [indexed === "" ? null : `Indexed: ${indexed}`, gaps === "" ? null : gaps]
    .filter((part: string | null): part is string => part !== null)
    .join(" · ");
  const stateMessage =
    results.length > 0
      ? null
      : loading
        ? "Searching…"
        : query === ""
          ? emptyMessage(corpus, loadError)
          : `No matches for “${query}”`;

  return (
    <div className="palette-scrim" onClick={close}>
      <div
        className="palette"
        role="dialog"
        aria-modal="true"
        aria-label="Search"
        onClick={(event) => event.stopPropagation()}
      >
        <input
          ref={inputRef}
          className="palette-input"
          type="text"
          role="combobox"
          aria-expanded="true"
          aria-controls={LISTBOX_ID}
          aria-describedby={stateMessage === null ? undefined : STATE_ID}
          aria-activedescendant={activeEntry === undefined ? undefined : optionId(activeEntry)}
          aria-label="Search clusters, databases, users and queries"
          placeholder="Search clusters, databases, users, queries…"
          value={query}
          spellCheck={false}
          autoComplete="off"
          onChange={(event) => {
            setQuery(event.target.value);
            setActiveIndex(0);
          }}
          onKeyDown={onFieldKeyDown}
        />

        <ul className="palette-list" id={LISTBOX_ID} role="listbox" aria-label="Search results">
          {results.map((entry) => (
            <li
              key={entry.id}
              id={optionId(entry)}
              className="palette-row"
              role="option"
              aria-selected={entry.id === activeEntry?.id}
              // The row is a `li`, not a button: the palette's selection model is
              // the listbox's (one selected option, moved by the keyboard), and a
              // nested button would put a second focus stop in a dialog that
              // already has one.
              data-kind={entry.kind}
              onClick={() => choose(entry)}
              onMouseMove={() => setActiveIndex(results.indexOf(entry))}
            >
              <span className="palette-kind">{KIND_LABEL[entry.kind].one}</span>
              <span className="palette-title">{entry.title}</span>
              <span className="palette-subtitle">{entry.subtitle}</span>
            </li>
          ))}
          {stateMessage !== null && (
            <li id={STATE_ID} className="palette-state" role="presentation">
              {stateMessage}
            </li>
          )}
        </ul>

        <div className="palette-footer">
          <span className="palette-keys">
            <kbd>↑</kbd>
            <kbd>↓</kbd>
            <kbd>↵</kbd> open
            <kbd>esc</kbd> close
          </span>
          <span className="palette-sources">{account}</span>
        </div>
      </div>
    </div>
  );
}
