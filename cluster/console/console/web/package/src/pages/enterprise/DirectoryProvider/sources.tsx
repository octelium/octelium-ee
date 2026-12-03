import type { DirectoryProvider_Spec } from "@/apis/enterprisev1/enterprisev1";
import { twMerge } from "@/lib/utils";
import * as React from "react";

export type SourceKind = NonNullable<
  DirectoryProvider_Spec["type"]["oneofKind"]
>;

export type ScimClientKind =
  | "okta"
  | "entra"
  | "onelogin"
  | "pingone"
  | "jumpcloud"
  | "authentik"
  | "generic";

export type MarkKind = SourceKind | ScimClientKind;

export interface DirectorySource {
  kind: SourceKind;
  label: string;
  description: string;
  delivery: string;
  tint: string;
}

export interface ScimClient {
  kind: ScimClientKind;
  label: string;
  tint: string;
}

export const SOURCES: DirectorySource[] = [
  {
    kind: "scim",
    label: "SCIM",
    description:
      "Your identity provider pushes Users and Groups to an endpoint of the Cluster over SCIM 2.0.",
    delivery: "Pushed by the identity provider",
    tint: "#475569",
  },
  {
    kind: "googleWorkspace",
    label: "Google Workspace",
    description:
      "The Cluster reads Users and Groups with the Admin SDK Directory API.",
    delivery: "Pulled by the Cluster",
    tint: "#4285F4",
  },
  {
    kind: "keycloak",
    label: "Keycloak",
    description:
      "The Cluster reads the Users and Groups of a realm with the Admin REST API.",
    delivery: "Pulled by the Cluster",
    tint: "#00B8E3",
  },
];

export const SCIM_CLIENTS: ScimClient[] = [
  { kind: "okta", label: "Okta", tint: "#007DC1" },
  { kind: "entra", label: "Microsoft Entra ID", tint: "#0078D4" },
  { kind: "onelogin", label: "OneLogin", tint: "#1C1F2A" },
  { kind: "pingone", label: "PingOne", tint: "#B3282D" },
  { kind: "jumpcloud", label: "JumpCloud", tint: "#0E9F8E" },
  { kind: "authentik", label: "authentik", tint: "#FD4B2D" },
  { kind: "generic", label: "Other SCIM 2.0 client", tint: "#475569" },
];

export const getSource = (kind?: string) =>
  SOURCES.find((source) => source.kind === kind);

export const getScimClient = (kind?: string) =>
  SCIM_CLIENTS.find((client) => client.kind === kind);

export const isSourceKind = (value?: string): value is SourceKind =>
  !!getSource(value);

export const isScimClientKind = (
  value?: string | null,
): value is ScimClientKind => !!getScimClient(value ?? undefined);

export const getScimEndpoint = (domain: string, id?: string) =>
  id ? `https://dirsync.octelium.${domain}/scim/${id}` : undefined;

const ScimMark = () => (
  <>
    <rect x="1" y="1" width="22" height="22" rx="5" fill="#334155" />
    <g
      fill="none"
      stroke="#FFFFFF"
      strokeWidth="1.8"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d="M6.5 9.5h10.5M14.2 6.7 17 9.5l-2.8 2.8" />
      <path d="M17.5 14.5H7M9.8 11.7 7 14.5l2.8 2.8" />
    </g>
  </>
);

const GoogleMark = () => (
  <g transform="translate(1 1) scale(0.4583)">
    <path
      fill="#EA4335"
      d="M24 9.5c3.54 0 6.71 1.22 9.21 3.6l6.85-6.85C35.9 2.38 30.47 0 24 0 14.62 0 6.51 5.38 2.56 13.22l7.98 6.19C12.43 13.72 17.74 9.5 24 9.5z"
    />
    <path
      fill="#4285F4"
      d="M46.98 24.55c0-1.57-.15-3.09-.38-4.55H24v9.02h12.94c-.58 2.96-2.26 5.48-4.78 7.18l7.73 6c4.51-4.18 7.09-10.36 7.09-17.65z"
    />
    <path
      fill="#FBBC05"
      d="M10.53 28.59c-.48-1.45-.76-2.99-.76-4.59s.27-3.14.76-4.59l-7.98-6.19C.92 16.46 0 20.12 0 24c0 3.88.92 7.54 2.56 10.78l7.97-6.19z"
    />
    <path
      fill="#34A853"
      d="M24 48c6.48 0 11.93-2.13 15.89-5.81l-7.73-6c-2.15 1.45-4.92 2.3-8.16 2.3-6.26 0-11.57-4.22-13.47-9.91l-7.98 6.19C6.51 42.62 14.62 48 24 48z"
    />
  </g>
);

const KeycloakMark = () => (
  <>
    <path
      fill="#4D4D4D"
      d="m18.742 1.182-12.493.002C4.155 4.784 2.079 8.393 0 12.002c2.071 3.612 4.162 7.214 6.252 10.816l12.49-.004 3.089-5.404h2.158v-.002H24L23.996 6.59h-2.168z"
    />
    <path
      fill="#00B8E3"
      d="M8.327 4.792h2.081l1.04 1.8-3.12 5.413 3.117 5.403-1.035 1.81H8.327a2047.566 2047.566 0 0 0-4.168-7.204C5.547 9.606 6.937 7.2 8.327 4.792Zm6.241 0 2.086.003c1.393 2.405 2.78 4.813 4.166 7.222l-4.167 7.2h-2.08c-.382-.562-1.038-1.808-1.038-1.808l3.123-5.405-3.124-5.413z"
    />
  </>
);

const OktaMark = () => (
  <path
    fill="#007DC1"
    d="M12 0C5.389 0 0 5.35 0 12s5.35 12 12 12 12-5.35 12-12S18.611 0 12 0zm0 18c-3.325 0-6-2.675-6-6s2.675-6 6-6 6 2.675 6 6-2.675 6-6 6z"
  />
);

const EntraMark = () => {
  const id = React.useId();
  return (
    <>
      <defs>
        <linearGradient id={`${id}-left`} x1="0" y1="0" x2="1" y2="1">
          <stop offset="0" stopColor="#225086" />
          <stop offset="1" stopColor="#0078D4" />
        </linearGradient>
        <linearGradient id={`${id}-right`} x1="1" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#66DDFF" />
          <stop offset="1" stopColor="#1490DF" />
        </linearGradient>
      </defs>
      <path fill={`url(#${id}-left)`} d="M12 1.5 1.8 13.2 12 22.5z" />
      <path fill={`url(#${id}-right)`} d="M12 1.5 22.2 13.2 12 22.5z" />
      <path
        fill="#FFFFFF"
        fillOpacity="0.85"
        d="M12 8.6 7.6 14.2 12 17.4l4.4-3.2z"
      />
    </>
  );
};

const OneLoginMark = () => (
  <>
    <circle cx="12" cy="12" r="11" fill="#1C1F2A" />
    <path fill="#FFFFFF" d="M9.6 8.3 12.4 6.6h1.9v10.8h-2.3V9.5l-2.4 1.3z" />
  </>
);

const PingOneMark = () => (
  <>
    <rect x="1" y="1" width="22" height="22" rx="5" fill="#B3282D" />
    <circle cx="12" cy="12" r="2.3" fill="#FFFFFF" />
    <circle
      cx="12"
      cy="12"
      r="5.6"
      fill="none"
      stroke="#FFFFFF"
      strokeOpacity="0.75"
      strokeWidth="1.6"
    />
  </>
);

const JumpCloudMark = () => (
  <>
    <rect x="1" y="1" width="22" height="22" rx="5" fill="#0E9F8E" />
    <path
      fill="#FFFFFF"
      d="M8.2 17.2a3.4 3.4 0 0 1-.4-6.78 4.6 4.6 0 0 1 8.84-.86 3.8 3.8 0 0 1-.24 7.64z"
    />
  </>
);

const AuthentikMark = () => (
  <path
    fill="#FD4B2D"
    d="M13.96 9.01h-.84V7.492h-1.234v3.663H5.722c.34.517.538.982.538 1.152 0 .46-1.445 3.059-3.197 3.059C.8 15.427-.745 12.8.372 10.855a3.062 3.062 0 0 1 2.691-1.606c1.04 0 1.971.915 2.557 1.755V6.577a3.773 3.773 0 0 1 3.77-3.769h10.84C22.31 2.808 24 4.5 24 6.577v10.845a3.773 3.773 0 0 1-3.77 3.769h-1.6V17.5h-7.64v3.692h-1.6a3.773 3.773 0 0 1-3.77-3.769v-3.41h12.114v-6.52h-1.59v.893h-.84v-.893H13.96v1.516Zm-9.956 1.845c-.662-.703-1.578-.544-2.209 0-2.105 2.054 1.338 5.553 3.302 1.447a5.395 5.395 0 0 0-1.093-1.447Z"
  />
);

const MARKS: Record<MarkKind, () => React.ReactElement> = {
  scim: ScimMark,
  googleWorkspace: GoogleMark,
  keycloak: KeycloakMark,
  okta: OktaMark,
  entra: EntraMark,
  onelogin: OneLoginMark,
  pingone: PingOneMark,
  jumpcloud: JumpCloudMark,
  authentik: AuthentikMark,
  generic: ScimMark,
};

const getTint = (kind?: MarkKind) =>
  getSource(kind)?.tint ?? getScimClient(kind)?.tint ?? "#64748B";

export const BrandMark = (props: {
  kind?: MarkKind;
  size?: number;
  className?: string;
}) => {
  const Mark = props.kind ? MARKS[props.kind] : undefined;
  const size = props.size ?? 18;
  if (!Mark) {
    return (
      <span
        aria-hidden="true"
        style={{ width: size, height: size }}
        className={twMerge("shrink-0 rounded-md bg-slate-200", props.className)}
      />
    );
  }
  return (
    <svg
      viewBox="0 0 24 24"
      width={size}
      height={size}
      aria-hidden="true"
      data-brand={props.kind}
      className={twMerge("shrink-0", props.className)}
    >
      <Mark />
    </svg>
  );
};

export const BrandTile = (props: {
  kind?: MarkKind;
  size?: "sm" | "md" | "lg";
  className?: string;
}) => {
  const size = props.size ?? "md";
  const tint = getTint(props.kind);
  return (
    <span
      aria-hidden="true"
      style={{
        backgroundColor: `color-mix(in srgb, ${tint} 9%, var(--color-white))`,
        borderColor: `color-mix(in srgb, ${tint} 24%, var(--color-slate-200))`,
      }}
      className={twMerge(
        "flex shrink-0 items-center justify-center border",
        size === "sm" && "h-7 w-7 rounded-md",
        size === "md" && "h-9 w-9 rounded-lg",
        size === "lg" && "h-11 w-11 rounded-xl",
        props.className,
      )}
    >
      <BrandMark
        kind={props.kind}
        size={size === "sm" ? 16 : size === "md" ? 20 : 25}
      />
    </span>
  );
};
