// SPDX-License-Identifier: Apache-2.0

import type { Meta, StoryObj } from "@storybook/react-vite";
import { CreditCard, Receipt, RotateCw, Server } from "lucide-react";
import {
  Badge,
  BigNumber,
  Button,
  buttonClasses,
  Door,
  NeedsLater,
  NeedsYou,
  NothingNeeded,
  needButton,
  PageHead,
} from "./index.ts";

export default { title: "Pages/Pieces" } satisfies Meta;

export const Head: StoryObj = {
  render: () => (
    <PageHead
      title="Shop"
      back={<a href="#sites">Your sites</a>}
      status={<Badge tone="success">Up</Badge>}
      actions={
        <>
          <Button>Open the site</Button>
          <Button variant="primary">Edit in WordPress</Button>
        </>
      }
    >
      It has been up all month.
    </PageHead>
  ),
};

export const OneThingNeedsYou: StoryObj = {
  render: () => (
    <NeedsYou
      needs={[
        {
          id: "card",
          icon: <CreditCard size={26} />,
          title: "Your card runs out before the next bill",
          children: "€12.00 is due on 14 January.",
          action: (
            <button type="button" className={needButton}>
              Change card
            </button>
          ),
        },
      ]}
    />
  ),
};

export const SeveralNeedYou: StoryObj = {
  render: () => (
    <NeedsYou
      needs={[
        {
          id: "tickets",
          title: "3 customers wait for an answer",
          children: "The first one for 24 minutes.",
          action: (
            <a href="#tickets" className={needButton}>
              Answer
            </a>
          ),
        },
        {
          id: "disk",
          icon: <Server size={26} />,
          title: "fra-2 will be full in about nine days",
          action: (
            <a href="#fra-2" className={needButton}>
              What helps
            </a>
          ),
        },
      ]}
    />
  ),
};

export const MoreThanAFew: StoryObj = {
  render: () => (
    <NeedsYou
      needs={[
        {
          id: "site",
          title: "cafe-lumen.example does not work",
          children: "It answered 500.",
          when: "Since 08:31",
          action: (
            <a href="#site" className={needButton}>
              Look at it
            </a>
          ),
        },
      ]}
      more={<a href="#all">Five more, of which none is urgent</a>}
    />
  ),
};

export const WhatCanWait: StoryObj = {
  render: () => (
    <NeedsLater
      label="Today"
      needs={[
        {
          id: "bill",
          icon: <Receipt size={20} />,
          title: "Studio Kern could not be billed",
          children: "Large has no price in francs.",
          when: "Since yesterday",
          action: (
            <a href="#bill" className={buttonClasses()}>
              Look at it
            </a>
          ),
        },
        {
          id: "restart",
          icon: <RotateCw size={20} />,
          title: <a href="#restart">fra-1 waits for a restart</a>,
          children: "On a phone, the title is the link.",
        },
      ]}
    />
  ),
};

export const NothingWaits: StoryObj = {
  render: () => (
    <NothingNeeded action={<a href="#lately">What happened lately</a>}>
      231 projects are backed up every night.
    </NothingNeeded>
  ),
};

export const Numbers: StoryObj = {
  render: () => (
    <div className="grid gap-4 sm:grid-cols-3">
      <BigNumber label="Comes in each month" value="€6,480">
        €210 more than in November
      </BigNumber>
      <BigNumber label="New customers in December" value="12">
        2 have left
      </BigNumber>
      <BigNumber
        label={
          <a
            href="#bills"
            className="rounded-sm after:absolute after:inset-0 after:rounded-xl focus-visible:outline-none focus-visible:after:outline-2 focus-visible:after:outline-focus"
          >
            Not paid yet
          </a>
        }
        value="€186.00"
      >
        All of the box leads to the bills
      </BigNumber>
    </div>
  ),
};

export const Doors: StoryObj = {
  render: () => (
    <ul className="flex flex-col gap-3 text-sm">
      {["Annas Tulips", "Café Lumen", "Praxis Dr. Vogt", "42"].map((name, i) => (
        <li key={name} className="flex items-center gap-3">
          <Door name={name} size={i === 0 ? "lg" : "md"} quiet={i > 0} />
          {name}
        </li>
      ))}
    </ul>
  ),
};
