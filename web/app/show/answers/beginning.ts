// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import {
  AuthService,
  CheckResult,
  NodeRole,
  Profile,
  type SetupAnswers,
  SetupAnswersSchema,
  SetupService,
} from "@innkeeper/api";
import { ago } from "../house.ts";
import { type Made, made } from "../transport.ts";
import { visitor } from "../visitor.ts";
import { staff } from "./people.ts";

const roles = Object.values(NodeRole).filter((r): r is NodeRole => typeof r === "number" && r > 0);

const now = {
  answers: create(SetupAnswersSchema, {
    identity: { panelDomain: "panel.203-0-113-77.sslip.io" },
  }) as SetupAnswers,
  finished: false,
};

const setup = () => ({
  answers: now.answers,
  secrets: {
    s3SecretKey: !!now.answers.backups?.s3?.accessKeyId,
    smtpPassword: !!now.answers.email?.user,
  },
  detected: {
    hostname: "host1.olga.example",
    publicUrlHost: "panel.203-0-113-77.sslip.io",
    addresses: [
      { ip: "203.0.113.77", public: true },
      { ip: "2001:db8:77::1", public: true },
    ],
  },
  localServer: { name: "host1", roles, online: true },
  finishedAt: now.finished ? ago(0) : undefined,
});

/** The first morning: nobody has answered anything yet. */
export const beginning = (): Made[] =>
  visitor() !== "olga"
    ? []
    : [
        made(AuthService, {
          getCurrentUser: () => ({
            user: { id: "olga", email: "olga@olga.example", name: "Olga Brandt" },
            role: "owner",
            permissions: staff,
            emailConfirmed: true,
            hasPasskey: true,
          }),
        }),
        made(SetupService, {
          getInstallation: () => ({
            profile: Profile.PERSONAL_SERVER,
            setupFinished: now.finished,
            features: [],
          }),
          getSetup: () => ({ setup: setup() }),
          saveSetup: (r) => {
            if (r.answers) now.answers = r.answers;
            return { setup: setup() };
          },
          finishSetup: () => {
            now.finished = true;
            return { setup: setup() };
          },
          checkEmail: () => ({
            checks: [
              {
                id: "port",
                result: CheckResult.FAILURE,
                message: "Port 25 to other mail servers is closed.",
                fix: "Ask whoever rents you the server to open it, or send mail through a relay.",
              },
            ],
          }),
        }),
      ];
