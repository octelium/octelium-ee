import * as EnterpriseP from "@/apis/enterprisev1/enterprisev1";
import { twMerge } from "@/lib/utils";
import {
  Aside,
  Bullet,
  Bullets,
  Code,
  CodeBlock,
  Faq,
  FlowDiagram,
  P,
  Strong,
  Table,
} from "@/pages/access/Integration/Guide/blocks";
import {
  ExternalLink,
  Fields,
} from "@/pages/enterprise/DirectoryProvider/Guide/shared";
import { SegmentedControl } from "@mantine/core";
import {
  AlertTriangle,
  ArrowUpRight,
  BookOpen,
  Boxes,
  Check,
  CircleDashed,
  Clock3,
  Hand,
  KeyRound,
  LifeBuoy,
  MinusCircle,
  RotateCcw,
  Send,
  ShieldCheck,
} from "lucide-react";
import * as React from "react";
import { describeFilter } from "./filter";
import {
  getNotificationPresentation,
  KeyState,
  RETRY_SCHEDULE,
  State,
  useSigningKeys,
} from "./state";

type Summary = EnterpriseP.GetNotificationSummaryResponse;

type StepStatus = "done" | "attention" | "todo" | "manual";

type Step = {
  id: string;
  title: string;
  summary: string;
  status: StepStatus;
  statusLabel?: string;
  optional?: boolean;
  body: React.ReactNode;
};

const STATUS_META: Record<
  StepStatus,
  { label: string; className: string; icon: React.ReactNode; dot: string }
> = {
  done: {
    label: "Done",
    className: "border-emerald-200 bg-emerald-50 text-emerald-700",
    icon: <Check size={13} strokeWidth={3} />,
    dot: "border-emerald-300 bg-emerald-500 text-white",
  },
  attention: {
    label: "Needs attention",
    className: "border-amber-200 bg-amber-50 text-amber-700",
    icon: <AlertTriangle size={12} strokeWidth={2.5} />,
    dot: "border-amber-300 bg-amber-50 text-amber-700",
  },
  todo: {
    label: "To do",
    className: "border-slate-200 bg-white text-slate-600",
    icon: <CircleDashed size={12} strokeWidth={2.5} />,
    dot: "border-slate-300 bg-white text-slate-500",
  },
  manual: {
    label: "In your receiver",
    className: "border-blue-200 bg-blue-50 text-blue-700",
    icon: <Hand size={12} strokeWidth={2.4} />,
    dot: "border-blue-200 bg-blue-50 text-blue-700",
  },
};

const DOCS = [
  {
    label: "Standard Webhooks",
    href: "https://github.com/standard-webhooks/standard-webhooks/blob/main/spec/standard-webhooks.md",
  },
  {
    label: "CloudEvents JSON format",
    href: "https://github.com/cloudevents/spec/blob/main/cloudevents/formats/json-format.md",
  },
];

const ENDPOINT_PLACEHOLDER = "ep_<Notification UID>";
const KEY_PLACEHOLDER = "whpk_<primary public key>";

type Sample = { install: string; code: string; language: string };

const getSamples = (endpointID: string, keys: string[]) => {
  const goKeys = keys.map((key) => `"${key}"`).join(", ");
  const jsKeys = keys.map((key) => `"${key}"`).join(", ");
  return {
    Go: {
      language: "Go",
      install:
        "go get github.com/standard-webhooks/standard-webhooks/libraries@v1.4.2",
      code: `package main

import (
	"io"
	"net/http"

	standardwebhooks "github.com/standard-webhooks/standard-webhooks/libraries/go"
)

func main() {
	wh, err := standardwebhooks.NewWebhookAsymmetric("${endpointID}", []string{${goKeys}})
	if err != nil {
		panic(err)
	}

	http.HandleFunc("POST /octelium", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
			return
		}
		if err := wh.Verify(body, r.Header); err != nil {
			http.Error(w, "invalid signature", http.StatusUnauthorized)
			return
		}
		enqueue(r.Header.Get("webhook-id"), body)
		w.WriteHeader(http.StatusNoContent)
	})

	http.ListenAndServe(":8080", nil)
}`,
    },
    "Node.js": {
      language: "JavaScript",
      install: "npm install standardwebhooks@^1.4.2 express",
      code: `import express from "express";
import { WebhookAsymmetric } from "standardwebhooks";

const wh = new WebhookAsymmetric("${endpointID}", [${jsKeys}]);
const app = express();

app.post("/octelium", express.raw({ type: "*/*", limit: "1mb" }), (req, res) => {
  let event;
  try {
    event = wh.verify(req.body, req.headers);
  } catch {
    return res.status(401).end();
  }
  enqueue(req.headers["webhook-id"], event);
  res.status(204).end();
});

app.listen(8080);`,
    },
    Python: {
      language: "Python",
      install: "pip install 'standardwebhooks[asymmetric]>=1.4.2' flask",
      code: `from flask import Flask, abort, request
from standardwebhooks import WebhookAsymmetric, WebhookVerificationError

wh = WebhookAsymmetric("${endpointID}", [${jsKeys}])
app = Flask(__name__)


@app.post("/octelium")
def octelium():
    try:
        event = wh.verify(request.get_data(), dict(request.headers))
    except WebhookVerificationError:
        abort(401)
    enqueue(request.headers["webhook-id"], event)
    return "", 204`,
    },
    "Go (no library)": {
      language: "Go",
      install: "",
      code: `func verifyOcteliumEvent(endpointID string, keys []ed25519.PublicKey, h http.Header, body []byte, now time.Time) error {
	id, ts := h.Get("webhook-id"), h.Get("webhook-timestamp")
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return err
	}
	if d := now.Sub(time.Unix(sec, 0)); d > 5*time.Minute || d < -5*time.Minute {
		return errors.New("timestamp outside tolerance")
	}
	digest := sha256.Sum256([]byte(endpointID + "." + id + "." + ts + "." + string(body)))
	for _, entry := range strings.Fields(h.Get("webhook-signature")) {
		version, value, ok := strings.Cut(entry, ",")
		if !ok || version != "v2a" {
			continue
		}
		sig, err := base64.StdEncoding.DecodeString(value)
		if err != nil {
			continue
		}
		for _, key := range keys {
			if ed25519.Verify(key, digest[:], sig) {
				return nil
			}
		}
	}
	return errors.New("no valid signature")
}`,
    },
  } satisfies Record<string, Sample>;
};

const VerifySamples = (props: { endpointID: string; keys: string[] }) => {
  const samples = getSamples(props.endpointID, props.keys);
  const [language, setLanguage] = React.useState<keyof typeof samples>("Go");
  const sample = samples[language];
  return (
    <div className="flex max-w-3xl flex-col gap-2">
      <SegmentedControl
        size="xs"
        aria-label="Language"
        value={language}
        onChange={(next) => setLanguage(next as keyof typeof samples)}
        data={Object.keys(samples)}
        className="w-fit max-w-full"
      />
      {sample.install && (
        <CodeBlock code={sample.install} language="Shell" title="Install" />
      )}
      <CodeBlock
        code={sample.code}
        language={sample.language}
        title={`Verify a delivery · ${language}`}
      />
    </div>
  );
};

const SAMPLE_EVENT = `{
  "specversion": "1.0",
  "id": "6f1d6a1e-3c2b-5d4e-9f8a-7b6c5d4e3f2a",
  "source": "https://example.com",
  "type": "com.octelium.core.v1.Service.updated",
  "subject": "core/v1/Service/my-api.default",
  "time": "2026-12-15T10:21:33.123Z",
  "datacontenttype": "application/json",
  "data": {
    "resourceRef": { "apiVersion": "core/v1", "kind": "Service", "name": "my-api.default", "uid": "…", "resourceVersion": "…" },
    "previousResourceVersion": "…",
    "actor": {
      "userRef": { "apiVersion": "core/v1", "kind": "User", "name": "alice", "uid": "…" },
      "sessionRef": { "apiVersion": "core/v1", "kind": "Session", "name": "…", "uid": "…" }
    },
    "changedPaths": ["spec.config.upstream.url"],
    "object": { "apiVersion": "core/v1", "kind": "Service", "metadata": {}, "spec": {}, "status": {} },
    "previousObject": { "apiVersion": "core/v1", "kind": "Service", "metadata": {}, "spec": {}, "status": {} }
  }
}`;

const StepCard = (props: { step: Step; index: number; isLast: boolean }) => {
  const { step } = props;
  const meta = STATUS_META[step.status];

  return (
    <li
      id={`notification-guide-${step.id}`}
      className="relative flex scroll-mt-4 gap-3 pb-6 last:pb-0"
    >
      {!props.isLast && (
        <span
          aria-hidden="true"
          className={twMerge(
            "absolute bottom-0 left-[15px] top-9 w-px",
            step.status === "done" ? "bg-emerald-200" : "bg-slate-200",
          )}
        />
      )}
      <span
        aria-hidden="true"
        className={twMerge(
          "relative z-10 flex h-8 w-8 shrink-0 items-center justify-center rounded-full border text-xs font-bold",
          meta.dot,
        )}
      >
        {step.status === "done" ? meta.icon : props.index + 1}
      </span>

      <section className="flex min-w-0 flex-1 flex-col gap-3 rounded-xl border border-slate-200 bg-white px-4 py-3.5 shadow-card">
        <header className="flex flex-wrap items-start justify-between gap-2">
          <div className="min-w-0">
            <h3 className="text-sm font-semibold text-slate-900">
              <span className="sr-only">Step {props.index + 1}: </span>
              {step.title}
              {step.optional && (
                <span className="ml-2 align-middle text-micro font-normal text-slate-400">
                  Optional
                </span>
              )}
            </h3>
            <p className="mt-0.5 text-xs font-normal leading-5 text-slate-500">
              {step.summary}
            </p>
          </div>
          <span
            className={twMerge(
              "inline-flex shrink-0 items-center gap-1 rounded-full border px-2 py-0.5 text-micro font-semibold",
              meta.className,
            )}
          >
            {meta.icon}
            {step.statusLabel ?? meta.label}
          </span>
        </header>
        <div className="flex min-w-0 flex-col gap-3">{step.body}</div>
      </section>
    </li>
  );
};

const Progress = (props: { steps: Step[] }) => {
  const tracked = props.steps.filter((step) => step.status !== "manual");
  const done = tracked.filter((step) => step.status === "done").length;
  const share = tracked.length === 0 ? 0 : (done / tracked.length) * 100;

  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <div className="flex items-baseline justify-between gap-2">
        <span className="text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
          Verified by the Cluster
        </span>
        <span className="text-xs font-semibold tabular-nums text-slate-700">
          {done} of {tracked.length}
        </span>
      </div>
      <div
        role="progressbar"
        aria-valuemin={0}
        aria-valuemax={tracked.length}
        aria-valuenow={done}
        aria-label="Setup progress"
        className="h-1.5 w-full overflow-hidden rounded-full bg-slate-100"
      >
        <span
          className="block h-full rounded-full bg-emerald-500 transition-[width] duration-500"
          style={{ width: `${share}%` }}
        />
      </div>
    </div>
  );
};

const Toc = (props: { steps: Step[] }) => (
  <nav aria-label="Guide steps" className="flex flex-col gap-0.5">
    <span className="mb-1 px-2 text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
      Steps
    </span>
    {props.steps.map((step, index) => {
      const meta = STATUS_META[step.status];
      return (
        <a
          key={step.id}
          href={`#notification-guide-${step.id}`}
          onClick={(event) => {
            event.preventDefault();
            document
              .getElementById(`notification-guide-${step.id}`)
              ?.scrollIntoView({ behavior: "smooth", block: "start" });
          }}
          className="group flex items-center gap-2 rounded-md px-2 py-1.5 text-xs font-normal text-slate-600 outline-none transition-colors duration-150 hover:bg-slate-50 hover:text-slate-900 focus-visible:ring-2 focus-visible:ring-slate-400"
        >
          <span
            aria-hidden="true"
            className={twMerge(
              "flex h-4 w-4 shrink-0 items-center justify-center rounded-full border text-[9px] font-bold",
              meta.dot,
            )}
          >
            {step.status === "done" ? (
              <Check size={9} strokeWidth={3.5} />
            ) : (
              index + 1
            )}
          </span>
          <span className="min-w-0 truncate">{step.title}</span>
        </a>
      );
    })}
  </nav>
);

const Guide = (props: {
  item: EnterpriseP.Notification;
  summary?: Summary;
}) => {
  const { item, summary } = props;
  const p = getNotificationPresentation(item);
  const signingKeys = useSigningKeys();
  const keys = signingKeys.data?.items ?? [];
  const trusted = [
    ...keys.filter((key) => key.state === KeyState.PRIMARY),
    ...keys.filter((key) => key.state === KeyState.NEXT),
    ...keys.filter((key) => key.state === KeyState.PREVIOUS),
  ];
  const endpointID = p.endpointID || summary?.verification?.endpointID;
  const jwksURL = summary?.verification?.jwksURL || signingKeys.data?.jwksURL;
  const state = item.status?.state;
  const isFailing =
    state === State.FAILING ||
    state === State.SUSPENDED ||
    state === State.ERROR;
  const delivered = !!summary?.lastSuccessAt;
  const hasHMAC = p.hasHMAC;
  const isCustom = p.payload === "Custom";
  const hasEndpoint = !!p.url || !!p.urlSecret;

  const steps: Step[] = [
    {
      id: "endpoint",
      title: "Expose a receiver endpoint",
      summary:
        "An HTTPS endpoint that accepts a POST and answers 2xx within the timeout.",
      status: !hasEndpoint
        ? "todo"
        : isFailing
          ? "attention"
          : delivered
            ? "done"
            : "manual",
      statusLabel: !hasEndpoint
        ? "Set the URL"
        : isFailing
          ? p.state.label
          : delivered
            ? "Reachable"
            : undefined,
      body: (
        <>
          <P>
            Octelium sends one <Code>POST</Code> per event with a{" "}
            <Code>
              {isCustom
                ? "application/json"
                : "application/cloudevents+json; charset=utf-8"}
            </Code>{" "}
            body and the <Code>Octelium-Notification/1.0</Code> user agent. Read the raw
            body before parsing it: the signatures cover the exact bytes.
          </P>
          <Table
            head={["Your response", "What happens"]}
            rows={[
              [<Code key="c">2xx</Code>, "The delivery succeeded."],
              [
                <Code key="c">429</Code>,
                "Retried, and not before the Retry-After delay (up to 48 hours) when it is set. The same goes for 503.",
              ],
              [
                <Code key="c">410 Gone</Code>,
                "The delivery fails and the Notification is suspended until you resume it.",
              ],
              [
                "Any other status, a timeout or no answer",
                `Retried after ${RETRY_SCHEDULE.join(", ")} (±10%), up to the maximum attempts. Redirects are never followed, so a 3xx is a failure too.`,
              ],
            ]}
          />
          {hasEndpoint && (
            <Fields
              fields={[
                p.url
                  ? { label: "Current URL", value: p.url, placeholder: "" }
                  : {
                      label: "Secret with the URL",
                      value: p.urlSecret,
                      placeholder: "",
                    },
              ]}
            />
          )}
          {isFailing && (
            <Aside
              icon={AlertTriangle}
              title="The endpoint is failing"
              tone="warning"
            >
              {summary?.lastError ||
                item.status?.message ||
                "Open the Deliveries tab to see the responses of your endpoint."}
            </Aside>
          )}
        </>
      ),
    },
    {
      id: "verify",
      title: "Verify the signatures",
      summary:
        "Every request carries an Ed25519 signature that binds the body to this Notification.",
      status: "manual",
      body: (
        <>
          <P>
            The requests follow the{" "}
            <ExternalLink href="https://github.com/standard-webhooks/standard-webhooks/blob/main/spec/standard-webhooks.md">
              Standard Webhooks
            </ExternalLink>{" "}
            specification. Configure your receiver with these values. The
            endpoint ID is never sent with the requests, so a request signed for
            another Notification cannot be replayed to yours.
          </P>
          <Fields
            fields={[
              {
                label: "Endpoint ID",
                value: endpointID,
                placeholder: "Assigned when the Notification is created",
              },
              {
                label: "JWKS URL",
                value: jwksURL,
                placeholder: "Unavailable",
                hint: "Lists the public keys, as Ed25519 JWKs. Cache it and refresh it at most every 5 minutes.",
              },
              ...trusted.map((key) => ({
                label: `${key.state === KeyState.PRIMARY ? "Primary" : key.state === KeyState.NEXT ? "Next" : "Previous"} public key`,
                value: key.publicKey,
                placeholder: "",
              })),
            ]}
          />
          <Table
            head={["Header", "Content"]}
            rows={[
              [
                <Code key="c">webhook-id</Code>,
                "The unique delivery ID (msg_…). It stays the same across the retries.",
              ],
              [
                <Code key="c">webhook-timestamp</Code>,
                "When the attempt was signed, in Unix seconds. Reject requests more than 5 minutes off.",
              ],
              [
                <Code key="c">webhook-signature</Code>,
                <>
                  Space-separated signatures: <Code>v2a,…</Code> for each
                  signing key
                  {hasHMAC ? (
                    <>
                      , and <Code>v1,…</Code> for each HMAC secret
                    </>
                  ) : null}
                  . One valid signature is enough.
                </>,
              ],
            ]}
          />
          <VerifySamples
            endpointID={endpointID || ENDPOINT_PLACEHOLDER}
            keys={
              trusted.length
                ? trusted.map((key) => key.publicKey)
                : [KEY_PLACEHOLDER]
            }
          />
          <Aside icon={KeyRound} title="Signing keys rotate">
            A new key is listed as Next 30 days before it becomes Primary, and
            the Previous key keeps signing for 30 more days. Trust every key of
            the JWKS URL, or update the pinned keys within these 30 days.
          </Aside>
          {hasHMAC && (
            <Aside icon={ShieldCheck} title="HMAC signatures">
              The v1 signature is an HMAC-SHA256 of{" "}
              <Code>webhook-id.webhook-timestamp.body</Code> with your whsec_
              secret, as verified by the symmetric <Code>Webhook</Code> class of
              the same libraries.
            </Aside>
          )}
        </>
      ),
    },
    {
      id: "events",
      title: "Choose the events",
      summary: "The filter decides which resource changes are delivered.",
      status: item.spec?.filter ? "done" : "todo",
      statusLabel: item.spec?.filter ? "Filter set" : undefined,
      body: (
        <>
          <P>
            {item.spec?.filter ? (
              <>
                This Notification delivers{" "}
                <Strong>{describeFilter(item.spec.filter)}</Strong>. Edit it to
                combine resources, event types, actors, changed fields and CEL
                conditions.
              </>
            ) : (
              <>Edit the Notification and pick the events to deliver.</>
            )}
          </P>
          <P>
            Event types read{" "}
            <Code>
              com.octelium.&lt;api&gt;.&lt;version&gt;.&lt;Kind&gt;.&lt;created|updated|deleted&gt;
            </Code>
            , and the subject is{" "}
            <Code>&lt;apiVersion&gt;/&lt;Kind&gt;/&lt;name&gt;</Code>.{" "}
            {isCustom
              ? "The custom payload is evaluated against the full event below, as ctx.event, and only its result is sent."
              : p.payload === "Thin"
                ? "With the thin payload, the events carry the references, the actor and the changed fields, without the objects."
                : "With the full payload, the events also carry the object and, for updates, the previous object. Secrets only carry their metadata."}
          </P>
          <CodeBlock
            code={SAMPLE_EVENT}
            language="JSON"
            title="Example event"
          />
        </>
      ),
    },
    {
      id: "test",
      title: "Send a test event",
      summary:
        "Use Send test event to check the endpoint and your verification code.",
      status: delivered ? "done" : isFailing ? "attention" : "todo",
      statusLabel: delivered ? "Delivered" : undefined,
      body: (
        <>
          <P>
            <Strong>Send test event</Strong>, at the top of this page, delivers
            a <Code>com.octelium.enterprise.v1.Notification.test</Code> event
            right away, whatever the filter, and shows the response of your
            endpoint. Test events are not retried. Every delivery stays in the
            Deliveries tab for 7 days, with its exact body, its attempts and the
            responses.
          </P>
          {delivered && (
            <Aside icon={Send} title="Your endpoint answered">
              The last successful delivery was accepted by your endpoint.
            </Aside>
          )}
        </>
      ),
    },
    {
      id: "process",
      title: "Process events safely",
      summary: "Answer fast, deduplicate, and expect retries and notices.",
      status: "manual",
      body: (
        <Bullets>
          <Bullet>
            Answer 2xx as soon as the request is verified and stored, then
            process it in the background. Slow answers time out and are retried.
          </Bullet>
          <Bullet>
            Deduplicate by <Code>webhook-id</Code>
            {!isCustom && (
              <>
                , or by the event <Code>id</Code>
              </>
            )}
            , and keep the IDs for at least 4 days: a retry or a redelivery
            sends the same event again.
          </Bullet>
          <Bullet>
            Do not rely on the order of the deliveries.{" "}
            {isCustom ? "Send and compare" : "Compare"} the{" "}
            <Code>resourceVersion</Code> of the references when it matters.
          </Bullet>
          <Bullet>
            Handle{" "}
            <Code>com.octelium.enterprise.v1.Notification.events_dropped</Code>:
            it reports the events that could not be queued, with their count and
            reason. It is delivered whatever the filter
            {isCustom && ", and uses your payload expression too"}.
          </Bullet>
          <Bullet>
            {isCustom ? (
              <>
                A delivery fails without a request when the expression cannot be
                evaluated or its result is larger than 256 KiB. Fix the
                expression, then redeliver it from the Deliveries tab.
              </>
            ) : (
              <>
                Events larger than 256 KiB lose their previous object, then
                their object, and are marked with <Code>data.isTruncated</Code>.
                Read the resource from the API when you need all of it.
              </>
            )}
          </Bullet>
        </Bullets>
      ),
    },
  ];

  return (
    <div
      id="notification-guide"
      className="@container flex scroll-mt-4 flex-col gap-5 bg-slate-50/40 px-3 py-4 [overflow-wrap:anywhere] sm:px-4"
    >
      <section className="overflow-hidden rounded-xl border border-slate-200 bg-white shadow-card">
        <div className="flex flex-col gap-4 px-4 py-4 @3xl:flex-row @3xl:items-start @3xl:justify-between">
          <div className="flex min-w-0 items-start gap-3">
            <span className="flex h-11 w-11 shrink-0 items-center justify-center rounded-xl border border-slate-200 bg-slate-50 text-slate-600">
              <Send size={20} strokeWidth={2.1} />
            </span>
            <div className="min-w-0">
              <h2 className="text-base font-bold text-slate-900">
                Receive and verify the webhooks
              </h2>
              <div className="mt-1 max-w-2xl text-body leading-6 text-slate-600">
                Octelium sends a signed {isCustom ? "request" : "CloudEvent"} to
                your endpoint for every
                matching change of your Cluster's resources. Verify each request
                with the Cluster's public keys, answer quickly, and process the
                events idempotently.
              </div>
              <div className="mt-2.5 flex flex-wrap gap-1.5">
                <span className="inline-flex items-center gap-1 rounded-full border border-slate-200 bg-slate-50 px-2 py-0.5 text-micro font-semibold text-slate-600">
                  <Clock3 size={11} strokeWidth={2.4} />
                  About 20 minutes
                </span>
                {[
                  "An HTTPS endpoint you control",
                  "Go, Node.js, Python or Ed25519",
                ].map((requirement) => (
                  <span
                    key={requirement}
                    className="inline-flex items-center gap-1 rounded-full border border-slate-200 bg-slate-50 px-2 py-0.5 text-micro font-semibold text-slate-600"
                  >
                    <BookOpen size={11} strokeWidth={2.4} />
                    {requirement}
                  </span>
                ))}
              </div>
              <div className="mt-2.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs">
                <span className="font-semibold text-slate-500">
                  Specifications
                </span>
                {DOCS.map((doc) => (
                  <a
                    key={doc.href}
                    href={doc.href}
                    target="_blank"
                    rel="noreferrer noopener"
                    className="inline-flex items-center gap-0.5 font-semibold text-blue-700 underline decoration-blue-300 underline-offset-2 hover:text-blue-800"
                  >
                    {doc.label}
                    <ArrowUpRight
                      size={11}
                      strokeWidth={2.5}
                      aria-hidden="true"
                    />
                  </a>
                ))}
              </div>
            </div>
          </div>
          <div className="w-full shrink-0 @3xl:w-64">
            <Progress steps={steps} />
          </div>
        </div>
        <div className="border-t border-slate-100 bg-slate-50/60 px-4 py-4">
          <span className="mb-2.5 block text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
            How it works
          </span>
          <FlowDiagram
            nodes={[
              {
                icon: <Boxes size={15} className="text-slate-600" />,
                title: "A resource changes",
                caption:
                  "The change is matched against the filter of the Notification.",
              },
              {
                icon: <Send size={15} className="text-slate-600" />,
                title: isCustom
                  ? "Octelium POSTs your payload"
                  : "Octelium POSTs a CloudEvent",
                caption:
                  "Signed with Ed25519, and retried with backoff for about 3 days.",
              },
              {
                icon: <ShieldCheck size={15} className="text-slate-600" />,
                title: "Your endpoint verifies it",
                caption:
                  "With the endpoint ID and the public keys of the JWKS URL.",
              },
              {
                icon: <RotateCcw size={15} className="text-slate-600" />,
                title: "It answers 2xx, then processes",
                caption: "Deduplicated by webhook-id, in the background.",
              },
            ]}
          />
        </div>
      </section>

      <div className="grid grid-cols-1 gap-5 @5xl:grid-cols-[12rem_minmax(0,1fr)]">
        <aside className="hidden @5xl:block">
          <div className="sticky top-2 rounded-xl border border-slate-200 bg-white p-2 shadow-card">
            <Toc steps={steps} />
          </div>
        </aside>
        <ol className="flex min-w-0 list-none flex-col">
          {steps.map((step, index) => (
            <StepCard
              key={step.id}
              step={step}
              index={index}
              isLast={index === steps.length - 1}
            />
          ))}
        </ol>
      </div>

      <section className="flex flex-col gap-2.5">
        <div className="flex items-center gap-2">
          <LifeBuoy size={15} strokeWidth={2.2} className="text-slate-500" />
          <h3 className="text-sm font-semibold text-slate-900">
            Troubleshooting and limits
          </h3>
        </div>
        <Faq
          items={[
            {
              question: "Why was my Notification suspended?",
              answer: (
                <P>
                  Your endpoint answered 410 Gone, or no attempt succeeded for
                  72 hours. A suspended Notification drops the new events,
                  counts them, and sends an events_dropped notice when you
                  resume it. Fix the endpoint, then use Resume on the overview.
                </P>
              ),
            },
            {
              question: "My verification fails with a valid key",
              answer: (
                <Bullets>
                  <Bullet>
                    Verify the raw body. Frameworks that parse and serialize the
                    JSON again change the bytes.
                  </Bullet>
                  <Bullet>
                    Use the endpoint ID of this Notification. Every Notification
                    has its own.
                  </Bullet>
                  <Bullet>
                    Check the clock of your server: timestamps more than 5
                    minutes off are rejected.
                  </Bullet>
                </Bullets>
              ),
            },
            {
              question: "Can I receive deliveries on a private network?",
              answer: (
                <P>
                  Yes, when the enterprise ClusterConfig lists the network in
                  its allowed private networks. http:// URLs are only accepted
                  for such networks.
                </P>
              ),
            },
            {
              question: "How long are the deliveries kept?",
              answer: (
                <P>
                  7 days, with their exact bodies. Up to 10,000 deliveries can
                  wait per Notification; the next events are dropped and
                  reported by an events_dropped notice. Redeliver re-sends any
                  delivery that is not pending.
                </P>
              ),
            },
          ]}
        />
      </section>

      <p className="flex items-center gap-1.5 text-micro font-normal text-slate-500">
        <MinusCircle size={11} strokeWidth={2.4} />
        Steps marked “In your receiver” happen in your own code and cannot be
        verified by the Cluster.
      </p>
    </div>
  );
};

export default Guide;
