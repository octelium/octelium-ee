import * as RiskP from "@/apis/riskv1/riskv1";
import { ListResponseMeta, ObjectReference } from "@/apis/metav1/metav1";
import { CommonListOptions_OrderBy_Mode } from "@/apis/visibilityv1/meta/vmetav1";
import {
  ListDetectionOptions,
  ListEntityRiskOptions,
  ListEntityRiskOptions_OrderBy,
  ListEntityRiskOptions_OrderBy_Type,
} from "@/apis/visibilityv1/risk/vriskv1";
import EmptyState from "@/components/EmptyState";
import Meta from "@/components/Meta";
import { ActionConfirmModal } from "@/components/ResourceLayout/overview";
import { hasRef } from "@/components/ResourceLayout/overviewItems";
import { CompositionBar } from "@/components/ResourceInventory/InventoryTable";
import RpcError from "@/components/RpcError";
import { twMerge } from "@/lib/utils";
import TimeAgo from "@/components/TimeAgo";
import {
  Button,
  Pagination,
  SegmentedControl,
  Select,
  Tooltip,
} from "@mantine/core";
import {
  ArrowDownWideNarrow,
  CircleX,
  Gauge,
  Siren,
  UserRoundX,
  X,
} from "lucide-react";
import * as React from "react";
import { Link, useSearchParams } from "react-router";
import { ReasonField, reasonBlocked } from "../actions";
import {
  Chip,
  DetectionState,
  getHiddenMode,
  LEVEL_META,
  plural,
  refValue,
  RISK_LEVELS,
  RiskLevel,
  riskLevelSegments,
  RULE_MODES,
  ScoreBadge,
  TriageStatus,
  VERDICT_META,
  VERDICTS,
  withKind,
} from "../common";
import { CreateDetectionModal } from "../Detection/CreateModal";
import { MAX_TRIAGE, useTriageDetections } from "../Detection/TriageModal";
import { RadioCards } from "../edit";
import {
  useClusterConfig,
  useDetections,
  useEntityRisks,
  useEntityRiskSummary,
} from "../queries";
import { SearchInput } from "../SearchInput";

const PAGE_SIZE = 25;
const MAX_ROW_CONTRIBUTIONS = 3;
const EntityKind = RiskP.EntityRisk_Kind;

export const entityRef = (entity: RiskP.EntityRisk) =>
  withKind(entity.entityRef, "core/v1", entity.entityRef?.kind || "User");

type Target = NonNullable<RiskP.EntityRisk["entityRef"]>;

const CloseContributionsModal = (props: {
  entity: RiskP.EntityRisk;
  onClose: () => void;
}) => {
  const ref = entityRef(props.entity);
  const query = useDetections(
    ListDetectionOptions.create({
      entityRef: ref,
      modes: RULE_MODES,
      states: [DetectionState.ACTIVE],
      common: { itemsPerPage: MAX_TRIAGE },
    }),
  );
  const [verdict, setVerdict] =
    React.useState<RiskP.Detection_Status_Triage_Verdict>();
  const [reason, setReason] = React.useState("");
  const mutation = useTriageDetections(props.onClose);
  const items = query.data?.items ?? [];
  const totalCount = query.data?.listResponseMeta?.totalCount ?? items.length;

  return (
    <ActionConfirmModal
      opened
      onClose={props.onClose}
      icon={CircleX}
      title="Close the contributing Detections"
      subtitle={ref?.name}
      confirmLabel={
        items.length ? `Close ${plural(items.length, "Detection")}` : "Close"
      }
      loading={mutation.isPending}
      disabled={
        mutation.isPending ||
        items.length === 0 ||
        !verdict ||
        reasonBlocked(reason, true)
      }
      onConfirm={() =>
        mutation.mutate({
          items,
          change: { status: TriageStatus.CLOSED, verdict, reason },
        })
      }
    >
      {query.isError && <RpcError error={query.error} />}
      <p className="text-xs leading-5 text-slate-600">
        {query.isLoading
          ? "Loading the active Detections."
          : `Closes the ${plural(items.length, "active Detection")} that raise the risk of ${ref?.name}. They no longer raise any risk and their pending Response Actions are cancelled.`}
        {totalCount > items.length &&
          ` Only the first ${items.length} of ${totalCount.toLocaleString()} are closed at once.`}
      </p>
      <div className="@container">
        <RadioCards
          label="Verdict"
          className="@lg:grid-cols-2"
          value={verdict}
          options={VERDICTS.map((value) => ({
            value,
            label: VERDICT_META[value].label,
            tone: VERDICT_META[value].tone,
            description: VERDICT_META[value].description,
          }))}
          onChange={setVerdict}
        />
      </div>
      <ReasonField
        required
        value={reason}
        placeholder="Password reset and Sessions revoked."
        onChange={setReason}
      />
    </ActionConfirmModal>
  );
};

const getContributionText = (item: RiskP.EntityRisk_Contribution, index: number) => {
  const adds =
    index === 0
      ? "the highest score"
      : item.points
        ? `adds ${item.points} as another behavior`
        : "adds nothing";
  return [`Score ${item.score}, ${adds}`, item.behavior && `Behavior: ${item.behavior}`]
    .filter(Boolean)
    .join("\n");
};

const EntityTable = (props: {
  items: RiskP.EntityRisk[];
  onCreate: (entity: RiskP.EntityRisk) => void;
  onClose: (entity: RiskP.EntityRisk) => void;
}) => (
  <div className="relative min-w-0 overflow-x-auto rounded-xl border border-slate-200 bg-white shadow-card">
    <table className="w-full min-w-[760px] text-left text-xs">
      <thead className="border-b border-slate-200 bg-slate-50/70 text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
        <tr>
          <th className="px-3 py-2 font-semibold">Entity</th>
          <th className="px-3 py-2 font-semibold">Score</th>
          <th className="px-3 py-2 font-semibold">From Detections</th>
          <th className="px-3 py-2 font-semibold">Score until</th>
          <th className="px-3 py-2 font-semibold">Expires</th>
          <th className="px-3 py-2 font-semibold">
            <span className="sr-only">Actions</span>
          </th>
        </tr>
      </thead>
      <tbody className="divide-y divide-slate-100">
        {props.items.map((entity) => {
          const ref = entityRef(entity);
          const isSession = ref?.kind === "Session";
          const more =
            entity.contributionCount -
            Math.min(MAX_ROW_CONTRIBUTIONS, entity.contributions.length);
          const morePoints = entity.contributions
            .slice(MAX_ROW_CONTRIBUTIONS)
            .reduce((total, item) => total + item.points, 0);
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
                <ScoreBadge score={entity.score} />
              </td>
              <td className="px-3 py-2">
                <span className="flex flex-col items-start gap-0.5 text-micro text-slate-600">
                  {entity.contributions.slice(0, MAX_ROW_CONTRIBUTIONS).map((item, index) => {
                    const mode = getHiddenMode(item.mode);
                    return (
                      <Link
                        key={item.detectionRef?.uid}
                        title={getContributionText(item, index)}
                        to={`/risk/detections/${item.detectionRef?.name}`}
                        className="flex max-w-56 items-center gap-1.5 underline-offset-2 hover:underline"
                      >
                        <span
                          className={twMerge(
                            "w-6 shrink-0 text-right font-mono tabular-nums",
                            item.points ? "text-slate-700" : "text-slate-400",
                          )}
                        >
                          {index === 0 ? item.points : `+${item.points}`}
                        </span>
                        <span className="truncate">
                          {item.detectionRuleRef?.name || item.detectionRef?.name}
                        </span>
                        {mode && <Chip tone={mode.tone}>{mode.label}</Chip>}
                      </Link>
                    );
                  })}
                  {more > 0 && ref?.name && (
                    <Link
                      to={`/risk/detections?triage=all&mode=all&states[]=ACTIVE&entityRef.kind=${ref.kind}&entityRef.name=${encodeURIComponent(ref.name)}`}
                      className="font-semibold text-slate-700 underline-offset-2 hover:underline"
                    >
                      {morePoints > 0 && `+${morePoints} from more. `}
                      View all {plural(entity.contributionCount, "Detection")}
                    </Link>
                  )}
                </span>
              </td>
              <td className="whitespace-nowrap px-3 py-2 text-slate-600">
                {entity.scoreExpiresAt ? <TimeAgo rfc3339={entity.scoreExpiresAt} /> : "Closed"}
              </td>
              <td className="whitespace-nowrap px-3 py-2 text-slate-600">
                {entity.expiresAt ? <TimeAgo rfc3339={entity.expiresAt} /> : "When closed"}
              </td>
              <td className="px-3 py-2">
                <span className="flex justify-end gap-1">
                  <Button
                    size="compact-xs"
                    variant="default"
                    aria-label={`Create a Detection for ${ref?.name}`}
                    onClick={() => props.onCreate(entity)}
                  >
                    Create Detection
                  </Button>
                  {entity.contributionCount > 0 && (
                    <Tooltip label="Close all the contributing Detections" withArrow>
                      <Button
                        size="compact-xs"
                        variant="subtle"
                        color="gray"
                        aria-label={`Close the Detections of ${ref?.name}`}
                        onClick={() => props.onClose(entity)}
                      >
                        <CircleX size={12} />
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

const ENTITY_SORTS = [
  { value: "", label: "Highest score" },
  { value: "detections", label: "Most Detections" },
  { value: "ending", label: "Next to change" },
];

const getOrderBy = (value: string) => {
  switch (value) {
    case "detections":
      return ListEntityRiskOptions_OrderBy.create({
        type: ListEntityRiskOptions_OrderBy_Type.CONTRIBUTION_COUNT,
        mode: CommonListOptions_OrderBy_Mode.DESC,
      });
    case "ending":
      return ListEntityRiskOptions_OrderBy.create({
        type: ListEntityRiskOptions_OrderBy_Type.SCORE_EXPIRES_AT,
        mode: CommonListOptions_OrderBy_Mode.ASC,
      });
    default:
      return undefined;
  }
};

const parseKind = (value: string | null) =>
  value === "USER" ? EntityKind.USER : value === "SESSION" ? EntityKind.SESSION : EntityKind.KIND_UNSET;

const parseLevel = (value: string | null) =>
  RISK_LEVELS.find((level) => RiskLevel[level] === value) ?? RiskLevel.LEVEL_UNSET;

export default () => {
  const [searchParams, setSearchParams] = useSearchParams();
  const entityKind = parseKind(searchParams.get("kind"));
  const minLevel = parseLevel(searchParams.get("minLevel"));
  const page = Math.max(0, Number(searchParams.get("page") ?? 0) || 0);
  const [createTarget, setCreateTarget] = React.useState<Target>();
  const [picking, setPicking] = React.useState(false);
  const [closing, setClosing] = React.useState<RiskP.EntityRisk>();

  const search = searchParams.get("query") ?? "";
  const ruleName = searchParams.get("detectionRuleRef.name") ?? "";
  const sort =
    ENTITY_SORTS.find((item) => item.value === searchParams.get("sort"))
      ?.value ?? "";
  const query = useEntityRisks(
    ListEntityRiskOptions.create({
      kind: entityKind,
      minLevel,
      detectionRuleRef: ruleName
        ? ObjectReference.create({ name: ruleName })
        : undefined,
      common: { page, itemsPerPage: PAGE_SIZE, query: search.trim() },
      orderBy: getOrderBy(sort),
    }),
  );
  const summary = useEntityRiskSummary();
  const config = useClusterConfig();
  const isHighestOnly = !!config.data?.response.spec?.scoring?.isHighestOnly;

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
  const isFiltered = !!(entityKind || minLevel || search || ruleName);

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
              The risk score is the highest score of the active Detections
              that raise it
              {!isHighestOnly &&
                ", plus 15% of the highest score of every other behavior, up to 25 more"}
              . It decreases on its own as their scores decay and they expire,
              and at once when they are closed. A confirmed threat keeps its
              full score until it is closed.
            </p>
          </div>
          <Button
            size="compact-sm"
            color="ink"
            leftSection={<Siren size={13} />}
            onClick={() => setPicking(true)}
          >
            Create a Detection
          </Button>
        </div>
        {!!summary.data?.totalNumber && (
          <div className="flex flex-col gap-2 border-b border-slate-100 px-4 py-3 sm:px-5">
            <span className="text-xs text-slate-600">
              {plural(summary.data.totalUser, "User")} and{" "}
              {plural(summary.data.totalSession, "Session")} at risk from{" "}
              {plural(summary.data.totalDetection, "active Detection")} · highest
              score {summary.data.maxScore}
            </span>
            <CompositionBar
              segments={riskLevelSegments(summary.data)}
              total={summary.data.totalNumber}
            />
          </div>
        )}
        <div className="flex flex-wrap items-center gap-2 px-4 py-3 sm:px-5">
          <SearchInput
            label="Search the entities"
            placeholder="User or Session"
            value={search}
            onChange={(value) => setParam("query", value || undefined)}
          />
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
              label: `${LEVEL_META[level].label} or higher`,
            }))}
            value={minLevel ? RiskLevel[minLevel] : null}
            onChange={(value) => setParam("minLevel", value ?? undefined)}
          />
          <Select
            size="xs"
            className="w-44"
            aria-label="Sort by"
            leftSection={<ArrowDownWideNarrow size={13} />}
            allowDeselect={false}
            data={ENTITY_SORTS}
            value={sort}
            onChange={(value) => setParam("sort", value || undefined)}
          />
          {ruleName && (
            <Button
              size="compact-xs"
              variant="default"
              aria-label="Remove the Detection Rule filter"
              rightSection={<X size={11} />}
              onClick={() => setParam("detectionRuleRef.name")}
            >
              Detection Rule: {ruleName}
            </Button>
          )}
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
        <EmptyState
          title={
            isFiltered
              ? "No User or Session matches the filters"
              : "No User or Session is at risk"
          }
        />
      )}
      {query.data && query.data.items.length > 0 && (
        <EntityTable
          items={query.data.items}
          onCreate={(entity) => setCreateTarget(entityRef(entity))}
          onClose={setClosing}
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

      {createTarget && (
        <CreateDetectionModal
          target={createTarget}
          onClose={() => setCreateTarget(undefined)}
        />
      )}
      {picking && <CreateDetectionModal onClose={() => setPicking(false)} />}
      {closing && (
        <CloseContributionsModal entity={closing} onClose={() => setClosing(undefined)} />
      )}
    </div>
  );
};
