import { AnimatePresence, motion } from "framer-motion";
import { Check, LoaderCircle, Pencil, X } from "lucide-react";
import * as React from "react";
import { twMerge } from "@/lib/utils";

const EditItemWrap = (props: {
  showComponent: React.ReactNode;
  editComponent: React.ReactNode;
  label?: string;
  mutation?: {
    isPending: boolean;
    isError: boolean;
    isSuccess: boolean;
    error: unknown;
    reset: () => void;
  };
}) => {
  const [enabled, setEnabled] = React.useState(false);
  const valueID = React.useId();
  const errorMessage =
    props.mutation?.error instanceof Error
      ? props.mutation.error.message
      : "The update could not be saved";

  return (
    <div className="flex min-w-0 flex-col items-start gap-1">
      <AnimatePresence mode="wait" initial={false}>
        {enabled ? (
          <motion.div
            key="edit"
            initial={{ opacity: 0, x: -4 }}
            animate={{ opacity: 1, x: 0 }}
            exit={{ opacity: 0, x: -4 }}
            transition={{ duration: 0.15 }}
            className="flex max-w-full items-center gap-1.5"
          >
            <div
              className={twMerge(
                "flex min-w-0 items-center",
                props.mutation?.isPending &&
                  "pointer-events-none opacity-60",
              )}
              aria-busy={props.mutation?.isPending}
            >
              {props.editComponent}
            </div>
            <button
              type="button"
              disabled={props.mutation?.isPending}
              onClick={() => {
                props.mutation?.reset();
                setEnabled(false);
              }}
              className="flex items-center justify-center w-6 h-6 rounded text-slate-500 hover:text-slate-700 hover:bg-slate-100 transition-colors duration-150 cursor-pointer shrink-0 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-slate-500 disabled:cursor-not-allowed disabled:opacity-50"
              title="Cancel"
              aria-label="Close editor"
            >
              <X size={12} strokeWidth={2.5} />
            </button>
          </motion.div>
        ) : (
          <motion.button
            key="show"
            type="button"
            initial={{ opacity: 0, x: 4 }}
            animate={{ opacity: 1, x: 0 }}
            exit={{ opacity: 0, x: 4 }}
            transition={{ duration: 0.15 }}
            onClick={() => setEnabled(true)}
            className="group/edit flex max-w-full cursor-pointer items-center gap-1.5 rounded-md text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-slate-500"
            title={props.label ? `Edit ${props.label}` : "Edit"}
            aria-label={props.label ? `Edit ${props.label}` : "Edit"}
            aria-describedby={valueID}
          >
            <span id={valueID} className="min-w-0">{props.showComponent}</span>
            <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-md border border-slate-200 bg-white text-slate-500 transition-colors group-hover/edit:border-slate-300 group-hover/edit:bg-slate-100 group-hover/edit:text-slate-800">
              <Pencil size={12} strokeWidth={2.25} />
            </span>
          </motion.button>
        )}
      </AnimatePresence>
      {enabled && props.mutation?.isPending && (
        <span className="flex items-center gap-1 text-xs font-normal text-slate-500" role="status">
          <LoaderCircle size={11} className="motion-safe:animate-spin" /> Saving…
        </span>
      )}
      {enabled && props.mutation?.isError && (
        <span className="text-xs font-semibold text-red-600" role="alert">
          {errorMessage}
        </span>
      )}
      {enabled && props.mutation?.isSuccess && !props.mutation.isPending && (
        <span className="flex items-center gap-1 text-xs font-semibold text-emerald-600" role="status">
          <Check size={11} /> Saved
        </span>
      )}
    </div>
  );
};

export default EditItemWrap;
