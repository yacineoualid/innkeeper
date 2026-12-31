// SPDX-License-Identifier: AGPL-3.0-only

import type { ListMailResponse, MailAddress, Mailbox, MailDomain } from "@innkeeper/api";
import { Badge, Button, Field, Thing, Things, thingLink, Used } from "@innkeeper/ui";
import { ArrowRight, Mail } from "lucide-react";
import { useState } from "react";
import {
  byFullness,
  describeFetch,
  describeMailState,
  describeMailUse,
  fetchGoesOn,
  nameOf,
  shortly,
  whoReads,
} from "../../../lib/mail.ts";
import { formatBytes } from "../../../lib/nodes.ts";
import { SectionLink } from "../ProjectNav.tsx";
import { useWebmail } from "./useWebmail.tsx";

/** From how many of them on there is a field to look for one. */
const many = 12;

/** All mailboxes of a project, and the addresses that lead to others, under the domain that each has. */
export function MailList({ mail, canManage }: { mail: ListMailResponse; canManage: boolean }) {
  const [typed, setTyped] = useState("");
  const looking = typed.trim().toLowerCase();
  const several = mail.domains.length > 1;
  const all = mail.mailboxes.length + mail.addresses.length;
  const shown = mail.domains
    .map((d) => {
      const boxes = byFullness(mail.mailboxes.filter((m) => m.domainId === d.id));
      const known = new Set(boxes.map((m) => m.address));
      return {
        domain: d,
        boxes: boxes.filter((m) => m.address.includes(looking)),
        // One with the name of a mailbox sends copies on: its mailbox says so.
        leads: mail.addresses.filter(
          (a) =>
            a.domainId === d.id &&
            !known.has(a.address) &&
            [a.address, ...a.to].some((x) => x.includes(looking)),
        ),
      };
    })
    .filter((s) => !looking || s.boxes.length + s.leads.length > 0);
  return (
    <>
      {all > many && (
        <Field
          label="Find one"
          type="search"
          value={typed}
          onChange={(e) => setTyped(e.target.value)}
        />
      )}
      {looking && shown.length === 0 && <p className="text-fg-muted">No address has that.</p>}
      {shown.map(({ domain: d, boxes, leads }) => (
        <section key={d.id} aria-label={d.name} className="flex flex-col gap-2.5">
          {several && <DomainHead domain={d} />}
          {boxes.length + leads.length === 0 ? (
            <p className="text-fg-muted">Nothing is under {d.name} yet.</p>
          ) : (
            <Things label={`Email under ${d.name}`}>
              {boxes.map((m) => (
                <Box
                  key={m.id}
                  mailbox={m}
                  projectId={d.projectId}
                  copies={mail.addresses.find((a) => a.address === m.address)?.to ?? []}
                  mayOpen={canManage && mail.mayOpen}
                />
              ))}
              {leads.map((a) => (
                <Lead key={a.id} address={a} projectId={d.projectId} />
              ))}
            </Things>
          )}
        </section>
      ))}
    </>
  );
}

function DomainHead({ domain: d }: { domain: MailDomain }) {
  const use = describeMailUse(d.use);
  const state = describeMailState(d.state);
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
      <h2 className="text-lg font-semibold [overflow-wrap:anywhere]">
        <SectionLink
          projectId={d.projectId}
          section="email"
          item={d.name}
          className="underline-offset-4 hover:underline"
        >
          {d.name}
        </SectionLink>
      </h2>
      {d.proof ? (
        <Badge tone="lamp">Show that it is yours</Badge>
      ) : (
        <>
          <Badge tone={use.tone}>{use.label}</Badge>
          {state.tone !== "success" && <Badge tone={state.tone}>{state.label}</Badge>}
        </>
      )}
    </div>
  );
}

/** An address as a link to it: what tells it from the others is before the @. */
function Address({ address, projectId }: { address: string; projectId: string }) {
  const name = nameOf(address);
  return (
    <SectionLink projectId={projectId} section="email" item={address} className={thingLink}>
      {name}
      <span className="font-normal text-fg-muted">{address.slice(name.length)}</span>
    </SectionLink>
  );
}

function Box({
  mailbox: m,
  projectId,
  copies,
  mayOpen,
}: {
  mailbox: Mailbox;
  projectId: string;
  copies: string[];
  mayOpen: boolean;
}) {
  const webmail = useWebmail(m);
  const full = m.usedBytes >= m.sizeBytes;
  const comes = m.fetch && fetchGoesOn(m.fetch) ? describeFetch(m.fetch).text : "";
  return (
    <Thing
      icon={<Mail size={20} />}
      title={<Address address={m.address} projectId={projectId} />}
      status={full && <Badge tone="danger">Full: it refuses new mail</Badge>}
      aside={
        <Used
          label={`Room in ${m.address}`}
          value={Number(m.usedBytes)}
          max={Number(m.sizeBytes)}
          format={(n) => formatBytes(BigInt(Math.round(n)))}
        />
      }
      actions={
        mayOpen && (
          <Button
            aria-label={`Read it: ${m.address}`}
            busy={webmail.opening}
            onClick={webmail.open}
          >
            Read it
          </Button>
        )
      }
      opens
    >
      {comes || whoReads(m.passwords.length)}
      {copies.length > 0 && ` Copies go to ${shortly(copies, m.address)}.`}
      {webmail.said && <div className="relative z-10 mt-2 text-fg">{webmail.said}</div>}
    </Thing>
  );
}

function Lead({ address: a, projectId }: { address: MailAddress; projectId: string }) {
  return (
    <Thing
      icon={<ArrowRight size={20} />}
      quiet
      title={<Address address={a.address} projectId={projectId} />}
      opens
    >
      Leads to {shortly(a.to, a.address)}
    </Thing>
  );
}
