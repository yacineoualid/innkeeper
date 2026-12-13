// SPDX-License-Identifier: Apache-2.0

import type { Meta, StoryObj } from "@storybook/react-vite";
import { Button } from "./Button.tsx";
import { Card, Meter } from "./Layout.tsx";

const meta = {
  title: "Components/Layout",
  component: Card,
  args: { title: "Usage", children: "Card content." },
} satisfies Meta<typeof Card>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Simple: Story = {};

export const WithActions: Story = {
  args: {
    title: "Invoices",
    description: "Due and recent invoices for this account.",
    actions: <Button>View all</Button>,
    children: <p>No invoices are due.</p>,
  },
};

const gb = (v: number) => `${v.toLocaleString("en-GB", { maximumFractionDigits: 1 })} GB`;

export const Meters: Story = {
  render: () => (
    <div className="flex max-w-md flex-col gap-5">
      <Meter label="Disk space" value={4.2} max={50} format={gb} />
      <Meter label="Bandwidth this month" value={86} max={100} format={gb} />
      <Meter label="Mailboxes" value={10} max={10} />
      <Meter label="Databases" value={3} />
    </div>
  ),
};
