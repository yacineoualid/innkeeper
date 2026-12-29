// SPDX-License-Identifier: AGPL-3.0-only

import type { EventType, Hook } from "@innkeeper/api";
import { Button, Checkbox, Field, Notice, PrimaryButton, SegmentedControl } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { grouped } from "../../lib/hooks.ts";

export interface WantedHook {
  name: string;
  url: string;
  types: string[];
  inside: boolean;
}

/** Makes a webhook, or changes one. */
export function HookForm({
  types,
  hook,
  mayBeInside,
  busy,
  error,
  onSave,
  onCancel,
}: {
  types: EventType[];
  /** The one to change; none for a new one. */
  hook?: Hook;
  /** It can be a machine in the network of the server: that is for the host alone. */
  mayBeInside: boolean;
  busy: boolean;
  error: string | undefined;
  onSave: (wanted: WantedHook) => void;
  onCancel: () => void;
}) {
  const [name, setName] = useState(hook?.name ?? "");
  const [url, setUrl] = useState(hook?.url ?? "");
  const [some, setSome] = useState((hook?.types.length ?? 0) > 0 ? "some" : "all");
  const [chosen, setChosen] = useState(hook?.types ?? []);
  const [inside, setInside] = useState(hook?.inside ?? false);
  const nothing = some === "some" && chosen.length === 0;
  function save(event: FormEvent) {
    event.preventDefault();
    onSave({ name, url, types: some === "some" ? chosen : [], inside });
  }
  return (
    <form
      aria-label={hook ? `Change ${hook.name}` : "Make a webhook"}
      onSubmit={save}
      className="flex flex-col gap-4 rounded-md border border-line p-4"
    >
      <div className="grid gap-4 sm:grid-cols-2">
        <Field
          label="Name"
          hint="For you, such as Bookkeeping."
          required
          maxLength={60}
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
        <Field
          label="Address"
          hint="The program that is to hear of it says what it is."
          type="url"
          required
          placeholder="https://"
          pattern="https://.+"
          title="It begins with https://"
          value={url}
          onChange={(e) => setUrl(e.target.value)}
        />
      </div>
      <SegmentedControl
        legend="It hears of"
        name="some"
        options={[
          { value: "all", label: "Everything" },
          { value: "some", label: "Only some things" },
        ]}
        value={some}
        onChange={setSome}
      />
      {some === "some" && (
        <div className="grid gap-4 sm:grid-cols-2">
          {grouped(types).map(([group, list]) => (
            <fieldset key={group} className="flex flex-col gap-2">
              <legend className="mb-2 text-sm font-medium">{group}</legend>
              {list.map((t) => (
                <Checkbox
                  key={t.id}
                  label={t.about}
                  hint={t.id}
                  checked={chosen.includes(t.id)}
                  onChange={(e) =>
                    setChosen(
                      e.target.checked ? [...chosen, t.id] : chosen.filter((c) => c !== t.id),
                    )
                  }
                />
              ))}
            </fieldset>
          ))}
        </div>
      )}
      {mayBeInside && (
        <Checkbox
          label="It may be a machine in a private network"
          hint="Such as 192.168.1.20. Without this, only addresses on the internet are called."
          checked={inside}
          onChange={(e) => setInside(e.target.checked)}
        />
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <PrimaryButton busy={busy} disabled={busy || nothing}>
          {hook ? "Save" : "Make it, with a secret"}
        </PrimaryButton>
        <Button onClick={onCancel}>Cancel</Button>
      </div>
    </form>
  );
}
