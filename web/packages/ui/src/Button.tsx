// SPDX-License-Identifier: Apache-2.0

import { LoaderCircle } from "lucide-react";
import type { ComponentProps, ReactNode } from "react";
import { cx } from "./cx.ts";

const variants = {
  primary: "border border-transparent bg-primary text-on-primary hover:bg-primary-hover",
  secondary: "border border-line bg-surface text-fg hover:border-line-strong",
  ghost: "border border-transparent text-fg hover:bg-track",
  // On a page, it is quiet. In a dialog, where it is what one came for, it is filled.
  danger:
    "border border-danger-fg text-danger-fg hover:bg-danger-soft in-[[role=dialog]]:border-transparent in-[[role=dialog]]:bg-danger in-[[role=dialog]]:text-on-danger in-[[role=dialog]]:hover:bg-danger-hover",
};

const sizes = {
  sm: "gap-1.5 px-3.5 py-1.5 text-sm",
  md: "gap-2 px-5 py-2.5 text-sm",
  // For the one button of a page that asks one thing.
  lg: "gap-2 px-7 py-3.5 text-base",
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
    "inline-flex items-center justify-center rounded-md font-semibold transition-colors pointer-coarse:min-h-11 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus disabled:cursor-not-allowed disabled:opacity-60 aria-disabled:cursor-not-allowed aria-disabled:opacity-60",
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
