import TimeAgo from "@/components/TimeAgo";
import {
  Aside,
  Bullet,
  Bullets,
  Code,
  P,
  Step,
  Steps,
  Strong,
} from "@/pages/access/Integration/Guide/blocks";
import { CopyButton, Tooltip } from "@mantine/core";
import { ArrowUpRight, Check, Copy, KeyRound, ShieldAlert } from "lucide-react";
import * as React from "react";
import { Link } from "react-router";
import { DirectoryProvider_Status_Synchronization_State } from "@/apis/enterprisev1/enterprisev1";
import { getSyncStateMeta } from "../List";
import type { GuideContext, GuideStep, GuideStepStatus } from ".";

export const ExternalLink = (props: {
  href: string;
  children: React.ReactNode;
}) => (
  <a
    href={props.href}
    target="_blank"
    rel="noreferrer noopener"
    className="inline-flex items-center gap-0.5 font-semibold text-blue-700 underline decoration-blue-300 underline-offset-2 hover:text-blue-800"
  >
    {props.children}
    <ArrowUpRight size={11} strokeWidth={2.5} aria-hidden="true" />
  </a>
);

export const ConsoleLink = (props: {
  to: string;
  children: React.ReactNode;
}) => (
  <Link
    to={props.to}
    className="font-semibold text-blue-700 underline decoration-blue-300 underline-offset-2 hover:text-blue-800"
  >
    {props.children}
  </Link>
);

export type ConfigField = {
  label: string;
  value?: string;
  placeholder: string;
  hint?: React.ReactNode;
  copy?: boolean;
};

export const FieldRow = (props: ConfigField) => (
  <div className="flex min-w-0 flex-col gap-1 rounded-lg border border-slate-200 bg-white px-3 py-2">
    <div className="flex min-w-0 flex-col gap-1 @md:flex-row @md:items-center @md:gap-3">
      <span className="shrink-0 text-xs font-semibold text-slate-600 @md:w-44">
        {props.label}
      </span>
      <span className="flex min-w-0 flex-1 items-center gap-2">
        {props.value ? (
          <code className="min-w-0 flex-1 break-all font-mono text-xs text-slate-800">
            {props.value}
          </code>
        ) : (
          <span className="min-w-0 flex-1 break-all text-xs italic text-slate-400">
            {props.placeholder}
          </span>
        )}
        {props.value && props.copy !== false && (
          <CopyButton value={props.value}>
            {({ copied, copy }) => (
              <Tooltip label={copied ? "Copied" : "Copy"} withArrow>
                <button
                  type="button"
                  onClick={copy}
                  aria-label={`Copy ${props.label}`}
                  className="flex h-6 w-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-slate-500 outline-none transition-colors duration-150 hover:bg-slate-100 hover:text-slate-900 focus-visible:ring-2 focus-visible:ring-slate-400"
                >
                  {copied ? (
                    <Check size={13} strokeWidth={2.5} />
                  ) : (
                    <Copy size={13} strokeWidth={2.2} />
                  )}
                </button>
              </Tooltip>
            )}
          </CopyButton>
        )}
      </span>
    </div>
    {props.hint && (
      <span className="text-micro font-normal leading-4 text-slate-500 @md:pl-[11.75rem]">
        {props.hint}
      </span>
    )}
  </div>
);

export const Fields = (props: { fields: ConfigField[] }) => (
  <div className="flex max-w-3xl flex-col gap-1.5">
    {props.fields.map((field) => (
      <FieldRow key={field.label} {...field} />
    ))}
  </div>
);

export const StatusTile = (props: {
  label: string;
  children: React.ReactNode;
  caption?: React.ReactNode;
}) => (
  <div className="flex min-w-0 flex-col gap-0.5 rounded-lg border border-slate-200 bg-white px-3 py-2">
    <span className="text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
      {props.label}
    </span>
    <span className="flex min-w-0 items-center gap-1.5 truncate text-sm font-semibold text-slate-800">
      {props.children}
    </span>
    {props.caption && (
      <span className="text-micro text-slate-500">{props.caption}</span>
    )}
  </div>
);

export const formatDate = (value: Date) =>
  value.toLocaleDateString(undefined, {
    year: "numeric",
    month: "short",
    day: "numeric",
  });

export const formatCount = (value?: number) =>
  value === undefined ? "…" : value.toLocaleString();

export const InventoryTiles = (props: { ctx: GuideContext }) => (
  <div className="grid max-w-3xl grid-cols-1 gap-2 @lg:grid-cols-2">
    <StatusTile label="Synced users">
      {formatCount(props.ctx.inventory.users)}
    </StatusTile>
    <StatusTile label="Synced groups">
      {formatCount(props.ctx.inventory.groups)}
    </StatusTile>
  </div>
);

export const secretStep = (
  ctx: GuideContext,
  opts: {
    title: string;
    summary: string;
    content: string;
    body: React.ReactNode;
  },
): GuideStep => {
  const status: GuideStepStatus =
    !ctx.isCurrent || !ctx.secret.name
      ? "todo"
      : ctx.secret.exists === false
        ? "attention"
        : ctx.secret.exists
          ? "done"
          : "todo";

  return {
    id: "secret",
    title: opts.title,
    summary: opts.summary,
    status,
    statusLabel: !ctx.isCurrent
      ? "Not selected"
      : !ctx.secret.name
        ? "Not set"
        : ctx.secret.exists === false
          ? "Missing"
          : ctx.secret.exists
            ? "Stored"
            : undefined,
    body: (
      <>
        <Steps>
          <Step>
            Open{" "}
            <ConsoleLink to="/enterprise/secrets">
              Enterprise → Secrets
            </ConsoleLink>{" "}
            and create a Secret whose value is {opts.content}.
          </Step>
          <Step>
            Select it in the form of this DirectoryProvider. Only Secrets of the
            Enterprise API can be selected.
          </Step>
        </Steps>
        {opts.body}
        {ctx.isCurrent && ctx.secret.name && ctx.secret.exists === false && (
          <Aside
            icon={ShieldAlert}
            title="The selected Secret does not exist"
            tone="warning"
          >
            The DirectoryProvider refers to <Code>{ctx.secret.name}</Code>, but
            the Cluster has no Secret with that name, so every synchronization
            fails.
          </Aside>
        )}
      </>
    ),
  };
};

export const pullSyncStep = (
  ctx: GuideContext,
  opts: { source: string; checks: React.ReactNode[] },
): GuideStep => {
  const p = ctx.presentation;
  const state = p.currentSync?.state;
  const Sync = DirectoryProvider_Status_Synchronization_State;
  const status: GuideStepStatus = !ctx.isCurrent
    ? "todo"
    : state === Sync.SYNCING || state === Sync.SYNC_REQUESTED
      ? "running"
      : state === Sync.FAILED
        ? "attention"
        : p.lastSuccessfulSync
          ? "done"
          : "todo";
  const polling =
    ctx.type?.oneofKind === "googleWorkspace"
      ? ctx.type.googleWorkspace.polling?.interval
      : ctx.type?.oneofKind === "keycloak"
        ? ctx.type.keycloak.polling?.interval
        : undefined;

  return {
    id: "synchronize",
    title: "Synchronize and verify",
    summary: `Each synchronization reads the whole ${opts.source} directory and reconciles the Users and Groups of this DirectoryProvider.`,
    status,
    statusLabel: !ctx.isCurrent
      ? "Not selected"
      : status === "running"
        ? "Synchronizing"
        : status === "attention"
          ? "Failed"
          : status === "done"
            ? "Synchronized"
            : "Never synchronized",
    body: (
      <>
        <Steps>
          <Step>
            Select <Strong>Synchronize now</Strong> in the header of this
            DirectoryProvider and wait until the synchronization shows{" "}
            <Strong>Successful</Strong>.
          </Step>
          {opts.checks.map((check, index) => (
            <Step key={index}>{check}</Step>
          ))}
          <Step>
            To keep the Cluster up to date, set a <Strong>Polling</Strong>{" "}
            interval in the form. Without one, the directory is only read when
            you select Synchronize now. Intervals under 5 minutes are raised to
            5 minutes.
          </Step>
        </Steps>
        {ctx.isCurrent && (
          <div className="grid max-w-3xl grid-cols-1 gap-2 @lg:grid-cols-3">
            <StatusTile
              label="Last synchronization"
              caption={
                p.currentSync?.completedAt ? (
                  <TimeAgo rfc3339={p.currentSync.completedAt} />
                ) : undefined
              }
            >
              {p.currentSync ? getSyncStateMeta(state).label : "Never"}
            </StatusTile>
            <StatusTile label="Synced users">
              {formatCount(ctx.inventory.users)}
            </StatusTile>
            <StatusTile label="Synced groups">
              {formatCount(ctx.inventory.groups)}
            </StatusTile>
          </div>
        )}
        {existingUsersAside}
        {ctx.isCurrent && !polling && (
          <P>
            Polling is not set, so this DirectoryProvider is only synchronized
            on demand.
          </P>
        )}
        {status === "attention" && (
          <Aside
            icon={ShieldAlert}
            title="The last synchronization failed"
            tone="warning"
          >
            The API does not expose the reason. Read it in the logs of the
            dirsync component of the Cluster, fix the access and synchronize
            again.
          </Aside>
        )}
      </>
    ),
  };
};

export const existingUsersAside = (
  <Aside
    icon={KeyRound}
    title="Check existing Users before the first run"
    tone="warning"
  >
    A directory user whose email matches an existing Octelium User is linked to
    that User instead of creating a new one, and the directory then manages its
    name, email, status and Groups.
  </Aside>
);

export const pullFaq = (source: string) => [
  {
    question: `What happens when a user leaves ${source}?`,
    answer: (
      <Bullets>
        <Bullet>
          A suspended or disabled user becomes a disabled Octelium User at the
          next synchronization.
        </Bullet>
        <Bullet>
          A user that is no longer returned is unlinked. If this
          DirectoryProvider created the Octelium User, the User is deleted; a
          User that existed before and was linked by email is kept.
        </Bullet>
        <Bullet>
          Groups that are no longer returned are unlinked and deleted the same
          way.
        </Bullet>
      </Bullets>
    ),
  },
  {
    question: "How long can a synchronization take?",
    answer: (
      <P>
        Every synchronization, requested or polled, is stopped after 3 minutes
        and then shows Failed.
      </P>
    ),
  },
];
