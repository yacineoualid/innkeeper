// SPDX-License-Identifier: AGPL-3.0-only

import { timestampFromDate, timestampMs } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Terms, TermsRole, TermsService, type TermsVersion } from "@innkeeper/api";
import {
  Badge,
  Button,
  Card,
  Checkbox,
  Dialog,
  EmptyState,
  Field,
  Notice,
  PageHead,
  SelectField,
  TextArea,
} from "@innkeeper/ui";
import { ScrollText } from "lucide-react";
import { type FormEvent, useId, useState } from "react";
import { languageName } from "../../lib/billing.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime } from "../../lib/format.ts";
import { otherLanguages } from "../../lib/languages.ts";
import { termsRoleLabel, termsRoles } from "../../lib/shop.ts";
import { TermsText } from "./TermsText.tsx";
import { UsualTerms } from "./UsualTerms.tsx";

/** The host's own texts, with their versions (ADR-0045, decisions 18 to 20). */
export function TermsList({ canManage }: { canManage: boolean }) {
  const { data, error, isPending, refetch } = useQuery(TermsService.method.listTerms);
  const [adding, setAdding] = useState(false);
  const hold = data?.terms.filter((t) => !t.retiredAt) ?? [];
  const retired = data?.terms.filter((t) => t.retiredAt) ?? [];
  const box = "divide-y divide-line rounded-xl border border-line bg-surface px-5";
  return (
    <div className="flex flex-col gap-5">
      <PageHead
        title="Terms"
        actions={
          canManage &&
          data &&
          !adding && (
            <Button variant="primary" onClick={() => setAdding(true)}>
              Add a text
            </Button>
          )
        }
      >
        Your own texts, such as the terms of service. Customers read them in their panel, and agree
        to them there if you ask.
      </PageHead>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {adding && data && (
        <Card title="Add a text">
          <VersionForm
            label="New text"
            language={data.language}
            taken={hold.map((t) => t.role)}
            onDone={async () => {
              await refetch();
              setAdding(false);
            }}
            onCancel={() => setAdding(false)}
          />
        </Card>
      )}
      {data && hold.length === 0 && !adding && (
        <EmptyState icon={<ScrollText size={28} />} title="No texts yet">
          What they have to say depends on where you and your customers are. Below is what hosts
          usually need.
        </EmptyState>
      )}
      {hold.length > 0 && (
        <ul aria-label="Your terms" className={box}>
          {hold.map((t) => (
            <Item
              key={t.id}
              terms={t}
              customers={data?.customers ?? 0}
              language={data?.language}
              canManage={canManage}
              onChange={refetch}
            />
          ))}
        </ul>
      )}
      {retired.length > 0 && (
        <details>
          <summary className="cursor-pointer text-sm font-medium">
            Retired ({retired.length})
          </summary>
          <ul aria-label="Retired" className={`mt-3 ${box}`}>
            {retired.map((t) => (
              <Item key={t.id} terms={t} customers={data?.customers ?? 0} />
            ))}
          </ul>
        </details>
      )}
      <UsualTerms />
    </div>
  );
}

function Item({
  terms,
  customers,
  language,
  canManage = false,
  onChange,
}: {
  terms: Terms;
  /** How many there are. */
  customers: number;
  /** The one in which new versions are written. */
  language?: string;
  canManage?: boolean;
  onChange?: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [doing, setDoing] = useState<"version" | "retire" | "role">();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function retire() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(TermsService, transport).retireTerms({ termsId: terms.id });
      await onChange?.();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <li className="flex flex-col gap-3 py-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="flex min-w-0 flex-wrap items-center gap-2">
          <span className="min-w-0 font-medium break-words">{terms.name}</span>
          {!terms.retiredAt &&
            terms.role !== TermsRole.OTHER &&
            termsRoleLabel(terms.role) !== terms.name && (
              <Badge tone="neutral">{termsRoleLabel(terms.role)}</Badge>
            )}
        </p>
        {canManage && doing !== "version" && (
          <div className="flex flex-wrap gap-2">
            <Button aria-label={`New version of ${terms.name}`} onClick={() => setDoing("version")}>
              New version…
            </Button>
            <Button aria-label={`What it is: ${terms.name}`} onClick={() => setDoing("role")}>
              What it is…
            </Button>
            <Button aria-label={`Retire ${terms.name}`} onClick={() => setDoing("retire")}>
              Retire…
            </Button>
          </div>
        )}
      </div>
      {terms.retiredAt && (
        <p className="text-sm text-fg-muted">Retired {formatTime(terms.retiredAt)}.</p>
      )}
      <ul aria-label={`Versions of ${terms.name}`} className="flex flex-col gap-2">
        {terms.versions.map((v) => (
          <Version key={v.id} name={terms.name} version={v} customers={customers} />
        ))}
      </ul>
      {doing === "version" && (
        <VersionForm
          label={`New version of ${terms.name}`}
          terms={terms}
          language={language}
          onDone={async () => {
            await onChange?.();
            setDoing(undefined);
          }}
          onCancel={() => setDoing(undefined)}
        />
      )}
      {doing === "role" && (
        <RoleForm
          terms={terms}
          onDone={async () => {
            await onChange?.();
            setDoing(undefined);
          }}
          onCancel={() => setDoing(undefined)}
        />
      )}
      {doing === "retire" && (
        <Dialog
          open
          onOpenChange={(to) => !to && !busy && setDoing(undefined)}
          title={`Retire ${terms.name}?`}
          description="It holds no longer, and new customers do not see it. Who agreed to it stays known. If nobody did, it is removed."
          footer={
            <>
              <Button variant="danger" busy={busy} onClick={() => void retire()}>
                Retire it
              </Button>
              <Button onClick={() => setDoing(undefined)} disabled={busy}>
                Cancel
              </Button>
            </>
          }
        >
          {error && <Notice tone="danger">{error}</Notice>}
        </Dialog>
      )}
    </li>
  );
}

function Version({
  name,
  version: v,
  customers,
}: {
  name: string;
  version: TermsVersion;
  customers: number;
}) {
  const [open, setOpen] = useState(false);
  const later = v.holdsFrom && timestampMs(v.holdsFrom) > Date.now();
  return (
    <li className="flex flex-col gap-2 text-sm">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <span className="font-medium">Version {v.number}</span>{" "}
        {later && <Badge tone="info">Later</Badge>}{" "}
        <span className="text-fg-muted">
          {v.holdsFrom && `From ${formatDate(v.holdsFrom)} on`}
          {" · "}
          {v.asks ? `${v.agreed} of ${customers} customers agreed` : "nobody is asked to agree"}
          {v.createdBy && ` · by ${v.createdBy}`}
          {v.languages.length > 0 &&
            ` · in ${[v.language, ...v.languages].map(languageName).join(" and ")}`}
        </span>{" "}
        <button
          type="button"
          aria-expanded={open}
          aria-label={`${open ? "Close" : "Read"} version ${v.number} of ${name}`}
          onClick={() => setOpen(!open)}
          className="font-medium underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
        >
          {open ? "Close" : "Read"}
        </button>
      </div>
      {open && <TermsText versionId={v.id} />}
    </li>
  );
}

const roleHint =
  "So the shop knows where it belongs: at the foot of its pages, next to the order, or in the email that confirms one.";

/** Says what a text is (ADR-0051, decision 5). */
function RoleForm({
  terms,
  onDone,
  onCancel,
}: {
  terms: Terms;
  onDone: () => Promise<unknown>;
  onCancel: () => void;
}) {
  const id = useId();
  const transport = useTransport();
  const [role, setRole] = useState(terms.role);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function save(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      await createClient(TermsService, transport).setTermsRole({ termsId: terms.id, role });
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog
      open
      onOpenChange={(to) => !to && !busy && onCancel()}
      title={`What ${terms.name} is`}
      footer={
        <>
          <Button type="submit" form={id} variant="primary" busy={busy}>
            Save
          </Button>
          <Button onClick={onCancel} disabled={busy}>
            Cancel
          </Button>
        </>
      }
    >
      <form
        id={id}
        onSubmit={save}
        noValidate
        aria-label={`What ${terms.name} is`}
        className="flex flex-col gap-4"
      >
        <RoleField value={role} onChange={setRole} />
        {error && <Notice tone="danger">{error}</Notice>}
      </form>
    </Dialog>
  );
}

function RoleField({ value, onChange }: { value: TermsRole; onChange: (r: TermsRole) => void }) {
  return (
    <SelectField
      label="What it is"
      hint={roleHint}
      value={value}
      onChange={(e) => onChange(Number(e.target.value))}
    >
      {termsRoles.map((r) => (
        <option key={r.value} value={r.value}>
          {r.label}
        </option>
      ))}
    </SelectField>
  );
}

type Words = { name: string; body: string };

/** Adds a text with its first version, or a version to one that is there. */
function VersionForm({
  label,
  terms,
  language: said,
  taken = [],
  onDone,
  onCancel,
}: {
  label: string;
  /** The text that gets a version. Without one, a new text is added. */
  terms?: Terms;
  /** The host's usual language, in which the text itself is written. */
  language?: string;
  /** What there is a text for already. */
  taken?: TermsRole[];
  onDone: () => Promise<unknown>;
  onCancel?: () => void;
}) {
  const transport = useTransport();
  const language = said || "en";
  const [role, setRole] = useState(
    () => terms?.role ?? termsRoles.find((r) => !taken.includes(r.value))?.value ?? TermsRole.OTHER,
  );
  const [name, setName] = useState("");
  const [body, setBody] = useState("");
  const [words, setWords] = useState<Record<string, Words | undefined>>({});
  // The fields of the other languages begin anew, and open, with a text that comes from us.
  const [drafted, setDrafted] = useState(0);
  const [from, setFrom] = useState("");
  const [asks, setAsks] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function publish(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      const client = createClient(TermsService, transport);
      const version = {
        body,
        // A day of the calendar is kept in UTC.
        holdsFrom: from ? timestampFromDate(new Date(`${from}T00:00:00Z`)) : undefined,
        asks,
        words: otherLanguages(language).flatMap(({ code }) => {
          const w = words[code];
          return w?.name.trim() || w?.body.trim() ? [{ language: code, ...w }] : [];
        }),
      };
      if (terms) await client.addTermsVersion({ termsId: terms.id, version });
      else await client.createTerms({ name, role, version });
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  async function draft() {
    setBusy(true);
    setError(undefined);
    try {
      const all = (await createClient(TermsService, transport).draftTerms({ role })).words;
      const first = all.find((w) => w.language === language) ?? all[0];
      setName(first?.name ?? "");
      setBody(first?.body ?? "");
      setWords(Object.fromEntries(all.filter((w) => w !== first).map((w) => [w.language, w])));
      setDrafted((n) => n + 1);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      onSubmit={publish}
      noValidate
      aria-label={label}
      className={
        terms ? "flex flex-col gap-4 rounded-md border border-line p-3" : "flex flex-col gap-4"
      }
    >
      {terms ? (
        <p className="text-sm font-medium">New version</p>
      ) : (
        <>
          <RoleField value={role} onChange={setRole} />
          <Field
            label="Name"
            hint="Such as Terms of service. It cannot be changed later."
            required
            maxLength={80}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </>
      )}
      {role === TermsRole.WITHDRAWAL && (
        <div className="flex flex-col items-start gap-2">
          <p className="text-sm text-fg-muted">
            The EU has a model text for this, for whoever sells there. Used word for word, it tells
            consumers what the law wants.
          </p>
          <Button onClick={() => void draft()} disabled={busy}>
            Begin with the EU's model text
          </Button>
        </div>
      )}
      <TextArea
        label="Text"
        hint="Plain text. Start a heading with #, an item of a list with -, and put words in bold between **."
        rows={12}
        required
        value={body}
        onChange={(e) => setBody(e.target.value)}
      />
      {otherLanguages(language).map(({ code }) => (
        <OtherLanguage
          key={`${code} ${drafted}`}
          language={code}
          words={words[code]}
          onChange={(w) => setWords({ ...words, [code]: w })}
        />
      ))}
      <div className="sm:max-w-64">
        <Field
          label="Holds from"
          hint="Empty for at once."
          type="date"
          value={from}
          onChange={(e) => setFrom(e.target.value)}
        />
      </div>
      <Checkbox
        label="Ask customers to agree"
        hint="Their owners are asked in the panel. Otherwise they are only told that it is there."
        checked={asks}
        onChange={(e) => setAsks(e.target.checked)}
      />
      <p className="text-sm text-fg-muted">
        A version never changes once it is published. Your customers' owners get an email about it,
        if this server can send some.
      </p>
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Publish
        </Button>
        {onCancel && (
          <Button onClick={onCancel} disabled={busy}>
            Cancel
          </Button>
        )}
      </div>
    </form>
  );
}

/** The same text in another language. It is published with the version, and holds as it does. */
function OtherLanguage({
  language,
  words = { name: "", body: "" },
  onChange,
}: {
  language: string;
  words?: Words;
  onChange: (words: Words) => void;
}) {
  const into = languageName(language);
  const [open] = useState(words.body !== "");
  return (
    <details open={open}>
      <summary className="cursor-pointer text-sm font-medium">In {into}, too</summary>
      <div className="mt-3 flex flex-col gap-3">
        <Field
          label={`Name in ${into}`}
          maxLength={80}
          lang={language}
          value={words.name}
          onChange={(e) => onChange({ ...words, name: e.target.value })}
        />
        <TextArea
          label={`Text in ${into}`}
          rows={12}
          lang={language}
          value={words.body}
          onChange={(e) => onChange({ ...words, body: e.target.value })}
        />
      </div>
    </details>
  );
}
