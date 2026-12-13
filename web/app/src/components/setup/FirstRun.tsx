// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { SetupService } from "@innkeeper/api";
import { Button, ChoiceGroup, PrimaryButton, SelectField } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { SetupForm } from "../SetupForm.tsx";

type Page = "welcome" | "kind" | "secondary" | "admin";
type Kind = "main" | "secondary";

const kinds: { value: Kind; label: string; hint: string }[] = [
  {
    value: "main",
    label: "This is the main server",
    hint: "It runs the control panel. Other servers can join it later.",
  },
  {
    value: "secondary",
    label: "Add this server to an existing Innkeeper",
    hint: "Another server already runs the control panel.",
  },
];

/**
 * The part of setup that runs before anyone is signed in (ADR-0014):
 * welcome and language, main or secondary server, then the first
 * administrator. Without a valid setup link it shows only how to get one.
 */
export function FirstRun({ token, onCreated }: { token: string; onCreated: () => void }) {
  const state = useQuery(SetupService.method.getSetupState);
  const [page, setPage] = useState<Page>("welcome");
  const [kind, setKind] = useState<Kind>("main");

  // Without a token, or once an administrator exists, the form explains
  // what to do instead.
  if (!token || state.isPending || state.error || !state.data.needsFirstAdmin) {
    return <SetupForm token={token} onCreated={onCreated} />;
  }

  const submit = (next: Page) => (event: FormEvent) => {
    event.preventDefault();
    setPage(next);
  };

  switch (page) {
    case "welcome":
      return (
        <form onSubmit={submit("kind")} className="flex flex-col gap-4">
          <p>
            Innkeeper runs websites, apps, email and DNS on your servers. Setup takes a few minutes:
            first you choose this server's part and create your administrator account, then you
            answer a few questions about the installation.
          </p>
          <SelectField label="Language" defaultValue="en">
            <option value="en">English</option>
          </SelectField>
          <p className="text-xs text-fg-muted">More languages arrive before version 1.0.</p>
          <PrimaryButton>Continue</PrimaryButton>
        </form>
      );
    case "kind":
      return (
        <form
          onSubmit={submit(kind === "main" ? "admin" : "secondary")}
          className="flex flex-col gap-4"
        >
          <ChoiceGroup
            legend="Is this the main server?"
            name="kind"
            choices={kinds}
            value={kind}
            onChange={setKind}
          />
          <div className="flex items-center justify-between gap-3">
            <Button onClick={() => setPage("welcome")}>Back</Button>
            <PrimaryButton>Continue</PrimaryButton>
          </div>
        </form>
      );
    case "secondary":
      return (
        <div className="flex flex-col gap-4 text-sm">
          <p>Nothing is stored here. To add this server to your existing installation:</p>
          <ol className="flex list-decimal flex-col gap-2 ps-5">
            <li>
              In the main installation's console, open <strong>Servers</strong> and create a join
              token with this server's roles.
            </li>
            <li>
              On this server, run the installer again with the token. It sets up this server's agent
              to join the main installation and stops the control panel here:
              <pre className="mt-2 overflow-x-auto rounded-md bg-canvas px-3 py-2 font-mono text-xs">
                sudo bash install.sh --join TOKEN
              </pre>
            </li>
          </ol>
          <p className="text-fg-muted">
            The server then appears on the Servers page of the main installation.
          </p>
          <div>
            <Button onClick={() => setPage("kind")}>Back</Button>
          </div>
        </div>
      );
    default:
      return (
        <div className="flex flex-col gap-4">
          <p className="text-sm text-fg-muted">
            Create the first administrator. This account owns the installation and can invite others
            later.
          </p>
          <SetupForm token={token} onCreated={onCreated} />
          <Button onClick={() => setPage("kind")}>Back</Button>
        </div>
      );
  }
}
