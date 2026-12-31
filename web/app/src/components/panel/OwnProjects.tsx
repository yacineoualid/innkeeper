// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Account, AccountState, type Place, PlaceService } from "@innkeeper/api";
import { Button, Card, Field, Notice, SelectField } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Plus } from "lucide-react";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { checkName } from "../../lib/hosting.ts";
import { describePlan } from "../../lib/plans.ts";
import { customersWith, isStaff, Permission, useCurrentUser } from "../../lib/session.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

/** Tells places apart: each product has one, and the host gave some of a plan besides. */
const placeKey = (p: Place) => p.subscriptionId || p.planId;

/**
 * New projects in the places that a customer has: with their products (ADR-0045), and
 * those that the host gave them besides (ADR-0035).
 */
export function NewInPlaces() {
  const me = useCurrentUser().data;
  if (!me || isStaff(me) || me.look) return null;
  return customersWith(me, Permission.ProjectsMake).map((c) => (
    <NewInPlace key={c.customerId} customerId={c.customerId} customerName={c.name} />
  ));
}

function NewInPlace({ customerId, customerName }: { customerId: string; customerName: string }) {
  const transport = useTransport();
  const navigate = useNavigate();
  const queries = useQueryClient();
  const { data } = useQuery(PlaceService.method.listPlaces, { customerId });
  const [chosen, setChosen] = useState<string>();
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  // Whoever has no places has their projects made by the host.
  if (!data || data.places.length === 0) return null;
  const waits = data.places.some((p) => p.waitsForTransfer);
  const free = data.places.filter((p) => p.taken < p.places && !p.waitsForTransfer);
  const place = free.find((p) => placeKey(p) === chosen) ?? free[0];

  async function create(event: FormEvent) {
    event.preventDefault();
    const wanted = name.trim();
    const problem = checkName(wanted);
    if (problem || !place) {
      setError(problem);
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      const { project } = await createClient(PlaceService, transport).createProject({
        customerId,
        planId: place.planId,
        subscriptionId: place.subscriptionId,
        name: wanted,
      });
      await queries.invalidateQueries();
      if (project) {
        await navigate({
          to: "/panel/projects/$projectId/{-$section}/{-$item}/{-$part}",
          params: { projectId: project.id },
        });
      }
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card title="New project" description={`For ${customerName}.`}>
      {!place && waits ? (
        <p className="text-sm text-fg-muted">
          Your order waits for your transfer. You can make your project once the money is here.
        </p>
      ) : !place ? (
        <p className="text-sm text-fg-muted">
          All your places are taken:{" "}
          {data.places
            .map((p) => (p.subscriptionId ? p.productName : `${p.places} ${p.planName}`))
            .join(", ")}
          . Remove a project that you no longer need, or ask your host for more.
        </p>
      ) : (
        <form onSubmit={create} noValidate className="flex flex-col gap-4">
          <div className="grid gap-3 sm:grid-cols-2">
            <Field
              label="Name"
              hint="3 to 16 lowercase letters and digits, starting with a letter. It cannot be changed later."
              value={name}
              onChange={(e) => setName(e.target.value)}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              maxLength={16}
            />
            <SelectField
              label="Place"
              hint={describePlan(place)}
              value={placeKey(place)}
              onChange={(e) => setChosen(e.target.value)}
            >
              {free.map((p) => (
                <option key={placeKey(p)} value={placeKey(p)}>
                  {p.subscriptionId
                    ? p.productName
                    : `${p.planName} (${p.places - p.taken} of ${p.places} free)`}
                </option>
              ))}
            </SelectField>
          </div>
          {error && <Notice tone="danger">{error}</Notice>}
          <div>
            <Button type="submit" variant="primary" busy={busy}>
              {!busy && <Plus aria-hidden size={16} />}
              Create project
            </Button>
          </div>
        </form>
      )}
    </Card>
  );
}

/** The end of a project that is in one of its customer's places. */
export function RemoveOwnProject({ project }: { project: Account }) {
  const me = useCurrentUser().data;
  const may =
    !!me && !isStaff(me) && !me.look && project.permissions.includes(Permission.ProjectsMake);
  const { data } = useQuery(
    PlaceService.method.listPlaces,
    { customerId: project.customerId },
    { enabled: may },
  );
  // What the host gave besides is the host's to take away.
  const inPlace = data?.places.some((p) =>
    p.subscriptionId ? p.projectName === project.name : p.planId === project.planId,
  );
  if (!may || !data || !inPlace) return null;
  return <RemoveCard project={project} backedUp={data.backedUp} />;
}

function RemoveCard({ project, backedUp }: { project: Account; backedUp: boolean }) {
  const transport = useTransport();
  const navigate = useNavigate();
  const queries = useQueryClient();
  const stepUp = useStepUp();
  const [asked, setAsked] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const waits = project.state === AccountState.LAST_BACKUP;

  async function run(what: (places: ReturnType<typeof placesOf>) => Promise<unknown>) {
    setBusy(true);
    setError(undefined);
    try {
      await what(placesOf(transport));
      setAsked(false);
      await queries.invalidateQueries();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const remove = () =>
    run(async (places) => {
      const { waits } = await stepUp(() => places.removeProject({ projectId: project.id }));
      if (!waits) await navigate({ to: "/panel", search: { list: true } });
    });

  return (
    <Card title="Remove this project">
      <div className="flex flex-col gap-3 text-sm">
        {waits ? (
          <>
            <p>It is backed up a last time, and removed once that is done.</p>
            <div>
              <Button
                busy={busy}
                onClick={() => void run((p) => p.keepProject({ projectId: project.id }))}
              >
                Keep {project.name}
              </Button>
            </div>
          </>
        ) : (
          <>
            <p>
              Its sites, files, databases and apps go, and its place is free again.{" "}
              {backedUp
                ? "It is backed up a last time first. Your host can bring it back for 30 days."
                : "There is no place for backups here, so nothing of it can be brought back."}
            </p>
            {asked ? (
              <div className="flex flex-wrap gap-2">
                <Button variant="danger" busy={busy} onClick={() => void remove()}>
                  Remove {project.name}
                </Button>
                <Button onClick={() => setAsked(false)} disabled={busy}>
                  Cancel
                </Button>
              </div>
            ) : (
              <div>
                <Button onClick={() => setAsked(true)}>Remove…</Button>
              </div>
            )}
          </>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}

const placesOf = (transport: ReturnType<typeof useTransport>) =>
  createClient(PlaceService, transport);
