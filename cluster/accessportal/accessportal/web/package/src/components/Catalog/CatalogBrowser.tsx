import { UserCatalog } from "@/apis/accessv1/accessv1";
import { useCatalogs } from "@/components/Access/hooks";
import Results from "@/components/Discovery/Results";
import {
  Badge,
  DocumentTitle,
  EmptyState,
  ErrorState,
  IconTile,
  PageHeader,
  RefreshButton,
  SearchInput,
  SkeletonRows,
} from "@/ui";
import { useAppSelector } from "@/utils/hooks";
import { matches, tokenize } from "@/utils/services";
import { Button } from "@mantine/core";
import { Layers, PanelRightOpen } from "lucide-react";
import * as React from "react";
import { Link, useNavigate } from "react-router";

import CatalogDetailsDrawer from "./CatalogDetailsDrawer";

const requestURL = (catalog: UserCatalog) =>
  `/user/new?catalogRef.name=${encodeURIComponent(catalog.metadata!.name)}`;

const CatalogBrowser = (props: {
  subject: string;
  onSelect?: (catalog: UserCatalog) => void;
}) => {
  const { subject, onSelect } = props;
  const navigate = useNavigate();
  const self = useAppSelector(
    (state) => state.settings.status?.user?.metadata?.name,
  );
  const catalogs = useCatalogs(subject, !!subject);
  const [query, setQuery] = React.useState("");
  const [page, setPage] = React.useState(1);
  const [details, setDetails] = React.useState<UserCatalog>();
  const tokens = tokenize(query);
  const filtered = (catalogs.data ?? []).filter(({ metadata, accessLevels }) =>
    matches(tokens, [
      metadata?.name,
      metadata?.displayName,
      metadata?.description,
      ...accessLevels.map((level) => level.displayName || level.name),
    ]),
  );

  return (
    <div className="@container min-w-0">
      {!onSelect && (
        <>
          <DocumentTitle title="Access Catalogs" />
          <PageHeader
            className="flex-row items-start"
            title="Access Catalogs"
            description="Explore groups of services and the access levels you can request."
            actions={
              <RefreshButton
                loading={catalogs.isRefetching}
                onClick={() => subject && catalogs.refetch()}
              />
            }
          />
        </>
      )}
      <SearchInput
        className="mb-3"
        value={query}
        onChange={(value) => {
          setQuery(value);
          setPage(1);
        }}
        placeholder="Search catalogs"
        ariaLabel="Search catalogs"
      />
      {catalogs.isPending ? (
        <SkeletonRows rows={3} />
      ) : catalogs.isError ? (
        <ErrorState
          title="Could not load catalogs"
          error={catalogs.error}
          onRetry={() => catalogs.refetch()}
        />
      ) : !filtered.length ? (
        <EmptyState
          icon={<Layers size={18} />}
          title={
            tokens.length ? "No matching catalogs" : "No catalogs available"
          }
          description={
            tokens.length
              ? "Try a different search term."
              : "There are no catalogs you can currently request."
          }
        />
      ) : (
        <Results
          items={filtered}
          label="Catalog"
          page={page}
          onPage={setPage}
          pageSize={onSelect ? 5 : 10}
        >
          {(catalog) => {
            const { metadata, viewer, totalService, accessLevels } = catalog;
            const name = metadata!.name;
            const title = metadata?.displayName || name;

            return (
              <div
                key={name}
                className="flex min-w-0 flex-col gap-3 rounded-xl border border-slate-200 bg-white p-3 shadow-card transition-colors hover:border-slate-300 @xl:flex-row @xl:items-center"
              >
                <button
                  type="button"
                  onClick={() =>
                    onSelect ? onSelect(catalog) : setDetails(catalog)
                  }
                  className="flex min-w-0 flex-1 items-start gap-3 rounded-md text-left outline-none focus-visible:ring-2 focus-visible:ring-slate-400"
                >
                  <IconTile>
                    <Layers size={16} />
                  </IconTile>
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-sm font-semibold text-slate-900">
                      {title}
                    </span>
                    {title !== name && (
                      <span className="block truncate font-mono text-xs text-slate-500">
                        {name}
                      </span>
                    )}
                    {metadata?.description && (
                      <span className="mt-1 line-clamp-2 text-xs leading-5 text-slate-600 [overflow-wrap:anywhere]">
                        {metadata.description}
                      </span>
                    )}
                    <span className="mt-2 flex flex-wrap items-center gap-1.5">
                      <Badge>
                        {totalService} service{totalService !== 1 && "s"}
                      </Badge>
                      {accessLevels.length > 1 && (
                        <Badge>{accessLevels.length} access levels</Badge>
                      )}
                      {catalog.allowPartialRequests && (
                        <Badge>Partial requests</Badge>
                      )}
                      {self === subject && viewer?.activeRequestRef && (
                        <Badge tone="emerald">Active grant</Badge>
                      )}
                      {self === subject && viewer?.pendingRequestRef && (
                        <Badge tone="amber">Pending request</Badge>
                      )}
                    </span>
                  </span>
                </button>
                <div className="flex flex-wrap gap-2">
                  <Button
                    type="button"
                    variant="default"
                    size="xs"
                    aria-label={`View the contents of ${title}`}
                    onClick={() => setDetails(catalog)}
                    leftSection={<PanelRightOpen size={14} />}
                    className="flex-auto @xl:flex-none"
                  >
                    View contents
                  </Button>
                  {onSelect ? (
                    <Button
                      type="button"
                      size="xs"
                      onClick={() => onSelect(catalog)}
                    >
                      Select
                    </Button>
                  ) : (
                    <Button
                      component={Link}
                      to={requestURL(catalog)}
                      size="xs"
                      className="flex-auto @xl:flex-none"
                    >
                      Request access
                    </Button>
                  )}
                </div>
              </div>
            );
          }}
        </Results>
      )}

      <CatalogDetailsDrawer
        subject={subject}
        catalog={details}
        opened={!!details}
        onClose={() => setDetails(undefined)}
        onSelect={() => {
          if (!details) return;
          if (onSelect) onSelect(details);
          else navigate(requestURL(details));
          setDetails(undefined);
        }}
      />
    </div>
  );
};

export default CatalogBrowser;
