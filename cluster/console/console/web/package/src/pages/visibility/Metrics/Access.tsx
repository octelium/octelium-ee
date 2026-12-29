import { Deferred } from "@/components/Dashboard/components";
import AccessTiles from "@/components/Metrics/AccessTiles";
import Attention from "@/components/Metrics/Attention";
import { Decisions } from "@/components/Metrics/decisions";
import ServicesTable from "@/components/Metrics/ServicesTable";
import { Traffic, Upstreams } from "@/components/Metrics/traffic";

const DENIED_LOGS = "/visibility/accesslogs?status=DENIED";

const Access = () => (
  <>
    <Deferred eager>
      <AccessTiles kind="cluster" logs={DENIED_LOGS} />
    </Deferred>
    <Deferred eager>
      <Decisions
        description="What was allowed and denied over all Services"
        logs={DENIED_LOGS}
      />
    </Deferred>
    <Deferred eager>
      <Attention />
    </Deferred>
    <Deferred height={420}>
      <ServicesTable />
    </Deferred>
    <Deferred height={620}>
      <Traffic kind="cluster" />
    </Deferred>
    <Deferred height={360}>
      <Upstreams serviceLinks />
    </Deferred>
  </>
);

export default Access;
