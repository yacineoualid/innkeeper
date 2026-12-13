// SPDX-License-Identifier: Apache-2.0

import { CircleAlert, CircleCheck, Info, LoaderCircle, TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import { cx } from "./cx.ts";
import type { Tone } from "./tone.ts";

const noticeStyles = {
  danger: "border-danger bg-danger-soft text-danger-fg",
  info: "border-info bg-info-soft text-info-fg",
  success: "border-success bg-success-soft text-success-fg",
  warning: "border-warning bg-warning-soft text-warning-fg",
};

const noticeIcons = {
  danger: CircleAlert,
  info: Info,
  success: CircleCheck,
  warning: TriangleAlert,
};

/**
 * A message box. Errors are announced to screen readers at once; the others
 * politely. With a title, it shows an icon too, so the tone is not told by
 * colour alone.
 */
export function Notice({
  tone,
  title,
  action,
  children,
}: {
  tone: keyof typeof noticeStyles;
  title?: string;
  /** A button or link that fixes or follows up the message. */
  action?: ReactNode;
  children: ReactNode;
}) {
  const Icon = noticeIcons[tone];
  return (
    <div
      role={tone === "danger" ? "alert" : "status"}
      className={cx("rounded-md border-s-4 px-3 py-2 text-sm", noticeStyles[tone])}
    >
      <div className="flex flex-wrap items-start gap-x-3 gap-y-2">
        {title && <Icon aria-hidden size={18} className="mt-px shrink-0" />}
        <div className="min-w-0 flex-1">
          {title && <p className="font-semibold">{title}</p>}
          <div className={title ? "text-fg" : undefined}>{children}</div>
        </div>
        {action && <div className="shrink-0">{action}</div>}
      </div>
    </div>
  );
}

const badgeStyles: Record<Tone | "accent", string> = {
  neutral: "border-line-strong bg-canvas text-fg-muted",
  info: "border-info bg-info-soft text-info-fg",
  success: "border-success bg-success-soft text-success-fg",
  warning: "border-warning bg-warning-soft text-warning-fg",
  danger: "border-danger bg-danger-soft text-danger-fg",
  accent: "border-accent bg-accent text-on-accent",
};

/** A short status label. "accent" is Lamplight, for highlights such as "New". */
export function Badge({ tone, children }: { tone: Tone | "accent"; children: ReactNode }) {
  return (
    <span
      className={cx(
        "inline-flex items-center gap-1 whitespace-nowrap rounded-full border px-2 py-0.5 text-xs font-medium",
        badgeStyles[tone],
      )}
    >
      {children}
    </span>
  );
}

/**
 * A spinner. With a label, it is announced as a status; without one, it is
 * decoration next to text that says what is happening.
 */
export function Spinner({ label, size = 16 }: { label?: string; size?: number }) {
  const icon = (
    <LoaderCircle aria-hidden size={size} className="animate-spin motion-reduce:animate-none" />
  );
  if (!label) return icon;
  return (
    <span role="status" className="inline-flex items-center gap-2 text-sm text-fg-muted">
      {icon}
      {label}
    </span>
  );
}

/**
 * A placeholder shape while content loads. Mark the loading region with
 * aria-busy; the shapes themselves are hidden from screen readers.
 */
export function Skeleton({ className }: { className?: string }) {
  return (
    <div
      aria-hidden
      className={cx("animate-pulse rounded-md bg-line motion-reduce:animate-none", className)}
    />
  );
}

/** Lines of placeholder text. */
export function SkeletonText({ lines = 3 }: { lines?: number }) {
  return (
    <div aria-hidden className="flex flex-col gap-2">
      {Array.from({ length: lines }, (_, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: fixed placeholder lines
        <Skeleton key={i} className={cx("h-3", i === lines - 1 ? "w-2/3" : "w-full")} />
      ))}
    </div>
  );
}

/**
 * What a list or page shows when it has nothing yet: what will be here, and
 * the next step.
 */
export function EmptyState({
  icon,
  title,
  children,
  action,
}: {
  icon?: ReactNode;
  title: string;
  children?: ReactNode;
  action?: ReactNode;
}) {
  return (
    <div className="flex flex-col items-center gap-2 rounded-lg border border-dashed border-line-strong px-6 py-8 text-center">
      {icon && (
        <div aria-hidden className="text-fg-muted">
          {icon}
        </div>
      )}
      <p className="font-medium">{title}</p>
      {children && <div className="max-w-md text-sm text-fg-muted">{children}</div>}
      {action && <div className="mt-2">{action}</div>}
    </div>
  );
}
