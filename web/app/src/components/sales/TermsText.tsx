// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { TermsService } from "@innkeeper/api";
import { Notice } from "@innkeeper/ui";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { Answer } from "../ai/Answer.tsx";

/** What a version of one of the host's texts says (ADR-0045, decision 18). */
export function TermsText({ versionId }: { versionId: string }) {
  const { data, error } = useQuery(TermsService.method.readTermsVersion, { versionId });
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data) return <p className="text-fg-muted">Loading…</p>;
  return (
    // biome-ignore lint/a11y/useSemanticElements: a section would be a landmark, of which there may be many
    <div
      role="group"
      aria-label={`${data.name}, version ${data.number}`}
      // It scrolls, and has to by keyboard, too.
      // biome-ignore lint/a11y/noNoninteractiveTabindex: as above
      tabIndex={0}
      className="max-h-96 overflow-y-auto rounded-md border border-line p-4 text-sm focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
    >
      <p className="mb-3 text-fg-muted">
        Version {data.number}
        {data.holdsFrom && `, from ${formatDate(data.holdsFrom)} on`}
      </p>
      <Answer text={data.body} />
    </div>
  );
}
