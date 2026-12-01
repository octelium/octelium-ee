import TimeAgo from "@/components/TimeAgo";
import { twMerge } from "@/lib/utils";
import {
  Aside,
  Bullet,
  Bullets,
  Code,
  CodeBlock,
  P,
  Step,
  Steps,
  Strong,
} from "@/pages/access/Integration/Guide/blocks";
import { CopyButton, Tooltip } from "@mantine/core";
import {
  ArrowUpRight,
  Check,
  Copy,
  DatabaseBackup,
  HardDriveDownload,
  OctagonAlert,
  RotateCw,
  ShieldAlert,
} from "lucide-react";
import * as React from "react";
import { BackendMark, getBackend } from "../backends";
import { getSpecIssues } from "../state";
import type { GuideContext, GuideStep, GuideStepStatus } from ".";

export const SECRETMAN_NAMESPACE = "octelium";
export const SECRETMAN_SERVICE_ACCOUNT = "octeliumee-secretman";
export const SECRETMAN_DEPLOYMENT = "octeliumee-secretman";
export const SECRETMAN_SUBJECT = `system:serviceaccount:${SECRETMAN_NAMESPACE}:${SECRETMAN_SERVICE_ACCOUNT}`;

export const KEK_BACKUP = `kubectl get secret sys-init-kek -n ${SECRETMAN_NAMESPACE} \\
  -o jsonpath='{.data.data}' > sys-init-kek.b64`;

export const KEK_RESTORE = `base64 -d sys-init-kek.b64 > sys-init-kek.bin
kubectl create secret generic sys-init-kek -n ${SECRETMAN_NAMESPACE} \\
  --from-file=data=sys-init-kek.bin
rm sys-init-kek.bin
kubectl rollout restart deployment/${SECRETMAN_DEPLOYMENT} -n ${SECRETMAN_NAMESPACE}`;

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

export const OptionTabs = (props: {
  label: string;
  options: {
    value: string;
    label: string;
    badge?: string;
    content: React.ReactNode;
  }[];
}) => {
  const id = React.useId();
  const [value, setValue] = React.useState(props.options[0].value);
  const active =
    props.options.find((option) => option.value === value) ??
    props.options[0];

  return (
    <div className="flex max-w-3xl min-w-0 flex-col gap-3">
      <div
        role="tablist"
        aria-label={props.label}
        className="flex min-w-0 flex-wrap gap-1 rounded-lg border border-slate-200 bg-slate-50 p-1"
      >
        {props.options.map((option) => {
          const selected = option.value === active.value;
          return (
            <button
              key={option.value}
              id={`${id}-${option.value}-tab`}
              type="button"
              role="tab"
              aria-selected={selected}
              aria-controls={`${id}-${option.value}-panel`}
              onClick={() => setValue(option.value)}
              className={twMerge(
                "inline-flex min-w-0 cursor-pointer items-center gap-1.5 rounded-md px-2.5 py-1 text-xs font-semibold outline-none transition-colors duration-150 focus-visible:ring-2 focus-visible:ring-slate-400",
                selected
                  ? "bg-white text-slate-900 shadow-sm ring-1 ring-slate-200"
                  : "text-slate-600 hover:text-slate-900",
              )}
            >
              {option.label}
              {option.badge && (
                <span className="rounded-full border border-emerald-200 bg-emerald-50 px-1.5 text-[10px] font-semibold text-emerald-700">
                  {option.badge}
                </span>
              )}
            </button>
          );
        })}
      </div>
      <div
        id={`${id}-${active.value}-panel`}
        role="tabpanel"
        aria-labelledby={`${id}-${active.value}-tab`}
        className="flex min-w-0 flex-col gap-3"
      >
        {active.content}
      </div>
    </div>
  );
};

export const currentValue = (
  ctx: GuideContext,
  pick: (type: NonNullable<GuideContext["type"]>) => string | undefined,
) => (ctx.type ? pick(ctx.type) || undefined : undefined);

export const backupStep = (ctx: GuideContext): GuideStep => ({
  id: "backup",
  title: "Back up before you switch",
  summary:
    "A database backup is only useful together with the key that wrapped its data encryption keys.",
  status: "manual",
  body: (
    <>
      <P>
        Take a fresh backup of the Cluster&apos;s PostgreSQL database, then
        export the initial key from the <Code>sys-init-kek</Code> Kubernetes
        Secret:
      </P>
      <CodeBlock language="shell" code={KEK_BACKUP} />
      <Bullets>
        <Bullet>
          Store the file encrypted and away from the database backups, but
          make sure you can restore both. Keep the Kubernetes Secret itself:
          switching back to Kubernetes needs it.
        </Bullet>
        <Bullet>
          After the switch, backups taken from then on need the{" "}
          {getBackend(ctx.kind)?.label} key, including the key versions that
          were current when they were taken.
        </Bullet>
      </Bullets>
    </>
  ),
});

export type ConfigField = {
  label: string;
  value?: string;
  placeholder: string;
  hint?: React.ReactNode;
};

export const FieldRow = (props: ConfigField) => (
  <div className="flex min-w-0 flex-col gap-1 rounded-lg border border-slate-200 bg-white px-3 py-2">
    <div className="flex min-w-0 flex-col gap-1 @md:flex-row @md:items-center @md:gap-3">
      <span className="shrink-0 text-xs font-semibold text-slate-600 @md:w-40">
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
        {props.value && (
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
      <span className="text-micro font-normal leading-4 text-slate-500 @md:pl-[10.75rem]">
        {props.hint}
      </span>
    )}
  </div>
);

export const configStep = (
  ctx: GuideContext,
  opts: { intro?: React.ReactNode; fields: ConfigField[] },
): GuideStep => {
  const backend = getBackend(ctx.kind)!;
  const issues = ctx.type ? getSpecIssues(ctx.type) : [];
  const status: GuideStepStatus = !ctx.isCurrent
    ? "todo"
    : issues.length > 0
      ? "attention"
      : "done";

  return {
    id: "configure",
    title: `Select ${backend.label} in Octelium`,
    summary:
      "The SecretStore only holds where the key is; secretman finds its credentials on its own.",
    status,
    statusLabel: !ctx.isCurrent
      ? "Not selected"
      : issues.length > 0
        ? `${issues.length} to fix`
        : "Saved",
    body: (
      <>
        <Steps>
          <Step>
            Open the <Strong>Configure</Strong> tab of this SecretStore and
            select <Strong>{backend.label}</Strong> under{" "}
            <Strong>Backend</Strong>. The Console asks you to confirm the
            switch.
          </Step>
          <Step>
            {opts.intro ?? "Enter these values and save:"}
          </Step>
        </Steps>
        <div className="flex max-w-3xl flex-col gap-1.5">
          {opts.fields.map((field) => (
            <FieldRow key={field.label} {...field} />
          ))}
        </div>
        {issues.length > 0 && (
          <Aside icon={ShieldAlert} title="The saved configuration is incomplete" tone="warning">
            {issues.map((issue) => issue.message).join(". ")}.
          </Aside>
        )}
      </>
    ),
  };
};

const StatusTile = (props: {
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

export const syncStatus = (
  ctx: GuideContext,
): { status: GuideStepStatus; label?: string } => {
  if (!ctx.isCurrent) return { status: "todo", label: "Not selected" };
  switch (ctx.health.key) {
    case "synced":
      return { status: "done", label: "In sync" };
    case "initial":
      return { status: "done", label: "Initial key" };
    case "running":
      return { status: "running", label: "Synchronizing" };
    case "failed":
      return { status: "attention", label: "Failed" };
    default:
      return { status: "attention", label: "Needed" };
  }
};

export const SyncOverview = (props: { ctx: GuideContext }) => {
  const { ctx } = props;
  const p = ctx.presentation;
  return (
    <div className="grid max-w-3xl grid-cols-1 gap-2 @lg:grid-cols-3">
      <StatusTile label="Backend">
        <BackendMark kind={p.kind} size={14} />
        <span className="truncate">{p.type}</span>
      </StatusTile>
      <StatusTile label="Synchronization">{ctx.health.label}</StatusTile>
      <StatusTile
        label="Last success"
        caption={
          p.lastSuccessfulSync?.completedAt ? (
            <TimeAgo rfc3339={p.lastSuccessfulSync.completedAt} />
          ) : undefined
        }
      >
        {p.lastSuccessfulSync ? "Successful" : "Never"}
      </StatusTile>
    </div>
  );
};

export const syncStep = (ctx: GuideContext): GuideStep => {
  const backend = getBackend(ctx.kind)!;
  const state = syncStatus(ctx);

  return {
    id: "synchronize",
    title: "Synchronize and verify",
    summary: `A synchronization wraps every existing data encryption key with ${backend.label}. Saving alone does not.`,
    status: state.status,
    statusLabel: state.label,
    body: (
      <>
        <Steps>
          <Step>
            Right after saving, select <Strong>Synchronize now</Strong> in the
            header of this SecretStore.
          </Step>
          <Step>
            Wait until the synchronization shows <Strong>Successful</Strong>{" "}
            with a completion time after your change. It usually takes a few
            seconds.
          </Step>
          <Step>
            Check that a Service that uses a Secret still works, then create a
            test Secret and use it once.
          </Step>
        </Steps>
        {ctx.isCurrent && <SyncOverview ctx={ctx} />}
        <Aside icon={OctagonAlert} title="Keep secretman running until it succeeds" tone="warning">
          secretman unwraps every key once when it starts. Until a
          synchronization succeeds, the keys are still wrapped by the previous
          backend, so a restart of secretman (an upgrade, a node drain, an
          eviction) would fail until you synchronize or switch back.
        </Aside>
        <P>
          If it fails, nothing is lost: secretman still holds every key in
          memory. Read why in its logs, fix the access and synchronize again,
          or select the previous backend, save and synchronize:
        </P>
        <CodeBlock
          language="shell"
          code={`kubectl logs -n ${SECRETMAN_NAMESPACE} deployment/${SECRETMAN_DEPLOYMENT} --since=30m`}
        />
      </>
    ),
  };
};

export const rotateStep = (opts: {
  summary: string;
  body: React.ReactNode;
}): GuideStep => ({
  id: "rotate",
  title: "Rotate the key",
  summary: opts.summary,
  status: "manual",
  optional: true,
  body: opts.body,
});

export const restartNote = (
  <Aside icon={RotateCw} title="Restart secretman while the SecretStore is in sync">
    Pods only receive the new identity when they start. Restart secretman now,
    before you switch the backend, and only while the current backend is in
    sync:
    <span className="mt-1.5 block">
      <Code>
        kubectl rollout restart deployment/{SECRETMAN_DEPLOYMENT} -n{" "}
        {SECRETMAN_NAMESPACE}
      </Code>
    </span>
  </Aside>
);

export const flowNodes = {
  secretman: (caption: string) => ({
    icon: <HardDriveDownload size={15} className="text-slate-600" />,
    title: "secretman starts",
    caption,
  }),
  memory: {
    icon: <DatabaseBackup size={15} className="text-slate-600" />,
    title: "Keys stay in the Cluster",
    caption:
      "Unwrapped keys only live in secretman's memory. The database stores wrapped keys and encrypted Secrets.",
  },
};
