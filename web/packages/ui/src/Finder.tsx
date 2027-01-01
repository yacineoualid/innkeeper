// SPDX-License-Identifier: Apache-2.0

import * as RadixDialog from "@radix-ui/react-dialog";
import { ArrowLeft, ChevronRight, Search, X } from "lucide-react";
import {
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
  type RefObject,
  useEffect,
  useId,
  useRef,
  useState,
} from "react";
import { cx } from "./cx.ts";

/** Something that was found, or that can be done. */
export interface FinderItem {
  id: string;
  label: string;
  icon: ReactNode;
  /** How it is with it, or whose it is. */
  hint?: ReactNode;
  tone?: "danger";
  /** Where it leads, so that it can be opened in a new tab. */
  href?: string;
  /** Where in the label the words stand that were typed: from, and to. */
  marks?: readonly (readonly [number, number])[];
  /** What the arrow beside it shows, such as "What you can do with shop". */
  into?: string;
  /**
   * It was found for other words, and stays until there is an answer to these. Enter waits for that, unless
   * somebody has chosen it.
   */
  old?: boolean;
}

export interface FinderGroup {
  label: string;
  items: FinderItem[];
}

function Marked({ label, marks = [] }: Pick<FinderItem, "label" | "marks">) {
  const parts: ReactNode[] = [];
  let at = 0;
  for (const [from, to] of marks) {
    if (from < at || to <= from) continue;
    parts.push(label.slice(at, from));
    parts.push(
      <mark
        key={from}
        className="bg-transparent font-bold text-inherit underline decoration-primary-fg decoration-2 underline-offset-4"
      >
        {label.slice(from, to)}
      </mark>,
    );
    at = to;
  }
  return (
    <>
      {parts}
      {label.slice(at)}
    </>
  );
}

const key = "rounded-sm border border-line px-1.5 font-mono text-xs";

function Keys({ into, inside }: { into: boolean; inside: boolean }) {
  const keys = [
    ["↑ ↓", "choose"],
    ["Enter", "opens it"],
    ...(into ? [["→", "what you can do with it"]] : []),
    ...(inside ? [["⌫", "back to everything"]] : []),
    ["Esc", "closes"],
  ] as const;
  return (
    <div
      aria-hidden
      className="flex flex-wrap gap-x-5 gap-y-1.5 border-t border-line px-5 py-3 text-xs text-fg-muted max-sm:hidden pointer-coarse:hidden"
    >
      {keys.map(([k, does]) => (
        <span key={k} className="inline-flex items-center gap-1.5">
          <kbd className={key}>{k}</kbd>
          {does}
        </span>
      ))}
    </div>
  );
}

const round =
  "grid size-11 shrink-0 place-items-center rounded-md text-fg-muted hover:bg-track hover:text-fg focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus";

/**
 * One field for everything: whoever types sees what fits, chooses with the arrow keys, and opens it with
 * Enter. The focus stays in the field. On a phone it takes the whole screen. What is found, and what comes of
 * choosing it, is up to whoever uses it.
 */
export function Finder({
  open,
  onOpenChange,
  title,
  placeholder,
  words,
  onWords,
  inside,
  onLeave,
  groups,
  busy = false,
  early: given,
  said,
  children,
  onChoose,
  onInto,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** What the field is for, for whoever does not see it. */
  title: string;
  placeholder: string;
  words: string;
  onWords: (words: string) => void;
  /** Something in which somebody looks, such as one customer. */
  inside?: string;
  onLeave?: () => void;
  groups: FinderGroup[];
  /** More may come. */
  busy?: boolean;
  /**
   * Keeps for what somebody has pressed Enter before it was found. Give one to a finder that takes the place of
   * another, so that it knows of that, too.
   */
  early?: RefObject<string>;
  /** What is read out when something else is found, such as "7 results". */
  said: string;
  /** Something to say above all, such as that something did not work. */
  children?: ReactNode;
  onChoose: (item: FinderItem) => void;
  onInto?: (item: FinderItem) => void;
}) {
  const id = useId();
  const field = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const items = groups.flatMap((g) => g.items);
  // Whoever has chosen one keeps it, also if others come before it. Else it is the first.
  const [chosen, setChosen] = useState<{ id: string; of: string }>();
  const of = `${inside ?? ""}\n${words}`;
  const at = Math.max(
    0,
    items.findIndex((i) => chosen?.of === of && i.id === chosen.id),
  );
  const here = items[at];
  const optionId = (i: FinderItem) => `${id}-${i.id}`;
  const hereId = here && optionId(here);
  // biome-ignore lint/correctness/useExhaustiveDependencies: again for each one that is chosen
  useEffect(() => {
    list.current?.querySelector("[aria-selected=true]")?.scrollIntoView?.({ block: "nearest" });
  }, [hereId]);

  // Whoever types fast presses Enter before there is anything. It counts once the list is there.
  const own = useRef("");
  const early = given ?? own;
  useEffect(() => {
    if (busy || !here || early.current !== of) return;
    early.current = "";
    onChoose(here);
  });

  const go = (to: number) => {
    const next = items[(to + items.length) % items.length];
    if (next) setChosen({ id: next.id, of });
  };
  const into = (item: FinderItem) => {
    onInto?.(item);
    field.current?.focus();
  };
  function press(e: KeyboardEvent<HTMLInputElement>) {
    // Enter ends a word in some languages.
    if (e.nativeEvent.isComposing) return;
    const atEnd = e.currentTarget.selectionStart === words.length;
    switch (e.key) {
      case "ArrowDown":
      case "ArrowUp":
        e.preventDefault();
        go(at + (e.key === "ArrowDown" ? 1 : -1));
        break;
      case "Enter":
        e.preventDefault();
        if (!here || (here.old && chosen?.of !== of)) {
          if (busy) early.current = of;
          break;
        }
        // As with every link.
        if ((e.ctrlKey || e.metaKey) && here.href) window.open(here.href, "_blank", "noopener");
        else onChoose(here);
        break;
      case "ArrowRight":
        if (!here?.into || !atEnd || e.shiftKey) break;
        e.preventDefault();
        into(here);
        break;
      case "Backspace":
        if (words === "" && inside) onLeave?.();
        break;
    }
  }
  function click(e: MouseEvent, item: FinderItem) {
    if (item.href && (e.ctrlKey || e.metaKey || e.shiftKey)) return;
    e.preventDefault();
    onChoose(item);
  }

  return (
    <RadixDialog.Root open={open} onOpenChange={onOpenChange}>
      <RadixDialog.Portal>
        <RadixDialog.Overlay className="fixed inset-0 z-50 bg-black/45 max-sm:hidden" />
        <RadixDialog.Content
          aria-describedby={undefined}
          // Over something else that is open, Radix does not hear the keys at once. Here they count from the start.
          onEscapeKeyDown={(e) => e.preventDefault()}
          onKeyDown={(e) => {
            if (e.key === "Escape" && !e.nativeEvent.isComposing) onOpenChange(false);
          }}
          onOpenAutoFocus={(e) => {
            e.preventDefault();
            field.current?.focus();
          }}
          className="fixed z-50 flex flex-col overflow-hidden bg-raised text-fg focus:outline-none max-sm:inset-0 sm:top-[min(5.5rem,10dvh)] sm:left-1/2 sm:max-h-[calc(100dvh-min(5.5rem,10dvh)-1rem)] sm:w-[min(42.5rem,calc(100vw-2rem))] sm:-translate-x-1/2 sm:rounded-xl sm:border sm:border-line sm:shadow-lg"
        >
          <RadixDialog.Title className="sr-only">{title}</RadixDialog.Title>
          <div className="flex shrink-0 items-center gap-1 border-b border-line px-2 py-1.5 sm:ps-5">
            <RadixDialog.Close aria-label="Close" className={cx(round, "text-fg sm:hidden")}>
              <ArrowLeft aria-hidden size={20} className="rtl:-scale-x-100" />
            </RadixDialog.Close>
            <Search aria-hidden size={20} className="me-2 shrink-0 max-sm:hidden" />
            {inside && (
              <button
                type="button"
                onClick={() => {
                  onLeave?.();
                  field.current?.focus();
                }}
                aria-label={`Leave ${inside}`}
                className="me-1 inline-flex min-h-9 max-w-[45%] shrink-0 items-center gap-2 rounded-md bg-primary-soft px-3 text-sm font-semibold text-primary-fg focus-visible:outline-2 focus-visible:outline-focus"
              >
                <span className="truncate">{inside}</span>
                <X aria-hidden size={16} className="shrink-0" />
              </button>
            )}
            <input
              ref={field}
              type="text"
              role="combobox"
              aria-label={title}
              aria-expanded
              aria-controls={`${id}-list`}
              aria-activedescendant={hereId}
              aria-autocomplete="list"
              autoComplete="off"
              autoCapitalize="none"
              autoCorrect="off"
              spellCheck={false}
              enterKeyHint="go"
              maxLength={200}
              placeholder={placeholder}
              value={words}
              onChange={(e) => onWords(e.target.value)}
              onKeyDown={press}
              className="min-h-13 min-w-0 flex-1 rounded-md bg-transparent px-1 text-lg placeholder:text-fg-muted focus:outline-none"
            />
            {words !== "" && (
              <button
                type="button"
                aria-label="Clear"
                onClick={() => {
                  onWords("");
                  field.current?.focus();
                }}
                className={cx(round, "sm:hidden")}
              >
                <X aria-hidden size={20} />
              </button>
            )}
            <RadixDialog.Close aria-label="Close" className={cx(round, "max-sm:hidden")}>
              <X aria-hidden size={20} />
            </RadixDialog.Close>
          </div>
          {children && <div className="shrink-0 px-5 pt-4 text-sm">{children}</div>}
          <p role="status" className="sr-only">
            {said}
          </p>
          {items.length === 0 && busy && (
            <p aria-hidden className="px-5 py-4 text-sm text-fg-muted">
              Looking…
            </p>
          )}
          {/* On a phone, half of it is behind the keyboard: the last ones can come up from there. */}
          <div
            ref={list}
            id={`${id}-list`}
            role="listbox"
            aria-label={title}
            className="flex min-h-0 flex-1 flex-col gap-2 overflow-y-auto p-2.5 empty:hidden max-sm:pb-[50dvh]"
          >
            {groups.map((g, n) => (
              // biome-ignore lint/a11y/useSemanticElements: a fieldset cannot be in a list box
              <div key={g.label} role="group" aria-labelledby={`${id}-group-${n}`}>
                <p
                  id={`${id}-group-${n}`}
                  className="px-3 py-1.5 text-xs font-medium text-fg-muted"
                >
                  {g.label}
                </p>
                {g.items.map((i) => (
                  <a
                    key={i.id}
                    id={optionId(i)}
                    role="option"
                    aria-selected={i === here}
                    tabIndex={-1}
                    href={i.href}
                    onClick={(e) => click(e, i)}
                    onPointerMove={() => i !== here && setChosen({ id: i.id, of })}
                    className={cx(
                      "flex min-h-11.5 cursor-pointer items-center gap-3 rounded-lg px-3 py-1.5 text-fg no-underline forced-colors:aria-selected:outline-2",
                      i === here && "bg-primary-soft",
                    )}
                  >
                    <span aria-hidden className="shrink-0 text-primary-fg [&>svg]:size-5">
                      {i.icon}
                    </span>
                    <span className="flex min-w-0 flex-1 flex-col sm:flex-row sm:items-center sm:justify-between sm:gap-4">
                      <span className="min-w-0 font-medium [overflow-wrap:anywhere]">
                        <Marked label={i.label} marks={i.marks} />
                      </span>
                      {i.hint && (
                        <span
                          className={cx(
                            "min-w-0 text-sm sm:max-w-[72%] sm:shrink-0 sm:text-end",
                            i.tone === "danger" ? "text-danger-fg" : "text-fg-muted",
                          )}
                        >
                          {/* So that it is not read as one word with the name. */}
                          <span className="sr-only">, </span>
                          {i.hint}
                        </span>
                      )}
                    </span>
                    {i.into && (
                      // By keyboard, it is the arrow key.
                      <span
                        aria-hidden
                        title={i.into}
                        onClick={(e) => {
                          e.preventDefault();
                          e.stopPropagation();
                          into(i);
                        }}
                        className="-my-1.5 -me-2 grid size-11 shrink-0 place-items-center rounded-md text-fg-muted hover:bg-track hover:text-fg"
                      >
                        <ChevronRight size={18} className="rtl:-scale-x-100" />
                      </span>
                    )}
                  </a>
                ))}
              </div>
            ))}
          </div>
          <Keys into={items.some((i) => i.into)} inside={!!inside} />
        </RadixDialog.Content>
      </RadixDialog.Portal>
    </RadixDialog.Root>
  );
}

/** What opens the finder beside the menu: it looks like the field that comes. */
export function FinderField({
  label,
  shortcut,
  onOpen,
  onNear,
}: {
  label: string;
  /** The keys that do the same, such as "Ctrl K". */
  shortcut?: string;
  onOpen: () => void;
  /** Somebody may open it soon. */
  onNear?: () => void;
}) {
  return (
    <button
      type="button"
      aria-haspopup="dialog"
      aria-keyshortcuts={shortcut?.replace("Ctrl ", "Control+").replace("⌘ ", "Meta+")}
      onClick={onOpen}
      onFocus={onNear}
      onPointerEnter={onNear}
      className="flex min-h-11 w-full items-center gap-2.5 rounded-lg border border-line-strong bg-surface px-3 text-sm text-fg-muted hover:text-fg focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
    >
      <Search aria-hidden size={18} className="shrink-0" />
      <span className="min-w-0 flex-1 truncate text-start">{label}</span>
      {shortcut && (
        <kbd aria-hidden className={cx(key, "shrink-0")}>
          {shortcut}
        </kbd>
      )}
    </button>
  );
}
