import { Button, Menu } from "@mantine/core";
import { IconPlayerPlay, IconRefresh } from "@tabler/icons-react";
import { useState } from "react";
import { Form, useNavigation } from "react-router";

import type { Run } from "~/api/generated";
import type { ArtifactConsumerSelection } from "./action-run";

export function RerunMenuItems({ action, run }: Readonly<{ action?: string; run: Run }>) {
  const [rerunKey] = useState(() => crypto.getRandomValues(new Uint32Array(4)).join("-"));
  const hasExplicitInputs = Object.values(run.inputs).some((input) => input.requiresSelection);
  return (
    <>
      <Form action={action} method="post">
        <input name="intent" type="hidden" value="rerun-exact" />
        <input name="idempotencyKey" type="hidden" value={`${rerunKey}:exact`} />
        <Menu.Item leftSection={<IconRefresh aria-hidden size={16} />} type="submit">
          Same revision
        </Menu.Item>
      </Form>
      <Form action={action} method="post">
        <input name="intent" type="hidden" value="rerun-latest" />
        <input name="idempotencyKey" type="hidden" value={`${rerunKey}:latest`} />
        <Menu.Item
          disabled={hasExplicitInputs}
          leftSection={<IconPlayerPlay aria-hidden size={16} />}
          title={
            hasExplicitInputs
              ? "Runs with explicitly selected artifacts stay pinned to the producing revision."
              : "Resolve this target, action, and its parameters from the latest catalog revision."
          }
          type="submit"
        >
          Latest revision
        </Menu.Item>
      </Form>
    </>
  );
}

export function ArtifactAction({
  artifact,
  consumer,
  display = "artifact",
}: Readonly<ArtifactConsumerSelection & { display?: "artifact" | "header" | "menu" }>) {
  const navigation = useNavigation();
  const submitting =
    navigation.state === "submitting" &&
    navigation.formData?.get("artifactId") === artifact.id &&
    navigation.formData?.get("actionName") === consumer.action;
  const label =
    display === "artifact"
      ? `Run ${consumer.actionTitle ?? consumer.action}`
      : (consumer.actionTitle ?? `Run ${consumer.action}`);
  const icon = <IconPlayerPlay aria-hidden size={16} />;
  const title = consumer.actionTitle ? `Action ${consumer.action}` : undefined;

  return (
    <Form action={display === "menu" ? `/runs/${artifact.runId}` : undefined} method="post">
      <input name="intent" type="hidden" value="apply-artifact" />
      <input name="artifactId" type="hidden" value={artifact.id} />
      <input name="artifactName" type="hidden" value={artifact.name} />
      <input name="actionName" type="hidden" value={consumer.action} />
      <input name="inputName" type="hidden" value={consumer.input} />
      {display === "menu" ? (
        <Menu.Item disabled={submitting} leftSection={icon} title={title} type="submit">
          {label}
        </Menu.Item>
      ) : (
        <Button
          leftSection={display === "header" ? icon : undefined}
          loading={submitting}
          size={display === "header" ? "compact-md" : "compact-sm"}
          title={title}
          type="submit"
          variant={display === "header" ? "filled" : "light"}
        >
          {label}
        </Button>
      )}
    </Form>
  );
}
