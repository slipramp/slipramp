import assert from "node:assert/strict";
import test from "node:test";

import {
  promotionDeliveryStatus,
  promotionExecutionStatus,
  promotionIsActive,
  promotionOverallStatus,
  promotionQueueStatus,
  promotionRepeatLabel,
  promotionReviewStatus,
} from "./promotion-status.ts";

const base = {
  cancellation: { state: "not-requested" },
  creationDispatch: { attemptCount: 0, phase: "awaiting-delivery" },
  gates: { requirements: [], state: "not-required" },
  reviewRequired: false,
  source: "slipramp",
  status: "approved",
};

test("active Promotions exclude terminal review, delivery, and Kargo outcomes", () => {
  assert.equal(promotionIsActive({ ...base, status: "creating" }), true);
  assert.equal(promotionIsActive({ ...base, status: "preparing" }), true);
  assert.equal(promotionIsActive({ ...base, status: "pending" }), true);
  assert.equal(promotionIsActive(base), true);
  assert.equal(
    promotionIsActive({
      ...base,
      creationDispatch: { attemptCount: 1, phase: "failed" },
    }),
    false,
  );
  assert.equal(
    promotionIsActive({
      ...base,
      creationDispatch: { attemptCount: 1, phase: "delivered" },
      kargoOutcome: { observedAt: "2026-11-11T12:00:00Z", phase: "Succeeded" },
    }),
    false,
  );
  assert.equal(promotionIsActive({ ...base, status: "rejected" }), false);
  assert.equal(promotionIsActive({ ...base, status: "expired" }), false);
  assert.equal(promotionIsActive({ ...base, status: "error" }), false);
});

test("overall Promotion status follows the operator-visible workflow", () => {
  const cases = [
    [{ ...base, source: "kargo", status: "creating" }, "Starting", "cyan"],
    [{ ...base, reviewRequired: true, status: "preparing" }, "Preparing review", "blue"],
    [{ ...base, reviewRequired: true, status: "pending" }, "Awaiting review", "yellow"],
    [base, "Delivering", "cyan"],
    [{ ...base, creationDispatch: { attemptCount: 1, phase: "delivered" } }, "In progress", "cyan"],
    [
      {
        ...base,
        creationDispatch: { attemptCount: 1, phase: "delivered" },
        kargoOutcome: { observedAt: "2026-11-11T12:00:00Z", phase: "Succeeded" },
      },
      "Succeeded",
      "green",
    ],
    [
      {
        ...base,
        creationDispatch: { attemptCount: 1, phase: "delivered" },
        kargoOutcome: { observedAt: "2026-11-11T12:00:00Z", phase: "Errored" },
      },
      "Errored",
      "red",
    ],
    [
      {
        ...base,
        creationDispatch: {
          attemptCount: 4,
          failedAt: "2026-11-11T12:00:00Z",
          phase: "failed",
        },
      },
      "Failed",
      "red",
    ],
    [{ ...base, reviewRequired: true, status: "rejected" }, "Rejected", "red"],
    [{ ...base, reviewRequired: true, status: "expired" }, "Expired", "gray"],
    [{ ...base, reviewRequired: true, status: "error" }, "Failed", "red"],
  ];

  for (const [promotion, label, color] of cases) {
    assert.deepEqual(
      [promotionOverallStatus(promotion).label, promotionOverallStatus(promotion).color],
      [label, color],
    );
  }
});

test("blocked cancellation keeps the Kargo outcome unknown and never offers a new Promotion", () => {
  const blockedReason = "Kargo Promotion has a different owner.";
  const promotion = { ...base, cancellation: { state: "blocked", blockedReason } };
  assert.equal(promotionOverallStatus(promotion).label, "Cancellation blocked");
  assert.equal(promotionOverallStatus(promotion).description, blockedReason);
  assert.equal(promotionExecutionStatus(promotion).label, "Unknown");
  assert.equal(promotionIsActive(promotion), false);
  assert.equal(promotionRepeatLabel(promotion), undefined);
});

test("detail status keeps review, delivery, and Kargo execution distinct", () => {
  const creating = { ...base, reviewRequired: true, status: "creating" };
  assert.equal(promotionDeliveryStatus(creating).label, "Delivering");

  const pending = { ...base, reviewRequired: true, status: "pending" };
  assert.equal(promotionReviewStatus(pending).label, "Awaiting review");
  assert.equal(promotionDeliveryStatus(pending).label, "Not started");
  assert.equal(promotionExecutionStatus(pending).label, "Not started");

  const running = {
    ...base,
    creationDispatch: {
      attemptCount: 1,
      deliveredAt: "2026-11-11T12:00:00Z",
      phase: "delivered",
    },
  };
  assert.equal(promotionReviewStatus(running).label, "Not required");
  assert.equal(promotionDeliveryStatus(running).label, "Delivered");
  assert.equal(promotionExecutionStatus(running).label, "In progress");

  const kargoOriginated = {
    ...pending,
    creationDispatch: { attemptCount: 0, phase: "not-applicable" },
    source: "kargo",
  };
  assert.equal(promotionDeliveryStatus(kargoOriginated).label, "Not required");
});

test("waiting Gates take precedence over active delivery and execution presentation", () => {
  const waiting = {
    ...base,
    gates: { requirements: [{ name: "network-idle", state: "blocking" }], state: "waiting" },
  };

  assert.deepEqual(
    [promotionOverallStatus(waiting).label, promotionOverallStatus(waiting).color],
    ["Waiting for network-idle", "yellow"],
  );
  assert.equal(
    promotionQueueStatus(waiting).description,
    "This Promotion is waiting for network-idle to pass or receive an override.",
  );
  assert.equal(promotionQueueStatus(waiting).label, "Awaiting gates");
  assert.equal(promotionDeliveryStatus(waiting).label, "Not started");
  assert.equal(
    promotionExecutionStatus({
      ...waiting,
      creationDispatch: { attemptCount: 1, phase: "delivered" },
    }).label,
    "Not started",
  );

  const succeeded = {
    ...waiting,
    creationDispatch: { attemptCount: 1, phase: "delivered" },
    kargoOutcome: { observedAt: "2026-11-11T12:00:00Z", phase: "Succeeded" },
  };
  assert.equal(promotionOverallStatus(succeeded).label, "Succeeded");
  assert.equal(promotionQueueStatus(succeeded).label, "Not released");
});

test("the queue reflects review approval, gate release, and cancellation", () => {
  assert.equal(promotionQueueStatus(base).label, "Not required");
  const reviewed = { ...base, reviewRequired: true, gates: { state: "waiting", requirements: [] } };
  for (const status of ["creating", "preparing", "pending", "rejected", "expired", "error"]) {
    assert.equal(promotionQueueStatus({ ...reviewed, status }).label, "Not started");
  }
  assert.equal(promotionQueueStatus(reviewed).label, "Awaiting gates");
  assert.equal(
    promotionQueueStatus({ ...reviewed, gates: { state: "released" } }).label,
    "Released",
  );
  assert.equal(promotionQueueStatus({ ...reviewed, gates: { state: "stopped" } }).label, "Stopped");
});

test("repeat actions follow terminal outcomes and wait for cancellation to finish", () => {
  for (const status of ["creating", "preparing", "pending", "approved", "expired"]) {
    assert.equal(promotionRepeatLabel({ ...base, status }), undefined);
  }
  for (const status of ["rejected", "error"]) {
    assert.equal(promotionRepeatLabel({ ...base, status }), "Retry");
  }
  for (const phase of ["Failed", "Errored", "Aborted", "Succeeded"]) {
    const promotion = { ...base, kargoOutcome: { phase } };
    assert.equal(promotionRepeatLabel(promotion), phase === "Succeeded" ? "Re-promote" : "Retry");
    assert.equal(
      promotionRepeatLabel({ ...promotion, cancellation: { state: "requested" } }),
      undefined,
    );
    assert.equal(
      promotionRepeatLabel({ ...promotion, cancellation: { state: "overtaken" } }),
      phase === "Succeeded" ? "Re-promote" : "Retry",
    );
  }
  assert.equal(promotionRepeatLabel({ ...base, creationDispatch: { phase: "failed" } }), "Retry");
  assert.equal(promotionRepeatLabel({ ...base, cancellation: { state: "completed" } }), "Retry");
});

test("Promotion release names the first unwaived scope policy after review", () => {
  const global = {
    key: "lock/global",
    title: "Global lock",
    type: "lock",
    state: "blocking",
    version: "1",
  };
  const stage = {
    key: "window/stage",
    title: "Stage window",
    type: "window",
    state: "blocking",
    version: "2",
  };
  const waiting = { ...base, gates: { state: "waiting", requirements: [global, stage] } };
  assert.equal(promotionOverallStatus(waiting).label, "Global lock active");
  global.overrides = [{ key: global.key, version: "1" }];
  assert.equal(
    promotionQueueStatus(waiting).description,
    "Stage window is closed. This Promotion can proceed when the window opens or an operator overrides it.",
  );
  assert.equal(promotionOverallStatus({ ...waiting, status: "pending" }).label, "Awaiting review");
});
