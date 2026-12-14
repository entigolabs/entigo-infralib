variable "prefix" {
  type = string
}

variable "compartment_id" {
  description = "OCID of the compartment that will contain the VCN and its resources."
  type        = string
}

variable "vcn_id" {
  type     = string
  nullable = true
  default  = null
}

variable "network_compartment_id" {
  type     = string
  nullable = true
  default  = null
}

variable "subnet_split_mode" {
  description = "How the VCN range is split into subnets that are not listed explicitly: default, or spoke for separate control, service and compute ranges."
  type        = string
  nullable    = false
  default     = "default"

  validation {
    condition     = contains(["default", "spoke"], var.subnet_split_mode)
    error_message = "subnet_split_mode must be default or spoke."
  }
}

variable "vpc_cidr" {
  type     = string
  nullable = false
  default  = "10.156.0.0/16"
}

# Optional VCN/subnet DNS label. Must be alphanumeric and start with a letter;
# left unset by default because hyphenated prefixes are not valid labels.
variable "dns_label" {
  type     = string
  nullable = true
  default  = null
}

# Each role below is one subnet, and its list holds that subnet's IPv4 ranges: the first is its
# main range and the rest are added to the same subnet, up to OCI's 16, so a role can grow into
# ranges that are not next to it. Null takes one range from the split of vpc_cidr. Of each
# *_subnet_names list only the first name is used.
variable "private_subnets" {
  type     = list(string)
  nullable = true
  default  = null
}

variable "public_subnets" {
  type     = list(string)
  nullable = true
  default  = null
}

variable "database_subnets" {
  type     = list(string)
  nullable = true
  default  = null
}

variable "intra_subnets" {
  type     = list(string)
  nullable = true
  default  = null
}

# Pods, for OKE's VCN-native pod networking. Must stay private and regional - OKE rejects
# a public or availability-domain-scoped pod subnet.
variable "pod_subnets" {
  type     = list(string)
  nullable = true
  default  = null
}

# Spoke mode places these itself; listing them also works in default mode.
variable "control_subnets" {
  type     = list(string)
  nullable = true
  default  = null
}

variable "service_subnets" {
  type     = list(string)
  nullable = true
  default  = null
}

variable "private_subnet_names" {
  type    = list(string)
  default = []
}

variable "public_subnet_names" {
  type    = list(string)
  default = []
}

variable "database_subnet_names" {
  type     = list(string)
  nullable = true
  default  = []
}

variable "intra_subnet_names" {
  type     = list(string)
  nullable = true
  default  = []
}

variable "pod_subnet_names" {
  type     = list(string)
  nullable = true
  default  = []
}

variable "control_subnet_names" {
  type     = list(string)
  nullable = true
  default  = []
}

variable "service_subnet_names" {
  type     = list(string)
  nullable = true
  default  = []
}

variable "enable_internet_gateway" {
  type     = bool
  nullable = true
  default  = null
}

variable "enable_nat_gateway" {
  type     = bool
  nullable = true
  default  = null
}

variable "enable_service_gateway" {
  type     = bool
  nullable = true
  default  = null
}

variable "create_route_tables" {
  type     = bool
  nullable = true
  default  = null
}

variable "public_subnets_allow_public_ip" {
  type     = bool
  nullable = true
  default  = null
}
