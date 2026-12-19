import { KeyboardEvent, ReactNode, useEffect, useRef, useState } from "react";
import { Button } from "../components/Button";
import { Input } from "../components/Input";
import { Label } from "../components/Label";
import { visuallyHiddenClass } from "../lib/page-classes";

// Tailwind utilities on the design tokens (ADR-0166, ADR-0167, family 14): what section 05 of
// styles.css computed for the palette. The field and the options are reached as they were, the
// field as the dialog's child input (`[&>input]`, 0,1,1, over the Input primitive's own utilities).
// `input:hover`, `input:focus` and `button:hover` (0,1,1), then in styles.css and defaults of the
// elements in foundation.css since families 40 and 41, came before the palette's rules and lost to
// them; written first now, the field's border and the options' hover
// are restated under those states, at a higher specificity. The field's border is three longhands
// (`border: 0` then its bottom side): two shorthands of one variant do not keep their order.
const backdropClass = "fixed z-[100] inset-0 flex items-start justify-center pt-[min(16vh,8rem)] px-[1rem] pb-[1rem] overflow-y-auto bg-overlay [backdrop-filter:blur(4px)] [@media(max-width:760px)]:pt-[5.5rem] [@media(max-width:760px)]:px-[0.65rem] [@media(max-width:760px)]:pb-[0.65rem]";
const paletteClass = [
  "w-[min(100%,42rem)] overflow-hidden text-fg bg-surface border border-edge-control rounded-lg [box-shadow:var(--ob-shadow-overlay)]",
  "[&>input]:w-full [&>input]:min-h-[3.8rem] [&>input]:py-[0.9rem] [&>input]:px-[1.1rem] [&>input]:text-fg [&>input]:bg-surface [&>input]:[border-radius:0] [&>input]:text-[1rem]",
  "[&>input]:[border-width:0_0_1px] [&>input]:[border-style:none_none_solid] [&>input]:[border-color:currentcolor_currentcolor_var(--ob-color-border-subtle)]",
  "[&>input:hover]:[border-color:currentcolor_currentcolor_var(--ob-color-border-subtle)] [&>input:focus]:[border-color:currentcolor_currentcolor_var(--ob-color-border-subtle)]",
  "[&>input:focus-visible]:[outline-offset:-3px]",
].join(" ");
const resultsClass = "grid gap-[0.25rem] max-h-[min(55vh,26rem)] p-[0.55rem] overflow-y-auto";
const optionClass = [
  "flex items-center justify-between gap-[1rem] w-full min-h-[3.5rem] py-[0.65rem] px-[0.75rem] text-fg text-left bg-transparent border border-transparent rounded-sm",
  "[&>span:first-child]:grid [&>span:first-child]:gap-[0.12rem] [&_strong]:text-[0.9rem] [&_strong]:font-[650] [&_small]:text-fg-tertiary [&_small]:text-[0.78rem]",
  "[&:hover]:text-accent-ink [&:hover]:bg-accent-subtle [&:hover]:[border-color:color-mix(in_srgb,var(--ob-color-accent)_25%,transparent)]",
  "aria-selected:text-accent-ink aria-selected:bg-accent-subtle aria-selected:[border-color:color-mix(in_srgb,var(--ob-color-accent)_25%,transparent)]",
].join(" ");
const emptyClass = "py-[1.2rem] px-[0.8rem] text-fg-tertiary text-[0.88rem]";
const footerClass = "flex items-center flex-wrap [gap:0.55rem_1rem] py-[0.7rem] px-[0.85rem] text-fg-tertiary bg-surface-muted border-t border-t-edge text-[0.72rem] [@media(max-width:760px)]:[gap:0.4rem_0.7rem]";
const closeClass = "ml-auto min-h-0 py-[0.25rem] px-[0.55rem] text-fg-secondary bg-transparent border-edge text-[0.75rem] leading-[inherit]";

export interface AppCommand {
  id: string;
  label: string;
  detail: string;
  run: () => void;
}

export interface AppCommandPaletteProps {
  /** Already filtered by the application, which owns the index and the search rules. */
  commands: AppCommand[];
  query: string;
  onQueryChange: (query: string) => void;
  onClose: () => void;
  labels: {
    title: string;
    query: string;
    placeholder: string;
    results: string;
    empty: string;
    navigateHint: string;
    selectHint: string;
    closeHint: string;
    closeButton: string;
  };
  /** Decorative icon at the end of each option. */
  optionIcon?: ReactNode;
}

/** A modal command palette: combobox + listbox, arrow keys, Enter runs, Escape and backdrop close. */
export function AppCommandPalette({ commands, query, onQueryChange, onClose, labels, optionIcon }: AppCommandPaletteProps) {
  const [active, setActive] = useState(0);
  const input = useRef<HTMLInputElement>(null);

  useEffect(() => { input.current?.focus(); }, []);
  useEffect(() => { setActive(0); }, [query]);

  function run(command: AppCommand | undefined) {
    if (!command) return;
    command.run();
    onClose();
  }

  function handleKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.key === "Escape") {
      event.preventDefault();
      onClose();
    } else if (event.key === "ArrowDown") {
      event.preventDefault();
      setActive((index) => Math.min(index + 1, commands.length - 1));
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      setActive((index) => Math.max(index - 1, 0));
    } else if (event.key === "Enter") {
      event.preventDefault();
      run(commands[active]);
    } else if (event.key === "Tab") {
      const focusable = Array.from(event.currentTarget.querySelectorAll<HTMLElement>("input:not([disabled]), button:not([disabled])"));
      const first = focusable[0];
      const last = focusable[focusable.length - 1];
      if (event.shiftKey && document.activeElement === first) {
        event.preventDefault();
        last?.focus();
      } else if (!event.shiftKey && document.activeElement === last) {
        event.preventDefault();
        first?.focus();
      }
    }
  }

  return (
    <div className={backdropClass} onMouseDown={(event) => { if (event.target === event.currentTarget) onClose(); }}>
      <section className={paletteClass} role="dialog" aria-modal="true" aria-labelledby="command-palette-title" onKeyDown={handleKeyDown}>
        <h2 id="command-palette-title" className={visuallyHiddenClass}>{labels.title}</h2>
        <Label className={visuallyHiddenClass} htmlFor="command-palette-query">{labels.query}</Label>
        <Input
          ref={input}
          id="command-palette-query"
          type="search"
          role="combobox"
          aria-autocomplete="list"
          aria-expanded="true"
          aria-controls="command-palette-results"
          aria-activedescendant={commands[active] ? `command-${commands[active].id}` : undefined}
          autoComplete="off"
          spellCheck={false}
          placeholder={labels.placeholder}
          value={query}
          onChange={(event) => onQueryChange(event.target.value)}
        />
        <div id="command-palette-results" className={resultsClass} role="listbox" aria-label={labels.results}>
          {commands.length ? commands.map((command, index) => (
            <button
              key={command.id}
              id={`command-${command.id}`}
              type="button"
              role="option"
              aria-selected={active === index}
              className={optionClass}
              onMouseEnter={() => setActive(index)}
              onClick={() => run(command)}
            >
              <span>
                <strong>{command.label}</strong>
                <small>{command.detail}</small>
              </span>
              {optionIcon}
            </button>
          )) : <p className={emptyClass}>{labels.empty}</p>}
        </div>
        <footer className={footerClass}>
          <span>{labels.navigateHint}</span>
          <span>{labels.selectHint}</span>
          <span>{labels.closeHint}</span>
          <Button variant="ghost" className={closeClass} onClick={onClose}>{labels.closeButton}</Button>
        </footer>
      </section>
    </div>
  );
}
