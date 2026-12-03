import type { Session } from "@/apis/corev1/corev1";
import type { DirectoryProvider } from "@/apis/enterprisev1/enterprisev1";
import { GetOptions } from "@/apis/metav1/metav1";
import {
  durationSeconds,
  OverviewTone,
  toDate,
} from "@/components/ResourceLayout/overview";
import { getClientCore } from "@/utils/client";
import { rpcErrorCode } from "@/utils/rpcError";
import { useQuery } from "@tanstack/react-query";

export const TOKEN_EXPIRY_WARNING_DAYS = 14;

export type ScimTokenKey =
  "none" | "loading" | "unknown" | "valid" | "expiring" | "expired";

export type ScimTokenState = {
  key: ScimTokenKey;
  label: string;
  tone: OverviewTone;
  generatedAt?: Date;
  expiresAt?: Date;
};

export const getScimTokenExpiry = (session?: Session) => {
  const sessionExpiry = toDate(session?.spec?.expiresAt);
  const authentication = session?.status?.authentication;
  const setAt = toDate(authentication?.setAt);
  const lifetime = durationSeconds(authentication?.accessTokenDuration);
  const tokenExpiry =
    setAt && lifetime > 0
      ? new Date(setAt.getTime() + lifetime * 1000)
      : undefined;

  if (!sessionExpiry) return tokenExpiry;
  if (!tokenExpiry) return sessionExpiry;
  return sessionExpiry < tokenExpiry ? sessionExpiry : tokenExpiry;
};

export const getScimTokenState = (opts: {
  hasSession: boolean;
  session?: Session;
  isMissing?: boolean;
  isLoading?: boolean;
  now?: number;
}): ScimTokenState => {
  if (!opts.hasSession) {
    return { key: "none", label: "No token yet", tone: "neutral" };
  }
  if (opts.isMissing) {
    return { key: "expired", label: "Expired", tone: "danger" };
  }
  if (opts.isLoading) {
    return { key: "loading", label: "Loading", tone: "neutral" };
  }
  if (!opts.session) {
    return { key: "unknown", label: "Unavailable", tone: "neutral" };
  }

  const now = opts.now ?? Date.now();
  const generatedAt = toDate(opts.session.status?.authentication?.setAt);
  const expiresAt = getScimTokenExpiry(opts.session);
  if (!expiresAt) {
    return {
      key: "unknown",
      label: "Unavailable",
      tone: "neutral",
      generatedAt,
    };
  }
  if (expiresAt.getTime() <= now) {
    return {
      key: "expired",
      label: "Expired",
      tone: "danger",
      generatedAt,
      expiresAt,
    };
  }
  if (expiresAt.getTime() - now <= TOKEN_EXPIRY_WARNING_DAYS * 86_400_000) {
    return {
      key: "expiring",
      label: "Expires soon",
      tone: "warning",
      generatedAt,
      expiresAt,
    };
  }
  return {
    key: "valid",
    label: "Valid",
    tone: "success",
    generatedAt,
    expiresAt,
  };
};

export const SCIM_SESSION_QUERY_KEY = "enterprise.directoryProvider.session";

export const useScimTokenState = (item: DirectoryProvider) => {
  const ref = item.status?.sessionRef;
  const key = ref?.uid || ref?.name;
  const isScim = item.spec?.type.oneofKind === "scim";
  const session = useQuery({
    queryKey: [SCIM_SESSION_QUERY_KEY, key],
    queryFn: async () =>
      (
        await getClientCore().getSession(
          GetOptions.create({ uid: ref?.uid, name: ref?.name }),
        )
      ).response,
    enabled: isScim && !!key,
    staleTime: 30_000,
    refetchOnWindowFocus: false,
  });

  return getScimTokenState({
    hasSession: !!key,
    session: session.data,
    isMissing: rpcErrorCode(session.error) === "NOT_FOUND",
    isLoading: session.isPending,
  });
};
