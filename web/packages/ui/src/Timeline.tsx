// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { cx } from "./cx.ts";

/** Something that happened, comes next, or comes after that. */
export interface TimelineStep {
  id: string;
  state: "done" | "next" | "later";
  title: ReactNode;
  /** Mostly the day. */
  children?: ReactNode;
}

const said = { done: "Done: ", next: "Next: ", later: "To come: " } as const;

/**
 * What happened with something and what will, one after the other, each on its day. Nobody does these steps:
 * they come by themselves. With across, they stand beside each other where there is room.
 */
export function Timeline({
  label,
  steps,
  across = false,
}: {
  label: string;
  steps: readonly TimelineStep[];
  across?: boolean;
}) {
  return (
    <div className="@container text-sm">
      <ol
        aria-label={label}
        className={cx(across && "@min-[36rem]:grid")}
        style={across ? { gridAutoFlow: "column", gridAutoColumns: "minmax(0, 1fr)" } : undefined}
      >
        {steps.map((s, i) => {
          const after = steps[i + 1];
          return (
            <li
              key={s.id}
              aria-current={s.state === "next" ? "step" : undefined}
              className={cx("flex gap-3.5", across && "@min-[36rem]:flex-col @min-[36rem]:gap-2")}
            >
              <span
                aria-hidden
                className={cx("flex flex-col items-center", across && "@min-[36rem]:flex-row")}
              >
                <span
                  className={cx(
                    "mt-1 size-3.5 shrink-0 rounded-full border-2",
                    across && "@min-[36rem]:mt-0",
                    s.state === "done"
                      ? "border-success-fg bg-success-fg"
                      : s.state === "next"
                        ? "border-fg"
                        : "border-line-strong",
                  )}
                />
                {after && (
                  <span
                    className={cx(
                      "-mb-1 w-0.5 flex-1",
                      across && "@min-[36rem]:mb-0 @min-[36rem]:h-0.5 @min-[36rem]:w-auto",
                      after.state === "done" ? "bg-success-fg" : "bg-line",
                    )}
                  />
                )}
              </span>
              <div
                className={cx(
                  "min-w-0",
                  after && "pb-3.5",
                  across && "@min-[36rem]:pe-3 @min-[36rem]:pb-0",
                )}
              >
                <p
                  className={cx(
                    "[overflow-wrap:anywhere]",
                    s.state === "next" ? "font-semibold" : "font-medium",
                    s.state === "later" && "text-fg-muted",
                  )}
                >
                  <span className="sr-only">{said[s.state]}</span>
                  {s.title}
                </p>
                {s.children && <div className="text-fg-muted">{s.children}</div>}
              </div>
            </li>
          );
        })}
      </ol>
    </div>
  );
}
