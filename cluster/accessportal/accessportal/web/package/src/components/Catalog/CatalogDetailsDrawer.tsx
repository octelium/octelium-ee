import * as AccessP from "@/apis/accessv1/accessv1";
import { Button, Drawer, SegmentedControl } from "@mantine/core";
import { Boxes, Server, X } from "lucide-react";
import * as React from "react";

import { useCatalogServices, useNamespaces } from "@/components/Access/hooks";
import NamespaceCard from "@/components/Discovery/NamespaceCard";
import ServiceRow from "@/components/Discovery/ServiceRow";
import Results from "@/components/Discovery/Results";
import {
  countByNamespace,
  filterServices,
  matches,
  tokenize,
} from "@/utils/services";
import {
  Badge,
  EmptyState,
  ErrorState,
  Eyebrow,
  SearchInput,
  MonoValue,
  Note,
  SkeletonRows,
} from "@/ui";
import { formatDuration } from "@/utils";

type CatalogDetailsDrawerProps = {
  catalog?: AccessP.UserCatalog;
  opened: boolean;
  subject?: string;
  onSelect?: () => void;
  onClose: () => void;
};

export const AccessLevelList = (props: { catalog?: AccessP.UserCatalog }) => {
  const levels = props.catalog?.accessLevels ?? [];
  if (levels.length === 0) return null;

  return (
    <div className="flex flex-col gap-2">
      <Eyebrow>Access levels</Eyebrow>
      {levels.map((level) => (
        <div
          key={level.name}
          className="rounded-lg border border-slate-200 bg-white px-3 py-2.5"
        >
          <div className="flex flex-wrap items-center gap-1.5">
            <span className="text-body font-semibold text-slate-800">
              {level.displayName || level.name}
            </span>
            {level.type === AccessP.UserCatalog_AccessLevel_Type.RESTRICTED ? (
              <Badge>Restricted</Badge>
            ) : (
              level.displayName !== "Full access" && <Badge>Full access</Badge>
            )}
            {level.overridesGuardrails && (
              <Badge tone="amber">Overrides guardrails</Badge>
            )}
            {level.maxDuration && (
              <Badge>Up to {formatDuration(level.maxDuration)}</Badge>
            )}
          </div>
          {level.description && (
            <p className="mt-1 text-xs font-normal leading-5 text-slate-600">
              {level.description}
            </p>
          )}
        </div>
      ))}
    </div>
  );
};

const CatalogDetailsDrawer = (props: CatalogDetailsDrawerProps) => {
  const [view, setView] = React.useState<"services" | "namespaces">("services");
  const servicesQuery = useCatalogServices(
    props.opened ? props.catalog?.metadata?.name : undefined,
    props.subject,
  );
  const namespacesQuery = useNamespaces(
    props.subject,
    props.opened && view === "namespaces",
  );
  const [query, setQuery] = React.useState("");
  const [namespace, setNamespace] = React.useState("");
  const [page, setPage] = React.useState(1);
  const tokens = tokenize(query);
  const services = servicesQuery.data ?? [];
  const counts = React.useMemo(
    () => countByNamespace(servicesQuery.data ?? []),
    [servicesQuery.data],
  );
  const metadata = new Map(
    namespacesQuery.data?.map((ns) => [ns.metadata?.name, ns.metadata]),
  );
  const namespaces = [...counts.keys()]
    .sort()
    .filter((name) =>
      matches(tokens, [
        name,
        metadata.get(name)?.displayName,
        metadata.get(name)?.description,
      ]),
    );
  const filtered = filterServices(
    namespace
      ? services.filter((s) => s.status?.namespace === namespace)
      : services,
    tokens,
  );
  const hiddenCount = Math.max(
    0,
    (props.catalog?.totalService ?? 0) - services.length,
  );
  const changeView = (value: string, name = "") => {
    setView(value === "namespaces" ? "namespaces" : "services");
    setQuery("");
    setPage(1);
    setNamespace(name);
  };

  return (
    <Drawer
      opened={props.opened}
      onClose={props.onClose}
      position="right"
      size="min(680px, 100vw)"
      onExitTransitionEnd={() => changeView("services")}
      closeButtonProps={{ "aria-label": "Close catalog" }}
      title={
        props.catalog?.metadata?.displayName || props.catalog?.metadata?.name
      }
      overlayProps={{ backgroundOpacity: 0.3 }}
      transitionProps={{ transition: "slide-left", duration: 200 }}
      styles={{
        title: {
          overflowWrap: "anywhere",
          fontWeight: 600,
          fontSize: "0.9375rem",
          color: "var(--color-slate-900)",
        },
        body: { paddingTop: 0 },
      }}
    >
      <div className="flex min-w-0 flex-col gap-4 [overflow-wrap:anywhere]">
        <div className="rounded-lg border border-slate-200 bg-slate-50 px-3 py-2.5">
          <MonoValue className="border-0 bg-transparent px-0">
            {props.catalog?.metadata?.name}
          </MonoValue>
          <p className="mt-1 text-xs font-normal leading-5 text-slate-600">
            {props.catalog?.metadata?.description ||
              (props.catalog?.allowPartialRequests
                ? "Request the entire catalog or choose individual services."
                : "Approval grants access to all services in this catalog.")}
          </p>
        </div>

        {props.onSelect && (
          <Button fullWidth onClick={props.onSelect}>
            Select this catalog
          </Button>
        )}

        <SegmentedControl
          fullWidth
          value={view}
          aria-label="Catalog contents"
          onChange={(value) => changeView(value)}
          data={[
            { value: "services", label: "Services" },
            { value: "namespaces", label: "Namespaces" },
          ]}
        />

        <SearchInput
          value={query}
          onChange={(value) => {
            setQuery(value);
            setPage(1);
          }}
          placeholder={
            view === "services"
              ? "Search services in this catalog"
              : "Search namespaces in this catalog"
          }
        />
        {namespace && (
          <Button
            variant="default"
            size="xs"
            className="max-w-full self-start"
            rightSection={<X size={14} />}
            aria-label="Clear namespace filter"
            onClick={() => changeView("services")}
          >
            {namespace}
          </Button>
        )}
        {hiddenCount > 0 && servicesQuery.isSuccess && (
          <Note>
            {hiddenCount} additional service{hiddenCount !== 1 && "s"} could not
            be displayed.
          </Note>
        )}
        {servicesQuery.isLoading ? (
          <SkeletonRows rows={4} />
        ) : servicesQuery.isError ? (
          <ErrorState
            title="Could not load catalog contents"
            error={servicesQuery.error}
            onRetry={() => servicesQuery.refetch()}
          />
        ) : view === "services" && filtered.length > 0 ? (
          <Results
            items={filtered}
            label="Service"
            page={page}
            onPage={setPage}
          >
            {(service) => (
              <ServiceRow
                key={service.metadata?.name}
                service={service}
                tokens={tokens}
              />
            )}
          </Results>
        ) : view === "namespaces" && namespaces.length > 0 ? (
          <Results
            items={namespaces}
            label="Namespace"
            page={page}
            onPage={setPage}
          >
            {(name) => (
              <NamespaceCard
                key={name}
                name={name}
                count={counts.get(name)}
                metadata={metadata.get(name)}
                tokens={tokens}
                onSelect={() => changeView("services", name)}
              />
            )}
          </Results>
        ) : (
          <EmptyState
            icon={
              view === "services" ? <Server size={18} /> : <Boxes size={18} />
            }
            title={
              tokens.length
                ? `No matching ${view}`
                : `No visible ${view} in this catalog`
            }
          />
        )}
        <AccessLevelList catalog={props.catalog} />
      </div>
    </Drawer>
  );
};

export default CatalogDetailsDrawer;
