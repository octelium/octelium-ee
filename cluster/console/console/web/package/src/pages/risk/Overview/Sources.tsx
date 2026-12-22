import { Panel } from "@/components/Dashboard/components";
import TimeAgo from "@/components/TimeAgo";
import { Database } from "lucide-react";
import { EVENT_KIND_META } from "../common";
import { useEngineStatus } from "./queries";

const Sources = () => {
  const status = useEngineStatus();
  const sources = status.data?.sources ?? [];

  return (
    <Panel
      icon={Database}
      title="Log sources"
      description="How far the logs of the Cluster have been read"
    >
      {status.isLoading ? (
        <div className="h-24 motion-safe:animate-pulse rounded-lg bg-slate-100" />
      ) : sources.length === 0 ? (
        <span className="text-xs text-slate-500">
          {status.isError
            ? "The log sources could not be loaded."
            : "No log source has been read yet."}
        </span>
      ) : (
        <div className="min-w-0 overflow-x-auto">
          <table className="w-full min-w-[620px] text-left text-xs">
            <thead className="text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
              <tr>
                <th className="py-1.5 pr-3 font-semibold">Source</th>
                <th className="py-1.5 pr-3 font-semibold">Read through</th>
                <th className="py-1.5 pr-3 font-semibold">Backlog</th>
                <th className="py-1.5 pr-3 font-semibold">Events</th>
                <th className="py-1.5 font-semibold">Gaps</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100">
              {sources.map((source) => (
                <tr key={source.kind} className="align-top">
                  <td className="py-2 pr-3">
                    <span className="flex flex-col gap-0.5">
                      <span className="font-semibold text-slate-800">
                        {EVENT_KIND_META[source.kind]?.label ?? "Logs"}
                      </span>
                      {source.lastError && (
                        <span className="text-micro text-red-700 [overflow-wrap:anywhere]">
                          {source.lastError}
                        </span>
                      )}
                    </span>
                  </td>
                  <td className="whitespace-nowrap py-2 pr-3 text-slate-600">
                    {source.readThrough ? (
                      <TimeAgo rfc3339={source.readThrough} />
                    ) : (
                      "—"
                    )}
                  </td>
                  <td className="py-2 pr-3">
                    {source.isCaughtUp ? (
                      <span className="font-semibold text-emerald-700">
                        Caught up
                      </span>
                    ) : (
                      <span className="font-semibold text-amber-700">
                        ~{Number(source.pendingCount).toLocaleString()} logs
                      </span>
                    )}
                  </td>
                  <td className="py-2 pr-3 tabular-nums text-slate-700">
                    {Number(source.eventCount).toLocaleString()}
                  </td>
                  <td className="py-2">
                    {source.gaps.length === 0 ? (
                      <span className="text-slate-400">None</span>
                    ) : (
                      <span className="font-semibold text-amber-700">
                        {source.gaps.length} · last{" "}
                        <TimeAgo rfc3339={source.gaps[0].to} />
                      </span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Panel>
  );
};

export default Sources;
