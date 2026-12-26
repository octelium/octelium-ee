import { twMerge } from "@/lib/utils";
import { Fingerprint } from "lucide-react";
import { authenticatorNames, type StepUp } from "./utils";

export const StepUpNote = (props: { stepUp: StepUp; className?: string }) => (
  <div
    role="note"
    className={twMerge(
      "flex items-start gap-2 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs leading-5 text-amber-800",
      props.className,
    )}
  >
    <Fingerprint size={13} strokeWidth={2.3} className="mt-1 shrink-0" />
    <span className="min-w-0">
      <b>Step-up required.</b> The request is allowed once the Session
      authenticates via {authenticatorNames(props.stepUp)}.
    </span>
  </div>
);
