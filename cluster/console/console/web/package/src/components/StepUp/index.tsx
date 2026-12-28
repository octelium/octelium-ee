import {
  AccessLog_Entry_Common_Reason,
  AccessLog_Entry_Common_Reason_Type,
  Authenticator_Status_Type,
} from "@/apis/corev1/corev1";
import TimeAgo from "@/components/TimeAgo";
import { twMerge } from "@/lib/utils";
import { Fingerprint } from "lucide-react";
import { stepUpMethod } from "./utils";

export const StepUpNote = (props: {
  reason?: AccessLog_Entry_Common_Reason;
  className?: string;
}) => {
  const stepUp = props.reason?.details?.stepUp;
  if (!stepUp) return null;
  const isSatisfied = !!stepUp.authenticatedAt;
  const method = stepUpMethod(stepUp.requirement);

  return (
    <div
      role="note"
      className={twMerge(
        "flex items-start gap-2 rounded-lg border px-3 py-2 text-xs leading-5",
        isSatisfied
          ? "border-emerald-200 bg-emerald-50 text-emerald-800"
          : "border-amber-200 bg-amber-50 text-amber-800",
        props.className,
      )}
    >
      <Fingerprint size={13} strokeWidth={2.3} className="mt-1 shrink-0" />
      <span className="min-w-0">
        {isSatisfied ? (
          <>
            <b>Step-up satisfied.</b> The User verified themselves via{" "}
            {Authenticator_Status_Type[stepUp.authenticatorType]}{" "}
            <TimeAgo rfc3339={stepUp.authenticatedAt} />
          </>
        ) : props.reason?.type ===
          AccessLog_Entry_Common_Reason_Type.STEP_UP_UNSUPPORTED ? (
          <>
            <b>Step-up not possible.</b> The Policies require the User to verify
            themselves via {method}, which this Session cannot do.
          </>
        ) : (
          <>
            <b>Step-up required.</b> The request is allowed once the User
            verifies themselves via {method}.
          </>
        )}
      </span>
    </div>
  );
};
