import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { parse } from "yaml";

import {
  apiKeyCreateBody,
  apiKeyIsActive,
  apiKeyRotationIsOpen,
  apiKeyScopeGroups,
  apiKeyScopesFromForm,
  normalizeRevokedAPIKeyFilter,
  retiringAPIKeyToken,
  shouldRevalidateAPIKeyRotation,
  showRevokedAPIKeys,
  updateAPIKeyRotation,
  updateRevokedAPIKeyFilter,
} from "./api-key-form.ts";

test("the scope groups offer every API key scope exactly once for creation and editing", async () => {
  const schema = new URL("../../../../api/components/authentication.yaml", import.meta.url);
  const { APIKeyScope } = parse(await readFile(schema, "utf8"));
  const formData = new FormData();

  for (const group of apiKeyScopeGroups) {
    assert.ok(group.label && group.scopes.length > 0);
    for (const scope of group.scopes) formData.append("scopes", scope.value);
  }

  const expected = APIKeyScope.enum.toSorted();
  assert.deepEqual(formData.getAll("scopes").toSorted(), expected);
  assert.deepEqual(apiKeyScopesFromForm(formData).toSorted(), expected);
});

test("parses the comma-separated scopes submitted by a Mantine checkbox group", () => {
  const formData = new FormData();
  formData.set("name", "deployment automation");
  formData.set("expiresAt", "2027-01-01T00:00:00Z");
  formData.set("scopes", "slipramp:read,slipramp:runs:write");

  assert.deepEqual(apiKeyCreateBody(formData), {
    expiresAt: "2027-01-01T00:00:00Z",
    name: "deployment automation",
    scopes: ["slipramp:read", "slipramp:runs:write"],
  });
});

test("accepts repeated scope fields and ignores unknown values", () => {
  const formData = new FormData();
  formData.set("name", "read-only automation");
  formData.append("scopes", "slipramp:read");
  formData.append("scopes", "unknown");

  assert.deepEqual(apiKeyCreateBody(formData), {
    expiresAt: undefined,
    name: "read-only automation",
    scopes: ["slipramp:read"],
  });
});

test("accepts the Kargo Promotion scopes", () => {
  const formData = new FormData();
  formData.set("name", "kargo production");
  formData.set("scopes", "slipramp:promotions:submit,slipramp:promotions:write");

  assert.deepEqual(apiKeyCreateBody(formData), {
    expiresAt: undefined,
    name: "kargo production",
    scopes: ["slipramp:promotions:submit", "slipramp:promotions:write"],
  });
});

test("accepts the Inbox acknowledgement scope", () => {
  const formData = new FormData();
  formData.set("name", "operations console");
  formData.set("scopes", "slipramp:read,slipramp:inbox:write");

  assert.deepEqual(apiKeyCreateBody(formData), {
    expiresAt: undefined,
    name: "operations console",
    scopes: ["slipramp:read", "slipramp:inbox:write"],
  });
});

test("accepts the Run review scope", () => {
  const formData = new FormData();
  formData.set("name", "review automation");
  formData.set("scopes", "slipramp:read,slipramp:runs:review");

  assert.deepEqual(apiKeyCreateBody(formData), {
    expiresAt: undefined,
    name: "review automation",
    scopes: ["slipramp:read", "slipramp:runs:review"],
  });
});

test("token status reflects key expiry, revocation, and the previous token deadline", () => {
  const retiresAt = "2027-01-01T00:00:00Z";
  const deadline = Date.parse(retiresAt);
  const previous = { retiresAt };
  const key = { previousToken: previous };

  assert.equal(apiKeyIsActive(key, deadline), true);
  assert.equal(apiKeyIsActive({ expiresAt: retiresAt }, deadline), false);
  assert.equal(apiKeyIsActive({ revokedAt: retiresAt }, deadline), false);
  assert.equal(retiringAPIKeyToken(key, deadline - 1), previous);
  assert.equal(retiringAPIKeyToken(key, deadline), undefined);
  assert.equal(retiringAPIKeyToken({ ...key, revokedAt: retiresAt }, deadline - 1), undefined);
});

test("the rotation form preserves unrelated URL state and skips presentation-only loads", () => {
  const params = new URLSearchParams("other=value");
  const next = updateAPIKeyRotation(params, true);

  assert.equal(next.toString(), "other=value&rotate=1");
  assert.equal(apiKeyRotationIsOpen(next), true);
  assert.equal(updateAPIKeyRotation(next, false).toString(), params.toString());

  for (const query of ["", "rotate=0", "rotate=1&rotate=1"]) {
    assert.equal(apiKeyRotationIsOpen(new URLSearchParams(query)), false);
  }

  const args = {
    currentUrl: new URL(`https://slipramp.test/access/key?${params}`),
    defaultShouldRevalidate: true,
    nextUrl: new URL(`https://slipramp.test/access/key?${next}`),
  };
  assert.equal(shouldRevalidateAPIKeyRotation(args), false);
  assert.equal(shouldRevalidateAPIKeyRotation({ ...args, formMethod: "POST" }), true);
  args.nextUrl.searchParams.append("rotate", "1");
  assert.equal(shouldRevalidateAPIKeyRotation(args), true);
});

test("the revoked filter resets pagination while preserving unrelated parameters", () => {
  const params = new URLSearchParams("page=2&other=value");
  const next = updateRevokedAPIKeyFilter(params, true);

  assert.equal(next.toString(), "other=value&showRevoked=1");
  assert.equal(showRevokedAPIKeys(next), true);
  assert.equal(normalizeRevokedAPIKeyFilter(next), false);
  assert.equal(updateRevokedAPIKeyFilter(next, false).toString(), "other=value");

  for (const filter of ["showRevoked=0", "showRevoked=1&showRevoked=1"]) {
    const invalid = new URLSearchParams(`${filter}&other=value`);
    assert.equal(normalizeRevokedAPIKeyFilter(invalid), true);
    assert.equal(invalid.toString(), "other=value");
  }
});
