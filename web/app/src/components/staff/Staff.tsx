// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type CreateInvitationResponse,
  type Invitation,
  type Member,
  type Role,
  SshKeyService,
  TeamService,
} from "@innkeeper/api";
import {
  Aside,
  Button,
  buttonClasses,
  Card,
  ChoiceGroup,
  Columns,
  Dialog,
  Field,
  Notice,
  PageHead,
  Skeleton,
  Thing,
  Things,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { UserMinus } from "lucide-react";
import { type FormEvent, useId, useRef, useState } from "react";
import { useAsked } from "../../lib/asked.ts";
import { errorMessage } from "../../lib/errors.ts";
import { dayIn } from "../../lib/format.ts";
import { askedWhen, hereWhen } from "../../lib/people.ts";
import { sectionParams } from "../../lib/projects.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { Opens } from "../Opens.tsx";
import { useStepUp } from "../StepUp.tsx";
import { initials } from "../UserMenu.tsx";
import { InvitationLink } from "./InvitationLink.tsx";

const choicesOf = (roles: Role[]) =>
  roles.map((r) => ({ value: r.id, label: r.name, hint: r.description }));

/** Who works for the host, what each may do, and who was asked to come. */
export function Staff({ myId, canManage }: { myId: string; canManage: boolean }) {
  const roles = useQuery(TeamService.method.listRoles);
  const members = useQuery(TeamService.method.listMembers);
  const asked = useQuery(TeamService.method.listInvitations);
  const [letting, setLetting] = useState(false);
  const [open, setOpen] = useState<string>();
  const list = roles.data?.roles ?? [];
  const people = members.data?.members ?? [];
  const invited = asked.data?.invitations ?? [];
  const error = roles.error ?? members.error ?? asked.error;
  const ready = !!roles.data && !!members.data && !!asked.data;
  useAsked("person", () => setLetting(true), ready && canManage);
  const roleName = (id: string) => list.find((r) => r.id === id)?.name ?? id;
  const one = people.find((m) => m.user?.id === open);

  return (
    <div className="flex flex-col gap-5">
      <PageHead
        title="Staff"
        actions={
          ready &&
          canManage && (
            <Button variant="primary" size="md" onClick={() => setLetting(true)}>
              Let somebody in…
            </Button>
          )
        }
      >
        Who works here, and what each may do. Customers have their own people.
      </PageHead>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {!ready && !error && <Skeleton className="h-64" />}
      {ready && (
        <Columns
          beside={
            <Card title="What the roles are for">
              <dl className="flex flex-col gap-3 text-sm">
                {list.map((r) => (
                  <div key={r.id}>
                    <dt className="font-medium">{r.name}</dt>
                    <dd className="text-fg-muted">{r.description}</dd>
                  </div>
                ))}
              </dl>
            </Card>
          }
        >
          <Things label="Staff">
            {people.map((m) => (
              <PersonRow
                key={m.user?.id}
                member={m}
                role={roleName(m.role)}
                me={m.user?.id === myId}
                onOpen={canManage ? () => setOpen(m.user?.id) : undefined}
              />
            ))}
            {invited.map((i) => (
              <InvitedRow
                key={i.id}
                invitation={i}
                role={roleName(i.role)}
                canManage={canManage}
                onChange={asked.refetch}
              />
            ))}
          </Things>
        </Columns>
      )}
      {letting && (
        <LetIn roles={list} onClose={() => setLetting(false)} onInvited={asked.refetch} />
      )}
      {one && (
        <OnePerson
          key={open}
          member={one}
          roles={list}
          onClose={() => setOpen(undefined)}
          onChange={members.refetch}
        />
      )}
    </div>
  );
}

function PersonRow({
  member: m,
  role,
  me,
  onOpen,
}: {
  member: Member;
  role: string;
  me: boolean;
  /** Without it, nothing of them can be changed here. */
  onOpen?: () => void;
}) {
  const user = m.user;
  if (!user) return null;
  return (
    <Thing
      icon={<span className="text-sm font-semibold">{initials(user.name, user.email)}</span>}
      quiet={!me}
      title={<span className="font-semibold [overflow-wrap:anywhere]">{user.name}</span>}
      words
      aside={
        <>
          <span className="font-medium">{role}</span>{" "}
          <span className="text-fg-muted">{me ? "That is you" : hereWhen(m.lastActiveAt)}</span>
        </>
      }
      actions={
        me ? (
          <Link to="/console/account" className={buttonClasses()}>
            Your account
          </Link>
        ) : (
          onOpen && (
            <Button onClick={onOpen} aria-label={`Change… ${user.name}`}>
              Change…
            </Button>
          )
        )
      }
    >
      {user.email}
    </Thing>
  );
}

function InvitedRow({
  invitation: i,
  role,
  canManage,
  onChange,
}: {
  invitation: Invitation;
  role: string;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function takeBack() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(TeamService, transport).revokeInvitation({ id: i.id });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Thing
      icon={<span className="text-sm font-semibold">{initials("", i.email)}</span>}
      quiet
      title={<span className="font-semibold [overflow-wrap:anywhere]">{i.email}</span>}
      words
      aside={
        <>
          <span className="font-medium">{role}</span>
          {i.expiresAt && (
            <span className="text-fg-muted">
              The link works until {dayIn(timestampDate(i.expiresAt))}
            </span>
          )}
        </>
      }
      actions={
        canManage && (
          <Button
            busy={busy}
            onClick={() => void takeBack()}
            aria-label={`Take back the invitation for ${i.email}`}
          >
            Take back
          </Button>
        )
      }
    >
      Invited {askedWhen(i.createdAt)} by {i.inviter?.name ?? "somebody who is gone"}
      {error && <span className="block text-danger-fg">{error}</span>}
    </Thing>
  );
}

/** The window that lets somebody work here: their address, and what they may do. */
function LetIn({
  roles,
  onClose,
  onInvited,
}: {
  roles: Role[];
  onClose: () => void;
  onInvited: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const form = useId();
  const field = useRef<HTMLInputElement>(null);
  const [email, setEmail] = useState("");
  const [role, setRole] = useState("support");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [made, setMade] = useState<CreateInvitationResponse>();

  async function invite(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      const team = createClient(TeamService, transport);
      setMade(await stepUp(() => team.createInvitation({ email, role })));
      await onInvited();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog
      open
      // The link is seen only here.
      keep={!!made}
      onOpenChange={(now) => !now && !busy && onClose()}
      title="Let somebody in"
      initialFocus={field}
      footer={
        made ? (
          <Button variant="primary" onClick={onClose}>
            Done
          </Button>
        ) : (
          <>
            <Button disabled={busy} onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" form={form} variant="primary" busy={busy}>
              Make the link
            </Button>
          </>
        )
      }
    >
      {made ? (
        <InvitationLink email={made.invitation?.email ?? email} url={made.url} />
      ) : (
        <form
          id={form}
          aria-label="Let somebody in"
          onSubmit={invite}
          className="flex flex-col gap-4"
        >
          <Field
            ref={field}
            label="Their email address"
            type="email"
            required
            autoComplete="off"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
          />
          <ChoiceGroup
            legend="What may they do?"
            name="role"
            value={role}
            onChange={setRole}
            choices={choicesOf(roles)}
          />
          <p className="text-sm text-fg-muted">
            They get in with a link that works once and for seven days, and then with a passkey of
            their own.
          </p>
          {error && <Notice tone="danger">{error}</Notice>}
        </form>
      )}
    </Dialog>
  );
}

/** Somebody of the staff, at the side of the list: what they may do, and how they lose it. */
function OnePerson({
  member: m,
  roles,
  onClose,
  onChange,
}: {
  member: Member;
  roles: Role[];
  onClose: () => void;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const userId = m.user?.id ?? "";
  const name = m.user?.name ?? "";
  const [role, setRole] = useState(m.role);
  const [removing, setRemoving] = useState(false);
  const [busy, setBusy] = useState<"role" | "remove">();
  const [failed, setFailed] = useState<{ at: string; why: string }>();
  const [saved, setSaved] = useState(false);
  const team = createClient(TeamService, transport);

  async function act(at: "role" | "remove", action: () => Promise<unknown>) {
    setBusy(at);
    setFailed(undefined);
    setSaved(false);
    try {
      await stepUp(action);
      await onChange();
      if (at === "remove") onClose();
      else setSaved(true);
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setFailed({ at, why: errorMessage(e) });
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <Aside
      open
      title={name}
      description={<span className="break-all">{m.user?.email}</span>}
      onClose={onClose}
    >
      <p className="text-fg-muted">
        {m.joinedAt && `Here since ${dayIn(timestampDate(m.joinedAt))}. `}
        {hereWhen(m.lastActiveAt)}.
      </p>
      <form
        aria-label={`What ${name} may do`}
        onSubmit={(e) => {
          e.preventDefault();
          void act("role", () => team.updateMemberRole({ userId, role }));
        }}
        className="flex flex-col gap-3"
      >
        <ChoiceGroup
          legend="What may they do?"
          name="role"
          value={role}
          onChange={setRole}
          choices={choicesOf(roles)}
        />
        {failed?.at === "role" && <Notice tone="danger">{failed.why}</Notice>}
        {saved && role === m.role && <Notice tone="success">Saved.</Notice>}
        <div>
          <Button
            type="submit"
            variant="primary"
            busy={busy === "role"}
            disabled={!!busy || role === m.role}
          >
            Save
          </Button>
        </div>
      </form>
      <div className="divide-y divide-line border-y border-line">
        <Opens
          icon={<UserMinus size={20} />}
          title="They do not work here any more"
          says="They do not get in any more"
          danger
          open={removing}
          onToggle={() => setRemoving(!removing)}
        >
          <div className="flex flex-col gap-3">
            <p>{name} loses access at once, and what they have open closes.</p>
            <AddedSshKeys userId={userId} />
            {failed?.at === "remove" && <Notice tone="danger">{failed.why}</Notice>}
            <div>
              <Button
                variant="danger"
                busy={busy === "remove"}
                disabled={!!busy}
                onClick={() => void act("remove", () => team.removeMember({ userId }))}
              >
                Remove {name}
              </Button>
            </div>
          </div>
        </Opens>
      </div>
    </Aside>
  );
}

/**
 * The SSH keys a person added to projects, which keep working after they
 * go (ADR-0024, decision 4).
 */
function AddedSshKeys({ userId }: { userId: string }) {
  const { data } = useQuery(
    SshKeyService.method.listSshKeys,
    { addedBy: userId },
    { retry: false, refetchOnWindowFocus: false },
  );
  const keys = data?.keys ?? [];
  if (keys.length === 0) return null;
  return (
    <Notice tone="warning">
      <p>
        They added {keys.length === 1 ? "an SSH key" : `${keys.length} SSH keys`}, which keep
        working after they go:
      </p>
      <ul aria-label="SSH keys they added" className="my-1 list-disc ps-5">
        {keys.map((k) => (
          <li key={k.id}>
            <Link
              to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
              params={sectionParams(k.projectId, "files")}
              className="font-medium underline underline-offset-2"
            >
              {k.projectName}
            </Link>
            : {k.name}
          </li>
        ))}
      </ul>
      <p>Remove them there, unless the project still needs them.</p>
    </Notice>
  );
}
