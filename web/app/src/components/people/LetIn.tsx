// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type ListPeopleResponse, PeopleService } from "@innkeeper/api";
import {
  Button,
  Checkbox,
  ChoiceGroup,
  Dialog,
  DialogClose,
  Field,
  Notice,
  SelectField,
} from "@innkeeper/ui";
import { type FormEvent, type RefObject, useId, useRef, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { guestMayDo, mayDo } from "../../lib/people.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";
import { InvitationLink } from "../staff/InvitationLink.tsx";
import type { Place } from "./People.tsx";

/** Stands for a guest among the roles: they get into one project, and into nothing else. */
const guest = "guest";

/** The window that lets somebody in: their address, and what they may do. */
export function LetIn({
  place,
  data,
  projects,
  open,
  onClose,
  onInvited,
}: {
  place: Place;
  data: ListPeopleResponse;
  projects: { id: string; name: string }[];
  open: boolean;
  onClose: () => void;
  onInvited: () => Promise<unknown>;
}) {
  const [invited, setInvited] = useState<{ email: string; url: string }>();
  const id = useId();
  const [busy, setBusy] = useState(false);
  const field = useRef<HTMLInputElement>(null);
  const shut = () => {
    onClose();
    setInvited(undefined);
  };
  return (
    <Dialog
      open={open}
      // The link is seen only here.
      keep={!!invited?.url}
      onOpenChange={(to) => !to && !busy && shut()}
      title="Let somebody in"
      initialFocus={field}
      footer={
        invited ? (
          <Button variant="primary" onClick={shut}>
            Done
          </Button>
        ) : (
          <>
            <DialogClose asChild>
              <Button disabled={busy}>Cancel</Button>
            </DialogClose>
            <Button type="submit" form={id} variant="primary" busy={busy}>
              {data.emails ? "Send the link" : "Make the link"}
            </Button>
          </>
        )
      }
    >
      {invited ? (
        <Invited {...invited} />
      ) : (
        <InviteForm
          id={id}
          field={field}
          place={place}
          data={data}
          projects={projects}
          setBusy={setBusy}
          onInvited={async (to) => {
            setInvited(to);
            await onInvited();
          }}
        />
      )}
    </Dialog>
  );
}

function InviteForm({
  id,
  field,
  place,
  data,
  projects,
  setBusy,
  onInvited,
}: {
  id: string;
  field: RefObject<HTMLInputElement | null>;
  place: Place;
  data: ListPeopleResponse;
  projects: { id: string; name: string }[];
  setBusy: (busy: boolean) => void;
  onInvited: (to: { email: string; url: string }) => Promise<unknown>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [email, setEmail] = useState("");
  const [role, setRole] = useState("member");
  const [project, setProject] = useState(projects[0]?.id ?? "");
  const [looks, setLooks] = useState(false);
  const [error, setError] = useState<string>();
  const here = "projectId" in place;
  const onlyOne = projects.length === 1 ? projects[0] : undefined;

  async function invite(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      const people = createClient(PeopleService, transport);
      const what =
        role === guest
          ? { projectId: onlyOne?.id ?? project, role: looks ? "read_only" : "member" }
          : { ...place, role };
      const res = await stepUp(() => people.invitePerson({ ...what, email }));
      await onInvited({ email: res.invitation?.email ?? email, url: res.url });
    } catch (e) {
      if (e instanceof StepUpCancelled) return;
      setError(errorMessage(e));
      field.current?.focus();
    } finally {
      setBusy(false);
    }
  }

  return (
    <form id={id} aria-label="Let somebody in" onSubmit={invite} className="flex flex-col gap-4">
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
        choices={[
          ...data.roles.map((r) => {
            const { label, hint } = here ? guestMayDo(r) : mayDo(r);
            return { value: r.id, label, hint: r.id === "owner" ? `${hint}, as you can` : hint };
          }),
          ...(!here && projects.length > 0
            ? [
                {
                  value: guest,
                  label: onlyOne
                    ? `The project ${onlyOne.name}, and nothing else`
                    : "One project, and nothing else",
                  hint: "Such as whoever builds the site. They see no other project of yours",
                },
              ]
            : []),
        ]}
      />
      {role === guest && (
        <>
          {!onlyOne && (
            <SelectField
              label="Which project"
              value={project}
              onChange={(e) => setProject(e.target.value)}
            >
              {projects.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </SelectField>
          )}
          <Checkbox
            label="They only look, and change nothing"
            checked={looks}
            onChange={(e) => setLooks(e.target.checked)}
          />
        </>
      )}
      <p className="text-sm text-fg-muted">
        They get a link, which works once and for seven days. They sign in with a passkey of their
        own, and you can take it all back at any time.
      </p>
      {error && <Notice tone="danger">{error}</Notice>}
    </form>
  );
}

/** What comes after an invitation: an email, or a link to pass on. */
export function Invited({ email, url }: { email: string; url: string }) {
  return url ? (
    <InvitationLink email={email} url={url} />
  ) : (
    <Notice tone="success">
      An email with a link goes to <strong className="break-all">{email}</strong>. It works once,
      for 7 days.
    </Notice>
  );
}
