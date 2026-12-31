// SPDX-License-Identifier: AGPL-3.0-only

const titles = {
  pages: ["Help pages", "Answers to what customers ask again and again."],
  news: ["News", "What many should know, such as an hour in which a server is away."],
  status: ["Status page", "What works at the moment, for everybody to see."],
} as const;

/** The head of the pages on which the staff write for many at once (ADR-0055). */
export function AnswersHead({ current }: { current: keyof typeof titles }) {
  const [title, about] = titles[current];
  return (
    <div className="flex flex-col gap-1">
      <h1 className="text-2xl font-semibold">{title}</h1>
      <p className="text-fg-muted">{about}</p>
    </div>
  );
}
