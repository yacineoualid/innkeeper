// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type ListMailResponse,
  type MailDomain,
  MailService,
  MailState,
  ZoneService,
} from "@innkeeper/api";
import { Badge, Button, Card, EmptyState, Field, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Mail, Plus } from "lucide-react";
import { type FormEvent, useId, useState } from "react";
import { type Asked, useAsked } from "../../lib/asked.ts";
import { errorMessage } from "../../lib/errors.ts";
import {
  describeContents,
  describeMailState,
  describeMailUse,
  mailRefreshInterval,
} from "../../lib/mail.ts";
import { isStaff, useCurrentUser } from "../../lib/session.ts";
import type { Adding } from "../../lib/windows.ts";
import { AddWindow } from "./add/AddWindow.tsx";
import { DomainRefused } from "./DomainRefused.tsx";
import { MailDomainPage } from "./MailDomainPage.tsx";
import { Messages } from "./Messages.tsx";
import { StoppedSenders } from "./StoppedSenders.tsx";

/** The mail of a project's domains (ADR-0037). */
export function Email({ projectId, canManage }: { projectId: string; canManage: boolean }) {
  const staff = isStaff(useCurrentUser().data);
  const { data, error, isPending, refetch } = useQuery(
    MailService.method.listMail,
    { projectId },
    {
      refetchInterval: (query) =>
        mailRefreshInterval(query.state.data?.domains ?? [], query.state.data?.mailboxes),
    },
  );
  const [opened, setOpened] = useState<string>();
  // A domain without a mailbox, such as for addresses that lead to others.
  const [adding, setAdding] = useState(false);
  const [mailbox, setMailbox] = useState<Adding>();
  const domains = data?.domains ?? [];
  const domain = domains.find((d) => d.id === opened);
  // Somebody came for one domain, or for one mailbox of it.
  const [asked, setAsked] = useState<{ what: Asked; times: number }>();
  useAsked(
    "mail",
    (what) => {
      const name = what.which?.split("@").at(-1);
      const one = domains.find((d) => d.name === name);
      setOpened(one?.id);
      setAdding(!name && canManage);
      setAsked((was) => ({ what, times: (was?.times ?? 0) + 1 }));
    },
    !!data,
  );
  const stopped = data && data.stopped.length > 0 && (
    <StoppedSenders
      projectId={projectId}
      stopped={data.stopped}
      canManage={canManage}
      onChange={refetch}
    />
  );
  if (data && domain) {
    return (
      <div className="flex flex-col gap-6">
        {stopped}
        <MailDomainPage
          key={`${domain.id} ${asked?.times}`}
          domain={domain}
          asked={asked?.what}
          mail={data}
          canManage={canManage}
          onChange={refetch}
          onBack={() => {
            setOpened(undefined);
            setAsked(undefined);
          }}
        />
      </div>
    );
  }
  const ready = !!data?.server;
  const list = (
    <Card
      title="Email"
      description="Mailboxes under your own domains, such as anna@example.com, and addresses that lead to others."
    >
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && !ready && (
          <EmptyState icon={<Mail size={28} />} title="There can be no mail here yet">
            {data.why}
            {staff && (
              <>
                {" "}
                <Link to="/console/settings" className="underline underline-offset-4">
                  To the settings
                </Link>
              </>
            )}
          </EmptyState>
        )}
        {data && <MailServerNotice mail={data} staff={staff} />}
        {ready && domains.length === 0 && !adding && (
          <EmptyState icon={<Mail size={28} />} title="No mail yet">
            Make the mailboxes first. If a domain has its mail elsewhere now, nothing changes for
            anybody until you let it come here.
          </EmptyState>
        )}
        {data && domains.length > 0 && (
          <ul aria-label="Domains with mail" className="divide-y divide-line">
            {domains.map((d) => (
              <DomainItem
                key={d.id}
                domain={d}
                mail={data}
                staff={staff}
                onOpen={() => setOpened(d.id)}
              />
            ))}
          </ul>
        )}
        {ready &&
          canManage &&
          (adding ? (
            <NewMailDomain
              projectId={projectId}
              taken={domains.map((d) => d.name)}
              onCancel={() => setAdding(false)}
              onAdded={async (d) => {
                await refetch();
                setAdding(false);
                setOpened(d.id);
              }}
            />
          ) : (
            <div className="flex flex-wrap gap-2">
              <Button variant="primary" onClick={() => setMailbox({ what: "mailbox", projectId })}>
                <Plus aria-hidden size={16} />
                Add a mailbox
              </Button>
              <Button onClick={() => setAdding(true)}>Add a domain</Button>
            </div>
          ))}
      </div>
    </Card>
  );
  return (
    <div className="flex flex-col gap-6">
      {stopped}
      {list}
      <AddWindow add={mailbox} onClose={() => setMailbox(undefined)} />
      {domains.length > 0 && <Messages projectId={projectId} />}
    </div>
  );
}

/** How the server's own programs are, if that matters to somebody. */
function MailServerNotice({ mail, staff }: { mail: ListMailResponse; staff: boolean }) {
  if (mail.serverState === MailState.APPLYING) {
    return (
      <Notice tone="info">
        The mail server is being prepared. The first time, that takes a minute or two.
      </Notice>
    );
  }
  if (mail.serverState === MailState.FAILED) {
    return (
      <Notice tone="danger" title="The mail server does not run">
        {(staff && mail.serverMessage) || "Your host can see why."}
      </Notice>
    );
  }
  return staff && mail.serverMessage ? <Notice tone="warning">{mail.serverMessage}</Notice> : null;
}

function DomainItem({
  domain: d,
  mail,
  staff,
  onOpen,
}: {
  domain: MailDomain;
  mail: ListMailResponse;
  staff: boolean;
  onOpen: () => void;
}) {
  const use = describeMailUse(d.use);
  const state = describeMailState(d.state);
  const mine = (x: { domainId: string }) => x.domainId === d.id;
  return (
    <li className="flex flex-col gap-1 py-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="font-medium break-all">{d.name}</h3>
          <Badge tone={use.tone}>{use.label}</Badge>
          {d.proof && <Badge tone="lamp">Show that it is yours</Badge>}
          {state.tone !== "success" && !d.proof && <Badge tone={state.tone}>{state.label}</Badge>}
        </div>
        <Button aria-label={`Open ${d.name}`} onClick={onOpen}>
          Open
        </Button>
      </div>
      <p className="text-fg-muted">
        {describeContents(mail.mailboxes.filter(mine).length, mail.addresses.filter(mine).length)}
      </p>
      {staff && d.message && <p className="text-danger-fg">{d.message}</p>}
    </li>
  );
}

function NewMailDomain({
  projectId,
  taken,
  onCancel,
  onAdded,
}: {
  projectId: string;
  taken: string[];
  onCancel: () => void;
  onAdded: (d: MailDomain) => Promise<void>;
}) {
  const transport = useTransport();
  const [name, setName] = useState("");
  const [nameError, setNameError] = useState<string>();
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  const list = useId();
  // Those whose DNS is here are the likely ones. Without them, one types.
  const zones = useQuery(ZoneService.method.listZones, { projectId }, { retry: false });
  const likely = (zones.data?.zones ?? []).map((z) => z.name).filter((z) => !taken.includes(z));

  async function add(besideOthers: boolean) {
    const domain = name.trim();
    setNameError(domain ? undefined : "Enter a domain, such as example.com.");
    setError(undefined);
    if (!domain) return;
    setBusy(true);
    try {
      const res = await createClient(MailService, transport).addMailDomain({
        projectId,
        name: domain,
        besideOthers,
      });
      if (res.domain) await onAdded(res.domain);
    } catch (e) {
      setError(e);
      setBusy(false);
    }
  }

  return (
    <form
      aria-label="New domain"
      noValidate
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        void add(false);
      }}
      className="flex flex-col gap-3 border-t border-line pt-4"
    >
      <h3 className="font-medium">Add a domain</h3>
      <Field
        label="Domain"
        value={name}
        onChange={(e) => setName(e.target.value)}
        hint="What comes after the @, such as example.com."
        error={nameError}
        list={likely.length > 0 ? list : undefined}
        autoCapitalize="none"
        autoComplete="off"
        spellCheck={false}
        inputMode="url"
      />
      <datalist id={list}>
        {likely.map((z) => (
          <option key={z} value={z} />
        ))}
      </datalist>
      <DomainRefused error={error} busy={busy} onAllow={() => void add(true)} />
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Add the domain
        </Button>
        <Button onClick={onCancel} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
