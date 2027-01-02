// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { useQuery } from "@connectrpc/connect-query";
import { Nameservers, SetupAnswersSchema, SetupService } from "@innkeeper/api";
import {
  Field,
  Notice,
  PageHead,
  Rules,
  Skeleton,
  Thing,
  Things,
  thingLink,
  Under,
} from "@innkeeper/ui";
import { useIsFetching } from "@tanstack/react-query";
import { Link, useLocation } from "@tanstack/react-router";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { can, Permission, type PermissionName, useCurrentUser } from "../../lib/session.ts";
import {
  hasAi,
  isSought,
  type SettingGroup,
  type SettingId,
  setElsewhere,
  settingGroups,
} from "../../lib/settings.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { OwnBackup, RecoveryKit } from "../backups/OwnBackup.tsx";
import { Model, Provider, Uses } from "./rules/Ai.tsx";
import { isPlace, Keep, Place } from "./rules/Backups.tsx";
import { ProjectMail, Relay, Watchdog } from "./rules/Email.tsx";
import {
  Contact,
  Copies,
  NameServers,
  OtherAddresses,
  OwnAddress,
  PanelAddress,
} from "./rules/Names.tsx";
import { BringSites, NewSites } from "./rules/NewSites.tsx";
import { Purpose } from "./rules/Purpose.tsx";

interface Setting {
  id: SettingId;
  /** What is said of it now, for whoever looks for that. */
  says?: string;
  rule: ReactNode;
}

const groups = Object.keys(settingGroups) as SettingGroup[];

/**
 * What was said once and holds until somebody changes it, as sentences in four groups (ADR-0085). Each form
 * opens in a window. A search finds a setting by other words for it, and says where else something is set.
 */
export function Settings() {
  const me = useCurrentUser().data;
  const may = (p: PermissionName) => can(me, p);
  const canManage = may(Permission.SettingsManage);
  const features = useInstallation().data?.features ?? [];
  const { data, error } = useQuery(SetupService.method.getSetup);
  const [typed, setTyped] = useState("");
  const hash = useLocation({ select: (l) => l.hash });
  const setup = data?.setup;
  const ready = !!setup?.finishedAt;

  // A link can lead to one of the groups. It stays in view while those above it are still read, and grow.
  const reads = useIsFetching() > 0;
  const shown = useRef("");
  useEffect(() => {
    if (!ready || shown.current === hash) return;
    document.getElementById(hash)?.scrollIntoView?.();
    if (!reads) shown.current = hash;
  }, [ready, hash, reads]);

  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!setup) return <Skeleton className="h-96" />;
  if (!setup.finishedAt) {
    return (
      <>
        <PageHead title="Settings" />
        <Notice tone="info">
          Setup is not finished yet.{" "}
          {canManage ? (
            <>
              <Link to="/console/setup" className="underline underline-offset-4">
                Continue setup
              </Link>{" "}
              to say what it is for, and to answer the other questions.
            </>
          ) : (
            "An owner or a system administrator needs to finish it."
          )}
        </Notice>
      </>
    );
  }

  const a = setup.answers ?? create(SetupAnswersSchema);
  const props = { setup, canManage };
  const there = isPlace(a.backups?.target);
  const settings: Record<SettingGroup, Setting[]> = {
    installation: [
      { id: "purpose", rule: <Purpose {...props} /> },
      { id: "panel", says: a.identity?.panelDomain, rule: <PanelAddress {...props} /> },
      {
        id: "nameServers",
        says: a.identity?.nameserverNames.join(" "),
        rule: <NameServers {...props} />,
      },
      ...(a.identity?.nameservers === Nameservers.OWN
        ? [{ id: "copies" as const, rule: <Copies {...props} /> }]
        : []),
      {
        id: "address",
        says: `${a.identity?.hostname} ${a.identity?.publicIpv4} ${a.identity?.publicIpv6}`,
        rule: (
          <>
            <OwnAddress {...props} />
            <OtherAddresses {...props} />
          </>
        ),
      },
      { id: "newSites", rule: <NewSites canManage={canManage} /> },
      ...(features.includes(Feature.Customers)
        ? [{ id: "bring" as const, rule: <BringSites canManage={canManage} /> }]
        : []),
      { id: "contact", says: a.identity?.acmeEmail, rule: <Contact {...props} /> },
    ],
    email: [
      { id: "relay", says: `${a.email?.host} ${a.email?.sender}`, rule: <Relay {...props} /> },
      { id: "projectMail", says: a.email?.spf, rule: <ProjectMail {...props} /> },
      { id: "watchdog", says: a.watchdogUrl, rule: <Watchdog {...props} /> },
    ],
    backups: [
      {
        id: "place",
        says: `${a.backups?.localPath} ${a.backups?.s3?.bucket} ${a.backups?.s3?.endpoint}`,
        rule: <Place {...props} />,
      },
      ...(there ? [{ id: "keep" as const, rule: <Keep {...props} /> }] : []),
      { id: "own", rule: <OwnBackup canManage={canManage} /> },
      ...(there
        ? [
            {
              id: "kit" as const,
              rule: <RecoveryKit canTakeKit={may(Permission.RecoveryKit)} />,
            },
          ]
        : []),
    ],
    ai: [
      { id: "provider", rule: <Provider {...props} /> },
      ...(may(Permission.AiUse) && hasAi(a.ai?.provider)
        ? [
            { id: "model" as const, rule: <Model canManage={canManage} /> },
            { id: "uses" as const, rule: <Uses canManage={canManage} /> },
          ]
        : []),
    ],
  };
  const found = groups.map((id) => ({
    id,
    settings: settings[id].filter((s) => isSought(typed, s.id, s.says)),
  }));
  const seeks = typed.trim() !== "";
  const others = setElsewhere(typed, may, features);
  const n = found.reduce((sum, g) => sum + g.settings.length, 0);
  const here = groups.find((g) => g === hash) ?? groups[0];

  return (
    <div className="flex flex-col gap-5">
      <PageHead title="Settings">What was said once, and holds until you change it.</PageHead>
      <div className="flex flex-col gap-5 lg:flex-row lg:gap-7">
        <div className="flex flex-col gap-3 lg:sticky lg:top-6 lg:w-60 lg:shrink-0 lg:self-start">
          <search>
            <Field
              label="Find a setting"
              type="search"
              placeholder="Such as SMTP"
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
              autoComplete="off"
              spellCheck={false}
            />
          </search>
          <nav aria-label="Kinds of settings" className="hidden lg:block">
            <ul className="flex flex-col gap-0.5">
              {found.map((g) => (
                <li key={g.id}>
                  <Link
                    to="/console/settings"
                    hash={g.id}
                    onClick={() => setTyped("")}
                    activeOptions={{ includeHash: true }}
                    aria-current={!seeks && g.id === here ? "true" : undefined}
                    data-here={(!seeks && g.id === here) || undefined}
                    className="flex min-h-10 items-center justify-between gap-3 rounded-lg px-3 font-medium text-fg-muted hover:bg-track hover:text-fg focus-visible:outline-2 focus-visible:outline-focus data-here:bg-track data-here:text-fg"
                  >
                    {settingGroups[g.id]}
                    {seeks && g.settings.length > 0 && (
                      <span className="text-sm">{g.settings.length}</span>
                    )}
                  </Link>
                </li>
              ))}
            </ul>
          </nav>
        </div>
        <div className="flex min-w-0 flex-1 flex-col gap-6">
          <p role="status" className="sr-only">
            {seeks &&
              `${n} ${n === 1 ? "setting" : "settings"}, and ${others.length} on other pages`}
          </p>
          {found
            .filter((g) => g.settings.length > 0)
            .map((g) => (
              <section
                key={g.id}
                id={g.id}
                aria-labelledby={`${g.id}-title`}
                className="flex scroll-mt-6 flex-col gap-2.5"
              >
                <h2 id={`${g.id}-title`} className="text-xl font-semibold">
                  {settingGroups[g.id]}
                </h2>
                <Under>
                  <Rules label={settingGroups[g.id]}>
                    {g.settings.map((s) => (
                      <Keyed key={s.id}>{s.rule}</Keyed>
                    ))}
                  </Rules>
                </Under>
              </section>
            ))}
          {others.length > 0 && (
            <section aria-labelledby="elsewhere-title" className="flex flex-col gap-2.5">
              <h2 id="elsewhere-title" className="text-xl font-semibold">
                On other pages
              </h2>
              <Things label="On other pages">
                {others.map((o) => (
                  <Thing
                    key={o.name}
                    opens
                    title={
                      <Link to={o.to} className={thingLink}>
                        {o.name}
                      </Link>
                    }
                  >
                    {o.where}
                  </Thing>
                ))}
              </Things>
            </section>
          )}
          {seeks && n + others.length === 0 && (
            <p className="text-fg-muted">
              No setting is called like that. The field “Find or do” looks on all pages.
            </p>
          )}
        </div>
      </div>
    </div>
  );
}

const Keyed = ({ children }: { children: ReactNode }) => children;
