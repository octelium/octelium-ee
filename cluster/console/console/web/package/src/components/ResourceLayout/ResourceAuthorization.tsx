import * as CoreP from "@/apis/corev1/corev1";
import { useUpdateResource } from "@/pages/utils/resource";
import {
  FormIssuesContext,
  useFormIssueTracker,
  useRegisterDirtyForm,
} from "@/utils/forms";
import { cloneResource } from "@/utils/pb";
import { Button } from "@mantine/core";
import { notifications } from "@mantine/notifications";
import { Save } from "lucide-react";
import * as React from "react";
import AuthorizationFields, { Authorization } from "./AuthorizationFields";
import { AuthorizedResource } from "./utils";

const sameAuthorization = (a?: Authorization, b?: Authorization) =>
  !!a?.enableAnonymous === !!b?.enableAnonymous &&
  CoreP.Namespace_Spec_Authorization.equals(a, b);

const ResourceAuthorization = (props: {
  item: AuthorizedResource;
  onClose: () => void;
}) => {
  const { item } = props;
  const mutation = useUpdateResource();
  const { reportIssues, blockingIssues } = useFormIssueTracker();
  const current = item.spec.authorization;
  const [anonymous] = React.useState(item.spec.isAnonymous);
  const [initial] = React.useState(current);
  const [value, setValue] = React.useState<Authorization | undefined>(initial);
  const dirty = !sameAuthorization(initial, value);
  const changed = !sameAuthorization(initial, current) ||
    item.spec.isAnonymous !== anonymous;
  useRegisterDirtyForm(dirty);

  const save = () => {
    const next = cloneResource(item) as AuthorizedResource;
    next.spec.authorization = value && item.kind === "Service"
      ? CoreP.Service_Spec_Authorization.create(value)
      : value;
    mutation.mutate(next, {
      onSuccess: () => {
        notifications.show({ color: "green", message: "Policies updated" });
        props.onClose();
      },
    });
  };

  return (
    <div className="flex min-w-0 flex-col gap-4 border-b border-slate-200 px-4 py-4">
      <fieldset disabled={mutation.isPending} className="flex min-w-0 flex-col gap-4">
        <FormIssuesContext.Provider value={reportIssues}>
          <AuthorizationFields
            anonymous={anonymous}
            value={value}
            onChange={setValue}
          />
        </FormIssuesContext.Provider>
      </fieldset>
      {changed && (
        <p role="alert" className="text-xs text-amber-700">
          Policies have changed. Cancel and reopen to edit the latest version.
        </p>
      )}
      {blockingIssues.length > 0 && (
        <p role="alert" className="text-xs text-red-600">{blockingIssues[0]}</p>
      )}
      {mutation.isError && (
        <p role="alert" className="text-xs text-red-600">{mutation.error.message}</p>
      )}
      <div className="flex justify-end gap-2">
        <Button
          type="button"
          variant="default"
          size="xs"
          disabled={mutation.isPending}
          onClick={props.onClose}
        >
          Cancel
        </Button>
        <Button
          type="button"
          size="xs"
          leftSection={<Save size={13} />}
          loading={mutation.isPending}
          disabled={!dirty || changed || blockingIssues.length > 0}
          onClick={save}
        >
          Save policies
        </Button>
      </div>
    </div>
  );
};

export default ResourceAuthorization;
