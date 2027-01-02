// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { PeopleService, type PersonRole } from "@innkeeper/api";
import { Aside, Button, Checkbox, ChoiceGroup, Notice } from "@innkeeper/ui";
import { KeyRound, UserMinus } from "lucide-react";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { dayIn } from "../../lib/format.ts";
import { guestMayDo, hereWhen, mayDo } from "../../lib/people.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { Opens } from "../Opens.tsx";
import { useStepUp } from "../StepUp.tsx";
import type { Someone } from "./People.tsx";

/** Somebody who gets in, at the side of the list: what they may do, a way back in, and how they lose it. */
export function OnePerson({
  someone,
  roles,
  emails,
  onClose,
  onChange,
}: {
  someone: Someone | undefined;
  roles: PersonRole[];
  /** Whether emails can be sent. */
  emails: boolean;
  onClose: () => void;
  onChange: () => Promise<unknown>;
}) {
  const user = someone?.person.user;
  if (!someone || !user) return null;
  return (
    <Aside
      open
      title={user.name}
      description={
        <>
          <span className="break-all">{user.email}</span>
          {someone.project && `, a guest in ${someone.project}`}
        </>
      }
      onClose={onClose}
    >
      <Settings
        key={user.id}
        someone={someone}
        user={user}
        roles={roles}
        emails={emails}
        onGone={onClose}
        onChange={onChange}
      />
    </Aside>
  );
}

function Settings({
  someone: { person, place },
  user,
  roles,
  emails,
  onGone,
  onChange,
}: {
  someone: Someone;
  user: { id: string; name: string; email: string };
  roles: PersonRole[];
  emails: boolean;
  onGone: () => void;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const userId = user.id;
  const [role, setRole] = useState(person.role);
  const [open, setOpen] = useState<"lost" | "remove">();
  // The SSH keys that stay, though their person goes.
  const [kept, setKept] = useState<string[]>([]);
  const [busy, setBusy] = useState<string>();
  const [failed, setFailed] = useState<{ at: string; why: string }>();
  const [done, setDone] = useState<string>();
  const client = createClient(PeopleService, transport);
  const guest = "projectId" in place;

  async function act(at: string, action: () => Promise<unknown>) {
    setBusy(at);
    setFailed(undefined);
    setDone(undefined);
    try {
      await stepUp(action);
      await onChange();
      setDone(at);
      return true;
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setFailed({ at, why: errorMessage(e) });
      return false;
    } finally {
      setBusy(undefined);
    }
  }
  const problem = (at: string) => failed?.at === at && <Notice tone="danger">{failed.why}</Notice>;
  const toggle = (what: "lost" | "remove") => () => setOpen(open === what ? undefined : what);

  function save(event: FormEvent) {
    event.preventDefault();
    void act("role", () => client.changeRole({ ...place, userId, role }));
  }

  return (
    <>
      <p className="text-fg-muted">
        {person.joinedAt && `Let in on ${dayIn(timestampDate(person.joinedAt))}. `}
        {hereWhen(person.lastActiveAt)}.
        {!person.emailConfirmed && " They have not shown yet that this address is theirs."}
      </p>
      <form aria-label={`What ${user.name} may do`} onSubmit={save} className="flex flex-col gap-3">
        <ChoiceGroup
          legend="What may they do?"
          name="role"
          value={role}
          onChange={setRole}
          choices={roles.map((r) => ({ value: r.id, ...(guest ? guestMayDo(r) : mayDo(r)) }))}
        />
        {problem("role")}
        {done === "role" && role === person.role && <Notice tone="success">Saved.</Notice>}
        <div>
          <Button
            type="submit"
            variant="primary"
            busy={busy === "role"}
            disabled={!!busy || role === person.role}
          >
            Save
          </Button>
        </div>
      </form>
      <div className="divide-y divide-line border-y border-line">
        {emails && person.emailConfirmed && (
          <Opens
            icon={<KeyRound size={20} />}
            title="They have lost their passkeys"
            says="A link lets them make a new one"
            open={open === "lost"}
            onToggle={toggle("lost")}
          >
            <div className="flex flex-col gap-3">
              {done === "lost" ? (
                <Notice tone="success">
                  An email goes to <strong className="break-all">{user.email}</strong>, with a link
                  to make a new passkey. It works once, for 30 minutes.
                </Notice>
              ) : (
                <>
                  <p className="text-fg-muted">
                    Ask them first, by phone or in person, whether it is them who want it: whoever
                    reads their mail gets in with the link.
                  </p>
                  {problem("lost")}
                  <div>
                    <Button
                      busy={busy === "lost"}
                      disabled={!!busy}
                      onClick={() =>
                        void act("lost", () => client.sendRecovery({ ...place, userId }))
                      }
                    >
                      Send {user.name} a link
                    </Button>
                  </div>
                </>
              )}
            </div>
          </Opens>
        )}
        <Opens
          icon={<UserMinus size={20} />}
          title="Take all of it back"
          says="They do not get in any more"
          danger
          open={open === "remove"}
          onToggle={toggle("remove")}
        >
          <div className="flex flex-col gap-3">
            <p>
              {user.name} loses access at once, and what they have open closes. Nobody can take back
              what they know: change the passwords of databases and of WordPress that they used.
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
            {problem("remove")}
            <div>
              <Button
                variant="danger"
                busy={busy === "remove"}
                disabled={!!busy}
                onClick={() => {
                  const sshKeyIds = person.sshKeys
                    .map((k) => k.id)
                    .filter((id) => !kept.includes(id));
                  void act("remove", () =>
                    client.removePerson({ ...place, userId, sshKeyIds }),
                  ).then((ok) => ok && onGone());
                }}
              >
                Remove {user.name}
              </Button>
            </div>
          </div>
        </Opens>
      </div>
    </>
  );
}
