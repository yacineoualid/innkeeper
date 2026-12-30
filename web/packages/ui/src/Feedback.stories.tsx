// SPDX-License-Identifier: Apache-2.0

import type { Meta, StoryObj } from "@storybook/react-vite";
import { Globe } from "lucide-react";
import { Button } from "./Button.tsx";
import { Badge, EmptyState, Notice, Skeleton, SkeletonText, Spinner } from "./Feedback.tsx";

const meta = {
  title: "Components/Feedback",
  component: Notice,
  args: { tone: "info", children: "Your site is being set up. This takes about a minute." },
} satisfies Meta<typeof Notice>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Simple: Story = {};

export const Notices: Story = {
  render: () => (
    <div className="flex max-w-2xl flex-col gap-3">
      <Notice tone="info" title="Maintenance on 14 December">
        Email may be delayed for up to 10 minutes from 02:00 UTC.
      </Notice>
      <Notice tone="success" title="Payment received">
        Invoice INV-1042 is paid. Thank you.
      </Notice>
      <Notice
        tone="warning"
        title="Invoice due in 3 days"
        action={<Button variant="primary">Pay €12.00</Button>}
      >
        Pay before 16 December to keep your services running.
      </Notice>
      <Notice tone="danger" title="The certificate could not be renewed">
        shop.example.com does not point to this server. Update its DNS, then try again.
      </Notice>
    </div>
  ),
};

export const Badges: Story = {
  render: () => (
    <div className="flex flex-wrap gap-2">
      <Badge tone="neutral">Draft</Badge>
      <Badge tone="info">Pending</Badge>
      <Badge tone="success">Online</Badge>
      <Badge tone="warning">Degraded</Badge>
      <Badge tone="danger">Offline</Badge>
      <Badge tone="lamp">Needs you</Badge>
    </div>
  ),
};

export const Spinners: Story = {
  render: () => (
    <div className="flex items-center gap-6">
      <Spinner />
      <Spinner label="Checking the domain" />
    </div>
  ),
};

export const Loading: Story = {
  render: () => (
    <section aria-busy="true" aria-label="Sites" className="flex max-w-md flex-col gap-4">
      <Skeleton className="h-5 w-40" />
      <SkeletonText lines={3} />
    </section>
  ),
};

export const Empty: Story = {
  render: () => (
    <EmptyState
      icon={<Globe size={28} />}
      title="No sites yet"
      action={<Button variant="primary">Add a site</Button>}
    >
      Add a site to get a web address with HTTPS in under a minute. You can connect your own domain
      later.
    </EmptyState>
  ),
};
