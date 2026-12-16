import { Condition } from "@/apis/corev1/corev1";

const GROUP_TEXT = {
  all: "All of",
  any: "Any of",
  none: "None of",
};

const Code = (props: { children: React.ReactNode }) => (
  <code className="text-xs leading-5 text-slate-700 [overflow-wrap:anywhere]">
    {props.children}
  </code>
);

const getChildren = (type: Condition["type"]) => {
  switch (type.oneofKind) {
    case "all":
      return type.all.of;
    case "any":
      return type.any.of;
    case "none":
      return type.none.of;
    default:
      return [];
  }
};

export const ConditionView = (props: {
  condition: Condition;
}): React.ReactElement => {
  const type = props.condition.type;
  switch (type.oneofKind) {
    case "match":
      return <Code>{type.match}</Code>;
    case "not":
      return <Code>not ({type.not})</Code>;
    case "matchAny":
      return <span>{type.matchAny ? "Always" : "Never"}</span>;
    case "all":
    case "any":
    case "none":
      return (
        <span className="flex min-w-0 flex-col gap-1">
          <span className="text-micro font-semibold text-slate-500">
            {GROUP_TEXT[type.oneofKind]}
          </span>
          <span className="flex min-w-0 flex-col gap-1 border-l-2 border-slate-200 pl-2.5">
            {getChildren(type).map((child, index) => (
              <ConditionView key={index} condition={child} />
            ))}
          </span>
        </span>
      );
    default:
      return <span className="text-slate-500">Not set</span>;
  }
};
