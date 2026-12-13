// SPDX-License-Identifier: Apache-2.0

import type { Meta, StoryObj } from "@storybook/react-vite";
import { Plus } from "lucide-react";
import { Button, PrimaryButton } from "./Button.tsx";
import { Badge, Notice } from "./Feedback.tsx";
import { Field, SelectField } from "./Form.tsx";
import { Card, Meter } from "./Layout.tsx";

/**
 * Page templates: how the components combine into the two most common pages,
 * an overview and a form. The app's area shells add the header and navigation.
 */
const meta = {
  title: "Templates/Pages",
  parameters: { a11y: { test: "error" } },
} satisfies Meta;

export default meta;
type Story = StoryObj<typeof meta>;

export const Overview: Story = {
  render: () => (
    <main className="mx-auto flex max-w-5xl flex-col gap-6">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold">Good morning, Ada</h1>
          <p className="text-sm text-fg-muted">Everything is running. One invoice is due soon.</p>
        </div>
        <Button variant="primary" size="md">
          <Plus aria-hidden size={16} />
          Add a site
        </Button>
      </div>
      <Notice tone="warning" title="Invoice due in 3 days" action={<Button>Pay €12.00</Button>}>
        Pay before 16 December to keep your services running.
      </Notice>
      <div className="grid gap-6 md:grid-cols-2">
        <Card title="Sites" actions={<Button>Manage</Button>}>
          <ul className="flex flex-col gap-2">
            <li className="flex items-center justify-between">
              example.com <Badge tone="success">Online</Badge>
            </li>
            <li className="flex items-center justify-between">
              shop.example.com <Badge tone="warning">Certificate expiring</Badge>
            </li>
          </ul>
        </Card>
        <Card title="Usage" description="Pro plan">
          <div className="flex flex-col gap-4">
            <Meter label="Disk space" value={12} max={50} format={(v) => `${v} GB`} />
            <Meter label="Mailboxes" value={9} max={10} />
          </div>
        </Card>
      </div>
    </main>
  ),
};

export const Form: Story = {
  render: () => (
    <main className="mx-auto flex max-w-xl flex-col gap-6">
      <h1 className="text-2xl font-semibold">Billing details</h1>
      <Card title="Address" description="Printed on your invoices.">
        <form className="flex flex-col gap-4" onSubmit={(e) => e.preventDefault()}>
          <Field label="Name or company" autoComplete="organization" />
          <Field label="Street address" autoComplete="street-address" />
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Postcode" autoComplete="postal-code" />
            <Field label="City" autoComplete="address-level2" />
          </div>
          <SelectField label="Country" defaultValue="FR" autoComplete="country">
            <option value="DE">Germany</option>
            <option value="FR">France</option>
          </SelectField>
          <Field
            label="VAT number"
            hint="Optional. Businesses in the EU pay no VAT with a valid number."
          />
          <div className="flex justify-end gap-2">
            <Button>Cancel</Button>
            <PrimaryButton>Save</PrimaryButton>
          </div>
        </form>
      </Card>
    </main>
  ),
};
