import * as EnterpriseP from "@/apis/enterprisev1/enterprisev1";
import { twMerge } from "@/lib/utils";
import { Faq, FlowDiagram, FlowNode } from "@/pages/access/Integration/Guide/blocks";
import {
  AlertTriangle,
  BookOpen,
  Check,
  CircleDashed,
  Clock3,
  Hand,
  LifeBuoy,
  Loader2,
  MinusCircle,
} from "lucide-react";
import * as React from "react";
import { BACKENDS, BackendMark, BackendTile, StoreKind } from "../backends";
import {
  getSecretStorePresentation,
  getStoreKind,
  StoreType,
  SyncHealth,
} from "../state";
import { getAWSGuide } from "./aws";
import { getAzureGuide } from "./azure";
import { getGCPGuide } from "./gcp";
import { getKubernetesGuide } from "./kubernetes";
import { getVaultGuide } from "./vault";

export type GuideStepStatus = "done" | "attention" | "todo" | "manual" | "running";

export type GuideStep = {
  id: string;
  title: string;
  summary: string;
  status: GuideStepStatus;
  statusLabel?: string;
  optional?: boolean;
  body: React.ReactNode;
};

export type GuideDefinition = {
  title: string;
  intro: React.ReactNode;
  duration: string;
  requirements: string[];
  flow: FlowNode[];
  steps: GuideStep[];
  faq: { question: string; answer: React.ReactNode }[];
};

export type GuideContext = {
  item: EnterpriseP.SecretStore;
  kind: StoreKind;
  current?: StoreKind;
  isCurrent: boolean;
  type?: StoreType;
  health: SyncHealth;
  presentation: ReturnType<typeof getSecretStorePresentation>;
  select: (kind: StoreKind) => void;
};

const STATUS_META: Record<
  GuideStepStatus,
  { label: string; className: string; icon: React.ReactNode; dot: string }
> = {
  done: {
    label: "Done",
    className: "border-emerald-200 bg-emerald-50 text-emerald-700",
    icon: <Check size={13} strokeWidth={3} />,
    dot: "border-emerald-300 bg-emerald-500 text-white",
  },
  attention: {
    label: "Needs attention",
    className: "border-amber-200 bg-amber-50 text-amber-700",
    icon: <AlertTriangle size={12} strokeWidth={2.5} />,
    dot: "border-amber-300 bg-amber-50 text-amber-700",
  },
  running: {
    label: "In progress",
    className: "border-blue-200 bg-blue-50 text-blue-700",
    icon: <Loader2 size={12} strokeWidth={2.5} className="motion-safe:animate-spin" />,
    dot: "border-blue-300 bg-blue-50 text-blue-700",
  },
  todo: {
    label: "To do",
    className: "border-slate-200 bg-white text-slate-600",
    icon: <CircleDashed size={12} strokeWidth={2.5} />,
    dot: "border-slate-300 bg-white text-slate-500",
  },
  manual: {
    label: "Outside Octelium",
    className: "border-blue-200 bg-blue-50 text-blue-700",
    icon: <Hand size={12} strokeWidth={2.4} />,
    dot: "border-blue-200 bg-blue-50 text-blue-700",
  },
};

const GUIDES: Record<StoreKind, (ctx: GuideContext) => GuideDefinition> = {
  kubernetes: getKubernetesGuide,
  hashicorpVault: getVaultGuide,
  awsKeyManagementService: getAWSGuide,
  googleCloudKeyManagementService: getGCPGuide,
  azureKeyVault: getAzureGuide,
};

const StepCard = (props: {
  step: GuideStep;
  index: number;
  isLast: boolean;
}) => {
  const { step } = props;
  const meta = STATUS_META[step.status];

  return (
    <li
      id={`secretstore-guide-${step.id}`}
      className="relative flex scroll-mt-4 gap-3 pb-6 last:pb-0"
    >
      {!props.isLast && (
        <span
          aria-hidden="true"
          className={twMerge(
            "absolute bottom-0 left-[15px] top-9 w-px",
            step.status === "done" ? "bg-emerald-200" : "bg-slate-200",
          )}
        />
      )}
      <span
        aria-hidden="true"
        className={twMerge(
          "relative z-10 flex h-8 w-8 shrink-0 items-center justify-center rounded-full border text-xs font-bold",
          meta.dot,
        )}
      >
        {step.status === "done" ? meta.icon : props.index + 1}
      </span>

      <section className="flex min-w-0 flex-1 flex-col gap-3 rounded-xl border border-slate-200 bg-white px-4 py-3.5 shadow-card">
        <header className="flex flex-wrap items-start justify-between gap-2">
          <div className="min-w-0">
            <h3 className="text-sm font-semibold text-slate-900">
              <span className="sr-only">Step {props.index + 1}: </span>
              {step.title}
              {step.optional && (
                <span className="ml-2 align-middle text-micro font-normal text-slate-400">
                  Optional
                </span>
              )}
            </h3>
            <p className="mt-0.5 text-xs font-normal leading-5 text-slate-500">
              {step.summary}
            </p>
          </div>
          <span
            className={twMerge(
              "inline-flex shrink-0 items-center gap-1 rounded-full border px-2 py-0.5 text-micro font-semibold",
              meta.className,
            )}
          >
            {meta.icon}
            {step.statusLabel ?? meta.label}
          </span>
        </header>
        <div className="flex min-w-0 flex-col gap-3">{step.body}</div>
      </section>
    </li>
  );
};

const Progress = (props: { steps: GuideStep[] }) => {
  const tracked = props.steps.filter((step) => step.status !== "manual");
  const done = tracked.filter((step) => step.status === "done").length;
  const attention = tracked.filter((step) => step.status === "attention").length;
  const share = tracked.length === 0 ? 0 : (done / tracked.length) * 100;

  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <div className="flex items-baseline justify-between gap-2">
        <span className="text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
          Verified by the Cluster
        </span>
        <span className="text-xs font-semibold tabular-nums text-slate-700">
          {done} of {tracked.length}
        </span>
      </div>
      <div
        role="progressbar"
        aria-valuemin={0}
        aria-valuemax={tracked.length}
        aria-valuenow={done}
        aria-label="Setup progress"
        className="h-1.5 w-full overflow-hidden rounded-full bg-slate-100"
      >
        <span
          className="block h-full rounded-full bg-emerald-500 transition-[width] duration-500"
          style={{ width: `${share}%` }}
        />
      </div>
      {attention > 0 && (
        <span className="text-micro font-semibold text-amber-700">
          {attention} step{attention === 1 ? " needs" : "s need"} attention
        </span>
      )}
    </div>
  );
};

const Toc = (props: { steps: GuideStep[] }) => (
  <nav aria-label="Guide steps" className="flex flex-col gap-0.5">
    <span className="mb-1 px-2 text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
      Steps
    </span>
    {props.steps.map((step, index) => {
      const meta = STATUS_META[step.status];
      return (
        <a
          key={step.id}
          href={`#secretstore-guide-${step.id}`}
          onClick={(event) => {
            event.preventDefault();
            document
              .getElementById(`secretstore-guide-${step.id}`)
              ?.scrollIntoView({ behavior: "smooth", block: "start" });
          }}
          className="group flex items-center gap-2 rounded-md px-2 py-1.5 text-xs font-normal text-slate-600 outline-none transition-colors duration-150 hover:bg-slate-50 hover:text-slate-900 focus-visible:ring-2 focus-visible:ring-slate-400"
        >
          <span
            aria-hidden="true"
            className={twMerge(
              "flex h-4 w-4 shrink-0 items-center justify-center rounded-full border text-[9px] font-bold",
              meta.dot,
            )}
          >
            {step.status === "done" ? (
              <Check size={9} strokeWidth={3.5} />
            ) : (
              index + 1
            )}
          </span>
          <span className="min-w-0 truncate">{step.title}</span>
        </a>
      );
    })}
  </nav>
);

const BackendSwitcher = (props: {
  value: StoreKind;
  current?: StoreKind;
  onChange: (kind: StoreKind) => void;
}) => (
  <div className="flex min-w-0 flex-col gap-2">
    <span
      id="secretstore-guide-backend"
      className="text-micro font-semibold uppercase tracking-[0.06em] text-slate-500"
    >
      Show the guide for
    </span>
    <div
      role="radiogroup"
      aria-labelledby="secretstore-guide-backend"
      className="grid grid-cols-2 gap-1.5 @xl:grid-cols-3 @4xl:grid-cols-5"
    >
      {BACKENDS.map((backend) => {
        const active = backend.kind === props.value;
        return (
          <button
            key={backend.kind}
            type="button"
            role="radio"
            aria-checked={active}
            onClick={() => props.onChange(backend.kind)}
            className={twMerge(
              "flex min-w-0 cursor-pointer items-center gap-2 rounded-lg border px-2.5 py-2 text-left outline-none transition-[border-color,box-shadow,background-color] duration-150 focus-visible:ring-2 focus-visible:ring-slate-400",
              active
                ? "border-slate-800 bg-white shadow-sm ring-1 ring-slate-800"
                : "border-slate-200 bg-white hover:border-slate-300",
            )}
          >
            <BackendMark kind={backend.kind} size={18} />
            <span className="flex min-w-0 flex-col">
              <span className="truncate text-xs font-semibold text-slate-900">
                {backend.label}
              </span>
              {backend.kind === props.current && (
                <span className="text-micro font-semibold text-emerald-700">
                  Current
                </span>
              )}
            </span>
          </button>
        );
      })}
    </div>
  </div>
);

const SecretStoreGuide = (props: { item: EnterpriseP.SecretStore }) => {
  const current = getStoreKind(props.item);
  const [selection, setSelection] = React.useState<{
    current?: StoreKind;
    kind: StoreKind;
  }>({ current, kind: current ?? "kubernetes" });
  const kind =
    selection.current === current ? selection.kind : (current ?? "kubernetes");
  const setKind = (next: StoreKind) => setSelection({ current, kind: next });

  const presentation = getSecretStorePresentation(props.item);
  const ctx: GuideContext = {
    item: props.item,
    kind,
    current,
    isCurrent: kind === current,
    type: kind === current ? props.item.spec?.type : undefined,
    health: presentation.health,
    presentation,
    select: (next) => {
      setKind(next);
      document
        .getElementById("secretstore-guide")
        ?.scrollIntoView({ behavior: "smooth", block: "start" });
    },
  };
  const guide = GUIDES[kind](ctx);

  return (
    <div
      id="secretstore-guide"
      className="@container flex scroll-mt-4 flex-col gap-5 bg-slate-50/40 px-3 py-4 sm:px-4"
    >
      <section className="overflow-hidden rounded-xl border border-slate-200 bg-white shadow-card">
        <div className="border-b border-slate-100 px-4 py-3.5">
          <BackendSwitcher value={kind} current={current} onChange={setKind} />
        </div>
        <div className="flex flex-col gap-4 px-4 py-4 @3xl:flex-row @3xl:items-start @3xl:justify-between">
          <div className="flex min-w-0 items-start gap-3">
            <BackendTile kind={kind} size="lg" />
            <div className="min-w-0">
              <h2 className="text-base font-bold text-slate-900">
                {guide.title}
              </h2>
              <div className="mt-1 max-w-2xl text-body leading-6 text-slate-600">
                {guide.intro}
              </div>
              <div className="mt-2.5 flex flex-wrap gap-1.5">
                <span className="inline-flex items-center gap-1 rounded-full border border-slate-200 bg-slate-50 px-2 py-0.5 text-micro font-semibold text-slate-600">
                  <Clock3 size={11} strokeWidth={2.4} />
                  {guide.duration}
                </span>
                {guide.requirements.map((requirement) => (
                  <span
                    key={requirement}
                    className="inline-flex items-center gap-1 rounded-full border border-slate-200 bg-slate-50 px-2 py-0.5 text-micro font-semibold text-slate-600"
                  >
                    <BookOpen size={11} strokeWidth={2.4} />
                    {requirement}
                  </span>
                ))}
              </div>
            </div>
          </div>
          <div className="w-full shrink-0 @3xl:w-64">
            <Progress steps={guide.steps} />
          </div>
        </div>
        <div className="border-t border-slate-100 bg-slate-50/60 px-4 py-4">
          <span className="mb-2.5 block text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
            How it works
          </span>
          <FlowDiagram nodes={guide.flow} />
        </div>
      </section>

      <div className="grid grid-cols-1 gap-5 @5xl:grid-cols-[12rem_minmax(0,1fr)]">
        <aside className="hidden @5xl:block">
          <div className="sticky top-2 rounded-xl border border-slate-200 bg-white p-2 shadow-card">
            <Toc steps={guide.steps} />
          </div>
        </aside>
        <ol className="flex min-w-0 list-none flex-col">
          {guide.steps.map((step, index) => (
            <StepCard
              key={`${kind}-${step.id}`}
              step={step}
              index={index}
              isLast={index === guide.steps.length - 1}
            />
          ))}
        </ol>
      </div>

      {guide.faq.length > 0 && (
        <section className="flex flex-col gap-2.5">
          <div className="flex items-center gap-2">
            <LifeBuoy size={15} strokeWidth={2.2} className="text-slate-500" />
            <h3 className="text-sm font-semibold text-slate-900">
              Troubleshooting and limits
            </h3>
          </div>
          <Faq items={guide.faq} />
        </section>
      )}

      <p className="flex items-center gap-1.5 text-micro font-normal text-slate-500">
        <MinusCircle size={11} strokeWidth={2.4} />
        Steps marked “Outside Octelium” happen in{" "}
        {kind === "kubernetes" ? "Kubernetes" : "the provider"} and cannot be
        verified by the Cluster.
      </p>
    </div>
  );
};

export default SecretStoreGuide;
