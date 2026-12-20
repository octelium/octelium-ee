import { Eyebrow } from "@/ui";
import { Pagination } from "@mantine/core";
import type * as React from "react";

const Results = <T,>(props: {
  items: T[];
  label: string;
  page: number;
  onPage: (page: number) => void;
  pageSize?: number;
  className?: string;
  children: (item: T) => React.ReactNode;
}) => {
  const { items, label, pageSize = 10 } = props;
  const total = Math.ceil(items.length / pageSize);
  const page = Math.min(total, Math.max(1, Math.floor(props.page) || 1));
  const start = (page - 1) * pageSize;

  return (
    <div className="flex min-w-0 flex-col gap-2.5">
      <div
        className="flex flex-wrap items-center justify-between gap-2"
        aria-live="polite"
      >
        <Eyebrow>
          {total > 1 &&
            `${start + 1}–${Math.min(start + pageSize, items.length)} of `}
          {items.length.toLocaleString()} {label}
          {items.length !== 1 && "s"}
        </Eyebrow>
        {total > 1 && (
          <Pagination
            size="sm"
            siblings={0}
            total={total}
            value={page}
            onChange={props.onPage}
          />
        )}
      </div>
      <div className={props.className ?? "flex flex-col gap-2"}>
        {items.slice(start, start + pageSize).map(props.children)}
      </div>
    </div>
  );
};

export default Results;
