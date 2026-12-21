import type { Condition } from "@/apis/corev1/corev1";
import ItemMessage from "@/components/ItemMessage";
import { useListKeys } from "@/utils/forms";
import { ActionIcon, Tooltip } from "@mantine/core";
import { ArrowDown, ArrowUp, Trash2 } from "lucide-react";
import type * as React from "react";
import Cond from "./index";
import type { CELContext } from "./celContext";

export const RuleList = <T extends { condition?: Condition }>(props: {
  title: string;
  description: string;
  context: CELContext;
  requireCondition?: boolean;
  items: T[];
  create: () => T;
  onChange: (items: T[]) => void;
  children: (item: T, onChange: (item: T) => void) => React.ReactNode;
}) => {
  const rows = useListKeys();

  const move = (index: number, direction: number) => {
    const next = [...props.items];
    const target = index + direction;
    [next[index], next[target]] = [next[target], next[index]];
    rows.move("rules", index, target);
    props.onChange(next);
  };

  return (
    <ItemMessage
      title={props.title}
      description={props.description}
      obj={props.items}
      isList
      onAddListItem={() => props.onChange([...props.items, props.create()])}
    >
      <div className="space-y-3">
        {props.items.map((item, index) => {
          const update = (next: T) =>
            props.onChange(props.items.map((value, i) => i === index ? next : value));
          return (
            <div key={rows.keyAt("rules", index)} className="min-w-0 rounded-lg border border-slate-200 bg-slate-50/60 p-3 sm:p-4">
              <div className="mb-3 flex items-center justify-between gap-3">
                <span className="text-xs font-semibold text-slate-600">Rule {index + 1}</span>
                <div className="flex items-center gap-1">
                  <Tooltip label="Move up" withArrow>
                    <ActionIcon type="button" variant="subtle" color="gray" size="sm" aria-label={`Move rule ${index + 1} up`} disabled={index === 0} onClick={() => move(index, -1)}>
                      <ArrowUp size={13} />
                    </ActionIcon>
                  </Tooltip>
                  <Tooltip label="Move down" withArrow>
                    <ActionIcon type="button" variant="subtle" color="gray" size="sm" aria-label={`Move rule ${index + 1} down`} disabled={index === props.items.length - 1} onClick={() => move(index, 1)}>
                      <ArrowDown size={13} />
                    </ActionIcon>
                  </Tooltip>
                  <Tooltip label="Remove rule" withArrow>
                    <ActionIcon type="button" variant="subtle" color="red" size="sm" aria-label={`Remove rule ${index + 1}`} onClick={() => {
                      rows.removeAt("rules", index);
                      props.onChange(props.items.filter((_, i) => i !== index));
                    }}>
                      <Trash2 size={13} />
                    </ActionIcon>
                  </Tooltip>
                </div>
              </div>
              {props.children(item, update)}
              <Cond
                item={item.condition}
                context={props.context}
                requiredFor={props.requireCondition ? `${props.title}, rule ${index + 1}` : undefined}
                onChange={(condition) => update({ ...item, condition })}
              />
            </div>
          );
        })}
      </div>
    </ItemMessage>
  );
};
