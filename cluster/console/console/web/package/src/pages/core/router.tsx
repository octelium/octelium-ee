import { Outlet, RouteObject } from "react-router";
import * as React from "react";

import { PageLoading } from "@/components/Loading";
import ResourceListPage from "@/components/ResourceLayout/ResourceList";
import { getResourcePathFromAPIKind } from "@/utils/pb";
import { match } from "ts-pattern";
import { ResourceComponentInfo } from "../utils/types";

import authenticatorRouter from "./Authenticator/router";
import clusterConfigRouter from "./ClusterConfig/router";
import configRouter from "./Config/router";
import credentialRouter from "./Credential/router";
import deviceRouter from "./Device/router";
import gatewayRouter from "./Gateway/router";
import groupRouter from "./Group/router";
import identityProviderRouter from "./IdentityProvider/router";
import namespaceRouter from "./Namespace/router";
import policyRouter from "./Policy/router";
import regionRouter from "./Region/router";
import secretRouter from "./Secret/router";
import serviceRouter from "./Service/router";
import sessionRouter from "./Session/router";
import userRouter from "./User/router";

import MainPage from "./index";

import ResourceItemActionsPage from "@/components/ResourceLayout/ResourceActions";
import ResourceItemMainPage from "@/components/ResourceLayout/ResourceItemMainPage";
import { getResourceAccessSections } from "@/components/ResourceLayout/resourceAccess";
const ResourceAccess = React.lazy(
  () => import("@/components/ResourceLayout/ResourceAccess"),
);
const ResourceItemAccessLogsPage = React.lazy(
  () => import("@/components/ResourceLayout/ResourceAccessLogs"),
);
const ResourceEditPage = React.lazy(
  () => import("@/components/ResourceLayout/ResourceEdit"),
);
const ResourceCreateRoute = React.lazy(
  () => import("@/components/ResourceLayout/ResourceCreateRoute"),
);
const ResourceItemDrawer = React.lazy(
  () => import("@/components/ResourceLayout/ResourceItemDrawer"),
);
const ResourceItemAuditLogsPage = React.lazy(
  () => import("@/components/ResourceLayout/ResourceAuditLogs"),
);
const ResourceItemAuthenticationLogsPage = React.lazy(
  () => import("@/components/ResourceLayout/ResourceAuthenticationLogs"),
);
const ResourceItemLLMPage = React.lazy(
  () => import("@/components/ResourceLayout/ResourceLLM"),
);
const ServiceMetricsPage = React.lazy(
  () => import("@/components/ResourceLayout/ServiceMetricsPage"),
);
const ServiceSSHPage = React.lazy(
  () => import("@/components/ResourceLayout/ServiceSSHPage"),
);
const ServicePlaygroundPage = React.lazy(
  () => import("@/components/ResourceLayout/ServicePlaygroundPage"),
);
const ServiceConnectPage = React.lazy(
  () => import("@/components/ResourceLayout/ServiceConnectPage"),
);

const LazyPage = (props: { children: React.ReactNode }) => (
  <React.Suspense fallback={<PageLoading />}>{props.children}</React.Suspense>
);

export const resourceList = [
  serviceRouter,
  userRouter,
  groupRouter,
  sessionRouter,
  namespaceRouter,
  credentialRouter,
  identityProviderRouter,
  policyRouter,
  regionRouter,
  gatewayRouter,
  secretRouter,
  configRouter,
  deviceRouter,
  authenticatorRouter,
];

export default (): RouteObject => {
  const ret = {
    path: "core",
    element: (
      <>
        <Outlet />
      </>
    ),
    children: resourceList
      .map((x) => {
        return getResourceChildrenRouter(x);
      })
      .concat([clusterConfigRouter()])
      .concat({
        path: "",
        element: <MainPage />,
      }),
  };

  return ret;
};

const getResourceChildrenRouter = (arg: ResourceComponentInfo): RouteObject => {
  let children = [
    {
      path: "",
      element: arg.Item.hasMain ? (
        <ResourceItemMainPage
          infoComponent={arg.infoItemsGetter}
          mainAction={arg.Item.MainAction}
          unDeletable={arg.unDeletable}
          cloneable={arg.cloneable}
        />
      ) : null,
    },
    {
      path: "edit",
      element: arg.Item.Edit ? (
        <LazyPage>
          <ResourceEditPage
            specComponent={arg.Item.Edit}
            readOnly={arg.readOnlyEdit}
          />
        </LazyPage>
      ) : null,
    },
    {
      path: "actions",
      element: <ResourceItemActionsPage />,
    },
  ];

  if (getResourceAccessSections(`${arg.API}/v1`, arg.Kind).length > 0) {
    children.push({
      path: "access/:section?",
      element: (
        <LazyPage>
          <ResourceAccess />
        </LazyPage>
      ),
    });
  }

  if (
    match(arg.Kind)
      .with(
        "User",
        "Session",
        "Device",
        "Service",
        "Namespace",
        "Region",
        "Policy",
        () => true,
      )
      .otherwise(() => false)
  ) {
    children.push({
      path: "accesslogs",
      element: (
        <LazyPage>
          <ResourceItemAccessLogsPage />
        </LazyPage>
      ),
    });
  }

  if (
    match(arg.Kind)
      .with(
        "User",
        "Session",
        "Device",
        "Service",
        "Namespace",
        "Region",
        () => true,
      )
      .otherwise(() => false)
  ) {
    children.push({
      path: "llm",
      element: (
        <LazyPage>
          <ResourceItemLLMPage />
        </LazyPage>
      ),
    });
  }

  if (
    match(arg.Kind)
      .with("Service", "Namespace", () => true)
      .otherwise(() => false)
  ) {
    children.push({
      path: "metrics",
      element: (
        <LazyPage>
          <ServiceMetricsPage />
        </LazyPage>
      ),
    });
  }

  if (arg.API === "core" && arg.Kind === "Service") {
    children.push({
      path: "ssh",
      element: (
        <LazyPage>
          <ServiceSSHPage />
        </LazyPage>
      ),
    });
    children.push({
      path: "playground",
      element: (
        <LazyPage>
          <ServicePlaygroundPage />
        </LazyPage>
      ),
    });
    children.push({
      path: "connect",
      element: (
        <LazyPage>
          <ServiceConnectPage />
        </LazyPage>
      ),
    });
  }

  if (
    match(arg.Kind)
      .with(
        "User",
        "Session",
        "IdentityProvider",
        "Credential",
        "Authenticator",
        "Device",
        () => true,
      )
      .otherwise(() => false)
  ) {
    children.push({
      path: "authenticationlogs",
      element: (
        <LazyPage>
          <ResourceItemAuthenticationLogsPage />
        </LazyPage>
      ),
    });
  }

  children.push({
    path: "auditlogs",
    element: (
      <LazyPage>
        <ResourceItemAuditLogsPage />
      </LazyPage>
    ),
  });

  return {
    path: getResourcePathFromAPIKind({ api: arg.API, kind: arg.Kind }),
    element: <ResourceListPage info={arg} />,

    children: [
      {
        path: "create",
        element: arg.Item.Edit ? (
          <LazyPage>
            <ResourceCreateRoute
              api={arg.API}
              kind={arg.Kind}
              specComponent={arg.Item.Edit}
              createResource={arg.Item.createResource}
            />
          </LazyPage>
        ) : null,
      },
      {
        path: ":name",
        element: (
          <LazyPage>
            <ResourceItemDrawer />
          </LazyPage>
        ),
        children,
      },
    ],
  };
};
