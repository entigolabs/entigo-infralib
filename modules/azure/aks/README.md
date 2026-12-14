## Opinionated module for AKS creation ##

AKS cluster with the [AVM managed cluster module](https://github.com/Azure/terraform-azurerm-avm-res-containerservice-managedcluster):
Azure CNI Overlay + Cilium, NAT gateway egress (vpc), Workload Identity + OIDC issuer, Entra ID auth with Azure RBAC
(no local admin account) and API Server VNet Integration in the vpc apiserver subnet.

* Networking: [Azure CNI Overlay](https://learn.microsoft.com/azure/aks/concepts-network-cni-overview) with the
  AKS-managed Cilium dataplane. Pods get IPs from `pod_cidr` (default `10.244.0.0/16`), Services from `service_cidr`
  (`10.96.0.0/16`, kube-dns `10.96.0.10`), the Kubernetes conventions. Both are outside the VNet (pod traffic leaves
  with the node IP) and must not overlap the VNet, peered VNets or networks reachable over VPN/ExpressRoute. Create
  time only.
* Node pools `main`, `mon` and `tools` (labels `<pool>=true`, `mon=true:NoSchedule`).
  **`tools` is the AKS system pool** with the taint `CriticalAddonsOnly=true:NoSchedule` instead of `tools=true`:
  AKS system pods only tolerate that taint, so the tools charts tolerate it next to their `tools` toleration (in
  `values-azure.yaml`). The system pool can't be spot and can't be removed; `main` and `mon` are left out with
  `aks_<pool>_max_size: 0`.
  More pools: azure/aks-node-pool (one module per pool, not named main, mon or tools).
* `main` and `mon` are azure/aks-node-pool modules (`./aks-node-pool`) created after the cluster, so
  on a `kubernetes_version` change they upgrade after the control plane (AVM's own `agent_pools` upgrade in parallel
  and AKS rejects pools newer than the control plane). Changing their VM size, zones, max pods, disks or subnet
  rotates the pool (azurerm `temporary_name_for_rotation`): a temporary pool `<name>tmp` with the new settings is
  created, the old pool is deleted (AKS evicts its pods respecting PodDisruptionBudgets), the pool is recreated and the
  temporary one deleted, so pods move twice and the pool briefly needs twice its nodes. Switching spot deletes and
  recreates the pool. `tools` is the cluster's default system pool: a VM size change is applied in place (AKS replaces
  the nodes one by one), AKS rejects the other changes on it, they need a manual swap, see
  [Changing the tools pool](#changing-the-tools-pool).
* Pools are spread over every zone where their VM size is available in the region for the subscription (read from the
  Compute SKU list, zones restricted for the subscription are left out), `availability_zones` overrides it (`[]` = no
  zones). A VM size that isn't available in the region fails the plan.
* Non-spot pools upgrade with `aks_<pool>_max_surge` (default 10%), disks are `aks_<pool>_volume_type` (Managed or Ephemeral),
  nodes carry `created-by=entigo-infralib`. Cluster autoscaler settings: `auto_scaler_profile` (AKS defaults when
  null); the k8s cluster-autoscaler module is not used on Azure.
* Node resource group `<prefix>-nodes-<location>` (`node_resource_group_name`), created and managed by AKS, only
  settable at cluster creation.
* Version: `kubernetes_version` is a minor (N-1 of the latest GA, like the stable channel), AKS picks the latest
  patch at creation. No automatic upgrades by default: nodes get a new node image with every Kubernetes version
  upgrade or `az aks nodepool upgrade --node-image-only` (AKS can't pin a node image version).
  Automatic: `upgrade_channel: patch` and/or `node_os_upgrade_channel: NodeImage` (or `SecurityPatch`), both in the
  weekly `maintenance_window` (default Sunday 00:00 UTC, 4 hours).
* API server: private by default (`private_cluster_enabled`): the FQDN only resolves
  inside the VNet, so agent steps that use the cluster run in the vpc pipeline subnet (argocd steps attach by
  default) and people use the VPN. With
  `private_cluster_enabled: false` the public endpoint is limited to `api_server_authorized_ip_ranges` (`[]` = open)
  plus the vpc NAT gateway IPs (`nat_public_ips`), where agent jobs come from.
* `private_dns_zone_id`: central private DNS zone `private.<location>.azmk8s.io` (or `<subzone>.private...`) for the
  private API server, create time only. Without it AKS creates a zone per cluster (`<guid>.private...`) linked only to
  the cluster VNet, so hub/on-prem DNS can't resolve several clusters; one central zone per region, linked to the hub
  VNets, resolves all of them. The module gives the cluster identity Private DNS Zone Contributor on the zone and
  Network Contributor on the VNet, AKS links the zone to the cluster VNet.
* Private link cluster instead of API Server VNet Integration: `api_server_vnet_integration_enabled: false` and
  `api_server_subnet_id: ""` (vpc `aks_subnets: "[]"` leaves the subnet out); a central zone is then
  `privatelink.<location>.azmk8s.io`.
* `cluster_identity_id`: resource ID of the cluster's user assigned identity, default the prefix in the agent's
  resource group, create time only. `create_cluster_identity: false` uses an existing identity instead of creating it;
  it gets the same roles as a created one.
* `create_private_dns_zone_role: false`: the module doesn't assign Private DNS Zone Contributor on the zone, for an
  existing identity that has it already (e.g. a central zone in another team's subscription).
* Access: the identity that installs the module (normally the agent job identity) gets Azure Kubernetes Service RBAC
  Cluster Admin and keeps it, a later run by someone else doesn't replace it. Others who run the module or need admin
  access go to `admin_object_ids` (not the installing identity, the plan rejects it).
  The kubelet identity gets AcrPull on `acr_id` and `kubelet_additional_role_assignments`.
* `cluster_identity_providers`: OIDC login to the API server (e.g. the portal's Zitadel), the same input as aws/eks,
  next to Entra ID. Each entry becomes a JWT authenticator named by `identity_provider_config_name` or its key
  (lowercase letters and digits, at most 24): the token audience is `client_id`, the username is `username_claim`
  (default `sub`) and the groups the list in `groups_claim` (a plain claim name: the API server's CEL claims only
  allow field access), with `required_claims` checked. In practice only `groups` works: AKS refuses the expression
  for any other list claim (`InvalidJWTAuthenticator`, "allowed complexity limit"; API version
  `2026-09-02-preview`, with `role_grants`), so the issuer has to put the groups into `groups`. AKS requires every
  username and group to start with `aks:jwt:`, which the module puts before `username_prefix`/`groups_prefix`, so
  RBAC subjects are e.g. `aks:jwt:oidc:<group>`. `ca_certificate` (base64 PEM, like oracle/oke) is the CA bundle
  for an issuer with a private certificate. Only without API Server VNet Integration (`api_server_vnet_integration_enabled:
  false`, a private link or public cluster): AKS can't reach the issuer from VNet-integrated clusters yet
  ([Azure/AKS#6037](https://github.com/Azure/AKS/issues/6037)), the plan refuses the combination. AKS structured
  authentication is preview: the module registers the subscription feature
  `Microsoft.ContainerService/JWTAuthenticatorPreview` and then the resource provider again. The
  feature stays registered when the cluster is destroyed.
  ```
  cluster_identity_providers: |
    {
      zitadel = {
        client_id       = "<the workspace's OIDC application client id>"
        issuer_url      = "https://<tenant>.zitadel.cloud"
        username_claim  = "sub"
        username_prefix = "oidc:"
        groups_claim    = "groups"
        groups_prefix   = "oidc:"
      }
    }
  ```
* `agc_subnet_ids` (vpc `public_agc_subnets`) creates the workload identity of the ALB controller (k8s azure-gateway, one
  per cluster, service account `alb-controller-sa` in `alb_controller_namespace`, default `azure-gateway`): Reader +
  AppGw for Containers Configuration Manager on the node resource group, Network Contributor on every AGC subnet (one
  Application Gateway for Containers per /24). Output `alb_controller_client_id`.
  The azure/agc modules (bring-your-own AGCs with private frontends) give the same identity (output
  `alb_controller_principal_id`) Configuration Manager on their AGC and Network Contributor on their subnet.
* `lb_subnet_ids` (default none): Network Contributor for the cluster identity on every listed subnet other than the
  node subnet, so internal load balancer frontends can be placed there (e.g. a custom subnet). The vpc spoke control
  and service subnets are AGC subnets, not load balancer subnets.
* Encryption: when the kms module exists, its data key (`disk_encryption_key_id`) encrypts the OS disks of all pools
  (incl. azure/aks-node-pool) and by default the PVC disks through a disk encryption set, **only at cluster creation**
  (adding kms later fails the apply, the cluster isn't replaced). No etcd encryption with the kms config key yet:
  AKS KMS data encryption is still preview.
* `bootstrap_cache_enabled`: nodes pull AKS system images through acr-proxy (Premium, private endpoint,
  `aks_bootstrap_cache_rule`) instead of MCR.
* Control plane logs to Log Analytics with `control_plane_logs_enabled`, off by default (billed per ingested GB),
  encrypted with Microsoft managed keys (customer managed keys need a dedicated Log Analytics cluster).
* Egress uses the vpc NAT gateway (`outbound_type: userAssignedNATGateway`): a vpc without NAT gateway fails at cluster
  creation.

### Changing the tools pool ###
The disk size or type, zones, max pods and subnet of `tools` can't be changed by the module: the apply fails with e.g.
`OSDiskSizeGB is immutable. Provided value is 128, Please use current value 64`
([upstream issue](https://github.com/Azure/terraform-azurerm-avm-res-containerservice-managedcluster/issues/177)).
Swap the pool by hand through a temporary system pool, then change the input. The tools pods move twice and the pool
briefly needs twice its nodes; run no agent while it lasts.

1. Read the pool's settings into `POOL` as options:
   ```
   POOL=($(az aks nodepool show -g <resource group> --cluster-name <prefix> -n tools -o json | jq -r '[
     "--mode", .mode, "--node-vm-size", .vmSize, "--node-osdisk-size", .osDiskSizeGb, "--node-osdisk-type", .osDiskType,
     "--os-sku", .osSku, (if (.availabilityZones | length) > 0 then "--zones", .availabilityZones[] else empty end),
     "--max-pods", .maxPods, "--enable-cluster-autoscaler", "--min-count", .minCount, "--max-count", .maxCount,
     "--node-count", .minCount, "--max-surge", .upgradeSettings.maxSurge, "--vnet-subnet-id", .vnetSubnetId,
     "--node-taints", (.nodeTaints | join(",")), "--labels", (.nodeLabels | to_entries[] | "\(.key)=\(.value)"),
     "--tags", (.tags | to_entries[] | "\(.key)=\(.value)")] | join(" ")'))
   echo "${POOL[@]}"
   ```
2. Swap, one command at a time, with the new value after the pool's options (the last one wins); after each delete
   wait until no pod is pending:
   ```
   az aks nodepool add    -g <resource group> --cluster-name <prefix> -n toolstmp "${POOL[@]}"
   az aks nodepool delete -g <resource group> --cluster-name <prefix> -n tools
   az aks nodepool add    -g <resource group> --cluster-name <prefix> -n tools "${POOL[@]}" --node-osdisk-size 128
   az aks nodepool delete -g <resource group> --cluster-name <prefix> -n toolstmp
   ```
   If a delete is held up by a PodDisruptionBudget that allows no disruption (`kubectl get pdb -A`), add `--ignore-pdb`.
3. Set the input (`aks_tools_volume_size: 128`) and run the agent: the plan shows no changes or an in-place update of
   the pool, which AKS now accepts. Not earlier, the apply fails until the pool has the new value.

### Example code ###
```
    modules:
      - name: aks
        source: azure/aks
        inputs:
          aks_main_min_size: 2
          aks_main_max_size: 4
```
