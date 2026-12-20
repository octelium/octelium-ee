import { UserCatalog } from "@/apis/accessv1/accessv1";
import { useCatalogServices } from "@/components/Access/hooks";
import CatalogDetailsDrawer from "@/components/Catalog/CatalogDetailsDrawer";
import { ErrorState, Note } from "@/ui";
import { Button, MultiSelect, SegmentedControl } from "@mantine/core";
import { PanelRightOpen } from "lucide-react";
import * as React from "react";

const CatalogScope = (props: {
  catalog: UserCatalog;
  subject: string;
  fixed: boolean;
  subset?: string[];
  onChange: (subset?: string[]) => void;
}) => {
  const { catalog, subset, fixed } = props;
  const [opened, setOpened] = React.useState(false);
  const services = useCatalogServices(
    subset && !fixed ? catalog.metadata?.name : undefined,
  );

  return (
    <div className="flex min-w-0 flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-slate-200 bg-slate-50 p-3">
        <div className="min-w-0">
          <p className="truncate text-sm font-semibold text-slate-900">
            {catalog.metadata?.displayName || catalog.metadata?.name}
          </p>
          <p className="mt-1 text-xs text-slate-600">
            {catalog.totalService} service{catalog.totalService !== 1 && "s"}
          </p>
        </div>
        <Button
          variant="default"
          size="xs"
          onClick={() => setOpened(true)}
          leftSection={<PanelRightOpen size={14} />}
        >
          View contents
        </Button>
      </div>
      {catalog.allowPartialRequests && !fixed && (
        <SegmentedControl
          aria-label="Catalog scope"
          fullWidth
          value={subset ? "subset" : "all"}
          onChange={(value) =>
            props.onChange(value === "subset" ? [] : undefined)
          }
          data={[
            { value: "all", label: "Entire catalog" },
            { value: "subset", label: "Select services" },
          ]}
        />
      )}
      {subset &&
        (fixed ? (
          <Note>Selected services only: {subset.join(", ")}</Note>
        ) : services.isError ? (
          <ErrorState
            title="Could not load catalog services"
            error={services.error}
            onRetry={() => services.refetch()}
          />
        ) : (
          <MultiSelect
            label="Selected services"
            placeholder={
              services.isPending
                ? "Loading services…"
                : "Search or select services"
            }
            searchable
            disabled={services.isPending}
            nothingFoundMessage="No matching services"
            data={
              services.data?.map(({ metadata }) => ({
                value: metadata!.name,
                label: metadata?.displayName
                  ? `${metadata.displayName} (${metadata.name})`
                  : metadata!.name,
              })) ?? []
            }
            value={subset}
            onChange={props.onChange}
          />
        ))}
      <CatalogDetailsDrawer
        subject={props.subject}
        catalog={catalog}
        opened={opened}
        onClose={() => setOpened(false)}
      />
    </div>
  );
};

export default CatalogScope;
