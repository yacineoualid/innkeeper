// SPDX-License-Identifier: Apache-2.0

import { type ComponentProps, type ReactNode, useId } from "react";
import { cx } from "./cx.ts";

const control =
  "min-h-10 rounded-md border border-line-strong bg-surface px-3 py-2 text-sm text-fg outline-none focus-visible:ring-2 focus-visible:ring-focus disabled:opacity-60 aria-invalid:border-danger-fg aria-invalid:ring-1 aria-invalid:ring-danger-fg pointer-coarse:min-h-11 pointer-coarse:text-base";

/** The ids of a control's hint and error, for aria-describedby. */
function describedBy(id: string, hint?: string, error?: string): string | undefined {
  const ids = [hint && `${id}-hint`, error && `${id}-error`].filter(Boolean);
  return ids.length ? ids.join(" ") : undefined;
}

/** The hint and error lines under a control. */
function Help({ id, hint, error }: { id: string; hint?: string; error?: string }) {
  return (
    <>
      {hint && (
        <p id={`${id}-hint`} className="text-xs text-fg-muted">
          {hint}
        </p>
      )}
      {error && (
        <p id={`${id}-error`} className="text-xs font-medium text-danger-fg">
          {error}
        </p>
      )}
    </>
  );
}

/** A labelled text input, with an optional hint and error. */
export function Field({
  id: givenId,
  label,
  hint,
  error,
  className,
  ...input
}: { label: string; hint?: string; error?: string } & ComponentProps<"input">) {
  const generated = useId();
  const id = givenId ?? generated;
  return (
    <div className={cx("flex flex-col gap-1.5", className)}>
      <label htmlFor={id} className="text-sm font-medium">
        {label}
      </label>
      <input
        id={id}
        aria-describedby={describedBy(id, hint, error)}
        aria-invalid={error ? true : undefined}
        className={control}
        {...input}
      />
      <Help id={id} hint={hint} error={error} />
    </div>
  );
}

/** A labelled text area. Its class adds to the look of the area itself, such as a font for code. */
export function TextArea({
  id: givenId,
  label,
  hint,
  error,
  className,
  ...area
}: { label: string; hint?: string; error?: string } & ComponentProps<"textarea">) {
  const generated = useId();
  const id = givenId ?? generated;
  return (
    <div className="flex flex-col gap-1.5">
      <label htmlFor={id} className="text-sm font-medium">
        {label}
      </label>
      <textarea
        id={id}
        aria-describedby={describedBy(id, hint, error)}
        aria-invalid={error ? true : undefined}
        className={cx(control, className)}
        {...area}
      />
      <Help id={id} hint={hint} error={error} />
    </div>
  );
}

/** A labelled drop-down list. */
export function SelectField({
  id: givenId,
  label,
  hint,
  error,
  className,
  children,
  ...select
}: {
  label: string;
  hint?: string;
  error?: string;
  children: ReactNode;
} & ComponentProps<"select">) {
  const generated = useId();
  const id = givenId ?? generated;
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <label htmlFor={id} className="text-sm font-medium">
        {label}
      </label>
      <select
        id={id}
        aria-describedby={describedBy(id, hint, error)}
        aria-invalid={error ? true : undefined}
        className={cx(control, className)}
        {...select}
      >
        {children}
      </select>
      <Help id={id} hint={hint} error={error} />
    </div>
  );
}

/** A labelled checkbox, with optional lines of help and error under the label. */
export function Checkbox({
  id: givenId,
  label,
  hint,
  error,
  aside,
  ...input
}: {
  label: string;
  hint?: string;
  error?: string;
  /** Shown at the end of the line, such as a price. */
  aside?: ReactNode;
} & Omit<ComponentProps<"input">, "type">) {
  const generated = useId();
  const id = givenId ?? generated;
  return (
    <div className="flex items-start gap-2">
      <input
        id={id}
        type="checkbox"
        aria-describedby={describedBy(id, hint, error)}
        aria-invalid={error ? true : undefined}
        className="mt-0.5 size-4 shrink-0 accent-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus disabled:opacity-60"
        {...input}
      />
      <div className="flex min-w-0 flex-1 flex-col">
        <label htmlFor={id} className="text-sm break-words">
          {label}
        </label>
        <Help id={id} hint={hint} error={error} />
      </div>
      {aside && <div className="shrink-0 text-sm">{aside}</div>}
    </div>
  );
}

export interface Choice<T> {
  value: T;
  label: string;
  hint?: string;
  /** Shown at the end of the choice, such as a price or a badge. */
  aside?: ReactNode;
  /** Above the words, in tiles. Before them, in a door, if the choices are large. */
  icon?: ReactNode;
  disabled?: boolean;
}

/**
 * A group of radio buttons drawn as cards, with a legend; each choice can have
 * a line of help. The arrow keys move between choices, as with any radios.
 */
export function ChoiceGroup<T extends string | number>({
  legend,
  hideLegend = false,
  name,
  choices,
  value,
  onChange,
  layout = "stack",
  large = false,
}: {
  legend: string;
  /** What it is for stands above it already. */
  hideLegend?: boolean;
  name: string;
  choices: Choice<T>[];
  value: T;
  onChange: (value: T) => void;
  /**
   * "grid" puts the choices side by side on wider screens; "tiles" does so with large ones, and "chips" one after
   * the other, for names that say it all. "large" is for a question that has the page to itself.
   */
  layout?: "stack" | "grid" | "tiles" | "chips" | "large";
  /** The legend is a question of its own on the page. */
  large?: boolean;
}) {
  const id = useId();
  return (
    <fieldset>
      <legend
        className={
          hideLegend ? "sr-only" : large ? "mb-3 text-lg font-semibold" : "mb-2 text-sm font-medium"
        }
      >
        {legend}
      </legend>
      <div
        className={cx(
          layout === "chips" ? "flex flex-wrap gap-2.5" : "grid gap-2",
          layout === "grid" && "sm:grid-cols-[repeat(auto-fit,minmax(11rem,1fr))]",
          layout === "tiles" && "gap-3.5 sm:grid-cols-[repeat(auto-fit,minmax(15rem,1fr))]",
          layout === "large" && "gap-3",
        )}
      >
        {choices.map((c) => {
          const inputId = `${id}-${c.value}`;
          return (
            <label
              key={c.value}
              htmlFor={inputId}
              className={cx(
                "group flex cursor-pointer gap-3 rounded-lg border border-line bg-surface hover:border-line-strong has-[:checked]:border-primary-fg has-[:checked]:bg-primary-soft has-[:checked]:ring-1 has-[:checked]:ring-primary-fg has-[:disabled]:cursor-not-allowed has-[:disabled]:opacity-60 has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-focus",
                layout === "tiles"
                  ? "relative flex-col p-5 max-sm:flex-row max-sm:items-center max-sm:gap-4 max-sm:px-4 max-sm:py-3"
                  : layout === "chips"
                    ? "min-h-10 items-center rounded-full px-4 py-1.5 pointer-coarse:min-h-11"
                    : layout === "large"
                      ? "items-center gap-5 rounded-2xl px-5 py-4 max-sm:gap-3.5 max-sm:px-4"
                      : "items-start px-4 py-3",
              )}
            >
              {c.icon && (
                <span
                  aria-hidden
                  className={
                    layout === "large"
                      ? "grid h-13 w-11 shrink-0 place-items-center rounded-t-full rounded-b-lg bg-track text-fg group-has-[:checked]:bg-primary group-has-[:checked]:text-on-primary"
                      : "text-primary-fg"
                  }
                >
                  {c.icon}
                </span>
              )}
              <input
                id={inputId}
                type="radio"
                name={`${id}-${name}`}
                checked={value === c.value}
                disabled={c.disabled}
                onChange={() => onChange(c.value)}
                aria-labelledby={`${inputId}-label`}
                aria-describedby={c.hint ? `${inputId}-hint` : undefined}
                className={cx(
                  "size-4 shrink-0 accent-primary outline-none",
                  layout === "tiles"
                    ? "absolute end-5 top-5 max-sm:static max-sm:order-last"
                    : layout === "stack" && "mt-1",
                  layout === "grid" && "mt-1",
                  (layout === "chips" || layout === "large") && "sr-only",
                )}
              />
              <span className="flex min-w-0 flex-1 flex-col">
                <span
                  id={`${inputId}-label`}
                  className={
                    layout === "large" ? "font-semibold sm:text-lg" : "text-sm font-medium"
                  }
                >
                  {c.label}
                </span>{" "}
                {c.hint && (
                  <span
                    id={`${inputId}-hint`}
                    className={cx(
                      "text-fg-muted",
                      layout === "large" ? "max-sm:text-sm" : "text-xs",
                    )}
                  >
                    {c.hint}
                  </span>
                )}
              </span>
              {c.aside && <span className="shrink-0 text-sm">{c.aside}</span>}
            </label>
          );
        })}
      </div>
    </fieldset>
  );
}

/**
 * A small group of radio buttons drawn as joined buttons, for switching
 * between a few options such as monthly or yearly billing.
 */
export function SegmentedControl<T extends string>({
  legend,
  hideLegend,
  name,
  options,
  value,
  onChange,
}: {
  legend: string;
  /** Keeps the legend for screen readers only, when the context shows it. */
  hideLegend?: boolean;
  name: string;
  options: readonly { value: T; label: string; aside?: ReactNode }[];
  value: T;
  onChange: (value: T) => void;
}) {
  const id = useId();
  return (
    <fieldset className="flex flex-col gap-1.5">
      <legend className={hideLegend ? "sr-only" : "mb-1.5 text-sm font-medium"}>{legend}</legend>
      <div className="inline-flex w-fit flex-wrap gap-0.5 rounded-lg bg-track p-1">
        {options.map((o) => (
          <label
            key={o.value}
            className="flex cursor-pointer items-center gap-1.5 rounded-md px-3 py-1.5 text-sm font-medium text-fg-muted ring-line-strong hover:text-fg has-[:checked]:bg-raised has-[:checked]:text-fg has-[:checked]:ring-1 has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-focus pointer-coarse:min-h-10"
          >
            <input
              type="radio"
              name={`${id}-${name}`}
              value={o.value}
              checked={value === o.value}
              onChange={() => onChange(o.value)}
              className="sr-only"
            />
            {o.label}
            {/* Read out as two words. */}
            {o.aside && " "}
            {o.aside}
          </label>
        ))}
      </div>
    </fieldset>
  );
}

/** An on/off switch with a visible label, for settings that apply at once. */
export function Switch({
  label,
  hideLabel = false,
  hint,
  checked,
  onChange,
  disabled,
}: {
  label: string;
  /** What it is for stands beside it already. */
  hideLabel?: boolean;
  hint?: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
  disabled?: boolean;
}) {
  const id = useId();
  return (
    <div className="flex items-start justify-between gap-4">
      <div className={cx("flex flex-col", hideLabel && "sr-only")}>
        <span id={`${id}-label`} className="text-sm font-medium">
          {label}
        </span>{" "}
        {hint && (
          <span id={`${id}-hint`} className="text-xs text-fg-muted">
            {hint}
          </span>
        )}
      </div>
      <button
        type="button"
        role="switch"
        aria-checked={checked}
        aria-labelledby={`${id}-label`}
        aria-describedby={hint ? `${id}-hint` : undefined}
        disabled={disabled}
        onClick={() => onChange(!checked)}
        className="group relative inline-flex h-7 w-12 shrink-0 items-center rounded-full border border-transparent bg-line-strong transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus disabled:cursor-not-allowed disabled:opacity-60 aria-checked:bg-primary"
      >
        <span
          aria-hidden
          className="ms-0.5 size-5.5 rounded-full bg-white shadow-xs transition-transform motion-reduce:transition-none group-aria-checked:translate-x-5 rtl:group-aria-checked:-translate-x-5 forced-colors:bg-[ButtonText]"
        />
      </button>
    </div>
  );
}
