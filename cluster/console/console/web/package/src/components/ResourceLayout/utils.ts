import * as MetaPB from "@/apis/metav1/metav1";
import {
  API,
  getAPIFromAPIVersion,
  getAPIKindFromPath,
  getGetKeyFromPath,
  getGetKeyFromRef,
  getResourcePB,
  Resource,
} from "@/utils/pb";
import { isResourceReadOnly } from "@/pages/utils/resourceRegistry";
import type { Authorization } from "./AuthorizationFields";
import { useQuery } from "@tanstack/react-query";
import { retryQuery } from "@/utils/queryPolicy";
import { useLocation, useParams } from "react-router";

export type AuthorizedResource = Resource & {
  spec: { authorization?: Authorization; isAnonymous?: boolean };
};

const authorizationKinds = new Set([
  "Service",
  "Namespace",
  "Group",
  "User",
  "Device",
  "Session",
  "Credential",
]);

export const canEditAuthorization = (item: Resource): item is AuthorizedResource =>
  item.apiVersion === "core/v1" &&
  authorizationKinds.has(item.kind) &&
  !!item.spec &&
  !isResourceReadOnly(item);

export const useContextResource = () => {
  let { name } = useParams();

  const loc = useLocation();

  const apiKind = getAPIKindFromPath(loc.pathname);

  const { isSuccess, isLoading, isError, error, data, refetch } = useQuery({
    queryKey: [getGetKeyFromPath(loc.pathname), name],
    queryFn: () => getResourcePB(apiKind!.api, apiKind!.kind, { name }),
    enabled: !!apiKind,
    retry: retryQuery,
  });

  if (!apiKind) {
    return undefined;
  }

  return {
    isSuccess,
    isLoading,
    isPending: isLoading,
    isError,
    error,
    refetch,
    data: data?.response as Resource | undefined,
  };
};

export const useResourceFromRef = (resourceRef: MetaPB.ObjectReference) => {
  const { isSuccess, isLoading, isError, data } = useQuery({
    queryKey: [getGetKeyFromRef(resourceRef!), resourceRef!.name],
    queryFn: () =>
      getResourcePB(
        getAPIFromAPIVersion(resourceRef.apiVersion) as API,
        resourceRef.kind,
        { name: resourceRef.name },
      ),
    enabled: resourceRef?.name.length > 0,
  });

  return {
    isSuccess,
    isLoading,
    isError,
    data: data?.response as Resource | undefined,
  };
};
