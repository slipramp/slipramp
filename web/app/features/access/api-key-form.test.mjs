import assert from "node:assert/strict";
import test from "node:test";

import {
  apiKeyCreateBody,
  apiKeyForScopeEditing,
  shouldRevalidateAPIKeys,
  updateScopeEditSearchParams,
} from "./api-key-form.ts";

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

test("only a single active key on the current page can be selected for editing", () => {
  const expiresAt = "2027-01-01T00:00:00Z";
  const loadedAt = Date.parse(expiresAt);
  const active = { id: "active" };
  const keys = [active, { id: "revoked", revokedAt: expiresAt }, { id: "expired", expiresAt }];

  assert.equal(
    apiKeyForScopeEditing(new URLSearchParams("editScopes=active"), keys, loadedAt),
    active,
  );
  for (const query of [
    "",
    "editScopes=revoked",
    "editScopes=expired",
    "editScopes=missing",
    "editScopes=active&editScopes=active",
  ]) {
    assert.equal(apiKeyForScopeEditing(new URLSearchParams(query), keys, loadedAt), undefined);
  }
});

test("changing the scope editor selection preserves pagination and skips presentation-only reloads", () => {
  const params = new URLSearchParams("page=2&other=value");
  const selected = updateScopeEditSearchParams(params, "active");
  assert.equal(selected.toString(), "page=2&other=value&editScopes=active");
  assert.equal(updateScopeEditSearchParams(selected).toString(), params.toString());

  const args = {
    currentUrl: new URL(`https://slipramp.test/access?${params}`),
    defaultShouldRevalidate: true,
    nextUrl: new URL(`https://slipramp.test/access?${selected}`),
  };
  assert.equal(shouldRevalidateAPIKeys(args), false);
  assert.equal(shouldRevalidateAPIKeys({ ...args, formMethod: "POST" }), true);
  args.nextUrl.searchParams.set("page", "3");
  assert.equal(shouldRevalidateAPIKeys(args), true);
});
