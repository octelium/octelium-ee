import * as AccessP from "@/apis/accessv1/accessv1";
import { Button } from "@mantine/core";
import { Layers, PanelRightOpen, ServerCog } from "lucide-react";
import * as React from "react";

import ServiceRow from "@/components/Discovery/ServiceRow";
import CatalogDetailsDrawer from "@/components/Catalog/CatalogDetailsDrawer";
import { Badge, Eyebrow, IconTile, MonoValue, Note, SectionCard } from "@/ui";
import { namespaceFromName, requestResourceLabel, shortName } from "@/utils";
import { describeRpcError, isNotFoundError } from "@/utils/rpcError";

import { useCatalogs, useRequestServices, useService } from "./hooks";

const MAX_COLLAPSED_SERVICES = 12;

const ResourceHeading = (props: {
  icon: React.ReactNode;
  title: string;
  name: string;
  badges: React.ReactNode;
  action?: React.ReactNode;
}) => (
  <div className="flex flex-wrap items-start gap-3">
    <IconTile size="lg">{props.icon}</IconTile>
    <div className="min-w-0 flex-1 basis-36">
      <p className="text-body font-semibold text-slate-900 [overflow-wrap:anywhere]">
        {props.title}
      </p>
      <p className="mt-0.5 font-mono text-xs font-normal text-slate-500 [overflow-wrap:anywhere]">
        {props.name}
      </p>
      <div className="mt-2 flex flex-wrap items-center gap-1.5">
        {props.badges}
      </div>
    </div>
    {props.action}
  </div>
);

const ServiceResource = (props: { name: string }) => {
  const query = useService(props.name);
  const service = query.data;
  if (service && !query.isError) return <ServiceRow service={service} />;
  const namespace = namespaceFromName(props.name);

  return (
    <div className="flex flex-col gap-4">
      <ResourceHeading
        icon={<ServerCog size={18} />}
        title={shortName(props.name)}
        name={props.name}
        badges={namespace && <Badge>Namespace {namespace}</Badge>}
      />

      {query.isLoading ? (
        <div
          aria-hidden
          className="flex flex-col gap-2 border-t border-slate-100 pt-4"
        >
          <div className="h-3 w-1/3 rounded bg-slate-100 motion-safe:animate-pulse" />
          <div className="h-3 w-1/2 rounded bg-slate-50 motion-safe:animate-pulse" />
        </div>
      ) : isNotFoundError(query.error) ? (
        <Note icon={<ServerCog size={13} strokeWidth={2.25} />}>
          The details of this Service are not visible to you right now.
        </Note>
      ) : (
        <Note tone="amber">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span>{describeRpcError(query.error).message}</span>
            <Button
              size="compact-xs"
              variant="default"
              onClick={() => query.refetch()}
            >
              Try again
            </Button>
          </div>
        </Note>
      )}
    </div>
  );
};

const CatalogResource = (props: {
  request: AccessP.Request;
  reviewer?: boolean;
}) => {
  const [drawerOpen, setDrawerOpen] = React.useState(false);
  const [showAllServices, setShowAllServices] = React.useState(false);
  const resource = requestResourceLabel(props.request);
  const scope = props.request.status?.resolvedScope;
  const query = useCatalogs("", !props.reviewer);
  const servicesQuery = useRequestServices(
    scope ? props.request.metadata?.name : undefined,
    props.reviewer,
  );
  const catalog = !props.reviewer
    ? query.data?.find((item) => item.metadata?.name === resource.name)
    : undefined;
  const services = servicesQuery.isSuccess
    ? servicesQuery.data
    : (scope?.serviceRefs.map((ref) => ref.name) ?? resource.services);
  const visibleServices = showAllServices
    ? services
    : services.slice(0, MAX_COLLAPSED_SERVICES);
  const namespaces = scope?.namespaceRefs.map((ref) => ref.name) ?? [];
  const isPartial = resource.services.length > 0;
  const isDynamic =
    scope?.membership === AccessP.Catalog_Spec_Membership.DYNAMIC;

  return (
    <div className="flex flex-col gap-4">
      <ResourceHeading
        icon={<Layers size={18} strokeWidth={2} />}
        title={
          resource.displayName ||
          catalog?.metadata?.displayName ||
          resource.name
        }
        name={resource.name}
        badges={
          <>
            <Badge>Catalog</Badge>
            {resource.accessLevel && <Badge>{resource.accessLevel}</Badge>}
            {services.length > 0 && (
              <Badge>
                {services.length} service{services.length === 1 ? "" : "s"}
              </Badge>
            )}
            {isPartial && <Badge tone="blue">Selected services only</Badge>}
          </>
        }
        action={
          catalog && (
            <Button
              variant="default"
              size="compact-sm"
              leftSection={<PanelRightOpen size={13} strokeWidth={2.25} />}
              onClick={() => setDrawerOpen(true)}
            >
              View contents
            </Button>
          )
        }
      />

      {catalog?.metadata?.description && (
        <p className="text-body font-normal leading-relaxed text-slate-700">
          {catalog.metadata.description}
        </p>
      )}

      {(services.length > 0 || namespaces.length > 0) && (
        <div className="flex flex-col gap-3 border-t border-slate-100 pt-4">
          {namespaces.length > 0 && isDynamic && (
            <div className="flex flex-col gap-1.5">
              <Eyebrow>Every Service in these namespaces</Eyebrow>
              <div className="flex flex-wrap gap-1.5">
                {namespaces.map((item) => (
                  <MonoValue key={item}>{item}</MonoValue>
                ))}
              </div>
            </div>
          )}
          {services.length > 0 && (
            <div className="flex flex-col gap-1.5">
              <Eyebrow>Services</Eyebrow>
              <div className="flex flex-wrap items-center gap-1.5">
                {visibleServices.map((item) => {
                  const name =
                    typeof item === "string" ? item : item.metadata!.name;
                  return typeof item === "string" || props.reviewer ? (
                    <MonoValue key={name}>{name}</MonoValue>
                  ) : (
                    <div className="w-full min-w-0" key={name}>
                      <ServiceRow service={item} />
                    </div>
                  );
                })}
                {services.length > MAX_COLLAPSED_SERVICES && (
                  <Button
                    variant="subtle"
                    size="compact-xs"
                    aria-expanded={showAllServices}
                    onClick={() => setShowAllServices((value) => !value)}
                  >
                    {showAllServices
                      ? "Show fewer"
                      : `Show all ${services.length}`}
                  </Button>
                )}
              </div>
            </div>
          )}
        </div>
      )}

      {!scope && !catalog && !query.isLoading && !props.reviewer && (
        <Note>
          The contents of this Catalog are not visible to you right now.
        </Note>
      )}

      <Note icon={<Layers size={13} strokeWidth={2.25} />}>
        {namespaces.length > 0 && isDynamic
          ? "Access includes eligible services added to these namespaces later."
          : isPartial
            ? props.reviewer
              ? "Approving this request grants access to the selected Services only."
              : "An approval grants access to the selected Services only."
            : props.reviewer
              ? "Approving this request grants access to every Service listed above."
              : "An approval grants access to every Service listed above."}
      </Note>

      <CatalogDetailsDrawer
        catalog={catalog}
        opened={drawerOpen}
        onClose={() => setDrawerOpen(false)}
      />
    </div>
  );
};

const ResourceCard = (props: {
  request: AccessP.Request;
  reviewer?: boolean;
}) => {
  const resource = requestResourceLabel(props.request);

  return (
    <SectionCard
      title="Requested resource"
      description="What the access applies to"
      icon={
        resource.kind === "Catalog" ? (
          <Layers size={14} strokeWidth={2.25} />
        ) : (
          <ServerCog size={14} strokeWidth={2.25} />
        )
      }
    >
      {resource.kind === "Service" ? (
        <ServiceResource name={resource.name} />
      ) : resource.kind === "Catalog" ? (
        <CatalogResource request={props.request} reviewer={props.reviewer} />
      ) : (
        <Note tone="amber">This request has no resource set.</Note>
      )}
    </SectionCard>
  );
};

export default ResourceCard;
