import { Alert } from "@mantine/core";
import { useOutletContext } from "react-router";
import { HealthView } from "~/features/health/workload-health";
import type { TargetOutletContext } from "./target";

export default function TargetHealth() {
  const { target, health } = useOutletContext<TargetOutletContext>();
  if (!health || health.state === "unconfigured")
    return (
      <Alert color="gray">
        {health ? "This Target has no Health attachment." : "Workload health could not be loaded."}
      </Alert>
    );
  return <HealthView health={health} id={target.id} kind="target" />;
}
