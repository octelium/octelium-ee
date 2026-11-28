import * as CoreP from "@/apis/corev1/corev1";
import Label from "@/components/Label";
import TimeAgo from "@/components/TimeAgo";
import { ResourceMainInfo } from "@/pages/utils/types";
import { FileCog, History } from "lucide-react";

export const MainInfo = (props: { item: CoreP.Config }): ResourceMainInfo => {
  const { item } = props;
  const md = item.metadata;

  return {
    items: [
      {
        label: "Data",
        primary: true,
        icon: FileCog,
        value: <Label>Not returned by API</Label>,
        hint: "Non-sensitive configuration content. Use Configure to replace the stored data.",
      },
      {
        label: "Last changed",
        primary: true,
        icon: History,
        value: <TimeAgo rfc3339={md?.updatedAt ?? md?.createdAt} />,
      },
    ],
  };
};
