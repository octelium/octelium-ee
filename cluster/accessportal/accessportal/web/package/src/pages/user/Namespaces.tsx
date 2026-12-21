import { useNamespaces } from "@/components/Access/hooks";
import NamespaceCard from "@/components/Discovery/NamespaceCard";
import Results from "@/components/Discovery/Results";
import {
  DocumentTitle,
  EmptyState,
  ErrorState,
  PageHeader,
  RefreshButton,
  SearchInput,
  SkeletonRows,
} from "@/ui";
import { useAppSelector } from "@/utils/hooks";
import { matches, tokenize } from "@/utils/services";
import { Button } from "@mantine/core";
import { Boxes } from "lucide-react";
import { useSearchParams } from "react-router";

const Namespaces = () => {
  const [params, setParams] = useSearchParams();
  const subject = useAppSelector(
    (state) => state.settings.status?.user?.metadata?.name,
  );
  const namespaces = useNamespaces(subject, !!subject);
  const query = params.get("q") ?? "";
  const tokens = tokenize(query);
  const items = (namespaces.data ?? []).filter(({ metadata }) =>
    matches(tokens, [
      metadata?.name,
      metadata?.displayName,
      metadata?.description,
    ]),
  );

  return (
    <div className="min-w-0">
      <DocumentTitle title="Namespaces" />
      <PageHeader
        className="flex-row items-start"
        title="Namespaces"
        description="Browse your namespaces and see the services in each one."
        actions={
          <RefreshButton
            loading={namespaces.isRefetching}
            onClick={() => {
              if (!subject) return;
              void namespaces.refetch();
            }}
          />
        }
      />
      <SearchInput
        className="mb-4"
        value={query}
        onChange={(q) =>
          setParams(q ? { q } : {}, { replace: true, preventScrollReset: true })
        }
        placeholder="Search by name or description"
        ariaLabel="Search namespaces"
      />
      {namespaces.isPending ? (
        <SkeletonRows rows={4} />
      ) : namespaces.isError ? (
        <ErrorState
          title="Could not load namespaces"
          error={namespaces.error}
          onRetry={() => namespaces.refetch()}
        />
      ) : items.length === 0 ? (
        <EmptyState
          icon={<Boxes size={18} />}
          title={
            tokens.length ? "No matching namespaces" : "No namespaces available"
          }
          action={
            tokens.length > 0 && (
              <Button variant="default" onClick={() => setParams({})}>
                Clear search
              </Button>
            )
          }
        />
      ) : (
        <Results
          items={items}
          label="Namespace"
          page={Number(params.get("page"))}
          onPage={(page) => setParams({ q: query, page: String(page) })}
          pageSize={12}
          className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3"
        >
          {({ metadata,status }) => (
            <NamespaceCard
              key={metadata!.name}
              name={metadata!.name}
              metadata={metadata}
              tokens={tokens}
              count={status?.totalService}
            />
          )}
        </Results>
      )}
    </div>
  );
};

export default Namespaces;
