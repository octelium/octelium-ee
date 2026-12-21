import { getServiceHostname, getServicePrivateFQDN } from "./services";
import { Service } from "@/apis/accessv1/accessv1";
import { Service_Spec_Mode } from "@/apis/corev1/corev1";
import { match } from "ts-pattern";

const portFlag = (flag: string, port: number | undefined, dflt: number) =>
  port && port !== dflt ? ` ${flag} ${port}` : "";

const hostPort = (host: string, port?: number) =>
  port ? `${host}:${port}` : host;

const getHTTPURL = (host: string, port: number | undefined, tls: boolean) =>
  `${tls ? "https" : "http"}://${port === (tls ? 443 : 80) ? host : hostPort(host, port)}`;

export const getServiceCommands = (svc: Service, domain: string): string[] => {
  const fqdn = getServicePrivateFQDN(svc, domain);
  const port = svc.spec?.port || undefined;
  const tls = !!svc.spec?.isTLS;
  const host =
    tls || !svc.status?.primaryHostname ? fqdn : getServiceHostname(svc);
  const url = getHTTPURL(host, port, tls);

  return match(svc.spec?.type)
    .with(Service_Spec_Mode.HTTP, () => [`curl -i ${url}/`])
    .with(Service_Spec_Mode.WEB, () => [`curl -sI ${url}/`])
    .with(Service_Spec_Mode.LLM, () => [`curl -s ${url}/v1/models`])
    .with(Service_Spec_Mode.POSTGRES, () => [
      `psql -h ${host}${portFlag("-p", port, 5432)}`,
    ])
    .with(Service_Spec_Mode.MYSQL, () => [
      `mysql -h ${host}${portFlag("-P", port, 3306)}`,
    ])
    .with(Service_Spec_Mode.SSH, () => [
      `ssh ${host}${portFlag("-p", port, 22)}`,
    ])
    .with(Service_Spec_Mode.KUBERNETES, () => [
      `octelium config ${svc.metadata?.name}`,
      `KUBECONFIG=~/.kube/${svc.status?.primaryHostname}.${domain} kubectl get pods`,
    ])
    .with(Service_Spec_Mode.GRPC, () => [
      `grpcurl${tls ? "" : " -plaintext"} ${hostPort(host, port ?? (tls ? 443 : 80))} list`,
    ])
    .with(Service_Spec_Mode.DNS, () => [
      `dig @${host}${portFlag("-p", port, 53)} example.com`,
    ])
    .with(Service_Spec_Mode.SOCKS5, () => [
      `curl --socks5-hostname ${hostPort(host, port)} -I https://example.com`,
    ])
    .otherwise(() => []);
};
