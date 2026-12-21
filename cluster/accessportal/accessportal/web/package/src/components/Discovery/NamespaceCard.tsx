import { Namespace } from "@/apis/accessv1/accessv1";
import { IconTile } from "@/ui";
import { servicesURL } from "@/utils/services";
import { Boxes, ChevronRight, PanelTop } from "lucide-react";
import { Link } from "react-router";

import HighlightText from "./HighlightText";

const NamespaceCard = (props: {
  name: string;
  metadata?: Namespace["metadata"];
  count?: number;
  tokens: string[];
  onSelect?: () => void;
}) => {
  const { name, metadata, count, tokens } = props;
  const content = (
    <>
      <span className="flex items-start gap-3 px-4 pt-3.5">
        <IconTile>
          <Boxes size={16} strokeWidth={1.9} aria-hidden />
        </IconTile>
        <span className="min-w-0 flex-1">
          <span className="block truncate text-sm font-semibold text-slate-900">
            <HighlightText text={name} tokens={tokens} />
          </span>
          {metadata?.displayName && (
            <span className="block truncate text-xs leading-5 text-slate-500">
              <HighlightText text={metadata.displayName} tokens={tokens} />
            </span>
          )}
        </span>
        <ChevronRight
          size={16}
          className="mt-2 shrink-0 text-slate-400 group-hover:text-slate-700"
          aria-hidden
        />
      </span>
      {metadata?.description && (
        <span className="mt-2.5 line-clamp-2 px-4 text-xs leading-5 text-slate-600 [overflow-wrap:anywhere]">
          <HighlightText text={metadata.description} tokens={tokens} />
        </span>
      )}
      <span className="mt-auto pt-3.5">
        <span className="flex flex-wrap items-center justify-between gap-2 border-t border-slate-100 px-4 py-2.5 text-xs text-slate-600">
          {count !== undefined && (
            <span className="inline-flex items-center gap-1.5 tabular-nums">
              <PanelTop size={13} aria-hidden />
              {count.toLocaleString()} Service{count !== 1 && "s"}
            </span>
          )}
          <span className="font-semibold group-hover:text-slate-900">
            View Services
          </span>
        </span>
      </span>
    </>
  );
  const className =
    "group flex w-full min-w-0 flex-col rounded-xl border border-slate-200 bg-white text-left shadow-card outline-none transition-[border-color,box-shadow] hover:border-slate-300 hover:shadow-raised focus-visible:ring-2 focus-visible:ring-slate-400";

  return props.onSelect ? (
    <button type="button" className={className} onClick={props.onSelect}>
      {content}
    </button>
  ) : (
    <Link className={className} to={servicesURL({ namespace: name })}>
      {content}
    </Link>
  );
};

export default NamespaceCard;
