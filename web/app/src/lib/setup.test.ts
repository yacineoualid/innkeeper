// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import {
  AiProvider,
  BackupTarget,
  DetectedAddressSchema,
  DetectedServerSchema,
  HostingModel,
  LocalServerSchema,
  Nameservers,
  NodeRole,
  Profile,
  Purpose,
  SecretsSetSchema,
  ServerIdentitySchema,
  SetupAnswersSchema,
  SetupSchema,
  SetupStep,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  firstOpenPage,
  needsKey,
  nextPage,
  panelAddress,
  previousPage,
  profileName,
  profileOf,
  REVIEW,
  stepTitle,
  suggestNameservers,
  summarise,
  withDefaults,
  wizardSteps,
} from "./setup.ts";

const own = create(SetupAnswersSchema, { purpose: Purpose.OWN });
const commercial = create(SetupAnswersSchema, { purpose: Purpose.COMMERCIAL });

describe("wizard steps", () => {
  it("asks the business step only of a commercial service", () => {
    expect(wizardSteps(own)).not.toContain(SetupStep.BUSINESS);
    expect(wizardSteps(commercial)).toContain(SetupStep.BUSINESS);
    expect(wizardSteps(own).map(stepTitle)).toEqual([
      "Purpose",
      "Hosting model",
      "Roles of this server",
      "Server identity",
      "Email",
      "Backups",
      "AI",
    ]);
  });

  it("resumes at the first step not done", () => {
    expect(firstOpenPage(create(SetupAnswersSchema))).toBe(SetupStep.PURPOSE);
    const a = create(SetupAnswersSchema, {
      purpose: Purpose.OWN,
      done: [SetupStep.PURPOSE, SetupStep.HOSTING_MODEL, SetupStep.IDENTITY],
    });
    expect(firstOpenPage(a)).toBe(SetupStep.ROLES);
    a.done = wizardSteps(a);
    expect(firstOpenPage(a)).toBe(REVIEW);
    // A step done for another purpose does not count.
    a.purpose = Purpose.COMMERCIAL;
    expect(firstOpenPage(a)).toBe(SetupStep.BUSINESS);
  });

  it("moves forward and back", () => {
    expect(nextPage(own, SetupStep.BACKUPS)).toBe(SetupStep.AI);
    expect(nextPage(commercial, SetupStep.BACKUPS)).toBe(SetupStep.BUSINESS);
    expect(nextPage(own, SetupStep.AI)).toBe(REVIEW);
    expect(previousPage(own, REVIEW)).toBe(SetupStep.AI);
    expect(previousPage(own, SetupStep.PURPOSE)).toBeUndefined();
    expect(previousPage(own, SetupStep.AI)).toBe(SetupStep.BACKUPS);
  });
});

describe("profiles", () => {
  it("follow the purpose and the hosting model", () => {
    expect(profileOf(Purpose.OWN, HostingModel.SINGLE)).toBe(Profile.PERSONAL_SERVER);
    expect(profileOf(Purpose.OWN, HostingModel.SHARED)).toBe(Profile.PERSONAL_SHARED);
    expect(profileOf(Purpose.COMMERCIAL, HostingModel.SINGLE)).toBe(Profile.COMMERCIAL_SINGLE);
    expect(profileOf(Purpose.COMMERCIAL, HostingModel.SHARED)).toBe(Profile.COMMERCIAL_SHARED);
    expect(profileOf(Purpose.OWN, HostingModel.UNSPECIFIED)).toBe(Profile.UNSPECIFIED);
    expect(profileName(Profile.COMMERCIAL_SINGLE)).toBe("Commercial single server");
  });

  it("need an API key except for a compatible endpoint", () => {
    expect(needsKey(AiProvider.ANTHROPIC)).toBe(true);
    expect(needsKey(AiProvider.OPENAI_COMPATIBLE)).toBe(false);
    expect(needsKey(AiProvider.NONE)).toBe(false);
  });
});

describe("panelAddress", () => {
  it.each([
    ["panel.example.com", "own"],
    ["panel.203-0-113-5.sslip.io", "free"],
    ["sslip.io.example.com", "own"],
    ["localhost", "none"],
    ["", "none"],
    ["203.0.113.5", "none"],
    ["2001:db8::1", "none"],
  ])("%s is %s", (host, want) => {
    expect(panelAddress(host)).toBe(want);
  });
});

describe("withDefaults", () => {
  const setup = create(SetupSchema, {
    detected: create(DetectedServerSchema, {
      hostname: "host1.example.com",
      publicUrlHost: "panel.example.com",
      addresses: [
        create(DetectedAddressSchema, { ip: "10.0.0.5" }),
        create(DetectedAddressSchema, { ip: "93.184.216.34", public: true }),
        create(DetectedAddressSchema, { ip: "2a01:4f8::10", public: true }),
      ],
    }),
    localServer: create(LocalServerSchema, { roles: [NodeRole.CONTROL, NodeRole.WEB] }),
  });

  it("fills empty answers from what the server detected", () => {
    const a = withDefaults(create(SetupAnswersSchema), setup);
    expect(a.identity?.hostname).toBe("host1.example.com");
    expect(a.identity?.publicIpv4).toBe("93.184.216.34");
    expect(a.identity?.publicIpv6).toBe("2a01:4f8::10");
    expect(a.identity?.nameservers).toBe(Nameservers.EXTERNAL);
    expect(a.identity?.acmeEmail).toBe("");
    expect(a.ai?.provider).toBe(AiProvider.NONE);
    expect(a.roles).toEqual([NodeRole.CONTROL, NodeRole.WEB]);
    expect(a.backups?.s3).toBeDefined();
    expect(a.business?.invoicePrefix).toBe("INV-");
    expect(a.business?.invoiceNextNumber).toBe(1n);
  });

  it("keeps answers and leaves a done step alone", () => {
    const answers = create(SetupAnswersSchema, {
      done: [SetupStep.IDENTITY],
      roles: [NodeRole.DNS],
      identity: create(ServerIdentitySchema, { hostname: "" }),
    });
    const a = withDefaults(answers, setup);
    expect(a.identity?.hostname).toBe("");
    expect(a.identity?.acmeEmail).toBe("");
    expect(a.roles).toEqual([NodeRole.DNS]);
    expect(answers.backups).toBeUndefined(); // the input is not changed
  });

  it("invents no roles once setup is finished, as nobody can change them", () => {
    const done = create(SetupSchema, { ...setup, finishedAt: timestampFromMs(0) });
    expect(withDefaults(create(SetupAnswersSchema), done).roles).toEqual([]);
  });

  it("offers every role without a local server", () => {
    const bare = create(SetupSchema, {
      detected: create(DetectedServerSchema, { hostname: "box", publicUrlHost: "localhost" }),
    });
    const a = withDefaults(create(SetupAnswersSchema), bare);
    expect(a.roles).toContain(NodeRole.CONTROL);
    expect(a.roles.length).toBe(11);
    expect(a.identity?.hostname).toBe("");
  });
});

describe("summarise", () => {
  it("describes answers without secrets", () => {
    const a = create(SetupAnswersSchema, {
      identity: create(ServerIdentitySchema, {
        nameservers: Nameservers.OWN,
        nameserverNames: ["ns1.example.com", "ns2.example.com"],
      }),
      backups: { target: BackupTarget.S3, s3: { endpoint: "https://s3.example.com", bucket: "b" } },
      ai: { provider: AiProvider.ANTHROPIC },
    });
    const secrets = create(SecretsSetSchema, { s3SecretKey: true });
    expect(summarise(SetupStep.IDENTITY, a, secrets)).toContainEqual([
      "DNS",
      "This installation: ns1.example.com, ns2.example.com",
    ]);
    expect(summarise(SetupStep.BACKUPS, a, secrets)).toEqual([
      ["Backups", "An S3-compatible bucket"],
      ["Bucket", "https://s3.example.com / b"],
      ["Secret key", "Stored"],
      [
        "Kept",
        "Every backup for 7 days, then one a week for 4 weeks, then one a month for 6 months",
      ],
    ]);
    expect(summarise(SetupStep.EMAIL, a, secrets)).toEqual([
      ["Relay", "None: nobody is written to when something is wrong"],
      ["Watchdog", "None: nobody hears of it when this server is off"],
    ]);
    const email = { host: "smtp.example.com", sender: "a@example.com", user: "a" };
    expect(summarise(SetupStep.EMAIL, create(SetupAnswersSchema, { email }), secrets)).toEqual([
      ["Relay", "smtp.example.com, port 587"],
      ["Emails are from", "a@example.com"],
      ["User name", "a"],
      ["Password", "Not set"],
      ["The projects' mail", "Straight to others"],
      ["Watchdog", "None: nobody hears of it when this server is off"],
    ]);
    expect(summarise(SetupStep.AI, a, secrets)).toEqual([
      ["AI provider", "Anthropic"],
      ["API key", "Not set"],
    ]);
  });

  it("suggests nameservers from the host name's domain", () => {
    expect(suggestNameservers("host1.example.com")).toEqual(["ns1.example.com", "ns2.example.com"]);
    expect(suggestNameservers("example.com")).toEqual([]);
  });
});
