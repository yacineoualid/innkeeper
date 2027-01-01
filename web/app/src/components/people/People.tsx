// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type ListPeopleResponse,
  PeopleService,
  type Person,
  type PersonInvitation,
} from "@innkeeper/api";
import { Button, buttonClasses, Card, Notice, Switch, Thing, Things } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import { useAsked } from "../../lib/asked.ts";
import { errorMessage } from "../../lib/errors.ts";
import { dayIn } from "../../lib/format.ts";
import { askedWhen, guestIn, hereWhen, mayDo } from "../../lib/people.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";
import { initials } from "../UserMenu.tsx";
import { LetIn } from "./LetIn.tsx";
import { OnePerson } from "./OnePerson.tsx";

/** Where people are: in a customer, or as guests in one project (ADR-0034). */
export type Place = { customerId: string } | { projectId: string };

/** Somebody of the list, and where: a guest is in one project, which has a name. */
export interface Someone {
  person: Person;
  place: Place;
  project?: string;
}

/**
 * Everybody who gets in at a place: in a customer, with the guests in its projects, or the guests of one project.
 * Who manages them lets others in, says what each may do, and takes it back.
 */
export function People({
  place,
  head,
  below,
  projects = [],
  nobody,
  canManage,
  quiet = false,
  myId,
}: {
  place: Place;
  /** The title of the page, or of this part of it, with the button that lets somebody in. */
  head: (action: ReactNode) => ReactNode;
  /** What stands below or beside the list, with what is decided here for everybody. */
  below?: (list: ReactNode, back: ReactNode) => ReactNode;
  /** The customer's projects, into which guests can be let. */
  projects?: { id: string; name: string }[];
  /** What to say while there is nobody. */
  nobody: string;
  canManage: boolean;
  /** It is a part of a page that is about something else. */
  quiet?: boolean;
  myId: string | undefined;
}) {
  const { data, error, isPending, refetch } = useQuery(PeopleService.method.listPeople, place, {
    // An invitation's email goes out within seconds.
    refetchInterval: (query) => (query.state.data && isSending(query.state.data) ? 3_000 : false),
  });
  const [letting, setLetting] = useState(false);
  // Which one is open at the side, by their place and their ID.
  const [open, setOpen] = useState<string>();
  useAsked("person", () => setLetting(true), !!data && canManage);

  const all: Someone[] = [
    ...(data?.people ?? []).map((person) => ({ person, place })),
    ...(data?.guests ?? []).flatMap((g) =>
      g.people.map((person) => ({
        person,
        place: { projectId: g.projectId },
        project: g.project,
      })),
    ),
  ];
  const invited = [
    ...(data?.invitations ?? []).map((i) => ({ i, project: undefined })),
    ...(data?.guests ?? []).flatMap((g) => g.invitations.map((i) => ({ i, project: g.project }))),
  ];
  const one = all.find((s) => keyOf(s) === open);
  const guests = "projectId" in place;
  const roleOf = (id: string, project?: string) =>
    (project ? data?.guestRoles : data?.roles)?.find((r) => r.id === id);
  const may = (role: string, project?: string) => {
    if (project) return guestIn(roleOf(role, project), project);
    const r = roleOf(role);
    if (!r) return role;
    return guests ? (role === "read_only" ? "Only look" : "Work in it") : mayDo(r).label;
  };

  const list = (
    <>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && all.length + invited.length === 0 && <p className="text-fg-muted">{nobody}</p>}
      {data && all.length + invited.length > 0 && (
        <Things label={guests ? "Guests" : "People"}>
          {all.map((s) => (
            <PersonRow
              key={keyOf(s)}
              someone={s}
              may={may(s.person.role, s.project)}
              me={s.person.user?.id === myId}
              onOpen={canManage ? () => setOpen(keyOf(s)) : undefined}
            />
          ))}
          {invited.map(({ i, project }) => (
            <InvitedRow
              key={i.id}
              invitation={i}
              may={may(i.role, project)}
              emails={data.emails}
              onChange={refetch}
            />
          ))}
        </Things>
      )}
    </>
  );
  const back =
    data && canManage && data.emails && "customerId" in place ? (
      <EmailRecovery customerId={place.customerId} on={data.emailRecovery} onChange={refetch} />
    ) : undefined;
  return (
    <>
      {head(
        data && canManage && (
          <Button
            variant={quiet ? "secondary" : "primary"}
            size="md"
            onClick={() => setLetting(true)}
          >
            Let somebody in
          </Button>
        ),
      )}
      {below ? (
        below(list, back)
      ) : (
        <>
          {list}
          {back}
        </>
      )}
      {data && canManage && (
        <>
          <LetIn
            place={place}
            data={data}
            projects={projects}
            open={letting}
            onClose={() => setLetting(false)}
            onInvited={refetch}
          />
          <OnePerson
            someone={one}
            roles={one?.project ? data.guestRoles : data.roles}
            emails={data.emails}
            onClose={() => setOpen(undefined)}
            onChange={refetch}
          />
        </>
      )}
    </>
  );
}

const keyOf = (s: Someone) =>
  `${"projectId" in s.place ? s.place.projectId : ""} ${s.person.user?.id}`;

const isSending = (data: ListPeopleResponse) =>
  data.emails &&
  [...data.invitations, ...data.guests.flatMap((g) => g.invitations)].some(
    (i) => !i.emailedAt && !i.emailProblem,
  );

function PersonRow({
  someone: { person, project },
  may,
  me,
  onOpen,
}: {
  someone: Someone;
  may: string;
  me: boolean;
  /** Without it, nothing of them can be changed here. */
  onOpen?: () => void;
}) {
  const user = person.user;
  if (!user) return null;
  return (
    <Thing
      icon={<span className="text-sm font-semibold">{initials(user.name, user.email)}</span>}
      quiet={!me}
      title={<span className="font-semibold [overflow-wrap:anywhere]">{user.name}</span>}
      words
      aside={
        <>
          <span className="font-medium [overflow-wrap:anywhere]">{may}</span>{" "}
          <span className="text-fg-muted">
            {me ? "That is you" : `${project ? "A guest. " : ""}${hereWhen(person.lastActiveAt)}`}
          </span>
        </>
      }
      actions={
        me ? (
          <Link to="/panel/account" className={buttonClasses()}>
            Your account
          </Link>
        ) : (
          onOpen && (
            <Button
              onClick={onOpen}
              aria-label={project ? `Change ${user.name} in ${project}` : `Change ${user.name}`}
            >
              Change
            </Button>
          )
        )
      }
    >
      {user.email}
      {!person.emailConfirmed && " · Address not confirmed yet"}
    </Thing>
  );
}

function InvitedRow({
  invitation: i,
  may,
  emails,
  onChange,
}: {
  invitation: PersonInvitation;
  may: string;
  emails: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function takeBack() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(PeopleService, transport).cancelInvitation({ id: i.id });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const state = !emails
    ? ""
    : i.emailedAt
      ? ". The email is sent"
      : i.emailProblem
        ? ""
        : ". The email is on its way";
  return (
    <Thing
      icon={<span className="text-sm font-semibold">{initials("", i.email)}</span>}
      quiet
      title={<span className="font-semibold [overflow-wrap:anywhere]">{i.email}</span>}
      words
      aside={
        <>
          <span className="font-medium [overflow-wrap:anywhere]">{may}</span>{" "}
          {i.expiresAt && (
            <span className="text-fg-muted">
              The link works until {dayIn(timestampDate(i.expiresAt))}
            </span>
          )}
        </>
      }
      actions={
        <Button
          busy={busy}
          onClick={() => void takeBack()}
          aria-label={`Take back the invitation for ${i.email}`}
        >
          Take back
        </Button>
      }
    >
      Invited {askedWhen(i.createdAt)}
      {i.inviter && ` by ${i.inviter}`}
      {state}
      {i.emailProblem && (
        <span className="block text-danger-fg">
          The email could not be sent. {i.emailProblem} Invite them again once that is mended.
        </span>
      )}
      {error && <span className="block text-danger-fg">{error}</span>}
    </Thing>
  );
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
    <Card title="If somebody loses their passkeys">
      <div className="flex flex-col gap-3">
        <Switch
          label="They get back in by a link to their mailbox"
          hint={
            on
              ? "They ask for it on the sign-in page. Whoever reads their mail could do that, too."
              : "An owner sends them the link, under “Change” beside their name. To an owner, only the host sends one."
          }
          checked={on}
          disabled={busy}
          onChange={(wanted) => void set(wanted)}
        />
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}
