import AuthenticateDialog from "@/components/AuthenticateDialog";
import Footer from "@/components/Footer";
import PortalShell from "@/components/SideBar/Shell";
import TopBar from "@/components/TopBar";
import { ErrorState, Loading } from "@/ui";
import { setStatus } from "@/features/settings/slice";
import { useAppDispatch } from "@/utils/hooks";
import { getUserMainClient } from "@/utils/client";
import { getRedirectPath } from "@/utils/redirect";
import { Notifications } from "@mantine/notifications";
import { useQuery } from "@tanstack/react-query";
import * as React from "react";
import { Navigate, Outlet, ScrollRestoration, useLocation } from "react-router";

import "@fontsource/jetbrains-mono/400.css";
import "@fontsource/plus-jakarta-sans/500.css";
import "@fontsource/plus-jakarta-sans/600.css";
import "@fontsource/plus-jakarta-sans/700.css";

const Root = () => {
  const dispatch = useAppDispatch();
  const { search } = useLocation();

  const statusQry = useQuery({
    queryKey: ["user", "getStatus"],
    queryFn: async () => {
      const { response } = await getUserMainClient().getStatus({});
      return response;
    },
    staleTime: 5 * 60 * 1000,
    refetchOnWindowFocus: false,
  });

  React.useEffect(() => {
    if (statusQry.data) {
      dispatch(setStatus({ status: statusQry.data }));
    }
  }, [dispatch, statusQry.data]);

  const urlSearchParams = new URLSearchParams(search);
  const redirect = getRedirectPath(
    urlSearchParams.get("redirect"),
    window.location.origin,
  );

  if (redirect) {
    return <Navigate to={redirect} replace />;
  }

  return (
    <div className="flex min-h-screen w-full flex-col bg-canvas antialiased">
      <ScrollRestoration />
      <a
        href="#portal-main"
        className="sr-only z-[300] rounded-md bg-white px-3 py-2 text-body font-semibold text-slate-900 shadow-raised focus:not-sr-only focus:fixed focus:left-3 focus:top-3"
      >
        Skip to content
      </a>

      <PortalShell header={<TopBar />}>
        <React.Suspense fallback={<Loading label="Loading page…" />}>
          {(statusQry.isError || statusQry.isSuccess) && !statusQry.data?.user?.metadata?.name ? (
            <ErrorState
              title="Could not load your account"
              error={statusQry.error}
              onRetry={() => statusQry.refetch()}
            />
          ) : (
            <Outlet />
          )}
        </React.Suspense>
        <Footer />
      </PortalShell>

      <AuthenticateDialog />

      <Notifications position="bottom-center" limit={3} autoClose={4000} />
    </div>
  );
};

export default Root;
