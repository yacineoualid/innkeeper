// SPDX-License-Identifier: AGPL-3.0-only

import { clone, create } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Setup, type SetupAnswers, SetupAnswersSchema, SetupService } from "@innkeeper/api";
import { Button, Dialog, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, type ReactNode, useId, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { withDefaults } from "../../../lib/setup.ts";
import type { FieldsProps, SecretsDraft } from "../Fields.tsx";

/** A button with a window in which something that was said at the setup is said anew. */
export function Change({
  setup,
  name,
  label = "Change…",
  description,
  save = "Save",
  children,
}: {
  setup: Setup;
  /** What it is about. It is the window's title, too. */
  name: string;
  label?: string;
  description?: ReactNode;
  save?: string;
  /** The fields for it. */
  children: (fields: FieldsProps) => ReactNode;
}) {
  const transport = useTransport();
  const queries = useQueryClient();
  const form = useId();
  const [draft, setDraft] = useState<SetupAnswers>();
  const [secrets, setSecrets] = useState<SecretsDraft>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  function open() {
    setDraft(withDefaults(setup.answers ?? create(SetupAnswersSchema), setup));
    setSecrets({});
    setError(undefined);
  }
  const close = () => setDraft(undefined);

  function update(change: (a: SetupAnswers) => void) {
    setDraft((was) => {
      if (!was) return was;
      const next = clone(SetupAnswersSchema, was);
      change(next);
      return next;
    });
  }

  async function send(event: FormEvent) {
    event.preventDefault();
    if (!draft) return;
    setBusy(true);
    setError(undefined);
    try {
      await createClient(SetupService, transport).saveSetup({ answers: draft, secrets });
      await queries.invalidateQueries();
      close();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      <Button onClick={open} aria-label={`${label} ${name}`}>
        {label}
      </Button>
      <Dialog
        open={draft !== undefined}
        onOpenChange={(now) => !now && !busy && close()}
        keep
        title={name}
        description={description}
        footer={
          <>
            <Button onClick={close} disabled={busy}>
              Cancel
            </Button>
            <Button type="submit" form={form} variant="primary" busy={busy}>
              {save}
            </Button>
          </>
        }
      >
        {draft && (
          <form id={form} aria-label={name} onSubmit={send} className="flex flex-col gap-4">
            {children({ answers: draft, update, setup, secrets, setSecrets })}
            {error && <Notice tone="danger">{error}</Notice>}
          </form>
        )}
      </Dialog>
    </>
  );
}

/** A button with a window that says what comes of it, before it is done. */
export function Asked({
  label,
  title,
  children,
  yes,
  run,
}: {
  /** What the button says that opens it. */
  label: string;
  title: string;
  children: ReactNode;
  /** What the button says that does it. */
  yes: string;
  run: () => Promise<unknown>;
}) {
  const queries = useQueryClient();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function go() {
    setBusy(true);
    setError(undefined);
    try {
      await run();
      setOpen(false);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      await queries.invalidateQueries();
      setBusy(false);
    }
  }

  return (
    <>
      <Button
        onClick={() => {
          setError(undefined);
          setOpen(true);
        }}
      >
        {label}
      </Button>
      <Dialog
        open={open}
        onOpenChange={(now) => !busy && setOpen(now)}
        title={title}
        footer={
          <>
            <Button onClick={() => setOpen(false)} disabled={busy}>
              Cancel
            </Button>
            <Button variant="primary" busy={busy} onClick={() => void go()}>
              {yes}
            </Button>
          </>
        }
      >
        <div className="flex flex-col gap-3 text-sm">
          {children}
          {error && <Notice tone="danger">{error}</Notice>}
        </div>
      </Dialog>
    </>
  );
}
