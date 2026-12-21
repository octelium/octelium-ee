import { Service } from "@/apis/accessv1/accessv1";
import { Service_Spec_Mode } from "@/apis/corev1/corev1";
import { useNamespaces, useServices } from "@/components/Access/hooks";
import { ServiceTypeIcon } from "@/components/Access/icons";
import {
  DocumentTitle,
  EmptyState,
  ErrorState,
  Note,
  PageHeader,
  RefreshButton,
  SearchInput,
  SkeletonRows,
} from "@/ui";
import { serviceModeLabel } from "@/utils";
import {
  filterServices,
  servicesURL,
  ServiceFilters,
  tokenize,
} from "@/utils/services";
import { Button, Select } from "@mantine/core";
import { Boxes, FilterX, Server, Shapes } from "lucide-react";
import * as React from "react";

import Results from "./Results";
import ServiceRow from "./ServiceRow";

const TYPES = Object.values(Service_Spec_Mode)
  .filter(
    (type): type is Service_Spec_Mode => typeof type === "number" && type > 0,
  )
  .map((type) => ({
    value: Service_Spec_Mode[type],
    label: serviceModeLabel(type),
    type,
  }))
  .sort((a, b) => a.label.localeCompare(b.label));

const ServiceBrowser = (props: {
  subject: string;
  filters: ServiceFilters;
  onChange: (filters: ServiceFilters) => void;
  onSelect?: (service: Service) => void;
}) => {
  const { filters, onChange, subject, onSelect } = props;
  const { q = "", namespace = "", page = 1 } = filters;
  const type = TYPES.find((item) => item.value === filters.type);
  const qry = useServices(namespace, subject, !!subject);
  const namespaces = useNamespaces(subject, !!subject);
  const tokens = React.useMemo(() => tokenize(q), [q]);
  const filtered = React.useMemo(
    () => filterServices(qry.data ?? [], tokens, type?.type),
    [qry.data, tokens, type],
  );
  const names = namespaces.data?.map((item) => item.metadata!.name) ?? [];
  if (namespace && !names.includes(namespace)) names.unshift(namespace);
  const hasFilters = !!(tokens.length || namespace || type);
  const clear = () => onChange({});
  const change = (values: ServiceFilters) =>
    onChange({ ...filters, page: undefined, ...values });

  return (
    <div className="@container min-w-0">
      {!onSelect && (
        <>
          <DocumentTitle title="Services" />
          <PageHeader
            className="flex-row items-start"
            title="Services"
            description="Find a Service, request access or connect with your existing permissions."
            actions={
              <RefreshButton
                loading={qry.isRefetching || namespaces.isRefetching}
                onClick={() => {
                  if (!subject) return;
                  void qry.refetch();
                  void namespaces.refetch();
                }}
              />
            }
          />
        </>
      )}

      <div className="mb-3 flex flex-col gap-2 @3xl:flex-row">
        <SearchInput
          value={q}
          onChange={(value) => change({ q: value })}
          placeholder={
            onSelect ? "Search services" : "Name, type, port or address"
          }
          ariaLabel="Search services"
        />
        <div className="grid gap-2 @sm:grid-cols-[minmax(0,1.3fr)_minmax(0,1fr)] @3xl:w-96">
          <Select
            aria-label="Namespace"
            value={namespace}
            onChange={(value) => change({ namespace: value ?? "" })}
            data={[
              { value: "", label: "All namespaces" },
              ...names.map((name) => ({ value: name, label: name })),
            ]}
            leftSection={<Boxes size={14} aria-hidden />}
            searchable
            allowDeselect={false}
            nothingFoundMessage="No namespaces found"
            className="min-w-0"
          />
          <Select
            aria-label="Service type"
            value={type?.value ?? ""}
            onChange={(value) => change({ type: value ?? "" })}
            data={[{ value: "", label: "All types" }, ...TYPES]}
            leftSection={
              type ? (
                <ServiceTypeIcon serviceType={type.type} size={14} />
              ) : (
                <Shapes size={14} />
              )
            }
            allowDeselect={false}
            className="min-w-0"
          />
        </div>
      </div>

      {namespaces.isError && (
        <Note tone="amber" className="mb-3">
          Could not load namespaces.{" "}
          <button
            type="button"
            className="underline"
            onClick={() => namespaces.refetch()}
          >
            Retry
          </button>
        </Note>
      )}
      {qry.isPending ? (
        <SkeletonRows rows={4} />
      ) : qry.isError ? (
        <ErrorState
          title="Could not load services"
          error={qry.error}
          onRetry={() => qry.refetch()}
        />
      ) : filtered.length === 0 ? (
        <EmptyState
          icon={<Server size={18} />}
          title="No services found"
          description={
            hasFilters
              ? "No services match these filters."
              : "There are no services available in your catalogs."
          }
          action={
            hasFilters && (
              <Button
                variant="default"
                leftSection={<FilterX size={14} />}
                onClick={clear}
              >
                Clear filters
              </Button>
            )
          }
        />
      ) : (
        <Results
          items={filtered}
          label="Service"
          page={page}
          pageSize={onSelect ? 5 : 10}
          onPage={(page) => change({ page })}
        >
          {(service) => {
            const ns = service.status?.namespace;
            const key =
              service.spec?.type && Service_Spec_Mode[service.spec.type];
            return (
              <ServiceRow
                key={service.metadata?.uid || service.metadata?.name}
                service={service}
                tokens={tokens}
                requestable={!onSelect}
                onSelect={onSelect}
                namespaceURL={
                  !onSelect && ns && namespace !== ns
                    ? servicesURL({ ...filters, namespace: ns, page: 1 })
                    : undefined
                }
                typeURL={
                  !onSelect && key && type?.value !== key
                    ? servicesURL({ ...filters, type: key, page: 1 })
                    : undefined
                }
              />
            );
          }}
        </Results>
      )}
    </div>
  );
};

export default ServiceBrowser;
