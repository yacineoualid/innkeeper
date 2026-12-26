// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Mailbox, MailService, SpamLevel } from "@innkeeper/api";
import { Button, Notice, SelectField, TextArea } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { addressesFrom, spamLevels } from "../../lib/mail.ts";

/** How strict a mailbox is with spam, and whose mail always or never comes in (ADR-0038). */
export function MailboxFilter({
  mailbox: m,
  looksForSpam,
  onChange,
  onClose,
}: {
  mailbox: Mailbox;
  /** Whether the server looks for spam at all. */
  looksForSpam: boolean;
  onChange: () => Promise<unknown>;
  onClose: () => void;
}) {
  const transport = useTransport();
  const [level, setLevel] = useState(m.filter?.level || SpamLevel.NORMAL);
  const [allow, setAllow] = useState((m.filter?.allow ?? []).join("\n"));
  const [block, setBlock] = useState((m.filter?.block ?? []).join("\n"));
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      await createClient(MailService, transport).setMailboxFilter({
        mailboxId: m.id,
        filter: { level, allow: addressesFrom(allow), block: addressesFrom(block) },
      });
      await onChange();
      onClose();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <form
      aria-label={`Spam of ${m.address}`}
      noValidate
      onSubmit={(e) => void save(e)}
      className="flex flex-col gap-3 rounded-md border border-line p-4"
    >
      {!looksForSpam && (
        <Notice tone="warning">
          This server does not look for spam. Only the list of those whose mail never comes in is
          used.
        </Notice>
      )}
      <SelectField
        label="What looks like spam"
        hint={spamLevels.find((l) => l.level === level)?.about}
        value={level}
        onChange={(e) => setLevel(Number(e.target.value))}
      >
        {spamLevels.map((l) => (
          <option key={l.level} value={l.level}>
            {l.label}
          </option>
        ))}
      </SelectField>
      <div className="grid gap-3 sm:grid-cols-2">
        <TextArea
          label="Always comes in"
          value={allow}
          onChange={(e) => setAllow(e.target.value)}
          hint="Addresses or whole domains, one on each line. It counts only if the message proves that it is from there."
          rows={4}
          autoCapitalize="none"
          spellCheck={false}
        />
        <TextArea
          label="Never comes in"
          value={block}
          onChange={(e) => setBlock(e.target.value)}
          hint="Addresses or whole domains. Whoever writes from there hears that you do not want it."
          rows={4}
          autoCapitalize="none"
          spellCheck={false}
        />
      </div>
      {looksForSpam && (
        <p className="text-sm text-fg-muted">
          Move spam from the inbox into the folder Junk, and what is wrong there out of it: the
          server learns from both. Junk is emptied after 30 days.
        </p>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Save
        </Button>
        <Button disabled={busy} onClick={onClose}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
