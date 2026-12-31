// SPDX-License-Identifier: AGPL-3.0-only

import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type EndedProject,
  EndedWait,
  EndingService,
  type ListEndedResponse,
} from "@innkeeper/api";
import { Button, Card, Checkbox, Field, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { dayOf, dayText } from "../../lib/billing.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, sentence } from "../../lib/format.ts";

interface PartProps {
  canManage: boolean;
  onChange: () => Promise<unknown>;
}

/** Projects whose product has ended, and when they are removed (ADR-0050). */
export function EndedProjects({ canManage, onChange }: PartProps) {
  const { data, error } = useQuery(EndingService.method.listEnded);
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data) return null;
  return (
    <Card
      title="Projects whose product has ended"
      description="They are suspended, and their people can still download what is in their backups."
    >
      <div className="flex flex-col gap-4 text-sm">
        {data.projects.length === 0 ? (
          <p className="text-fg-muted">None.</p>
        ) : (
          <ul aria-label="Projects whose product has ended" className="divide-y divide-line">
            {data.projects.map((p) => (
              <Ended key={p.projectId} project={p} canManage={canManage} onChange={onChange} />
            ))}
          </ul>
        )}
        {canManage ? (
          <Removal key={`${data.remove} ${data.removeDays}`} ended={data} onChange={onChange} />
        ) : (
          <p>
            {data.remove
              ? `They are removed ${data.removeDays} days after the end.`
              : "They are not removed by themselves."}
          </p>
        )}
      </div>
    </Card>
  );
}

const waits: Record<EndedWait, string> = {
  [EndedWait.UNSPECIFIED]: "",
  [EndedWait.NO_BACKUPS]:
    "It is not removed: there is no place for backups, so nothing of it could come back.",
  [EndedWait.STAFF]: "It is not removed while it is suspended for something else, too.",
  [EndedWait.NOBODY]: "It is not removed: its customer has no owner who could be written to.",
  [EndedWait.BACKUP_FAILED]:
    "It was not removed, as its last backup did not work. Look at its backups, and remove it yourself.",
};

/** What becomes of it, in words. */
function becomes(p: EndedProject): string {
  if (p.wait === EndedWait.BACKUP_FAILED && p.problem) {
    return `${waits[p.wait]} It said: ${sentence(p.problem)}`;
  }
  if (p.wait) return waits[p.wait];
  if (!p.removeOn) return "It stays until you remove it.";
  const said = p.saidOn
    ? `Its owners read of it on ${formatDate(p.saidOn)}.`
    : "Its owners get an email a week before.";
  return `It is removed on ${formatDate(p.removeOn)}. ${said}`;
}

function Ended({ project: p, canManage, onChange }: PartProps & { project: EndedProject }) {
  const client = createClient(EndingService, useTransport());
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function keep(until?: Date) {
    setBusy(true);
    setError(undefined);
    try {
      await client.keepEnded({
        projectId: p.projectId,
        until: until && timestampFromDate(until),
      });
      setAsking(false);
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <li className="flex flex-col gap-2 py-3">
      <p className="break-words">
        <Link
          to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
          params={{ projectId: p.projectId }}
          className="font-medium underline underline-offset-4"
        >
          {p.name}
        </Link>
        {p.customerId && (
          <>
            {" "}
            of{" "}
            <Link
              to="/console/customers/$customerId"
              params={{ customerId: p.customerId }}
              className="underline underline-offset-4"
            >
              {p.customerName}
            </Link>
          </>
        )}
      </p>
      <p>Its product ended on {p.endedOn && formatDate(p.endedOn)}.</p>
      <p className="break-words">
        {p.keepUntil && `You keep it until ${formatDate(p.keepUntil)} at least. `}
        {becomes(p)}
      </p>
      {error && !asking && <Notice tone="danger">{error}</Notice>}
      {canManage && !asking && (
        <div className="flex flex-wrap gap-2">
          <Button aria-label={`Keep ${p.name} longer`} onClick={() => setAsking(true)}>
            Keep it longer…
          </Button>
          {p.keepUntil && (
            <Button
              aria-label={`Do not keep ${p.name} longer`}
              busy={busy}
              onClick={() => void keep()}
            >
              Take that back
            </Button>
          )}
        </div>
      )}
      {asking && (
        <KeepForm
          name={p.name}
          busy={busy}
          failure={error}
          onCancel={() => setAsking(false)}
          onDone={(until) => void keep(until)}
        />
      )}
    </li>
  );
}

function KeepForm({
  name,
  busy,
  failure,
  onDone,
  onCancel,
}: {
  name: string;
  busy: boolean;
  failure?: string;
  onDone: (until: Date) => void;
  onCancel: () => void;
}) {
  const [until, setUntil] = useState(() => dayText(new Date(Date.now() + 30 * 86_400_000)));
  const [error, setError] = useState<string>();
  function submit(event: FormEvent) {
    event.preventDefault();
    const day = dayOf(until);
    if (!day) return setError("Choose a day.");
    setError(undefined);
    onDone(day);
  }
  return (
    <form
      onSubmit={submit}
      noValidate
      aria-label={`Keep ${name} longer`}
      className="flex flex-col gap-3 border-s-2 border-line ps-4"
    >
      <Field
        label="Keep it until"
        type="date"
        hint="It stays suspended. Before it is removed, its owners get another email."
        error={error}
        className="sm:max-w-80"
        value={until}
        onChange={(e) => setUntil(e.target.value)}
      />
      {failure && <Notice tone="danger">{failure}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Keep it
        </Button>
        <Button onClick={onCancel}>Cancel</Button>
      </div>
    </form>
  );
}

/** Whether they are removed by themselves, and when. */
function Removal({ ended, onChange }: Pick<PartProps, "onChange"> & { ended: ListEndedResponse }) {
  const client = createClient(EndingService, useTransport());
  const [remove, setRemove] = useState(ended.remove);
  const [days, setDays] = useState(String(ended.removeDays));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function save(event: FormEvent) {
    event.preventDefault();
    const n = Number(days);
    if (remove && (!/^\d{1,3}$/.test(days.trim()) || n < 7 || n > 365)) {
      return setError("Enter a number of days from 7 to 365.");
    }
    setBusy(true);
    setError(undefined);
    try {
      await client.saveRemoval({ remove, removeDays: remove ? n : ended.removeDays });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <form
      onSubmit={(e) => void save(e)}
      noValidate
      aria-label="Removing projects whose product has ended"
      className="flex flex-col gap-4 border-t border-line pt-4"
    >
      <Checkbox
        label="Remove them after some time"
        hint="Their owners get an email a week before. A last backup is kept for 30 days, from which you can bring a project back."
        checked={remove}
        onChange={(e) => setRemove(e.target.checked)}
      />
      {remove && (
        <Field
          label="Days after the end"
          hint={
            ended.remove
              ? undefined
              : "For those whose product has ended already, they count from today."
          }
          inputMode="numeric"
          autoComplete="off"
          className="sm:max-w-80"
          value={days}
          onChange={(e) => setDays(e.target.value)}
        />
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <div>
        <Button type="submit" busy={busy}>
          Save
        </Button>
      </div>
    </form>
  );
}
