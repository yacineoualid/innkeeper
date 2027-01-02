// SPDX-License-Identifier: Apache-2.0

import { Check, Ellipsis, Upload } from "lucide-react";
import { type DragEvent, type ReactNode, useState } from "react";
import { cx } from "./cx.ts";

// What one sees while something is being made (ADR-0081).

const hole = "M56 82A22 22 0 1 1 100 82A22 22 0 1 1 56 82ZM63 118H93L101 184H55Z";

/** The door of the logo, whose light comes on as something is being made. Without a label, it is decoration. */
export function LitDoor({
  light,
  label,
  className = "h-60",
}: {
  /** From 0, dark, to 1. */
  light: number;
  label?: string;
  className?: string;
}) {
  const door = (
    <svg viewBox="0 0 156 216" aria-hidden className="h-full">
      <path className="fill-primary" d="M6 210V78A72 72 0 0 1 150 78V210Z" />
      <path className="fill-canvas" d={hole} />
      <path
        className="fill-lamp transition-opacity duration-700 motion-reduce:transition-none"
        style={{ opacity: Math.min(1, Math.max(0, light)) }}
        d={hole}
      />
    </svg>
  );
  return label ? (
    <div role="img" aria-label={label} className={cx("shrink-0", className)}>
      {door}
    </div>
  ) : (
    <div aria-hidden className={cx("shrink-0", className)}>
      {door}
    </div>
  );
}

export type StepState = "done" | "now" | "waits" | "later";

export interface Step {
  id: string;
  name: string;
  /** "waits" is for a step that only the person can do. */
  state: StepState;
  /** What else there is to say of it, in a few words. */
  note?: ReactNode;
}

const marks: Record<StepState, string> = {
  done: "bg-success-soft text-success-fg",
  now: "border-2 border-primary-fg text-primary-fg",
  waits: "bg-lamp text-on-lamp",
  later: "border-2 border-line text-fg-muted",
};
const said: Record<StepState, string> = {
  done: "Done: ",
  now: "Now: ",
  waits: "Waits for you: ",
  later: "To come: ",
};

/** The steps by which something is made, one below the other. A step is done once whoever does it says so. */
export function Steps({
  label,
  steps,
  says = said,
}: {
  label: string;
  steps: Step[];
  /** What is read out in front of each, in another language than English. */
  says?: Record<StepState, string>;
}) {
  return (
    <ol aria-label={label} className="divide-y divide-line border-y border-line">
      {steps.map((s) => {
        const near = s.state === "now" || s.state === "waits";
        return (
          <li
            key={s.id}
            aria-current={near ? "step" : undefined}
            className={cx(
              "flex min-h-12 items-center gap-3.5 py-2",
              s.state === "later" && "text-fg-muted",
            )}
          >
            <span
              aria-hidden
              className={cx("grid size-6 shrink-0 place-items-center rounded-full", marks[s.state])}
            >
              {s.state === "done" && <Check size={14} strokeWidth={3} />}
              {s.state === "now" && <Ellipsis size={14} strokeWidth={3} />}
              {s.state === "waits" && <span className="text-sm font-bold">!</span>}
            </span>
            <span className={cx("shrink-0", near ? "font-semibold" : "font-medium")}>
              <span className="sr-only">{says[s.state]}</span>
              {s.name}
            </span>
            {s.note && (
              <span
                className={cx(
                  "min-w-0 flex-1 text-end text-sm text-fg-muted [overflow-wrap:anywhere]",
                  // A phone has no room for what one need not know.
                  !near && "max-sm:hidden",
                )}
              >
                {s.note}
              </span>
            )}
          </li>
        );
      })}
    </ol>
  );
}

/** A place on which files can be dropped. Its buttons are for everybody who chooses them in another way. */
export function DropZone({
  title,
  hint,
  onDrop,
  children,
}: {
  title: string;
  hint?: string;
  onDrop: (data: DataTransfer) => void;
  children: ReactNode;
}) {
  const [over, setOver] = useState(false);
  const files = (e: DragEvent) => e.dataTransfer.types.includes("Files");
  return (
    // The buttons in it do the same by keyboard, and by touch.
    <section
      aria-label={title}
      onDragOver={(e) => {
        if (!files(e)) return;
        e.preventDefault();
        setOver(true);
      }}
      onDragLeave={() => setOver(false)}
      onDrop={(e) => {
        if (!files(e)) return;
        e.preventDefault();
        setOver(false);
        onDrop(e.dataTransfer);
      }}
      className={cx(
        "flex flex-col items-center gap-3 rounded-xl border-2 border-dashed px-6 py-8 text-center",
        over ? "border-primary-fg bg-primary-soft" : "border-line-strong bg-canvas",
      )}
    >
      <Upload aria-hidden size={32} strokeWidth={1.5} className="text-primary-fg" />
      <div>
        <p className="text-base font-semibold">{title}</p>
        {hint && <p className="mt-0.5 text-sm text-fg-muted">{hint}</p>}
      </div>
      <div className="flex flex-wrap justify-center gap-2.5">{children}</div>
    </section>
  );
}

/** How far something is that the browser or a server is at, such as an upload. */
export function Progress({
  label,
  done,
  all,
  children,
}: {
  label: string;
  done: number;
  all: number;
  /** The same in words, such as "12 of 40 MB". */
  children: string;
}) {
  const percent = all > 0 ? Math.min(100, Math.floor((done * 100) / all)) : 0;
  return (
    <div className="flex flex-col gap-2">
      <div aria-hidden className="flex items-baseline justify-between gap-3 text-sm">
        <span className="font-medium">{label}</span>
        <span className="text-fg-muted tabular-nums">{children}</span>
      </div>
      <div
        role="progressbar"
        aria-label={label}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent}
        aria-valuetext={children}
        className="h-2 overflow-hidden rounded-full bg-track"
      >
        <div
          className="h-full bg-primary-fg transition-[width] motion-reduce:transition-none"
          style={{ width: `${percent}%` }}
        />
      </div>
    </div>
  );
}

/** What only the person can do, on the lamp: a title, a sentence, and what they need for it. */
export function OnLamp({
  title,
  level: Title = "h2",
  children,
}: {
  title: string;
  level?: "h2" | "h3";
  children: ReactNode;
}) {
  return (
    <section
      aria-label="Needs you"
      className="flex flex-col gap-4 rounded-xl border border-transparent bg-lamp px-5 py-5 text-on-lamp sm:px-6"
    >
      <Title className="text-lg font-semibold">{title}</Title>
      {children}
    </section>
  );
}

/** The look of a second button on the lamp. */
export const lampButton =
  "inline-flex min-h-11 items-center justify-center gap-2 rounded-md border border-on-lamp/40 px-4 py-2 text-sm font-semibold transition-colors hover:border-on-lamp focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-on-lamp disabled:opacity-60";
