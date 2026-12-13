import { Textarea } from "@mantine/core";
import { notifications } from "@mantine/notifications";
import { MAX_REASON, reasonTooLong } from "./common";

export const ReasonField = (props: {
  value: string;
  required?: boolean;
  description?: string;
  placeholder?: string;
  onChange: (value: string) => void;
}) => (
  <Textarea
    label="Reason"
    required={props.required}
    description={
      props.description ??
      (props.required
        ? "Recorded with the change and shown to other administrators."
        : "Optional. Recorded with the change and shown to other administrators.")
    }
    placeholder={props.placeholder}
    autosize
    minRows={2}
    maxRows={5}
    value={props.value}
    error={reasonTooLong(props.value) ? `Use at most ${MAX_REASON} characters` : undefined}
    onChange={(event) => props.onChange(event.currentTarget.value)}
  />
);

export const reasonBlocked = (reason: string, required?: boolean) =>
  reasonTooLong(reason) || (!!required && reason.trim() === "");

export const notifyDone = (title: string, message?: string) =>
  notifications.show({ color: "green", title, message });
