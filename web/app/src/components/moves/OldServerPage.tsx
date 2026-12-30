// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type GetOldServerResponse,
  type OldServer,
  OldServerService,
  OldServerTrouble,
  PlanService,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Card,
  Dialog,
  DialogClose,
  Field,
  Notice,
  SelectField,
  Spinner,
  Switch,
} from "@innkeeper/ui";
import { useNavigate } from "@tanstack/react-router";
import { RefreshCw } from "lucide-react";
import { useState } from "react";
import { compares } from "../../lib/comparisons.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { formatBytes } from "../../lib/nodes.ts";
import {
  describeOldServer,
  oldServerGoesOn,
  packageWords,
  switches,
  under,
} from "../../lib/oldServers.ts";
import { useAction } from "../domains/useAction.ts";
import { CopyField } from "../panel/CopyField.tsx";
import { useHasPlans } from "../plans/PlanChoice.tsx";
import { HowItWent } from "./HowItWent.tsx";
import { OldAccounts } from "./OldAccounts.tsx";
import { OldResellers } from "./OldResellers.tsx";
import { nobodyNeeds, StillNeeded, SwitchesHeld } from "./StillNeeded.tsx";

/** An old server: how it is connected, what it has, and how that comes here (ADR-0063). */
export function OldServerPage({ id }: { id: string }) {
  const client = createClient(OldServerService, useTransport());
  const { data, error, refetch } = useQuery(
    OldServerService.method.getOldServer,
    { id },
    {
      refetchInterval: (query) =>
        oldServerGoesOn(query.state.data?.server) || switches(query.state.data?.accounts)
          ? 2_000
          : query.state.data?.accounts.some((a) => compares(a.move?.comparison))
            ? 5_000
            : 30_000,
    },
  );
  const s = data?.server;
  if (!s) {
    return error ? (
      <Notice tone="danger">{errorMessage(error)}</Notice>
    ) : (
      <p className="text-fg-muted">Loading…</p>
    );
  }
  const { label, tone } = describeOldServer(s);
  return (
    <>
      <div className="flex flex-col gap-1">
        <div className="flex flex-wrap items-center gap-3">
          <h1 className="text-2xl font-semibold break-all">{s.host}</h1>
          <Badge tone={tone}>{label}</Badge>
        </div>
        <p className="break-words text-fg-muted">
          {[s.panel, s.system, s.software, `its accounts come to ${s.nodeName}`]
            .filter(Boolean)
            .join(" · ")}
        </p>
      </div>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {s.confirmedAt ? (
        <Trouble server={s} onChange={refetch} />
      ) : (
        <Steps server={s} onChange={refetch} />
      )}
      {s.switchesHeld && <SwitchesHeld id={s.id} onChange={refetch} />}
      {data.accounts.length > 0 && (
        <>
          <Packages data={data} onChange={refetch} />
          <OldAccounts data={data} onChange={refetch} />
          <OldResellers data={data} />
          <StillNeeded data={data} onChange={refetch} />
        </>
      )}
      {s.confirmedAt && (
        <>
          <WhatIsThere data={data} onChange={refetch} />
          {data.accounts.length > 0 && (
            <Queue
              key={`${s.atOnce}/${s.megabytesPerSecond}/${s.nightly}`}
              server={s}
              onChange={refetch}
            />
          )}
        </>
      )}
      {data.accounts.some((a) => a.move) && (
        <HowItWent
          what="no domains, no addresses"
          write={() => client.saveOldServerReport({ id: s.id })}
        />
      )}
      <Forget
        server={s}
        led={data.need && !nobodyNeeds(data.need) ? data.need.led : 0}
        onChange={refetch}
      />
    </>
  );
}

const hostKeyFiles: Record<string, string> = { ED25519: "ed25519", ECDSA: "ecdsa", RSA: "rsa" };

/** What somebody does once: a line there, and a look at a fingerprint. */
function Steps({ server: s, onChange }: { server: OldServer; onChange: () => Promise<unknown> }) {
  const client = createClient(OldServerService, useTransport());
  const { busy, error, run } = useAction(onChange);
  return (
    <Card
      title="Two steps to connect it"
      description="Sign in on the old server as root for both, such as over SSH."
    >
      <ol className="flex list-decimal flex-col gap-6 ps-5">
        <li>
          <div className="flex flex-col gap-2">
            <p className="font-medium">Let the key in that was made for this server</p>
            <p className="text-fg-muted">
              Add this line at the end of <code>/root/.ssh/authorized_keys</code>. The key works for
              commands alone, never leaves {s.nodeName}, and is of no use once you take the line out
              again.
            </p>
            <CopyField label="Line for authorized_keys" value={s.keyLine} />
          </div>
        </li>
        <li>
          <div className="flex flex-col gap-2">
            <p className="font-medium">Compare who answers</p>
            {s.fingerprint ? (
              <>
                <p className="text-fg-muted">
                  This is the fingerprint of the server that answers. Look on the old server whether
                  it is the same, with this command.
                </p>
                <CopyField
                  label="Command for the fingerprint"
                  value={`ssh-keygen -lf /etc/ssh/ssh_host_${hostKeyFiles[s.keyKind] ?? "ed25519"}_key.pub`}
                />
                <p>
                  <span className="text-fg-muted">{s.keyKind}</span>{" "}
                  <code className="font-semibold break-all">{s.fingerprint}</code>
                </p>
                <div className="flex flex-wrap items-center gap-2">
                  <Button
                    variant="primary"
                    busy={busy === "confirm"}
                    onClick={() =>
                      run("confirm", () =>
                        client.confirmOldServer({ id: s.id, fingerprint: s.fingerprint }),
                      )
                    }
                  >
                    It is the same: go on
                  </Button>
                </div>
              </>
            ) : (
              <p className="text-fg-muted">It has not answered yet.</p>
            )}
          </div>
        </li>
      </ol>
      <div className="mt-4 flex flex-col items-start gap-3">
        {s.problem && <Notice tone="danger">{s.problem}</Notice>}
        {s.trouble !== OldServerTrouble.UNSPECIFIED && (
          <Button
            busy={busy === "meet"}
            onClick={() => run("meet", () => client.meetOldServer({ id: s.id }))}
          >
            Ask it again
          </Button>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}

const help: Partial<Record<OldServerTrouble, string>> = {
  [OldServerTrouble.AWAY]:
    "Accounts that wait are tried again by themselves every five minutes. Look whether the server runs, and whether its firewall lets us in on this port.",
  [OldServerTrouble.OTHER]:
    "Either its key was renewed, such as with a new system, or somebody else answers in its place. Ask your provider if you did not do that yourself.",
  [OldServerTrouble.NOT_LET_IN]:
    "The line for the key is not in its place, or we come from another address than the one in it.",
  [OldServerTrouble.NO_PANEL]: "Innkeeper knows how to ask cPanel, and no other panel yet.",
};

/** What is wrong with a server that was connected, and what to do. */
function Trouble({ server: s, onChange }: { server: OldServer; onChange: () => Promise<unknown> }) {
  const client = createClient(OldServerService, useTransport());
  const { busy, error, run } = useAction(onChange);
  if (!s.problem && !error) return null;
  const another = s.trouble === OldServerTrouble.OTHER;
  return (
    <div className="flex flex-col items-start gap-3">
      {s.problem && (
        <Notice
          tone={s.trouble === OldServerTrouble.NO_ROOM || !s.trouble ? "warning" : "danger"}
          title={s.problem}
        >
          {help[s.trouble]}
        </Notice>
      )}
      {s.trouble === OldServerTrouble.NOT_LET_IN && (
        <div className="w-full">
          <CopyField
            label="Line for authorized_keys"
            caption="The line for /root/.ssh/authorized_keys"
            value={s.keyLine}
          />
        </div>
      )}
      {(another || s.trouble === OldServerTrouble.NOT_LET_IN) && (
        <Button
          busy={busy === "meet"}
          onClick={() =>
            run("meet", async () => {
              await client.meetOldServer({ id: s.id });
              if (!another) await client.lookAtOldServer({ id: s.id });
            })
          }
        >
          {another ? "Compare its key again" : "Try it again"}
        </Button>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

/** When the list was made, how much room there is, and what could not be read. */
function WhatIsThere({
  data,
  onChange,
}: {
  data: GetOldServerResponse;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(OldServerService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const s = data.server as OldServer;
  return (
    <Card
      title="What is there"
      actions={
        <Button
          size="sm"
          busy={busy === "look"}
          disabled={s.looking}
          onClick={() => run("look", () => client.lookAtOldServer({ id: s.id }))}
        >
          <RefreshCw aria-hidden size={14} />
          Look again
        </Button>
      }
    >
      <div className="flex flex-col gap-3">
        {s.looking && (
          <div role="status" className="flex items-start gap-3">
            <Spinner />
            <p>
              Innkeeper asks for the accounts, their sizes and their packages. With many accounts,
              that takes some minutes.
            </p>
          </div>
        )}
        {s.lookedAt && (
          <p>
            {s.accounts.toLocaleString("en-GB")} {s.accounts === 1 ? "account" : "accounts"}, as of{" "}
            {formatTime(s.lookedAt)}.
          </p>
        )}
        {data.spaces.length > 0 && (
          <p>
            Over there,{" "}
            {data.spaces
              .map((x) => `${formatBytes(x.freeBytes)} are free in ${x.folder}`)
              .join(", ")}
            . An account is packed there without its files, so little of that is needed.
          </p>
        )}
        {data.roomBytes !== undefined && (
          <p>
            On {s.nodeName}, projects can take {formatBytes(data.roomBytes)} more.
          </p>
        )}
        {data.notes.length > 0 && (
          <Notice tone="warning" title="Not everything could be read">
            <ul className="list-disc ps-5">
              {data.notes.map((n) => (
                <li key={n} className="break-words">
                  {n}
                </li>
              ))}
            </ul>
          </Notice>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}

const none = "-";

/** Which plan the accounts of each package get. */
function Packages({
  data,
  onChange,
}: {
  data: GetOldServerResponse;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(OldServerService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const hasPlans = useHasPlans();
  const plans = useQuery(PlanService.method.listPlans, {}, { enabled: hasPlans });
  const id = data.server?.id ?? "";
  const open = data.packages.filter((p) => !p.planId && !p.withoutPlan);
  // Once all are decided, they are out of the way the next time.
  const [shown] = useState(open.length > 0);
  if (data.packages.length === 0) return null;
  if (!hasPlans) {
    // A personal server has no plans: there is nothing to choose.
    return open.length === 0 ? null : (
      <Card title="Packages">
        <p>This installation has no plans, so the accounts get the usual limits of a project.</p>
        <div className="mt-3 flex flex-col items-start gap-3">
          <Button
            busy={busy === "none"}
            onClick={() =>
              run("none", async () => {
                for (const p of open) await client.choosePlan({ id, package: p.name });
              })
            }
          >
            That is fine
          </Button>
          {error && <Notice tone="danger">{error}</Notice>}
        </div>
      </Card>
    );
  }
  return (
    <Card
      title="Packages become plans"
      description="Say once for each package which plan its accounts get. cPanel knows no limits for memory and processors: a plan that is made here gets the usual ones. Change them under Plans."
      actions={
        open.length > 0 && (
          <Button
            size="sm"
            busy={busy === "make"}
            onClick={() =>
              run("make", async () => {
                await client.makePlans({ id, packages: open.map((p) => p.name) });
                await plans.refetch();
              })
            }
          >
            {open.length === 1 ? `Make a plan for ${open[0]?.name}` : `Make ${open.length} plans`}
          </Button>
        )
      }
    >
      {error && <Notice tone="danger">{error}</Notice>}
      <details open={shown}>
        <summary className="cursor-pointer font-medium">
          {data.packages.length === 1 ? "One package" : `${data.packages.length} packages`}
          {open.length === 0 && ", all decided"}
        </summary>
        <ul aria-label="Packages" className="divide-y divide-line">
          {data.packages.map((p) => (
            <li
              key={p.name}
              className="grid items-center gap-x-4 gap-y-2 py-3 sm:grid-cols-[1fr_16rem]"
            >
              <div className="min-w-0">
                <p className="font-medium break-words">{p.name}</p>
                <p className="text-xs text-fg-muted">
                  {p.accounts} {p.accounts === 1 ? "account" : "accounts"} · {packageWords(p)}
                </p>
              </div>
              <SelectField
                label={`Plan for ${p.name}`}
                value={p.planId || (p.withoutPlan ? none : "")}
                disabled={busy !== ""}
                onChange={(e) => {
                  const planId = e.target.value === none ? "" : e.target.value;
                  void run(p.name, () => client.choosePlan({ id, package: p.name, planId }));
                }}
              >
                <option value="" disabled>
                  Choose a plan
                </option>
                {plans.data?.plans.map((x) => (
                  <option key={x.id} value={x.id}>
                    {x.name}
                  </option>
                ))}
                <option value={none}>No plan: the usual limits</option>
              </SelectField>
            </li>
          ))}
        </ul>
      </details>
    </Card>
  );
}

/** How many come at once, how fast, and whether anything begins. */
function Queue({ server: s, onChange }: { server: OldServer; onChange: () => Promise<unknown> }) {
  const client = createClient(OldServerService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const [atOnce, setAtOnce] = useState(String(s.atOnce));
  const [speed, setSpeed] = useState(s.megabytesPerSecond > 0 ? String(s.megabytesPerSecond) : "");
  const now = {
    id: s.id,
    atOnce: s.atOnce,
    megabytesPerSecond: s.megabytesPerSecond,
    paused: s.paused,
    nightly: s.nightly,
  };
  const changed = Number(atOnce) !== s.atOnce || (Number(speed) || 0) !== s.megabytesPerSecond;
  return (
    <Card
      title="How they come"
      description="The old server has sites to serve meanwhile: what runs there for this has the lowest priority."
      actions={
        <Button
          size="sm"
          variant={s.paused ? "primary" : "secondary"}
          busy={busy === "pause"}
          onClick={() => run("pause", () => client.changeOldServer({ ...now, paused: !s.paused }))}
        >
          {s.paused ? "Let it go on" : "Pause"}
        </Button>
      }
    >
      <div className="flex flex-col gap-4">
        {s.paused && <p>Nothing new begins{under(s) > 0 ? ". What is under way ends" : ""}.</p>}
        <form
          className="flex flex-wrap items-end gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            void run("save", () =>
              client.changeOldServer({
                ...now,
                atOnce: Number(atOnce),
                megabytesPerSecond: Number(speed) || 0,
              }),
            );
          }}
        >
          <SelectField
            label="Accounts at once"
            value={atOnce}
            onChange={(e) => setAtOnce(e.target.value)}
          >
            {[1, 2, 3, 4, 5].map((n) => (
              <option key={n} value={n}>
                {n}
              </option>
            ))}
          </SelectField>
          <Field
            label="Speed in MB a second, for all together"
            value={speed}
            onChange={(e) => setSpeed(e.target.value.replace(/\D/g, ""))}
            placeholder="as fast as it goes"
            inputMode="numeric"
            autoComplete="off"
          />
          <Button type="submit" disabled={!changed} busy={busy === "save"}>
            Save
          </Button>
        </form>
        <Switch
          label="Fetch what has changed each night"
          hint="Between 1 and 5 o'clock, for all projects from here that are not live yet. Their files and databases become what they are over there."
          checked={s.nightly}
          disabled={busy !== ""}
          onChange={(nightly) =>
            void run("nightly", () => client.changeOldServer({ ...now, nightly }))
          }
        />
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}

function Forget({
  server: s,
  led,
  onChange,
}: {
  server: OldServer;
  /** How many accounts it still leads here, unless nobody needs that any more. */
  led: number;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(OldServerService, useTransport());
  const navigate = useNavigate();
  const { busy, error, run } = useAction(onChange);
  const [asking, setAsking] = useState(false);
  return (
    <Dialog
      title={`Forget ${s.host}?`}
      description="The key for it is deleted. Projects that came from there stay, and nothing more is fetched for them. Take the line out of /root/.ssh/authorized_keys over there, too."
      open={asking}
      onOpenChange={setAsking}
      trigger={<Button className="self-start">Forget this server</Button>}
      footer={
        <>
          <DialogClose asChild>
            <Button>Keep it</Button>
          </DialogClose>
          <Button
            variant="danger"
            busy={busy === "forget"}
            onClick={() =>
              run(
                "forget",
                () => client.forgetOldServer({ id: s.id }),
                () => navigate({ to: "/console/moves" }),
              )
            }
          >
            Forget it
          </Button>
        </>
      }
    >
      {led > 0 && (
        <Notice tone="warning" title="Somebody still needs it">
          It leads visitors and mail of {led} {led === 1 ? "account" : "accounts"} here, and goes on
          with that. But Innkeeper can go back to it no more, and no longer looks where their
          domains lead.
        </Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </Dialog>
  );
}
