// SPDX-License-Identifier: AGPL-3.0-only

import { LoaderCircle } from "lucide-react";
import { type ComponentProps, type ReactNode, useId } from "react";

/** A labelled text input. */
export function Field({
  label,
  hint,
  ...input
}: { label: string; hint?: string } & ComponentProps<"input">) {
  const id = useId();
  return (
    <div className="flex flex-col gap-1.5">
      <label htmlFor={id} className="text-sm font-medium">
        {label}
      </label>
      <input
        id={id}
        aria-describedby={hint ? `${id}-hint` : undefined}
        className="rounded-md border border-line-strong bg-surface px-3 py-2 text-fg outline-none focus-visible:ring-2 focus-visible:ring-focus disabled:opacity-60"
        {...input}
      />
      {hint && (
        <p id={`${id}-hint`} className="text-xs text-fg-muted">
          {hint}
        </p>
      )}
    </div>
  );
}

/** The main button of a form. While busy it shows a spinner and is disabled. */
export function PrimaryButton({
  busy,
  disabled,
  children,
  ...button
}: { busy?: boolean; children: ReactNode } & ComponentProps<"button">) {
  return (
    <button
      type="submit"
      {...button}
      disabled={busy || disabled}
      aria-busy={busy || undefined}
      className="inline-flex items-center justify-center gap-2 rounded-md bg-primary px-4 py-2.5 font-medium text-on-primary transition-colors hover:bg-primary-hover focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus disabled:cursor-not-allowed disabled:opacity-70"
    >
      {busy && <LoaderCircle aria-hidden size={16} className="animate-spin" />}
      {children}
    </button>
  );
}

/** A message box. Errors are announced to screen readers at once. */
export function Notice({
  tone,
  children,
}: {
  tone: "danger" | "info" | "warning";
  children: ReactNode;
}) {
  const styles = {
    danger: "border-danger bg-danger-soft text-danger-fg",
    info: "border-info bg-info-soft text-info-fg",
    warning: "border-warning bg-warning-soft text-warning-fg",
  }[tone];
  return (
    <div
      role={tone === "danger" ? "alert" : "status"}
      className={`rounded-md border-l-4 px-3 py-2 text-sm ${styles}`}
    >
      {children}
    </div>
  );
}

const buttonStyles = {
  primary: "bg-primary text-on-primary hover:bg-primary-hover",
  secondary: "border border-line-strong bg-surface text-fg hover:bg-canvas",
  danger: "bg-danger text-on-danger hover:bg-danger-hover",
};

/** A button that is not a form's main action. */
export function Button({
  variant = "secondary",
  busy,
  disabled,
  children,
  ...button
}: {
  variant?: keyof typeof buttonStyles;
  busy?: boolean;
  children: ReactNode;
} & ComponentProps<"button">) {
  return (
    <button
      type="button"
      {...button}
      disabled={busy || disabled}
      aria-busy={busy || undefined}
      className={`inline-flex items-center justify-center gap-1.5 rounded-md px-3 py-1.5 text-sm font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus disabled:cursor-not-allowed disabled:opacity-60 ${buttonStyles[variant]}`}
    >
      {busy && <LoaderCircle aria-hidden size={14} className="animate-spin" />}
      {children}
    </button>
  );
}

/** A labelled checkbox, with an optional line of help under the label. */
export function Checkbox({
  label,
  hint,
  ...input
}: { label: string; hint?: string } & Omit<ComponentProps<"input">, "type">) {
  const id = useId();
  return (
    <div className="flex items-start gap-2">
      <input
        id={id}
        type="checkbox"
        aria-describedby={hint ? `${id}-hint` : undefined}
        className="mt-0.5 size-4 shrink-0 accent-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus disabled:opacity-60"
        {...input}
      />
      <div className="flex flex-col">
        <label htmlFor={id} className="text-sm">
          {label}
        </label>
        {hint && (
          <p id={`${id}-hint`} className="text-xs text-fg-muted">
            {hint}
          </p>
        )}
      </div>
    </div>
  );
}

/** A labelled drop-down list. */
export function SelectField({
  label,
  hint,
  children,
  ...select
}: { label: string; hint?: string; children: ReactNode } & ComponentProps<"select">) {
  const id = useId();
  return (
    <div className="flex flex-col gap-1.5">
      <label htmlFor={id} className="text-sm font-medium">
        {label}
      </label>
      <select
        id={id}
        aria-describedby={hint ? `${id}-hint` : undefined}
        className="rounded-md border border-line-strong bg-surface px-3 py-2 text-fg outline-none focus-visible:ring-2 focus-visible:ring-focus disabled:opacity-60"
        {...select}
      >
        {children}
      </select>
      {hint && (
        <p id={`${id}-hint`} className="text-xs text-fg-muted">
          {hint}
        </p>
      )}
    </div>
  );
}

/** A group of radio buttons with a legend; each choice can have a line of help. */
export function ChoiceGroup<T extends string | number>({
  legend,
  name,
  choices,
  value,
  onChange,
}: {
  legend: string;
  name: string;
  choices: { value: T; label: string; hint?: string }[];
  value: T;
  onChange: (value: T) => void;
}) {
  const id = useId();
  return (
    <fieldset className="flex flex-col gap-2">
      <legend className="mb-1 text-sm font-medium">{legend}</legend>
      {choices.map((c) => {
        const inputId = `${id}-${c.value}`;
        return (
          <label
            key={c.value}
            htmlFor={inputId}
            className="flex cursor-pointer items-start gap-3 rounded-md border border-line-strong bg-surface px-3 py-2.5 has-[:checked]:border-primary has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-focus"
          >
            <input
              id={inputId}
              type="radio"
              name={`${id}-${name}`}
              checked={value === c.value}
              onChange={() => onChange(c.value)}
              aria-labelledby={`${inputId}-label`}
              aria-describedby={c.hint ? `${inputId}-hint` : undefined}
              className="mt-1 size-4 shrink-0 accent-primary outline-none"
            />
            <span className="flex flex-col">
              <span id={`${inputId}-label`} className="text-sm font-medium">
                {c.label}
              </span>
              {c.hint && (
                <span id={`${inputId}-hint`} className="text-xs text-fg-muted">
                  {c.hint}
                </span>
              )}
            </span>
          </label>
        );
      })}
    </fieldset>
  );
}

/** A labelled text area. */
export function TextArea({
  label,
  hint,
  ...area
}: { label: string; hint?: string } & ComponentProps<"textarea">) {
  const id = useId();
  return (
    <div className="flex flex-col gap-1.5">
      <label htmlFor={id} className="text-sm font-medium">
        {label}
      </label>
      <textarea
        id={id}
        aria-describedby={hint ? `${id}-hint` : undefined}
        className="rounded-md border border-line-strong bg-surface px-3 py-2 text-fg outline-none focus-visible:ring-2 focus-visible:ring-focus disabled:opacity-60"
        {...area}
      />
      {hint && (
        <p id={`${id}-hint`} className="text-xs text-fg-muted">
          {hint}
        </p>
      )}
    </div>
  );
}
