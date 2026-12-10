---
title: Use Artifacts
description: Publish a Terraform output and consume its exact value in a pyinfra deploy.
---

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

Publishing alone does not start a deploy. Manual, API, Git-triggered, and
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
