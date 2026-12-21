import { Service } from "@/apis/accessv1/accessv1";
import { useService } from "@/components/Access/hooks";
import { ServiceTypeIcon } from "@/components/Access/icons";
import { twMerge } from "@/lib/utils";
import {
  Badge,
  Card,
  CopyButton,
  CopyValue,
  IconTile,
  InfoGrid,
  KeyValue,
} from "@/ui";
import { getDomain, namespaceFromName, serviceModeLabel } from "@/utils";
import { getServiceCommands } from "@/utils/commands";
import {
  CORDIUM_SERVICE_NAME,
  canOpen,
  getCordiumConnectURL,
  getServiceHostname,
  getServicePrivateFQDN,
  getServicePublicURL,
  hasCordiumConnect,
} from "@/utils/services";
import { ActionIcon, Button, Collapse } from "@mantine/core";
import { ArrowUpRight, Check, ChevronDown, Globe, Lock } from "lucide-react";
import * as React from "react";
import { Link } from "react-router";

import HighlightText from "./HighlightText";
import { ResourceListLabel, ResourceListLabelWrap } from "./Labels";

const ServiceActions = (props: { service: Service }) => {
  const { service } = props;
  const cordium = useService(
    hasCordiumConnect(service) ? CORDIUM_SERVICE_NAME : undefined,
  );
  const domain = getDomain();
  const hostname = getServiceHostname(service);
  const links = [
    {
      label: "Connect",
      href:
        cordium.data && !cordium.isError && hasCordiumConnect(service)
          ? getCordiumConnectURL(cordium.data, service, domain)
          : undefined,
    },
    {
      label: "Open",
      href: canOpen(service) ? getServicePublicURL(service, domain) : undefined,
    },
  ];

  return links.map(({ label, href }) =>
    href ? (
      <Button
        key={label}
        component="a"
        href={href}
        target="_blank"
        rel="noopener noreferrer"
        variant="default"
        size="xs"
        rightSection={<ArrowUpRight size={13} strokeWidth={2.25} />}
        aria-label={`${label === "Connect" ? "Connect to" : "Open"} ${hostname} in a new tab`}
      >
        {label}
      </Button>
    ) : null,
  );
};

const ServiceDetails = ({ service }: { service: Service }) => {
  const domain = getDomain();
  const commands = getServiceCommands(service, domain);
  const addresses = service.status?.addresses ?? [];

  return (
    <div className="rounded-b-xl border-t border-slate-100 bg-canvas/60 p-4">
      <InfoGrid>
        <KeyValue label="Private FQDN">
          <CopyValue
            value={getServicePrivateFQDN(service, domain)}
            copyLabel="Copy private FQDN"
          />
        </KeyValue>
        <KeyValue label="Full name">
          <CopyValue
            value={service.metadata?.name ?? ""}
            copyLabel="Copy full name"
          />
        </KeyValue>
        {canOpen(service) && (
          <KeyValue label="Public URL">
            <CopyValue
              value={getServicePublicURL(service, domain)}
              copyLabel="Copy public URL"
            />
          </KeyValue>
        )}
        {addresses.length > 0 && (
          <KeyValue label="Private addresses">
            <div className="flex min-w-0 flex-wrap gap-x-3">
              {addresses.map((value) => (
                <CopyValue
                  key={value}
                  value={value}
                  copyLabel={`Copy ${value}`}
                />
              ))}
            </div>
          </KeyValue>
        )}
        {commands.length > 0 && (
          <KeyValue label="Command" full>
            <div className="flex min-w-0 flex-col gap-1">
              {commands.map((value) => (
                <CopyValue key={value} value={value} copyLabel="Copy command" />
              ))}
            </div>
          </KeyValue>
        )}
      </InfoGrid>
      <p className="mt-3 text-xs font-normal leading-5 text-slate-500">
        Private addresses and commands require a device running{" "}
        <code className="font-mono text-slate-700">octelium connect</code>.
      </p>
    </div>
  );
};

const ServiceRow = (props: {
  service: Service;
  tokens?: string[];
  selected?: boolean;
  onSelect?: (service: Service) => void;
  requestable?: boolean;
  namespaceURL?: string;
  typeURL?: string;
}) => {
  const { service, tokens, onSelect, selected } = props;
  const { metadata, spec } = service;
  const name = metadata?.name ?? "";
  const hostname = getServiceHostname(service);
  const [host, ...rest] = hostname.split(".");
  const namespace = service.status?.namespace || namespaceFromName(name);
  const [expanded, setExpanded] = React.useState(false);
  const viewer = service.status?.viewer;
  const catalogCount = service.status?.totalCatalog ?? 0;
  const requestCounts = [
    {
      count: viewer?.totalActiveRequest,
      label: "Active grants",
      tone: "emerald",
      group: "active",
    },
    {
      count: viewer?.totalPendingRequest,
      label: "Pending",
      tone: "amber",
      group: "pending",
    },
    {
      count: viewer?.totalScheduledRequest,
      label: "Scheduled",
      tone: "blue",
      group: "all",
    },
    {
      count: viewer?.totalProvisioningRequest,
      label: "Provisioning",
      tone: "blue",
      group: "all",
    },
  ] as const;
  const detailsId = React.useId();
  const toggle = () => setExpanded((value) => !value);

  return (
    <Card
      interactive
      className={twMerge(
        "@container shadow-card",
        expanded && "border-slate-300 shadow-raised",
        selected && "border-slate-500 bg-slate-50 ring-1 ring-slate-400",
      )}
    >
      <div
        className="grid cursor-pointer grid-cols-[auto_minmax(0,1fr)_auto] items-start gap-x-2.5 px-3 py-3 @xl:px-4 @3xl:grid-cols-[auto_minmax(0,1fr)_auto_auto]"
        onClick={(event) => {
          if (
            (event.target as Element).closest("a, button") ||
            window.getSelection()?.toString()
          )
            return;
          if (onSelect && !selected) onSelect(service);
          else toggle();
        }}
      >
        <IconTile
          className={twMerge(
            "col-start-1 row-start-1 @md:row-span-2",
            selected && "border-slate-900 bg-slate-900 text-white",
          )}
        >
          {selected ? (
            <Check size={16} />
          ) : (
            <ServiceTypeIcon serviceType={spec?.type} size={16} />
          )}
        </IconTile>
        <div className="col-start-2 row-start-1 min-w-0">
          <div className="flex min-w-0 flex-wrap items-center gap-x-1.5">
            <button
              type="button"
              className="min-w-0 max-w-[calc(100%-32px)] truncate rounded text-left text-sm font-semibold text-slate-900 outline-none focus-visible:ring-2 focus-visible:ring-slate-400"
              aria-label={
                onSelect || selected
                  ? `${selected ? "Selected" : "Select"} ${metadata?.displayName || hostname} (${name})`
                  : undefined
              }
              aria-pressed={onSelect || selected ? !!selected : undefined}
              aria-expanded={onSelect ? undefined : expanded}
              aria-controls={onSelect ? undefined : detailsId}
              title={name}
              onClick={() =>
                onSelect && !selected ? onSelect(service) : toggle()
              }
            >
              <HighlightText text={host} tokens={tokens} />
              {rest.length > 0 && (
                <span className="font-normal text-slate-500">
                  <HighlightText text={`.${rest.join(".")}`} tokens={tokens} />
                </span>
              )}
            </button>
            <CopyButton
              value={getServicePrivateFQDN(service, getDomain())}
              copyLabel="Copy private FQDN"
            />
            {metadata?.displayName && (
              <span className="min-w-0 basis-full truncate text-body text-slate-600 @xl:flex-1 @xl:basis-0 @xl:text-slate-500">
                <HighlightText text={metadata.displayName} tokens={tokens} />
              </span>
            )}
          </div>
          {metadata?.description && (
            <p
              className={twMerge(
                "text-xs leading-5 text-slate-500 [overflow-wrap:anywhere]",
                !expanded && "line-clamp-2",
              )}
            >
              <HighlightText text={metadata.description} tokens={tokens} />
            </p>
          )}
        </div>

        <ActionIcon
          variant="subtle"
          color="gray"
          size={32}
          className="col-start-3 row-start-1 @3xl:col-start-4"
          aria-controls={detailsId}
          aria-expanded={expanded}
          aria-label={`${expanded ? "Hide" : "Show"} details of ${hostname}`}
          onClick={toggle}
        >
          <ChevronDown
            size={16}
            className={twMerge(
              "text-slate-500 transition-transform",
              expanded && "rotate-180",
            )}
          />
        </ActionIcon>

        <ResourceListLabelWrap className="col-start-1 col-end-4 row-start-2 mt-2 @md:col-start-2 @3xl:col-end-3">
          {catalogCount > 0 && (
            <Badge>
              {catalogCount} catalog{catalogCount === 1 ? "" : "s"}
            </Badge>
          )}
          {requestCounts.map(({ count, label, tone, group }) =>
            count ? (
              <Link
                key={label}
                to={
                  "/user/requests?" +
                  new URLSearchParams({
                    service: name,
                    serviceUID: metadata?.uid ?? "",
                    group,
                  })
                }
                className="rounded-md hover:underline focus-visible:ring-2 focus-visible:ring-slate-400"
                aria-label={label + " for " + name}
              >
                <Badge tone={tone}>
                  {label} · {count}
                </Badge>
              </Link>
            ) : null,
          )}
          {onSelect && (
            <span className="rounded-md border border-slate-300 bg-white px-2 py-1 text-xs font-semibold leading-none text-slate-800">
              Select
            </span>
          )}
          <ResourceListLabel
            label="Type"
            to={props.typeURL}
            title={props.typeURL ? "Filter by type" : undefined}
          >
            <HighlightText
              text={serviceModeLabel(spec?.type)}
              tokens={tokens}
            />
          </ResourceListLabel>
          {namespace && (
            <ResourceListLabel
              label="Namespace"
              to={props.namespaceURL}
              title={
                props.namespaceURL ? `Show Services in ${namespace}` : namespace
              }
            >
              <HighlightText text={namespace} tokens={tokens} />
            </ResourceListLabel>
          )}
          {!!spec?.port && (
            <ResourceListLabel label="Port">
              <HighlightText text={String(spec.port)} tokens={tokens} />
            </ResourceListLabel>
          )}
          {spec?.isTLS && (
            <ResourceListLabel icon={<Lock aria-hidden />}>
              TLS
            </ResourceListLabel>
          )}
          {spec?.isPublic && (
            <ResourceListLabel icon={<Globe aria-hidden />}>
              Public
            </ResourceListLabel>
          )}
        </ResourceListLabelWrap>

        {!onSelect && !selected && (
          <div className="col-start-1 col-end-4 row-start-3 mt-3 flex flex-wrap items-center gap-2 empty:hidden @md:col-start-2 @3xl:col-start-3 @3xl:row-start-1 @3xl:row-end-3 @3xl:mt-0 [&>a]:flex-auto @md:[&>a]:flex-none">
            <ServiceActions service={service} />
            {props.requestable && (
              <Button
                component={Link}
                to={`/user/new?serviceRef.name=${encodeURIComponent(name)}`}
                size="xs"
                aria-label={`Request access to ${hostname}`}
              >
                Request access
              </Button>
            )}
          </div>
        )}
      </div>
      <Collapse id={detailsId} expanded={expanded} keepMounted={false}>
        <ServiceDetails service={service} />
      </Collapse>
    </Card>
  );
};

export default ServiceRow;
