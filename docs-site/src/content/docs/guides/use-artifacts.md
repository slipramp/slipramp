---
title: Use Artifacts
description: Publish a Terraform output and consume its exact value in a pyinfra deploy.
---

## Publish a set of Terraform outputs

Suppose the `network` Target manages subnets and a `hosts` Target needs the
subnet IDs. On the Action that updates the network, declare `outputs` once
for the whole set.

```yaml
# network Target, under spec.actions
apply:
  intent: reconcile
  command: [./apply-and-publish.sh]
  outputs: {}
```

After a successful apply, have the script write the Terraform root outputs
directly to the default path. Use `outputs.path` for a different absolute path.

```sh
umask 077
terraform output -json > /slipramp/artifacts/outputs.json
```

For a plan/apply Action, put `outputs` alongside `phases` and write the file
from the apply command. The Harness creates the directory and uploads the
file. A missing or invalid file fails the Run even if the infrastructure
change already succeeded. If a Terraform or OpenTofu plan report shows no
changes, Slipramp skips review and apply. The current output set stays in
place because the apply command never runs.

:::caution[Protect sensitive values]
Terraform includes sensitive values in its JSON output. Redirect it to the
file and keep both producer and consumer scripts from printing secrets in
Run logs. Anyone with Target read access can see the keys and any value
marked `sensitive: false`. The complete source file is a sensitive Run Artifact.
:::

### Inspect the latest set

Open the Target's **Outputs** tab to view and copy strings as plain text,
including line breaks and tabs. Other values appear as formatted JSON.
Sensitive keys show only a **Sensitive** badge. Follow the producing Run
link to see which Action and commit supplied the set.

For JSON output in the CLI, run `slipramp target outputs TARGET_ID --format json`.

Every successful publication on this Target replaces the entire set.
Keys omitted from a new set disappear. Publishing `{}` clears all keys.
Failed Runs and Actions without `outputs` leave the current set in place.

### Use a key in another Target

Declare a file input on an Action in the same Repository.

```yaml
# hosts Target, under spec.actions
deploy:
  intent: reconcile
  command: [./deploy.sh]
  inputs:
    subnets:
      targetOutput: { target: network, key: subnet_ids }
```

The file `/slipramp/inputs/subnets` contains the JSON value of `subnet_ids`,
for example `["subnet-a", "subnet-b"]`. Strings retain their JSON quotes.
Read it with a JSON parser. The consuming Action receives the real value of a
sensitive key and has no access through this binding to other keys.

The key must exist when you start the Run. Queued Runs keep their original
values across later publications. Automatic execution requires a dependency trigger.

### Publish from another tool

A script can write the same JSON shape. Each key needs a `value` and a
boolean `sensitive` flag. Terraform's `type` field is optional.

```json
{
  "subnet_ids": { "value": ["subnet-a", "subnet-b"], "sensitive": false },
  "enabled": { "value": true, "sensitive": false },
  "connection": { "value": { "host": "db.internal" }, "sensitive": true }
}
```

The file can contain up to 1,024 keys and 1 MiB of UTF-8 JSON. For arbitrary
files or plaintext input, use a published Artifact as shown below.

## Run a consumer when an output changes

Suppose a Terraform `compute` Target creates hosts in the subnets published
by `network`. Declare the input once and reference its local name in a
dependency trigger.

```yaml
# compute Target, under spec.actions
apply:
  intent: reconcile
  command: [./apply-compute.sh]
  inputs:
    subnets:
      targetOutput: { target: network, key: subnet_ids }
  outputs: {}
  triggers:
    - name: subnets-changed
      dependency:
        inputs: [subnets]
      review: required
```

In `apply-compute.sh`, read the subnet list into a Terraform variable and
publish the resulting root outputs. This example assumes an initialized
working directory and an autonomous apply after Slipramp review.

```sh
#!/bin/sh
set -eu
umask 077
TF_VAR_subnet_ids="$(cat /slipramp/inputs/subnets)"
export TF_VAR_subnet_ids
terraform apply -input=false -auto-approve
terraform output -json > /slipramp/artifacts/outputs.json
```

For a phased Action, keep `inputs` at the Action level. Read the subnet IDs
in the plan Job, set any review requirement on `phases.apply`, and apply
the saved plan. Only the plan Job can read the upstream input.

If `compute` exports a JSON object called `inventory` mapping host names to
addresses, a pyinfra Target can use it directly.

```yaml
# baseline Target, under spec.actions
deploy:
  intent: reconcile
  command: [pyinfra, inventory.py, deploy.py, -y]
  inputs:
    hosts:
      targetOutput: { target: compute, key: inventory }
  triggers:
    - name: hosts-changed
      dependency:
        inputs: [hosts]
```

In `inventory.py`, create the pyinfra inventory from the mounted file.

```python
import json
from pathlib import Path

inventory = json.loads(Path("/slipramp/inputs/hosts").read_text())
hosts = list(inventory.values())
```

Start by running the network publisher. A new or changed subnet list
requests a reviewed compute Run. A changed inventory then starts pyinfra.
Unrelated keys do not start either Action. If hosts can be rebuilt at
the same addresses, include the instance IDs in the published inventory or
set `always: true` under `dependency` to react to every successful publication.

A trigger can select multiple inputs. Changing any selected value requests
delivery. If a Git change also triggers the consumer, Slipramp waits for
upstream work and combines matching pending requests with the same parameters
when the Git review requirement is sufficient. The resulting Run freezes all
inputs together. Manual Runs can still use existing publications.

### Require success without passing a value

To configure monitoring only after the baseline succeeds, declare the
ordering requirement and optionally subscribe to it.

```yaml
# monitoring Target, under spec.actions
deploy:
  intent: reconcile
  command: [./monitoring.sh]
  dependsOn:
    - target: baseline
      action: deploy
  triggers:
    - name: baseline-applied
      dependency:
        targets: [baseline]
```

Leave out `triggers` to keep the ordering requirement without automatically
starting monitoring. Starting monitoring never runs the baseline for you.
All Targets in a dependency chain must be in the same Repository. Cycles
fail catalog validation.

The **Dependencies** tab appears when a Target has upstream requirements or
downstream consumers. Open it to follow links in either direction.

**Waiting** means upstream work is pending. **Blocked** indicates a failed
or canceled upstream attempt. **Missing** means the required publication or
successful Run is unavailable. **Outdated** means the consumer has yet to
succeed with the current value. After correcting an upstream failure, run the
producer again to release waiting work.

## Pass an IAM user ARN to pyinfra

Suppose the `iam` Target manages an IAM user and a separate `hosts` Target
writes the user's ARN into application config. Both Targets belong to the same
Slipramp Repository. Their Runtimes and Placements can use different Clusters.

### Publish the ARN

Expose the ARN from the Terraform root module. This example marks it sensitive
so Terraform redacts it in normal plan and apply output.

```hcl
output "deploy_user_arn" {
  value     = aws_iam_user.deploy.arn
  sensitive = true
}
```

In the `iam` Target, declare the file on the Action that applies the change.
Set `sensitive: true` here to restrict downloads in Slipramp.

```yaml
# spec.actions
apply:
  intent: reconcile
  command: [./apply-and-publish.sh]
  artifacts:
    user-arn:
      description: ARN of the IAM user configured on application hosts.
      mediaType: text/plain
      publish: true
      sensitive: true
```

The Artifact name gives it the default path `/slipramp/artifacts/user-arn`. Set
`path` to override it. In `apply-and-publish.sh`, write the output to that
file after the apply command succeeds.

```sh
umask 077
terraform output -raw deploy_user_arn > /slipramp/artifacts/user-arn
```

The Harness creates the declared output directory and uploads the file. The
Server publishes it when the Run finishes successfully. Run this Action once
before starting a consumer. Viewers can see the Artifact's metadata. Downloading
its contents requires operator or administrator access and a read-capable
credential. The consuming Run receives the value through its bound input.

Terraform's `-raw` flag returns the plaintext value even for sensitive outputs.
Keep the redirection in place and avoid printing the value from either Action,
since Run logs are visible to viewers. [Terraform output reference](https://developer.hashicorp.com/terraform/cli/commands/output)

### Consume it in a deploy

Declare an input on the `hosts` Target's deploy Action:

```yaml
# spec.actions
deploy:
  intent: reconcile
  command: [pyinfra, inventory.py, deploy.py, -y]
  inputs:
    user-arn:
      targetOutput:
        target: iam
        action: apply
```

The input key selects the published Artifact and sets the local filename. To
use a different local name, set `targetOutput.name` to the published name.
Use `mountPath` to override the default `/slipramp/inputs/<input-name>`.

Read the file on the runner and write the configuration on the managed hosts.
This example runs the deploy with permission to write to `/etc/myapp` and
assign ownership to the application's `myapp` user.

```python
import json
from io import StringIO
from pathlib import Path

from pyinfra.operations import files

arn = Path("/slipramp/inputs/user-arn").read_text(encoding="utf-8").strip()
files.put(
    name="Configure the application's IAM user",
    src=StringIO(json.dumps({"user_arn": arn}) + "\n"),
    dest="/etc/myapp/identity.json",
    user="myapp",
    mode="600",
)
```

Start `hosts/deploy` normally. The Server records the Artifact ID and producing
Run under the input name `user-arn`. A deploy queued before the ARN changes
keeps its original value. An exact rerun reuses that value while retained.
A latest rerun resolves the current publication. The current value survives
ordinary Artifact expiry and failed applies. Removing the publication releases
its retention protection.

This Action has no dependency trigger. Manual, API, Git-triggered, and
scheduled Runs can all use this binding.

## Select an exact plan

Use an explicit `artifact` input when the consuming Action must run against the
same Target, commit, and catalog revision that produced the file. For example:

```yaml
inputs:
  plan:
    artifact:
      fromAction: preview
      compatibility: exact-catalog-revision
    mountPath: /slipramp/inputs/plan.tfplan
```

Start the apply Action from the producing Run, or supply
`--input plan=ARTIFACT_UUID` to `slipramp run create`.
