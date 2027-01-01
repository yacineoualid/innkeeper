// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  LimitKind,
  type ListMailResponse,
  MailRecordPurpose,
  MailService,
  MailState,
  SiteService,
  ZoneService,
} from "@innkeeper/api";
import {
  Button,
  Checkbox,
  CopyButton,
  Dialog,
  Field,
  Notice,
  QrCode,
  SegmentedControl,
  SelectField,
  ShownOnce,
} from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, type ReactNode, useEffect, useRef, useState } from "react";
import { mailPorts, sizeFrom, sizeText } from "../../../lib/mail.ts";
import { projectPath, sectionParams } from "../../../lib/projects.ts";
import {
  handOnMailbox,
  type MailPlace,
  mailboxForm,
  mailPageThere,
  mailPlaces,
  phonePage,
  placeOf,
  readDomain,
  readMailbox,
  whereMailGoes,
} from "../../../lib/windows.ts";
import { DomainRefused } from "../DomainRefused.tsx";
import { Ends, Facts, NoRoom, useRoom, Worked } from "./parts.tsx";

interface Made {
  address: string;
  domainId: string;
  /** Empty if somebody has typed one of their own. */
  password: string;
}

/** A new mailbox: its name, and then all that whoever gets it needs (ADR-0081, decision 8). */
export function AddMailbox({
  projectId,
  domain,
  name,
  onClose,
}: {
  projectId: string;
  /** The domain that is chosen as the window opens. */
  domain?: string;
  name?: string;
  onClose: () => void;
}) {
  const [made, setMade] = useState<Made>();
  const mail = useQuery(
    MailService.method.listMail,
    { projectId },
    {
      // It says how far a mailbox is that was just made.
      refetchInterval: (q) =>
        made && q.state.data?.domains.find((d) => d.id === made.domainId)?.state !== MailState.READY
          ? 3_000
          : false,
    },
  );
  const zones = useQuery(ZoneService.method.listZones, { projectId }, { retry: false });
  const sites = useQuery(SiteService.method.listSites, { projectId }, { retry: false });
  const { full, isPending } = useRoom(projectId, LimitKind.MAILBOXES, !!made);
  const ready = !isPending && !!mail.data && !zones.isLoading && !sites.isLoading;
  let body: ReactNode;
  if (made && mail.data) {
    body = <Hand made={made} mail={mail.data} projectId={projectId} onClose={onClose} />;
  } else if (full) {
    body = (
      <NoRoom projectId={projectId} kind={LimitKind.MAILBOXES} room={full} onClose={onClose} />
    );
  } else if (mail.error) {
    body = <DomainRefused error={mail.error} busy={false} onAllow={() => {}} />;
  } else if (!ready || !mail.data) {
    body = <p className="text-fg-muted">Loading…</p>;
  } else if (!mail.data.server) {
    body = (
      <Notice tone="info" title="There can be no mail here yet">
        {mail.data.why}
      </Notice>
    );
  } else {
    body = (
      <Form
        projectId={projectId}
        mail={mail.data}
        places={mailPlaces(
          mail.data,
          (zones.data?.zones ?? []).map((z) => z.name),
          sites.data?.sites ?? [],
        )}
        wanted={domain}
        called={name}
        again={mail.refetch}
        onMade={setMade}
        onClose={onClose}
      />
    );
  }
  return (
    <Dialog
      open
      keep
      onOpenChange={(open) => !open && onClose()}
      title={made ? `${made.address} is there` : "Add a mailbox"}
    >
      {body}
    </Dialog>
  );
}

const another = "";

function Form({
  projectId,
  mail,
  places,
  wanted,
  called = "",
  again,
  onMade,
  onClose,
}: {
  projectId: string;
  mail: ListMailResponse;
  places: MailPlace[];
  wanted?: string;
  called?: string;
  again: () => Promise<unknown>;
  onMade: (made: Made) => void;
  onClose: () => void;
}) {
  const client = createClient(MailService, useTransport());
  const queries = useQueryClient();
  const first = useRef<HTMLInputElement>(null);
  useEffect(() => first.current?.focus(), []);
  const [typed, setTyped] = useState(called);
  const [chosen, setChosen] = useState((placeOf(places, wanted) ?? places[0])?.name ?? another);
  const [other, setOther] = useState("");
  const [size, setSize] = useState(sizeText(mail.usualSizeBytes));
  const [purpose, setPurpose] = useState("");
  const [own, setOwn] = useState(false);
  const [password, setPassword] = useState("");
  const [tried, setTried] = useState(false);
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);

  // Whoever types the whole address means that domain.
  const read = readMailbox(typed);
  const known = places.find((p) => p.name === read.domain);
  const domain = known?.name ?? (chosen === another ? readDomain(other) : chosen);
  const place = places.find((p) => p.name === domain);
  const address = `${read.name}@${domain}`;
  const taken = mail.mailboxes.some((m) => m.address === address);
  const bytes = sizeFrom(size);
  const problems = {
    name: !read.name
      ? "Enter what is before the @, such as anna."
      : taken
        ? `${address} is there already.`
        : read.domain && !known
          ? `Choose the domain beside it, and enter only ${read.name || "the name"} here.`
          : undefined,
    domain: !domain.includes(".") ? "Enter a domain, such as example.com." : undefined,
    size: "error" in bytes ? bytes.error : undefined,
    password: own && !password ? "Enter the password, or let us make one." : undefined,
  };

  async function add(besideOthers: boolean) {
    setTried(true);
    setError(undefined);
    if (Object.values(problems).some(Boolean) || "error" in bytes) return;
    setBusy(true);
    try {
      let id = place?.id;
      if (!id) {
        const res = await client.addMailDomain({ projectId, name: domain, besideOthers });
        id = res.domain?.id ?? "";
        // If the mailbox is refused, the domain has its mail all the same.
        await again();
      }
      const res = await client.createMailbox({
        domainId: id,
        name: read.name,
        sizeBytes: bytes.bytes,
        passwordName: purpose.trim(),
        password: own ? password : "",
      });
      await again();
      onMade({ address: res.mailbox?.address ?? address, domainId: id, password: res.password });
      void queries.invalidateQueries();
    } catch (e) {
      setError(e);
      setBusy(false);
    }
  }

  return (
    <form
      aria-label="New mailbox"
      noValidate
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        void add(false);
      }}
      className="flex flex-col gap-4"
    >
      <div className="flex flex-col gap-1.5">
        <div className="grid items-start gap-2.5 sm:grid-cols-2">
          <Field
            ref={first}
            label="Its address"
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            error={tried || taken ? problems.name : undefined}
            autoCapitalize="none"
            autoComplete="off"
            spellCheck={false}
          />
          <SelectField
            label="Domain"
            value={known?.name ?? chosen}
            disabled={!!known}
            onChange={(e) => setChosen(e.target.value)}
          >
            {places.map((p) => (
              <option key={p.name} value={p.name}>
                @{p.name}
              </option>
            ))}
            <option value={another}>Another domain…</option>
          </SelectField>
        </div>
        {!known && chosen === another && (
          <Field
            label="Which domain?"
            value={other}
            onChange={(e) => setOther(e.target.value)}
            error={tried ? problems.domain : undefined}
            autoCapitalize="none"
            autoComplete="off"
            spellCheck={false}
            inputMode="url"
          />
        )}
        <p role="status" className="text-fg-muted empty:hidden">
          {!taken &&
            mailboxForm.test(read.name) &&
            !problems.name &&
            !problems.domain &&
            (place?.id
              ? `${address} is free.`
              : `${domain} has no mail here yet: it gets it with this mailbox.`)}
        </p>
      </div>
      <Worked
        says={`It gets ${"error" in bytes ? "…" : sizeText(bytes.bytes)} GiB, and ${own ? "the password that you type" : "a password that we make"}.`}
        stuck={!!problems.size || (tried && !!problems.password)}
      >
        <Field
          label="Size (GiB)"
          value={size}
          onChange={(e) => setSize(e.target.value)}
          hint="It also counts towards the project's disk space."
          error={problems.size}
          inputMode="decimal"
        />
        <Field
          label="What the first password is for"
          value={purpose}
          onChange={(e) => setPurpose(e.target.value)}
          hint="Such as Anna's phone. You can leave it empty."
          maxLength={60}
          autoComplete="off"
        />
        <Checkbox
          label="Type a password of your own"
          hint="Otherwise we make one that nobody guesses, and show it once."
          checked={own}
          onChange={(e) => setOwn(e.target.checked)}
        />
        {own && (
          <Field
            label="Password"
            type="password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            hint="At least 12 characters, and one that is used nowhere else."
            error={tried ? problems.password : undefined}
            autoComplete="new-password"
          />
        )}
      </Worked>
      <DomainRefused error={error} busy={busy} onAllow={() => void add(true)} />
      <Ends>
        <Button type="submit" variant="primary" size="md" busy={busy} className="flex-1">
          Add it
        </Button>
        <Button size="md" disabled={busy} onClick={onClose}>
          Cancel
        </Button>
      </Ends>
    </form>
  );
}

/** How often it is asked whether others find the pages of a domain's mail, and for how long. */
const looks = { every: 10_000, most: 30 };

/** What whoever gets the mailbox needs: the password, which nobody sees again, and how to set it up. */
function Hand({
  made,
  mail,
  projectId,
  onClose,
}: {
  made: Made;
  mail: ListMailResponse;
  projectId: string;
  onClose: () => void;
}) {
  const [on, setOn] = useState<"phone" | "computer" | "browser">("phone");
  const d = mail.domains.find((x) => x.id === made.domainId);
  const records = useQuery(
    MailService.method.listMailRecords,
    { domainId: made.domainId },
    {
      retry: false,
      refetchOnWindowFocus: false,
      refetchInterval: (q) =>
        q.state.dataUpdateCount < looks.most &&
        !mailPageThere(q.state.data?.records, MailRecordPurpose.SETTINGS)
          ? looks.every
          : false,
    },
  ).data?.records;
  const goes = whereMailGoes(records);
  const name = d?.name ?? made.address.split("@")[1] ?? "";
  const page = mailPageThere(records, MailRecordPurpose.SETTINGS)
    ? phonePage(made.address)
    : undefined;
  const webmail =
    mail.webmail && mailPageThere(records, MailRecordPurpose.WEBMAIL)
      ? `https://webmail.${name}/`
      : undefined;
  // Its records are here, so the pages come without anybody.
  const comes = !!records?.find((r) => r.purpose === MailRecordPurpose.SETTINGS)?.byItself;
  const servers = (
    <Facts
      label="What a mail program asks for"
      facts={[
        ["Incoming mail (IMAP)", `${mail.server}, port ${mailPorts.imap}, SSL/TLS`],
        ["Outgoing mail (SMTP)", `${mail.server}, port ${mailPorts.sending}, SSL/TLS`],
        ["User name", made.address],
      ]}
    />
  );
  const toMail = (text: string) => (
    <Link
      to={projectPath}
      params={sectionParams(projectId, "email")}
      state={{ asked: { open: "mail", which: name } }}
      onClick={onClose}
      className="font-medium underline underline-offset-4"
    >
      {text}
    </Link>
  );
  return (
    <div className="flex flex-col gap-4">
      <p role="status" className="sr-only">
        {made.address} is there.
      </p>
      {made.password ? (
        <ShownOnce label="Its password" value={made.password}>
          You see it only now. Later, each phone and each program can get one of its own.
        </ShownOnce>
      ) : (
        <p>Its password is the one that you have typed.</p>
      )}
      {d?.proof ? (
        <Notice tone="warning">
          There is no mail for {name} here until you show that it is yours.{" "}
          {toMail("How that goes")}
        </Notice>
      ) : goes === "elsewhere" ? (
        <Notice tone="info">
          What people write to @{name} still arrives elsewhere. Make all mailboxes first, and then{" "}
          {toMail("let it come here")}.
        </Notice>
      ) : goes === "nowhere" ? (
        <Notice tone="info">
          Nobody can write to it yet: where the DNS of {name} is, some lines have to be entered.{" "}
          {toMail("Which ones")}
        </Notice>
      ) : d && d.state !== MailState.READY ? (
        <p className="text-fg-muted">
          The mail server takes it in now. With the first mailbox, that takes a minute or two.
        </p>
      ) : null}
      <SegmentedControl
        legend="Set it up on"
        name="set-up"
        value={on}
        onChange={setOn}
        options={[
          { value: "phone", label: "Phone" },
          { value: "computer", label: "Computer" },
          ...(mail.webmail ? [{ value: "browser" as const, label: "Browser" }] : []),
        ]}
      />
      {on === "phone" && (
        <>
          {page && (
            <div className="flex flex-wrap items-center gap-4">
              <QrCode
                value={page}
                label={`A code for the camera of a phone. It leads to autoconfig.${name}`}
              />
              <div className="flex flex-[1_1_12rem] flex-col gap-1">
                <p className="font-semibold">Point the phone’s camera at it</p>
                <p className="text-fg-muted">
                  An iPhone sets up all but the password. Is this the phone?{" "}
                  <a
                    href={page}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="underline underline-offset-4"
                  >
                    Open it here
                  </a>
                  .
                </p>
              </div>
            </div>
          )}
          {!page && comes && (
            <p className="text-fg-muted">
              A code for the camera of an iPhone comes here, as soon as the page behind it is there.
            </p>
          )}
          <p>
            {page ? "On other phones, enter" : "Enter"} the address and the password in the mail
            app. If it asks for more:
          </p>
          {servers}
        </>
      )}
      {on === "computer" && (
        <>
          <p>
            Enter the address and the password in the mail program.{" "}
            {page && (
              <>
                Thunderbird finds the rest by itself, and for Apple Mail there is{" "}
                <a
                  href={page}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="underline underline-offset-4"
                >
                  a file with the settings
                </a>
                .{" "}
              </>
            )}
            Outlook asks for this:
          </p>
          {servers}
        </>
      )}
      {on === "browser" &&
        (webmail ? (
          <p>
            At{" "}
            <a
              href={webmail}
              target="_blank"
              rel="noopener noreferrer"
              className="underline underline-offset-4 wrap-anywhere"
            >
              webmail.{name}
            </a>
            , with the address and the password.
          </p>
        ) : (
          <p className="text-fg-muted">
            {comes
              ? `At webmail.${name}, in a few minutes, with the address and the password.`
              : `At webmail.${name}, once that name leads here. ${goes === "nowhere" ? "It is one of the lines to enter." : ""}`}
          </p>
        ))}
      <Ends>
        <CopyButton
          variant="primary"
          size="md"
          className="flex-1"
          value={handOnMailbox({
            address: made.address,
            password: made.password,
            server: mail.server,
            phonePage: page,
            webmail,
          })}
        >
          Copy all of it, to hand it on
        </CopyButton>
        <Button size="md" onClick={onClose}>
          Done
        </Button>
      </Ends>
    </div>
  );
}
