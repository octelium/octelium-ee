import * as CoreP from "@/apis/corev1/corev1";
import { RuleList } from "@/components/Condition/RuleList";
import DurationPicker from "@/components/DurationPicker";
import EditItem from "@/components/EditItem";
import ItemMessage from "@/components/ItemMessage";
import SelectResource from "@/components/ResourceLayout/SelectResource";
import TextAreaCustom from "@/components/TextAreaCustom";
import { useFormIssues, useListKeys } from "@/utils/forms";
import { Select, TagsInput } from "@mantine/core";
import { base64decode, base64encode } from "@protobuf-ts/runtime";
import * as React from "react";

export const DNSZoneFields = (props: {
  zone: CoreP.ClusterConfig_Spec_DNS_Zone;
  onUpdate: (zone: CoreP.ClusterConfig_Spec_DNS_Zone) => void;
}) => (
  <div className="grid min-w-0 gap-4 md:grid-cols-3">
    <TagsInput
      label="Domains"
      placeholder="example.com, internal.example.com"
      description="Domain suffixes served by this zone."
      value={props.zone.domains}
      onChange={(v) => {
        props.onUpdate({ ...props.zone, domains: v });
      }}
    />
    <TagsInput
      label="Servers"
      placeholder="1.1.1.1, tls://8.8.8.8"
      description="Upstream DNS servers; supports raw DNS addresses and DNS-over-TLS endpoints."
      value={props.zone.servers}
      onChange={(v) => {
        props.onUpdate({ ...props.zone, servers: v });
      }}
    />
    <DurationPicker
      value={props.zone.cacheDuration}
      title="Cache Duration"
      description="How long answers from this zone remain cached."
      onChange={(v) => {
        props.onUpdate({ ...props.zone, cacheDuration: v });
      }}
    />
  </div>
);

export const CertificateList = (props: {
  title: string;
  description: string;
  values: string[];
  onUpdate: (values: string[]) => void;
}) => {
  const rows = useListKeys();

  return (
    <ItemMessage
      title={props.title}
      description={props.description}
      obj={props.values}
      isList
      onAddListItem={() => {
        props.onUpdate([...props.values, ""]);
      }}
    >
      {props.values.map((value, index) => (
        <EditItem
          key={rows.keyAt("certificates", index)}
          title={`Certificate ${index + 1}`}
          obj={{ value }}
          onUnset={() => {
            rows.removeAt("certificates", index);
            props.onUpdate(props.values.filter((_, i) => i !== index));
          }}
        >
          <TextAreaCustom
            label={`${props.title} ${index + 1}`}
            description="One PEM-encoded certificate per entry."
            placeholder="-----BEGIN CERTIFICATE-----"
            accept=".pem,.crt,.cer,text/*,application/x-pem-file,application/pkix-cert"
            value={value}
            onChange={(v) => {
              props.onUpdate(
                props.values.map((value, i) => i === index ? v ?? "" : value),
              );
            }}
          />
        </EditItem>
      ))}
    </ItemMessage>
  );
};

type IconType = CoreP.ClusterConfig_Spec_Authentication_Login_Icon["type"];

export const LoginIcon = (props: {
  icon: CoreP.ClusterConfig_Spec_Authentication_Login_Icon;
  onUpdate: (type: IconType) => void;
}) => {
  const type = props.icon.type;
  const sources = React.useRef<Record<string, IconType>>({});
  const [draft, setDraft] = React.useState(() =>
    type.oneofKind === "inlineBytes" ? base64encode(type.inlineBytes) : "",
  );
  let error: string | undefined;
  if (type.oneofKind === "inlineBytes") {
    try {
      const bytes = base64decode(draft);
      if (bytes.length === 0) error = "Load an image or enter its Base64 content.";
      else if (bytes.length > 32 * 1024)
        error = "Inline icons cannot exceed 32 KiB. Use a Config for larger icons.";
    } catch {
      error = "Enter valid Base64 content.";
    }
  } else if (type.oneofKind === "inline") {
    if (!type.inline) error = "Enter or load an SVG document.";
    else if (new TextEncoder().encode(type.inline).length > 32 * 1024)
      error = "Inline icons cannot exceed 32 KiB. Use a Config for larger icons.";
  } else if (type.oneofKind === "fromConfig") {
    if (!type.fromConfig) error = "Select a Config containing the icon.";
  } else {
    error = "Select an icon source.";
  }
  useFormIssues(error ? [error] : []);

  return (
    <div className="flex min-w-0 flex-col gap-3">
      <Select
        label="Icon source"
        description="Use SVG, PNG, JPEG or WebP. The login page preserves the icon's aspect ratio."
        allowDeselect={false}
        data={[
          { value: "inline", label: "Inline text (SVG)" },
          { value: "inlineBytes", label: "Inline bytes" },
          { value: "fromConfig", label: "Config" },
        ]}
        value={type.oneofKind ?? null}
        onChange={(v) => {
          if (!v) return;
          if (type.oneofKind)
            sources.current[type.oneofKind] = structuredClone(type);
          const next: IconType = sources.current[v] ??
            (v === "fromConfig"
              ? { oneofKind: "fromConfig", fromConfig: "" }
              : v === "inlineBytes"
                ? { oneofKind: "inlineBytes", inlineBytes: new Uint8Array() }
                : { oneofKind: "inline", inline: "" });
          setDraft(
            next.oneofKind === "inlineBytes" ? base64encode(next.inlineBytes) : "",
          );
          props.onUpdate(structuredClone(next));
        }}
      />
      {type.oneofKind === "inline" && (
        <TextAreaCustom
          key="inline"
          label="SVG content"
          description="Enter an SVG document or load it from a file, up to 32 KiB."
          placeholder={'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">…</svg>'}
          accept=".svg,image/svg+xml,text/*"
          maxBytes={32 * 1024}
          maxRows={14}
          value={type.inline}
          error={error}
          onChange={(v) => {
            props.onUpdate({ oneofKind: "inline", inline: v ?? "" });
          }}
        />
      )}
      {type.oneofKind === "inlineBytes" && (
        <TextAreaCustom
          key="inlineBytes"
          label="Icon content (Base64)"
          description="Load an SVG, PNG, JPEG or WebP file, or enter Base64 content. Maximum image size: 32 KiB."
          accept=".svg,.png,.jpg,.jpeg,.webp,image/svg+xml,image/png,image/jpeg,image/webp"
          fileEncoding="base64"
          maxBytes={32 * 1024}
          maxRows={8}
          value={draft}
          error={error}
          onChange={(v) => {
            setDraft(v ?? "");
            try {
              props.onUpdate({
                oneofKind: "inlineBytes",
                inlineBytes: base64decode(v ?? ""),
              });
            } catch {
              return;
            }
          }}
        />
      )}
      {type.oneofKind === "fromConfig" && (
        <SelectResource
          api="core"
          kind="Config"
          label="Icon Config"
          description="Select or create a Config containing an SVG, PNG, JPEG or WebP icon, up to 128 KiB. Recommended for icons larger than 32 KiB."
          required
          defaultValue={type.fromConfig}
          onChange={(v) => {
            props.onUpdate({
              oneofKind: "fromConfig",
              fromConfig: v?.metadata?.name ?? "",
            });
          }}
        />
      )}
    </div>
  );
};

export const LoginDefaultServiceRules = (props: {
  rules: CoreP.ClusterConfig_Spec_Authentication_Login_DefaultServiceRule[];
  onUpdate: (
    rules: CoreP.ClusterConfig_Spec_Authentication_Login_DefaultServiceRule[],
  ) => void;
}) => {
  const issues = props.rules.flatMap((rule, index) =>
    rule.name ? [] : [`Select a Service for default Service rule ${index + 1}`],
  );
  if (props.rules.length > 256) {
    issues.push("The login can contain up to 256 default Service rules");
  }
  useFormIssues(issues);

  return (
    <RuleList
      title="Default Service Rules"
      description="The first matching rule sets the Service that Users visit after a web login without a redirect. If no rule matches, Users go to the Portal. Conditions can use ctx.user and ctx.session."
      context="loginDefaultService"
      requireCondition
      items={props.rules}
      create={() =>
        CoreP.ClusterConfig_Spec_Authentication_Login_DefaultServiceRule.create()
      }
      onChange={props.onUpdate}
    >
      {(rule, onChange) => (
        <SelectResource
          api="core"
          kind="Service"
          label="Service"
          description="It must be public and use the WEB, HTTP or RDP_WEB mode."
          required
          defaultValue={rule.name}
          onChange={(item) => {
            onChange({ ...rule, name: item?.metadata?.name ?? "" });
          }}
        />
      )}
    </RuleList>
  );
};
