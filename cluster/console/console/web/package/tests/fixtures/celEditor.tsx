import "@/index.css";
import "@mantine/core/styles.layer.css";

import { CompletionContext } from "@codemirror/autocomplete";
import { EditorState } from "@codemirror/state";
import { Drawer, MantineProvider } from "@mantine/core";
import type { JSONSchema7 } from "json-schema";
import * as React from "react";
import { createRoot } from "react-dom/client";
import { CELEditor } from "@/components/Condition/Editor";
import { schemaCompletionSource } from "@/components/Condition/celCompletion";
import { celContexts, type CELContext } from "@/components/Condition/celContext";
import themeMantine from "@/utils/theme/mantine";
import cssVariablesResolver from "@/utils/theme/cssVariables";

const params = new URLSearchParams(window.location.search);
const context = (params.get("context") ?? "policy") as CELContext;

Object.assign(window, {
  celFixture: {
    complete: async (doc: string, customSchema?: JSONSchema7 | CELContext) => {
      const state = EditorState.create({ doc });
      const schema =
        typeof customSchema === "string"
          ? celContexts[customSchema].schema
          : (customSchema ?? celContexts[context].schema);
      const excludedFunctions = celContexts[typeof customSchema === "string" ? customSchema : context].excludedFunctions;
      const result = await schemaCompletionSource(schema, excludedFunctions)(
        new CompletionContext(state, doc.length, true),
      );
      return result
        ? {
            from: result.from,
            options: result.options.map(({ label, detail }) => ({ label, detail })),
          }
        : null;
    },
  },
});

const Form = () => {
  const [expression, setExpression] = React.useState(
    params.get("expression") ?? "",
  );
  return (
    <>
      <div className="h-[200px] overflow-hidden rounded-xl border border-slate-200 bg-slate-50 p-4">
        <label className="text-xs font-semibold text-slate-700">CEL expression</label>
        <CELEditor
          exp={expression}
          context={context}
          invalid={params.get("invalid") === "true"}
          onChange={setExpression}
        />
      </div>
      <button type="button" className="mt-4">
        Next field
      </button>
      <output data-testid="expression" hidden>
        {expression}
      </output>
    </>
  );
};

createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <MantineProvider
      theme={themeMantine}
      cssVariablesResolver={cssVariablesResolver}
      forceColorScheme={params.get("scheme") === "dark" ? "dark" : "light"}
    >
      {params.get("drawer") === "true" ? (
        <Drawer
          opened
          onClose={() => {}}
          position="right"
          size="min(560px, 100vw)"
          title="Edit condition"
        >
          <Form />
        </Drawer>
      ) : (
        <div className="mx-auto w-full max-w-2xl p-6">
          <Form />
        </div>
      )}
    </MantineProvider>
  </React.StrictMode>,
);
