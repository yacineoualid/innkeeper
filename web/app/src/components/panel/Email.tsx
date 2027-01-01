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
import {
  Button,
  Columns,
  Dialog,
  EmptyState,
  Field,
  Notice,
  PageHead,
  SelectField,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Mail, Plus } from "lucide-react";
import { type FormEvent, useId, useState } from "react";
import { useAsked } from "../../lib/asked.ts";
import { errorMessage } from "../../lib/errors.ts";
import { useItem } from "../../lib/items.ts";
import { mailInWords, mailRefreshInterval } from "../../lib/mail.ts";
import { isStaff, useCurrentUser } from "../../lib/session.ts";
import type { Adding } from "../../lib/windows.ts";
import { AddWindow } from "./add/AddWindow.tsx";
import { DomainRefused } from "./DomainRefused.tsx";
import { MailboxList } from "./MailboxList.tsx";
import { Messages } from "./Messages.tsx";
import { DomainChecks, ReadElsewhere } from "./mail/Beside.tsx";
import { DomainMail } from "./mail/DomainMail.tsx";
import { MailList } from "./mail/MailList.tsx";
import { NewAddress, OneAddress } from "./mail/OneAddress.tsx";
import { OneMailbox } from "./mail/OneMailbox.tsx";
import { SectionLink } from "./ProjectNav.tsx";
import { StoppedSenders } from "./StoppedSenders.tsx";

/** What stands in the address in the place of a mailbox or a domain: neither can be called so. */
const fromList = "from-a-list";
const newAddress = "new-address";

/**
 * The mail of a project's domains (ADR-0037, ADR-0082): all mailboxes, and one of them at the side. item is what is
 * open: an address, a domain, or something new.
 */
export function Email({
  projectId,
  canManage,
  item,
}: {
  projectId: string;
  canManage: boolean;
  item?: string;
}) {
  const staff = isStaff(useCurrentUser().data);
  const { data, error, isPending, refetch } = useQuery(
    MailService.method.listMail,
    { projectId },
    {
      refetchInterval: (query) =>
        mailRefreshInterval(query.state.data?.domains ?? [], query.state.data?.mailboxes),
    },
  );
  const open = useItem(projectId, "email");
  const close = () => open();
  // A domain without a mailbox, such as for addresses that lead to others.
  const [adding, setAdding] = useState(false);
  const [mailbox, setMailbox] = useState<Adding>();
  // Somebody came to add an address, perhaps with a name that they have said, and under this domain.
  const [called, setCalled] = useState<{ which?: string; fill?: string }>({});
  useAsked("mail", setCalled, !!data);
  const domains = data?.domains ?? [];
  const domain = domains.find((d) => d.name === item);
  const stopped = data && data.stopped.length > 0 && (
    <StoppedSenders
      projectId={projectId}
      stopped={data.stopped}
      canManage={canManage}
      onChange={refetch}
    />
  );
  const part = { canManage, onChange: refetch };
  if (data && domain) {
    return (
      <>
        {stopped}
        <DomainMail key={domain.id} {...part} domain={domain} mail={data} onRemoved={close} />
      </>
    );
  }
  if (data && item === fromList && canManage && domains.length > 0) {
    return <FromAList projectId={projectId} domains={domains} onChange={refetch} onClose={close} />;
  }
  const ready = !!data?.server;
  const box = data?.mailboxes.find((m) => m.address === item);
  const lead = box ? undefined : data?.addresses.find((a) => a.address === item);
  const under = (x: { domainId: string }) => domains.find((d) => d.id === x.domainId);
  const [boxDomain, leadDomain] = [box && under(box), lead && under(lead)];
  const own = new Set(data?.mailboxes.map((m) => m.address));
  const boxes = data?.mailboxes.length ?? 0;
  const leads = data?.addresses.filter((a) => !own.has(a.address)).length ?? 0;
  const [only] = domains.length === 1 ? domains : [];
  return (
    <>
      <PageHead
        title="Email"
        actions={
          ready &&
          canManage && (
            <>
              {domains.length > 0 && (
                <Button size="md" onClick={() => open(fromList)}>
                  Several from a list
                </Button>
              )}
              <Button
                variant="primary"
                size="md"
                onClick={() => setMailbox({ what: "mailbox", projectId })}
              >
                <Plus aria-hidden size={16} />
                Add a mailbox
              </Button>
            </>
          )
        }
      >
        {boxes + leads > 0
          ? mailInWords(boxes, leads)
          : "Mailboxes under your own domains, such as anna@example.com."}
      </PageHead>
      {stopped}
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && !ready && (
        <EmptyState icon={<Mail size={28} />} title="There can be no mail here yet">
          {data.why}
          {staff && (
            <>
              {" "}
              <Link to="/console/settings" hash="email" className="underline underline-offset-4">
                To the settings
              </Link>
            </>
          )}
        </EmptyState>
      )}
      {data && <MailServerNotice mail={data} staff={staff} />}
      {ready && domains.length === 0 && (
        <EmptyState
          icon={<Mail size={28} />}
          title="No mail yet"
          action={canManage && <Button onClick={() => setAdding(true)}>Add a domain</Button>}
        >
          Make the mailboxes first. If a domain has its mail elsewhere now, nothing changes for
          anybody until you let it come here.
        </EmptyState>
      )}
      {data && domains.length > 0 && (
        <Columns
          beside={
            <>
              {only && <DomainChecks domain={only} />}
              <Messages projectId={projectId} />
              {boxes > 0 && <ReadElsewhere mail={data} />}
            </>
          }
        >
          <MailList mail={data} canManage={canManage} />
          {ready && canManage && (
            <div className="flex flex-wrap gap-2">
              <Button onClick={() => open(newAddress)}>Add an address that leads to others</Button>
              <Button variant="ghost" onClick={() => setAdding(true)}>
                Add a domain
              </Button>
            </div>
          )}
        </Columns>
      )}
      {data && box && boxDomain && (
        <OneMailbox
          key={box.id}
          {...part}
          mailbox={box}
          domain={boxDomain}
          mail={data}
          onClose={close}
        />
      )}
      {lead && leadDomain && (
        <OneAddress key={lead.id} {...part} address={lead} domain={leadDomain} onClose={close} />
      )}
      {data && item === newAddress && canManage && (
        <NewAddress
          mail={data}
          wanted={called.which}
          called={called.fill}
          onChange={refetch}
          onClose={close}
        />
      )}
      {data && item?.includes(".") && !box && !lead && (
        <Notice tone="warning">There is no {item} here, or it was removed.</Notice>
      )}
      <AddWindow add={mailbox} onClose={() => setMailbox(undefined)} />
      <Dialog
        open={adding}
        onOpenChange={setAdding}
        title="A domain for mail"
        description="It gets its mail with its first mailbox by itself. This is for one that is to have none yet, only addresses that lead to others."
      >
        <NewMailDomain
          projectId={projectId}
          taken={domains.map((d) => d.name)}
          onCancel={() => setAdding(false)}
          onAdded={async (d) => {
            await refetch();
            setAdding(false);
            open(d.name);
          }}
        />
      </Dialog>
    </>
  );
}

/** Many mailboxes at once, from a list that somebody has: a page of its own, as it shows a table. */
function FromAList({
  projectId,
  domains,
  onChange,
  onClose,
}: {
  projectId: string;
  domains: MailDomain[];
  onChange: () => Promise<unknown>;
  onClose: () => void;
}) {
  const [id, setId] = useState(domains[0]?.id ?? "");
  const domain = domains.find((d) => d.id === id) ?? domains[0];
  return (
    <>
      <PageHead
        title="Mailboxes from a list"
        back={
          <SectionLink projectId={projectId} section="email">
            Email
          </SectionLink>
        }
      >
        Such as from a spreadsheet, or from another provider, with their mail if you like.
      </PageHead>
      {domains.length > 1 && (
        <div className="max-w-sm">
          <SelectField
            label="Names without an @ are under"
            value={id}
            onChange={(e) => setId(e.target.value)}
          >
            {domains.map((d) => (
              <option key={d.id} value={d.id}>
                {d.name}
              </option>
            ))}
          </SelectField>
        </div>
      )}
      {domain && <MailboxList domain={domain} onChange={onChange} onClose={onClose} />}
    </>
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
      className="flex flex-col gap-4"
    >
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
