import { CHART_INK, seriesColor, STATUS_COLORS } from "@/utils/charts/palette";

export const statusColor = (key: string): string | undefined => {
  switch (key) {
    case "ALLOWED":
    case "SUCCESS":
      return STATUS_COLORS.good;
    case "REJECTED":
      return STATUS_COLORS.warning;
    case "DENIED":
    case "FAILURE":
      return STATUS_COLORS.critical;
    case "CANCELLED":
      return CHART_INK.muted;
    case "p50":
      return seriesColor(1);
    case "p95":
      return seriesColor(0);
    case "p99":
      return seriesColor(4);
    default:
      return undefined;
  }
};
