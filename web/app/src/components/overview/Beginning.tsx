// SPDX-License-Identifier: AGPL-3.0-only

import { buttonClasses, Card, Progress } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { inWords } from "../../lib/format.ts";
import { useSteps } from "./steps.ts";

/** What is left of the beginning, the next step first. It goes away with the last one (ADR-0083). */
export function Beginning() {
  const steps = useSteps(window.location.hostname);
  const [all, setAll] = useState(false);
  if (!steps) return null;
  const left = steps.filter((s) => !s.done);
  const [next] = left;
  if (!next) return null;
  const done = steps.length - left.length;
  const shown = all ? left : [next];
  return (
    <Card
      title={
        left.length === 1
          ? "One thing is left of the beginning"
          : `${inWords(left.length)} things are left of the beginning`
      }
    >
      <div className="flex flex-col gap-4 text-sm">
        <ul aria-label="What is left" className="flex flex-col gap-3">
          {shown.map((s) => (
            <li key={s.label} className="flex flex-wrap items-center gap-x-5 gap-y-2">
              <div className="min-w-0 flex-[1_1_16rem]">
                <p className="font-semibold">{s.label}</p>
                <p className="text-fg-muted">{s.hint}</p>
              </div>
              <Link
                to={s.to}
                hash={s.hash}
                className={buttonClasses()}
                aria-label={`Do it: ${s.label}`}
              >
                Do it
              </Link>
            </li>
          ))}
        </ul>
        <Progress label="How far you are" done={done} all={steps.length}>
          {`${inWords(done)} of ${inWords(steps.length).toLowerCase()} ${done === 1 ? "is" : "are"} done`}
        </Progress>
        {left.length > 1 && (
          <button
            type="button"
            aria-expanded={all}
            onClick={() => setAll(!all)}
            className="w-fit rounded-sm font-medium text-primary-fg underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-focus"
          >
            {all ? "Only the next one" : "Show all of them"}
          </button>
        )}
      </div>
    </Card>
  );
}
