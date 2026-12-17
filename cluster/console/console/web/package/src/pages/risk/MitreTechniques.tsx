import { TagsInput } from "@mantine/core";
import * as React from "react";
import { Chip, Chips } from "./common";
import {
  isMitreTechnique,
  MAX_MITRE_TECHNIQUES,
  mitreTechniqueURL,
  parseMitreTechniques,
} from "./mitre";

export const MitreTechniques = (props: { ids: string[] }) => (
  <Chips>
    {props.ids.map((id) => (
      <a
        key={id}
        href={mitreTechniqueURL(id)}
        target="_blank"
        rel="noopener noreferrer"
        title={`${id} in MITRE ATT&CK`}
        className="rounded-md outline-none hover:underline focus-visible:ring-2 focus-visible:ring-slate-400"
      >
        <Chip mono>{id}</Chip>
      </a>
    ))}
  </Chips>
);

export const MitreTechniquesInput = (props: {
  label?: string;
  ariaLabel?: string;
  description?: string;
  placeholder: string;
  size?: string;
  className?: string;
  value: string[];
  onChange: (value: string[]) => void;
}) => {
  const [invalid, setInvalid] = React.useState("");
  return (
    <TagsInput
      size={props.size}
      className={props.className}
      label={props.label}
      aria-label={props.ariaLabel}
      description={props.description}
      placeholder={props.value.length ? "" : props.placeholder}
      error={
        invalid ? `${invalid} is not a technique ID such as T1110.003` : undefined
      }
      clearable
      acceptValueOnBlur
      splitChars={[",", " "]}
      maxTags={MAX_MITRE_TECHNIQUES}
      value={props.value}
      onChange={(value) => {
        const next = parseMitreTechniques(value);
        setInvalid(
          value.find((id) => !isMitreTechnique(id.trim().toUpperCase())) ?? "",
        );
        if (next.join() !== props.value.join()) props.onChange(next);
      }}
    />
  );
};
