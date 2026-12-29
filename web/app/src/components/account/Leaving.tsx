// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type InTheWay,
  InTheWayKind,
  LeavingService,
  type ReadLeavingResponse,
} from "@innkeeper/api";
import { Button, Card, Checkbox, Field, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { saveFile } from "../../lib/saveFile.ts";
import { useCurrentUser } from "../../lib/session.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

/** What is kept about somebody, as a file (ADR-0052, decision 27). */
export function MyData() {
  const client = createClient(LeavingService, useTransport());
  const stepUp = useStepUp();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function get() {
    setBusy(true);
    setError(undefined);
    try {
      const { file } = await stepUp(() => client.readMyData({}));
      saveFile("my-data.json", "application/json", file);
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Card
      title="What is kept about you"
      description="All of it as one file: your account, when and from where you signed in, what you agreed to, and the bills and addresses of the customers of whom you are an owner. For what is in a project, look there under Backups."
    >
      <div className="flex flex-col gap-3">
        {error && <Notice tone="danger">{error}</Notice>}
        <div>
          <Button onClick={get} busy={busy}>
            Download my data
          </Button>
        </div>
      </div>
    </Card>
  );
}

/** Deletes one's own account, once nothing stands in the way (ADR-0052, decision 28). */
export function DeleteAccount() {
  const { data, error } = useQuery(LeavingService.method.readLeaving);
  const [asking, setAsking] = useState(false);
  return (
    <Card title="Delete your account">
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {data && data.inTheWay.length > 0 && (
          <>
            <p>
              You can delete your account yourself. These things have to be done first, as nobody
              else could do them afterwards:
            </p>
            <ul aria-label="What to do first" className="list-disc pl-5">
              {data.inTheWay.map((w) => (
                <li key={`${w.kind} ${w.customerId}`}>
                  <First what={w} />
                </li>
              ))}
            </ul>
          </>
        )}
        {data && data.inTheWay.length === 0 && !asking && (
          <>
            <p>
              Nobody can sign in with it any more, and what is kept about you goes. Bills stay for
              as long as the law wants.
            </p>
            <div>
              <Button variant="danger" onClick={() => setAsking(true)}>
                Delete my account…
              </Button>
            </div>
          </>
        )}
        {data && data.inTheWay.length === 0 && asking && (
          <Confirm what={data} onCancel={() => setAsking(false)} />
        )}
      </div>
    </Card>
  );
}

const link = "underline underline-offset-4";

function First({ what: w }: { what: InTheWay }) {
  const names = w.names.join(", ");
  switch (w.kind) {
    case InTheWayKind.HOST:
      return (
        <>
          You are the last owner here. Make somebody else one, under{" "}
          <Link to="/console/staff" className={link}>
            Staff and roles
          </Link>
          .
        </>
      );
    case InTheWayKind.PROJECTS:
      return (
        <>
          {w.customerName} still has projects: {names}. Take along what you want to keep, and{" "}
          <Link to="/panel" className={link}>
            remove them
          </Link>
          .
        </>
      );
    case InTheWayKind.PRODUCTS:
      return (
        <>
          {w.customerName} still has products: {names}. End them under{" "}
          <Link to="/panel/products" className={link}>
            Products
          </Link>
          , and wait until they have ended.
        </>
      );
    case InTheWayKind.CUSTOMERS:
      return (
        <>
          {w.customerName} still has customers. Ask your host who is to look after them from now on.
        </>
      );
    case InTheWayKind.BOOKS:
      return (
        <>
          {w.customerName} has sold here as a firm of its own, and the law wants its books kept for
          years. Take them along under{" "}
          <Link to="/console/sales/{-$section}" params={{ section: "books" }} className={link}>
            Books
          </Link>
          , and ask your host.
        </>
      );
    case InTheWayKind.ORDERS:
      return (
        <>
          {w.customerName} has an order that is not done: {names}. Pay it or cancel it, or ask your
          host.
        </>
      );
    default:
      return (
        <>
          {w.customerName} has a bill that is not paid, or money that is still yours. See{" "}
          <Link to="/panel/bills" className={link}>
            Bills
          </Link>
          , or ask your host.
        </>
      );
  }
}

function Confirm({ what, onCancel }: { what: ReadLeavingResponse; onCancel: () => void }) {
  const client = createClient(LeavingService, useTransport());
  const stepUp = useStepUp();
  const mine = useCurrentUser().data?.user?.email ?? "";
  const [email, setEmail] = useState("");
  const [removeKeys, setRemoveKeys] = useState(true);
  const [wrong, setWrong] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [done, setDone] = useState(false);

  async function remove(event: FormEvent) {
    event.preventDefault();
    const same = email.trim().toLowerCase() === mine.toLowerCase();
    setWrong(!same);
    if (!same) return;
    setBusy(true);
    setError(undefined);
    try {
      await stepUp(() => client.deleteAccount({ email, keepSshKeys: !removeKeys }));
      setDone(true);
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  if (done) {
    return (
      <Notice tone="success" title="Your account is deleted">
        You are signed out everywhere.{" "}
        {/* Not a link of the app's, which still thinks that somebody is signed in. */}
        <a href="/sign-in" className={link}>
          Go to the sign-in page
        </a>
      </Notice>
    );
  }
  return (
    <form
      aria-label="Delete your account"
      noValidate
      onSubmit={remove}
      className="flex flex-col gap-4"
    >
      <Notice tone="warning" title="Nobody can undo this">
        <ul className="list-disc pl-5">
          <li>Your passkeys, your sessions and your email address are deleted.</li>
          {what.closes.map((c) => (
            <li key={c.id}>
              You are the last owner of {c.name}, so it is closed.
              {c.others > 0 &&
                (c.others === 1
                  ? " One other person loses what they have there."
                  : ` ${c.others} other people lose what they have there.`)}
            </li>
          ))}
          {what.staff && <li>You leave the staff.</li>}
          <li>
            What was removed from projects stays in their backups until those are too old. The audit
            log keeps who did what under a number instead of your name.
          </li>
        </ul>
      </Notice>
      {what.sshKeys.length > 0 && (
        <Checkbox
          label={`Remove the SSH keys that you added, too: ${what.sshKeys.join(", ")}`}
          hint="Whoever has them can sign in to those projects as long as they are there."
          checked={removeKeys}
          onChange={(e) => setRemoveKeys(e.target.checked)}
        />
      )}
      <Field
        label="Your email address, to confirm"
        type="email"
        autoComplete="off"
        error={wrong ? `Enter ${mine}.` : undefined}
        value={email}
        onChange={(e) => setEmail(e.target.value)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="danger" busy={busy}>
          Delete my account
        </Button>
        <Button onClick={onCancel} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
