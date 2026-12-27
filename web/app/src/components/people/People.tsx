// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type ListPeopleResponse,
  PeopleService,
  type Person,
  type PersonInvitation,
  type PersonRole,
} from "@innkeeper/api";
import { Button, Card, Checkbox, Field, Notice, SelectField, Switch } from "@innkeeper/ui";
import { UserPlus } from "lucide-react";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";
import { InvitationLink } from "../staff/Invitations.tsx";

/** Where people are: in a customer, or as guests in one project (ADR-0034). */
export type Place = { customerId: string } | { projectId: string };

/**
 * The people of a customer, or a project's guests, with their invitations. Who
 * manages them invites, changes roles and removes.
 */
export function People({
  place,
  title,
  intro,
  nobody,
  canManage,
  myId,
}: {
  place: Place;
  title: string;
  intro: string;
  /** What to say while there is nobody. */
  nobody: string;
  canManage: boolean;
  myId: string | undefined;
}) {
  const { data, error, isPending, refetch } = useQuery(PeopleService.method.listPeople, place, {
    // An invitation's email goes out within seconds.
    refetchInterval: (query) => (query.state.data && isSending(query.state.data) ? 3_000 : false),
  });
  return (
    <Card title={title}>
      <div className="flex flex-col gap-4">
        <p className="text-sm text-fg-muted">{intro}</p>
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data &&
          (data.people.length === 0 ? (
            <p className="text-fg-muted">{nobody}</p>
          ) : (
            <ul aria-label={title} className="divide-y divide-line rounded-md border border-line">
              {data.people.map((p) => (
                <PersonItem
                  key={p.user?.id}
                  person={p}
                  place={place}
                  roles={data.roles}
                  editable={canManage && p.user?.id !== myId}
                  emails={data.emails}
                  onChange={refetch}
                />
              ))}
            </ul>
          ))}
        {data && canManage && (
          <>
            <InviteForm place={place} data={data} onInvited={refetch} />
            <Invitations data={data} onChange={refetch} />
            {"customerId" in place && data.emails && (
              <EmailRecovery
                customerId={place.customerId}
                on={data.emailRecovery}
                onChange={refetch}
              />
            )}
          </>
        )}
      </div>
    </Card>
  );
}

function isSending(data: ListPeopleResponse) {
  return data.emails && data.invitations.some((i) => !i.emailedAt && !i.emailProblem);
}

const roleName = (roles: PersonRole[], id: string) => roles.find((r) => r.id === id)?.name ?? id;

function PersonItem({
  person,
  place,
  roles,
  editable,
  emails,
  onChange,
}: {
  person: Person;
  place: Place;
  roles: PersonRole[];
  editable: boolean;
  /** Whether emails can be sent. */
  emails: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [removing, setRemoving] = useState(false);
  // The SSH keys that stay, though their person goes.
  const [kept, setKept] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [sent, setSent] = useState(false);
  // The role picked but not yet saved, shown while a passkey is confirmed.
  const [picked, setPicked] = useState<string>();
  const user = person.user;
  if (!user) return null;
  const userId = user.id;
  const client = createClient(PeopleService, transport);

  async function act(action: () => Promise<unknown>) {
    setBusy(true);
    setError(undefined);
    try {
      await stepUp(action);
      setRemoving(false);
      await onChange();
      return true;
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
      setPicked(undefined);
    }
  }

  return (
    <li className="flex flex-col gap-3 p-3">
      <div className="flex flex-wrap items-center gap-3">
        <div className="min-w-0 flex-1">
          <p className="font-medium break-words">{user.name}</p>
          <p className="text-xs break-all text-fg-muted">
            {user.email} · Last here{" "}
            {person.lastActiveAt ? formatTime(person.lastActiveAt) : "never"}
            {!person.emailConfirmed && " · Address not confirmed yet"}
          </p>
        </div>
        {editable ? (
          <>
            <select
              aria-label={`Role of ${user.name}`}
              value={picked ?? person.role}
              disabled={busy}
              onChange={(e) => {
                // It can run twice, after a passkey: it keeps what was picked.
                const role = e.target.value;
                setPicked(role);
                void act(() => client.changeRole({ ...place, userId, role }));
              }}
              className="rounded-md border border-line-strong bg-surface px-2 py-1 text-sm outline-none focus-visible:ring-2 focus-visible:ring-focus"
            >
              {roles.map((r) => (
                <option key={r.id} value={r.id}>
                  {r.name}
                </option>
              ))}
            </select>
            {emails && person.emailConfirmed && !removing && (
              <Button
                disabled={busy}
                aria-label={`Lost passkeys? Send ${user.name} a link`}
                onClick={() =>
                  void act(() => client.sendRecovery({ ...place, userId })).then(
                    (ok) => ok && setSent(true),
                  )
                }
              >
                Lost passkeys?
              </Button>
            )}
            {!removing && (
              <Button onClick={() => setRemoving(true)} aria-label={`Remove ${user.name}`}>
                Remove
              </Button>
            )}
          </>
        ) : (
          <span className="text-sm">{roleName(roles, person.role)}</span>
        )}
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
      {sent && !error && (
        <Notice tone="success">
          An email goes to <strong className="break-all">{user.email}</strong>, with a link to make
          a new passkey. It works once, for 30 minutes.
        </Notice>
      )}
      {removing && (
        <Notice tone="warning">
          <div className="flex flex-col gap-3">
            <p>
              {user.name} loses access at once, and what they have open closes. Innkeeper cannot
              take back what they know: change the passwords of databases and of WordPress that they
              used.
            </p>
            {person.sshKeys.length > 0 && (
              <fieldset className="flex flex-col gap-2">
                <legend className="mb-1">SSH keys that they added, to remove too:</legend>
                {person.sshKeys.map((k) => (
                  <Checkbox
                    key={k.id}
                    label={`${k.name}, in ${k.project}`}
                    checked={!kept.includes(k.id)}
                    onChange={(e) =>
                      setKept(e.target.checked ? kept.filter((id) => id !== k.id) : [...kept, k.id])
                    }
                  />
                ))}
              </fieldset>
            )}
            <div className="flex flex-wrap gap-2">
              <Button
                variant="danger"
                busy={busy}
                onClick={() => {
                  const sshKeyIds = person.sshKeys
                    .map((k) => k.id)
                    .filter((id) => !kept.includes(id));
                  void act(() => client.removePerson({ ...place, userId, sshKeyIds }));
                }}
              >
                Remove {user.name}
              </Button>
              <Button onClick={() => setRemoving(false)} disabled={busy}>
                Keep
              </Button>
            </div>
          </div>
        </Notice>
      )}
    </li>
  );
}

function InviteForm({
  place,
  data,
  onInvited,
}: {
  place: Place;
  data: ListPeopleResponse;
  onInvited: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [email, setEmail] = useState("");
  const [role, setRole] = useState("member");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [invited, setInvited] = useState<{ email: string; url: string }>();

  async function invite(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    setInvited(undefined);
    try {
      const people = createClient(PeopleService, transport);
      const res = await stepUp(() => people.invitePerson({ ...place, email, role }));
      setInvited({ email: res.invitation?.email ?? email, url: res.url });
      setEmail("");
      await onInvited();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const description = data.roles.find((r) => r.id === role)?.description;
  return (
    <div className="flex flex-col gap-3">
      <form onSubmit={invite} className="grid gap-3 sm:grid-cols-[1fr_12rem_auto] sm:items-end">
        <Field
          label="Email address"
          type="email"
          required
          autoComplete="off"
          value={email}
          onChange={(e) => setEmail(e.target.value)}
        />
        <SelectField label="Role" value={role} onChange={(e) => setRole(e.target.value)}>
          {data.roles.map((r) => (
            <option key={r.id} value={r.id}>
              {r.name}
            </option>
          ))}
        </SelectField>
        <Button type="submit" variant="primary" busy={busy}>
          {!busy && <UserPlus aria-hidden size={14} />}
          Invite
        </Button>
      </form>
      {description && <p className="text-xs text-fg-muted">{description}</p>}
      {error && <Notice tone="danger">{error}</Notice>}
      {invited && <Invited {...invited} />}
    </div>
  );
}

/** What comes after an invitation: an email, or a link to pass on. */
export function Invited({ email, url }: { email: string; url: string }) {
  return url ? (
    <InvitationLink email={email} url={url} />
  ) : (
    <Notice tone="success">
      An email with a link goes to <strong>{email}</strong>. It works once, for 7 days.
    </Notice>
  );
}

function Invitations({
  data,
  onChange,
}: {
  data: ListPeopleResponse;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();
  if (data.invitations.length === 0) return null;

  async function cancel(id: string) {
    setBusy(id);
    setError(undefined);
    try {
      await createClient(PeopleService, transport).cancelInvitation({ id });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <div className="flex flex-col gap-2">
      <h3 className="font-medium">Invitations that nobody has accepted yet</h3>
      {error && <Notice tone="danger">{error}</Notice>}
      <ul aria-label="Invitations" className="divide-y divide-line rounded-md border border-line">
        {data.invitations.map((i) => (
          <li key={i.id} className="flex flex-wrap items-center gap-3 p-3">
            <div className="min-w-0 flex-1">
              <p className="font-medium break-all">
                {i.email} · {roleName(data.roles, i.role)}
              </p>
              <p className="text-xs text-fg-muted">
                Invited by {i.inviter || "somebody who is gone"} on {formatTime(i.createdAt)} ·
                Expires {formatTime(i.expiresAt)}
                {data.emails && !i.emailProblem && ` · ${emailState(i)}`}
              </p>
              {i.emailProblem && (
                <p className="text-xs text-danger">
                  The email could not be sent. {i.emailProblem} Invite them again once that is
                  mended.
                </p>
              )}
            </div>
            <Button
              busy={busy === i.id}
              disabled={busy !== undefined}
              onClick={() => void cancel(i.id)}
              aria-label={`Cancel the invitation for ${i.email}`}
            >
              Cancel
            </Button>
          </li>
        ))}
      </ul>
    </div>
  );
}

function emailState(i: PersonInvitation) {
  return i.emailedAt ? `Emailed ${formatTime(i.emailedAt)}` : "The email is on its way";
}

/** Whether a customer's people get back in by a link that they have sent to themselves. */
function EmailRecovery({
  customerId,
  on,
  onChange,
}: {
  customerId: string;
  on: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function set(wanted: boolean) {
    setBusy(true);
    setError(undefined);
    try {
      const people = createClient(PeopleService, transport);
      await stepUp(() => people.setEmailRecovery({ customerId, on: wanted }));
      await onChange();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-2 border-t border-line pt-4">
      <Switch
        label="Whoever loses their passkeys gets back in by a link to their mailbox"
        hint={
          on
            ? "They ask for it on the sign-in page. Whoever reads their emails could do so too."
            : "An owner sends the link here, with “Lost passkeys?”. To an owner, only the host sends one."
        }
        checked={on}
        disabled={busy}
        onChange={(wanted) => void set(wanted)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}
