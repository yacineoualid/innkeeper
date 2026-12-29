// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Account, AccountState, HostingService } from "@innkeeper/api";
import { Button, ChoiceGroup, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { useSide } from "../../lib/side.tsx";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

type How = "last" | "now" | "all";

const ways: { value: How; label: string; hint: string }[] = [
  {
    value: "last",
    label: "Back it up a last time first",
    hint: "It is removed once that is done, and stays if the backup is not good. Its backups are kept for 30 days: until then, you can put it back.",
  },
  {
    value: "now",
    label: "Remove it now",
    hint: "What changed since its newest backup is lost. The backups that it has are kept for 30 days: until then, you can put it back.",
  },
  {
    value: "all",
    label: "Remove it now, with its backups",
    hint: "Its backups are deleted too. Nothing of it can be brought back.",
  },
];

/** Asks how an account is to be removed, and removes it (ADR-0028, decision 12). */
export function RemoveAccount({
  account,
  backedUp,
  onDone,
}: {
  account: Account;
  /** There is a place for backups. */
  backedUp: boolean;
  onDone: () => void;
}) {
  const transport = useTransport();
  const queries = useQueryClient();
  const stepUp = useStepUp();
  // One that waits for its last backup is asked about again to hurry it up.
  const waits = account.state === AccountState.LAST_BACKUP;
  // One whose data is not there has nothing to back up.
  const noLast =
    waits ||
    account.state === AccountState.RESTORING ||
    account.state === AccountState.DATA_MISSING;
  const choices = noLast ? ways.filter((w) => w.value !== "last") : ways;
  const [how, setHow] = useState<How>(noLast ? "now" : "last");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const serverGone = account.state === AccountState.SERVER_REMOVED;
  // Whoever looks after somebody else's customers takes no backups away.
  const { staff } = useSide();
  const choose = staff && backedUp && !serverGone;

  async function remove() {
    setBusy(true);
    setError(undefined);
    try {
      const hosting = createClient(HostingService, transport);
      await stepUp(() =>
        hosting.removeAccount({
          id: account.id,
          skipLastBackup: choose && how === "now",
          deleteBackups: choose && how === "all",
        }),
      );
      onDone();
      await queries.invalidateQueries();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Notice tone="warning">
      <div className="flex flex-col gap-3">
        <p>
          {serverGone
            ? `The server of ${account.name} was removed, so nothing on it changes. The account is removed from Innkeeper and its name can be used again.`
            : `Removing ${account.name} deletes its Linux user and its home directory on ${account.nodeName || "its server"}, with every file in it, and its databases and container apps.`}
          {!serverGone &&
            staff &&
            !backedUp &&
            " There is no place for backups, so nothing of it can be brought back."}
          {!staff && " Its backups stay for 30 days: until then, you can put it back."}
        </p>
        {account.soldIn && (
          <p>
            <strong>It is sold in {account.soldIn}</strong>, which goes on billing for it. End it
            there instead: then it is removed here as well.
          </p>
        )}
        {choose && (
          <ChoiceGroup<How>
            legend="How"
            name={`remove-${account.id}`}
            choices={choices}
            value={how}
            onChange={setHow}
          />
        )}
        <div className="flex flex-wrap gap-2">
          <Button variant="danger" busy={busy} onClick={() => void remove()}>
            Remove {account.name}
          </Button>
          <Button onClick={onDone} disabled={busy}>
            {waits ? "Go on waiting" : "Keep"}
          </Button>
        </div>
        {error && <p className="font-medium text-danger-fg">{error}</p>}
      </div>
    </Notice>
  );
}

/** A button that has an account stay that waits for its last backup. */
export function KeepAccount({ account }: { account: Account }) {
  const transport = useTransport();
  const queries = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function keep() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(HostingService, transport).keepAccount({ id: account.id });
      await queries.invalidateQueries();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      <Button busy={busy} onClick={() => void keep()}>
        Keep {account.name}
      </Button>
      {error && <Notice tone="danger">{error}</Notice>}
    </>
  );
}
