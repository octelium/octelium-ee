import { seriesColor, useChartColorScheme } from "@/utils/charts/palette";
import { Tooltip } from "@mantine/core";
import { getPeak, MatchHour } from "./matches";

const timeText = (date: Date) =>
  date.toLocaleString(undefined, {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });

const matchText = (count: number) =>
  `${count.toLocaleString()} ${count === 1 ? "match" : "matches"}`;

export const MatchHours = (props: { hours: MatchHour[] }) => {
  useChartColorScheme();
  const { hours } = props;
  const peak = getPeak(hours);

  return (
    <span className="flex w-full min-w-0 max-w-xl flex-col gap-1">
      <span className="flex h-14 items-end gap-0.5 border-b border-slate-200" aria-hidden="true">
        {hours.map((hour) => (
          <Tooltip
            key={hour.startAt.getTime()}
            label={`${matchText(hour.count)} · ${timeText(hour.startAt)}`}
            withArrow
          >
            <span className="group flex h-full min-w-0 flex-1 items-end justify-center">
              {hour.count > 0 && (
                <span
                  className="block min-h-[3px] w-full max-w-6 rounded-t transition-opacity duration-150 group-hover:opacity-75"
                  style={{
                    height: `${(hour.count / peak) * 100}%`,
                    backgroundColor: seriesColor(0),
                  }}
                />
              )}
            </span>
          </Tooltip>
        ))}
      </span>
      <span className="flex flex-wrap justify-between gap-x-3 text-micro font-normal text-slate-500">
        <span>{timeText(hours[0].startAt)}</span>
        <span>{timeText(hours[hours.length - 1].startAt)}</span>
      </span>
      <ul className="sr-only">
        {hours
          .filter((hour) => hour.count > 0)
          .map((hour) => (
            <li key={hour.startAt.getTime()}>
              {timeText(hour.startAt)}: {matchText(hour.count)}
            </li>
          ))}
      </ul>
    </span>
  );
};
