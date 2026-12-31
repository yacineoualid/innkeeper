// SPDX-License-Identifier: AGPL-3.0-only

import { clone, create } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  BackupService,
  Purpose,
  type Setup,
  type SetupAnswers,
  SetupAnswersSchema,
  SetupService,
  SetupStep,
} from "@innkeeper/api";
import { Button, Card, Notice, PrimaryButton } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, Fragment, useState } from "react";
import { placeAdvice } from "../../lib/backups.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import {
  Feature,
  featureName,
  profileName,
  stepTitle,
  summarise,
  useInstallation,
  withDefaults,
} from "../../lib/setup.ts";
import { AiSettingsCard } from "../ai/AiSettingsCard.tsx";
import { AiUsesCard } from "../ai/AiUsesCard.tsx";
import { OwnBackup } from "../backups/OwnBackup.tsx";
import { BringSites } from "./BringSites.tsx";
import { LetCustomersIn } from "./LetCustomersIn.tsx";
import { NameServers } from "./NameServers.tsx";
import { NewSites } from "./NewSites.tsx";
import { SellFromHere } from "./SellFromHere.tsx";
import {
  EmailChecks,
  EmailRelayStatus,
  PanelAddress,
  type SecretsDraft,
  StepFields,
  WatchdogState,
} from "./Steps.tsx";

/** Sections that stay editable after setup, in Settings. */
const editable = [SetupStep.IDENTITY, SetupStep.EMAIL, SetupStep.BACKUPS, SetupStep.AI];

/** The installation's profile and setup answers, for Settings. */
export function SettingsView({
  canManage,
  canTakeKit = false,
  canUseAi = false,
}: {
  canManage: boolean;
  canTakeKit?: boolean;
  canUseAi?: boolean;
}) {
  const { data, error, isPending } = useQuery(SetupService.method.getSetup);
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (isPending || !data.setup) return <p className="text-fg-muted">Loading…</p>;
  const setup = data.setup;
  const answers = setup.answers ?? create(SetupAnswersSchema);

  if (!setup.finishedAt) {
    return (
      <Notice tone="info">
        Setup is not finished yet.{" "}
        {canManage ? (
          <>
            <Link to="/console/setup" className="underline underline-offset-4">
              Continue setup
            </Link>{" "}
            to choose the profile and answer the other questions.
          </>
        ) : (
          "An owner or a system administrator needs to finish it."
        )}
      </Notice>
    );
  }

  return (
    <div className="flex flex-col gap-4">
      <Card title="Profile">
        <div className="flex flex-col gap-3 text-sm">
          <p>
            <strong>{profileName(setup.profile)}</strong>. Setup was finished on{" "}
            {formatTime(setup.finishedAt)}.
          </p>
          <ProfileFeatures />
          <dl className="grid gap-x-6 gap-y-1 sm:grid-cols-[max-content_1fr]">
            {summarise(SetupStep.ROLES, answers, setup.secrets).map(([term, value]) => (
              <div key={term} className="contents">
                <dt className="text-fg-muted">{term} of this server</dt>
                <dd>{value}</dd>
              </div>
            ))}
          </dl>
          <LetCustomersIn profile={setup.profile} canManage={canManage} />
          {canManage && <SellFromHere profile={setup.profile} />}
        </div>
      </Card>
      {answers.purpose === Purpose.COMMERCIAL && (
        <Card title="Business">
          <p className="text-sm">
            Who sells, with the address, the tax number and the bank account, is under{" "}
            <Link
              to="/console/sales/{-$section}"
              params={{ section: "seller" }}
              className="font-medium underline"
            >
              Seller and taxes
            </Link>
            . Owners and those who do the billing can change it.
          </p>
        </Card>
      )}
      {editable.map((step) => (
        <Fragment key={step}>
          <Section step={step} setup={setup} answers={answers} canManage={canManage} />
          {step === SetupStep.IDENTITY && (
            <>
              <NameServers canManage={canManage} />
              <NewSites canManage={canManage} />
              <BringSites canManage={canManage} />
            </>
          )}
          {step === SetupStep.BACKUPS && (
            <OwnBackup canManage={canManage} canTakeKit={canTakeKit} />
          )}
          {step === SetupStep.AI && canUseAi && <AiSettingsCard canManage={canManage} />}
          {step === SetupStep.AI && canUseAi && <AiUsesCard canManage={canManage} />}
        </Fragment>
      ))}
      {canManage && (
        <Card title="Email health">
          <div className="flex flex-col gap-3">
            <p className="text-sm text-fg-muted">
              Whether mail from this server itself, without a relay, would reach inboxes: it needs
              port 25 to other mail servers, and reverse DNS that points back.
            </p>
            <EmailChecks />
          </div>
        </Card>
      )}
    </div>
  );
}

/** What the server found when it tried the place for backups, if that matters. */
function BackupPlaceAdvice() {
  const place = useQuery(BackupService.method.getBackupPlace).data?.place;
  if (!place) return null;
  return placeAdvice(place).map((advice) => (
    <Notice key={advice} tone="warning">
      {advice}
    </Notice>
  ));
}

function ProfileFeatures() {
  const enabled = useInstallation().data?.features ?? [];
  return (
    <ul className="flex flex-col gap-1" aria-label="Features of this profile">
      {Object.values(Feature).map((f) => (
        <li key={f} className={enabled.includes(f) ? "" : "text-fg-muted"}>
          {featureName(f)}: {enabled.includes(f) ? "on" : "off"}
        </li>
      ))}
    </ul>
  );
}

function Section({
  step,
  setup,
  answers,
  canManage,
}: {
  step: SetupStep;
  setup: Setup;
  answers: SetupAnswers;
  canManage: boolean;
}) {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const [draft, setDraft] = useState<SetupAnswers>();
  const [secrets, setSecrets] = useState<SecretsDraft>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [saved, setSaved] = useState(false);

  function edit() {
    setDraft(withDefaults(answers, setup));
    setSecrets({});
    setError(undefined);
    setSaved(false);
  }

  function update(change: (a: SetupAnswers) => void) {
    setDraft((prev) => {
      if (!prev) return prev;
      const next = clone(SetupAnswersSchema, prev);
      change(next);
      return next;
    });
  }

  async function save(event: FormEvent) {
    event.preventDefault();
    if (!draft) return;
    setBusy(true);
    setError(undefined);
    try {
      await createClient(SetupService, transport).saveSetup({ answers: draft, secrets });
      await queryClient.invalidateQueries();
      setDraft(undefined);
      setSaved(true);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card title={stepTitle(step)}>
      {draft ? (
        <form onSubmit={save} className="flex flex-col gap-4">
          <StepFields
            step={step}
            answers={draft}
            update={update}
            setup={setup}
            secrets={secrets}
            setSecrets={setSecrets}
          />
          {error && <Notice tone="danger">{error}</Notice>}
          <div className="flex gap-3">
            <PrimaryButton busy={busy}>Save</PrimaryButton>
            <Button onClick={() => setDraft(undefined)} disabled={busy}>
              Cancel
            </Button>
          </div>
        </form>
      ) : (
        <div className="flex flex-col gap-3">
          <dl className="grid gap-x-6 gap-y-1 text-sm sm:grid-cols-[max-content_1fr]">
            {summarise(step, answers, setup.secrets).map(([term, value]) => (
              <div key={term} className="contents">
                <dt className="text-fg-muted">{term}</dt>
                <dd className="break-words">{value}</dd>
              </div>
            ))}
          </dl>
          {step === SetupStep.IDENTITY && (
            <PanelAddress host={answers.identity?.panelDomain ?? ""} />
          )}
          {step === SetupStep.BACKUPS && <BackupPlaceAdvice />}
          {step === SetupStep.EMAIL && <EmailRelayStatus setup={setup} canManage={canManage} />}
          {step === SetupStep.EMAIL && <WatchdogState setup={setup} />}
          {saved && <Notice tone="info">Saved.</Notice>}
          {canManage && (
            <div>
              <Button onClick={edit} aria-label={`Change ${stepTitle(step)}`}>
                Change
              </Button>
            </div>
          )}
        </div>
      )}
    </Card>
  );
}
