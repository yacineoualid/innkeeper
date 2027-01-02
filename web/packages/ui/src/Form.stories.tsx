// SPDX-License-Identifier: Apache-2.0

import type { Meta, StoryObj } from "@storybook/react-vite";
import { House, ShoppingCart } from "lucide-react";
import { useState } from "react";
import { Badge } from "./Feedback.tsx";
import {
  Checkbox,
  ChoiceGroup,
  Field,
  SegmentedControl,
  SelectField,
  Switch,
  TextArea,
} from "./Form.tsx";

const meta = {
  title: "Components/Form",
  component: Field,
  args: { label: "Email address" },
} satisfies Meta<typeof Field>;

export default meta;
type Story = StoryObj<typeof meta>;

export const TextField: Story = {
  args: {
    type: "email",
    hint: "We send receipts and notices here.",
    placeholder: "you@example.com",
  },
};

export const FieldWithError: Story = {
  args: {
    type: "email",
    defaultValue: "you@",
    error: "Enter an email address such as you@example.com.",
  },
};

export const Select: Story = {
  render: () => (
    <SelectField label="Country" hint="For the right tax rate." defaultValue="FR">
      <option value="DE">Germany</option>
      <option value="FR">France</option>
      <option value="GB">United Kingdom</option>
    </SelectField>
  ),
};

export const LongText: Story = {
  render: () => <TextArea label="Notes for the support team" rows={3} />,
};

export const Checkboxes: Story = {
  render: () => (
    <div className="flex max-w-md flex-col gap-3">
      <Checkbox label="Daily backups" hint="Kept for 30 days." aside="€2.00/mo" defaultChecked />
      <Checkbox label="Dedicated IP address" aside="€3.00/mo" />
      <Checkbox label="Not available yet" disabled />
      <Checkbox label="I accept the terms of service." error="Accept the terms to continue." />
    </div>
  ),
};

export const RadioCards: Story = {
  render: function Render() {
    const [plan, setPlan] = useState("pro");
    return (
      <div className="max-w-3xl">
        <ChoiceGroup
          legend="Plan"
          name="plan"
          layout="grid"
          value={plan}
          onChange={setPlan}
          choices={[
            { value: "starter", label: "Starter", hint: "1 site, 10 GB", aside: "€4/mo" },
            {
              value: "pro",
              label: "Pro",
              hint: "10 sites, 50 GB",
              aside: <Badge tone="info">Popular</Badge>,
            },
            { value: "agency", label: "Agency", hint: "Unlimited sites", aside: "€29/mo" },
          ]}
        />
      </div>
    );
  },
};

/** For a question that has the page to itself. An icon stands in a door. */
export const LargeChoices: Story = {
  render: function Render() {
    const [use, setUse] = useState("business");
    return (
      <div className="max-w-3xl">
        <ChoiceGroup
          legend="What is this server for?"
          hideLegend
          name="use"
          layout="large"
          value={use}
          onChange={setUse}
          choices={[
            {
              value: "own",
              label: "My own sites and apps",
              hint: "One place for what you run yourself.",
              icon: <House size={22} />,
            },
            {
              value: "business",
              label: "A hosting business",
              hint: "People order for themselves, pay, and ask for help.",
              icon: <ShoppingCart size={22} />,
            },
          ]}
        />
      </div>
    );
  },
};

export const Segmented: Story = {
  render: function Render() {
    const [period, setPeriod] = useState<"monthly" | "yearly">("yearly");
    return (
      <SegmentedControl
        legend="Billing period"
        name="period"
        value={period}
        onChange={setPeriod}
        options={[
          { value: "monthly", label: "Monthly" },
          { value: "yearly", label: "Yearly", aside: <Badge tone="info">2 months free</Badge> },
        ]}
      />
    );
  },
};

export const OnOffSwitch: Story = {
  render: function Render() {
    const [on, setOn] = useState(true);
    return (
      <div className="max-w-md">
        <Switch
          label="Automatic renewal"
          hint="Renews the plan at the end of each period."
          checked={on}
          onChange={setOn}
        />
      </div>
    );
  },
};
