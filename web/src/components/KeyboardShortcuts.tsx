/* R10.25 — the page-level keyboard layer.
 *
 * `requirements.md:222` (R10.25) names exactly seven keys and six behaviours:
 * "**Keyboard shortcuts**: `j`/`k` row movement, `Enter` open, `/` focus search,
 * `t` cycle time range, `Esc` close, `?` shortcut help." The list is closed, so
 * this file implements those seven and no others. Every app that later grows a
 * `g`-then-`d` sequence or a `cmd+click` variant is adding a key the requirement
 * did not ask for, and each extra key is one more thing that can shadow a field
 * the user is typing in — which is the failure mode this file spends most of its
 * length on.
 *
 * Three pieces, because the requirement has three nouns (the keys, the behaviour
 * each one has, and the help surface `?` opens):
 *
 *   - `SHORTCUTS` — the table the help renders from. It is data and not prose
 *         inside the component for the same reason `ColumnMenu.tsx:56`'s
 *         `DEFAULTS` is a declared table: a reader has to be able to find the
 *         documented set in one place, and the test asserts the rendered list
 *         *is* that table rather than a string that drifted from it.
 *   - `useKeyboardShortcuts` — the handler. One hook per page, not one per
 *         table: R10.25 is a page-level requirement, and the pages that render
 *         two tables (`web/src/pages/WaitEvents.tsx:302` and `:326`) get one
 *         cursor, not two.
 *   - `ShortcutHelp` — the surface `?` opens.
 *
 * Why the cursor is hook state and not URL state. `web/src/App.tsx:74` calls
 * `pushState` on *every* `patch()`, so a cursor kept in the URL would push a
 * history entry per keystroke and ten `j`s would cost ten Back presses to
 * retrace. `web/src/state/urlState.ts:287` does have a `replace` parameter for
 * exactly the changes that "should not add a back step", but `App.tsx:74` never
 * passes it, and threading a `replace` through `patch` is an A4 change to the
 * router, not a local one. R10.16's URL-first rule governs the state a reader
 * expects a shared link to restore; a keyboard cursor is not that state. The
 * `row` field at `web/src/state/urlState.ts:63` is the *selected* row (R10.16's)
 * and stays what it is — this cursor is the keyboard's position, which on the
 * pages that have both is a different thing.
 *
 * Why the search target is an attribute and not a ref prop. `/` needs the page's
 * search input, but only two pages have one (`web/src/pages/Fleet.tsx:209`,
 * `web/src/pages/Queries.tsx:551`), and threading an optional ref prop through
 * the hook's args means every page passes one or passes `undefined`. The
 * `SEARCH_ATTR` convention below is one attribute on the input that has it and
 * nothing on the ones that don't, so `/` degrades to a no-op by absence rather
 * than by a prop a page forgets to forward.
 */

import { useCallback, useEffect, useRef, useState, type ReactElement } from "react";

/** The documented key set — the six behaviours R10.25 names, as seven keys. */
export interface ShortcutDef {
  /** The literal `KeyboardEvent.key` the handler matches. */
  key: string;
  /** The glyph the help surface prints. R10.25 writes `Esc`, so the table says
   *  `Esc` while the handler matches the event's `Escape`. */
  label: string;
  /** What it does, as the help surface states it. */
  action: string;
}

export const SHORTCUTS: readonly ShortcutDef[] = [
  { key: "j", label: "j", action: "Move the cursor to the next row" },
  { key: "k", label: "k", action: "Move the cursor to the previous row" },
  { key: "Enter", label: "Enter", action: "Open the row under the cursor" },
  { key: "/", label: "/", action: "Focus the search field" },
  { key: "t", label: "t", action: "Cycle the time range" },
  { key: "Escape", label: "Esc", action: "Close the open overlay" },
  { key: "?", label: "?", action: "Show this help" },
];

/** Marks the element `/` focuses. A page with a search field puts this on the
 *  input; a page without one has no such element and `/` does nothing. */
export const SEARCH_ATTR = "data-shortcut-search";

/** Marks a row as the keyboard's, so `j`/`k` can find it to scroll it into view.
 *  The value is the row id the tables already use as their React `key`. */
export const ROW_ATTR = "data-shortcut-row";

/** Tags that swallow a keystroke as text. `j` typed into a search box must
 *  insert a `j`, not move a cursor. */
const EDITABLE_TAGS = new Set(["INPUT", "TEXTAREA", "SELECT"]);

/** Tags and roles that run their own `Enter`. A focused `<button>` firing its
 *  own click *and* the page firing `onOpen` would be two actions for one
 *  keystroke, so `Enter` defers to whatever already has focus. */
const INTERACTIVE_TAGS = new Set(["BUTTON", "A", "INPUT", "SELECT", "TEXTAREA", "SUMMARY"]);

const INTERACTIVE_ROLES = new Set(["button", "link", "menuitem", "tab", "checkbox", "radio"]);

function isEditable(el: HTMLElement): boolean {
  return EDITABLE_TAGS.has(el.tagName) || (el as HTMLElement).isContentEditable === true;
}

function isInteractive(el: HTMLElement): boolean {
  if (INTERACTIVE_TAGS.has(el.tagName)) return true;
  const role = el.getAttribute("role");
  return role !== null && INTERACTIVE_ROLES.has(role);
}

/** Brings the cursor's row into view. Needed because the virtualised tables
 *  (`QueryTable.tsx:326`'s window, `ActiveQueries.tsx:100`'s) mount only the
 *  rows inside their viewport: a cursor that moves to an unmounted row would
 *  otherwise be invisible, and scrolling it into view is what makes the window
 *  mount it. Wrapped in a `try` because jsdom does not implement it, and a
 *  keyboard hook must not throw in a test run over a layout API the test
 *  environment does not have. */
function scrollRowIntoView(id: string): void {
  for (const el of Array.from(document.querySelectorAll<HTMLElement>(`[${ROW_ATTR}]`))) {
    if (el.getAttribute(ROW_ATTR) !== id) continue;
    try {
      el.scrollIntoView({ block: "nearest" });
    } catch {
      /* environment without scrollIntoView */
    }
    return;
  }
}

export interface UseKeyboardShortcutsArgs<R extends string = string> {
  /** Row ids in render order — the track `j`/`k` move along. A page with no
   *  table omits it and the two keys become no-ops. */
  rows?: readonly string[];
  /** `Enter`: what "open" means for a row. `Fleet.tsx:124` navigates to the
   *  cluster, `Queries.tsx:448` to the query detail. A page whose rows have
   *  nothing to open (the three rollup tables) omits it and `Enter` no-ops. */
  onOpen?: (rowId: string) => void;
  /** `t`: the cycle. `urlState.ts:141`'s `TIME_RANGES` plus the page's current
   *  range and its setter. The two "right now" pages (Active Queries, Wait
   *  Events) have no time-range control and omit all three.
   *
   *  Generic in `R` rather than `string` so a page passes its own range type
   *  (`urlState.ts`'s `TimeRange`) and the setter receives that type back. The
   *  alternative is a `range as TimeRange` cast at every call site, which is how
   *  a page ends up patching a range the URL parser rejects. */
  timeRanges?: readonly R[];
  timeRange?: R;
  onTimeRangeChange?: (range: R) => void;
  /** `Esc`: the page's own overlay, for the pages that have one
   *  (`ActiveQueries.tsx`'s terminate confirmation). The hook's own help
   *  surface takes precedence; this is what closes when nothing of the hook's
   *  is open. `ColumnMenu.tsx:332` registers its own capture-phase listener and
   *  stops propagation while its popover is open, so a menu open alongside this
   *  one swallows `Esc` before this handler runs — which is the right order: the
   *  innermost surface closes first. */
  onClose?: () => void;
}

export interface KeyboardShortcuts {
  /** The row id the cursor is on, or `null`. Tables render this as
   *  `aria-selected` so the cursor is the row the CSS already styles. */
  cursor: string | null;
  setCursor: (rowId: string | null) => void;
  helpOpen: boolean;
  setHelpOpen: (open: boolean) => void;
}

export function useKeyboardShortcuts<R extends string = string>(
  args: UseKeyboardShortcutsArgs<R>,
): KeyboardShortcuts {
  const [cursor, setCursorState] = useState<string | null>(null);
  const [helpOpen, setHelpOpenState] = useState(false);

  // The listener is registered once, so it reads its inputs through refs rather
  // than closing over the values from the render that installed it. `rows` is
  // rebuilt on every render by every page that derives it from a fetch, so
  // depending on it directly would re-register the document listener per render.
  const argsRef = useRef<UseKeyboardShortcutsArgs<R>>(args);
  const cursorRef = useRef<string | null>(null);
  const helpOpenRef = useRef(false);

  useEffect(() => {
    argsRef.current = args;
  });

  const setCursor = useCallback((rowId: string | null) => {
    cursorRef.current = rowId;
    setCursorState(rowId);
  }, []);

  const setHelpOpen = useCallback((open: boolean) => {
    helpOpenRef.current = open;
    setHelpOpenState(open);
  }, []);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      const a = argsRef.current;
      const target = e.target as HTMLElement | null;
      const typing = target !== null && isEditable(target);

      // `Esc` is the one key that acts while a field has focus, and it is the
      // only route out of the help surface for a keyboard user.
      if (e.key === "Escape") {
        if (helpOpenRef.current) {
          e.preventDefault();
          setHelpOpen(false);
          return;
        }
        if (typing && target !== null) {
          // While a field has focus the open thing *is* the field: blurring it
          // is what gives `j` back to the cursor instead of to the text.
          target.blur();
          return;
        }
        a.onClose?.();
        return;
      }

      // Every other key belongs to the field while the field has focus.
      if (typing) return;
      // `cmd+k`, `cmd+t`, `cmd+/` are the browser's and the terminal's; a
      // shortcut layer that fires on them steals the keystroke.
      if (e.metaKey || e.ctrlKey || e.altKey) return;

      const key = e.key.length === 1 ? e.key.toLowerCase() : e.key;

      switch (key) {
        case "?": {
          e.preventDefault();
          setHelpOpen(!helpOpenRef.current);
          return;
        }

        case "j":
        case "k": {
          const list = a.rows;
          if (list === undefined || list.length === 0) return;
          const i = cursorRef.current === null ? -1 : list.indexOf(cursorRef.current);
          // From no cursor, `j` takes the first row and `k` the last — the
          // vim convention, and the one that makes `k` from the top of a table
          // mean "go to the bottom" instead of doing nothing.
          const nextId = list[
            key === "j"
              ? i < 0
                ? 0
                : Math.min(i + 1, list.length - 1)
              : i < 0
                ? list.length - 1
                : Math.max(i - 1, 0)
          ];
          if (nextId === undefined) return;
          e.preventDefault();
          setCursor(nextId);
          scrollRowIntoView(nextId);
          return;
        }

        case "Enter": {
          // A focused control that runs its own Enter (a button, a link, the
          // chart's hit rects) already acted; firing the page action too would
          // be two actions for one keystroke.
          if (target !== null && isInteractive(target)) return;
          const id = cursorRef.current;
          if (id === null || a.onOpen === undefined) return;
          e.preventDefault();
          a.onOpen(id);
          return;
        }

        case "/": {
          const el = document.querySelector<HTMLElement>(`[${SEARCH_ATTR}]`);
          if (el === null) return;
          e.preventDefault();
          el.focus();
          if (el instanceof HTMLInputElement) el.select();
          return;
        }

        case "t": {
          const { timeRanges: ranges, timeRange: current, onTimeRangeChange: set } = a;
          if (ranges === undefined || ranges.length === 0 || current === undefined || set === undefined) {
            return;
          }
          const i = ranges.indexOf(current);
          // Cycle, not walk-and-stop: `t` is five presses to get back where you
          // started, which is what makes it usable as a single key.
          const nextRange = i < 0 ? ranges[0] : ranges[(i + 1) % ranges.length];
          if (nextRange === undefined) return;
          e.preventDefault();
          set(nextRange);
          return;
        }

        default:
          return;
      }
    };

    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [setCursor, setHelpOpen]);

  return { cursor, setCursor, helpOpen, setHelpOpen };
}

export interface ShortcutHelpProps {
  onClose: () => void;
}

/** The surface R10.25's `?` opens.
 *
 *  It renders from `SHORTCUTS` and nothing else, so the help cannot drift from
 *  the keys: the test asserts every row of the table appears in the dialog.
 *  `role="dialog"` + `aria-modal` because it is a real modal — the keys behind
 *  it are the ones the dialog owns — and the close button takes focus so a
 *  keyboard user leaving the dialog has somewhere to leave from.
 */
export function ShortcutHelp({ onClose }: ShortcutHelpProps): ReactElement {
  return (
    <div className="shortcut-help-scrim" onClick={onClose}>
      <div
        className="shortcut-help"
        role="dialog"
        aria-modal="true"
        aria-label="Keyboard shortcuts"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="shortcut-help-head">
          <h2>Keyboard shortcuts</h2>
          <button type="button" className="btn" onClick={onClose} autoFocus>
            Close
          </button>
        </div>
        <dl className="shortcut-help-list">
          {SHORTCUTS.map((s) => (
            <div className="shortcut-help-row" key={s.key}>
              <dt>
                <kbd>{s.label}</kbd>
              </dt>
              <dd>{s.action}</dd>
            </div>
          ))}
        </dl>
      </div>
    </div>
  );
}
