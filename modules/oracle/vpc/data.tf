# The service gateway targets the regional "All Services" object so traffic to
# OCI services (Object Storage, etc.) stays on the Oracle backbone.
data "oci_core_services" "all" {
  filter {
    name   = "name"
    values = ["All .* Services In Oracle Services Network"]
    regex  = true
  }
}

data "oci_core_vcn" "existing" {
  count  = var.vcn_id == null ? 0 : 1
  vcn_id = var.vcn_id

  lifecycle {
    postcondition {
      condition     = self.cidr_blocks != null
      error_message = "VCN ${var.vcn_id} returned no CIDR blocks: check vcn_id, and that this identity can read VCNs in the VCN's compartment."
    }
  }
}

# A reserved range inside a subnet that already exists, typically one this module created before
# the range was reserved, fails the plan: placing the module's subnets around it would move
# that subnet to another range while nodes and pods still use it. A reserved range equal to an existing subnet,
# such as the network team's own, is what reserving is for. Nothing reads the result: the data
# source exists for its postcondition.
# tflint-ignore: terraform_unused_declarations
data "oci_core_subnets" "existing" {
  count          = length(var.reserved_cidrs) > 0 ? 1 : 0
  compartment_id = local.network_compartment_id
  vcn_id         = local.vcn_id

  lifecycle {
    postcondition {
      condition = length([for pair in setproduct(self.subnets, var.reserved_cidrs) : pair if
        tonumber(split("/", pair[0].cidr_block)[1]) < tonumber(split("/", pair[1])[1]) &&
      cidrhost("${split("/", pair[1])[0]}/${split("/", pair[0].cidr_block)[1]}", 0) == cidrhost(pair[0].cidr_block, 0)]) == 0
      error_message = "Reserved ranges lie inside existing subnets: ${join(", ", [for pair in setproduct(self.subnets, var.reserved_cidrs) : "${pair[1]} in ${pair[0].display_name} (${pair[0].cidr_block})" if
        tonumber(split("/", pair[0].cidr_block)[1]) < tonumber(split("/", pair[1])[1]) &&
      cidrhost("${split("/", pair[1])[0]}/${split("/", pair[0].cidr_block)[1]}", 0) == cidrhost(pair[0].cidr_block, 0)])}. Reserve only ranges no subnet uses yet."
    }
  }
}
