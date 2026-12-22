import { TextInput } from "@mantine/core";
import { useDebouncedCallback } from "@mantine/hooks";
import { Search } from "lucide-react";
import * as React from "react";

export const SearchInput = (props: {
  label: string;
  placeholder: string;
  value: string;
  onChange: (value: string) => void;
}) => {
  const [value, setValue] = React.useState(props.value);
  const submit = useDebouncedCallback(
    (next: string) => props.onChange(next.trim()),
    300,
  );
  React.useEffect(() => {
    setValue((current) =>
      current.trim() === props.value ? current : props.value,
    );
  }, [props.value]);

  return (
    <TextInput
      size="xs"
      className="w-64 max-w-full"
      type="search"
      aria-label={props.label}
      placeholder={props.placeholder}
      maxLength={100}
      leftSection={<Search size={13} />}
      value={value}
      onChange={(event) => {
        setValue(event.currentTarget.value);
        submit(event.currentTarget.value);
      }}
    />
  );
};
