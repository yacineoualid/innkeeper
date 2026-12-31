// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type MailAddress, type Mailbox, type MailDomain, MailService } from "@innkeeper/api";
import { Button, Card, Checkbox, Field, Meter, Notice } from "@innkeeper/ui";
import { ExternalLink, Plus } from "lucide-react";
import { type FormEvent, useState } from "react";
import type { Asked } from "../../lib/asked.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { byFullness, mailPorts, nameOf, passwordUse, sizeFrom, sizeText } from "../../lib/mail.ts";
import { formatBytes } from "../../lib/nodes.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { openInNewTab } from "../../lib/tabs.ts";
import { useStepUp } from "../StepUp.tsx";
import { CopyField } from "./CopyField.tsx";
import { FetchLine, MailboxFetch } from "./MailboxFetch.tsx";
import { MailboxFilter } from "./MailboxFilter.tsx";
import { MailboxList } from "./MailboxList.tsx";

/** A password that is shown once. */
export interface NewPassword {
  address: string;
  password: string;
}

/** The mailboxes of a domain, with their sizes and passwords. */
export function Mailboxes({
  domain: d,
  asked,
  mailboxes,
  addresses,
  usual,
  looksForSpam,
  mayOpen,
  canManage,
  onChange,
  onPassword,
}: {
  domain: MailDomain;
  /** What somebody came for: a new one, several from a list, or something about one of them. */
  asked?: Asked;
  mailboxes: Mailbox[];
  /** Those that lead to others: one with the name of a mailbox sends copies on. */
  addresses: MailAddress[];
  /** The size of a new one, in bytes. */
  usual: bigint;
  /** Whether the server looks for spam. */
  looksForSpam: boolean;
  /** Whether they can be opened in webmail without their passwords. */
  mayOpen: boolean;
  canManage: boolean;
  onChange: () => Promise<unknown>;
  onPassword: (made: NewPassword | undefined) => void;
}) {
  const [adding, setAdding] = useState<"one" | "list" | undefined>(
    !canManage
      ? undefined
      : asked?.part === "new"
        ? "one"
        : asked?.part === "list"
          ? "list"
          : undefined,
  );
  return (
    <Card
      title="Mailboxes"
      description="Each has an address of its own, and passwords of its own: one for each phone or program."
      actions={
        canManage &&
        !adding && (
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => setAdding("list")}>Add from a list</Button>
            <Button variant="primary" onClick={() => setAdding("one")}>
              <Plus aria-hidden size={16} />
              Add a mailbox
            </Button>
          </div>
        )
      }
    >
      <div className="flex flex-col gap-4">
        {adding === "list" && (
          <MailboxList domain={d} onChange={onChange} onClose={() => setAdding(undefined)} />
        )}
        {adding === "one" && (
          <NewMailbox
            domain={d}
            called={asked?.fill}
            usual={usual}
            onCancel={() => setAdding(undefined)}
            onCreated={async (made) => {
              onPassword(made);
              await onChange();
              setAdding(undefined);
            }}
          />
        )}
        {mailboxes.length === 0 && !adding && (
          <p className="text-fg-muted">There are no mailboxes under {d.name} yet.</p>
        )}
        {mailboxes.length > 0 && (
          <ul aria-label={`Mailboxes of ${d.name}`} className="divide-y divide-line">
            {byFullness(mailboxes).map((m) => (
              <MailboxItem
                key={m.id}
                mailbox={m}
                asked={asked?.which === m.address ? asked.part : undefined}
                copies={addresses.find((a) => a.address === m.address)?.to ?? []}
                looksForSpam={looksForSpam}
                mayOpen={mayOpen}
                canManage={canManage}
                onChange={onChange}
                onPassword={onPassword}
              />
            ))}
          </ul>
        )}
      </div>
    </Card>
  );
}

/** What is asked for each new password: what it is for, and whether one types it. */
function PasswordFields({
  name,
  onName,
  nameLabel,
  hint,
  own,
  onOwn,
  password,
  onPassword,
}: {
  name: string;
  onName: (v: string) => void;
  nameLabel: string;
  hint: string;
  own: boolean;
  onOwn: (v: boolean) => void;
  password: string;
  onPassword: (v: string) => void;
}) {
  return (
    <>
      <Field
        label={nameLabel}
        value={name}
        onChange={(e) => onName(e.target.value)}
        hint={hint}
        maxLength={60}
        autoComplete="off"
      />
      <Checkbox
        label="Type a password of your own"
        hint="Otherwise we make one that nobody guesses, and show it once."
        checked={own}
        onChange={(e) => onOwn(e.target.checked)}
      />
      {own && (
        <Field
          label="Password"
          type="password"
          value={password}
          onChange={(e) => onPassword(e.target.value)}
          hint="At least 12 characters, and one that is used nowhere else."
          autoComplete="new-password"
        />
      )}
    </>
  );
}

function NewMailbox({
  domain: d,
  called = "",
  usual,
  onCancel,
  onCreated,
}: {
  domain: MailDomain;
  /** The name with which the form begins. */
  called?: string;
  usual: bigint;
  onCancel: () => void;
  onCreated: (made: NewPassword | undefined) => Promise<void>;
}) {
  const transport = useTransport();
  const [name, setName] = useState(called);
  const [size, setSize] = useState(sizeText(usual));
  const [passwordName, setPasswordName] = useState("");
  const [own, setOwn] = useState(false);
  const [password, setPassword] = useState("");
  const [problems, setProblems] = useState<{ name?: string; size?: string }>({});
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  async function create(e: FormEvent) {
    e.preventDefault();
    // Whoever types the whole address means the same.
    const typed = name.trim().toLowerCase();
    const short = typed.endsWith(`@${d.name}`) ? nameOf(typed) : typed;
    const bytes = sizeFrom(size);
    const found = {
      name: short ? undefined : "Enter what is before the @, such as anna.",
      size: "error" in bytes ? bytes.error : undefined,
    };
    setProblems(found);
    setError(undefined);
    if (found.name || "error" in bytes) return;
    if (own && !password) {
      setError("Enter the password, or let us make one.");
      return;
    }
    setBusy(true);
    try {
      const res = await createClient(MailService, transport).createMailbox({
        domainId: d.id,
        name: short,
        sizeBytes: bytes.bytes,
        passwordName: passwordName.trim(),
        password: own ? password : "",
      });
      await onCreated(
        res.password && res.mailbox
          ? { address: res.mailbox.address, password: res.password }
          : undefined,
      );
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <form
      aria-label="New mailbox"
      noValidate
      onSubmit={(e) => void create(e)}
      className="flex flex-col gap-3 rounded-md border border-line p-4"
    >
      <h3 className="font-medium">Add a mailbox</h3>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field
          label="Name"
          value={name}
          onChange={(e) => setName(e.target.value)}
          hint={`Before @${d.name}, such as anna.`}
          error={problems.name}
          autoCapitalize="none"
          autoComplete="off"
          spellCheck={false}
        />
        <Field
          label="Size (GiB)"
          value={size}
          onChange={(e) => setSize(e.target.value)}
          hint="It also counts towards the project's disk space."
          error={problems.size}
          inputMode="decimal"
        />
      </div>
      <PasswordFields
        name={passwordName}
        onName={setPasswordName}
        nameLabel="What the first password is for"
        hint="Such as Anna's phone. You can leave it empty."
        own={own}
        onOwn={setOwn}
        password={password}
        onPassword={setPassword}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Create the mailbox
        </Button>
        <Button disabled={busy} onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </form>
  );
}

function MailboxItem({
  mailbox: m,
  asked,
  copies,
  looksForSpam,
  mayOpen,
  canManage,
  onChange,
  onPassword,
}: {
  mailbox: Mailbox;
  /** What somebody came for, such as its passwords. */
  asked?: string;
  /** Who gets copies of its mail. */
  copies: string[];
  looksForSpam: boolean;
  /** Whether it can be opened in webmail without its password. */
  mayOpen: boolean;
  canManage: boolean;
  onChange: () => Promise<unknown>;
  onPassword: (made: NewPassword | undefined) => void;
}) {
  const [open, setOpen] = useState<"passwords" | "fetch" | "spam" | "size" | "remove" | undefined>(
    canManage && asked === "passwords" ? asked : undefined,
  );
  const toggle = (what: typeof open) => setOpen((was) => (was === what ? undefined : what));
  const full = m.usedBytes >= m.sizeBytes;
  const transport = useTransport();
  const [opening, setOpening] = useState(false);
  const [problem, setProblem] = useState<string>();
  // Where the webmail waits when the browser blocked the new tab.
  const [blocked, setBlocked] = useState<string>();

  async function openWebmail() {
    setProblem(undefined);
    setBlocked(undefined);
    setOpening(true);
    try {
      const href = await openInNewTab(async () => {
        const res = await createClient(MailService, transport).openMailbox({ mailboxId: m.id });
        return `${res.url}#${res.ticket}`;
      });
      if (href) setBlocked(href);
    } catch (e) {
      setProblem(errorMessage(e));
    } finally {
      setOpening(false);
    }
  }

  return (
    <li className="flex flex-col gap-3 py-3">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-48 flex-1 flex-col gap-1">
          <h3 className="font-medium break-all">{m.address}</h3>
          <div className="max-w-xs">
            <Meter
              label={full ? "Full: it refuses new mail" : "Used"}
              value={Number(m.usedBytes)}
              max={Number(m.sizeBytes)}
              format={(n) => formatBytes(BigInt(Math.round(n)))}
            />
          </div>
          <p className="text-xs text-fg-muted">
            {m.countedAt
              ? m.messages === 1
                ? "1 message"
                : `${m.messages.toLocaleString("en")} messages`
              : "Not counted yet"}
            {" · "}
            {m.passwords.length === 1 ? "1 password" : `${m.passwords.length || "no"} passwords`}
          </p>
          {copies.length > 0 && (
            <p className="text-xs break-words text-fg-muted">Copies go to {copies.join(", ")}</p>
          )}
        </div>
        {canManage && (
          <div className="flex flex-wrap gap-2">
            {mayOpen && (
              <Button
                aria-label={`Open webmail of ${m.address}`}
                busy={opening}
                onClick={() => void openWebmail()}
              >
                <ExternalLink aria-hidden size={14} />
                Open webmail
              </Button>
            )}
            <Button
              aria-label={`Passwords of ${m.address}`}
              aria-expanded={open === "passwords"}
              onClick={() => toggle("passwords")}
            >
              Passwords
            </Button>
            <Button
              aria-label={`Fetch mail into ${m.address}`}
              aria-expanded={open === "fetch"}
              onClick={() => toggle("fetch")}
            >
              Fetch mail
            </Button>
            <Button
              aria-label={`Spam of ${m.address}`}
              aria-expanded={open === "spam"}
              onClick={() => toggle("spam")}
            >
              Spam
            </Button>
            <Button
              aria-label={`Size of ${m.address}`}
              aria-expanded={open === "size"}
              onClick={() => toggle("size")}
            >
              Size
            </Button>
            <Button
              aria-label={`Remove ${m.address}`}
              aria-expanded={open === "remove"}
              onClick={() => toggle("remove")}
            >
              Remove
            </Button>
          </div>
        )}
      </div>
      {blocked && (
        <Notice tone="info">
          Your browser did not open a new tab.{" "}
          <a
            href={blocked}
            target="_blank"
            rel="noopener noreferrer"
            className="font-medium underline underline-offset-4"
            onClick={() => setBlocked(undefined)}
          >
            Open the webmail of {m.address}
          </a>{" "}
          within a minute, or try again.
        </Notice>
      )}
      {problem && <Notice tone="danger">{problem}</Notice>}
      {m.fetch && <FetchLine fetch={m.fetch} />}
      {open === "fetch" && (
        <MailboxFetch mailbox={m} onChange={onChange} onClose={() => setOpen(undefined)} />
      )}
      {open === "passwords" && (
        <Passwords mailbox={m} onChange={onChange} onPassword={onPassword} />
      )}
      {open === "spam" && (
        <MailboxFilter
          mailbox={m}
          looksForSpam={looksForSpam}
          onChange={onChange}
          onClose={() => setOpen(undefined)}
        />
      )}
      {open === "size" && (
        <Size mailbox={m} onChange={onChange} onClose={() => setOpen(undefined)} />
      )}
      {open === "remove" && (
        <Remove
          mailbox={m}
          copies={copies}
          onChange={onChange}
          onClose={() => setOpen(undefined)}
        />
      )}
    </li>
  );
}

/** As the API has it (post.MaxPasswords). */
const mostPasswords = 10;

function Passwords({
  mailbox: m,
  onChange,
  onPassword,
}: {
  mailbox: Mailbox;
  onChange: () => Promise<unknown>;
  onPassword: (made: NewPassword | undefined) => void;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [name, setName] = useState("");
  const [own, setOwn] = useState(false);
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();
  const client = createClient(MailService, transport);

  async function run(what: string, work: () => Promise<void>) {
    setBusy(what);
    setError(undefined);
    try {
      await work();
      await onChange();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <div className="flex flex-col gap-3 rounded-md border border-line p-4">
      {m.passwords.length === 0 ? (
        <p className="text-fg-muted">Nobody can sign in to it: it has no password.</p>
      ) : (
        <ul aria-label={`Passwords of ${m.address}`} className="divide-y divide-line">
          {m.passwords.map((p) => (
            <li key={p.id} className="flex flex-wrap items-center justify-between gap-3 py-2">
              <span>
                {p.name}{" "}
                <span className="text-xs text-fg-muted">
                  since {formatTime(p.createdAt)}
                  {passwordUse(p) && `, ${passwordUse(p)}`}
                </span>
              </span>
              <Button
                variant="ghost"
                busy={busy === p.id}
                aria-label={`Take back ${p.name}`}
                onClick={() =>
                  void run(p.id, async () => {
                    await client.removeMailPassword({ mailboxId: m.id, passwordId: p.id });
                  })
                }
              >
                Take back
              </Button>
            </li>
          ))}
        </ul>
      )}
      {m.passwords.length < mostPasswords ? (
        <form
          aria-label={`New password for ${m.address}`}
          noValidate
          onSubmit={(e) => {
            e.preventDefault();
            if (!name.trim()) {
              setError("Say what the password is for, such as Anna's phone.");
              return;
            }
            void run("new", async () => {
              const res = await stepUp(() =>
                client.addMailPassword({
                  mailboxId: m.id,
                  name: name.trim(),
                  password: own ? password : "",
                }),
              );
              onPassword(res.password ? { address: m.address, password: res.password } : undefined);
              setName("");
              setPassword("");
              setOwn(false);
            });
          }}
          className="flex flex-col gap-3 border-t border-line pt-3"
        >
          <PasswordFields
            name={name}
            onName={setName}
            nameLabel="A new password for"
            hint="Such as Anna's phone. If it is lost, take back this one alone."
            own={own}
            onOwn={setOwn}
            password={password}
            onPassword={setPassword}
          />
          <div>
            <Button type="submit" busy={busy === "new"}>
              Add the password
            </Button>
          </div>
        </form>
      ) : (
        <p className="text-fg-muted">
          It has {mostPasswords} passwords, which is the most. Take back one that nobody uses.
        </p>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

function Size({
  mailbox: m,
  onChange,
  onClose,
}: {
  mailbox: Mailbox;
  onChange: () => Promise<unknown>;
  onClose: () => void;
}) {
  const transport = useTransport();
  const [size, setSize] = useState(sizeText(m.sizeBytes));
  const [problem, setProblem] = useState<string>();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  async function save(e: FormEvent) {
    e.preventDefault();
    const bytes = sizeFrom(size);
    setProblem("error" in bytes ? bytes.error : undefined);
    if ("error" in bytes) return;
    setBusy(true);
    setError(undefined);
    try {
      await createClient(MailService, transport).updateMailbox({
        mailboxId: m.id,
        sizeBytes: bytes.bytes,
      });
      await onChange();
      onClose();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  const bytes = sizeFrom(size);
  return (
    <form
      aria-label={`Size of ${m.address}`}
      noValidate
      onSubmit={(e) => void save(e)}
      className="flex flex-col gap-3 rounded-md border border-line p-4"
    >
      <Field
        label="Size (GiB)"
        value={size}
        onChange={(e) => setSize(e.target.value)}
        error={problem}
        inputMode="decimal"
      />
      {"bytes" in bytes && bytes.bytes < m.usedBytes && (
        <Notice tone="warning">
          It has more than that already. All of it stays, and new mail is refused until there is
          room.
        </Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Save the size
        </Button>
        <Button disabled={busy} onClick={onClose}>
          Cancel
        </Button>
      </div>
    </form>
  );
}

function Remove({
  mailbox: m,
  copies,
  onChange,
  onClose,
}: {
  mailbox: Mailbox;
  copies: string[];
  onChange: () => Promise<unknown>;
  onClose: () => void;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  async function remove() {
    setBusy(true);
    setError(undefined);
    try {
      await stepUp(() => createClient(MailService, transport).removeMailbox({ mailboxId: m.id }));
      await onChange();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-3 rounded-md border border-line p-4">
      <p>
        <strong className="font-medium">All mail in {m.address} goes with it.</strong>{" "}
        {copies.length > 0
          ? `New mail to it goes to ${copies.join(", ")} alone.`
          : "New mail to it is refused. To keep the address, let it lead to another mailbox afterwards."}
      </p>
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button variant="danger" busy={busy} onClick={() => void remove()}>
          Remove {m.address}
        </Button>
        <Button disabled={busy} onClick={onClose}>
          Keep it
        </Button>
      </div>
    </div>
  );
}

/** A new password, with all that a mail program asks for. */
export function PasswordNotice({
  made,
  server,
  onDone,
}: {
  made: NewPassword;
  server: string;
  onDone: () => void;
}) {
  return (
    <Notice tone="info" title={`The password for ${made.address}`}>
      <div className="flex flex-col gap-3">
        <p>
          It is shown only now: we keep only what it is checked against. Enter it in the mail
          program, or give it to whoever has the mailbox. If it is lost, add another one.
        </p>
        <CopyField caption="User name and address" label="Address" value={made.address} />
        <CopyField caption="Password" label="Password" value={made.password} />
        <p className="text-xs">
          Many programs ask for nothing else. Others want the server too, which is {server}.
        </p>
        <div>
          <Button onClick={onDone}>Done</Button>
        </div>
      </div>
    </Notice>
  );
}

/** What to enter where a mail program does not find it by itself. */
export function ProgramSettings({
  domain,
  server,
  webmail,
}: {
  domain: string;
  server: string;
  webmail: boolean;
}) {
  const page = `https://autoconfig.${domain}/`;
  const rows: [string, string][] = [
    ["User name", "the whole address"],
    ["Incoming mail (IMAP)", `${server}, port ${mailPorts.imap}, SSL/TLS`],
    ["Outgoing mail (SMTP)", `${server}, port ${mailPorts.sending}, SSL/TLS, with a password`],
    ["Or POP3", `${server}, port ${mailPorts.pop3}, SSL/TLS`],
  ];
  return (
    <Card
      title={webmail ? "Webmail, and settings for mail programs" : "Settings for mail programs"}
    >
      <div className="flex flex-col gap-3">
        {webmail && (
          <p>
            In the browser, everybody with a mailbox reads their mail, sorts it by rules, and has
            answers sent while they are away, at{" "}
            <a
              href={`https://webmail.${domain}/`}
              target="_blank"
              rel="noopener noreferrer"
              className="wrap-anywhere underline underline-offset-4"
            >
              https://webmail.{domain}/
            </a>
            . They sign in with their address and password.
          </p>
        )}
        <p>
          Thunderbird and many others need the address and a password only. For iPhones, iPads and
          Macs there is a file with the settings, at a page that you can give to everybody with a
          mailbox:{" "}
          <a
            href={page}
            target="_blank"
            rel="noopener noreferrer"
            className="wrap-anywhere underline underline-offset-4"
          >
            {page}
          </a>
        </p>
        <p>In Outlook, and wherever else you are asked for more:</p>
        <dl className="grid gap-x-4 gap-y-1 text-sm sm:grid-cols-[max-content_1fr]">
          {rows.map(([k, v]) => (
            <div key={k} className="contents">
              <dt className="text-fg-muted">{k}</dt>
              <dd className="break-words">{v}</dd>
            </div>
          ))}
        </dl>
      </div>
    </Card>
  );
}
