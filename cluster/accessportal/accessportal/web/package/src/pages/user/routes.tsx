import UserLayout from "./layout";
import Requests from "./Request/index";

import * as React from "react";
import { Navigate, RouteObject } from "react-router";

const Services = React.lazy(() => import("./Services"));
const Namespaces = React.lazy(() => import("./Namespaces"));
const Catalogs = React.lazy(() => import("./Catalogs"));
const RequestDetail = React.lazy(() => import("./Request/detail"));
const NewRequest = React.lazy(() => import("./Request/new"));

export const userRoutes = (): RouteObject => ({
  path: "/user",
  element: <UserLayout />,
  children: [
    { index: true, element: <Navigate to="/user/services" replace /> },
    { path: "services", element: <Services /> },
    { path: "namespaces", element: <Namespaces /> },
    { path: "catalogs", element: <Catalogs /> },
    { path: "requests", element: <Requests /> },
    { path: "requests/:name", element: <RequestDetail /> },
    { path: "new", element: <NewRequest /> },
  ],
});

export default userRoutes;
