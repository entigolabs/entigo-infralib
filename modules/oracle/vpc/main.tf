locals {
  create_vcn             = var.vcn_id == null
  vcn_id                 = local.create_vcn ? oci_core_vcn.this[0].id : var.vcn_id
  vpc_cidr               = local.create_vcn ? var.vpc_cidr : data.oci_core_vcn.existing[0].cidr_blocks[0]
  network_compartment_id = coalesce(var.network_compartment_id, local.create_vcn ? var.compartment_id : data.oci_core_vcn.existing[0].compartment_id)

  create_internet_gateway        = coalesce(var.enable_internet_gateway, local.create_vcn)
  create_nat_gateway             = coalesce(var.enable_nat_gateway, local.create_vcn)
  create_service_gateway         = coalesce(var.enable_service_gateway, local.create_vcn)
  create_route_tables            = coalesce(var.create_route_tables, local.create_vcn)
  public_subnets_allow_public_ip = coalesce(var.public_subnets_allow_public_ip, local.create_vcn)

  spoke         = var.subnet_split_mode == "spoke"
  vpc_cidr_size = tonumber(split("/", local.vpc_cidr)[1])
  first_half    = cidrsubnet(local.vpc_cidr, 1, 0)
  second_half   = cidrsubnet(local.vpc_cidr, 1, 1)

  # In default mode the first half holds the workloads and the second half everything else.
  # Pods get a quarter of the VCN and instances an eighth: pods are the tier that runs out, at
  # max_pods_per_node (31) VCN IPs reserved per node. The other way round caps a /21 at 8 nodes.
  # The eighth between them is unallocated - OKE's services_cidr is virtual, outside the VCN.
  #
  # Spoke mode follows modules/aws/vpc's spoke layout, so a hub firewall can tell each role
  # apart by one address range: the first half is split into control, public, service and
  # database eighths, and the second half is the compute range, holding the nodes and pods in
  # the same proportions as default mode. The control range is sized as in aws/vpc, the second
  # small block of the first eighth; the first block, aws/vpc's transit gateway range, stays
  # free, since a DRG attaches to the VCN and needs no subnet. OCI subnets are regional, so
  # each role is one subnet rather than one per availability domain.
  workload_range = local.spoke ? local.second_half : local.first_half
  control_range  = cidrsubnet(cidrsubnet(local.first_half, 2, 0), (local.vpc_cidr_size <= 19 ? 22 : 23) - local.vpc_cidr_size, 1)

  private_subnets = var.private_subnets == null ? [cidrsubnet(local.workload_range, 2, 0)] : var.private_subnets
  pod_subnets     = var.pod_subnets == null ? [cidrsubnet(local.workload_range, 1, 1)] : var.pod_subnets
  control_subnets = var.control_subnets == null ? (local.spoke ? [local.control_range] : []) : var.control_subnets
  service_subnets = var.service_subnets == null ? (local.spoke ? [cidrsubnet(local.first_half, 2, 2)] : []) : var.service_subnets

  public_subnets   = var.public_subnets == null ? [local.spoke ? cidrsubnet(local.first_half, 2, 1) : cidrsubnet(local.second_half, 2, 0)] : var.public_subnets
  intra_subnets    = var.intra_subnets == null ? (local.spoke ? [] : [cidrsubnet(local.second_half, 2, 1)]) : var.intra_subnets
  database_subnets = var.database_subnets == null ? [local.spoke ? cidrsubnet(local.first_half, 2, 3) : cidrsubnet(local.second_half, 2, 2)] : var.database_subnets

  # Every subnet has to lie inside the VCN and clear of the module's other subnets, which OCI
  # would otherwise reject only at apply, halfway through. Terraform has no cidrcontains, so
  # each range becomes a 32-bit address and a prefix length: two ranges overlap when their
  # addresses agree on the shorter of the two prefixes.
  vcn_cidrs   = local.create_vcn ? [var.vpc_cidr] : data.oci_core_vcn.existing[0].cidr_blocks
  all_subnets = concat(local.public_subnets, local.private_subnets, local.control_subnets, local.service_subnets, local.pod_subnets, local.intra_subnets, local.database_subnets)
  cidr_ranges = {
    for cidr in distinct(concat(local.vcn_cidrs, local.all_subnets)) : cidr => {
      address = sum([for i, octet in split(".", split("/", cidr)[0]) : tonumber(octet) * pow(256, 3 - i)])
      bits    = tonumber(split("/", cidr)[1])
    }
  }
  subnet_problems = {
    for i, a in local.all_subnets : a => concat(
      [for j, b in local.all_subnets : "overlaps ${b}" if i != j && (
        floor(local.cidr_ranges[a].address / pow(2, 32 - min(local.cidr_ranges[a].bits, local.cidr_ranges[b].bits))) ==
        floor(local.cidr_ranges[b].address / pow(2, 32 - min(local.cidr_ranges[a].bits, local.cidr_ranges[b].bits)))
      )],
      anytrue([for vcn in local.vcn_cidrs : local.cidr_ranges[a].bits >= local.cidr_ranges[vcn].bits && (
        floor(local.cidr_ranges[a].address / pow(2, 32 - local.cidr_ranges[vcn].bits)) ==
        floor(local.cidr_ranges[vcn].address / pow(2, 32 - local.cidr_ranges[vcn].bits))
      )]) ? [] : ["is outside the VCN (${join(", ", local.vcn_cidrs)})"]
    )...
  }
  subnet_errors = { for cidr, problems in local.subnet_problems : cidr => join(" and ", distinct(flatten(problems))) }

  services_cidr = data.oci_core_services.all.services[0].cidr_block

  # Route rules per subnet tier. Conditionals short-circuit, so the [0] index is
  # only evaluated when the matching gateway is created.
  #
  # The public table intentionally omits the service gateway: OCI rejects an
  # internet gateway and an "All Services" service gateway target in the same
  # route table. Public subnets reach OCI services via the internet gateway.
  public_routes = local.create_internet_gateway ? [{
    destination       = "0.0.0.0/0"
    destination_type  = "CIDR_BLOCK"
    network_entity_id = oci_core_internet_gateway.this[0].id
  }] : []

  private_routes = concat(
    local.create_nat_gateway ? [{
      destination       = "0.0.0.0/0"
      destination_type  = "CIDR_BLOCK"
      network_entity_id = oci_core_nat_gateway.this[0].id
    }] : [],
    local.create_service_gateway ? [{
      destination       = local.services_cidr
      destination_type  = "SERVICE_CIDR_BLOCK"
      network_entity_id = oci_core_service_gateway.this[0].id
    }] : [],
  )

  # Intra and database tiers stay isolated from the internet: service gateway only.
  internal_routes = local.create_service_gateway ? [{
    destination       = local.services_cidr
    destination_type  = "SERVICE_CIDR_BLOCK"
    network_entity_id = oci_core_service_gateway.this[0].id
  }] : []
}

resource "oci_core_vcn" "this" {
  count          = local.create_vcn ? 1 : 0
  compartment_id = var.compartment_id
  cidr_blocks    = [var.vpc_cidr]
  display_name   = var.prefix
  dns_label      = var.dns_label
}

resource "oci_core_internet_gateway" "this" {
  count          = local.create_internet_gateway ? 1 : 0
  compartment_id = local.network_compartment_id
  vcn_id         = local.vcn_id
  display_name   = "${var.prefix}-igw"

  lifecycle {
    precondition {
      condition     = local.create_route_tables
      error_message = "enable_internet_gateway requires create_route_tables: without this module's route tables nothing routes to the gateway."
    }
    precondition {
      condition     = local.public_subnets_allow_public_ip
      error_message = "enable_internet_gateway requires public_subnets_allow_public_ip: an internet gateway only carries traffic for VNICs with a public IP."
    }
  }
}

resource "oci_core_nat_gateway" "this" {
  count          = local.create_nat_gateway ? 1 : 0
  compartment_id = local.network_compartment_id
  vcn_id         = local.vcn_id
  display_name   = "${var.prefix}-nat"

  lifecycle {
    precondition {
      condition     = local.create_route_tables
      error_message = "enable_nat_gateway requires create_route_tables: without this module's route tables nothing routes to the gateway."
    }
  }
}

resource "oci_core_service_gateway" "this" {
  count          = local.create_service_gateway ? 1 : 0
  compartment_id = local.network_compartment_id
  vcn_id         = local.vcn_id
  display_name   = "${var.prefix}-sgw"

  services {
    service_id = data.oci_core_services.all.services[0].id
  }

  lifecycle {
    precondition {
      condition     = local.create_route_tables
      error_message = "enable_service_gateway requires create_route_tables: without this module's route tables nothing routes to the gateway."
    }
  }
}

resource "oci_core_route_table" "public" {
  count          = local.create_route_tables && length(local.public_subnets) > 0 ? 1 : 0
  compartment_id = local.network_compartment_id
  vcn_id         = local.vcn_id
  display_name   = "${var.prefix}-public"

  dynamic "route_rules" {
    for_each = local.public_routes
    content {
      destination       = route_rules.value.destination
      destination_type  = route_rules.value.destination_type
      network_entity_id = route_rules.value.network_entity_id
    }
  }
}

resource "oci_core_route_table" "private" {
  # Shared with the pod, control and service subnets, which need the same NAT + service gateway
  # egress.
  count          = local.create_route_tables && length(local.private_subnets) + length(local.pod_subnets) + length(local.control_subnets) + length(local.service_subnets) > 0 ? 1 : 0
  compartment_id = local.network_compartment_id
  vcn_id         = local.vcn_id
  display_name   = "${var.prefix}-private"

  dynamic "route_rules" {
    for_each = local.private_routes
    content {
      destination       = route_rules.value.destination
      destination_type  = route_rules.value.destination_type
      network_entity_id = route_rules.value.network_entity_id
    }
  }
}

resource "oci_core_route_table" "internal" {
  count          = local.create_route_tables && length(local.intra_subnets) + length(local.database_subnets) > 0 ? 1 : 0
  compartment_id = local.network_compartment_id
  vcn_id         = local.vcn_id
  display_name   = "${var.prefix}-internal"

  dynamic "route_rules" {
    for_each = local.internal_routes
    content {
      destination       = route_rules.value.destination
      destination_type  = route_rules.value.destination_type
      network_entity_id = route_rules.value.network_entity_id
    }
  }
}

resource "oci_core_subnet" "public" {
  count                      = length(local.public_subnets) > 0 ? 1 : 0
  compartment_id             = local.network_compartment_id
  vcn_id                     = local.vcn_id
  cidr_block                 = local.public_subnets[0]
  ipv4cidr_blocks            = local.public_subnets
  display_name               = try(var.public_subnet_names[0], "${var.prefix}-public-${count.index}")
  route_table_id             = local.create_route_tables ? oci_core_route_table.public[0].id : null
  prohibit_public_ip_on_vnic = !local.public_subnets_allow_public_ip

  lifecycle {
    precondition {
      condition     = alltrue([for cidr in local.public_subnets : local.subnet_errors[cidr] == ""])
      error_message = join(" ", [for cidr in local.public_subnets : "Range ${cidr} ${local.subnet_errors[cidr]}." if local.subnet_errors[cidr] != ""])
    }
  }
}

resource "oci_core_subnet" "private" {
  count                      = length(local.private_subnets) > 0 ? 1 : 0
  compartment_id             = local.network_compartment_id
  vcn_id                     = local.vcn_id
  cidr_block                 = local.private_subnets[0]
  ipv4cidr_blocks            = local.private_subnets
  display_name               = try(var.private_subnet_names[0], "${var.prefix}-${local.spoke ? "compute" : "private"}-${count.index}")
  route_table_id             = local.create_route_tables ? oci_core_route_table.private[0].id : null
  prohibit_public_ip_on_vnic = true

  lifecycle {
    precondition {
      condition     = alltrue([for cidr in local.private_subnets : local.subnet_errors[cidr] == ""])
      error_message = join(" ", [for cidr in local.private_subnets : "Range ${cidr} ${local.subnet_errors[cidr]}." if local.subnet_errors[cidr] != ""])
    }
  }
}

# Spoke mode, or listed in control_subnets: the internal load balancer and the Kubernetes API
# endpoint.
resource "oci_core_subnet" "control" {
  count                      = length(local.control_subnets) > 0 ? 1 : 0
  compartment_id             = local.network_compartment_id
  vcn_id                     = local.vcn_id
  cidr_block                 = local.control_subnets[0]
  ipv4cidr_blocks            = local.control_subnets
  display_name               = try(var.control_subnet_names[0], "${var.prefix}-control-${count.index}")
  route_table_id             = local.create_route_tables ? oci_core_route_table.private[0].id : null
  prohibit_public_ip_on_vnic = true

  lifecycle {
    precondition {
      condition     = alltrue([for cidr in local.control_subnets : local.subnet_errors[cidr] == ""])
      error_message = join(" ", [for cidr in local.control_subnets : "Range ${cidr} ${local.subnet_errors[cidr]}." if local.subnet_errors[cidr] != ""])
    }
  }
}

# Spoke mode, or listed in service_subnets: the service load balancer.
resource "oci_core_subnet" "service" {
  count                      = length(local.service_subnets) > 0 ? 1 : 0
  compartment_id             = local.network_compartment_id
  vcn_id                     = local.vcn_id
  cidr_block                 = local.service_subnets[0]
  ipv4cidr_blocks            = local.service_subnets
  display_name               = try(var.service_subnet_names[0], "${var.prefix}-service-${count.index}")
  route_table_id             = local.create_route_tables ? oci_core_route_table.private[0].id : null
  prohibit_public_ip_on_vnic = true

  lifecycle {
    precondition {
      condition     = alltrue([for cidr in local.service_subnets : local.subnet_errors[cidr] == ""])
      error_message = join(" ", [for cidr in local.service_subnets : "Range ${cidr} ${local.subnet_errors[cidr]}." if local.subnet_errors[cidr] != ""])
    }
  }
}

# Pods under OKE's VCN-native CNI. Shares the private tier's route table so pods reach OCI
# services through the service gateway and the internet through NAT. No availability_domain
# is set, which is what makes it regional - OKE requires that of a pod subnet.
resource "oci_core_subnet" "pod" {
  count                      = length(local.pod_subnets) > 0 ? 1 : 0
  compartment_id             = local.network_compartment_id
  vcn_id                     = local.vcn_id
  cidr_block                 = local.pod_subnets[0]
  ipv4cidr_blocks            = local.pod_subnets
  display_name               = try(var.pod_subnet_names[0], "${var.prefix}-pod-${count.index}")
  route_table_id             = local.create_route_tables ? oci_core_route_table.private[0].id : null
  prohibit_public_ip_on_vnic = true

  lifecycle {
    precondition {
      condition     = alltrue([for cidr in local.pod_subnets : local.subnet_errors[cidr] == ""])
      error_message = join(" ", [for cidr in local.pod_subnets : "Range ${cidr} ${local.subnet_errors[cidr]}." if local.subnet_errors[cidr] != ""])
    }
  }
}

resource "oci_core_subnet" "intra" {
  count                      = length(local.intra_subnets) > 0 ? 1 : 0
  compartment_id             = local.network_compartment_id
  vcn_id                     = local.vcn_id
  cidr_block                 = local.intra_subnets[0]
  ipv4cidr_blocks            = local.intra_subnets
  display_name               = try(var.intra_subnet_names[0], "${var.prefix}-intra-${count.index}")
  route_table_id             = local.create_route_tables ? oci_core_route_table.internal[0].id : null
  prohibit_public_ip_on_vnic = true

  lifecycle {
    precondition {
      condition     = alltrue([for cidr in local.intra_subnets : local.subnet_errors[cidr] == ""])
      error_message = join(" ", [for cidr in local.intra_subnets : "Range ${cidr} ${local.subnet_errors[cidr]}." if local.subnet_errors[cidr] != ""])
    }
  }
}

resource "oci_core_subnet" "database" {
  count                      = length(local.database_subnets) > 0 ? 1 : 0
  compartment_id             = local.network_compartment_id
  vcn_id                     = local.vcn_id
  cidr_block                 = local.database_subnets[0]
  ipv4cidr_blocks            = local.database_subnets
  display_name               = try(var.database_subnet_names[0], "${var.prefix}-database-${count.index}")
  route_table_id             = local.create_route_tables ? oci_core_route_table.internal[0].id : null
  prohibit_public_ip_on_vnic = true

  lifecycle {
    precondition {
      condition     = alltrue([for cidr in local.database_subnets : local.subnet_errors[cidr] == ""])
      error_message = join(" ", [for cidr in local.database_subnets : "Range ${cidr} ${local.subnet_errors[cidr]}." if local.subnet_errors[cidr] != ""])
    }
  }
}
