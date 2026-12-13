// SPDX-License-Identifier: Apache-2.0

import { LoaderCircle } from "lucide-react";
import type { ComponentProps, ReactNode } from "react";
import { cx } from "./cx.ts";

const variants = {
  primary: "bg-primary text-on-primary hover:bg-primary-hover",
  secondary: "border border-line-strong bg-surface text-fg hover:bg-canvas",
  ghost: "text-fg hover:bg-canvas",
  danger: "bg-danger text-on-danger hover:bg-danger-hover",
};

const sizes = {
  sm: "gap-1.5 px-3 py-1.5 text-sm",
  md: "gap-2 px-4 py-2.5",
};

export type ButtonVariant = keyof typeof variants;
export type ButtonSize = keyof typeof sizes;

/**
 * The classes of a button, for links that look like one. Danger is a
 * separate, brighter red than the primary claret, so "Save" and "Delete"
 * never look alike.
 */
export function buttonClasses({
  variant = "secondary",
  size = "sm",
}: {
  variant?: ButtonVariant;
  size?: ButtonSize;
} = {}): string {
  return cx(
    "inline-flex items-center justify-center rounded-md font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus disabled:cursor-not-allowed disabled:opacity-60 aria-disabled:cursor-not-allowed aria-disabled:opacity-60",
    variants[variant],
    sizes[size],
  );
}

/** A button. While busy it shows a spinner and is disabled. */
export function Button({
  variant = "secondary",
  size = "sm",
  busy,
  disabled,
  className,
  children,
  ...button
}: {
  variant?: ButtonVariant;
  size?: ButtonSize;
  busy?: boolean;
  children: ReactNode;
} & ComponentProps<"button">) {
  return (
    <button
      type="button"
      {...button}
      disabled={busy || disabled}
      aria-busy={busy || undefined}
      className={cx(buttonClasses({ variant, size }), className)}
    >
      {busy && (
        <LoaderCircle
          aria-hidden
          size={size === "md" ? 16 : 14}
          className="animate-spin motion-reduce:animate-none"
        />
      )}
      {children}
    </button>
  );
}

/** The main button of a form: it submits the form. */
export function PrimaryButton(
  props: { busy?: boolean; children: ReactNode } & ComponentProps<"button">,
) {
  return <Button type="submit" variant="primary" size="md" {...props} />;
}
