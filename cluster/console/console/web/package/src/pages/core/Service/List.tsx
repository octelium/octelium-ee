import { getClientVisibilityCore } from "@/utils/client";
import * as React from "react";

import { Service_Spec_Mode } from "@/apis/corev1/corev1";
import { useQuery } from "@tanstack/react-query";

import {
  ResourceListLabel,
  ResourceListLabelWrap,
} from "@/components/ResourceList";

import { Service } from "@/apis/corev1/corev1";

import CopyText from "@/components/CopyText";
import InfoItem from "@/components/InfoItem";
import { getDomain } from "@/utils";
import { BiLinkExternal } from "react-icons/bi";
import { Link, useSearchParams } from "react-router";

import { Button, Collapse } from "@mantine/core";

import { GetServiceSummaryResponse } from "@/apis/visibilityv1/core/vcorev1";
import PieChart from "@/components/Charts/PieChart";
import ResourceYAML from "@/components/ResourceYAML";
import {
  SummaryItemCount,
  SummaryItemCountWrap,
  SummaryNoItems,
} from "@/components/Summary";
import { toURLWithQry } from "@/pages/utils";
import {
  getServiceHostname,
  getServicePrivateFQDN,
  getServicePublicFQDN,
} from "@/utils/octelium";
import { getResourcePath, printServiceCriticality, printServiceMode } from "@/utils/pb";
import {
  Boxes,
  Ban,
  BrainCircuit,
  Bot,
  Braces,
  Cable,
  Globe2,
  Lock,
  Monitor,
  Radio,
  Search,
  Shield,
  SquareTerminal,
  UserRoundX,
} from "lucide-react";
import { GrMysql } from "react-icons/gr";
import { SiPostgresql } from "react-icons/si";
import { VscMcp } from "react-icons/vsc";

export const getType = (svc: Service): string => {
  return printServiceMode(svc.spec?.mode ?? Service_Spec_Mode.MODE_UNSET);
};

const ItemDetails = (props: { item: Service; domain: string }) => {
  const { item } = props;
  const md = item.metadata!;

  return (
    <div>
      {md.description && (
        <InfoItem title="Description">{md.description}</InfoItem>
      )}
      <InfoItem title="Private FQDN">
        <CopyText value={getServicePrivateFQDN(item, props.domain)} />
      </InfoItem>
      {item.spec?.isPublic && (
        <InfoItem title="Public FQDN">
          <CopyText value={getServicePublicFQDN(item, props.domain)} />
        </InfoItem>
      )}

      {item.status?.primaryHostname &&
        item.status?.primaryHostname.length > 0 && (
          <InfoItem title="Primary Hostname">
            <CopyText value={item.status.primaryHostname} />
          </InfoItem>
        )}
      {item.status?.addresses && item.status.addresses.length > 0 && (
        <InfoItem title="Private Addresses">
          <div className="flex flex-col">
            {item.status?.addresses.map((x) => (
              <span className="w-full" key={x.dualStackIP?.ipv4}>
                <CopyText value={x.dualStackIP?.ipv4} />
              </span>
            ))}
          </div>
        </InfoItem>
      )}
    </div>
  );
};

const Item = (props: { item: Service }) => {
  const { item } = props;
  const domain = getDomain();

  const md = item.metadata!;

  let [showDetails, setShowDetails] = React.useState(false);

  return (
    <div
      className="font-semibold w-full"
      onMouseEnter={() => {
        setShowDetails(true);
      }}
      onMouseLeave={() => {
        setShowDetails(false);
      }}
    >
      <div className="flex">
        <div className="flex flex-col flex-1">
          <div className="flex items-center font-bold">
            <ResourceYAML item={item} size="xs" />
            <Link to={getResourcePath(item)}>
              <span className="text-slate-800 mr-2 flex flex-row">
                <CopyText value={getServiceHostname(item)} />
              </span>
              {md.displayName && (
                <span className="text-slate-600">{md.displayName}</span>
              )}
            </Link>
          </div>

          <Collapse expanded={showDetails}>
            <ItemDetails item={item} domain={domain} />
          </Collapse>
        </div>
        <div className="flex items-start justify-center">
          {item.spec?.isPublic && item.spec.mode === Service_Spec_Mode.WEB && (
            <Button
              component={"a"}
              size="sm"
              href={`https://${getServicePublicFQDN(item, domain)}`}
              target="_blank"
              rel="noopener noreferrer"
            >
              <span className="px-1">Visit</span>
              <BiLinkExternal />
            </Button>
          )}
        </div>
      </div>
    </div>
  );
};

export const LabelComponent = (props: { item: Service }) => {
  const { item } = props;
  const domain = getDomain();

  return (
    <ResourceListLabelWrap>
      <ResourceListLabel
        label="Mode"
        to={toURLWithQry(`/core/services`, {
          mode: Service_Spec_Mode[item.spec?.mode ?? Service_Spec_Mode.MODE_UNSET],
        })}
      >
        {getType(item)}
      </ResourceListLabel>
      <ResourceListLabel label="Criticality">
        {printServiceCriticality(item.spec?.criticality)}
      </ResourceListLabel>
      {item.status?.namespaceRef && (
        <ResourceListLabel
          itemRef={item.status.namespaceRef}
        ></ResourceListLabel>
      )}

      {item.status?.port && item.status.port > 0 && (
        <ResourceListLabel label="Port">{item.status.port}</ResourceListLabel>
      )}

      {item.spec?.isTLS && (
        <ResourceListLabel>
          <span className="flex items-center">
            <Lock size={14} />
            <span>TLS</span>
          </span>
        </ResourceListLabel>
      )}
      {item.spec?.isPublic && <ResourceListLabel>Public</ResourceListLabel>}
      {item.spec?.isAnonymous && (
        <ResourceListLabel>Anonymous Access</ResourceListLabel>
      )}
      {item.spec?.isDisabled && (
        <ResourceListLabel>
          <span className="text-red-500">Disabled</span>
        </ResourceListLabel>
      )}
      {item.status?.regionRef && (
        <ResourceListLabel itemRef={item.status.regionRef}></ResourceListLabel>
      )}
    </ResourceListLabelWrap>
  );
};

export const ExtraComponent = (props: { item: Service }) => {
  const { item } = props;
  const domain = getDomain();
  return <ItemDetails item={item} domain={domain} />;
};

const DoSummary = (props: {
  resp: GetServiceSummaryResponse;
}) => {
  const { resp } = props;
  const [searchParams, _] = useSearchParams();

  return (
    <div className="w-full">
      <SummaryItemCountWrap>
        <SummaryItemCount count={resp.totalNumber} to="/core/services">
          Total
        </SummaryItemCount>
        <SummaryItemCount
          count={resp.totalHTTP}
          to={toURLWithQry(`/core/services`, {
            mode: Service_Spec_Mode[Service_Spec_Mode.HTTP],
          })}
          active={
            searchParams.get(`mode`) ===
            Service_Spec_Mode[Service_Spec_Mode.HTTP]
          }
          icon={Globe2}
        >
          HTTP
        </SummaryItemCount>
        <SummaryItemCount
          count={resp.totalTCP}
          to={toURLWithQry(`/core/services`, {
            mode: Service_Spec_Mode[Service_Spec_Mode.TCP],
          })}
          active={
            searchParams.get(`mode`) ===
            Service_Spec_Mode[Service_Spec_Mode.TCP]
          }
          icon={Cable}
        >
          TCP
        </SummaryItemCount>
        <SummaryItemCount
          count={resp.totalSSH}
          to={toURLWithQry(`/core/services`, {
            mode: Service_Spec_Mode[Service_Spec_Mode.SSH],
          })}
          active={
            searchParams.get(`mode`) ===
            Service_Spec_Mode[Service_Spec_Mode.SSH]
          }
          icon={SquareTerminal}
        >
          SSH
        </SummaryItemCount>
        <SummaryItemCount
          count={resp.totalWeb}
          to={toURLWithQry(`/core/services`, {
            mode: Service_Spec_Mode[Service_Spec_Mode.WEB],
          })}
          active={
            searchParams.get(`mode`) ===
            Service_Spec_Mode[Service_Spec_Mode.WEB]
          }
          icon={Globe2}
        >
          Web
        </SummaryItemCount>
        <SummaryItemCount
          count={resp.totalKubernetes}
          to={toURLWithQry(`/core/services`, {
            mode: Service_Spec_Mode[Service_Spec_Mode.KUBERNETES],
          })}
          active={
            searchParams.get(`mode`) ===
            Service_Spec_Mode[Service_Spec_Mode.KUBERNETES]
          }
          icon={Boxes}
        >
          Kubernetes
        </SummaryItemCount>
        <SummaryItemCount
          count={resp.totalPostgres}
          to={toURLWithQry(`/core/services`, {
            mode: Service_Spec_Mode[Service_Spec_Mode.POSTGRES],
          })}
          active={
            searchParams.get(`mode`) ===
            Service_Spec_Mode[Service_Spec_Mode.POSTGRES]
          }
          icon={SiPostgresql}
        >
          PostgreSQL
        </SummaryItemCount>
        <SummaryItemCount
          count={resp.totalMysql}
          to={toURLWithQry(`/core/services`, {
            mode: Service_Spec_Mode[Service_Spec_Mode.MYSQL],
          })}
          active={
            searchParams.get(`mode`) ===
            Service_Spec_Mode[Service_Spec_Mode.MYSQL]
          }
          icon={GrMysql}
        >
          MySQL
        </SummaryItemCount>
        <SummaryItemCount
          count={resp.totalGRPC}
          to={toURLWithQry(`/core/services`, {
            mode: Service_Spec_Mode[Service_Spec_Mode.GRPC],
          })}
          active={
            searchParams.get(`mode`) ===
            Service_Spec_Mode[Service_Spec_Mode.GRPC]
          }
          icon={Braces}
        >
          gRPC
        </SummaryItemCount>
        <SummaryItemCount
          count={resp.totalDNS}
          to={toURLWithQry(`/core/services`, {
            mode: Service_Spec_Mode[Service_Spec_Mode.DNS],
          })}
          active={
            searchParams.get(`mode`) ===
            Service_Spec_Mode[Service_Spec_Mode.DNS]
          }
          icon={Search}
        >
          DNS
        </SummaryItemCount>
        <SummaryItemCount
          count={resp.totalUDP}
          to={toURLWithQry(`/core/services`, {
            mode: Service_Spec_Mode[Service_Spec_Mode.UDP],
          })}
          active={
            searchParams.get(`mode`) ===
            Service_Spec_Mode[Service_Spec_Mode.UDP]
          }
          icon={Radio}
        >
          UDP
        </SummaryItemCount>
        <SummaryItemCount
          count={resp.totalSOCKS5}
          to={toURLWithQry(`/core/services`, {
            mode: Service_Spec_Mode[Service_Spec_Mode.SOCKS5],
          })}
          active={
            searchParams.get(`mode`) ===
            Service_Spec_Mode[Service_Spec_Mode.SOCKS5]
          }
          icon={Shield}
        >
          SOCKS5
        </SummaryItemCount>
        <SummaryItemCount
          count={resp.totalRDPWeb}
          to={toURLWithQry(`/core/services`, {
            mode: Service_Spec_Mode[Service_Spec_Mode.RDP_WEB],
          })}
          active={
            searchParams.get(`mode`) ===
            Service_Spec_Mode[Service_Spec_Mode.RDP_WEB]
          }
          icon={Monitor}
        >
          RDP Web
        </SummaryItemCount>
        <SummaryItemCount
          count={resp.totalRDP}
          to={toURLWithQry(`/core/services`, {
            mode: Service_Spec_Mode[Service_Spec_Mode.RDP],
          })}
          active={
            searchParams.get(`mode`) ===
            Service_Spec_Mode[Service_Spec_Mode.RDP]
          }
          icon={Monitor}
        >
          RDP
        </SummaryItemCount>
        <SummaryItemCount
          count={resp.totalMCP}
          to={toURLWithQry(`/core/services`, {
            mode: Service_Spec_Mode[Service_Spec_Mode.MCP],
          })}
          active={
            searchParams.get(`mode`) ===
            Service_Spec_Mode[Service_Spec_Mode.MCP]
          }
          icon={VscMcp}
        >
          MCP
        </SummaryItemCount>
        <SummaryItemCount
          count={resp.totalLLM}
          to={toURLWithQry(`/core/services`, {
            mode: Service_Spec_Mode[Service_Spec_Mode.LLM],
          })}
          active={
            searchParams.get(`mode`) ===
            Service_Spec_Mode[Service_Spec_Mode.LLM]
          }
          icon={BrainCircuit}
        >
          LLM / AI
        </SummaryItemCount>
        <SummaryItemCount
          count={resp.totalPublic}
          to={toURLWithQry(`/core/services`, {
            isPublic: "true",
          })}
          active={searchParams.get(`isPublic`) === "true"}
          icon={Globe2}
        >
          Public
        </SummaryItemCount>
        <SummaryItemCount
          count={resp.totalAnonymous}
          to={toURLWithQry(`/core/services`, {
            isAnonymous: "true",
          })}
          active={searchParams.get(`isAnonymous`) === "true"}
          icon={UserRoundX}
        >
          Anonymous
        </SummaryItemCount>
        <SummaryItemCount
          count={resp.totalDisabled}
          icon={Ban}
        >
          Disabled
        </SummaryItemCount>
      </SummaryItemCountWrap>
    </div>
  );
};

export const Summary = (props: {
  pieMain?: boolean;
  showNoItems?: boolean;
}) => {
  const qry = useQuery({
    queryKey: ["visibility", "core", "summary", "Service"],
    queryFn: async () => {
      const { response } = await getClientVisibilityCore().getServiceSummary(
        {},
      );

      return response;
    },
  });
  if (!qry.isSuccess || !qry.data) {
    return <></>;
  }

  const d = qry.data;

  return (
    <div>
      {d.totalNumber > 0 && (
        <div>
          <DoSummary resp={qry.data} />
          {props.pieMain && (
            <PieChart
              data={[
                { name: "HTTP", value: d.totalHTTP },
                { name: "Web", value: d.totalWeb },
                { name: "SSH", value: d.totalSSH },
                { name: "TCP", value: d.totalTCP },
                { name: "UDP", value: d.totalUDP },
                { name: "Kubernetes", value: d.totalKubernetes },
                { name: "MySQL", value: d.totalMysql },
                { name: "PostgreSQL", value: d.totalPostgres },
                { name: "DNS", value: d.totalDNS },
                { name: "gRPC", value: d.totalGRPC },
              ]}
            />
          )}
        </div>
      )}

      {d.totalNumber === 0 && props.showNoItems && <SummaryNoItems />}
    </div>
  );
};
