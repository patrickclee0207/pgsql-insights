/* R10.25 — the keyboard layer's suite.
 *
 * The requirement is a list of seven keys, so the suite is a list of seven
 * behaviours plus the two rules that decide whether a key fires at all:
 *
 *   - the table the help renders from is the seven keys the requirement names,
 *     no more (an extra key is a key the spec didn't ask for), and
 *   - a keystroke that belongs to a focused field stays with the field.
 *
 * The second rule is tested before the keys because it gates all of them: a
 * `j` typed into a search box has to insert a `j`, and a suite that only tests
 * the happy path is how a keyboard layer ends up eating half its own inputs.
 *
 * `fireEvent`, not `user-event` — the repo has no @testing-library/user-event
 * dependency (`web/package.json` is A4's and adding one is an ask), and
 * `ColumnMenu.test.tsx:27` sets the house pattern.
 */

import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import {
  SHORTCUTS,
  ShortcutHelp,
  useKeyboardShortcuts,
  SEARCH_ATTR,
  type UseKeyboardShortcutsArgs,
} from "./KeyboardShortcuts";

/** Mounts the hook and prints its state, so a test can read what the handler
 *  computed without a second copy of the component tree. */
function Probe(props: UseKeyboardShortcutsArgs) {
  const kb = useKeyboardShortcuts(props);
  return (
    <>
      <span data-testid="cursor">{kb.cursor ?? ""}</span>
      <span data-testid="help">{String(kb.helpOpen)}</span>
      {kb.helpOpen && <ShortcutHelp onClose={() => kb.setHelpOpen(false)} />}
    </>
  );
}

const ROWS = ["a", "b", "c"];

function press(key: string, init?: Record<string, unknown>) {
  fireEvent.keyDown(document.body, { key, ...init });
}

describe("SHORTCUTS", () => {
  it("is exactly the seven keys R10.25 names, in the order it names them", () => {
    // The requirement's own list: `j`/`k` row movement, `Enter` open, `/` focus
    // search, `t` cycle time range, `Esc` close, `?` shortcut help.
    expect(SHORTCUTS.map((s) => s.label)).toEqual(["j", "k", "Enter", "/", "t", "Esc", "?"]);
  });

  it("matches `Escape` behind the `Esc` label it prints", () => {
    // KeyboardEvent.key for the Esc key is "Escape"; the requirement writes
    // "Esc". Both spellings exist for a reason and the table is where they meet.
    const esc = SHORTCUTS.find((s) => s.label === "Esc");
    expect(esc?.key).toBe("Escape");
  });
});

describe("useKeyboardShortcuts — j/k row movement", () => {
  it("takes the first row on the first j and walks forward", () => {
    render(<Probe rows={ROWS} />);
    expect(screen.getByTestId("cursor").textContent).toBe("");

    press("j");
    expect(screen.getByTestId("cursor").textContent).toBe("a");
    press("j");
    expect(screen.getByTestId("cursor").textContent).toBe("b");
  });

  it("takes the last row on the first k", () => {
    render(<Probe rows={ROWS} />);
    press("k");
    expect(screen.getByTestId("cursor").textContent).toBe("c");
  });

  it("clamps at both ends instead of wrapping", () => {
    render(<Probe rows={ROWS} />);
    press("j");
    press("j");
    press("j");
    expect(screen.getByTestId("cursor").textContent).toBe("c");
    press("j");
    expect(screen.getByTestId("cursor").textContent).toBe("c");
    press("k");
    expect(screen.getByTestId("cursor").textContent).toBe("b");
  });

  it("does nothing when the page has no rows", () => {
    render(<Probe />);
    press("j");
    expect(screen.getByTestId("cursor").textContent).toBe("");
  });
});

describe("useKeyboardShortcuts — Enter opens", () => {
  it("opens the row under the cursor", () => {
    const onOpen = vi.fn();
    render(<Probe rows={ROWS} onOpen={onOpen} />);
    press("j");
    press("Enter");
    expect(onOpen).toHaveBeenCalledWith("a");
  });

  it("does nothing with no cursor", () => {
    const onOpen = vi.fn();
    render(<Probe rows={ROWS} onOpen={onOpen} />);
    press("Enter");
    expect(onOpen).not.toHaveBeenCalled();
  });

  it("defers to a focused control that runs its own Enter", () => {
    // A focused <button> already fires its click on Enter; running the page's
    // onOpen as well would be two actions for one keystroke.
    const onOpen = vi.fn();
    render(
      <>
        <button type="button" data-testid="btn">
          x
        </button>
        <Probe rows={ROWS} onOpen={onOpen} />
      </>,
    );
    press("j");
    const btn = screen.getByTestId("btn");
    fireEvent.keyDown(btn, { key: "Enter" });
    expect(onOpen).not.toHaveBeenCalled();
  });

  it("does nothing on a page whose rows have nothing to open", () => {
    render(<Probe rows={ROWS} />);
    press("j");
    expect(() => press("Enter")).not.toThrow();
  });
});

describe("useKeyboardShortcuts — / focuses search", () => {
  it("focuses the element marked as the search field", () => {
    render(
      <>
        <input type="search" {...{ [SEARCH_ATTR]: "" }} defaultValue="select * from t" />
        <Probe rows={ROWS} />
      </>,
    );
    const input = document.querySelector(`[${SEARCH_ATTR}]`) as HTMLInputElement;
    press("/");
    expect(document.activeElement).toBe(input);
    // Selecting on focus is what makes `/` a replace-the-query key rather than
    // a put-the-caret-at-the-start key.
    expect(input.selectionStart).toBe(0);
    expect(input.selectionEnd).toBe("select * from t".length);
  });

  it("is a no-op on a page with no search field", () => {
    render(<Probe rows={ROWS} />);
    expect(() => press("/")).not.toThrow();
    expect(document.activeElement).toBe(document.body);
  });
});

describe("useKeyboardShortcuts — t cycles the time range", () => {
  const RANGES = ["1h", "6h", "1d", "7d", "30d"];

  it("advances to the next range", () => {
    const set = vi.fn();
    render(<Probe rows={ROWS} timeRanges={RANGES} timeRange="6h" onTimeRangeChange={set} />);
    press("t");
    expect(set).toHaveBeenCalledWith("1d");
  });

  it("wraps past the last range back to the first", () => {
    const set = vi.fn();
    render(<Probe rows={ROWS} timeRanges={RANGES} timeRange="30d" onTimeRangeChange={set} />);
    press("t");
    expect(set).toHaveBeenCalledWith("1h");
  });

  it("is a no-op on a page with no time-range control", () => {
    render(<Probe rows={ROWS} />);
    expect(() => press("t")).not.toThrow();
  });
});

describe("useKeyboardShortcuts — Esc closes", () => {
  it("closes the help surface", () => {
    render(<Probe rows={ROWS} />);
    press("?");
    expect(screen.getByTestId("help").textContent).toBe("true");
    press("Escape");
    expect(screen.getByTestId("help").textContent).toBe("false");
  });

  it("calls the page's onClose when nothing of the hook's is open", () => {
    const onClose = vi.fn();
    render(<Probe rows={ROWS} onClose={onClose} />);
    press("Escape");
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("closes the help in preference to the page's overlay", () => {
    // One Esc closes one thing, and it is the topmost: the help the user just
    // opened, not the dialog underneath it.
    const onClose = vi.fn();
    render(<Probe rows={ROWS} onClose={onClose} />);
    press("?");
    press("Escape");
    expect(onClose).not.toHaveBeenCalled();
  });

  it("blurs a focused field so j stops being text", () => {
    render(
      <>
        <input type="search" {...{ [SEARCH_ATTR]: "" }} />
        <Probe rows={ROWS} />
      </>,
    );
    const input = document.querySelector(`[${SEARCH_ATTR}]`) as HTMLInputElement;
    input.focus();
    // Fired on the input, the way a real keypress is: the event targets the
    // focused element and bubbles to document, which is how the handler learns
    // that the focused thing is a field.
    fireEvent.keyDown(input, { key: "Escape" });
    expect(document.activeElement).not.toBe(input);
  });
});

describe("useKeyboardShortcuts — the keys that must not fire", () => {
  it("leaves a keystroke to the field while the field has focus", () => {
    const onOpen = vi.fn();
    render(
      <>
        <input type="search" {...{ [SEARCH_ATTR]: "" }} />
        <Probe rows={ROWS} onOpen={onOpen} />
      </>,
    );
    const input = document.querySelector(`[${SEARCH_ATTR}]`) as HTMLInputElement;
    input.focus();
    // `j` typed into the search box inserts a j; it does not move the cursor.
    fireEvent.keyDown(input, { key: "j" });
    expect(screen.getByTestId("cursor").textContent).toBe("");
    // Nor do the other four, for the same reason.
    fireEvent.keyDown(input, { key: "t" });
    fireEvent.keyDown(input, { key: "?" });
    fireEvent.keyDown(input, { key: "Enter" });
    expect(onOpen).not.toHaveBeenCalled();
    expect(screen.getByTestId("help").textContent).toBe("false");
  });

  it("leaves modified keys to the browser", () => {
    // cmd+k, cmd+t and cmd+/ belong to the browser and the terminal; firing the
    // app's shortcut on top of them is how a shortcut layer eats the host's keys.
    render(<Probe rows={ROWS} />);
    press("j", { metaKey: true });
    expect(screen.getByTestId("cursor").textContent).toBe("");
    press("t", { ctrlKey: true });
    expect(screen.getByTestId("help").textContent).toBe("false");
    press("k", { altKey: true });
    expect(screen.getByTestId("cursor").textContent).toBe("");
  });

  it("ignores a key that is not on the list", () => {
    render(<Probe rows={ROWS} />);
    press("x");
    expect(screen.getByTestId("cursor").textContent).toBe("");
    expect(screen.getByTestId("help").textContent).toBe("false");
  });
});

describe("ShortcutHelp", () => {
  it("renders every row of SHORTCUTS, key and action", () => {
    const { container } = render(<ShortcutHelp onClose={() => {}} />);
    expect(container.querySelector('[role="dialog"]')).not.toBeNull();
    // The dialog is rendered *from* the table, so the two lists being equal is
    // the assertion that the help cannot drift from the keys it documents.
    expect(Array.from(container.querySelectorAll("kbd")).map((el) => el.textContent)).toEqual(
      SHORTCUTS.map((s) => s.label),
    );
    expect(Array.from(container.querySelectorAll("dd")).map((el) => el.textContent)).toEqual(
      SHORTCUTS.map((s) => s.action),
    );
  });

  it("closes from its own button", () => {
    const onClose = vi.fn();
    const { getByRole } = render(<ShortcutHelp onClose={onClose} />);
    fireEvent.click(getByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});
