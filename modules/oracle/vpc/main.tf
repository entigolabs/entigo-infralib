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

  # Each role's default range, and the half of the VCN it stays in when it has to move. A mode
  # creates the roles in its list; the rest stay empty unless listed by hand.
  other_half = local.spoke ? local.first_half : local.second_half
  default_layout = { for name, role in {
    public   = { cidr = local.spoke ? cidrsubnet(local.first_half, 2, 1) : cidrsubnet(local.second_half, 2, 0), half = local.other_half }
    private  = { cidr = cidrsubnet(local.workload_range, 2, 0), half = local.workload_range }
    control  = { cidr = local.control_range, half = local.first_half }
    service  = { cidr = cidrsubnet(local.first_half, 2, 2), half = local.first_half }
    pod      = { cidr = cidrsubnet(local.workload_range, 1, 1), half = local.workload_range }
    intra    = { cidr = cidrsubnet(local.second_half, 2, 1), half = local.second_half }
    database = { cidr = local.spoke ? cidrsubnet(local.first_half, 2, 3) : cidrsubnet(local.second_half, 2, 2), half = local.other_half }
  } : name => role if contains(local.spoke ? ["public", "private", "control", "service", "pod", "database"] : ["public", "private", "pod", "intra", "database"], name) }

  subnet_inputs = {
    public   = var.public_subnets
    private  = var.private_subnets
    control  = var.control_subnets
    service  = var.service_subnets
    pod      = var.pod_subnets
    intra    = var.intra_subnets
    database = var.database_subnets
  }

  # Roles left unset are placed around reserved_cidrs and the subnets listed by hand: largest
  # first, each on its default range when that is free, otherwise on the first free range of its
  # size, aligned on that size, in its half. With nothing in the way every role keeps its default
  # range. A role with no free range keeps its default, and the overlap check below names what it
  # hits. Ranges are compared as a first address and a size in addresses, since Terraform has no
  # cidrcontains.
  role_ranges = { for name, role in local.default_layout : name => {
    start      = sum([for i, octet in split(".", cidrhost(role.cidr, 0)) : tonumber(octet) * pow(256, 3 - i)])
    bits       = tonumber(split("/", role.cidr)[1])
    half_start = sum([for i, octet in split(".", cidrhost(role.half, 0)) : tonumber(octet) * pow(256, 3 - i)])
    half_bits  = tonumber(split("/", role.half)[1])
  } if local.subnet_inputs[name] == null }
  fixed_ranges = [for cidr in concat(var.reserved_cidrs, flatten([for cidrs in values(local.subnet_inputs) : cidrs == null ? [] : cidrs])) : {
    start = sum([for i, octet in split(".", cidrhost(cidr, 0)) : tonumber(octet) * pow(256, 3 - i)])
    size  = pow(2, 32 - tonumber(split("/", cidr)[1]))
  }]
  packing = [for key in sort([for i, name in ["public", "private", "control", "service", "pod", "intra", "database"] : format("%02d-%d-%s", local.role_ranges[name].bits, i, name) if contains(keys(local.role_ranges), name)]) : {
    name = split("-", key)[2]
    bits = local.role_ranges[split("-", key)[2]].bits
    size = pow(2, 32 - local.role_ranges[split("-", key)[2]].bits)
    candidates = [for start in concat(
      [local.role_ranges[split("-", key)[2]].start],
      [for k in range(pow(2, local.role_ranges[split("-", key)[2]].bits - local.role_ranges[split("-", key)[2]].half_bits)) : local.role_ranges[split("-", key)[2]].half_start + k * pow(2, 32 - local.role_ranges[split("-", key)[2]].bits)],
    ) : start if alltrue([for o in local.fixed_ranges : start + pow(2, 32 - local.role_ranges[split("-", key)[2]].bits) <= o.start || o.start + o.size <= start])]
    default = local.role_ranges[split("-", key)[2]].start
  }]

  # Terraform has no loop that sees its own earlier results, so each role is placed in a step of
  # its own, clear of the roles placed before it. A mode creates at most six roles.
  packed_0 = []
  packed_1 = concat(local.packed_0, [for i, r in local.packing : { name = r.name, bits = r.bits, size = r.size, start = try([for c in r.candidates : c if alltrue([for o in local.packed_0 : c + r.size <= o.start || o.start + o.size <= c])][0], r.default) } if i == 0])
  packed_2 = concat(local.packed_1, [for i, r in local.packing : { name = r.name, bits = r.bits, size = r.size, start = try([for c in r.candidates : c if alltrue([for o in local.packed_1 : c + r.size <= o.start || o.start + o.size <= c])][0], r.default) } if i == 1])
  packed_3 = concat(local.packed_2, [for i, r in local.packing : { name = r.name, bits = r.bits, size = r.size, start = try([for c in r.candidates : c if alltrue([for o in local.packed_2 : c + r.size <= o.start || o.start + o.size <= c])][0], r.default) } if i == 2])
  packed_4 = concat(local.packed_3, [for i, r in local.packing : { name = r.name, bits = r.bits, size = r.size, start = try([for c in r.candidates : c if alltrue([for o in local.packed_3 : c + r.size <= o.start || o.start + o.size <= c])][0], r.default) } if i == 3])
  packed_5 = concat(local.packed_4, [for i, r in local.packing : { name = r.name, bits = r.bits, size = r.size, start = try([for c in r.candidates : c if alltrue([for o in local.packed_4 : c + r.size <= o.start || o.start + o.size <= c])][0], r.default) } if i == 4])
  packed_6 = concat(local.packed_5, [for i, r in local.packing : { name = r.name, bits = r.bits, size = r.size, start = try([for c in r.candidates : c if alltrue([for o in local.packed_5 : c + r.size <= o.start || o.start + o.size <= c])][0], r.default) } if i == 5])
  placed   = { for p in local.packed_6 : p.name => format("%d.%d.%d.%d/%d", floor(p.start / 16777216), floor(p.start / 65536) % 256, floor(p.start / 256) % 256, p.start % 256, p.bits) }

  role_subnets     = { for name, cidrs in local.subnet_inputs : name => cidrs != null ? cidrs : (contains(keys(local.placed), name) ? [local.placed[name]] : []) }
  public_subnets   = local.role_subnets.public
  private_subnets  = local.role_subnets.private
  control_subnets  = local.role_subnets.control
  service_subnets  = local.role_subnets.service
  pod_subnets      = local.role_subnets.pod
  intra_subnets    = local.role_subnets.intra
  database_subnets = local.role_subnets.database

  # Every subnet has to lie inside the VCN and clear of the module's other subnets, which OCI
  # would otherwise reject only at apply, halfway through. Terraform has no cidrcontains, so
  # each range becomes a 32-bit address and a prefix length: two ranges overlap when their
  # addresses agree on the shorter of the two prefixes.
  vcn_cidrs   = local.create_vcn ? [var.vpc_cidr] : data.oci_core_vcn.existing[0].cidr_blocks
  all_subnets = concat(local.public_subnets, local.private_subnets, local.control_subnets, local.service_subnets, local.pod_subnets, local.intra_subnets, local.database_subnets)
  cidr_ranges = {
    for cidr in distinct(concat(local.vcn_cidrs, local.all_subnets, var.reserved_cidrs)) : cidr => {
      address = sum([for i, octet in split(".", split("/", cidr)[0]) : tonumber(octet) * pow(256, 3 - i)])
      bits    = tonumber(split("/", cidr)[1])
    }
  }
  subnet_conflicts = {
    for i, a in local.all_subnets : a => concat(
      [for j, b in local.all_subnets : "overlaps ${b}" if i != j && (
        floor(local.cidr_ranges[a].address / pow(2, 32 - min(local.cidr_ranges[a].bits, local.cidr_ranges[b].bits))) ==
        floor(local.cidr_ranges[b].address / pow(2, 32 - min(local.cidr_ranges[a].bits, local.cidr_ranges[b].bits)))
      )],
      [for r in var.reserved_cidrs : "overlaps reserved range ${r}" if(
        floor(local.cidr_ranges[a].address / pow(2, 32 - min(local.cidr_ranges[a].bits, local.cidr_ranges[r].bits))) ==
        floor(local.cidr_ranges[r].address / pow(2, 32 - min(local.cidr_ranges[a].bits, local.cidr_ranges[r].bits)))
      )],
      anytrue([for vcn in local.vcn_cidrs : local.cidr_ranges[a].bits >= local.cidr_ranges[vcn].bits && (
        floor(local.cidr_ranges[a].address / pow(2, 32 - local.cidr_ranges[vcn].bits)) ==
        floor(local.cidr_ranges[vcn].address / pow(2, 32 - local.cidr_ranges[vcn].bits))
      )]) ? [] : ["is outside the VCN (${join(", ", local.vcn_cidrs)})"]
    )...
  }
  subnet_errors = { for cidr, conflicts in local.subnet_conflicts : cidr => join(" and ", distinct(flatten(conflicts))) }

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
  count                      = length(local.public_subnets)
  compartment_id             = local.network_compartment_id
  vcn_id                     = local.vcn_id
  cidr_block                 = local.public_subnets[count.index]
  display_name               = try(var.public_subnet_names[count.index], "${var.prefix}-public-${count.index}")
  route_table_id             = local.create_route_tables ? oci_core_route_table.public[0].id : null
  prohibit_public_ip_on_vnic = !local.public_subnets_allow_public_ip

  lifecycle {
    precondition {
      condition     = local.subnet_errors[local.public_subnets[count.index]] == ""
      error_message = "Subnet ${local.public_subnets[count.index]} ${local.subnet_errors[local.public_subnets[count.index]]}."
    }
  }
}

resource "oci_core_subnet" "private" {
  count                      = length(local.private_subnets)
  compartment_id             = local.network_compartment_id
  vcn_id                     = local.vcn_id
  cidr_block                 = local.private_subnets[count.index]
  display_name               = try(var.private_subnet_names[count.index], "${var.prefix}-${local.spoke ? "compute" : "private"}-${count.index}")
  route_table_id             = local.create_route_tables ? oci_core_route_table.private[0].id : null
  prohibit_public_ip_on_vnic = true

  lifecycle {
    precondition {
      condition     = local.subnet_errors[local.private_subnets[count.index]] == ""
      error_message = "Subnet ${local.private_subnets[count.index]} ${local.subnet_errors[local.private_subnets[count.index]]}."
    }
  }
}

# Spoke mode, or listed in control_subnets: the internal load balancer and the Kubernetes API
# endpoint.
resource "oci_core_subnet" "control" {
  count                      = length(local.control_subnets)
  compartment_id             = local.network_compartment_id
  vcn_id                     = local.vcn_id
  cidr_block                 = local.control_subnets[count.index]
  display_name               = try(var.control_subnet_names[count.index], "${var.prefix}-control-${count.index}")
  route_table_id             = local.create_route_tables ? oci_core_route_table.private[0].id : null
  prohibit_public_ip_on_vnic = true

  lifecycle {
    precondition {
      condition     = local.subnet_errors[local.control_subnets[count.index]] == ""
      error_message = "Subnet ${local.control_subnets[count.index]} ${local.subnet_errors[local.control_subnets[count.index]]}."
    }
  }
}

# Spoke mode, or listed in service_subnets: the service load balancer.
resource "oci_core_subnet" "service" {
  count                      = length(local.service_subnets)
  compartment_id             = local.network_compartment_id
  vcn_id                     = local.vcn_id
  cidr_block                 = local.service_subnets[count.index]
  display_name               = try(var.service_subnet_names[count.index], "${var.prefix}-service-${count.index}")
  route_table_id             = local.create_route_tables ? oci_core_route_table.private[0].id : null
  prohibit_public_ip_on_vnic = true

  lifecycle {
    precondition {
      condition     = local.subnet_errors[local.service_subnets[count.index]] == ""
      error_message = "Subnet ${local.service_subnets[count.index]} ${local.subnet_errors[local.service_subnets[count.index]]}."
    }
  }
}

# Pods under OKE's VCN-native CNI. Shares the private tier's route table so pods reach OCI
# services through the service gateway and the internet through NAT. No availability_domain
# is set, which is what makes it regional - OKE requires that of a pod subnet.
resource "oci_core_subnet" "pod" {
  count                      = length(local.pod_subnets)
  compartment_id             = local.network_compartment_id
  vcn_id                     = local.vcn_id
  cidr_block                 = local.pod_subnets[count.index]
  display_name               = try(var.pod_subnet_names[count.index], "${var.prefix}-pod-${count.index}")
  route_table_id             = local.create_route_tables ? oci_core_route_table.private[0].id : null
  prohibit_public_ip_on_vnic = true

  lifecycle {
    precondition {
      condition     = local.subnet_errors[local.pod_subnets[count.index]] == ""
      error_message = "Subnet ${local.pod_subnets[count.index]} ${local.subnet_errors[local.pod_subnets[count.index]]}."
    }
  }
}

resource "oci_core_subnet" "intra" {
  count                      = length(local.intra_subnets)
  compartment_id             = local.network_compartment_id
  vcn_id                     = local.vcn_id
  cidr_block                 = local.intra_subnets[count.index]
  display_name               = try(var.intra_subnet_names[count.index], "${var.prefix}-intra-${count.index}")
  route_table_id             = local.create_route_tables ? oci_core_route_table.internal[0].id : null
  prohibit_public_ip_on_vnic = true

  lifecycle {
    precondition {
      condition     = local.subnet_errors[local.intra_subnets[count.index]] == ""
      error_message = "Subnet ${local.intra_subnets[count.index]} ${local.subnet_errors[local.intra_subnets[count.index]]}."
    }
  }
}

resource "oci_core_subnet" "database" {
  count                      = length(local.database_subnets)
  compartment_id             = local.network_compartment_id
  vcn_id                     = local.vcn_id
  cidr_block                 = local.database_subnets[count.index]
  display_name               = try(var.database_subnet_names[count.index], "${var.prefix}-database-${count.index}")
  route_table_id             = local.create_route_tables ? oci_core_route_table.internal[0].id : null
  prohibit_public_ip_on_vnic = true

  lifecycle {
    precondition {
      condition     = local.subnet_errors[local.database_subnets[count.index]] == ""
      error_message = "Subnet ${local.database_subnets[count.index]} ${local.subnet_errors[local.database_subnets[count.index]]}."
    }
  }
}
