import { servicesURL } from "@/utils/services";
import ServiceBrowser from "@/components/Discovery/ServiceBrowser";
import { useAppSelector } from "@/utils/hooks";
import { useNavigate, useSearchParams } from "react-router";

const Services = () => {
  const [params] = useSearchParams();
  const navigate = useNavigate();
  const subject = useAppSelector(
    (state) => state.settings.status?.user?.metadata?.name,
  );
  const q = params.get("q") ?? "";

  return (
    <ServiceBrowser
      subject={subject ?? ""}
      filters={{
        q,
        namespace: params.get("namespace") ?? "",
        type: params.get("type") ?? "",
        page: Number(params.get("page")),
      }}
      onChange={(filters) =>
        navigate(servicesURL(filters), {
          replace: filters.q !== q,
          preventScrollReset: true,
        })
      }
    />
  );
};

export default Services;
