import { Struct } from "@/apis/google/protobuf/struct";
import * as CoreP from "@/apis/corev1/corev1";
import SelectResource from "@/components/ResourceLayout/SelectResource";
import {
  Callout,
  ChoiceGroup,
  FormSection,
  Grid,
  ToggleList,
} from "@/pages/enterprise/CollectorExporter/fields";
import { Boxes, Braces, Globe, Settings2 } from "lucide-react";
import * as React from "react";
import { CriticalitySelect } from "../Criticality";
import {
  CodeField,
  jsonError,
  NumberField,
  Toggle,
} from "./fields";
import { applyExposure, Spec } from "./model";
import { ModeInfo } from "./modes";

type Exposure = "private" | "public" | "anonymous";

const exposureOf = (spec: Spec): Exposure =>
  spec.isAnonymous ? "anonymous" : spec.isPublic ? "public" : "private";

const portHint = (spec: Spec) => {
  const type = spec.config?.upstream?.type;
  if (type?.oneofKind === "container") return "Inferred from the container";
  if (type?.oneofKind === "url" || type?.oneofKind === "loadbalance") {
    return "Inferred from the upstream";
  }
  return "Inferred from the mode";
};

const Attributes = (props: { spec: Spec; update: (changes?: Partial<Spec>) => void }) => {
  const { spec, update } = props;
  const [text, setText] = React.useState(() =>
    spec.attrs ? JSON.stringify(Struct.toJson(spec.attrs), null, 2) : "",
  );
  const error = jsonError(text, { object: true });
  return (
    <CodeField
      label="Attributes"
      description="A JSON object that Policies can read. Use camelCase keys."
      mode="json"
      value={text}
      error={error}
      onChange={(next) => {
        setText(next);
        if (!next.trim()) {
          update({ attrs: undefined });
        } else if (!jsonError(next, { object: true })) {
          update({ attrs: Struct.fromJson(JSON.parse(next)) });
        }
      }}
    />
  );
};

export const SettingsForm = (props: {
  spec: Spec;
  info: ModeInfo;
  update: (changes?: Partial<Spec>) => void;
}) => {
  const { spec, info, update } = props;
  const deployment = spec.deployment ?? CoreP.Service_Spec_Deployment.create();

  return (
    <>
      <FormSection icon={Settings2} title="General">
        <ToggleList>
          <Toggle
            of={spec}
            name="isDisabled"
            update={update}
            label="Disable this Service"
            description="Stop accepting requests and keep the current configuration."
          />
        </ToggleList>
        <Grid>
          <NumberField
            of={spec}
            name="port"
            update={update}
            label="Port"
            placeholder={portHint(spec)}
            max={65535}
          />
          <CriticalitySelect
            value={spec.criticality}
            onChange={(criticality) => update({ criticality })}
          />
        </Grid>
        {info.listenerTLS && (
          <ToggleList>
            <Toggle
              of={spec}
              name="isTLS"
              update={update}
              label="Serve over TLS"
              description="Use the Namespace certificate. TLS has to be enabled on the Namespace."
            />
          </ToggleList>
        )}
      </FormSection>

      {info.isPublic && (
        <FormSection
          icon={Globe}
          title="Exposure"
          description="Who can reach this Service, and how."
        >
          <ChoiceGroup<Exposure>
            label="Exposure"
            hideLabel
            value={exposureOf(spec)}
            options={[
              {
                value: "private",
                label: "Private",
                hint: "Through a connected Octelium client",
              },
              {
                value: "public",
                label: "Public",
                hint: "Clientless access, with authentication",
              },
              ...(info.isAnonymous
                ? [
                    {
                      value: "anonymous" as const,
                      label: "Anonymous",
                      hint: "Open to anyone, without authentication",
                    },
                  ]
                : []),
            ]}
            onChange={(next) => {
              applyExposure(spec, next);
              update();
            }}
          />
          {spec.isAnonymous && (
            <Callout title="Anyone can reach this Service without logging in">
              {spec.authorization?.enableAnonymous
                ? "Access Control evaluates Policies for anonymous requests."
                : "To evaluate Policies for anonymous requests, enable them in Access Control."}
            </Callout>
          )}
        </FormSection>
      )}

      <FormSection
        icon={Boxes}
        title="Deployment"
        description="Where the Service runs and how many copies of it run."
      >
        <Grid>
          <SelectResource
            api="core"
            kind="Region"
            clearable
            label="Region"
            description="The default Region when not set."
            defaultValue={spec.region || undefined}
            onChange={(region) => update({ region: region?.metadata?.name ?? "" })}
          />
          <NumberField
            of={deployment}
            name="replicas"
            update={() =>
              update({ deployment: deployment.replicas ? deployment : undefined })
            }
            label="Replicas"
            description="How many Service proxies to deploy."
            placeholder="1"
            max={100}
          />
        </Grid>
      </FormSection>

      <FormSection
        icon={Braces}
        title="Attributes"
        description="Service properties that Policies can use."
      >
        <Attributes spec={spec} update={update} />
      </FormSection>
    </>
  );
};
