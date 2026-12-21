output "vpc_id" {
  value = local.vcn_id
}

output "vpc_name" {
  value = local.create_vcn ? oci_core_vcn.this[0].display_name : data.oci_core_vcn.existing[0].display_name
}

output "vpc_cidr" {
  value = local.vpc_cidr
}

output "public_subnets" {
  value = oci_core_subnet.public[*].id
}

# Single-value alias of public_subnets[0] - the agent's k8s Helm value templating
# (agent_input_oracle.yaml) has no way to index into a list output the way Terraform
# module inputs are auto-wired, so anything needing exactly one subnet OCID as a plain
# string (e.g. modules/k8s/oci-native-ingress-controller's IngressClassParameters) needs
# a dedicated singular output instead.
output "public_subnet_id" {
  value = element(oci_core_subnet.public[*].id, 0)
}

output "private_subnets" {
  value = oci_core_subnet.private[*].id
}

# Singular alias of private_subnets[0], for the same reason public_subnet_id exists: a Helm
# value needing exactly one subnet OCID as a plain string cannot index a list output.
output "private_subnet_id" {
  value = element(oci_core_subnet.private[*].id, 0)
}

# The subnets per role, named as in modules/aws/vpc. Control and service are their own subnets
# where the module created them - in spoke mode, or when listed explicitly - and the private
# subnets otherwise. Compute is always the private (node) subnets, with the pods in pod_subnets
# inside the same compute range.
output "control_subnets" {
  value = length(oci_core_subnet.control) > 0 ? oci_core_subnet.control[*].id : oci_core_subnet.private[*].id
}

output "control_subnet_id" {
  value = element(length(oci_core_subnet.control) > 0 ? oci_core_subnet.control[*].id : oci_core_subnet.private[*].id, 0)
}

output "control_subnets_cidr_blocks" {
  value = length(oci_core_subnet.control) > 0 ? oci_core_subnet.control[*].cidr_block : oci_core_subnet.private[*].cidr_block
}

output "service_subnets" {
  value = length(oci_core_subnet.service) > 0 ? oci_core_subnet.service[*].id : oci_core_subnet.private[*].id
}

output "service_subnet_id" {
  value = element(length(oci_core_subnet.service) > 0 ? oci_core_subnet.service[*].id : oci_core_subnet.private[*].id, 0)
}

output "service_subnets_cidr_blocks" {
  value = length(oci_core_subnet.service) > 0 ? oci_core_subnet.service[*].cidr_block : oci_core_subnet.private[*].cidr_block
}

output "compute_subnets" {
  value = oci_core_subnet.private[*].id
}

output "compute_subnets_cidr_blocks" {
  value = oci_core_subnet.private[*].cidr_block
}

output "pod_subnets" {
  value = oci_core_subnet.pod[*].id
}

output "pod_subnet_cidrs" {
  value = oci_core_subnet.pod[*].cidr_block
}

output "intra_subnets" {
  value = oci_core_subnet.intra[*].id
}

output "database_subnets" {
  value = oci_core_subnet.database[*].id
}

output "public_subnet_cidrs" {
  value = oci_core_subnet.public[*].cidr_block
}

output "private_subnet_cidrs" {
  value = oci_core_subnet.private[*].cidr_block
}

output "intra_subnet_cidrs" {
  value = oci_core_subnet.intra[*].cidr_block
}

output "database_subnet_cidrs" {
  value = oci_core_subnet.database[*].cidr_block
}

output "internet_gateway_id" {
  value = one(oci_core_internet_gateway.this[*].id)
}

output "nat_gateway_id" {
  value = one(oci_core_nat_gateway.this[*].id)
}

output "service_gateway_id" {
  value = one(oci_core_service_gateway.this[*].id)
}
