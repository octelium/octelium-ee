import * as AccessP from "@/apis/accessv1/accessv1";
import { Timestamp } from "@/apis/google/protobuf/timestamp";
import * as MetaP from "@/apis/metav1/metav1";
import {
  Button,
  Collapse,
  SegmentedControl,
  TextInput,
  Textarea,
} from "@mantine/core";
import { useDebouncedValue } from "@mantine/hooks";
import { notifications } from "@mantine/notifications";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import {
  CalendarPlus,
  ChevronDown,
  CircleAlert,
  Layers,
  Send,
  ServerCog,
  ShieldAlert,
  ShieldCheck,
  UserRound,
} from "lucide-react";
import * as React from "react";
import { Link, useNavigate, useSearchParams } from "react-router";
import { twMerge } from "@/lib/utils";

import {
  invalidateRequestViews,
  useCatalogs,
  useInbox,
  useRequestPreview,
  useService,
} from "@/components/Access/hooks";
import UrgencyPicker from "@/components/Access/UrgencyPicker";
import CatalogBrowser from "@/components/Catalog/CatalogBrowser";
import ServiceRow from "@/components/Discovery/ServiceRow";
import DurationInput from "@/components/DurationInput";
import TimestampPicker from "@/components/TimestampPicker";
import UnsavedChangesDialog from "@/components/UnsavedChangesDialog";
import {
  Avatar,
  Badge,
  ConfirmDialog,
  DocumentTitle,
  ErrorState,
  Field,
  IconTile,
  LengthCounter,
  Note,
  PageHeader,
  SectionCard,
  SkeletonRows,
  SummaryRow,
} from "@/ui";
import {
  MAX_JUSTIFICATION_LENGTH,
  MAX_TICKET_LENGTH,
  durationToSeconds,
  formatDuration,
  minAALLabel,
  normalizeDuration,
  shortName,
  textLength,
  tsToMillis,
  urgencyMeta,
} from "@/utils";
import { getUserClient } from "@/utils/client";
import { isNotFoundError } from "@/utils/rpcError";
import { useAppSelector } from "@/utils/hooks";
import { useUnsavedChanges } from "@/utils/hooks/useUnsavedChanges";
import { useNow } from "@/utils/time";

import { AccessLevels, CatalogChoices } from "./AccessChoices";
import CatalogScope from "./CatalogScope";
import RequestPreviewPanel from "./RequestPreviewPanel";
import ServicePicker from "./ServicePicker";
import SubjectPicker from "./SubjectPicker";

type Selection =
  | { kind: "service"; name: string; label: string }
  | { kind: "catalog"; name: string; label: string };

const StepBadge = (props: { index: number }) => (
  <span
    aria-label={`Step ${props.index}`}
    className="flex h-5 w-5 items-center justify-center rounded-full border border-slate-300 text-micro font-semibold text-slate-600"
  >
    {props.index}
  </span>
);

const NewRequest = () => {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const now = useNow();
  const status = useAppSelector((state) => state.settings.status);
  const [searchParams] = useSearchParams();
  const [initialSelection] = React.useState<Selection | undefined>(() => {
    const svcName = searchParams.get("serviceRef.name");
    const catName = searchParams.get("catalogRef.name");
    if (svcName) return { kind: "service", name: svcName, label: svcName };
    if (catName) return { kind: "catalog", name: catName, label: catName };
    return undefined;
  });
  const [extendsName] = React.useState(() => searchParams.get("extends") ?? "");
  const [extendsSubject] = React.useState(() =>
    extendsName ? (searchParams.get("subject") ?? "") : "",
  );
  const [initialSubset] = React.useState(() => {
    const names = searchParams.getAll("serviceRefs.name").filter(Boolean);
    return initialSelection?.kind === "catalog" && names.length
      ? names
      : undefined;
  });
  const initialRequestFor = extendsSubject ? "subject" : "self";
  const [initialLevel] = React.useState(
    () => searchParams.get("accessLevel") ?? "",
  );
  const [accessLevel, setAccessLevel] = React.useState(initialLevel);
  const [ticket, setTicket] = React.useState("");
  const [startAt, setStartAt] = React.useState<Timestamp>();
  const [moreOpen, setMoreOpen] = React.useState(false);
  const [tab, setTab] = React.useState<"service" | "catalog">(
    initialSelection?.kind ?? "service",
  );
  const [catalogChoice, setCatalogChoice] = React.useState("");
  const [scopeChoice, setScopeChoice] = React.useState<
    string[] | null | undefined
  >(initialSubset);
  const [selection, setSelection] = React.useState(initialSelection);
  const [requestFor, setRequestFor] = React.useState<"self" | "subject">(
    initialRequestFor,
  );
  const [subject, setSubject] = React.useState<AccessP.SubjectUser | undefined>(
    () =>
      extendsSubject
        ? AccessP.SubjectUser.create({
            userRef: MetaP.ObjectReference.create({ name: extendsSubject }),
          })
        : undefined,
  );
  const [deadline, setDeadline] = React.useState<Timestamp>();
  const [submitJson, setSubmitJson] = React.useState("");
  const [urgency, setUrgency] = React.useState<AccessP.Request_Spec_Urgency>(
    AccessP.Request_Spec_Urgency.NORMAL,
  );
  const [justification, setJustification] = React.useState("");
  const [durationChoice, setDuration] = React.useState<MetaP.Duration>();

  const discoverySubject =
    requestFor === "subject"
      ? (subject?.userRef?.name ?? "")
      : (status?.user?.metadata?.name ?? "");
  const inboxQry = useInbox();
  const canRequestOnBehalf = !!inboxQry.data?.canRequestOnBehalf;
  const serviceName =
    selection?.kind === "service" ? selection.name : undefined;
  const serviceQry = useService(
    discoverySubject ? serviceName : undefined,
    discoverySubject,
  );
  const service = serviceName ? serviceQry.data : undefined;
  const serviceRef = service?.metadata
    ? MetaP.ObjectReference.create({
        name: service.metadata.name,
        uid: service.metadata.uid,
      })
    : undefined;
  const catalogsQry = useCatalogs(
    discoverySubject,
    !!discoverySubject && (!!serviceRef || selection?.kind === "catalog"),
    serviceRef,
  );
  const catalogs = catalogsQry.data ?? [];
  const implicitCatalog =
    serviceName && catalogs.length === 1 && catalogs[0].allowPartialRequests
      ? catalogs[0]
      : undefined;
  const selectedCatalog =
    selection?.kind === "catalog"
      ? catalogs.find((c) => c.metadata?.name === selection.name)
      : catalogChoice
        ? catalogs.find((c) => c.metadata?.name === catalogChoice)
        : implicitCatalog;
  const subset =
    scopeChoice === null
      ? undefined
      : (scopeChoice ??
        (service && selectedCatalog?.allowPartialRequests
          ? [service.metadata!.name]
          : undefined));
  const catalogName = selectedCatalog?.metadata?.name;

  const selectionLabel =
    selection?.kind === "service"
      ? serviceQry.data?.metadata?.displayName || selection.label
      : selection?.kind === "catalog"
        ? selectedCatalog?.metadata?.displayName || selection.label
        : undefined;

  const levels = selectedCatalog?.accessLevels ?? [];
  const selectedLevel = accessLevel
    ? levels.find((level) => level.name === accessLevel)
    : levels.at(0);
  const defaultDuration = selectedLevel?.defaultDuration
    ? normalizeDuration(selectedLevel.defaultDuration)
    : MetaP.Duration.create({ type: { oneofKind: "hours", hours: 1 } });
  const duration = durationChoice ?? defaultDuration;
  const unsavedChanges = useUnsavedChanges(
    selection?.kind !== initialSelection?.kind ||
      selection?.name !== initialSelection?.name ||
      requestFor !== initialRequestFor ||
      accessLevel !== initialLevel ||
      scopeChoice !== initialSubset ||
      !!catalogChoice ||
      !!deadline ||
      !!startAt ||
      ticket !== "" ||
      urgency !== AccessP.Request_Spec_Urgency.NORMAL ||
      justification !== "" ||
      durationToSeconds(duration) !== durationToSeconds(defaultDuration),
  );

  const resourceQuery =
    serviceName &&
    (!service || serviceQry.isError || service.apiVersion === "user/v1")
      ? serviceQry
      : catalogsQry;
  const selectionError =
    service?.apiVersion === "user/v1"
      ? "Service choices are unavailable while the cluster is being upgraded."
      : selection && resourceQuery.isError
        ? isNotFoundError(resourceQuery.error)
          ? "This resource is unavailable to you."
          : "Could not check the selected resource."
        : selection?.kind === "catalog" &&
            catalogsQry.isSuccess &&
            !selectedCatalog
          ? "This catalog is unavailable for the selected recipient."
          : service && catalogsQry.isSuccess && !catalogs.length
            ? "No catalogs include this service for the selected recipient."
            : undefined;

  const buildSpec = (): AccessP.Request_Spec | undefined => {
    if (!selection || !selectedCatalog || !selectedLevel || !catalogName)
      return undefined;
    const resource = AccessP.Request_Spec_Resource.create({
      type: {
        oneofKind: "catalog",
        catalog: AccessP.Request_Spec_Resource_Catalog.create({
          catalogRef: { name: catalogName, uid: selectedCatalog.metadata?.uid },
          accessLevel: selectedLevel.name,
          serviceRefs: (subset ?? []).map((name) =>
            MetaP.ObjectReference.create({
              name,
              uid: name === serviceRef?.name ? serviceRef.uid : undefined,
            }),
          ),
        }),
      },
    });

    return AccessP.Request_Spec.create({
      urgency,
      justification,
      duration,
      deadline,
      startAt,
      ticket: ticket.trim(),
      resource,
      ...(extendsName
        ? { extendsRef: MetaP.ObjectReference.create({ name: extendsName }) }
        : {}),
      ...(requestFor === "subject" && subject
        ? {
            subject: AccessP.Request_Spec_Subject.create({
              type: {
                oneofKind: "userRef",
                userRef: MetaP.ObjectReference.create({
                  name: subject.userRef?.name,
                }),
              },
            }),
          }
        : {}),
    });
  };

  const resetChoices = () => {
    setCatalogChoice("");
    setAccessLevel("");
    setScopeChoice(undefined);
    setDuration(undefined);
    setSubmitJson("");
  };
  const clearSelection = () => {
    setSelection(undefined);
    resetChoices();
  };

  const selectCatalog = (catalog: AccessP.UserCatalog) => {
    resetChoices();
    if (serviceName) {
      setCatalogChoice(catalog.metadata!.name);
      setScopeChoice(
        catalog.allowPartialRequests ? [service!.metadata!.name] : null,
      );
      return;
    }
    setSelection({
      kind: "catalog",
      name: catalog.metadata!.name,
      label: catalog.metadata!.displayName || catalog.metadata!.name,
    });
  };

  const emptySubset = subset?.length === 0;
  const draftSpec =
    emptySubset ||
    selectionError ||
    resourceQuery.isPending ||
    !discoverySubject
      ? undefined
      : buildSpec();
  const draftJson =
    draftSpec && !(requestFor === "subject" && !subject)
      ? AccessP.Request_Spec.toJsonString(draftSpec)
      : "";
  const [previewJson] = useDebouncedValue(draftJson, 400, { leading: true });
  const previewQry = useRequestPreview(
    draftJson === previewJson ? previewJson : "",
  );
  const preview = draftJson === previewJson ? previewQry.data : undefined;
  const requirements = selectedCatalog?.requirements ?? preview?.requirements;
  const ticketRequired = !!requirements?.ticket?.isRequired;
  const justificationRequired = !!requirements?.justification?.isRequired;
  const minJustification = requirements?.justification?.minLength ?? 0;

  const createMutation = useMutation({
    mutationFn: async () => {
      if (!draftSpec || draftJson !== submitJson)
        throw new Error("Check the updated request before submitting");
      if (requestFor === "subject" && !subject) {
        throw new Error("Select the user who should receive access");
      }

      const req = AccessP.Request.create({
        apiVersion: "access/v1",
        kind: "Request",
        metadata: {},
        spec: draftSpec,
      });

      const { response } =
        requestFor === "subject"
          ? await getUserClient().createRequestForSubject(req)
          : await getUserClient().createRequest(req);
      return response;
    },
    onSuccess: (response) => {
      notifications.show({
        color: "green",
        message: "Access request submitted",
      });
      setSubmitJson("");
      invalidateRequestViews(queryClient);
      unsavedChanges.allowNavigation(() =>
        navigate(`/user/requests/${response.metadata!.name}`),
      );
    },
    onError: (e) => {
      notifications.show({
        color: "red",
        message: e instanceof Error ? e.message : "Failed to submit request",
      });
    },
  });

  const selfName =
    status?.user?.metadata?.displayName || status?.user?.metadata?.name;
  const recipientLabel =
    requestFor === "subject"
      ? subject?.displayName || subject?.userRef?.name
      : selfName || "You";

  const justificationLength = textLength(justification);
  const tooLong = justificationLength > MAX_JUSTIFICATION_LENGTH;
  const ticketTooLong = textLength(ticket) > MAX_TICKET_LENGTH;
  const deadlinePassed = !!deadline && (tsToMillis(deadline) ?? 0) <= now;
  const startPassed = !!startAt && (tsToMillis(startAt) ?? 0) <= now;
  const notRequestable =
    preview?.outcome === AccessP.RequestPreview_Outcome.NOT_REQUESTABLE;
  const maxDuration = preview?.maxDuration ?? selectedLevel?.maxDuration;

  const effective = preview?.effectiveDuration;
  const capped =
    effective && durationToSeconds(effective) < durationToSeconds(duration);

  const getBlocker = () => {
    if (requestFor === "subject" && !subject) return "Choose a recipient";
    if (!selection)
      return tab === "service" ? "Select a service" : "Select a catalog";
    if (resourceQuery.isPending) return "Checking the selected resource…";
    if (selectionError) return selectionError;
    if (!selectedCatalog) return "Choose a catalog to continue";
    if (!selectedLevel) return "Choose an available access level";
    if (emptySubset)
      return "Select at least one service or choose the entire catalog";
    if (tooLong) return "The justification is too long";
    if (ticketTooLong) return "The ticket is too long";
    if (deadlinePassed)
      return "The deadline is in the past. Choose a later time or clear it.";
    if (startPassed)
      return "The start time is in the past. Choose a later time or clear it.";
    if (justificationRequired && !justification.trim())
      return "A justification is required for this access";
    if (minJustification > 0 && justificationLength < minJustification) {
      return `The justification must be at least ${minJustification} characters`;
    }
    if (ticketRequired && !ticket.trim()) {
      return `${requirements?.ticket?.label || "A ticket"} is required for this access`;
    }
    if (previewJson !== draftJson || previewQry.isFetching)
      return "Checking the request…";
    if (previewQry.isError || !preview) return "Could not check the request.";
    if (
      preview.outcome === AccessP.RequestPreview_Outcome.DENIED ||
      preview.outcome === AccessP.RequestPreview_Outcome.NO_MATCH ||
      preview.outcome === AccessP.RequestPreview_Outcome.OUTCOME_UNSET
    )
      return "Choose another access level or catalog before submitting.";
    if (
      notRequestable ||
      preview?.outcome === AccessP.RequestPreview_Outcome.INCOMPLETE
    ) {
      return (
        preview?.problems.at(0)?.message ||
        preview?.message ||
        "This access cannot be requested"
      );
    }
  };
  const blocker = getBlocker();

  return (
    <div className="w-full min-w-0">
      <DocumentTitle title="New Request" />
      <UnsavedChangesDialog guard={unsavedChanges} />
      <PageHeader
        title={extendsName ? "Extend Access" : "New Request"}
        description="Choose who needs access, what they need and for how long."
      />

      {extendsName && (
        <Note
          tone="blue"
          icon={<CalendarPlus size={13} strokeWidth={2.25} />}
          className="mb-4"
        >
          Once approved, this request takes over from{" "}
          <Link
            to={`/user/requests/${extendsName}`}
            className="font-medium underline underline-offset-2"
          >
            the current access
          </Link>{" "}
          without a gap. The current access is kept if it lasts longer.
        </Note>
      )}

      <div className="grid min-w-0 grid-cols-1 items-start gap-4 min-[900px]:grid-cols-[minmax(0,1fr)_340px] xl:grid-cols-[minmax(0,1fr)_390px]">
        <div className="flex min-w-0 flex-col gap-4">
          <SectionCard
            title="Request access for"
            icon={<UserRound size={14} strokeWidth={2.25} />}
            actions={<StepBadge index={1} />}
          >
            <div
              className={twMerge(
                "flex min-w-0 flex-col gap-3",
                requestFor === "self" && "@xl:flex-row @xl:items-center",
              )}
            >
              {(canRequestOnBehalf || extendsSubject) && (
                <SegmentedControl
                  className="shrink-0"
                  aria-label="Request access for"
                  disabled={!!extendsName}
                  value={requestFor}
                  onChange={(value) => {
                    if (value === "self") {
                      setRequestFor("self");
                      setSubject(undefined);
                    } else {
                      setRequestFor("subject");
                    }
                    clearSelection();
                  }}
                  data={[
                    { value: "self", label: "Myself" },
                    {
                      value: "subject",
                      label: "Another user",
                    },
                  ]}
                />
              )}
              <div className="min-w-0 flex-1">
                {requestFor === "self" ? (
                  <div className="flex items-center gap-2.5">
                    <Avatar
                      src={status?.user?.metadata?.picURL}
                      name={selfName}
                      size="sm"
                    />
                    <div className="min-w-0">
                      <p className="truncate text-body font-semibold text-slate-800">
                        {selfName || "Your account"}
                      </p>
                      <p className="truncate text-xs font-normal text-slate-500">
                        {status?.user?.spec?.email ||
                          "The access is granted to you"}
                      </p>
                    </div>
                  </div>
                ) : extendsSubject ? (
                  <div className="flex items-center gap-2.5">
                    <Avatar name={shortName(extendsSubject)} size="sm" />
                    <p className="min-w-0 truncate text-body font-semibold text-slate-800">
                      {shortName(extendsSubject)}
                    </p>
                    <Badge className="ml-auto">Current recipient</Badge>
                  </div>
                ) : (
                  <SubjectPicker
                    value={subject}
                    onChange={(value) => {
                      if (value?.userRef?.name !== subject?.userRef?.name) {
                        clearSelection();
                      }
                      setSubject(value);
                    }}
                  />
                )}
              </div>
            </div>
          </SectionCard>

          <SectionCard
            title="Choose access"
            icon={<ServerCog size={14} strokeWidth={2.25} />}
            actions={
              <>
                {selection && !extendsName && (
                  <Button
                    size="compact-xs"
                    variant="default"
                    aria-label="Change resource"
                    onClick={clearSelection}
                  >
                    Change
                    <span className="hidden sm:inline">&nbsp;resource</span>
                  </Button>
                )}
                <StepBadge index={2} />
              </>
            }
          >
            <div className="flex flex-col gap-3">
              {!selection && (
                <SegmentedControl
                  fullWidth
                  aria-label="Resource type"
                  value={tab}
                  onChange={(value) => {
                    setTab(value as "service" | "catalog");
                    clearSelection();
                  }}
                  data={[
                    { value: "service", label: "Services" },
                    { value: "catalog", label: "Catalogs" },
                  ]}
                />
              )}
              {!discoverySubject ? (
                <Note>
                  Choose a recipient to see the resources available to them.
                </Note>
              ) : selection && resourceQuery.isPending ? (
                <SkeletonRows rows={1} />
              ) : selectionError ? (
                <ErrorState
                  title={selectionError}
                  onRetry={() => resourceQuery.refetch()}
                />
              ) : !selection ? (
                tab === "service" ? (
                  <ServicePicker
                    key={discoverySubject}
                    subject={discoverySubject}
                    onChange={(svc) =>
                      setSelection({
                        kind: "service",
                        name: svc.metadata!.name,
                        label: svc.metadata!.displayName || svc.metadata!.name,
                      })
                    }
                  />
                ) : (
                  <CatalogBrowser
                    key={discoverySubject}
                    subject={discoverySubject}
                    onSelect={selectCatalog}
                  />
                )
              ) : (
                <div className="flex min-w-0 flex-col gap-4">
                  {service && <ServiceRow service={service} selected />}
                  {service && !selectedCatalog && (
                    <CatalogChoices
                      catalogs={catalogs}
                      onSelect={selectCatalog}
                    />
                  )}
                  {selectedCatalog && (
                    <CatalogScope
                      key={catalogName}
                      catalog={selectedCatalog}
                      subject={discoverySubject}
                      fixed={!!extendsName}
                      serviceName={service?.metadata?.name}
                      subset={subset}
                      onChange={(items) => setScopeChoice(items ?? null)}
                      onChangeCatalog={
                        service && catalogs.length > 1
                          ? resetChoices
                          : undefined
                      }
                    />
                  )}
                  {!!levels.length && (
                    <AccessLevels
                      levels={levels}
                      selected={selectedLevel?.name}
                      fixed={!!extendsName}
                      onChange={(level) => {
                        setAccessLevel(level);
                        setDuration(undefined);
                      }}
                    />
                  )}

                  {selectedLevel?.overridesGuardrails && (
                    <Note
                      tone="amber"
                      icon={<ShieldAlert size={13} strokeWidth={2.25} />}
                    >
                      {selectedLevel.displayName || selectedLevel.name} takes
                      precedence over the policies that would otherwise deny
                      this access.
                    </Note>
                  )}

                  {!!selectedLevel?.minAAL && (
                    <Note
                      tone="blue"
                      icon={<ShieldCheck size={13} strokeWidth={2.25} />}
                    >
                      {selectedLevel.displayName || selectedLevel.name} requires
                      a session signed in at {minAALLabel(selectedLevel.minAAL)}
                      . You may need to sign in again with a stronger method,
                      including from the CLI.
                    </Note>
                  )}
                </div>
              )}
            </div>
          </SectionCard>
        </div>

        <SectionCard
          title="Access details"
          icon={<Send size={14} strokeWidth={2.25} />}
          actions={<StepBadge index={3} />}
          className="min-[900px]:sticky min-[900px]:top-20"
        >
          <div className="flex flex-col gap-4">
            <div className="rounded-lg border border-slate-200 bg-slate-50 px-3 py-2.5">
              {selection ? (
                <div className="flex items-center gap-2">
                  <IconTile size="sm" className="bg-white">
                    {selection.kind === "catalog" ? (
                      <Layers size={13} strokeWidth={2.25} />
                    ) : (
                      <ServerCog size={13} strokeWidth={2.25} />
                    )}
                  </IconTile>
                  <span className="min-w-0 flex-1 truncate text-body font-semibold text-slate-800">
                    {selectionLabel}
                  </span>
                </div>
              ) : (
                <p className="text-xs font-normal text-slate-500">
                  Nothing selected yet
                </p>
              )}
              {selectedCatalog && (
                <div className="mt-2 flex flex-col gap-1 border-t border-slate-200 pt-2 text-xs text-slate-600 [overflow-wrap:anywhere]">
                  {serviceName && (
                    <span>
                      Via {selectedCatalog.metadata?.displayName || catalogName}
                    </span>
                  )}
                  {selectedLevel && (
                    <span>
                      Level · {selectedLevel.displayName || selectedLevel.name}
                    </span>
                  )}
                  <span>
                    {subset
                      ? subset.length === 1
                        ? "One selected service"
                        : subset.length + " selected services"
                      : "Entire catalog"}
                  </span>
                </div>
              )}
              <p className="mt-1 flex flex-wrap items-center gap-x-1.5 text-xs font-normal text-slate-600 [overflow-wrap:anywhere]">
                <UserRound size={11} aria-hidden className="text-slate-500" />
                {recipientLabel || "No recipient"}
                <span aria-hidden className="text-slate-300">
                  ·
                </span>
                {formatDuration(duration)}
              </p>
            </div>

            <Field
              label="Duration"
              hint={
                maxDuration && (
                  <span className="text-xs text-slate-500">
                    Up to {formatDuration(maxDuration)}
                  </span>
                )
              }
            >
              <DurationInput value={duration} onChange={setDuration} />
            </Field>
            {capped && (
              <Note tone="amber">
                If approved, access will last {formatDuration(effective)}.
              </Note>
            )}

            <Field label="Urgency">
              <UrgencyPicker value={urgency} onChange={setUrgency} />
            </Field>

            <Textarea
              label={
                <span className="flex w-full items-baseline justify-between gap-3">
                  {justificationRequired
                    ? "Justification (required)"
                    : "Justification"}
                  <LengthCounter
                    length={justificationLength}
                    max={MAX_JUSTIFICATION_LENGTH}
                  />
                </span>
              }
              error={tooLong ? "The justification is too long" : undefined}
              autosize
              minRows={3}
              maxRows={6}
              placeholder="Explain why you need this access"
              value={justification}
              onChange={(e) => setJustification(e.currentTarget.value)}
              styles={{ label: { display: "flex", width: "100%" } }}
            />

            <div className="flex flex-col gap-3">
              <button
                type="button"
                aria-expanded={moreOpen}
                onClick={() => setMoreOpen((value) => !value)}
                className="flex items-center gap-1 self-start rounded-md text-xs font-medium text-slate-600 outline-none hover:text-slate-900 focus-visible:ring-2 focus-visible:ring-slate-400"
              >
                <ChevronDown
                  size={13}
                  strokeWidth={2.25}
                  aria-hidden
                  className={twMerge(
                    "transition-transform",
                    moreOpen && "rotate-180",
                  )}
                />
                More options
              </button>
              <Collapse expanded={moreOpen}>
                <div className="flex flex-col gap-4">
                  <TimestampPicker
                    label="Start at"
                    description="Optional. Schedule the access to start later"
                    placeholder="As soon as it is approved"
                    value={startAt}
                    isFuture
                    onChange={setStartAt}
                  />
                  <TimestampPicker
                    label="Deadline"
                    description="Optional. Expire the request if it is not decided in time"
                    placeholder="Cluster default"
                    value={deadline}
                    isFuture
                    onChange={setDeadline}
                  />
                </div>
              </Collapse>
            </div>

            {(ticketRequired || moreOpen || !!ticket) && (
              <TextInput
                label={requirements?.ticket?.label || "Ticket"}
                description={
                  ticketRequired
                    ? "Required for this access"
                    : "Optional change ticket or incident reference"
                }
                withAsterisk={ticketRequired}
                value={ticket}
                error={ticketTooLong ? "The ticket is too long" : undefined}
                onChange={(event) => setTicket(event.currentTarget.value)}
              />
            )}

            <RequestPreviewPanel preview={selection ? preview : undefined} />

            {blocker && !selectionError && (
              <Note icon={<CircleAlert size={13} strokeWidth={2.25} />}>
                {blocker}
                {previewQry.isError && draftJson && (
                  <button
                    type="button"
                    className="ml-1 underline"
                    onClick={() => previewQry.refetch()}
                  >
                    Retry
                  </button>
                )}
              </Note>
            )}

            <Button
              fullWidth
              variant="filled"
              color="ink"
              leftSection={<Send size={14} strokeWidth={2.25} />}
              disabled={!!blocker}
              loading={createMutation.isPending}
              onClick={() => setSubmitJson(draftJson)}
            >
              Submit Request
            </Button>
          </div>
        </SectionCard>
      </div>

      <ConfirmDialog
        opened={!!submitJson && submitJson === draftJson}
        onClose={() => setSubmitJson("")}
        confirmDisabled={!!blocker}
        onConfirm={() => createMutation.mutate()}
        title="Submit this access request?"
        description="The Cluster evaluates the access policies and either decides immediately or routes the request to its reviewers."
        details={
          <div className="flex flex-col">
            <SummaryRow
              label={selection?.kind === "catalog" ? "Catalog" : "Service"}
            >
              {selection?.name ?? "—"}
            </SummaryRow>
            {serviceName && selectedCatalog && (
              <SummaryRow label="Catalog">{catalogName}</SummaryRow>
            )}
            {selectedLevel && (
              <SummaryRow label="Access level">
                {selectedLevel.displayName || selectedLevel.name}
              </SummaryRow>
            )}
            {selectedCatalog && (
              <SummaryRow label="Scope">
                {subset?.join(", ") || "Entire catalog"}
              </SummaryRow>
            )}
            {!!preview?.resolvedScope?.namespaceRefs.length && (
              <SummaryRow label="Includes future services in">
                {preview.resolvedScope.namespaceRefs
                  .map((ref) => ref.name)
                  .join(", ")}
              </SummaryRow>
            )}
            {capped && (
              <SummaryRow label="Effective duration">
                {formatDuration(effective)}
              </SummaryRow>
            )}
            <SummaryRow label="For">{recipientLabel ?? "—"}</SummaryRow>
            <SummaryRow label="Duration">{formatDuration(duration)}</SummaryRow>
            <SummaryRow label="Urgency">
              {urgencyMeta(urgency).label}
            </SummaryRow>
            {startAt && (
              <SummaryRow label="Starts">
                {Timestamp.toDate(startAt).toLocaleString()}
              </SummaryRow>
            )}
            {deadline && (
              <SummaryRow label="Deadline">
                {Timestamp.toDate(deadline).toLocaleString()}
              </SummaryRow>
            )}
            {ticket.trim() && (
              <SummaryRow label="Ticket">{ticket.trim()}</SummaryRow>
            )}
            <SummaryRow label="Justification">
              {justification.trim() || "None"}
            </SummaryRow>
          </div>
        }
        confirmLabel="Submit request"
        loading={createMutation.isPending}
      />
    </div>
  );
};

export default NewRequest;
