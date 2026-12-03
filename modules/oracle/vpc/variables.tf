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

variable "vpc_cidr" {
  type     = string
  nullable = false
  default  = "10.156.0.0/16"
}

variable "subnet_split_mode" {
  description = "default: the internal load balancer shares the private subnet with the nodes. spoke: control and service subnets hold the load balancers and the node subnet is named compute, for a VCN behind a hub that writes its rules per role range. Needs a /21 or larger."
  type        = string
  nullable    = false
  default     = "default"
  validation {
    condition     = contains(["default", "spoke"], var.subnet_split_mode)
    error_message = "subnet_split_mode must be default or spoke."
  }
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

# Load balancer subnets: control for the internal gateway, service for workloads. Calculated in
# spoke mode, empty in default mode unless listed.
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
