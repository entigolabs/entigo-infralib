# oracle-gateway

The shared ingress edge for OKE: one or more Kubernetes Gateway API `Gateway`s, served by
Istio (`gatewayClassName: istio`), each fronted by `modules/k8s/oci-native-ingress-controller`
(NIC) instead of a Kubernetes `LoadBalancer` Service. Plays the same role for Oracle that
`modules/k8s/aws-alb`/`modules/k8s/google-gateway` play for their own clouds, and follows the
same `gateways` map convention those two modules use.

Requires, in this order: `istio-base` + `istio-istiod` (wave 1), `oci-ingress` (wave 2), then
this module (wave 3). The NIC skips an Ingress whose `IngressClass` does not exist yet and never
looks at it again, so the `internal`/`external` classes `oci-ingress` creates have to exist
before this module's Ingresses do.

## Why NIC fronts this instead of a LoadBalancer Service

A Gateway API `Gateway` normally gets its own `LoadBalancer` Service, provisioned by the
Kubernetes Cloud Controller Manager (CCM). That was tried here first and reverted: the
CCM's only TLS annotation (`service.beta.kubernetes.io/oci-load-balancer-tls-secret`) takes
a Kubernetes Secret, not an OCID - and the *only* way to get a Terraform-issued OCI
Certificate's actual PEM content (rather than a reference to it) is to shell out to the
`oci` CLI, since the `oracle/oci` Terraform provider has no data source for it. That's a
real, working fix (an `external` data source), but it's also the first CLI-shellout
anywhere in this codebase, and genuinely novel machinery for what used to be one annotation.

Fronting with NIC instead sidesteps the whole problem: NIC already terminates client TLS
from a plain certificate OCID (`templates/ingress.yaml`) - the same way every app's
`Ingress` already worked before this migration - and Istio's Gateway just becomes NIC's
backend, exactly as an app's own pods were before. Nothing here needs the wildcard
certificate's actual PEM content at all.

## The `Ingress` and the `Gateway` are two separate TLS sessions

`templates/ingress.yaml` is a wildcard-host `Ingress` using the real wildcard certificate
by OCID - the client-facing TLS session, same as NIC has always worked.
`templates/gateways.yaml`'s `Gateway` listener is a *second*, independent TLS session
between NIC and Envoy, using a throwaway self-signed certificate (`templates/secret.yaml`)
that exists only so this hop is encrypted rather than plaintext.

That second certificate's chain of trust does not matter, and is not checked: traced
through NIC's actual production source
(`pkg/loadbalancer/loadbalancer.go`/`pkg/controllers/ingress/util.go` in
`oracle/oci-native-ingress-controller`), its backend TLS support only ever sets
`TrustedCertificateAuthorityIds` on the OCI load balancer's backend set - it never sets
`VerifyPeerCertificate`, which the OCI SDK defaults to `false` when unset. So
`backend-tls-enabled` (left at its default, `true`, unlike every app's `Ingress` before it)
genuinely produces encrypted-but-unverified TLS today, not full verification, regardless of
what certificate or CA is attached. The actual protection against something impersonating
Envoy on this hop is OCI's own network fabric, not this certificate: OCI binds each
instance's expected IP address to the physical port it is connected to, with a reverse-path
check against encapsulation tampering, so nothing else on the VCN can spoof its way onto
this path in the first place.

## One module, one namespace, a `gateways` map

Unlike the two-Helm-release design this module started with, a single release now creates
every Gateway named in `.Values.gateways` - any map entry with `enabled: true` and a `domain`
becomes a `Gateway`/`Ingress`/backend-tls `Secret`/options `ConfigMap`, all named after the
entry's key, the way `aws-alb` names its own. The built-in entries:

```yaml
gateways:
  external:
    enabled: true
    ingressClassName: external
    certificateOcid: ""   # set by agent_input_oracle.yaml from .toutput.dns.pub_cert_ocid
    domain: ""            # set by agent_input_oracle.yaml from .toutput.dns.public_domain
  internal:
    enabled: true
    ingressClassName: internal
    certificateOcid: ""   # .toutput.dns.int_cert_ocid
    domain: ""            # .toutput.dns.private_domain
  service:
    enabled: true
    ingressClassName: service
    certificateOcid: ""   # set by the deployment
    domain: ""            # set by the deployment
```

`service` is for applications that networks reach without reaching the platform tools behind
`internal`, through `modules/k8s/oci-native-ingress-controller`'s `service` class. No zone is
created for it, so it is deployed only once the deployment sets its `domain`, a name inside a
zone external-dns publishes into, and the OCID of a certificate covering `*.<domain>`.

Each still gets its own OCI load balancer and `IngressClass` - the same `external`/`internal`
split every app's `Ingress` already had - but both now live in one namespace
(`oracle-gateway`) under one Helm release, the way `aws-alb`/`google-gateway` handle
theirs. istiod (the control plane) stays a single shared
install regardless of how many gateways are enabled - only the data-plane Envoy workload
duplicates per gateway.

A deployment that needs a third gateway (a partner-facing one, say) adds another map entry
with its own `ingressClassName`/`certificateOcid`/`domain` - no new module, no new Helm
release.

## Certificates from cert-manager

`certificateIssuer` names a cert-manager `ClusterIssuer`, as in `modules/k8s/azure-gateway`: each
gateway gets a wildcard `Certificate` and NIC serves it in place of `certificateOcid`. Such a
deployment needs no `oracle/pca` (`oracle/kms` `create_ca_key: false`, `oracle/dns`
`create_certificate = false`), but the `cert-manager` and `external-secrets` modules.

NIC imports the Secret into OCI Certificates, which wants a common name on the certificate and the
server certificate apart from its chain. The common name is `*.<domain>` and may be 64 characters
at most, so the domain 62. cert-manager puts an intermediate CA next to the server
certificate in `tls.crt` and the root in `ca.crt`, and NIC then passes all of `tls.crt` as the server
certificate. So an `ExternalSecret` copies the Secret into `<gateway>-lb-tls` with the whole chain in
`tls.crt` and no `ca.crt`, the layout NIC splits itself, and the `Ingress` uses that copy. A renewed
certificate reaches the load balancer within the copy's refresh interval.

The issuer has to deliver its root in `ca.crt`, as a Vault or CA issuer does: OCI Certificates wants the chain up
to the root, so an ACME issuer such as `letsencrypt` does not work here. OCI keeps the imported certificate under
the name `oci-nic-<Secret UID>` and does not let its names change: after a change of `domain`, or an import that
ended FAILED, delete the Secret `<gateway>-lb-tls` so the copy is made anew. NIC never deletes what it imported.

## A gateway exists only for a kind of zone that exists

`external` takes its domain from `modules/oracle/dns`'s `public_domain`, `internal` from
`private_domain`, and each is empty when there is no zone of that kind. A gateway without a
domain is not deployed, so each zone gets only the load balancer of its own kind:

| Zones              | Gateways                |
|--------------------|-------------------------|
| public and private | `external`, `internal`  |
| public only        | `external`              |
| private only       | `internal`              |

A module that attaches to the missing gateway gets no route until it is pointed at the other
one. With only a public zone, argocd, grafana and prometheus stay on `internal` and are
unreachable until the deployment sets `global.internalGateway: external` here - the opt-in
that makes them public, and which `test/oracle_biz.yaml` and `test/oracle_pri.yaml` set. With
only a private zone, as in the EU Sovereign Cloud (OC19), the modules that ask for `external`
need `global.externalGateway: internal`.

Setting a gateway's `domain` and `certificateOcid` in the config deploys it regardless of the
zones, and `enabled: false` still turns one off.

## How apps attach

Apps use a Gateway API `HTTPRoute` naming the specific gateway they need via `parentRefs`:

```yaml
parentRefs:
  - group: gateway.networking.k8s.io
    kind: Gateway
    name: internal
    namespace: oracle-gateway
    sectionName: https
```

(`external` for anything that must be reachable before the VPN is up - see
`modules/k8s/wireguard`'s pubkey endpoint.) There is only one listener per gateway, so
`sectionName` is not load-bearing the way it would be with multiple listeners - set anyway
for clarity and so a future second listener can't silently start matching routes that never
asked for it.

## Gotchas worth knowing

- **The generated Service must stay `ClusterIP`.** Istio defaults a Gateway's Service to
  `LoadBalancer`, which the CCM would then provision into a second, unwanted, billed OCI
  load balancer - `networking.istio.io/service-type: ClusterIP` on each `Gateway`'s own
  `metadata.annotations` is what stops that.
- **An Istio gateway pod does not listen on a port until a listener binds it.** The OCI
  load balancer's backend stays unhealthy until its Gateway exists and is Programmed.
- **The backend certificate churns on every Helm render unless reused.** `genSelfSignedCert`
  produces fresh output every time, so `templates/secret.yaml` looks up each gateway's
  existing Secret and reuses its key material across upgrades - same pattern, same reason, as
  `oci-native-ingress-controller`'s own webhook certificate. `argo-apps.yaml` still ignores
  this Secret's `/data`, since a first sync (nothing to look up yet) renders fresh anyway.
