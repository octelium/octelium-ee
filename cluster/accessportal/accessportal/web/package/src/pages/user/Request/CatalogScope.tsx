import { Catalog_Spec_Membership, UserCatalog } from "@/apis/accessv1/accessv1";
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
  serviceName?: string;
  onChangeCatalog?: () => void;
  subset?: string[];
  onChange: (subset?: string[]) => void;
}) => {
  const { catalog, subset, fixed } = props;
  const [opened, setOpened] = React.useState(false);
  const [adding, setAdding] = React.useState(false);
  const anchor = props.serviceName;
  const showPicker =
    subset && !fixed && (!anchor || adding || subset.length > 1);
  const services = useCatalogServices(
    showPicker ? catalog.metadata?.name : undefined,
    props.subject,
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
        {props.onChangeCatalog && (
          <Button
            variant="subtle"
            color="gray"
            size="xs"
            onClick={props.onChangeCatalog}
          >
            Change catalog
          </Button>
        )}
        <Button
          variant="default"
          size="xs"
          onClick={() => setOpened(true)}
          leftSection={<PanelRightOpen size={14} />}
        >
          View contents
        </Button>
      </div>
      {!subset && (
        <Note tone={props.serviceName ? "amber" : "slate"}>
          {props.serviceName
            ? "This request covers the entire catalog. It may grant access to more services than you selected."
            : "This request covers the entire catalog."}
          {catalog.membership === Catalog_Spec_Membership.DYNAMIC &&
            " Access can include services added to its namespaces later."}
        </Note>
      )}
      {catalog.allowPartialRequests && !fixed && (
        <SegmentedControl
          aria-label="Catalog scope"
          fullWidth
          value={subset ? "subset" : "all"}
          onChange={(value) =>
            props.onChange(
              value === "subset"
                ? props.serviceName
                  ? [props.serviceName]
                  : []
                : undefined,
            )
          }
          data={[
            { value: "all", label: "Entire catalog" },
            {
              value: "subset",
              label:
                anchor && subset?.length === 1
                  ? "This service only"
                  : "Select services",
            },
          ]}
        />
      )}
      {subset &&
        (fixed ? (
          <Note>Selected services only: {subset.join(", ")}</Note>
        ) : !showPicker ? (
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-slate-600 [overflow-wrap:anywhere]">
            <span>Only {anchor} is included.</span>
            {catalog.totalService !== 1 && (
              <Button
                variant="default"
                size="compact-xs"
                onClick={() => setAdding(true)}
              >
                Add services
              </Button>
            )}
          </div>
        ) : services.isError ? (
          <ErrorState
            title="Could not load catalog services"
            error={services.error}
            onRetry={() => services.refetch()}
          />
        ) : (
          <MultiSelect
            label={anchor ? "Additional services" : "Selected services"}
            placeholder={
              services.isPending
                ? "Loading services…"
                : "Search or select services"
            }
            searchable
            disabled={services.isPending}
            nothingFoundMessage="No matching services"
            data={
              services.data
                ?.filter((item) => item.metadata?.name !== anchor)
                .map(({ metadata }) => ({
                  value: metadata!.name,
                  label: metadata?.displayName
                    ? `${metadata.displayName} (${metadata.name})`
                    : metadata!.name,
                })) ?? []
            }
            value={subset.filter((name) => name !== anchor)}
            onChange={(values) =>
              props.onChange(anchor ? [anchor, ...values] : values)
            }
            description={anchor ? anchor + " is already included." : undefined}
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
