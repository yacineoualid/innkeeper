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
  Purpose,
  ServerIdentitySchema,
  SetupAnswersSchema,
  SetupSchema,
  SetupStep,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  answerTo,
  canWait,
  hasPlace,
  isAnswered,
  leaveOpen,
  needsKey,
  panelAddress,
  purposeOf,
  questionsOf,
  questionWith,
  setUse,
  stepsOf,
  suggestNameservers,
  withDefaults,
} from "./setup.ts";

const own = create(SetupAnswersSchema, { purpose: Purpose.OWN });
const commercial = create(SetupAnswersSchema, { purpose: Purpose.COMMERCIAL });

describe("the questions", () => {
  it("are four for one's own server, and six for whoever sells", () => {
    expect(questionsOf(own).map((q) => q.name)).toEqual([
      "What it is for",
      "What it is called",
      "Emails",
      "Backups",
    ]);
    expect(questionsOf(commercial).map((q) => q.id)).toEqual([
      "for",
      "servers",
      "called",
      "emails",
      "backups",
      "sells",
    ]);
  });

  it("answer every step that the server knows, but for AI", () => {
    for (const a of [own, commercial]) {
      const steps = questionsOf(a).flatMap((q) => stepsOf(q.id, a));
      const all = Object.values(SetupStep).filter(
        (s): s is SetupStep =>
          typeof s === "number" &&
          ![SetupStep.UNSPECIFIED, SetupStep.AI].includes(s) &&
          (a === commercial || s !== SetupStep.BUSINESS),
      );
      expect(steps.toSorted()).toEqual(all.toSorted());
      for (const s of steps) expect(stepsOf(questionWith(s, a), a)).toContain(s);
    }
    expect(questionWith(SetupStep.AI, own)).toBe("for");
  });

  it("know what a server is for, and change it", () => {
    const a = create(SetupAnswersSchema);
    expect(purposeOf(a)).toBeUndefined();
    for (const [use, model] of [
      ["own", HostingModel.SINGLE],
      ["clients", HostingModel.SHARED],
      // Whoever had clients, and sells now, is asked about the servers anew.
      ["business", HostingModel.SINGLE],
    ] as const) {
      setUse(a, use);
      expect(purposeOf(a)).toBe(use);
      expect(a.hostingModel).toBe(model);
    }
    a.hostingModel = HostingModel.SHARED;
    setUse(a, "business");
    expect(a.hostingModel).toBe(HostingModel.SHARED);
  });

  it("are answered once they are saved, and nothing is missing", () => {
    const answers = create(SetupAnswersSchema, {
      purpose: Purpose.OWN,
      done: [SetupStep.PURPOSE, SetupStep.ROLES, SetupStep.IDENTITY],
    });
    const setup = create(SetupSchema, { answers });
    // With it, nobody is asked how many servers there will be.
    expect(isAnswered(setup, "for")).toBe(false);
    expect(isAnswered(setup, "called")).toBe(true);
    expect(
      isAnswered(
        create(SetupSchema, { answers, issues: [{ step: SetupStep.IDENTITY, message: "No." }] }),
        "called",
      ),
    ).toBe(false);
    expect(isAnswered(create(SetupSchema), "for")).toBe(false);
  });

  it("say what was answered", () => {
    const a = create(SetupAnswersSchema, {
      purpose: Purpose.COMMERCIAL,
      hostingModel: HostingModel.SHARED,
      identity: { panelDomain: "panel.example.com", hostname: "host1.example.com" },
      email: { host: "smtp.example.com" },
      backups: { target: BackupTarget.S3 },
      business: { legalName: "Nord GmbH" },
    });
    expect(questionsOf(a).map((q) => answerTo(q.id, a))).toEqual([
      "You sell hosting",
      "Several, in time",
      "panel.example.com",
      "Through smtp.example.com",
      "To a bucket",
      "Nord GmbH",
    ]);
    for (const q of ["emails", "backups", "sells"] as const) {
      expect(canWait(q, a)).toBe(false);
      leaveOpen(a, q);
      expect(canWait(q, a)).toBe(true);
      expect(answerTo(q, a)).toBe("Later");
    }
    expect(canWait("called", a)).toBe(false);
    expect(hasPlace(a)).toBe(false);
    expect(
      answerTo("called", create(SetupAnswersSchema, { identity: { publicIpv6: "::1" } })),
    ).toBe("::1");
    expect(answerTo("for", create(SetupAnswersSchema))).toBe("");
  });
});

it("needs an API key except for a compatible endpoint", () => {
  expect(needsKey(AiProvider.ANTHROPIC)).toBe(true);
  expect(needsKey(AiProvider.OPENAI_COMPATIBLE)).toBe(false);
  expect(needsKey(AiProvider.NONE)).toBe(false);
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

it("suggests nameservers from the host name's domain", () => {
  expect(suggestNameservers("host1.example.com")).toEqual(["ns1.example.com", "ns2.example.com"]);
  expect(suggestNameservers("example.com")).toEqual([]);
});
