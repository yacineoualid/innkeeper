// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import {
  type Account,
  HostingService,
  type Plan,
  PlanService,
  SuspensionKind,
} from "@innkeeper/api";
import { Button, Card, Checkbox, Notice, SelectField, TextArea } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, type ReactNode, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { describeNames } from "../../lib/hosting.ts";
import { describePlan } from "../../lib/plans.ts";
import { sectionParams } from "../../lib/projects.ts";
import { can, isStaff, Permission, useCurrentUser } from "../../lib/session.ts";
import { type Side, useSide } from "../../lib/side.tsx";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";
import {
  checkGrounds,
  GroundsFields,
  type GroundsProblems,
  GroundsText,
  groundsFrom,
  owed,
} from "./Grounds.tsx";

/** Does something to one project after the other, and keeps what did not work. */
export function useOneByOne(onDone: () => void) {
  const queries = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState<{ name: string; why: string }[]>([]);

  async function run(accounts: Account[], one: (account: Account) => Promise<unknown>) {
    setBusy(true);
    setFailed([]);
    const failures: { name: string; why: string }[] = [];
    let stopped = false;
    for (const account of accounts) {
      try {
        await one(account);
      } catch (e) {
        if (e instanceof StepUpCancelled) {
          stopped = true;
          break;
        }
        failures.push({ name: account.name, why: errorMessage(e) });
      }
    }
    await queries.invalidateQueries();
    setFailed(failures);
    setBusy(false);
    if (!stopped && failures.length === 0) onDone();
  }

  const errors = failed.length > 0 && (
    <Notice tone="danger">
      {failed.map((f) => (
        <p key={f.name}>
          {f.name}: {f.why}
        </p>
      ))}
    </Notice>
  );
  return { busy, run, errors };
}

const hasOwners = (accounts: Account[]) => accounts.some((a) => a.customerId !== "");

/** Whether the owners get an email. A project of the host's own has none. */
function Tell({
  accounts,
  tell,
  onChange,
}: {
  accounts: Account[];
  tell: boolean;
  onChange: (tell: boolean) => void;
}) {
  if (!hasOwners(accounts)) return null;
  return (
    <Checkbox
      label="Write to the customer’s owners"
      hint="They get an email, if there is a relay for emails in Settings."
      checked={tell}
      onChange={(e) => onChange(e.target.checked)}
    />
  );
}

function Form({
  children,
  label,
  onSubmit,
}: {
  children: ReactNode;
  label: string;
  onSubmit: (e: FormEvent) => void;
}) {
  return (
    <form
      aria-label={label}
      noValidate
      onSubmit={onSubmit}
      className="flex flex-col gap-3 rounded-md border border-line p-3"
    >
      {children}
    </form>
  );
}

/** Asks why projects are to be suspended, and does it (ADR-0044). For one that is, it changes the reason. */
export function SuspendAccounts({ accounts, onDone }: { accounts: Account[]; onDone: () => void }) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [only] = accounts;
  const side = useSide();
  const mine = side.staff ? SuspensionKind.STAFF : SuspensionKind.RESELLER;
  const was =
    accounts.length === 1 ? only?.suspension?.reasons.find((r) => r.kind === mine) : undefined;
  const before = was?.reason ?? "";
  const [reason, setReason] = useState(before);
  const [grounds, setGrounds] = useState(() => groundsFrom(was?.grounds));
  const [problems, setProblems] = useState<GroundsProblems>({});
  const [tell, setTell] = useState(true);
  const [missing, setMissing] = useState(false);
  const { busy, run, errors } = useOneByOne(onDone);
  const names = describeNames(accounts);

  function submit(event: FormEvent) {
    event.preventDefault();
    const wrong = checkGrounds(grounds);
    setMissing(reason.trim() === "");
    setProblems(wrong);
    if (reason.trim() === "" || Object.keys(wrong).length > 0) return;
    const hosting = createClient(HostingService, transport);
    void run(accounts, (a) =>
      stepUp(() =>
        hosting.suspendAccount({ id: a.id, reason, silent: !tell && !owed(grounds), grounds }),
      ),
    );
  }

  return (
    <Form label={`Suspend ${names}`} onSubmit={submit}>
      <p className="text-sm">
        {before || (only?.suspension && accounts.length === 1)
          ? `${names} stays suspended, for ${before ? "another" : "one more"} reason.`
          : `The sites of ${names} say that they are not available, all that runs in it ends, and nobody can sign in to it or to its mailboxes. Nothing is removed, and mail that comes in is kept.`}
      </p>
      <GroundsFields name="suspend" value={grounds} problems={problems} onChange={setGrounds}>
        <TextArea
          label={owed(grounds) ? "What happened" : "Why"}
          hint={
            owed(grounds)
              ? "Its people read this. Say what is there, and where."
              : "Its people read this. Say what they should do about it."
          }
          error={missing ? "Say why, for its people to read." : undefined}
          rows={3}
          maxLength={1000}
          value={reason}
          onChange={(e) => setReason(e.target.value)}
        />
      </GroundsFields>
      {owed(grounds) ? (
        hasOwners(accounts) && (
          <p className="text-sm text-fg-muted">
            The customer’s owners get a letter with all of this, and with what they can do about it.
          </p>
        )
      ) : (
        <Tell accounts={accounts} tell={tell} onChange={setTell} />
      )}
      {errors}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant={before ? "primary" : "danger"} busy={busy}>
          {before ? "Save the reason" : `Suspend ${names}`}
        </Button>
        <Button onClick={onDone} disabled={busy}>
          Cancel
        </Button>
      </div>
    </Form>
  );
}

/**
 * Whether one side can let a project go on: the staff what is not a reseller's reason, and a
 * reseller only what is theirs (ADR-0068, decision 13).
 */
export const suspendedBy = (a: Account, side: Pick<Side, "staff">) =>
  !!a.suspension?.reasons.some((r) => (r.kind === SuspensionKind.RESELLER) !== side.staff);

/** Lets suspended projects go on. */
export function ResumeAccounts({ accounts, onDone }: { accounts: Account[]; onDone: () => void }) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [tell, setTell] = useState(true);
  const side = useSide();
  const { busy, run, errors } = useOneByOne(onDone);
  const names = describeNames(accounts);
  // The other side's reasons stay, and with them the project stands still.
  const stay = accounts.filter((a) => suspendedBy(a, { staff: !side.staff })).length;

  function submit(event: FormEvent) {
    event.preventDefault();
    const hosting = createClient(HostingService, transport);
    void run(accounts, (a) => stepUp(() => hosting.resumeAccount({ id: a.id, silent: !tell })));
  }

  return (
    <Form label={`Let ${names} go on`} onSubmit={submit}>
      {stay < accounts.length && (
        <p className="text-sm">
          The sites and programs of {names} run again as before, and its people can sign in and
          change things.
        </p>
      )}
      {stay > 0 && (
        <p className="text-sm">
          {side.staff ? "The reseller" : "Your host"} has a reason of their own
          {stay < accounts.length ? ` for ${stay} of these` : ""}: until they let that go on, it
          stays suspended.
        </p>
      )}
      {stay < accounts.length && <Tell accounts={accounts} tell={tell} onChange={setTell} />}
      {errors}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Let {names} go on
        </Button>
        <Button onClick={onDone} disabled={busy}>
          Cancel
        </Button>
      </div>
    </Form>
  );
}

/** Gives several projects the same plan. */
export function PlanAccounts({
  accounts,
  plans,
  onDone,
}: {
  accounts: Account[];
  plans: Plan[];
  onDone: () => void;
}) {
  const transport = useTransport();
  const [planId, setPlanId] = useState(plans[0]?.id ?? "");
  const { busy, run, errors } = useOneByOne(onDone);
  const plan = plans.find((p) => p.id === planId);
  const names = describeNames(accounts);

  function submit(event: FormEvent) {
    event.preventDefault();
    const service = createClient(PlanService, transport);
    void run(accounts, (a) => service.setProjectLimits({ projectId: a.id, planId, limits: [] }));
  }

  return (
    <Form label={`Give ${names} a plan`} onSubmit={submit}>
      <SelectField
        label="Plan"
        hint={plan && describePlan(plan)}
        value={planId}
        onChange={(e) => setPlanId(e.target.value)}
      >
        {plans.map((p) => (
          <option key={p.id} value={p.id}>
            {p.name}
          </option>
        ))}
      </SelectField>
      <p className="text-xs text-fg-muted">
        Exceptions that they have from their plans go. What they have already stays, also if it is
        more.
      </p>
      {errors}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Give {names} this plan
        </Button>
        <Button onClick={onDone} disabled={busy}>
          Cancel
        </Button>
      </div>
    </Form>
  );
}

/** Why it is suspended, and since when. It can have several reasons side by side. */
export function Suspended({ account }: { account: Account }) {
  const side = useSide();
  const s = account.suspension;
  if (!s) return null;
  return (
    <Notice tone="warning" title={`Suspended since ${formatTime(s.at)}`}>
      <div className="flex flex-col gap-2">
        {s.reasons.map((r) => (
          <div key={r.kind}>
            <p className="whitespace-pre-line break-words">{r.reason}</p>
            <GroundsText grounds={r.grounds} />
            {!side.staff && (
              <p className="mt-1 text-xs">
                {r.kind === SuspensionKind.RESELLER ? "From you." : "From your host."}
              </p>
            )}
            {r.by && (
              <p className="mt-1 text-xs">
                By {r.by}
                {r.kind === SuspensionKind.RESELLER && ", for the reseller"}
                {r.kind === SuspensionKind.ABOVE && ", because of the reseller"}.
              </p>
            )}
          </div>
        ))}
      </div>
    </Notice>
  );
}

/** Whether a bill that is not paid is one of the reasons, or the only one. */
const unpaid = (a: Account) =>
  !!a.suspension?.reasons.some((r) => r.kind === SuspensionKind.UNPAID);
const ended = (a: Account) => !!a.suspension?.reasons.some((r) => r.kind === SuspensionKind.ENDED);
const onlyUnpaid = (a: Account) => unpaid(a) && a.suspension?.reasons.length === 1;
const warned = (a: Account) => !!a.suspension?.reasons.some((r) => r.kind === SuspensionKind.FRAUD);

/** At the top of a suspended project's page: why, and what that means for who reads it. */
export function ProjectSuspended({ project }: { project: Account }) {
  // A reseller's people go on working in what they suspended themselves, as the staff do.
  const own =
    project.permissions.includes(Permission.ProjectsManage) &&
    project.suspension?.reasons.every((r) => r.kind === SuspensionKind.RESELLER);
  const staff = isStaff(useCurrentUser().data) || own;
  if (!project.suspension) return null;
  const pays = !staff && project.permissions.includes(Permission.BillingRead);
  const takes = !staff && project.permissions.includes(Permission.BackupsTake);
  const until = ended(project)
    ? "You can look at it here, and change nothing any more. If you want to go on with it, ask your host. "
    : onlyUnpaid(project)
      ? "You can look at it here, and change nothing until the bill is paid. "
      : "You can look at it here, and change nothing until your host lets it go on. Ask them about it. ";
  return (
    <div className="flex flex-col gap-2">
      <Suspended account={project} />
      <p className="text-sm text-fg-muted">
        Its sites say that they are not available, nothing of it runs, and nobody can sign in to it
        or to its mailboxes. Nothing was removed, and mail that comes in is kept.{" "}
        {staff
          ? "You can look into it, and put things back from a backup. Nightly backups rest, so that the good ones stay."
          : until}
        {unpaid(project) && pays && (
          <Link to="/panel/bills" className="underline underline-offset-4">
            Pay it under Bills
          </Link>
        )}
        {takes && (
          <>
            {unpaid(project) && pays && ". "}What is in it stays yours:{" "}
            <Link
              to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
              params={sectionParams(project.id, "backups")}
              className="underline underline-offset-4"
            >
              download it from its backups
            </Link>
            .
          </>
        )}
      </p>
    </div>
  );
}

/** Suspends a project from its page, or lets it go on, for those of the staff who may. */
export function SuspendCard({ project }: { project: Account }) {
  const may = can(useCurrentUser().data, Permission.ProjectsManage);
  const [asked, setAsked] = useState<"suspend" | "resume">();
  if (!may) return null;
  const done = () => setAsked(undefined);
  return (
    <Card title={project.suspension ? "Let this project go on" : "Suspend this project"}>
      <div className="flex flex-col gap-4">
        <p className="text-sm text-fg-muted">
          {onlyUnpaid(project)
            ? "It goes on by itself with the payment. To let it go on without that, give the customer more time under Bills → Not paid."
            : warned(project)
              ? "A bank warned that the card was stolen with which it was paid. If nobody has decided about that yet, do so first, under Seller and taxes → Ways to pay."
              : ended(project)
                ? "Its product has ended. If you let it go on, it runs again as before, and nobody is billed for it: give the customer a product for it, too."
                : project.suspension
                  ? "It runs again as before, with all that it had."
                  : "When something is wrong with it, such as a site that was broken into, you can stop all of it without removing anything."}
        </p>
        {asked === "suspend" && <SuspendAccounts accounts={[project]} onDone={done} />}
        {asked === "resume" && <ResumeAccounts accounts={[project]} onDone={done} />}
        {!asked && (
          <div className="flex flex-wrap gap-2">
            {project.suspension && !onlyUnpaid(project) && (
              <Button variant="primary" onClick={() => setAsked("resume")}>
                Let it go on…
              </Button>
            )}
            <Button onClick={() => setAsked("suspend")}>
              {project.suspension && !onlyUnpaid(project)
                ? "Change the reason…"
                : onlyUnpaid(project)
                  ? "Suspend it for something else, too…"
                  : `Suspend ${project.name}…`}
            </Button>
          </div>
        )}
      </div>
    </Card>
  );
}
