// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type CreateCustomerResponse, CustomerService, HostingService } from "@innkeeper/api";
import {
  Button,
  buttonClasses,
  ChoiceGroup,
  Dialog,
  Field,
  Notice,
  SelectField,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useId, useRef, useState } from "react";
import { projectNameFor } from "../../lib/customers.ts";
import { errorMessage } from "../../lib/errors.ts";
import { checkName } from "../../lib/hosting.ts";
import { describePlan } from "../../lib/plans.ts";
import { Permission } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useBrands } from "../brands/CustomerBrand.tsx";
import { Invited } from "../people/LetIn.tsx";
import { usePlanChoice } from "../plans/PlanChoice.tsx";
import { useStepUp } from "../StepUp.tsx";

/** So many plans are shown as tiles. More are a list. */
const tiles = 4;

/** The window that adds a customer: who they are, who decides there, and where they begin (ADR-0083). */
export function NewCustomer({
  fill = "",
  onClose,
  onCreated,
}: {
  /** What the name begins with. */
  fill?: string;
  onClose: () => void;
  onCreated: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const { resellerId, staff, can } = useSide();
  const id = useId();
  const first = useRef<HTMLInputElement>(null);
  const [name, setName] = useState(fill);
  const [ownerEmail, setOwnerEmail] = useState("");
  // A reseller's customers know the host as the reseller does.
  const brands = useBrands(staff);
  const [brandId, setBrandId] = useState("");
  const { plans } = usePlanChoice(undefined, resellerId);
  const mayMake = can(Permission.ProjectsManage) && plans.length > 0;
  const [planId, setPlanId] = useState("");
  const [project, setProject] = useState<string>();
  const projectName = project ?? projectNameFor(name);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [created, setCreated] = useState<CreateCustomerResponse>();
  // They are there, and their project is not.
  const [noProject, setNoProject] = useState<string>();

  async function create(event: FormEvent) {
    event.preventDefault();
    const wrong = planId ? checkName(projectName) : "";
    if (wrong) return setError(wrong);
    setBusy(true);
    setError(undefined);
    try {
      const customers = createClient(CustomerService, transport);
      const made = await stepUp(() =>
        customers.createCustomer({ name, ownerEmail, brandId, resellerId }),
      );
      if (planId && made.customer) {
        try {
          await createClient(HostingService, transport).createAccount({
            name: projectName,
            customerId: made.customer.id,
            planId,
          });
        } catch (e) {
          setNoProject(errorMessage(e));
        }
      }
      setCreated(made);
      await onCreated();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const begins = [
    { value: "", label: "With nothing yet", hint: "They get a project later, or bring one along." },
    ...plans.map((p) => ({
      value: p.id,
      label: `With a project, ${p.name}`,
      hint: describePlan(p),
    })),
  ];
  return (
    <Dialog
      open
      // The link is seen only here.
      keep={!!created?.url}
      onOpenChange={(to) => !to && !busy && onClose()}
      title={created ? `${created.customer?.name} is here` : "New customer"}
      initialFocus={first}
      footer={
        created?.customer ? (
          <>
            <Link
              to="/console/customers/$customerId"
              params={{ customerId: created.customer.id }}
              className={buttonClasses({ variant: "primary" })}
            >
              Their page
            </Link>
            <Button onClick={onClose}>Done</Button>
          </>
        ) : (
          <>
            <Button type="submit" form={id} variant="primary" busy={busy}>
              Add customer
            </Button>
            <Button onClick={onClose} disabled={busy}>
              Cancel
            </Button>
          </>
        )
      }
    >
      {created ? (
        <div className="flex flex-col gap-4">
          {created.invitation && <Invited email={created.invitation.email} url={created.url} />}
          {noProject && (
            <Notice tone="warning" title="Their project could not be made">
              {noProject} You can make it on their page.
            </Notice>
          )}
        </div>
      ) : (
        <form id={id} aria-label="New customer" onSubmit={create} className="flex flex-col gap-4">
          <Field
            ref={first}
            label="Name"
            hint="Of a company, or of a person."
            required
            maxLength={100}
            autoComplete="off"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
          <Field
            label="Owner's email address"
            hint="Of whoever decides there. They get an invitation, and sign in with a passkey of their own."
            type="email"
            required
            autoComplete="off"
            value={ownerEmail}
            onChange={(e) => setOwnerEmail(e.target.value)}
          />
          {brands && (
            <SelectField
              label="Brand"
              hint="How they know you, and where they sign in."
              value={brandId}
              onChange={(e) => setBrandId(e.target.value)}
            >
              {brands.map((b) => (
                <option key={b.id} value={b.first ? "" : b.id}>
                  {b.name || "Your own"}
                </option>
              ))}
            </SelectField>
          )}
          {mayMake &&
            (plans.length < tiles ? (
              <ChoiceGroup
                legend="Where do they begin?"
                name="begins"
                value={planId}
                onChange={setPlanId}
                choices={begins}
              />
            ) : (
              <SelectField
                label="Where do they begin?"
                hint={begins.find((b) => b.value === planId)?.hint}
                value={planId}
                onChange={(e) => setPlanId(e.target.value)}
              >
                {begins.map((b) => (
                  <option key={b.value} value={b.value}>
                    {b.label}
                  </option>
                ))}
              </SelectField>
            ))}
          {planId && (
            <Field
              label="The project's name"
              hint="3 to 16 lowercase letters and digits, starting with a letter. It cannot be changed later."
              required
              maxLength={16}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              value={projectName}
              onChange={(e) => setProject(e.target.value)}
            />
          )}
          <p className="text-sm text-fg-muted">
            Nothing is billed by this. You sell them something on their page, or they order.
          </p>
          {error && <Notice tone="danger">{error}</Notice>}
        </form>
      )}
    </Dialog>
  );
}
