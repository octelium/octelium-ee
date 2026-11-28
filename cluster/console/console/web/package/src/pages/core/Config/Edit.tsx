import * as CoreP from "@/apis/corev1/corev1";
import TextAreaCustom from "@/components/TextAreaCustom";
import { useFormIssues } from "@/utils/forms";
import { Select } from "@mantine/core";
import * as React from "react";
import { ConfigDataFormat, configDataDraft, MAX_CONFIG_BYTES, parseConfigData } from "./data";

const fields = {
  value: {
    label: "Value",
    description: "Enter text or load a UTF-8 file, such as an SVG document. Maximum size: 3 MiB.",
    placeholder: "Enter or load a Config value",
    accept: ".svg,.txt,.json,.yaml,.yml,.xml,.pem,.crt,.conf,text/*,image/svg+xml,application/json",
  },
  valueBytes: {
    label: "Value (Base64)",
    description: "Load a file, such as a login icon or an MMDB database, or enter Base64 content. Maximum file size: 3 MiB.",
    placeholder: "Load a file or enter Base64 content",
    accept: "*/*",
  },
  dataMap: {
    label: "Data map (JSON)",
    description: "A JSON object whose values are Base64 strings. Up to 256 entries and 3 MiB of keys and decoded values.",
    placeholder: '{"settings.txt": "SGVsbG8="}',
    accept: ".json,application/json,text/*",
  },
  attrs: {
    label: "Attributes (JSON)",
    description: "A JSON object containing configuration attributes. Use camelCase keys.",
    placeholder: '{"theme": "dark", "enabled": true}',
    accept: ".json,application/json,text/*",
  },
};

const Edit = (props: {
  item: CoreP.Config;
  onUpdate: (item: CoreP.Config) => void;
}) => {
  const [req, setReq] = React.useState(() => CoreP.Config.clone(props.item));
  const [format, setFormat] = React.useState<ConfigDataFormat>(
    () => props.item.data?.type.oneofKind ?? "value",
  );
  const [drafts, setDrafts] = React.useState(() => ({
    value: "",
    valueBytes: "",
    dataMap: "",
    attrs: "",
    [format]: configDataDraft(props.item.data),
  }));
  const parsed = parseConfigData(format, drafts[format]);
  useFormIssues(parsed.error ? [parsed.error] : []);

  const update = (nextFormat: ConfigDataFormat, draft: string) => {
    const next = CoreP.Config.clone(req);
    next.spec ??= CoreP.Config_Spec.create();
    next.data = parseConfigData(nextFormat, draft).data;
    setReq(next);
    props.onUpdate(CoreP.Config.clone(next));
  };

  const field = fields[format];

  return (
    <div className="flex min-w-0 w-full flex-col gap-4">
      <p className="text-xs font-normal leading-5 text-slate-500">
        Store non-sensitive configuration data for other Cluster resources.
        Login icons and geolocation databases use Text or Binary data.
      </p>
      {props.item.metadata?.uid && !props.item.data && (
        <p className="rounded-lg border border-slate-200 bg-slate-50 px-3 py-2 text-xs font-normal leading-5 text-slate-600">
          The API does not return stored Config data. Enter or load replacement
          content to update this Config.
        </p>
      )}
      <Select
        label="Data format"
        allowDeselect={false}
        value={format}
        data={[
          { value: "value", label: "Text" },
          { value: "valueBytes", label: "Binary (Base64)" },
          { value: "dataMap", label: "Data map (JSON)" },
          { value: "attrs", label: "Attributes (JSON)" },
        ]}
        onChange={(v) => {
          if (!v) return;
          const next = v as ConfigDataFormat;
          setFormat(next);
          update(next, drafts[next]);
        }}
      />
      <TextAreaCustom
        key={format}
        label={field.label}
        description={field.description}
        placeholder={field.placeholder}
        accept={field.accept}
        fileEncoding={format === "valueBytes" ? "base64" : "text"}
        maxBytes={format === "value" || format === "valueBytes" ? MAX_CONFIG_BYTES : undefined}
        maxRows={14}
        value={drafts[format]}
        error={parsed.error}
        onChange={(v) => {
          const draft = v ?? "";
          setDrafts((current) => ({ ...current, [format]: draft }));
          update(format, draft);
        }}
      />
    </div>
  );
};

export default Edit;
