// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Account, BringService, BringState } from "@innkeeper/api";
import { buttonClasses, Card } from "@innkeeper/ui";
import { bringGoesOn, bringWords, isBringing, mayBring } from "../../lib/bring.ts";
import { SectionLink } from "./ProjectNav.tsx";

/** For how long the overview leads to what has to change for the domains. */
const offeredFor = 30 * 24 * 60 * 60 * 1000;

/** On a project's first page: how far a site is on its way here from elsewhere, if somebody has begun to bring one. */
export function BringNews({ project }: { project: Account }) {
  const { data } = useQuery(
    BringService.method.readBringing,
    { projectId: project.id },
    {
      enabled: mayBring(project),
      retry: false,
      refetchInterval: (query) => (bringGoesOn(query.state.data) ? 5_000 : false),
    },
  );
  if (!data || !isBringing(data)) return null;
  if (data.state === BringState.OPEN) {
    const since = data.openedAt ? Date.now() - Number(data.openedAt.seconds) * 1000 : 0;
    if (since > offeredFor) return null;
  }
  const [title, text] = ((): [string, string] => {
    switch (data.state) {
      case BringState.UNSPECIFIED:
        return ["Your backup is not here whole", "Choose the same file again, and it goes on."];
      case BringState.LOOKING:
      case BringState.FILLING:
      case BringState.EMPTYING:
        return ["Your site is on its way", bringWords(data)];
      case BringState.LOOKED:
        return ["Your backup is here", "Look at what comes along, and bring it into the project."];
      case BringState.FILLED:
        return ["Your site is here", "Nobody else sees it yet. Look at it, and go live."];
      case BringState.OPEN:
        return [
          "Your site is live here",
          "Your visitors come once your domain leads here. See what to change for that.",
        ];
      default:
        return ["Bringing your site broke off", data.problem];
    }
  })();
  return (
    <Card title={title}>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="max-w-prose break-words">{text}</p>
        <SectionLink
          projectId={project.id}
          section="bring"
          className={buttonClasses({ variant: "primary" })}
        >
          Go on with it
        </SectionLink>
      </div>
    </Card>
  );
}
