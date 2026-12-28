import { gateWaitExplanation, gateWaitLabel } from "../gates/gate-presentation.ts";
import type { Promotion } from "~/api/generated";

type PromotionState = Pick<
  Promotion,
  | "cancellation"
  | "creationDispatch"
  | "decidedAt"
  | "gates"
  | "kargoOutcome"
  | "reviewRequired"
  | "source"
  | "status"
>;

export type PromotionStatusPresentation = {
  color: "blue" | "cyan" | "gray" | "green" | "red" | "yellow";
  description: string;
  label: string;
  recordedAt?: string;
};

export function promotionIsActive(promotion: PromotionState) {
  if (promotion.cancellation.state !== "not-requested")
    return promotion.cancellation.state === "requested";
  if (promotion.kargoOutcome || promotion.creationDispatch.phase === "failed") return false;
  switch (promotion.status) {
    case "creating":
    case "preparing":
    case "pending":
    case "approved":
      return true;
    case "rejected":
    case "expired":
    case "error":
      return false;
  }
}

export function promotionRepeatLabel(
  promotion: PromotionState,
): "Retry" | "Re-promote" | undefined {
  if (promotionIsActive(promotion)) return undefined;
  if (promotion.cancellation.state === "completed" || promotion.creationDispatch.phase === "failed")
    return "Retry";
  if (promotion.kargoOutcome)
    return promotion.kargoOutcome.phase === "Succeeded" ? "Re-promote" : "Retry";
  if (promotion.status === "rejected" || promotion.status === "error") return "Retry";
  return undefined;
}

export function promotionOverallStatus(promotion: PromotionState): PromotionStatusPresentation {
  if (promotion.cancellation.state === "blocked")
    return {
      label: "Cancellation blocked",
      color: "red",
      description: promotion.cancellation.blockedReason ?? "Kargo Promotion identity conflict",
    };
  if (promotion.cancellation.state === "requested")
    return {
      label: "Canceling",
      color: "yellow",
      description: "Waiting for the Controller to confirm cancellation",
      recordedAt: promotion.cancellation.requestedAt,
    };
  if (promotion.cancellation.state === "completed")
    return {
      label: "Canceled",
      color: "gray",
      description: "Promotion cancellation completed",
      recordedAt: promotion.kargoOutcome?.observedAt,
    };
  if (promotion.creationDispatch.phase === "failed") {
    return {
      color: "red",
      description: "Kargo delivery failed",
      label: "Failed",
      recordedAt: promotion.creationDispatch.failedAt,
    };
  }
  if (promotion.kargoOutcome) {
    const succeeded = promotion.kargoOutcome.phase === "Succeeded";
    return {
      color: succeeded ? "green" : "red",
      description: succeeded
        ? "Kargo completed the Promotion"
        : `Kargo reported ${promotion.kargoOutcome.phase.toLowerCase()}`,
      label: promotion.kargoOutcome.phase,
      recordedAt: promotion.kargoOutcome.observedAt,
    };
  }
  if (promotion.status === "approved" && promotion.gates.state === "waiting") {
    return {
      color: "yellow",
      description: "Waiting for Gate release",
      label: gateWaitLabel(promotion.gates.requirements),
    };
  }

  switch (promotion.status) {
    case "creating":
      return {
        color: "cyan",
        description: "Waiting for Kargo review context",
        label: "Starting",
      };
    case "preparing":
      return {
        color: "blue",
        description: "Building review artifacts",
        label: "Preparing review",
      };
    case "pending":
      return {
        color: "yellow",
        description: "Waiting for an operator decision",
        label: "Awaiting review",
      };
    case "approved":
      if (promotion.creationDispatch.phase === "awaiting-delivery") {
        return {
          color: "cyan",
          description: "Creating the Kargo Promotion",
          label: "Delivering",
        };
      }
      return {
        color: "cyan",
        description: "Kargo is running the Promotion",
        label: "In progress",
      };
    case "rejected":
      return {
        color: "red",
        description: "The review was rejected",
        label: "Rejected",
        recordedAt: promotion.decidedAt,
      };
    case "expired":
      return {
        color: "gray",
        description: "The review window expired",
        label: "Expired",
      };
    case "error":
      return {
        color: "red",
        description: "Slipramp could not prepare the Promotion",
        label: "Failed",
      };
  }
}

export function promotionReviewStatus(promotion: PromotionState): PromotionStatusPresentation {
  if (
    promotion.cancellation.state !== "not-requested" &&
    promotion.reviewRequired &&
    !promotion.decidedAt
  )
    return {
      color: "gray",
      label: "Closed",
      description: "Review closed when cancellation was requested",
    };
  if (!promotion.reviewRequired) {
    return {
      color: "gray",
      description: "Automatic policy",
      label: "Not required",
    };
  }

  switch (promotion.status) {
    case "creating":
      return {
        color: "cyan",
        description: "Waiting for Kargo to submit review context",
        label: "Waiting",
      };
    case "preparing":
      return {
        color: "blue",
        description: "Preparing review artifacts",
        label: "Preparing",
      };
    case "pending":
      return {
        color: "yellow",
        description: "Waiting for an operator decision",
        label: "Awaiting review",
      };
    case "approved":
      return {
        color: "green",
        description: "Review approved",
        label: "Approved",
        recordedAt: promotion.decidedAt,
      };
    case "rejected":
      return {
        color: "red",
        description: "Review rejected",
        label: "Rejected",
        recordedAt: promotion.decidedAt,
      };
    case "expired":
      return {
        color: "gray",
        description: "No decision before expiry",
        label: "Expired",
      };
    case "error":
      return {
        color: "red",
        description: "Review preparation failed",
        label: "Failed",
      };
  }
}

export function promotionQueueStatus(promotion: PromotionState): PromotionStatusPresentation {
  const gates = promotion.gates;
  if (gates.state === "stopped")
    return { color: "gray", label: "Stopped", description: "Cancellation ended the gate wait." };
  if (promotion.reviewRequired && promotion.status !== "approved")
    return {
      color: "gray",
      label: "Not started",
      description: "Gate release follows review approval.",
    };

  switch (gates.state) {
    case "not-required":
      return {
        color: "gray",
        label: "Not required",
        description: "No gates apply to this Promotion.",
      };
    case "released":
      return {
        color: "green",
        label: "Released",
        description: "The Promotion passed its gate checks or received matching overrides.",
      };
    case "waiting":
      if (!promotionIsActive(promotion))
        return {
          color: "gray",
          label: "Not released",
          description: "The Promotion ended before gate release.",
        };
      return {
        color: "yellow",
        label: "Awaiting gates",
        description: gateWaitExplanation(gates.requirements, "Promotion"),
      };
  }
}

export function promotionDeliveryStatus(promotion: PromotionState): PromotionStatusPresentation {
  const dispatch = promotion.creationDispatch;
  if (promotion.source === "kargo" || dispatch.phase === "not-applicable") {
    return {
      color: "gray",
      description: "Promotion originated in Kargo",
      label: "Not required",
    };
  }
  if (dispatch.phase === "stopped")
    return {
      color: "gray",
      label: promotion.cancellation.state === "requested" ? "Checking delivery" : "Stopped",
      description: "Creation dispatch stopped on cancellation",
    };
  if (dispatch.phase === "failed") {
    return {
      color: "red",
      description: "Controller could not create the Kargo object",
      label: "Failed",
      recordedAt: dispatch.failedAt,
    };
  }
  if (dispatch.phase === "delivered") {
    return {
      color: "green",
      description: "Kargo object created",
      label: "Delivered",
      recordedAt: dispatch.deliveredAt,
    };
  }
  if (
    promotion.status === "approved" &&
    promotion.gates.state === "waiting" &&
    dispatch.phase === "awaiting-delivery"
  ) {
    return {
      color: "gray",
      description: "Kargo delivery starts after Gate release",
      label: "Not started",
    };
  }
  if (promotion.status === "creating" || promotion.status === "approved") {
    return {
      color: "cyan",
      description: "Controller is creating the Kargo object",
      label: "Delivering",
      recordedAt: dispatch.lastAttemptAt,
    };
  }
  return {
    color: "gray",
    description: "Waiting for review completion",
    label: "Not started",
  };
}

export function promotionExecutionStatus(promotion: PromotionState): PromotionStatusPresentation {
  if (promotion.cancellation.state === "blocked")
    return {
      color: "red",
      label: "Unknown",
      description: "Kargo Promotion identity could not be verified",
    };
  if (promotion.kargoOutcome) {
    const succeeded = promotion.kargoOutcome.phase === "Succeeded";
    return {
      color: succeeded ? "green" : promotion.cancellation.state === "completed" ? "gray" : "red",
      description: succeeded
        ? "Configured Kargo steps completed"
        : `Kargo reported ${promotion.kargoOutcome.phase.toLowerCase()}`,
      label: promotion.kargoOutcome.phase,
      recordedAt: promotion.kargoOutcome.observedAt,
    };
  }
  if (promotion.cancellation.state === "completed")
    return { color: "gray", label: "Skipped", description: "Canceled before Kargo execution" };
  if (promotion.cancellation.state === "requested")
    return {
      color: "yellow",
      label: "Canceling",
      description: "Waiting for the Controller to confirm the outcome",
    };
  if (promotion.status === "approved" && promotion.gates.state === "waiting") {
    return {
      color: "gray",
      description: "Kargo execution starts after Gate release",
      label: "Not started",
    };
  }
  if (
    promotion.status === "approved" &&
    promotion.creationDispatch.phase !== "awaiting-delivery" &&
    promotion.creationDispatch.phase !== "failed"
  ) {
    return {
      color: "cyan",
      description: "Waiting for a terminal Kargo outcome",
      label: "In progress",
    };
  }
  return {
    color: "gray",
    description: "Kargo execution has not begun",
    label: "Not started",
  };
}
