// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import {
  type ListMailResponse,
  type Mailbox,
  type MailDomain,
  MailService,
  SpamLevel,
} from "@innkeeper/api";
import {
  Aside,
  Button,
  buttonClasses,
  Field,
  Meter,
  More,
  moreRow,
  Notice,
  SegmentedControl,
  TextArea,
  textLink,
} from "@innkeeper/ui";
import {
  ArrowRight,
  ClockFading,
  Download,
  KeyRound,
  Laptop,
  type LucideIcon,
  Smartphone,
} from "lucide-react";
import { type FormEvent, type ReactNode, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { formatDate, sentence } from "../../../lib/format.ts";
import {
  addressesFrom,
  describeFetch,
  passwordUse,
  shortly,
  sizeFrom,
  sizeText,
  spamLevels,
  whatReads,
} from "../../../lib/mail.ts";
import { formatBytes } from "../../../lib/nodes.ts";
import { StepUpCancelled } from "../../../lib/stepup.ts";
import { useStepUp } from "../../StepUp.tsx";
import { FetchLine, MailboxFetch } from "../MailboxFetch.tsx";
import { LeadsTo } from "./OneAddress.tsx";
import { type NewPassword, PasswordFields, PasswordNotice } from "./passwords.tsx";
import { useWebmail } from "./useWebmail.tsx";

interface PartProps {
  mailbox: Mailbox;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}

type Part = "size" | "password" | "lists" | "copies" | "fetch" | "remove";

/** One mailbox, at the side of the list: who reads it, what becomes of spam, and all else about it. */
export function OneMailbox({
  mailbox: m,
  domain: d,
  mail,
  canManage,
  onChange,
  onClose,
}: PartProps & {
  domain: MailDomain;
  mail: ListMailResponse;
  onClose: () => void;
}) {
  // One of its parts is open at a time.
  const [open, setOpen] = useState<Part>();
  const toggle = (part: Part) => setOpen((was) => (was === part ? undefined : part));
  // A password that was just made, which nobody sees again.
  const [made, setMade] = useState<NewPassword>();
  const webmail = useWebmail(m);
  const mayOpen = canManage && mail.mayOpen;
  const full = m.usedBytes >= m.sizeBytes;
  const copies = mail.addresses.find((a) => a.address === m.address);
  const part = { mailbox: m, canManage, onChange };
  const page = `https://webmail.${d.name}/`;
  return (
    <Aside
      open
      title={m.address}
      description={
        m.countedAt
          ? m.messages === 1
            ? "1 message"
            : `${m.messages.toLocaleString("en")} messages`
          : "Not counted yet"
      }
      onClose={onClose}
    >
      {mayOpen ? (
        <Button variant="primary" size="md" busy={webmail.opening} onClick={webmail.open}>
          Read it in the browser
        </Button>
      ) : (
        mail.webmail && (
          <a
            href={page}
            target="_blank"
            rel="noopener noreferrer"
            className={buttonClasses({ variant: "primary", size: "md" })}
          >
            Read it in the browser
          </a>
        )
      )}
      {webmail.said}
      <div className="flex flex-col gap-2">
        <Meter
          label={full ? "Full: it refuses new mail" : "Used"}
          value={Number(m.usedBytes)}
          max={Number(m.sizeBytes)}
          format={(n) => formatBytes(BigInt(Math.round(n)))}
        />
        {canManage && open !== "size" && (
          <button type="button" className={textButton} onClick={() => setOpen("size")}>
            Change its size
          </button>
        )}
        {open === "size" && <Size {...part} onClose={() => setOpen(undefined)} />}
      </div>
      <Readers
        {...part}
        adding={open === "password"}
        onAdding={(on) => setOpen(on ? "password" : undefined)}
        made={
          made && (
            <PasswordNotice made={made} server={mail.server} onDone={() => setMade(undefined)} />
          )
        }
        onPassword={setMade}
      />
      <Spam
        {...part}
        looksForSpam={mail.looksForSpam}
        lists={open === "lists"}
        onLists={() => toggle("lists")}
      />
      {canManage && (
        <div className="flex flex-col divide-y divide-line border-y border-line">
          <Opens
            icon={<ArrowRight size={20} />}
            title="Send copies to somebody"
            says={copies ? `They go to ${shortly(copies.to, m.address)}` : "Nobody gets any"}
            open={open === "copies"}
            onToggle={() => toggle("copies")}
          >
            <LeadsTo
              domain={d}
              address={copies}
              name={m.address}
              copies
              onChange={onChange}
              onDone={() => setOpen(undefined)}
            />
          </Opens>
          {mail.webmail && (
            <a href={page} target="_blank" rel="noopener noreferrer" className={moreRow}>
              <More icon={<ClockFading size={20} />} title="Say that you are away">
                In the browser, under Settings and Filters
              </More>
            </a>
          )}
          <Opens
            icon={<Download size={20} />}
            title="Bring its mail from another provider"
            says={
              m.fetch && describeFetch(m.fetch).tone !== "danger"
                ? undefined
                : "Once, or each hour for two weeks"
            }
            below={m.fetch && <FetchLine fetch={m.fetch} />}
            open={open === "fetch"}
            onToggle={() => toggle("fetch")}
          >
            <MailboxFetch mailbox={m} onChange={onChange} onClose={() => setOpen(undefined)} />
          </Opens>
        </div>
      )}
      {canManage &&
        (open === "remove" ? (
          <Remove
            {...part}
            copies={copies?.to ?? []}
            onRemoved={onClose}
            onClose={() => setOpen(undefined)}
          />
        ) : (
          <div>
            <Button variant="ghost" onClick={() => setOpen("remove")}>
              <span className="text-danger-fg">Remove this mailbox…</span>
            </Button>
          </div>
        ))}
    </Aside>
  );
}

const textButton = `w-fit ${textLink} pointer-coarse:min-h-11`;

/** A line that opens what it is about below itself. */
function Opens({
  icon,
  title,
  says,
  below,
  open,
  onToggle,
  children,
}: {
  icon: ReactNode;
  title: string;
  says?: string;
  /** What goes on with it, also while it is closed. */
  below?: ReactNode;
  open: boolean;
  onToggle: () => void;
  children: ReactNode;
}) {
  return (
    <div>
      <button type="button" aria-expanded={open} onClick={onToggle} className={moreRow}>
        <More icon={icon} title={title}>
          {says}
        </More>
      </button>
      {below && <div className="pb-3 ps-8">{below}</div>}
      {open && <div className="pb-4">{children}</div>}
    </div>
  );
}

function Size({ mailbox: m, onChange, onClose }: PartProps & { onClose: () => void }) {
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
      className="flex flex-col gap-3"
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

/** As the API has it (post.MaxPasswords). */
const mostPasswords = 10;

const readerIcons: Record<ReturnType<typeof whatReads>, LucideIcon> = {
  phone: Smartphone,
  computer: Laptop,
  other: KeyRound,
};

/** Who reads it: a password for each phone and each program. */
function Readers({
  mailbox: m,
  canManage,
  onChange,
  adding,
  onAdding,
  made,
  onPassword,
}: PartProps & {
  adding: boolean;
  onAdding: (on: boolean) => void;
  /** The one that was just made, to be seen once. */
  made: ReactNode;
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
    <section aria-label="Who reads it" className="flex flex-col gap-2">
      <div className="flex flex-wrap items-baseline justify-between gap-x-3">
        <h3 className="text-lg font-semibold">Who reads it</h3>
        <span className="text-fg-muted">One password for each</span>
      </div>
      {made}
      {m.passwords.length === 0 ? (
        <p className="text-fg-muted">Nobody can sign in to it: it has no password.</p>
      ) : (
        <ul aria-label={`Passwords of ${m.address}`} className="divide-y divide-line">
          {m.passwords.map((p) => {
            const Icon = readerIcons[whatReads(p.name)];
            return (
              <li key={p.id} className="flex items-center gap-3 py-2.5">
                <Icon aria-hidden size={20} className="shrink-0 text-fg-muted" />
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="font-medium [overflow-wrap:anywhere]">{p.name}</span>
                  <span className="text-fg-muted">
                    {sentence(
                      passwordUse(p) || (p.createdAt ? `since ${formatDate(p.createdAt)}` : ""),
                    ).replace(/\.$/, "")}
                  </span>
                </span>
                {canManage && (
                  <Button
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
                )}
              </li>
            );
          })}
        </ul>
      )}
      {canManage && !adding && m.passwords.length < mostPasswords && (
        <div>
          <Button onClick={() => onAdding(true)}>Let another phone or program in</Button>
        </div>
      )}
      {canManage && m.passwords.length >= mostPasswords && (
        <p className="text-fg-muted">
          It has {mostPasswords} passwords, which is the most. Take back one that nobody uses.
        </p>
      )}
      {adding && (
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
              onAdding(false);
            });
          }}
          className="flex flex-col gap-3 rounded-lg border border-line p-4"
        >
          <PasswordFields
            name={name}
            onName={setName}
            own={own}
            onOwn={setOwn}
            password={password}
            onPassword={setPassword}
          />
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant="primary" busy={busy === "new"}>
              Make the password
            </Button>
            <Button disabled={!!busy} onClick={() => onAdding(false)}>
              Cancel
            </Button>
          </div>
        </form>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </section>
  );
}

/** How strict it is with spam, and whose mail always or never comes in (ADR-0038). */
function Spam({
  mailbox: m,
  canManage,
  onChange,
  looksForSpam,
  lists,
  onLists,
}: PartProps & {
  /** Whether the server looks for spam at all. */
  looksForSpam: boolean;
  lists: boolean;
  onLists: () => void;
}) {
  const client = createClient(MailService, useTransport());
  const saved = {
    level: m.filter?.level || SpamLevel.NORMAL,
    allow: m.filter?.allow ?? [],
    block: m.filter?.block ?? [],
  };
  const [allow, setAllow] = useState(saved.allow.join("\n"));
  const [block, setBlock] = useState(saved.block.join("\n"));
  // The one that is on its way, so that the choice does not jump back meanwhile.
  const [chosen, setChosen] = useState<SpamLevel>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const level = chosen ?? saved.level;

  async function save(filter: typeof saved) {
    setBusy(true);
    setError(undefined);
    try {
      await client.setMailboxFilter({ mailboxId: m.id, filter });
      await onChange();
      return true;
    } catch (e) {
      setError(errorMessage(e));
      return false;
    } finally {
      setBusy(false);
      setChosen(undefined);
    }
  }

  const about = spamLevels.find((l) => l.level === level);
  return (
    <section aria-label="Spam" className="flex flex-col gap-3">
      <h3 className="text-lg font-semibold">Spam</h3>
      {!looksForSpam && (
        <Notice tone="warning">
          This server does not look for spam. Only the list of those whose mail never comes in is
          used.
        </Notice>
      )}
      {canManage ? (
        <SegmentedControl
          legend="What looks like spam"
          hideLegend
          name="spam"
          value={String(level)}
          onChange={(v) => {
            setChosen(Number(v));
            void save({ ...saved, level: Number(v) });
          }}
          options={spamLevels
            .toReversed()
            .map((l) => ({ value: String(l.level), label: l.brief ?? l.label }))}
        />
      ) : (
        <p>{about?.label}</p>
      )}
      <p className="text-fg-muted">{about?.about}</p>
      {canManage && (
        <button type="button" aria-expanded={lists} className={textButton} onClick={onLists}>
          Always let in, and never
        </button>
      )}
      {lists && (
        <form
          aria-label={`Always let in, and never, for ${m.address}`}
          noValidate
          onSubmit={(e) => {
            e.preventDefault();
            void save({
              level: saved.level,
              allow: addressesFrom(allow),
              block: addressesFrom(block),
            }).then((ok) => ok && onLists());
          }}
          className="flex flex-col gap-3 rounded-lg border border-line p-4"
        >
          <TextArea
            label="Always comes in"
            value={allow}
            onChange={(e) => setAllow(e.target.value)}
            hint="Addresses or whole domains, one on each line. It counts only if the message proves that it is from there."
            rows={3}
            autoCapitalize="none"
            spellCheck={false}
          />
          <TextArea
            label="Never comes in"
            value={block}
            onChange={(e) => setBlock(e.target.value)}
            hint="Addresses or whole domains. Whoever writes from there hears that you do not want it."
            rows={3}
            autoCapitalize="none"
            spellCheck={false}
          />
          {looksForSpam && (
            <p className="text-fg-muted">
              Move spam from the inbox into the folder Junk, and what is wrong there out of it: the
              server learns from both. Junk is emptied after 30 days.
            </p>
          )}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant="primary" busy={busy}>
              Save
            </Button>
            <Button disabled={busy} onClick={onLists}>
              Cancel
            </Button>
          </div>
        </form>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </section>
  );
}

function Remove({
  mailbox: m,
  copies,
  onChange,
  onRemoved,
  onClose,
}: PartProps & { copies: string[]; onRemoved: () => void; onClose: () => void }) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  async function remove() {
    setBusy(true);
    setError(undefined);
    try {
      await stepUp(() => createClient(MailService, transport).removeMailbox({ mailboxId: m.id }));
      onRemoved();
      await onChange();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-3 rounded-lg border border-line p-4">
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
