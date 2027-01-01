// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Advice, AdviceService } from "@innkeeper/api";
import { Badge, Card, Notice, Skeleton } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { describeGrade } from "../../lib/advice.ts";
import { errorMessage } from "../../lib/errors.ts";

/** The most pressing advice, on the console's first page. */
export function AdviceCard() {
  const { data, error } = useQuery(AdviceService.method.listAdvice);
  const open = data?.advice.filter((a) => !a.putAway) ?? [];
  return (
    <Card title="Advice">
      <div className="flex flex-col gap-3">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {!data && !error && <Skeleton className="h-16" />}
        {data && open.length === 0 && (
          <p className="text-fg-muted">All that Innkeeper looks at is as it should be.</p>
        )}
        {open.length > 0 && (
          <ul aria-label="The most pressing advice" className="flex flex-col gap-2">
            {open.slice(0, 3).map((a) => (
              <li key={a.id} className="flex items-start gap-2">
                <Badge tone={describeGrade(a.grade).tone}>{describeGrade(a.grade).label}</Badge>{" "}
                <span className="min-w-0 break-words">
                  {a.title}
                  <About advice={a} />
                </span>
              </li>
            ))}
          </ul>
        )}
        {open.length > 0 && (
          <p>
            <Link to="/console/advice" className="underline underline-offset-4">
              {open.length === 1 ? "What to do about it" : `What to do about all ${open.length}`}
            </Link>
          </p>
        )}
      </div>
    </Card>
  );
}

/** What an entry is about, if not Innkeeper itself. */
export function About({ advice: a }: { advice: Advice }) {
  const name = a.projectName ? `the project ${a.projectName}` : a.serverName;
  return name ? <span className="font-normal text-fg-muted"> · {name}</span> : null;
}
