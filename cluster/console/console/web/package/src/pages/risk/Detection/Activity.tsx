import * as RiskP from "@/apis/riskv1/riskv1";
import { RefLabel, hasRef } from "@/components/ResourceLayout/overviewItems";
import RpcErrorView from "@/components/RpcError";
import TimeAgo from "@/components/TimeAgo";
import { ResourceInfoIcon } from "@/pages/utils/types";
import { onError } from "@/utils";
import { getClientRisk } from "@/utils/client";
import { getResourceRef } from "@/utils/pb";
import { Button, Textarea } from "@mantine/core";
import { RpcError } from "@protobuf-ts/runtime-rpc";
import { useMutation } from "@tanstack/react-query";
import {
  Archive,
  ClipboardCheck,
  MessageSquareText,
  Siren,
  Workflow,
} from "lucide-react";
import * as React from "react";
import {
  commentTooLong,
  MAX_COMMENT,
  RETIREMENT_META,
  SKIP_REASON_META,
  withKind,
} from "../common";
import { invalidateDetectionActivity, useDetectionActivity } from "../queries";
import { describeTriage, getTimeline, TimelineItem } from "./timeline";
import { detectionRuleRef } from "./shared";

const CommentForm = (props: { item: RiskP.Detection }) => {
  const [text, setText] = React.useState("");
  const tooLong = commentTooLong(text);
  const mutation = useMutation({
    mutationFn: async () =>
      getClientRisk().createDetectionComment(
        RiskP.CreateDetectionCommentRequest.create({
          detectionRef: getResourceRef(props.item),
          text: text.trim(),
        }),
      ),
    onSuccess: () => {
      setText("");
      invalidateDetectionActivity();
    },
    onError: (err) => onError(err as RpcError),
  });

  return (
    <form
      className="flex flex-col gap-2"
      onSubmit={(event) => {
        event.preventDefault();
        mutation.mutate();
      }}
    >
      <Textarea
        label="Comment"
        description="Shown to other administrators. It cannot be edited or deleted."
        placeholder="Asked the User about the sign-ins from the new country."
        autosize
        minRows={2}
        maxRows={10}
        value={text}
        disabled={mutation.isPending}
        error={tooLong ? `Use at most ${MAX_COMMENT} characters` : undefined}
        onChange={(event) => setText(event.currentTarget.value)}
      />
      <Button
        type="submit"
        size="xs"
        className="self-end"
        loading={mutation.isPending}
        disabled={tooLong || text.trim() === ""}
      >
        Add comment
      </Button>
    </form>
  );
};

const getEntry = (
  item: RiskP.Detection,
  entry: TimelineItem,
): {
  icon: ResourceInfoIcon;
  title: React.ReactNode;
  text?: string;
  isComment?: boolean;
} => {
  switch (entry.kind) {
    case "activity": {
      const { activity } = entry;
      const isComment = activity.type.oneofKind === "comment";
      return {
        icon: isComment ? MessageSquareText : ClipboardCheck,
        title: (
          <>
            <span className="font-semibold text-slate-800">
              {activity.userRef?.name || "A deleted User"}
            </span>{" "}
            {isComment ? "commented" : describeTriage(activity)}
          </>
        ),
        text:
          activity.type.oneofKind === "comment"
            ? activity.type.comment.text
            : activity.type.oneofKind === "triage"
              ? activity.type.triage.reason
              : undefined,
        isComment,
      };
    }
    case "response": {
      const { response } = entry;
      const policyRef = withKind(
        response.responsePolicyRef,
        "risk/v1",
        "ResponsePolicy",
      );
      return {
        icon: Workflow,
        title: (
          <span className="inline-flex flex-wrap items-center gap-x-1">
            {hasRef(policyRef) ? <RefLabel itemRef={policyRef} /> : "A Response Policy"}
            {response.skipReason
              ? `was skipped: ${SKIP_REASON_META[response.skipReason] ?? "Unknown"}`
              : "responded"}
          </span>
        ),
      };
    }
    case "retired":
      return {
        icon: Archive,
        title: `Retired: ${RETIREMENT_META[entry.reason] ?? "Its Detection Rule changed"}`,
      };
    case "raised": {
      const ruleRef = detectionRuleRef(item);
      return {
        icon: Siren,
        title: `Raised by ${ruleRef?.name ?? "its Detection Rule"}`,
      };
    }
  }
};

const Entry = (props: {
  item: RiskP.Detection;
  entry: TimelineItem;
  isLast: boolean;
}) => {
  const { icon: Icon, title, text, isComment } = getEntry(props.item, props.entry);
  return (
    <li className="relative flex gap-3 pb-4 last:pb-0">
      {!props.isLast && (
        <span
          aria-hidden="true"
          className="absolute bottom-0 left-3 top-7 w-px bg-slate-200"
        />
      )}
      <span className="flex size-6 shrink-0 items-center justify-center rounded-full border border-slate-200 bg-slate-50 text-slate-500">
        <Icon size={12} />
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-1 pt-0.5">
        <span className="flex flex-wrap items-baseline gap-x-2 text-xs text-slate-600 [overflow-wrap:anywhere]">
          <span className="min-w-0">{title}</span>
          <span className="text-micro text-slate-400">
            <TimeAgo rfc3339={props.entry.at} />
          </span>
        </span>
        {text && (
          <p
            className={
              isComment
                ? "whitespace-pre-wrap rounded-lg border border-slate-200 bg-white px-3 py-2 text-xs leading-5 text-slate-800 [overflow-wrap:anywhere]"
                : "whitespace-pre-wrap border-l-2 border-slate-200 pl-2 text-xs leading-5 text-slate-700 [overflow-wrap:anywhere]"
            }
          >
            {text}
          </p>
        )}
      </div>
    </li>
  );
};

export const DetectionActivity = (props: { item: RiskP.Detection }) => {
  const query = useDetectionActivity(getResourceRef(props.item));
  const entries = query.data
    ? getTimeline(
        props.item,
        query.data.pages.flatMap((page) => page.items),
        query.hasNextPage,
      )
    : [];

  return (
    <div className="m-4 flex min-w-0 flex-col gap-4">
      <CommentForm item={props.item} />
      {query.isError && <RpcErrorView error={query.error} />}
      {query.isPending && (
        <div className="h-24 animate-pulse rounded-lg bg-slate-100" />
      )}
      {query.data && (
        <ol aria-label="Activity" className="flex min-w-0 flex-col">
          {entries.map((entry, index) => (
            <Entry
              key={entry.key}
              item={props.item}
              entry={entry}
              isLast={index === entries.length - 1}
            />
          ))}
        </ol>
      )}
      {query.hasNextPage && (
        <Button
          variant="default"
          size="compact-xs"
          className="self-center"
          loading={query.isFetchingNextPage}
          onClick={() => query.fetchNextPage()}
        >
          Show earlier activity
        </Button>
      )}
    </div>
  );
};
