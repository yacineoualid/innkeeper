// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  DeskService,
  type ReadDeskSettingsResponse,
  type DeskSettings as Settings,
} from "@innkeeper/api";
import { Button, Card, Checkbox, Notice, SelectField } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatBytes } from "../../lib/nodes.ts";

const years = Array.from({ length: 10 }, (_, i) => i + 1);

/** Whether customers can ask in the panel, and for how long their tickets are kept. */
export function DeskSettings() {
  const { data, error, refetch } = useQuery(DeskService.method.readDeskSettings, {});
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data?.settings) return null;
  return <Form data={data} settings={data.settings} onSaved={refetch} />;
}

function Form({
  data,
  settings,
  onSaved,
}: {
  data: ReadDeskSettingsResponse;
  settings: Settings;
  onSaved: () => Promise<unknown>;
}) {
  const client = createClient(DeskService, useTransport());
  const [offered, setOffered] = useState(settings.offered);
  const [keepYears, setKeepYears] = useState(settings.keepYears);
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState<{ tone: "success" | "danger"; text: string }>();

  async function save(event: FormEvent) {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setSaid(undefined);
    try {
      await client.saveDeskSettings({ settings: { offered, keepYears } });
      await onSaved();
      setSaid({ tone: "success", text: "Saved." });
    } catch (e) {
      setSaid({ tone: "danger", text: errorMessage(e) });
    } finally {
      setBusy(false);
    }
  }
  return (
    <Card title="Settings of the support">
      <form aria-label="Settings of the support" onSubmit={save} className="flex flex-col gap-4">
        <Checkbox
          label="Customers can ask for help in their panel"
          hint="Without it, they can still read what they have asked, and answer there."
          checked={offered}
          onChange={(e) => setOffered(e.target.checked)}
        />
        <SelectField
          label="Delete closed tickets after"
          hint="People write there about themselves: keep them for no longer than you need them."
          className="sm:max-w-60"
          value={keepYears}
          onChange={(e) => setKeepYears(Number(e.target.value))}
        >
          {years.map((y) => (
            <option key={y} value={y}>
              {y === 1 ? "1 year" : `${y} years`}
            </option>
          ))}
        </SelectField>
        <p className="text-sm text-fg-muted">
          Files and whole emails take {formatBytes(data.bytes)} in Innkeeper's database, and in its
          backups. Files are deleted half a year after their ticket was closed.
        </p>
        {!data.scanner && (
          <Notice tone="warning">
            No server looks at files for viruses, so nobody looks at those that people send you. You
            can turn that on for a server with 4 GB of memory, on its page.
          </Notice>
        )}
        {said && <Notice tone={said.tone}>{said.text}</Notice>}
        <div>
          <Button type="submit" busy={busy}>
            Save
          </Button>
        </div>
      </form>
    </Card>
  );
}
