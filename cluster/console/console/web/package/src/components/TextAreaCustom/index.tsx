import { FileInput, Textarea } from "@mantine/core";
import { base64encode } from "@protobuf-ts/runtime";
import { Paperclip } from "lucide-react";
import { useState } from "react";

const TextAreaCustom = (props: {
  value?: string;
  onChange: (value?: string) => void;
  required?: boolean;
  rows?: number;
  maxRows?: number;
  label?: string;
  placeholder?: string;
  description?: string;
  accept?: string;
  fileEncoding?: "text" | "base64";
  maxBytes?: number;
  error?: string;
}) => {
  const [fileError, setFileError] = useState<string>();
  const handleFile = (file: File | null) => {
    if (!file) return;
    if (props.maxBytes !== undefined && file.size > props.maxBytes) {
      setFileError(
        `The selected file exceeds ${props.maxBytes.toLocaleString()} bytes.`,
      );
      return;
    }

    const reader = new FileReader();

    reader.onload = (e: ProgressEvent<FileReader>) => {
      const result = e.target?.result;
      if (!(result instanceof ArrayBuffer)) return;

      try {
        const value =
          props.fileEncoding === "base64"
            ? base64encode(new Uint8Array(result))
            : new TextDecoder("utf-8", { fatal: true }).decode(result);
        props.onChange(value);
        setFileError(undefined);
      } catch {
        setFileError("The selected file is not valid UTF-8 text.");
      }
    };

    reader.onerror = () => setFileError("The selected file could not be read.");
    reader.readAsArrayBuffer(file);
  };

  return (
    <div className="w-full flex flex-col gap-2">
      <Textarea
        label={props.label}
        placeholder={props.placeholder}
        description={props.description}
        required={props.required}
        value={props.value}
        error={props.error}
        onChange={(e) => {
          setFileError(undefined);
          props.onChange(e.target.value);
        }}
        autosize
        minRows={props.rows ?? 5}
        maxRows={props.maxRows}
      />

      <div className="flex justify-end">
        <FileInput
          accept={props.accept ?? "text/*"}
          aria-label={`Load ${props.label ?? "content"} from file`}
          placeholder="Load from file"
          leftSection={<Paperclip size={12} strokeWidth={2.5} />}
          onChange={handleFile}
          error={fileError}
          clearable
          styles={{
            root: { width: "auto", maxWidth: "100%", minWidth: 0 },
            input: {
              fontSize: "0.72rem",
              fontWeight: 600,
              height: "28px",
              minHeight: "28px",
              paddingTop: 0,
              paddingBottom: 0,
              cursor: "pointer",
            },
          }}
        />
      </div>
    </div>
  );
};

export default TextAreaCustom;
