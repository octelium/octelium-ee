import * as RiskP from "@/apis/riskv1/riskv1";
import { ListResponseMeta } from "@/apis/metav1/metav1";
import DurationPicker from "@/components/DurationPicker";
import EmptyState from "@/components/EmptyState";
import Meta from "@/components/Meta";
import { ActionConfirmModal } from "@/components/ResourceLayout/overview";
import { hasRef } from "@/components/ResourceLayout/overviewItems";
import SelectResource from "@/components/ResourceLayout/SelectResource";
import RpcError from "@/components/RpcError";
import TimeAgo from "@/components/TimeAgo";
import { onError } from "@/utils";
import { getClientRisk } from "@/utils/client";
import { Button, Pagination, SegmentedControl, Select, Tooltip } from "@mantine/core";
import { RpcError as RpcErrorType } from "@protobuf-ts/runtime-rpc";
import { useMutation } from "@tanstack/react-query";
import { Eraser, Gauge, SlidersHorizontal, UserRoundX } from "lucide-react";
import * as React from "react";
import { Link, useSearchParams } from "react-router";
import { notifyDone, ReasonField, reasonBlocked } from "../actions";
import {
  coreRef,
  refValue,
  RISK_LEVELS,
  RiskLevel,
  SEVERITY_META,
  SeverityBadge,
  withKind,
} from "../common";
import { IssuesBox, SeverityPicker } from "../edit";
import { invalidateRisk, useEntityRisk, useEntityRisks } from "../queries";
import {
  DEFAULT_OVERRIDE_DURATION,
  durationRangeIssue,
  MAX_OVERRIDE_DURATION,
} from "../ResponsePolicy/rules";

const PAGE_SIZE = 25;
const EntityKind = RiskP.EntityRisk_Kind;

export const entityRef = (entity: RiskP.EntityRisk) =>
  withKind(entity.entityRef, "core/v1", entity.entityRef?.kind || "User");

type OverrideTarget = { ref: RiskP.EntityRisk["entityRef"]; current?: RiskP.EntityRisk };

export const SetRiskModal = (props: {
  target?: OverrideTarget;
  pickTarget?: boolean;
  onClose: () => void;
}) => {
  const [kind, setKind] = React.useState<"User" | "Session">("User");
  const [name, setName] = React.useState<string>();
  const [level, setLevel] = React.useState<number | undefined>(
    props.target?.current?.override?.level,
  );
  const [duration, setDuration] = React.useState<RiskP.SetRiskOverrideRequest["duration"]>();
  const [reason, setReason] = React.useState("");
  const ref = props.pickTarget ? coreRef(kind, name) : props.target?.ref;
  const entity = useEntityRisk(ref);
  const override = entity.data?.override;
  const durationIssue = durationRangeIssue("duration", duration, 60, MAX_OVERRIDE_DURATION);

  const mutation = useMutation({
    mutationFn: async () =>
      (
        await getClientRisk().setRiskOverride(
          RiskP.SetRiskOverrideRequest.create({
            entityRef: ref,
            level,
            duration,
            reason: reason.trim(),
            resourceVersion: override?.resourceVersion,
          }),
        )
      ).response,
    onSuccess: () => {
      invalidateRisk();
      notifyDone("Risk level set");
      props.onClose();
    },
    onError: (err) => {
      onError(err as RpcErrorType);
      invalidateRisk();
    },
  });

  return (
    <ActionConfirmModal
      opened
      onClose={props.onClose}
      icon={SlidersHorizontal}
      title="Set the risk level"
      subtitle={props.pickTarget ? undefined : ref?.name}
      confirmLabel="Set risk level"
      loading={mutation.isPending}
      disabled={
        !hasRef(ref) ||
        !entity.data ||
        entity.isFetching ||
        !level ||
        !!durationIssue ||
        reasonBlocked(reason, true)
      }
      onConfirm={() => mutation.mutate()}
    >
      <p className="text-xs leading-5 text-slate-600">
        A manual level replaces the level computed from the Detections until it
        expires or is cleared. It can lower the risk as well as raise it.
      </p>
      {props.pickTarget && (
        <div className="flex flex-col gap-2">
          <SegmentedControl
            className="w-fit"
            size="xs"
            aria-label="Entity kind"
            value={kind}
            data={[
              { value: "User", label: "User" },
              { value: "Session", label: "Session" },
            ]}
            onChange={(value) => {
              setKind(value as "User" | "Session");
              setName(undefined);
            }}
          />
          <SelectResource
            key={kind}
            api="core"
            kind={kind}
            label={kind}
            required
            defaultValue={name}
            onChange={(resource) => setName(resource?.metadata?.name)}
          />
        </div>
      )}
      {entity.isError && <RpcError error={entity.error} />}
      {override && (
        <p className="text-xs leading-5 text-slate-600">
          It replaces the current manual level{" "}
          <SeverityBadge severity={override.level} />
          {override.userRef?.name && `, set by ${override.userRef.name}`}
          {override.reason && `: ${override.reason}`}
        </p>
      )}
      <div className="@container flex flex-col gap-1.5">
        <span className="text-xs font-semibold text-slate-800">Level</span>
        <SeverityPicker label="Level" hideDescriptions value={level} onChange={setLevel} />
      </div>
      <DurationPicker
        title="For"
        description="Between 1 minute and 7 days."
        placeholder={`Default: ${DEFAULT_OVERRIDE_DURATION / 3600} hours`}
        value={duration}
        onChange={setDuration}
      />
      {durationIssue && <IssuesBox title="Fix the duration" issues={[durationIssue]} />}
      <ReasonField
        required
        value={reason}
        placeholder="Confirmed phishing victim: keep restricted until the password reset."
        onChange={setReason}
      />
    </ActionConfirmModal>
  );
};

const ClearRiskModal = (props: { entity: RiskP.EntityRisk; onClose: () => void }) => {
  const mutation = useMutation({
    mutationFn: async () =>
      (
        await getClientRisk().clearRiskOverride(
          RiskP.ClearRiskOverrideRequest.create({
            entityRef: props.entity.entityRef,
            resourceVersion: props.entity.override?.resourceVersion,
          }),
        )
      ).response,
    onSuccess: () => {
      invalidateRisk();
      notifyDone("Manual risk level cleared");
      props.onClose();
    },
    onError: (err) => {
      onError(err as RpcErrorType);
      invalidateRisk();
      if ((err as RpcErrorType).code === "FAILED_PRECONDITION") props.onClose();
    },
  });

  return (
    <ActionConfirmModal
      opened
      onClose={props.onClose}
      icon={Eraser}
      title="Clear the manual risk level"
      subtitle={props.entity.entityRef?.name}
      confirmLabel="Clear"
      loading={mutation.isPending}
      onConfirm={() => mutation.mutate()}
    >
      <p className="text-xs leading-5 text-slate-600">
        The level goes back to the one computed from the Detections:{" "}
        <SeverityBadge severity={props.entity.computedLevel} emptyLabel="None" />.
      </p>
    </ActionConfirmModal>
  );
};

const EntityTable = (props: {
  items: RiskP.EntityRisk[];
  onSet: (entity: RiskP.EntityRisk) => void;
  onClear: (entity: RiskP.EntityRisk) => void;
}) => (
  <div className="relative min-w-0 overflow-x-auto rounded-xl border border-slate-200 bg-white shadow-card">
    <table className="w-full min-w-[760px] text-left text-xs">
      <thead className="border-b border-slate-200 bg-slate-50/70 text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
        <tr>
          <th className="px-3 py-2 font-semibold">Entity</th>
          <th className="px-3 py-2 font-semibold">Risk</th>
          <th className="px-3 py-2 font-semibold">From Detections</th>
          <th className="px-3 py-2 font-semibold">Manual level</th>
          <th className="px-3 py-2 font-semibold">Until</th>
          <th className="px-3 py-2 font-semibold">
            <span className="sr-only">Actions</span>
          </th>
        </tr>
      </thead>
      <tbody className="divide-y divide-slate-100">
        {props.items.map((entity) => {
          const ref = entityRef(entity);
          const isSession = ref?.kind === "Session";
          return (
            <tr key={`${ref?.kind}/${ref?.uid || ref?.name}`} className="align-top">
              <td className="max-w-64 px-3 py-2">
                <span className="flex flex-col gap-0.5">
                  {refValue(ref)}
                  {isSession && hasRef(entity.userRef) && (
                    <span className="truncate text-micro text-slate-500">
                      User {entity.userRef.name}
                    </span>
                  )}
                </span>
              </td>
              <td className="px-3 py-2">
                <SeverityBadge severity={entity.level} />
              </td>
              <td className="px-3 py-2">
                <span className="flex flex-col items-start gap-1">
                  <SeverityBadge severity={entity.computedLevel} emptyLabel="None" />
                  {entity.contributions.length > 0 && (
                    <span className="text-micro text-slate-500">
                      {entity.contributions.slice(0, 3).map((item) => (
                        <Link
                          key={item.detectionRef?.uid}
                          to={`/risk/detections/${item.detectionRef?.name}`}
                          className="block max-w-48 truncate underline-offset-2 hover:underline"
                        >
                          {item.detectionRuleRef?.name || item.detectionRef?.name}
                        </Link>
                      ))}
                      {entity.contributions.length > 3 &&
                        `and ${entity.contributions.length - 3} more`}
                    </span>
                  )}
                </span>
              </td>
              <td className="max-w-64 px-3 py-2">
                {entity.override ? (
                  <span className="flex flex-col items-start gap-1">
                    <SeverityBadge severity={entity.override.level} />
                    {entity.override.reason && (
                      <span className="line-clamp-2 text-micro text-slate-500" title={entity.override.reason}>
                        {entity.override.reason}
                      </span>
                    )}
                  </span>
                ) : (
                  <span className="text-slate-400">—</span>
                )}
              </td>
              <td className="whitespace-nowrap px-3 py-2 text-slate-600">
                {entity.override?.expiresAt ? (
                  <TimeAgo rfc3339={entity.override.expiresAt} />
                ) : entity.expiresAt ? (
                  <TimeAgo rfc3339={entity.expiresAt} />
                ) : (
                  "—"
                )}
              </td>
              <td className="px-3 py-2">
                <span className="flex justify-end gap-1">
                  <Button size="compact-xs" variant="default" onClick={() => props.onSet(entity)}>
                    Set level
                  </Button>
                  {entity.override && (
                    <Tooltip label="Clear the manual level" withArrow>
                      <Button
                        size="compact-xs"
                        variant="subtle"
                        color="gray"
                        aria-label={`Clear the manual level of ${ref?.name}`}
                        onClick={() => props.onClear(entity)}
                      >
                        <Eraser size={12} />
                      </Button>
                    </Tooltip>
                  )}
                </span>
              </td>
            </tr>
          );
        })}
      </tbody>
    </table>
  </div>
);

const parseKind = (value: string | null) =>
  value === "USER" ? EntityKind.USER : value === "SESSION" ? EntityKind.SESSION : EntityKind.KIND_UNSET;

const parseLevel = (value: string | null) =>
  RISK_LEVELS.find((level) => RiskLevel[level] === value) ?? RiskLevel.LEVEL_UNSET;

export default () => {
  const [searchParams, setSearchParams] = useSearchParams();
  const entityKind = parseKind(searchParams.get("kind"));
  const minLevel = parseLevel(searchParams.get("minLevel"));
  const page = Math.max(0, Number(searchParams.get("page") ?? 0) || 0);
  const [setTarget, setSetTarget] = React.useState<OverrideTarget>();
  const [picking, setPicking] = React.useState(false);
  const [clearing, setClearing] = React.useState<RiskP.EntityRisk>();

  const query = useEntityRisks(
    RiskP.ListEntityRiskOptions.create({
      kind: entityKind,
      minLevel,
      common: { page, itemsPerPage: PAGE_SIZE },
    }),
  );

  const latestParams = React.useRef(searchParams);
  React.useEffect(() => {
    latestParams.current = searchParams;
  }, [searchParams]);
  const setParam = (key: string, value?: string) => {
    const next = new URLSearchParams(latestParams.current);
    if (value) next.set(key, value);
    else next.delete(key);
    if (key !== "page") next.delete("page");
    latestParams.current = next;
    setSearchParams(next, { replace: true });
  };

  const meta = query.data?.listResponseMeta ?? ListResponseMeta.create();
  const totalPages = Math.max(1, Math.ceil(meta.totalCount / PAGE_SIZE));

  return (
    <div className="mx-auto flex w-full max-w-6xl flex-col gap-4 pb-8">
      <Meta title="Risky entities" />
      <section className="overflow-hidden rounded-xl border border-slate-200 bg-white">
        <div className="flex flex-col gap-3 border-b border-slate-100 bg-slate-50/60 px-4 py-4 sm:flex-row sm:items-start sm:px-5">
          <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl bg-slate-900 text-white shadow-sm">
            <UserRoundX size={18} strokeWidth={2.25} />
          </span>
          <div className="min-w-0 flex-1">
            <h2 className="text-base font-bold tracking-tight text-slate-900">
              Users and Sessions at risk
            </h2>
            <p className="mt-1 max-w-2xl text-xs font-normal leading-relaxed text-slate-500">
              The risk is the highest level of the active Detections that
              contribute to it, unless a manual level is set. It decreases on
              its own as the Detections expire.
            </p>
          </div>
          <Button
            size="compact-sm"
            color="ink"
            leftSection={<SlidersHorizontal size={13} />}
            onClick={() => setPicking(true)}
          >
            Set a risk level
          </Button>
        </div>
        <div className="flex flex-wrap items-center gap-2 px-4 py-3 sm:px-5">
          <SegmentedControl
            size="xs"
            aria-label="Entity kind"
            value={EntityKind[entityKind]}
            data={[
              { value: "KIND_UNSET", label: "All" },
              { value: "USER", label: "Users" },
              { value: "SESSION", label: "Sessions" },
            ]}
            onChange={(value) => setParam("kind", value === "KIND_UNSET" ? undefined : value)}
          />
          <Select
            size="xs"
            className="w-44"
            aria-label="Minimum risk"
            leftSection={<Gauge size={12} />}
            placeholder="Any risk"
            clearable
            data={RISK_LEVELS.map((level) => ({
              value: RiskLevel[level],
              label: `${SEVERITY_META[level].label} or higher`,
            }))}
            value={minLevel ? RiskLevel[minLevel] : null}
            onChange={(value) => setParam("minLevel", value ?? undefined)}
          />
          {query.data && (
            <span className="ml-auto text-xs text-slate-500">
              {meta.totalCount.toLocaleString()} {meta.totalCount === 1 ? "entity" : "entities"}
            </span>
          )}
        </div>
      </section>

      {query.isError && <RpcError error={query.error} />}
      {query.isLoading && <div className="h-40 animate-pulse rounded-xl bg-slate-100" />}
      {query.data && query.data.items.length === 0 && (
        <EmptyState title="No User or Session is at risk" />
      )}
      {query.data && query.data.items.length > 0 && (
        <EntityTable
          items={query.data.items}
          onSet={(entity) => setSetTarget({ ref: entity.entityRef, current: entity })}
          onClear={setClearing}
        />
      )}
      {totalPages > 1 && (
        <Pagination
          className="self-center"
          size="sm"
          total={totalPages}
          value={page + 1}
          onChange={(value) => setParam("page", value > 1 ? `${value - 1}` : undefined)}
        />
      )}

      {setTarget && <SetRiskModal target={setTarget} onClose={() => setSetTarget(undefined)} />}
      {picking && <SetRiskModal pickTarget onClose={() => setPicking(false)} />}
      {clearing && <ClearRiskModal entity={clearing} onClose={() => setClearing(undefined)} />}
    </div>
  );
};
