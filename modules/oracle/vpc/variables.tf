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

variable "reserved_cidrs" {
  description = "Ranges in the VCN the module must leave free, such as subnets the network team already holds there. A subnet of the module that overlaps one fails the plan."
  type        = list(string)
  nullable    = false
  default     = []

  validation {
    condition     = alltrue([for cidr in var.reserved_cidrs : can(cidrhost(cidr, 0))])
    error_message = "reserved_cidrs must be CIDR ranges, such as 10.65.31.0/24."
  }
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
