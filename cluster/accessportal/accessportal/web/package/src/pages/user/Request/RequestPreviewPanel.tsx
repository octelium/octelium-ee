import * as AccessP from "@/apis/accessv1/accessv1";
import { Badge, Eyebrow } from "@/ui";
import { Tone } from "@/utils";
import { Button } from "@mantine/core";
import { CircleAlert, CircleCheck, Workflow } from "lucide-react";
import { Link } from "react-router";

const PREVIEW_OUTCOME: Record<
  AccessP.RequestPreview_Outcome,
  { label: string; tone: Tone } | undefined
> = {
  [AccessP.RequestPreview_Outcome.OUTCOME_UNSET]: undefined,
  [AccessP.RequestPreview_Outcome.NOT_REQUESTABLE]: {
    label: "Not requestable",
    tone: "red",
  },
  [AccessP.RequestPreview_Outcome.INCOMPLETE]: {
    label: "Incomplete",
    tone: "amber",
  },
  [AccessP.RequestPreview_Outcome.DENIED]: {
    label: "Would be denied",
    tone: "red",
  },
  [AccessP.RequestPreview_Outcome.NO_MATCH]: {
    label: "No matching rule",
    tone: "red",
  },
  [AccessP.RequestPreview_Outcome.AUTO_APPROVED]: {
    label: "Approved automatically",
    tone: "emerald",
  },
  [AccessP.RequestPreview_Outcome.REVIEW]: {
    label: "Goes to review",
    tone: "amber",
  },
};

const RequestPreviewPanel = (props: {
  preview?: AccessP.RequestPreview;
  onPickCatalog?: (catalog: AccessP.UserCatalog) => void;
}) => {
  const preview = props.preview;
  const outcome = preview ? PREVIEW_OUTCOME[preview.outcome] : undefined;
  if (!preview || !outcome) return null;

  const steps = preview.workflow?.steps ?? [];
  const existing = preview.existingRequests;

  return (
    <div
      aria-label="What happens next"
      className="flex min-w-0 flex-col gap-2 rounded-lg border border-slate-200 bg-white px-3 py-2.5 [overflow-wrap:anywhere]"
    >
      <div className="flex flex-wrap items-center gap-1.5">
        <Eyebrow>What happens next</Eyebrow>
        <Badge tone={outcome.tone}>{outcome.label}</Badge>
      </div>
      {preview.message && (
        <p className="text-xs font-normal leading-5 text-slate-700">
          {preview.message}
        </p>
      )}
      {steps.length > 0 && (
        <ol className="flex flex-col gap-1 text-xs font-normal text-slate-600">
          {steps.map((step, index) => (
            <li key={index} className="flex items-center gap-1.5">
              <Workflow
                size={11}
                strokeWidth={2.25}
                aria-hidden
                className="text-slate-400"
              />
              <span className="font-medium text-slate-700">
                {step.name || `Step ${index + 1}`}
              </span>
              {step.reviewers.length > 0 && (
                <span className="truncate">
                  {step.reviewers
                    .map((reviewer) => reviewer.displayName)
                    .join(", ")}
                </span>
              )}
            </li>
          ))}
        </ol>
      )}
      {preview.problems.length > 0 && (
        <ul className="flex flex-col gap-1">
          {preview.problems.map((problem, index) => (
            <li
              key={index}
              className="flex items-start gap-1.5 text-xs font-normal leading-5 text-amber-800"
            >
              <CircleAlert
                size={12}
                strokeWidth={2.25}
                aria-hidden
                className="mt-[3px] shrink-0"
              />
              {problem.message}
            </li>
          ))}
        </ul>
      )}
      {props.onPickCatalog && preview.candidateCatalogs.length > 0 && (
        <div className="flex flex-col gap-1.5">
          <p className="text-xs font-normal text-slate-600">
            Choose a catalog to request this access.
          </p>
          <div className="flex flex-wrap gap-1.5">
            {preview.candidateCatalogs.map((catalog) => (
              <Button
                key={catalog.metadata?.name}
                size="compact-xs"
                variant="default"
                onClick={() => props.onPickCatalog?.(catalog)}
              >
                {catalog.metadata?.displayName || catalog.metadata?.name}
              </Button>
            ))}
          </div>
        </div>
      )}
      {existing.length > 0 && (
        <ul className="flex flex-col gap-1">
          {existing.map((item) => (
            <li
              key={item.requestRef?.name}
              className="text-xs font-normal text-slate-600"
            >
              <CircleCheck
                size={11}
                strokeWidth={2.25}
                aria-hidden
                className="mr-1 inline text-slate-400"
              />
              You already have{" "}
              <Link
                to={`/user/requests/${item.requestRef?.name}`}
                className="font-medium text-slate-800 underline underline-offset-2"
              >
                {item.state === AccessP.Request_Status_State_Status.APPROVED
                  ? "an active request"
                  : "a pending request"}
              </Link>{" "}
              for this access.
            </li>
          ))}
        </ul>
      )}
    </div>
  );
};

export default RequestPreviewPanel;
