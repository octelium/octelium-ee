import type { SecretStore_Spec } from "@/apis/enterprisev1/enterprisev1";
import { twMerge } from "@/lib/utils";
import { Check } from "lucide-react";
import * as React from "react";

export type StoreKind = NonNullable<SecretStore_Spec["type"]["oneofKind"]>;

export interface StoreBackend {
  kind: StoreKind;
  label: string;
  vendor: string;
  description: string;
  identity: string;
  ready: string;
  production: boolean;
  tint: string;
}

export const BACKENDS: StoreBackend[] = [
  {
    kind: "kubernetes",
    label: "Kubernetes",
    vendor: "Built in",
    description: "A key kept in a Kubernetes Secret of the Cluster.",
    identity: "Mounted Kubernetes Secret",
    ready:
      "The sys-init-kek Kubernetes Secret still exists in the octelium namespace.",
    production: false,
    tint: "#326CE5",
  },
  {
    kind: "hashicorpVault",
    label: "HashiCorp Vault",
    vendor: "HashiCorp",
    description: "A Transit key, used through Vault's Kubernetes auth.",
    identity: "Vault Kubernetes auth role",
    ready:
      "The Transit key exists and an auth role for the audience vault gives secretman a policy that can use it.",
    production: true,
    tint: "#E5B800",
  },
  {
    kind: "awsKeyManagementService",
    label: "AWS KMS",
    vendor: "Amazon Web Services",
    description: "A symmetric KMS key, used through an IAM role.",
    identity: "IAM role",
    ready:
      "The KMS key exists and the IAM role allowed to use it trusts every Region's cluster.",
    production: true,
    tint: "#DD344C",
  },
  {
    kind: "googleCloudKeyManagementService",
    label: "Google Cloud KMS",
    vendor: "Google Cloud",
    description: "A Cloud KMS key, used through GKE workload identity.",
    identity: "Workload Identity Federation for GKE",
    ready:
      "Workload Identity Federation for GKE is on and secretman's principal can use the key.",
    production: true,
    tint: "#4285F4",
  },
  {
    kind: "azureKeyVault",
    label: "Azure Key Vault",
    vendor: "Microsoft Azure",
    description: "An RSA key, used through Microsoft Entra Workload ID.",
    identity: "Managed identity with a federated credential",
    ready:
      "The managed identity can use the key and trusts the OIDC issuer of every Region's cluster.",
    production: true,
    tint: "#0078D4",
  },
];

export const getBackend = (kind?: string) =>
  BACKENDS.find((backend) => backend.kind === kind);

export const Checklist = (props: { title: string; items: string[] }) => (
  <div className="flex flex-col gap-1.5">
    <span className="text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
      {props.title}
    </span>
    <ul className="flex flex-col gap-1.5">
      {props.items.map((entry) => (
        <li
          key={entry}
          className="flex items-start gap-2 text-xs leading-5 text-slate-700"
        >
          <Check
            size={13}
            strokeWidth={2.6}
            className="mt-0.5 shrink-0 text-emerald-600"
          />
          {entry}
        </li>
      ))}
    </ul>
  </div>
);

export const isStoreKind = (value?: string): value is StoreKind =>
  !!getBackend(value);

const KubernetesMark = () => (
  <path
    fill="#326CE5"
    d="M10.204 14.35l.007.01-.999 2.413a5.171 5.171 0 0 1-2.075-2.597l2.578-.437.004.005a.44.44 0 0 1 .484.606zm-.833-2.129a.44.44 0 0 0 .173-.756l.002-.011L7.585 9.7a5.143 5.143 0 0 0-.73 3.255l2.514-.725.002-.009zm1.145-1.98a.44.44 0 0 0 .699-.337l.01-.005.15-2.62a5.144 5.144 0 0 0-3.01 1.442l2.147 1.523.004-.002zm.76 2.75l.723.349.722-.347.18-.78-.5-.623h-.804l-.5.623.179.779zm1.5-3.095a.44.44 0 0 0 .7.336l.008.003 2.134-1.513a5.188 5.188 0 0 0-2.992-1.442l.148 2.615.002.001zm10.876 5.97l-5.773 7.181a1.6 1.6 0 0 1-1.248.594l-9.261.003a1.6 1.6 0 0 1-1.247-.596l-5.776-7.18a1.583 1.583 0 0 1-.307-1.34L2.1 5.573c.108-.47.425-.864.863-1.073L11.305.513a1.606 1.606 0 0 1 1.385 0l8.345 3.985c.438.209.755.604.863 1.073l2.062 8.955c.108.47-.005.963-.308 1.34zm-3.289-2.057c-.042-.01-.103-.026-.145-.034-.174-.033-.315-.025-.479-.038-.35-.037-.638-.067-.895-.148-.105-.04-.18-.165-.216-.216l-.201-.059a6.45 6.45 0 0 0-.105-2.332 6.465 6.465 0 0 0-.936-2.163c.052-.047.15-.133.177-.159.008-.09.001-.183.094-.282.197-.185.444-.338.743-.522.142-.084.273-.137.415-.242.032-.024.076-.062.11-.089.24-.191.295-.52.123-.736-.172-.216-.506-.236-.745-.045-.034.027-.08.062-.111.088-.134.116-.217.23-.33.35-.246.25-.45.458-.673.609-.097.056-.239.037-.303.033l-.19.135a6.545 6.545 0 0 0-4.146-2.003l-.012-.223c-.065-.062-.143-.115-.163-.25-.022-.268.015-.557.057-.905.023-.163.061-.298.068-.475.001-.04-.001-.099-.001-.142 0-.306-.224-.555-.5-.555-.275 0-.499.249-.499.555l.001.014c0 .041-.002.092 0 .128.006.177.044.312.067.475.042.348.078.637.056.906a.545.545 0 0 1-.162.258l-.012.211a6.424 6.424 0 0 0-4.166 2.003 8.373 8.373 0 0 1-.18-.128c-.09.012-.18.04-.297-.029-.223-.15-.427-.358-.673-.608-.113-.12-.195-.234-.329-.349-.03-.026-.077-.062-.111-.088a.594.594 0 0 0-.348-.132.481.481 0 0 0-.398.176c-.172.216-.117.546.123.737l.007.005.104.083c.142.105.272.159.414.242.299.185.546.338.743.522.076.082.09.226.1.288l.16.143a6.462 6.462 0 0 0-1.02 4.506l-.208.06c-.055.072-.133.184-.215.217-.257.081-.546.11-.895.147-.164.014-.305.006-.48.039-.037.007-.09.02-.133.03l-.004.002-.007.002c-.295.071-.484.342-.423.608.061.267.349.429.645.365l.007-.001.01-.003.129-.029c.17-.046.294-.113.448-.172.33-.118.604-.217.87-.256.112-.009.23.069.288.101l.217-.037a6.5 6.5 0 0 0 2.88 3.596l-.09.218c.033.084.069.199.044.282-.097.252-.263.517-.452.813-.091.136-.185.242-.268.399-.02.037-.045.095-.064.134-.128.275-.034.591.213.71.248.12.556-.007.69-.282v-.002c.02-.039.046-.09.062-.127.07-.162.094-.301.144-.458.132-.332.205-.68.387-.897.05-.06.13-.082.215-.105l.113-.205a6.453 6.453 0 0 0 4.609.012l.106.192c.086.028.18.042.256.155.136.232.229.507.342.84.05.156.074.295.145.457.016.037.043.09.062.129.133.276.442.402.69.282.247-.118.341-.435.213-.71-.02-.039-.045-.096-.065-.134-.083-.156-.177-.261-.268-.398-.19-.296-.346-.541-.443-.793-.04-.13.007-.21.038-.294-.018-.022-.059-.144-.083-.202a6.499 6.499 0 0 0 2.88-3.622c.064.01.176.03.213.038.075-.05.144-.114.28-.104.266.039.54.138.87.256.154.06.277.128.448.173.036.01.088.019.13.028l.009.003.007.001c.297.064.584-.098.645-.365.06-.266-.128-.537-.423-.608zM16.4 9.701l-1.95 1.746v.005a.44.44 0 0 0 .173.757l.003.01 2.526.728a5.199 5.199 0 0 0-.108-1.674A5.208 5.208 0 0 0 16.4 9.7zm-4.013 5.325a.437.437 0 0 0-.404-.232.44.44 0 0 0-.372.233h-.002l-1.268 2.292a5.164 5.164 0 0 0 3.326.003l-1.27-2.296h-.01zm1.888-1.293a.44.44 0 0 0-.27.036.44.44 0 0 0-.214.572l-.003.004 1.01 2.438a5.15 5.15 0 0 0 2.081-2.615l-2.6-.44-.004.005z"
  />
);

const VaultMark = () => (
  <>
    <rect x="1" y="1" width="22" height="22" rx="5" fill="#FFD814" />
    <path
      fill="#000000"
      transform="translate(5 5.5) scale(0.5833)"
      d="M0 0l11.955 24L24 0zm13.366 4.827h1.393v1.38h-1.393zm-2.77 5.569H9.22V8.993h1.389zm0-2.087H9.22V6.906h1.389zm0-2.086H9.22V4.819h1.389zm2.087 6.263h-1.377V11.08h1.388zm0-2.09h-1.377V8.993h1.388zm0-2.087h-1.377V6.906h1.388zm0-2.086h-1.377V4.819h1.388zm.683.683h1.393v1.389h-1.393zm0 3.475V8.993h1.389v1.388Z"
    />
  </>
);

const AWSKMSMark = () => {
  const id = React.useId();
  return (
    <>
      <defs>
        <linearGradient id={id} x1="0" y1="1" x2="1" y2="0">
          <stop offset="0" stopColor="#BD0816" />
          <stop offset="1" stopColor="#FF5252" />
        </linearGradient>
      </defs>
      <rect x="1" y="1" width="22" height="22" rx="4.5" fill={`url(#${id})`} />
      <g
        fill="none"
        stroke="#FFFFFF"
        strokeWidth="1.7"
        strokeLinecap="round"
        strokeLinejoin="round"
      >
        <circle cx="8.6" cy="12" r="3.4" />
        <path d="M12 12h7.2M16.6 12v2.6M19.2 12v3.2" />
      </g>
      <circle cx="8.6" cy="12" r="1.1" fill="#FFFFFF" />
    </>
  );
};

const AzureKeyVaultMark = () => {
  const id = React.useId();
  return (
    <>
      <defs>
        <linearGradient id={id} x1="0" y1="1" x2="1" y2="0">
          <stop offset="0" stopColor="#0062AD" />
          <stop offset="1" stopColor="#3CCBF4" />
        </linearGradient>
      </defs>
      <circle cx="12" cy="12" r="11" fill={`url(#${id})`} />
      <circle
        cx="12"
        cy="12"
        r="8.4"
        fill="none"
        stroke="#FFFFFF"
        strokeOpacity="0.55"
        strokeWidth="1.1"
        strokeDasharray="1.1 2.2"
      />
      <g
        fill="none"
        stroke="#FFCA28"
        strokeWidth="1.8"
        strokeLinecap="round"
        strokeLinejoin="round"
      >
        <circle cx="9.4" cy="12" r="2.6" />
        <path d="M12 12h5.2M15.2 12v2M17.2 12v2.4" />
      </g>
    </>
  );
};

const GOOGLE_CLOUD_PATH =
  "M12.19 2.38a9.344 9.344 0 0 0-9.234 6.893c.053-.02-.055.013 0 0-3.875 2.551-3.922 8.11-.247 10.941l.006-.007-.007.03a6.717 6.717 0 0 0 4.077 1.356h5.173l.03.03h5.192c6.687.053 9.376-8.605 3.835-12.35a9.365 9.365 0 0 0-2.821-4.552l-.043.043.006-.05A9.344 9.344 0 0 0 12.19 2.38zm-.358 4.146c1.244-.04 2.518.368 3.486 1.15a5.186 5.186 0 0 1 1.862 4.078v.518c3.53-.07 3.53 5.262 0 5.193h-5.193l-.008.009v-.04H6.785a2.59 2.59 0 0 1-1.067-.23h.001a2.597 2.597 0 1 1 3.437-3.437l3.013-3.012A6.747 6.747 0 0 0 8.11 8.24c.018-.01.04-.026.054-.023a5.186 5.186 0 0 1 3.67-1.69z";

const GOOGLE_CLOUD_SEGMENTS = [
  { fill: "#EA4335", clip: "M0 0H17.4V8.6L12.3 10.4L9.8 12.8L0 9.6Z" },
  { fill: "#4285F4", clip: "M17.4 0H24V24H12V16.2L12.3 10.4L17.4 8.6Z" },
  { fill: "#34A853", clip: "M5.4 16.2H12V24H5.4Z" },
  { fill: "#FBBC05", clip: "M0 9.6L9.8 12.8L5.4 16.2V24H0Z" },
];

const GoogleCloudMark = () => {
  const id = React.useId();
  return (
    <>
      <defs>
        {GOOGLE_CLOUD_SEGMENTS.map((segment, index) => (
          <clipPath key={segment.fill} id={`${id}-${index}`}>
            <path d={segment.clip} />
          </clipPath>
        ))}
      </defs>
      {GOOGLE_CLOUD_SEGMENTS.map((segment, index) => (
        <path
          key={segment.fill}
          fill={segment.fill}
          clipPath={`url(#${id}-${index})`}
          d={GOOGLE_CLOUD_PATH}
        />
      ))}
    </>
  );
};

const MARKS: Record<StoreKind, () => React.ReactElement> = {
  kubernetes: KubernetesMark,
  hashicorpVault: VaultMark,
  awsKeyManagementService: AWSKMSMark,
  googleCloudKeyManagementService: GoogleCloudMark,
  azureKeyVault: AzureKeyVaultMark,
};

export const BackendMark = (props: {
  kind?: StoreKind;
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
      className={twMerge("shrink-0", props.className)}
    >
      <Mark />
    </svg>
  );
};

export const BackendTile = (props: {
  kind?: StoreKind;
  size?: "sm" | "md" | "lg";
  className?: string;
}) => {
  const size = props.size ?? "md";
  const tint = getBackend(props.kind)?.tint ?? "#64748B";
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
      <BackendMark
        kind={props.kind}
        size={size === "sm" ? 16 : size === "md" ? 20 : 25}
      />
    </span>
  );
};
