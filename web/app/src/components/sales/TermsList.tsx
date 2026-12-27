// SPDX-License-Identifier: AGPL-3.0-only

import { timestampFromDate, timestampMs } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Terms, TermsService, type TermsVersion } from "@innkeeper/api";
import { Badge, Button, Card, Checkbox, Field, Notice, TextArea } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime } from "../../lib/format.ts";
import { TermsText } from "./TermsText.tsx";
import { UsualTerms } from "./UsualTerms.tsx";

/** The host's own texts, with their versions (ADR-0045, decisions 18 to 20). */
export function TermsList({ canManage }: { canManage: boolean }) {
  const { data, error, isPending, refetch } = useQuery(TermsService.method.listTerms);
  const hold = data?.terms.filter((t) => !t.retiredAt) ?? [];
  const retired = data?.terms.filter((t) => t.retiredAt) ?? [];
  return (
    <>
      <Card
        title="Your terms"
        description="Your own texts, such as the terms of service. Customers read them in their panel, and agree to them there if you ask."
      >
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && hold.length === 0 && <p className="text-fg-muted">There is none yet.</p>}
        {hold.length > 0 && (
          <ul aria-label="Your terms" className="divide-y divide-line">
            {hold.map((t) => (
              <Item
                key={t.id}
                terms={t}
                customers={data?.customers ?? 0}
                canManage={canManage}
                onChange={refetch}
              />
            ))}
          </ul>
        )}
        {retired.length > 0 && (
          <details className="mt-3">
            <summary className="cursor-pointer text-sm font-medium">
              Retired ({retired.length})
            </summary>
            <ul aria-label="Retired" className="divide-y divide-line">
              {retired.map((t) => (
                <Item key={t.id} terms={t} customers={data?.customers ?? 0} />
              ))}
            </ul>
          </details>
        )}
      </Card>
      {canManage && data && (
        <Card title="Add a text">
          <VersionForm label="New text" key={data.terms.length} onDone={refetch} />
        </Card>
      )}
      <UsualTerms />
    </>
  );
}

function Item({
  terms,
  customers,
  canManage = false,
  onChange,
}: {
  terms: Terms;
  /** How many there are. */
  customers: number;
  canManage?: boolean;
  onChange?: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [doing, setDoing] = useState<"version" | "retire">();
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
        <p className="min-w-0 font-medium break-words">{terms.name}</p>
        {canManage && !doing && (
          <div className="flex flex-wrap gap-2">
            <Button aria-label={`New version of ${terms.name}`} onClick={() => setDoing("version")}>
              New version…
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
          onDone={async () => {
            await onChange?.();
            setDoing(undefined);
          }}
          onCancel={() => setDoing(undefined)}
        />
      )}
      {doing === "retire" && (
        <Notice tone="warning" title={`Retire ${terms.name}?`}>
          <div className="flex flex-col gap-3">
            <p>
              It holds no longer, and new customers do not see it. Who agreed to it stays known. If
              nobody did, it is removed.
            </p>
            <div className="flex flex-wrap gap-2">
              <Button variant="danger" busy={busy} onClick={() => void retire()}>
                Retire it
              </Button>
              <Button onClick={() => setDoing(undefined)} disabled={busy}>
                Cancel
              </Button>
            </div>
            {error && <p className="font-medium text-danger-fg">{error}</p>}
          </div>
        </Notice>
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
        <span className="font-medium">Version {v.number}</span>
        {later && <Badge tone="info">Later</Badge>}
        <span className="text-fg-muted">
          {v.holdsFrom && `From ${formatDate(v.holdsFrom)} on`}
          {" · "}
          {v.asks ? `${v.agreed} of ${customers} customers agreed` : "nobody is asked to agree"}
          {v.createdBy && ` · by ${v.createdBy}`}
        </span>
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

/** Adds a text with its first version, or a version to one that is there. */
function VersionForm({
  label,
  terms,
  onDone,
  onCancel,
}: {
  label: string;
  /** The text that gets a version. Without one, a new text is added. */
  terms?: Terms;
  onDone: () => Promise<unknown>;
  onCancel?: () => void;
}) {
  const transport = useTransport();
  const [name, setName] = useState("");
  const [body, setBody] = useState("");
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
      };
      if (terms) await client.addTermsVersion({ termsId: terms.id, version });
      else await client.createTerms({ name, version });
      await onDone();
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
        <Field
          label="Name"
          hint="Such as Terms of service. It cannot be changed later."
          required
          maxLength={80}
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
      )}
      <TextArea
        label="Text"
        hint="Plain text. Start a heading with #, an item of a list with -, and put words in bold between **."
        rows={12}
        required
        value={body}
        onChange={(e) => setBody(e.target.value)}
      />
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
