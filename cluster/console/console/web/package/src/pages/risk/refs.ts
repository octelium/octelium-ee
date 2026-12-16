import { ObjectReference } from "@/apis/metav1/metav1";
import type { Resource } from "@/utils/pb";

export const toRef = (
  item: Resource | undefined,
  arg: { apiVersion: string; kind: string },
) =>
  item?.metadata
    ? ObjectReference.create({
        ...arg,
        uid: item.metadata.uid,
        name: item.metadata.name,
      })
    : undefined;

export const mergeRefs = (
  current: ObjectReference[],
  names: string[],
  resources: Resource[],
  arg: { apiVersion: string; kind: string },
) =>
  names.map(
    (name) =>
      current.find((ref) => (ref.name || ref.uid) === name) ??
      toRef(
        resources.find((item) => item.metadata?.name === name),
        arg,
      ) ??
      ObjectReference.create({ ...arg, name }),
  );

export const refNames = (refs: ObjectReference[]) =>
  refs.map((ref) => ref.name || ref.uid);
