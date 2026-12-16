import { Outlet, RouteObject } from "react-router";
import * as React from "react";

import { PageLoading } from "@/components/Loading";
import ResourceListPage from "@/components/ResourceLayout/ResourceList";
import { getResourcePathFromAPIKind } from "@/utils/pb";
import { ResourceComponentInfo } from "../utils/types";

import clusterConfigRouter from "./ClusterConfig/router";
import detectionRouter from "./Detection/router";
import detectionRuleRouter from "./DetectionRule/router";
import responseActionRouter from "./ResponseAction/router";
import responsePolicyRouter from "./ResponsePolicy/router";

import ResourceItemActionsPage from "@/components/ResourceLayout/ResourceActions";
import ResourceItemMainPage from "@/components/ResourceLayout/ResourceItemMainPage";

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
const OverviewPage = React.lazy(() => import("./Overview"));
const TemplatesPage = React.lazy(() => import("./Templates"));
const InboxPage = React.lazy(() => import("./Detection/Inbox"));
const EntitiesPage = React.lazy(() => import("./Entities"));

const LazyPage = (props: { children: React.ReactNode }) => (
  <React.Suspense fallback={<PageLoading />}>{props.children}</React.Suspense>
);

export const resourceList = [
  detectionRuleRouter,
  detectionRouter,
  responsePolicyRouter,
  responseActionRouter,
];

export default (): RouteObject => {
  const ret = {
    path: "risk",
    element: (
      <>
        <Outlet />
      </>
    ),
    children: resourceList
      .map((x) => getResourceChildrenRouter(x))
      .concat([
        clusterConfigRouter(),
        {
          path: "templates",
          element: (
            <LazyPage>
              <TemplatesPage />
            </LazyPage>
          ),
        },
        {
          path: "entities",
          element: (
            <LazyPage>
              <EntitiesPage />
            </LazyPage>
          ),
        },
        {
          path: "",
          element: (
            <LazyPage>
              <OverviewPage />
            </LazyPage>
          ),
        },
      ]),
  };

  return ret;
};

const getResourceChildrenRouter = (arg: ResourceComponentInfo): RouteObject => {
  const children = [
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
    element:
      arg.Kind === "Detection" ? (
        <LazyPage>
          <InboxPage />
        </LazyPage>
      ) : (
        <ResourceListPage info={arg} />
      ),

    children: [
      {
        path: "create",
        element: arg.Item.Edit && !arg.unCreatable ? (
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
