import CatalogBrowser from "@/components/Catalog/CatalogBrowser";
import { useAppSelector } from "@/utils/hooks";

const Catalogs = () => {
  const subject = useAppSelector(
    (state) => state.settings.status?.user?.metadata?.name,
  );
  return <CatalogBrowser subject={subject ?? ""} />;
};

export default Catalogs;
