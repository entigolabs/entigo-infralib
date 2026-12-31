# Kubernetes modules

Every folder under `modules/k8s/` is one module: a wrapper Helm chart around an
upstream chart, together with the cloud specific resources that chart needs and
the agent inputs that wire it to the rest of the platform.

Modules are deployed by the
[Infralib Agent](https://github.com/entigolabs/entigo-infralib-agent) in a step
of type `argocd-apps`. The agent renders one ArgoCD `Application` per module and
lets ArgoCD do the installing.

## Using a module

```yaml
steps:
  - name: apps
    type: argocd-apps
    modules:
      - name: hello-world
        source: hello-world
```

`source` is the folder name under `modules/k8s/`. `name` is what the module is
called in this platform, and it becomes both the ArgoCD `Application` name and
the namespace the module is installed into. The two are usually the same, but
they do not have to be — the same source can be deployed twice under different
names:

```yaml
      - name: grafana-team-a
        source: grafana
      - name: grafana-team-b
        source: grafana
```

Anything you put under `inputs:` is merged on top of the module's own values and
overrides them.

## Anatomy of a module

| File | Purpose |
|---|---|
| `Chart.yaml` | Wrapper chart metadata and the upstream chart dependency |
| `Chart.lock` | Resolved dependency digest, written by `helm dependency update` |
| `charts/*.tgz` | The vendored upstream chart, committed to the repository |
| `values.yaml` | Cloud neutral defaults for the wrapper and the upstream chart |
| `values-aws.yaml` / `values-google.yaml` / `values-azure.yaml` | Defaults that only apply on that cloud |
| `values-images.yaml` | Generated sha256 digests of the module's images, see [values-images.yaml](#values-imagesyaml) |
| `agent_input.yaml` | Agent templated values, the environment specific wiring |
| `agent_input_aws.yaml` / `agent_input_google.yaml` / `agent_input_azure.yaml` | Wiring that exists on one cloud only |
| `templates/` | Resources this repository owns, not the upstream chart |
| `templates/aws/`, `templates/google/`, `templates/azure/` | Cloud specific resources |
| `argo-apps.yaml` | Overrides merged into the generated ArgoCD `Application` |
| `agent.yaml` | Optional module metadata surfaced by the agent (UI URL, module type) |
| `test/` | Test environment inputs and Go tests, see [Tests](#tests) |
| `test.sh` | Entry point that runs the static and unit tests |
| `README.md` | Module specific documentation, when the module needs it |

A module that only ships its own manifests, for example `hello-world`,
`rbac-bindings`, `aws-storageclass`, `google-gateway` or the `crossplane-*`
provider modules, has no `charts/` folder and no dependencies in `Chart.yaml`.
Everything else in the table still applies.

## How values reach the cluster

This is the single most important thing to understand before editing a module.
The agent generates roughly this `Application`:

```yaml
spec:
  destination:
    namespace: '<module name>'
  sources:
    - repoURL: '<infralib repo>'
      targetRevision: '<module version>'
      path: "modules/k8s/<module source>"
      helm:
        ignoreMissingValueFiles: true
        valueFiles:
          - 'values.yaml'
          - 'values-<cloud>.yaml'
          - 'values-images.yaml'
        values: |
          <the rendered agent inputs>
```

So two different mechanisms deliver values, and they do not have equal weight.
The value files are read by ArgoCD straight from this repository at the module's
version. The agent inputs are merged and templated by the agent and written into
the `Application` as inline Helm values, which in Helm always beat value files.

From weakest to strongest:

| # | Source | Who supplies it |
|---|---|---|
| 1 | `values.yaml` | this repository |
| 2 | `values-<cloud>.yaml` | this repository |
| 3 | `values-images.yaml` | this repository, generated |
| 4 | `agent_input.yaml` | this repository, templated by the agent |
| 5 | `agent_input_<cloud>.yaml` | this repository, templated by the agent |
| 6 | `inputs:` in the agent config | the platform being deployed |

The dividing line between 1–3 and 4–6 is the principle to follow: **value files
hold what is true for every installation of this module, agent inputs hold what
can only be known once the module is placed in a real environment.** A chart
default, a resource limit, a security context or a hardcoded image tag belongs
in `values.yaml`. An account ID, a cluster OIDC issuer, a bucket name, a domain
or the name of another module belongs in `agent_input.yaml`.

Keeping that line clean is also what makes the static tests meaningful, because
they render the chart with the value files and nothing else.

### values.yaml

Cloud neutral defaults. Top level keys are `global:` plus one key per subchart,
named exactly as the dependency is named in `Chart.yaml`:

```yaml
global:
  cloudProvider: ""
  providerConfigRefName: ""

grafana:            # matches dependencies[].name in Chart.yaml
  enabled: true
```

Declare every key the templates read, even when the real value always arrives
from the agent. An undeclared key makes `helm template` fail in the static tests
and gives users of the module nothing to discover.

### values-aws.yaml and values-google.yaml

Only what genuinely differs per cloud, and always including `cloudProvider`:

```yaml
global:
  cloudProvider: "aws"                   # or "google"
  providerConfigRefName: "crossplane-aws"

grafana:
  persistence:
    storageClassName: "gp3"              # "standard" on google
```

`global.cloudProvider` is set here and nowhere else. It is what every cloud
specific template gates on, so it must never be templated by the agent.

### values-images.yaml

The sha256 digests of the images a module installs, so that what runs is the
exact content that was tested and not whatever a tag points at later. The file
is generated and committed, never written by hand, and it only ever adds a
digest to a reference the other value files already produce: `values.yaml` on
its own must keep rendering a working module that installs by tag. That is what
makes the file optional. A module without one, or an `Application` that leaves
it out of `valueFiles`, installs by tag exactly as before.

Only images we mirror are pinned, and a module gets the file when it is
converted, so most modules do not have one yet. The `crossplane-*` provider
modules are the first: `pullpush.sh digests` resolves the digest of every
provider package upstream and writes them under `imageDigests`, keyed by
`<package>:<version>`, and `pullpush.sh` copies those exact digests to the
mirror. A key carries the version, so a digest can never be applied to another
version: after a version bump that did not regenerate the file the packages
are installed by tag, and the mirror workflow fails until the file is
regenerated.

Pod images are pinned through the value that carries their tag.
`modules/k8s/pod-images.sh modules/k8s/<module>` finds the images in the
module's agent inputs, which already name every repository that can be pulled
through a registry proxy. The tag of such an image is the `tag` value next to
it: the script reads it from `values.yaml`, or from the subchart's defaults when
the module does not set it, resolves its digest and writes
`<tag>@sha256:<digest>` to the same value path in `values-images.yaml`:

```yaml
# agent_input.yaml
job:
  image: '{{ .toptout.ecr-proxy.hub_registry | "docker.io" }}/entigolabs/entigo-infralib-kubectl'
# values.yaml
job:
  tag: "v1.25.14"
# values-images.yaml
job:
  tag: v1.25.14@sha256:516c...
```

By default only the images we build ourselves are pinned, the script lists the
others as not pinned. An image that is already pinned in the file stays pinned,
so the images of another publisher are added by one run that names them, and
kept by every later run:

```sh
PIN=goharbor/ modules/k8s/pod-images.sh modules/k8s/harbor
```

The digest is the one the tag points to: the multi-arch index when the image
has one. The pin repeats the tag, so it has to be regenerated
whenever a tag changes. The static check enforces that: it renders the module
with and without `values-images.yaml` and fails when the file changes anything
other than adding a digest. `pullpush.sh digests` runs `pod-images.sh` for a
crossplane module whose file already has pod image digests.

## Agent inputs

`agent_input.yaml` is a Helm values file with agent replacement tags in it. The
agent resolves the tags while generating the `Application`, so the file is where
a module reaches out to the rest of the platform: Terraform outputs of the
infrastructure steps, and the inputs of the other modules deployed alongside it.

### Replacement tags

The tags used most in these modules:

| Tag | Resolves to |
|---|---|
| `.module.name` | this module's name |
| `.config.prefix` | the platform prefix, which identifies the environment |
| `.toutput.<source>.<key>` | a Terraform output of the module with that source |
| `.toptout.<source>.<key>` | the same, empty string when absent |
| `.tinput.<source>.<path>` | a value from another module in this step |
| `.toptin.<source>.<path>` | the same, empty string when absent |
| `.tmodule.<source>` | the name given to another module in this step |
| `.toptmodule.<source>` | the same, empty string when absent |

`<source>` is the module's source, not its name — `aws-alb`, `route53`,
`google-gateway`. Use `.tmodule` / `.toptmodule` when you need the name that
module was actually given, which is what its namespace is called.

`.tinput` and `.toptin` read the target module's merged values, so they see its
`values.yaml` and `values-<cloud>.yaml` too, not only its agent inputs. That is
why `{{ .toptin.aws-alb.global.internalGateway }}` works without anyone setting
`internalGateway` in the platform config — the default in `aws-alb/values.yaml`
answers it.

The full tag reference lives in the
[agent README](https://github.com/entigolabs/entigo-infralib-agent#overriding-config-values).

### Optional chains and `required`

An optional tag can be chained with `|`, and the first value that resolves to a
non-empty string wins. A quoted string at the end is a literal default:

```yaml
image:
  registry: '{{ .toptout.ecr-proxy.hub_registry | .toptout.gar-proxy.hub_registry | "docker.io" }}'
```

Ending the chain with `required` instead makes the agent fail — naming the whole
tag — when nothing in the chain resolved:

```yaml
grafana:
  route:
    main:
      parentRefs:
        - group: gateway.networking.k8s.io
          kind: Gateway
          name: "{{ .toptin.aws-alb.global.internalGateway | .toptin.google-gateway.global.internalGateway | required }}"
          namespace: "{{ .toptmodule.aws-alb | .toptmodule.google-gateway | required }}"
          sectionName: https
  grafana.ini:
    server:
      root_url: https://{{ .module.name }}.{{ .toptout.route53.int_domain | .toptout.dns.int_domain | required }}
```

This is what lets one file serve every cloud. On AWS the `aws-alb` and `route53`
links resolve and the google ones are empty; on Google it is the other way
round; on a platform that has neither, the deployment stops with a clear error
instead of quietly rendering an empty gateway name.

`required` must be last in the chain, must be preceded by at least one value,
and cannot be combined with a literal default — a default always resolves, so
the two together would be meaningless.

### One file, not two

Write the wiring in `agent_input.yaml` and use chains for the parts that differ.
Reach for `agent_input_aws.yaml` or `agent_input_google.yaml` only when
something exists on one cloud and has no counterpart on the other — an IAM role
built from `{{ .toutput.eks.oidc_provider }}`, a GCS bucket location, a
Workload Identity service account.

The per cloud files are merged on top of `agent_input.yaml`, so a key set in
both is decided by the cloud specific one.

Two things do not chain and still need splitting or restructuring:

- **Lists.** Maps are deep merged, lists are replaced whole. A list whose only
  cloud specific part is one field inside one element cannot be chained; either
  lift the differing field out of the list, or accept the duplication and keep
  the two copies in step.
- **Whole blocks that only exist on one cloud.** Chain the values, not the
  block.

### `global.prefix` arrives on its own

One value reaches every module without the module asking for it. While
generating the `Application`, the agent sets `global.prefix` on every
`argocd-apps` module, whether or not it appears in any `agent_input` file:

```
<platform prefix>-<step name>-<module name>
```

The platform prefix is the environment identifier — the `prefix` the platform
is deployed under, typically something short like `dev` or `test`. Step names
are normally the same in every environment, so the platform prefix is the part
that makes the value differ between them:

```
dev-apps-saml-proxy
test-apps-saml-proxy
```

That makes it the right thing to reach for whenever a module needs a name that
is stable for one installation and distinct from every other one — a cookie
name, a label value, an identifier in a shared external system.

Two things follow from how it is set:

- **Declare `prefix: ""` in `values.yaml`** like any other key the templates
  read. The real value always comes from the agent, but the declaration is what
  keeps the static tests rendering and what tells a reader the key exists.
- **You can override it, and sometimes you want to.** The agent fills the key in
  only when nothing else already has: `agent_input.yaml`,
  `agent_input_<cloud>.yaml` and the step's `inputs:` are merged first, in that
  order, and the prefix is written only if `global.prefix` is still missing
  afterwards. So `prefix: "{{ .config.prefix }}"` in an agent input replaces it
  with the bare environment identifier, dropping the step and module. That is
  the right call whenever the name only has to be unique per environment rather
  than per module — a bucket name, for instance, where `dev-loki` says
  everything that `dev-apps-loki` would. Just remember that the override
  applies to the whole module, so everything in it that reads `global.prefix`
  gets the shorter value.

Note that `.config.prefix` and `global.prefix` are not the same thing.
`.config.prefix` is the environment identifier on its own, and is what most
modules compose bucket names and IAM resource names out of. `global.prefix` is
the longer per module value above. Reach for the tag when you are building a
name, and for `global.prefix` when you want the identity of this one module in
this one environment.

## Module metadata

`agent.yaml` is what the module tells the platform about itself — the URL its UI
is served on, and the `module_types` other modules find it by. Its `metadata:`
values take replacement tags too, resolved after the module's inputs are merged,
with two tags of its own:

| Tag | Resolves to |
|---|---|
| `.sout.<key>` | a Terraform output of this module |
| `.input.<path>` | a value from this module's own merged inputs |

`.sout` is what the Terraform modules use — `aws/eks` and `oracle/dns` publish
their cluster and domain details that way. `.input` starts at the values root,
so it is `.input.grafana.ingress.hosts.0` for the wrapped chart's values and
`.input.<module>.<path>` in general.

Chains work here exactly as they do in the agent inputs, and `.input` is already
optional — a path that is not set resolves to an empty string instead of
failing, so it can be chained without an `opt` variant:

```yaml
metadata:
  ui_url: "https://{{ .input.grafana.ingress.hosts.0 | .input.grafana.route.main.hostnames.0 }}"
```

That is the shape to reach for whenever the hostname lives under the Ingress on
one cloud and under the Gateway API route on the rest. Prefer a value that is
templated for every cloud when the module has one — `argocd` sets
`global.domain` in `agent_input.yaml`, so its `ui_url` needs no chain at all.

The metadata keys are the portable part, so they keep the same names on every
cloud even when the outputs behind them do not: `oracle/oke` answers
`cluster_arn` with `{{ .sout.cluster_id }}`, and `oracle/dns` answers
`pub_cert_arn` with the certificate OCID.

## Cloud specific resources

Resources this repository owns live in `templates/`. A module that supports more
than one cloud puts the cloud specific ones in a folder named after the cloud:

```
templates/
  configMap.yaml          # rendered everywhere
  aws/
    role.yaml
    serviceAccount.yaml
    targetGroupConfiguration.yaml
  google/
    serviceAccount.yaml
    healthCheckPolicy.yaml
```

**The folder is organisation, not logic.** Helm renders every file under
`templates/` regardless of which folder it is in, so each cloud specific file
must also gate itself:

```yaml
{{- if eq .Values.global.cloudProvider "aws" }}
...
{{- end }}
```

Without the gate the resource is rendered on every cloud, and in the static
tests — where `cloudProvider` is empty — it is rendered with empty values.

Modules that only ever run on one cloud (`karpenter`, `cluster-autoscaler`,
`aws-alb`) may keep these files at the top level of `templates/` or in a folder
named after their purpose. They still carry the gate.

### Crossplane resources

Cloud resources are created through Crossplane rather than by the agent, so they
follow the deployment instead of being provisioned ahead of it. They are ordinary
templates under the cloud folder and share a shape:

```yaml
{{- if eq .Values.global.cloudProvider "aws" }}
apiVersion: iam.aws.upbound.io/v1beta1
kind: Role
metadata:
  name: {{ .Release.Name }}
  annotations:
    crossplane.io/external-name: "{{ .Release.Name }}"
    argocd.argoproj.io/sync-options: SkipDryRunOnMissingResource=true
    argocd.argoproj.io/sync-wave: '-2'
spec:
  forProvider:
    tags:
      created-by: entigo-infralib
    assumeRolePolicy: |
      ... {{ .Values.global.aws.account }} ... {{ .Values.global.aws.clusterOIDC }} ...
  providerConfigRef:
    name: {{ .Values.global.providerConfigRefName }}
{{- end }}
```

The recurring pieces:

- **`providerConfigRef.name: {{ .Values.global.providerConfigRefName }}`** —
  never hardcode `crossplane-aws` or `crossplane-google`, it comes from
  `values-<cloud>.yaml`.
- **`SkipDryRunOnMissingResource=true`** — the Crossplane CRDs may not exist yet
  the first time ArgoCD syncs the module.
- **A negative `sync-wave`** so the cloud resources are created before the
  workload that needs them. `-3` for activation policies, `-2` for the resources
  themselves is the usual split.
- **`crossplane.io/external-name`** where the cloud resource must have a
  predictable name.
- **`created-by: entigo-infralib`** in tags or labels, so the resources are
  identifiable in the cloud account.
- **A `ManagedResourceActivationPolicy`** (`mrap.yaml`) listing the managed
  resource kinds the module uses, at sync-wave `-3`.

The values these templates read — account, project, OIDC issuer, KMS key —
always come from the agent inputs, never from a value file:

```yaml
global:
  aws:
    account: "{{ .toutput.eks.account }}"
    clusterOIDC: "{{ .toutput.eks.oidc_provider }}"
```

## Template file names

**camelCase, starting lowercase.** One resource per file, named after what the
file contains:

```
role.yaml
rolePolicyAttachment.yaml
serviceAccount.yaml
configMap.yaml
priorityClass.yaml
targetGroupConfiguration.yaml
```

Not `Role.yaml`, not `serviceaccount.yaml`, not `RolePolicyAttachment.yaml`.
The Kubernetes kind is written `ServiceAccount`, but the file that holds it is
not — camelCase always starts small, so the first letter is lowercase even when
the kind's is not.

Helm does not care what a template is called, so this is purely for the people
reading the folder. It is worth keeping to, because a folder that mixes
`configmap.yaml`, `configMap.yaml` and `ConfigMap.yaml` gives no clue which one
to write next.

## Updating the upstream chart

1. Bump the version under `dependencies:` in `Chart.yaml`.
2. Run `helm dependency update` in the module folder. This downloads the new
   `charts/*.tgz` and rewrites `Chart.lock`.
3. Commit `Chart.yaml`, `Chart.lock` and the new tarball, and delete the old
   one. The tarball is vendored on purpose: ArgoCD must be able to render the
   chart from this repository alone.
4. Diff the upstream values against ours. New required keys have to be added to
   `values.yaml`, renamed keys have to be followed in `values.yaml`,
   `values-<cloud>.yaml` and the agent inputs.
5. Run `./test.sh` in the module folder.

`version:` and `appVersion:` of the wrapper chart are not tied to the upstream
chart and are not bumped as part of a dependency update. What gets deployed is
decided by the infralib release tag, which the agent writes into the
`Application` as `targetRevision`.

Most of this is done automatically: a bot opens `chore(deps): update ...` pull
requests on `auto-k8s-<module>` branches, changing only the dependency version,
`Chart.lock` and the tarball. Steps 4 and 5 are the parts a human still has to
do.

Charts whose CRDs we manage ourselves — `aws-alb` is the current example — have
extra steps documented in the module's own README, because Helm does not install
subchart `crds/` and ArgoCD renders with `helm template`, which skips `crds/`
entirely. Those CRDs are copied into `templates/` instead.

## Tests

`./test.sh` in a module folder runs static tests, then unit tests if the module
has any. Both also run in CI for every module touched by a pull request.

### Static tests

`helm lint --strict`, `helm template` and `kube-score`, run against the chart
**with `values.yaml` only**. No `values-<cloud>.yaml`, no agent inputs, no
platform config.

That is deliberate — it is the one render that has to work with nothing but what
this repository ships. It also means `global.cloudProvider` is empty, so nothing
under `templates/aws/` or `templates/google/` is exercised. Cloud specific
templates are covered by the unit tests, not here.

#### test/static_values.yaml

Some charts cannot render at all without a value that only ever arrives from the
agent — a cluster name, a bucket, a storage schema. `helm template` fails, and
the module has no way to pass a static test.

For those, `test/static_values.yaml` supplies the minimum placeholder set, and
the static tests add it with `-f`:

```yaml
# aws-alb/test/static_values.yaml
aws-load-balancer-controller:
  clusterName: test
```

Keep it as small as it can be. It exists to make rendering possible, not to
model a realistic installation — anything you can give a sensible default to
belongs in `values.yaml` instead. Five modules currently need one.

### Test environment inputs

`test/<cloud>_<env>.yaml` — `aws_pri.yaml`, `aws_biz.yaml`, `google_pri.yaml`,
`google_biz.yaml`, `azure_pri.yaml`, `azure_biz.yaml` — are the module's `inputs:` for the test platform of that
cloud and environment. CI copies each one into the generated agent config as
that module's input file, so they are agent inputs and support the same
replacement tags.

**A module is only deployed into a test environment if the matching file
exists.** An empty file is fine and means "deploy with defaults"; no file means
"do not test this module there". That is how single cloud modules stay out of
the other cloud's clusters.

Test environments are short lived and reachable without a VPN, so it is normal
and intentional for a test file to point an otherwise internal service at the
external gateway:

```yaml
global:
  internalGateway: external
```

Do not treat that as a mistake to clean up.

`test/templates/` holds throwaway manifests that a test applies to a cluster —
a backend deployment and service to route to, for example. They are not part of
the chart.

### Unit tests

`test/k8s_unit_basic_test.go` runs with terratest against the live test clusters
after the agent has deployed the module, one test function per cloud and
environment. This is where cloud specific templates actually get verified.

## Coverage: tests and image digests

What each module is tested with in each cloud, how many of its images are
installed by sha256 digest, and how its incoming connections are limited.

**Tests**, per cloud:

- 🟢 the test uses the module: it creates a resource through it, reads data
  from it, or checks what it wrote in the cloud.
- 🟡 the test only checks that the module is installed and running (its
  workloads or resources are available, its route answers).
- 🔴 the module is not installed in the test environments of that cloud (no
  `test/<cloud>_<env>.yaml`), so nothing is tested there.
- ✖ the module does not belong in that cloud: it installs something of
  another cloud, like `aws-alb` or `crossplane-google`.

**Digests**, with the number of pinned images out of all images:

- 🟢 every image is installed by digest.
- 🟡 some are.
- 🔴 none is.
- – the module installs no image.

**Firewall**, the NetworkPolicies of the namespace the module is installed
into, ranked on incoming connections (ingress):

- 🟢 the namespace has a default deny policy for ingress (empty `podSelector`,
  no ingress rule) and every pod has a policy that allows only the access it
  needs.
- 🟢🟢 the same, and the egress of every pod is limited to what it needs too.
- 🟡 the namespace has a default deny policy for ingress, but the policies of
  its pods allow more than is needed (any source, all ports).
- 🔴 the namespace has no default deny policy for ingress.
- ✖ the module runs no pod, so NetworkPolicies do not apply to it.

A policy that selects every pod the module runs today is not a default deny: a
pod added later is open. A module that installs into the namespace of another
one (the `crossplane-*` providers) is ranked by that namespace. The rank is one
for all clouds, the lowest of them: on AWS it is read from the policies in the
`biz` and `pri` test clusters, on the other clouds from the rendered chart.

The images are counted in the chart rendered with `values.yaml` and
`values-images.yaml`: the `image:` of every container and the `package:` of
every Crossplane provider and function, Helm test hooks left out.

| Module | Digests | Firewall | AWS | Google | Azure | Oracle |
|---|---|:-:|:-:|:-:|:-:|:-:|
| alloy | 🔴 0/1 | 🟡 | 🟢 | 🟢 | 🟢 | 🟢 |
| argocd | 🟡 1/3 | 🔴 | 🟡 | 🟡 | 🟡 | 🟡 |
| authz-controller-cluster | 🟢 1/1 | 🟡 | 🟢 | 🟡 | 🟡 | 🟢 |
| aws-alb | 🟡 1/2 | 🔴 | 🟢 | ✖ | ✖ | ✖ |
| aws-storageclass | 🟢 1/1 | 🟢 | 🟢 | ✖ | ✖ | ✖ |
| azure-gateway | 🔴 0/3 | 🔴 | ✖ | ✖ | 🟢 | ✖ |
| cert-manager | 🔴 0/3 | 🔴 | 🟢 | 🔴 | 🟢 | 🔴 |
| cilium | 🟢 4/4 | 🔴 | ✖ | ✖ | ✖ | 🟡 |
| cluster-autoscaler | 🔴 0/1 | 🟡 | 🟡 | 🔴 | 🔴 | 🟡 |
| crossplane-aws | 🟢 4/4 | 🔴 | 🟢 | ✖ | ✖ | ✖ |
| crossplane-azure | 🟢 6/6 | 🔴 | ✖ | ✖ | 🟢 | ✖ |
| crossplane-core | 🟡 1/2 | 🔴 | 🟡 | 🟡 | 🟡 | 🟡 |
| crossplane-google | 🟢 4/4 | 🔴 | ✖ | 🟢 | ✖ | ✖ |
| crossplane-kafka | 🟢 1/1 | 🔴 | 🟡 | 🔴 | 🔴 | 🔴 |
| crossplane-oracle | 🔴 0/6 | 🔴 | ✖ | ✖ | ✖ | 🟢 |
| crossplane-sql | 🟢 1/1 | 🔴 | 🟡 | 🔴 | 🔴 | 🔴 |
| entigo-portal-agent | 🟢 1/1 | 🟢🟢 | 🟡 | 🔴 | 🔴 | 🔴 |
| entigo-vulnerability-agent | 🔴 0/1 | 🟢 | 🟡 | 🔴 | 🔴 | 🔴 |
| external-dns | 🔴 0/1 | 🟡 | 🟢 | 🟢 | 🟢 | 🟡 |
| external-secrets | 🔴 0/1 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 |
| extra-ca | – | ✖ | 🟢 | 🟢 | 🟢 | 🟢 |
| google-gateway | – | ✖ | ✖ | 🟡 | ✖ | ✖ |
| grafana | 🔴 0/3 | 🔴 | 🟡 | 🟡 | 🟡 | 🟡 |
| harbor | 🟢 9/9 | 🟡 | 🟢 | 🟢 | 🟢 | 🔴 |
| hello-world | 🔴 0/1 | 🟡 | 🟡 | 🟡 | 🔴 | 🔴 |
| istio-base | – | ✖ | 🟡 | 🟡 | 🟡 | 🟡 |
| istio-gateway | 🔴 0/1 | 🔴 | 🟡 | 🟡 | 🟡 | 🔴 |
| istio-istiod | 🔴 0/4 | 🔴 | 🟡 | 🟡 | 🟡 | 🟡 |
| karpenter | 🟢 1/1 | 🟡 | 🟡 | ✖ | ✖ | ✖ |
| kiali | 🔴 0/1 | 🟡 | 🟡 | 🟡 | 🟡 | 🔴 |
| kube-state-metrics | 🔴 0/1 | 🟡 | 🟢 | 🟢 | 🟢 | 🟢 |
| kyverno | 🔴 0/5 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 |
| loki | 🔴 0/3 | 🟡 | 🟢 | 🟢 | 🟢 | 🟢 |
| metrics-server | 🔴 0/1 | 🟡 | 🟡 | ✖ | ✖ | 🟡 |
| mimir | 🔴 0/2 | 🔴 | 🟢 | 🟢 | 🟢 | 🟢 |
| oci-native-ingress-controller | 🔴 0/1 | 🔴 | ✖ | ✖ | ✖ | 🟢 |
| oracle-gateway | – | ✖ | ✖ | ✖ | ✖ | 🟡 |
| platform-apis | 🟢 16/16 | 🟡 | 🟢 | 🟡 | 🟢 | 🟢 |
| prometheus | 🔴 0/5 | 🔴 | 🟡 | 🟡 | 🟡 | 🟡 |
| rbac-bindings | – | ✖ | 🟡 | 🔴 | 🔴 | 🔴 |
| saml-proxy | 🔴 0/1 | 🟡 | 🟡 | ✖ | ✖ | ✖ |
| tempo | 🔴 0/1 | 🟡 | 🟢 | 🟢 | 🔴 | 🔴 |
| trivy | 🔴 0/2 | 🟡 | 🟡 | 🟡 | 🟡 | 🟡 |
| wireguard | 🔴 0/4 | 🔴 | 🟡 | 🟡 | 🟡 | 🔴 |

Summary. The score is the share of green among the modules that have images
(digests), run pods (firewall) or belong in the cloud (tests):

| | Digests | Firewall | AWS | Google | Azure | Oracle |
|---|:-:|:-:|:-:|:-:|:-:|:-:|
| 🟢 | 12 | 3 | 14 | 9 | 11 | 9 |
| 🟡 | 3 | 17 | 22 | 16 | 13 | 14 |
| 🔴 | 24 | 19 | 0 | 7 | 8 | 12 |
| **Green of applicable** | **31% (12 of 39)** | **8% (3 of 39)** | **39% (14 of 36)** | **28% (9 of 32)** | **34% (11 of 32)** | **26% (9 of 35)** |

`platform-apis` is tested from its own repository, where its tests run on AWS,
Oracle and Azure.

The table is written by hand. Update the row of a module and the summary when
its tests, its `values-images.yaml` or its NetworkPolicies change.

## Adding a new module

1. `Chart.yaml` with the upstream dependency, then `helm dependency update`.
2. `values.yaml` with every key the templates read, `values-<cloud>.yaml` with
   `global.cloudProvider` and the per cloud differences.
3. `agent_input.yaml` for the wiring, chained across clouds; per cloud input
   files only for what exists on one cloud alone.
4. `templates/` for the resources we own, one resource per camelCase named
   file, cloud specific ones under `templates/<cloud>/` and gated on
   `global.cloudProvider`.
5. `argo-apps.yaml` if the module needs sync options, ignored differences or
   namespace labels.
6. `test.sh` copied from an existing module — it is the same four lines
   everywhere (the framework's `templates/module-test.sh`).
7. `test/<cloud>_<env>.yaml` for each environment the module should be deployed
   into, and `test/k8s_unit_basic_test.go` to assert it came up (see the
   framework's README for the test API).
8. `test/static_values.yaml` only if the chart cannot render without it, and
   `test/module.yaml` with `pin_step: true` if the module can only be installed
   once per cluster, or `kube_score_ignore` for checks an upstream part of the
   chart fails by design.
9. Add the module to the `apps` step of each `environments/<cloud>_<env>.yaml`
   it has an input file for, with a `name:` only when the application must not
   be called `<module>-<prefix>`.
10. Run `./test.sh static modules/k8s/<module>` and `modules/k8s/<module>/test.sh`
    before opening the pull request.

## Deprecating a module

A module is never simply deleted. Platforms that have not run the migration yet
would break on the next agent run, so a replaced module keeps shipping,
unchanged, until everyone has moved off it.

1. Set `deprecated: true` in the module's `Chart.yaml`. This is Helm's own
   field, so `helm template` prints `this chart is deprecated` on stderr and
   `helm show chart` reports it, and it is what the tooling keys off — the
   framework's update report skips deprecated modules so an upstream
   release does not turn into an update pull request for a module nobody is
   supposed to adopt.
2. Write the module's `README.md`, starting with a `## Deprecated` section that
   names the replacement, followed by numbered migration steps: the agent
   configuration before and after, how to verify the replacement is working,
   and how to remove the old app and namespace.
3. Remove the module from every `environments/<cloud>_<env>.yaml` and delete
   its `test/<cloud>_<env>.yaml` files. A module no step lists is in no test
   platform, and its test skips itself: keep `test/k8s_unit_basic_test.go` and
   `test.sh` in case the module is ever picked back up, they cost nothing.
5. Leave `Chart.yaml`'s dependency, `values*.yaml`, the agent inputs and
   `templates/` exactly as they are. Existing installations keep rendering the
   same manifests.

The module can be deleted once no platform references it any more.
