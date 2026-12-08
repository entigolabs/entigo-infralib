locals {
  # OCI returns available versions oldest-first. Match on the bare number so the request
  # works whether or not OKE prefixes its versions with "v", and accept either a minor
  # (newest patch of it) or an exact version. An empty list here means OKE no longer offers
  # var.kubernetes_version, which fails the plan rather than silently moving the cluster.
  versions  = data.oci_containerengine_cluster_option.this.kubernetes_versions
  requested = trimprefix(var.kubernetes_version, "v")
  matching_versions = [
    for v in local.versions : v
    if trimprefix(v, "v") == local.requested || startswith(trimprefix(v, "v"), "${local.requested}.")
  ]
  kubernetes_version = local.matching_versions[length(local.matching_versions) - 1]

  # OCI rejects a private subnet for the endpoint when is_public_ip_enabled is true
  # ("must be a public subnet if public ip enabled"), so the subnet choice must follow it.
  endpoint_subnet_id = var.is_public_ip_enabled ? var.public_subnet_id : var.private_subnet_id

  # An empty cluster_identity_providers means "no OIDC".
  oidc_enabled = length(var.cluster_identity_providers) > 0

  # Whether the existing cluster has OIDC on, so that turning it off sends "enabled = false"
  # once. False before the cluster exists.
  oidc_on_in_oci = anytrue([
    for c in data.oci_containerengine_clusters.current.clusters :
    try(c.options[0].open_id_connect_token_authentication_config[0].is_open_id_connect_auth_enabled, false)
  ])

  main_subnet_ids  = length(var.oke_main_subnet_ids) > 0 ? var.oke_main_subnet_ids : var.node_subnet_ids
  mon_subnet_ids   = length(var.oke_mon_subnet_ids) > 0 ? var.oke_mon_subnet_ids : var.node_subnet_ids
  tools_subnet_ids = length(var.oke_tools_subnet_ids) > 0 ? var.oke_tools_subnet_ids : var.node_subnet_ids

  # cluster-autoscaler discovers node pools by the cluster-autoscaler tag and reads each pool's
  # limits from minSize and maxSize. A pool with max size 0 stays untagged, so the autoscaler
  # never shrinks a pool it was not given.
  pool_sizes = {
    main  = { min = var.oke_main_min_size, max = var.oke_main_max_size }
    mon   = { min = var.oke_mon_min_size, max = var.oke_mon_max_size }
    tools = { min = var.oke_tools_min_size, max = var.oke_tools_max_size }
  }
  autoscaler_tags = {
    for pool, size in local.pool_sizes : pool => size.max > 0 ? {
      cluster-autoscaler = "enabled"
      minSize            = tostring(size.min)
      maxSize            = tostring(size.max)
    } : {}
  }
}

# oracle/vpc doesn't create any security lists/NSGs of its own, so subnets fall back to
# the VCN's auto-created default security list, which only allows SSH-22 and ICMP path
# discovery inbound - nothing on 6443/10250/12250, and nothing between worker nodes. That
# silently breaks node registration ("1 node(s) register timeout"): the control plane and
# worker nodes can never actually reach each other. Egress is already open (the default
# security list allows all egress), so these NSGs only need to add the missing ingress -
# see https://docs.oracle.com/en-us/iaas/Content/ContEng/Concepts/contengnetworkconfig.htm.
#
# Split by role rather than one shared "allow all" group: the control plane only ever needs
# 6443/12250 from workers, so it gets exactly that. Workers genuinely need ALL protocols
# from each other and from the endpoint per Oracle's own doc, so that one is scoped by
# source (VCN CIDR) rather than by protocol - narrowing it would mean pinning down every
# port kube-proxy and the CNI happen to use. Pods get their own group further down, since
# under VCN-native networking they live on a separate subnet with their own VNICs.
resource "oci_core_network_security_group" "endpoint" {
  compartment_id = var.compartment_id
  vcn_id         = var.vcn_id
  display_name   = "${var.prefix}-oke-endpoint"
}

resource "oci_core_network_security_group_security_rule" "endpoint_kube_api" {
  network_security_group_id = oci_core_network_security_group.endpoint.id
  direction                 = "INGRESS"
  protocol                  = "6" # TCP
  source                    = data.oci_core_vcn.this.cidr_blocks[0]
  source_type               = "CIDR_BLOCK"
  description               = "Worker node -> Kubernetes API"

  tcp_options {
    destination_port_range {
      min = 6443
      max = 6443
    }
  }
}

resource "oci_core_network_security_group_security_rule" "endpoint_kube_api_external" {
  for_each = toset(var.oke_api_access_cidrs)

  network_security_group_id = oci_core_network_security_group.endpoint.id
  direction                 = "INGRESS"
  protocol                  = "6" # TCP
  source                    = each.value
  source_type               = "CIDR_BLOCK"
  description               = "External -> Kubernetes API"

  tcp_options {
    destination_port_range {
      min = 6443
      max = 6443
    }
  }
}

resource "oci_core_network_security_group_security_rule" "endpoint_oke_control" {
  network_security_group_id = oci_core_network_security_group.endpoint.id
  direction                 = "INGRESS"
  protocol                  = "6" # TCP
  source                    = data.oci_core_vcn.this.cidr_blocks[0]
  source_type               = "CIDR_BLOCK"
  description               = "Worker node -> OKE control plane secondary channel"

  tcp_options {
    destination_port_range {
      min = 12250
      max = 12250
    }
  }
}

resource "oci_core_network_security_group_security_rule" "endpoint_path_mtu_discovery" {
  network_security_group_id = oci_core_network_security_group.endpoint.id
  direction                 = "INGRESS"
  protocol                  = "1" # ICMP
  source                    = "0.0.0.0/0"
  source_type               = "CIDR_BLOCK"
  description               = "Path MTU discovery"

  icmp_options {
    type = 3
    code = 4
  }
}

resource "oci_core_network_security_group" "node" {
  compartment_id = var.compartment_id
  vcn_id         = var.vcn_id
  display_name   = "${var.prefix}-oke-node"
}

resource "oci_core_network_security_group_security_rule" "node_intra_vcn" {
  network_security_group_id = oci_core_network_security_group.node.id
  direction                 = "INGRESS"
  protocol                  = "all"
  source                    = data.oci_core_vcn.this.cidr_blocks[0]
  source_type               = "CIDR_BLOCK"
  description               = "Control plane -> worker node (kubelet 10250) and worker node <-> worker node"
}

resource "oci_core_network_security_group_security_rule" "node_path_mtu_discovery" {
  network_security_group_id = oci_core_network_security_group.node.id
  direction                 = "INGRESS"
  protocol                  = "1" # ICMP
  source                    = "0.0.0.0/0"
  source_type               = "CIDR_BLOCK"
  description               = "Path MTU discovery"

  icmp_options {
    type = 3
    code = 4
  }
}

# NSG for pod VNICs under VCN-native networking. Pods sit on their own subnet with real VCN
# IPs, so nothing in the node NSG above covers them - and there is a lot that has to reach
# them: other pods on the same and other nodes, the node's own kubelet, the control plane
# calling admission webhooks (oci-native-ingress-controller runs one), and the ingress load
# balancer addressing pods directly as backends. Scoped by source (the VCN) rather than by
# protocol for the same reason the node NSG is: narrowing it would mean pinning down every
# port the CNI, kube-proxy and each admission webhook happen to use. Egress is already open
# through the VCN's default security list.
resource "oci_core_network_security_group" "pods" {
  compartment_id = var.compartment_id
  vcn_id         = var.vcn_id
  display_name   = "${var.prefix}-oke-pods"
}

resource "oci_core_network_security_group_security_rule" "pods_intra_vcn" {
  network_security_group_id = oci_core_network_security_group.pods.id
  direction                 = "INGRESS"
  protocol                  = "all"
  source                    = data.oci_core_vcn.this.cidr_blocks[0]
  source_type               = "CIDR_BLOCK"
  description               = "Pod <-> pod, kubelet -> pod, control plane -> webhooks, load balancer -> pod backends"
}

resource "oci_core_network_security_group_security_rule" "pods_path_mtu_discovery" {
  network_security_group_id = oci_core_network_security_group.pods.id
  direction                 = "INGRESS"
  protocol                  = "1" # ICMP
  source                    = "0.0.0.0/0"
  source_type               = "CIDR_BLOCK"
  description               = "Path MTU discovery"

  icmp_options {
    type = 3
    code = 4
  }
}

# NSG for the OCI LBs created by oci-native-ingress-controller. The public subnet's
# default security list only allows SSH-22 + ICMP inbound (confirmed live: HTTP to the
# ingress LB timed out until this existed), and NIC does not manage security lists or NSGs
# itself - it only *attaches* the LB to NSGs listed in the IngressClass's
# oci-native-ingress.oraclecloud.com/network-security-group-ids annotation, which
# modules/k8s/oci-native-ingress-controller wires to this NSG's id via lb_nsg_id output.
# Backend traffic needs no rule here: under VCN-native networking the LB addresses pods
# directly, which the pods NSG above already allows from anywhere in the VCN.
resource "oci_core_network_security_group" "lb" {
  compartment_id = var.compartment_id
  vcn_id         = var.vcn_id
  display_name   = "${var.prefix}-oke-lb"
}

# One rule per port rather than a resource per port, because the port list is now something a
# deployment changes: an app moved to its own listener (a second certificate needs a second
# listener - see modules/k8s/oci-native-ingress-controller) receives nothing until its port is
# open here, and NIC never touches NSGs itself.
resource "oci_core_network_security_group_security_rule" "lb" {
  for_each = { for port in var.lb_ingress_ports : tostring(port) => port }

  network_security_group_id = oci_core_network_security_group.lb.id
  direction                 = "INGRESS"
  protocol                  = "6" # TCP
  source                    = "0.0.0.0/0"
  source_type               = "CIDR_BLOCK"
  description               = "Public ingress to load balancers on ${each.key}"

  tcp_options {
    destination_port_range {
      min = each.value
      max = each.value
    }
  }
}

locals {
  vcn_cidr              = data.oci_core_vcn.this.cidr_blocks[0]
  lb_int_source_cidrs   = length(var.lb_int_source_cidrs) > 0 ? var.lb_int_source_cidrs : [local.vcn_cidr]
  create_lb_service_nsg = length(var.lb_service_source_cidrs) > 0

  # One rule per source and port. A rule from the VCN range keeps the bare port as its key, the
  # key these rules had when the VCN was their only source, so existing rules are not replaced.
  lb_int_rules = {
    for pair in setproduct(local.lb_int_source_cidrs, var.lb_ingress_ports) :
    (pair[0] == local.vcn_cidr ? tostring(pair[1]) : "${pair[0]}:${pair[1]}") => { source = pair[0], port = pair[1] }
  }
  lb_service_rules = {
    for pair in setproduct(var.lb_service_source_cidrs, var.lb_ingress_ports) :
    "${pair[0]}:${pair[1]}" => { source = pair[0], port = pair[1] }
  }
}

# A second NSG for *internal* load balancers - same ports, reachable only from
# lb_int_source_cidrs, the VCN by default. modules/k8s/oci-native-ingress-controller attaches
# this to the load balancer of the internal IngressClass, the way it attaches the one above to
# the public class.
#
# Two NSGs rather than one with both sources because the whole point of a private load balancer
# is that its NSG does not say 0.0.0.0/0. Sharing an NSG would silently make it public.
resource "oci_core_network_security_group" "lb_int" {
  compartment_id = var.compartment_id
  vcn_id         = var.vcn_id
  display_name   = "${var.prefix}-oke-lb-int"
}

resource "oci_core_network_security_group_security_rule" "lb_int" {
  for_each = local.lb_int_rules

  network_security_group_id = oci_core_network_security_group.lb_int.id
  direction                 = "INGRESS"
  protocol                  = "6" # TCP
  source                    = each.value.source
  source_type               = "CIDR_BLOCK"
  description               = each.value.source == local.vcn_cidr ? "In-VCN ingress to internal load balancers on ${each.value.port}" : "Ingress from ${each.value.source} to internal load balancers on ${each.value.port}"

  tcp_options {
    destination_port_range {
      min = each.value.port
      max = each.value.port
    }
  }
}

# A third NSG for the service load balancer, so the networks allowed to reach applications can
# differ from those allowed to reach the platform tools behind the internal one. Created only
# when lb_service_source_cidrs is set.
resource "oci_core_network_security_group" "lb_service" {
  count          = local.create_lb_service_nsg ? 1 : 0
  compartment_id = var.compartment_id
  vcn_id         = var.vcn_id
  display_name   = "${var.prefix}-oke-lb-service"
}

resource "oci_core_network_security_group_security_rule" "lb_service" {
  for_each = local.lb_service_rules

  network_security_group_id = oci_core_network_security_group.lb_service[0].id
  direction                 = "INGRESS"
  protocol                  = "6" # TCP
  source                    = each.value.source
  source_type               = "CIDR_BLOCK"
  description               = "Ingress from ${each.value.source} to service load balancers on ${each.value.port}"

  tcp_options {
    destination_port_range {
      min = each.value.port
      max = each.value.port
    }
  }
}

# Needed only to resolve the tenancy OCID for the tenancy_id output (used by crossplane-oracle's
# Instance Principal credentials secret), which has no other source. Compartments here are
# flat - a single level below the tenancy root - so the parent of var.compartment_id is
# reliably the tenancy. A deeper compartment hierarchy would need to walk further up.
data "oci_identity_compartment" "this" {
  id = var.compartment_id
}

# Instance Principal identity for the Crossplane OCI provider - any instance in the
# compartment. This is the bootstrap identity only: terraform provisions the platform up to
# argocd and crossplane, and from there crossplane creates each application's own IAM.
#
# Everything else has moved to OKE Workload Identity and is scoped to its own service account
# (see the policies in modules/k8s/{external-dns,cluster-autoscaler,oci-native-ingress-controller,
# external-secrets}). Crossplane stays on instance principal deliberately, which means the
# grants below remain node-wide: any pod scheduled on these nodes can use them. That is the
# residual cost of keeping the bootstrap layer in terraform.
#
# Loki's Object Storage credential (a Customer Secret Key, which the S3-compatibility endpoint
# requires and which only a classic tenancy User can hold) is deliberately NOT created here:
# minting a User is a tenancy-root-only operation with no compartment-scoped or workload-identity
# equivalent, so it is out of scope for what this instance principal - or any identity in this
# compartment - is ever granted. The client creates that User/CustomerSecretKey once, manually,
# with their own tenancy access, and drops it into an OCI Vault secret; modules/k8s/external-secrets
# reads it from there via Workload Identity. See modules/k8s/loki/templates/oracle/.
#
# Instances are matched by type and compartment via an any-user condition, the same match a
# dynamic group's matching_rule would express - but as an ordinary compartment-scoped policy
# statement, which needs no tenancy-level privilege to create (CreateDynamicGroup's
# compartmentId is always the tenancy, regardless of what's passed).

resource "oci_identity_policy" "controllers" {
  # Bootstrap grant only: per-app permissions (external-dns "manage dns",
  # cluster-autoscaler's node-pool statements, the ingress controller's cert/LB set)
  # live in each k8s module's templates/oracle/ as Crossplane Policy CRs, applied by
  # the crossplane-oracle provider - which is what this statement authorizes.
  compartment_id = var.compartment_id
  name           = "${var.prefix}-oke-controllers"
  description    = "Bootstrap grant letting the in-cluster Crossplane OCI provider manage the per-app IAM policies, via OKE Workload Identity"

  statements = [
    # The bucket those chunks go into. loki's own Policy CR grants its IAM *user* "manage
    # objects" and "inspect buckets" - enough to write into a bucket, not to create one - so
    # without this the Bucket CR sits in ApplyFailure reporting "409-BucketAlreadyExists,
    # Either the bucket 'tarmo-loki' ... already exists or you are not authorized to create
    # it". It is the second half of that sentence: the bucket does not exist anywhere in the
    # tenancy, and bucket names are unique per namespace, so an admin would see it if it did.
    #
    # Scoped to the compartment rather than the tenancy, because nothing needs to create
    # buckets outside it.
    "Allow any-user to manage buckets in compartment id ${var.compartment_id} where all { request.principal.type = 'workload', request.principal.cluster_id = '${oci_containerengine_cluster.this.id}', request.principal.namespace = '${var.kubernetes_namespace}', request.principal.service_account = '${var.kubernetes_service_account}' }",

    # A bucket that names a customer-managed key needs the *caller* authorised too, not only
    # Object Storage - modules/oracle/kms grants the service, this grants whoever asks. Without
    # it CreateBucket is refused, and the refusal is indistinguishable from the bucket already
    # existing: the same "409-BucketAlreadyExists ... or you are not authorized to create it"
    # above, on a bucket that a GET reports as 404.
    #
    # key-delegate, NOT keys. Oracle's common policies split these deliberately: a service uses
    # "keys" to perform the cryptography, while a caller uses "key-delegate" to *associate* a
    # resource with a key without being able to use the key itself. Granting "use keys" here
    # instead changes nothing - tried, and the bucket failed identically.
    "Allow any-user to use key-delegates in compartment id ${var.compartment_id} where all { request.principal.type = 'workload', request.principal.cluster_id = '${oci_containerengine_cluster.this.id}', request.principal.namespace = '${var.kubernetes_namespace}', request.principal.service_account = '${var.kubernetes_service_account}' }",

    # And read, so the provider can resolve the key it was handed.
    "Allow any-user to read keys in compartment id ${var.compartment_id} where all { request.principal.type = 'workload', request.principal.cluster_id = '${oci_containerengine_cluster.this.id}', request.principal.namespace = '${var.kubernetes_namespace}', request.principal.service_account = '${var.kubernetes_service_account}' }",

    # Each k8s module's own scoped IAM Policy is itself a Crossplane Policy CR, created
    # through this same workload identity - needs the grant too.
    "Allow any-user to manage policies in compartment id ${var.compartment_id} where all { request.principal.type = 'workload', request.principal.cluster_id = '${oci_containerengine_cluster.this.id}', request.principal.namespace = '${var.kubernetes_namespace}', request.principal.service_account = '${var.kubernetes_service_account}' }",

    "Allow any-user to read virtual-network-family in compartment id ${var.compartment_id} where all { request.principal.type = 'workload', request.principal.cluster_id = '${oci_containerengine_cluster.this.id}', request.principal.namespace = '${var.kubernetes_namespace}', request.principal.service_account = '${var.kubernetes_service_account}' }",
    "Allow any-user to read cluster-family in compartment id ${var.compartment_id} where all { request.principal.type = 'workload', request.principal.cluster_id = '${oci_containerengine_cluster.this.id}', request.principal.namespace = '${var.kubernetes_namespace}', request.principal.service_account = '${var.kubernetes_service_account}' }",
  ]
}

resource "oci_containerengine_cluster" "this" {
  compartment_id = var.compartment_id
  name           = var.prefix
  vcn_id         = var.vcn_id
  # OCI defaults an unset type to BASIC_CLUSTER, which is what we ran on until now. Basic
  # clusters have no OKE Workload Identity and no cluster add-ons, so every in-cluster
  # controller is stuck on instance principal (node-wide identity, no per-pod isolation)
  # and nothing Oracle ships as an add-on can be used. Enhanced is not free, but the
  # capability gap is not worth working around. Not a variable: a cluster's type can be
  # upgraded Basic -> Enhanced in place but never downgraded, so offering the choice would
  # only let a consumer pick the one that can't be undone.
  type               = "ENHANCED_CLUSTER"
  kubernetes_version = local.kubernetes_version

  lifecycle {
    precondition {
      condition     = length(local.matching_versions) > 0
      error_message = "OKE does not offer Kubernetes ${var.kubernetes_version} in this region. Available: ${join(", ", local.versions)}."
    }
    precondition {
      condition     = var.oke_tools_node_count > 0 || var.oke_main_node_count > 0
      error_message = "Set oke_tools_node_count or oke_main_node_count above 0: the platform's own workloads run on the tools or main node pool."
    }
  }

  # Encrypts etcd - and so every Kubernetes Secret - with a customer-managed key rather than
  # Oracle's. Null when unset, because the API rejects an empty string.
  #
  # Creation-time only: OCI will not re-key an existing cluster, so setting this on a live one
  # asks terraform to REPLACE the cluster. That is why it is not wired automatically from
  # modules/oracle/kms the way node_kms_key_id is - the agent applies plans without a human
  # reading them, and a silent cluster replacement is not an acceptable surprise.
  kms_key_id = var.etcd_kms_key_id != "" ? var.etcd_kms_key_id : null

  endpoint_config {
    is_public_ip_enabled = var.is_public_ip_enabled
    subnet_id            = local.endpoint_subnet_id
    nsg_ids              = [oci_core_network_security_group.endpoint.id]
  }

  cluster_pod_network_options {
    # Every pod gets a real VCN IP off var.pod_subnet_ids, the same model as the AWS VPC CNI
    # on EKS and VPC-native on GKE. Not just for parity: with the Flannel overlay an OCI
    # load balancer has no route to pod IPs, so oci-native-ingress-controller falls back to
    # nodeIP:nodePort backends and refuses any ClusterIP service outright ("Node port not
    # found for service", pkg/controllers/nodeBackend). VCN-native lets it address pods
    # directly and keeps our Services ClusterIP like everywhere else. The controller picks
    # its backend strategy from this value by querying the cluster, so the two cannot
    # disagree. Fixed at cluster creation - changing it means replacing the cluster.
    cni_type = "OCI_VCN_IP_NATIVE"
  }

  options {
    service_lb_subnet_ids = var.service_lb_subnet_ids

    kubernetes_network_config {
      pods_cidr     = var.pods_cidr
      services_cidr = var.services_cidr
    }

    # OCI returns no block while OIDC is off, so "enabled = false" is only sent to turn OIDC
    # off on a cluster that has it; sent every time, it would be planned on every apply. Left
    # out, the block is kept from state, which alone would never turn OIDC off.
    #
    # Requires an enhanced cluster, which this module always creates - see type above.
    dynamic "open_id_connect_token_authentication_config" {
      for_each = local.oidc_enabled || local.oidc_on_in_oci ? [var.cluster_identity_providers] : []
      content {
        is_open_id_connect_auth_enabled = local.oidc_enabled

        issuer_url         = try(open_id_connect_token_authentication_config.value.issuer_url, null)
        client_id          = try(open_id_connect_token_authentication_config.value.client_id, null)
        username_claim     = try(open_id_connect_token_authentication_config.value.username_claim, null)
        username_prefix    = try(open_id_connect_token_authentication_config.value.username_prefix, null)
        groups_claim       = try(open_id_connect_token_authentication_config.value.groups_claim, null)
        groups_prefix      = try(open_id_connect_token_authentication_config.value.groups_prefix, null)
        ca_certificate     = try(open_id_connect_token_authentication_config.value.ca_certificate, null)
        signing_algorithms = try(open_id_connect_token_authentication_config.value.signing_algorithms, null)

        dynamic "required_claims" {
          for_each = try(open_id_connect_token_authentication_config.value.required_claims, {})
          content {
            key   = required_claims.key
            value = required_claims.value
          }
        }
      }
    }
  }
}

module "main" {
  count  = var.oke_main_node_count > 0 ? 1 : 0
  source = "./oke-node-pool"

  prefix                  = "${var.prefix}-main"
  compartment_id          = var.compartment_id
  cluster_id              = oci_containerengine_cluster.this.id
  kubernetes_version      = local.kubernetes_version
  subnet_ids              = local.main_subnet_ids
  node_shape              = var.oke_main_node_shape
  ocpus                   = var.oke_main_ocpus
  memory_in_gbs           = var.oke_main_memory_in_gbs
  node_count              = var.oke_main_node_count
  boot_volume_size_in_gbs = var.oke_main_boot_volume_size_in_gbs
  node_pool_os_type       = var.oke_main_node_pool_os_type
  labels                  = { main = "true" }
  freeform_tags           = local.autoscaler_tags.main
  nsg_ids                 = [oci_core_network_security_group.node.id]
  pod_subnet_ids          = var.pod_subnet_ids
  pod_nsg_ids             = [oci_core_network_security_group.pods.id]
  max_pods_per_node       = var.max_pods_per_node
  kms_key_id              = var.node_kms_key_id
}

module "mon" {
  count  = var.oke_mon_node_count > 0 ? 1 : 0
  source = "./oke-node-pool"

  prefix                  = "${var.prefix}-mon"
  compartment_id          = var.compartment_id
  cluster_id              = oci_containerengine_cluster.this.id
  kubernetes_version      = local.kubernetes_version
  subnet_ids              = local.mon_subnet_ids
  node_shape              = var.oke_mon_node_shape
  ocpus                   = var.oke_mon_ocpus
  memory_in_gbs           = var.oke_mon_memory_in_gbs
  node_count              = var.oke_mon_node_count
  boot_volume_size_in_gbs = var.oke_mon_boot_volume_size_in_gbs
  node_pool_os_type       = var.oke_mon_node_pool_os_type
  # No NO_SCHEDULE taint - oci_containerengine_node_pool has no taint attribute in the
  # provider schema (see NOTES.md "Known, permanent-for-now limitation"). Label-only.
  labels            = { mon = "true" }
  freeform_tags     = local.autoscaler_tags.mon
  nsg_ids           = [oci_core_network_security_group.node.id]
  pod_subnet_ids    = var.pod_subnet_ids
  pod_nsg_ids       = [oci_core_network_security_group.pods.id]
  max_pods_per_node = var.max_pods_per_node
  kms_key_id        = var.node_kms_key_id
}

module "tools" {
  count  = var.oke_tools_node_count > 0 ? 1 : 0
  source = "./oke-node-pool"

  prefix                  = "${var.prefix}-tools"
  compartment_id          = var.compartment_id
  cluster_id              = oci_containerengine_cluster.this.id
  kubernetes_version      = local.kubernetes_version
  subnet_ids              = local.tools_subnet_ids
  node_shape              = var.oke_tools_node_shape
  ocpus                   = var.oke_tools_ocpus
  memory_in_gbs           = var.oke_tools_memory_in_gbs
  node_count              = var.oke_tools_node_count
  boot_volume_size_in_gbs = var.oke_tools_boot_volume_size_in_gbs
  node_pool_os_type       = var.oke_tools_node_pool_os_type
  labels                  = { tools = "true" }
  freeform_tags           = local.autoscaler_tags.tools
  nsg_ids                 = [oci_core_network_security_group.node.id]
  pod_subnet_ids          = var.pod_subnet_ids
  pod_nsg_ids             = [oci_core_network_security_group.pods.id]
  max_pods_per_node       = var.max_pods_per_node
  kms_key_id              = var.node_kms_key_id
}

# NSG for OCI *Network* Load Balancers, which is what a UDP Service gets: the classic Load
# Balancer behind oci-native-ingress-controller is TCP/HTTP only, so a Service asking for UDP
# has to be an NLB (oci.oraclecloud.com/load-balancer-type: "nlb"). wireguard is the reason
# this exists.
#
# Separate from the lb/lb_int NSGs because the protocol differs and because an NSG costs
# nothing until something attaches itself to it - a deployment without wireguard simply never
# references this one.
resource "oci_core_network_security_group" "nlb" {
  compartment_id = var.compartment_id
  vcn_id         = var.vcn_id
  display_name   = "${var.prefix}-oke-nlb"
}

resource "oci_core_network_security_group_security_rule" "nlb_udp" {
  for_each = { for port in var.nlb_ingress_udp_ports : tostring(port) => port }

  network_security_group_id = oci_core_network_security_group.nlb.id
  direction                 = "INGRESS"
  protocol                  = "17" # UDP
  source                    = "0.0.0.0/0"
  source_type               = "CIDR_BLOCK"
  description               = "Public UDP to network load balancers on ${each.key}"

  udp_options {
    destination_port_range {
      min = each.value
      max = each.value
    }
  }
}
