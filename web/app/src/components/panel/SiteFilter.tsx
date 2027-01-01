// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { useQuery } from "@connectrpc/connect-query";
import {
  type SiteAttack,
  type SiteFilterException,
  SiteFilterExceptionSchema,
  SiteFilterMode,
  SiteFilterSchema,
  SiteKind,
  SiteService,
} from "@innkeeper/api";
import { Badge, Button, Card, Notice, SelectField } from "@innkeeper/ui";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { describeRule, describeSigns } from "../../lib/siterules.ts";
import type { RulesPart } from "./SiteRules.tsx";

const modes: Record<number, { label: string; text: string }> = {
  [SiteFilterMode.UNSPECIFIED]: {
    label: "Off",
    text: "Many sites that are broken into fall to a hole in a plugin that was closed long ago. The filter knows what such attacks look like. Begin with telling.",
  },
  [SiteFilterMode.TELL]: {
    label: "Only tell",
    text: "The site gets every request. The list below has those that look like an attack. Look at it after some days: if what is in it are attacks, refuse them.",
  },
  [SiteFilterMode.REFUSE]: {
    label: "Refuse",
    text: "The site does not see what looks like an attack. If somebody cannot do something in it, look here first.",
  },
};

/** Whether requests to a site are looked at for attacks, and what was found. */
export function SiteFilterCard({ site, rules, canManage, busy, save }: RulesPart) {
  const filter = rules.filter ?? create(SiteFilterSchema);
  const on = filter.mode !== SiteFilterMode.UNSPECIFIED;
  // The server itself answers for a static site, so there is no program to attack, unless
  // some of its paths go to one.
  if (site.kind === SiteKind.STATIC && site.pathRoutes.length === 0 && !on) return null;

  const excepted = (a: SiteAttack) => {
    const next = [...filter.exceptions];
    for (const s of a.signs) {
      if (!next.some((e) => e.rule === s.rule && e.path === a.path)) {
        next.push(create(SiteFilterExceptionSchema, { rule: s.rule, path: a.path }));
      }
    }
    return next;
  };
  return (
    <Card title="Filter for attacks">
      <div className="flex flex-col gap-4 text-sm">
        <SelectField
          label="What looks like an attack"
          value={String(filter.mode)}
          disabled={!canManage || busy}
          onChange={(e) =>
            void save({
              filter: create(SiteFilterSchema, { ...filter, mode: Number(e.target.value) }),
            })
          }
        >
          {Object.entries(modes).map(([mode, m]) => (
            <option key={mode} value={mode}>
              {m.label}
            </option>
          ))}
        </SelectField>
        <p className="text-fg-muted">{modes[filter.mode]?.text}</p>
        {on && (
          <Attacks
            siteId={site.id}
            siteName={site.name}
            canManage={canManage}
            busy={busy}
            exceptions={filter.exceptions}
            onHarmless={(a) =>
              void save({
                filter: create(SiteFilterSchema, { ...filter, exceptions: excepted(a) }),
              })
            }
          />
        )}
        {filter.exceptions.length > 0 && (
          <section className="flex flex-col gap-2 border-t border-line pt-4">
            <h3 className="font-medium">What is no attack here</h3>
            <ul aria-label={`Exceptions of ${site.name}`} className="divide-y divide-line">
              {filter.exceptions.map((e) => (
                <li
                  key={`${e.rule} ${e.path}`}
                  className="flex flex-wrap items-center justify-between gap-3 py-2"
                >
                  <span className="min-w-48 flex-1">
                    {describeRule(e.rule)} at <span className="font-mono break-all">{e.path}</span>{" "}
                    <span className="text-xs text-fg-muted">(rule {e.rule})</span>
                  </span>
                  {canManage && (
                    <Button
                      aria-label={`Remove the exception for rule ${e.rule} at ${e.path}`}
                      disabled={busy}
                      onClick={() =>
                        void save({
                          filter: create(SiteFilterSchema, {
                            ...filter,
                            exceptions: filter.exceptions.filter((o) => o !== e),
                          }),
                        })
                      }
                    >
                      Remove
                    </Button>
                  )}
                </li>
              ))}
            </ul>
          </section>
        )}
      </div>
    </Card>
  );
}

function Attacks({
  siteId,
  siteName,
  canManage,
  busy,
  exceptions,
  onHarmless,
}: {
  siteId: string;
  siteName: string;
  canManage: boolean;
  busy: boolean;
  exceptions: SiteFilterException[];
  onHarmless: (a: SiteAttack) => void;
}) {
  const { data, error, isPending, isFetching, refetch } = useQuery(
    SiteService.method.listSiteAttacks,
    { siteId },
    { staleTime: 0 },
  );
  const attacks = data?.attacks ?? [];
  return (
    <section className="flex flex-col gap-3 border-t border-line pt-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h3 className="font-medium">The last seven days</h3>
        <Button busy={isFetching} onClick={() => void refetch()}>
          Look again
        </Button>
      </div>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Asking the server…</p>}
      {data && attacks.length === 0 && (
        <p className="text-fg-muted">Nothing looked like an attack so far.</p>
      )}
      {attacks.length > 0 && (
        <ul aria-label={`Attacks on ${siteName}`} className="divide-y divide-line">
          {attacks.map((a, i) => {
            const known = a.signs.every((s) =>
              exceptions.some((e) => e.rule === s.rule && e.path === a.path),
            );
            return (
              <li
                // Two may differ in their signs alone.
                // biome-ignore lint/suspicious/noArrayIndexKey: the list comes as a whole
                key={i}
                className="flex flex-wrap items-start justify-between gap-3 py-3"
              >
                <div className="flex min-w-48 flex-1 flex-col gap-1">
                  <p className="flex flex-wrap items-center gap-2">
                    <span className="font-mono break-all">
                      {a.method} {a.path}
                    </span>{" "}
                    <Badge tone={a.refused ? "success" : "warning"}>
                      {a.refused ? "Refused" : "Let in"}
                    </Badge>{" "}
                    {a.times > 1 && <Badge tone="neutral">{a.times} times</Badge>}
                  </p>
                  <ul className="text-fg-muted">
                    {describeSigns(a.signs).map((s) => (
                      <li key={s.text} className="break-words">
                        {s.text}{" "}
                        <span className="text-xs">
                          ({s.rules.length === 1 ? "rule" : "rules"} {s.rules.join(", ")})
                        </span>
                      </li>
                    ))}
                  </ul>
                  <p className="text-xs text-fg-muted">
                    {a.at && formatTime(a.at)}, from <span className="break-all">{a.from}</span>
                  </p>
                </div>
                {canManage &&
                  (known ? (
                    <Badge tone="info">No attack</Badge>
                  ) : (
                    <Button
                      aria-label={`This was no attack: ${a.method} ${a.path}`}
                      disabled={busy}
                      onClick={() => onHarmless(a)}
                    >
                      This was no attack
                    </Button>
                  ))}
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}
