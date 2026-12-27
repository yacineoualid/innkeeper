// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { TermsService } from "@innkeeper/api";
import { Notice, SegmentedControl } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { bestLanguage, ownName } from "../../lib/languages.ts";
import { Answer } from "../ai/Answer.tsx";

/**
 * What a version of one of the host's texts says (ADR-0045, decision 18), in the language that
 * the reader reads, if it is there in several (ADR-0051, decision 4).
 */
export function TermsText({ versionId }: { versionId: string }) {
  const { data, error } = useQuery(TermsService.method.readTermsVersion, { versionId });
  const [chosen, setChosen] = useState<string>();
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data) return <p className="text-fg-muted">Loading…</p>;
  const all = [
    { language: data.language || "en", name: data.name, body: data.body },
    ...data.words,
  ];
  const language = chosen ?? bestLanguage(all.map((t) => t.language));
  const text = all.find((t) => t.language === language) ?? all[0];
  if (!text) return null;
  const said = (
    // biome-ignore lint/a11y/useSemanticElements: a section would be a landmark, of which there may be many
    <div
      role="group"
      aria-label={`${text.name}, version ${data.number}`}
      // It scrolls, and has to by keyboard, too.
      // biome-ignore lint/a11y/noNoninteractiveTabindex: as above
      tabIndex={0}
      className="max-h-96 overflow-y-auto rounded-md border border-line p-4 text-sm focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
    >
      <p className="mb-3 text-fg-muted">
        Version {data.number}
        {data.holdsFrom && `, from ${formatDate(data.holdsFrom)} on`}
      </p>
      <div lang={text.language}>
        <Answer text={text.body} />
      </div>
    </div>
  );
  if (all.length === 1) return said;
  return (
    <div className="flex flex-col gap-2">
      <div>
        <SegmentedControl
          legend={`Language of ${data.name}`}
          hideLegend
          name="language"
          value={language}
          onChange={setChosen}
          options={all.map((t) => ({ value: t.language, label: ownName(t.language) }))}
        />
      </div>
      {said}
    </div>
  );
}
