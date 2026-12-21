import { Service } from "@/apis/accessv1/accessv1";
import { ServiceFilters } from "@/utils/services";
import ServiceBrowser from "@/components/Discovery/ServiceBrowser";
import * as React from "react";

const ServicePicker = (props: {
  subject: string;
  onChange: (service: Service) => void;
}) => {
  const [filters, setFilters] = React.useState<ServiceFilters>({});

  return (
    <ServiceBrowser
      subject={props.subject}
      filters={filters}
      onChange={setFilters}
      onSelect={props.onChange}
    />
  );
};

export default ServicePicker;
