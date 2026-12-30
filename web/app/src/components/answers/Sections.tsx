// SPDX-License-Identifier: AGPL-3.0-only

import { Link } from "@tanstack/react-router";
import { SectionRow, sectionClasses } from "../SectionRow.tsx";

const sections = {
  pages: { label: "Help pages", to: "/console/answers/{-$pageId}" },
  news: { label: "News", to: "/console/answers/news" },
  status: { label: "Status page", to: "/console/answers/status" },
} as const;

/** The head of the pages on which the staff write for many at once (ADR-0055). */
export function AnswersHead({ current }: { current: keyof typeof sections }) {
  return (
    <>
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Help and news</h1>
        <p className="text-fg-muted">What you tell many at once, so that they need not ask.</p>
      </div>
      <SectionRow label="Sections of help and news" current={current}>
        {(Object.keys(sections) as (keyof typeof sections)[]).map((id) => (
          <li key={id}>
            <Link
              to={sections[id].to}
              activeOptions={{ exact: true }}
              aria-current={id === current ? "page" : undefined}
              className={sectionClasses(id === current)}
            >
              {sections[id].label}
            </Link>
          </li>
        ))}
      </SectionRow>
    </>
  );
}
