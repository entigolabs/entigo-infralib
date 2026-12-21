locals {
  vpc_bits = tonumber(split("/", var.vpc_cidr)[1])
  # Quarters: public and intra (the same size, next to each other) and spare; private; database and the delegated block (AGC /24, aks /26, Container Apps /26); the last quarter is spare for custom_subnets
  # Public and intra /25, aks and Container Apps /26 for /19 and larger, public and intra /26, aks and Container Apps /27 for /20 to /22
  # /21 and /22: halves, public /26, intra /26, aks /27, Container Apps /27, AGC /24 and the rest spare in the first half, private the second half
  # No database subnet for /20 and smaller, smaller than /22: no room for the AGC /24, the delegated subnet lists must be explicit
  # Default split mode: a private-agc /24 (AGC of the internal gateway) after public-agc in the delegated block (aks and Container Apps after it), /20 and /21 the third /24, none for /22
  # Spoke split mode: the node subnet is named compute, no intra subnet, database also for /20 and /21, a control /24 (AGC of the internal gateway) and a service /24 (AGC of the service gateway) at the start of the second eighth; /21: control and service after the AGC /24, database /26 in the intra slot; smaller than /21: the lists must be explicit
  small           = local.vpc_bits > 20
  spoke           = var.subnet_split_mode == "spoke"
  delegated_block = cidrsubnet(cidrsubnet(var.vpc_cidr, 2, 2), 1, 1)
  delegated_bits  = local.vpc_bits + 3

  public_subnets         = var.public_subnets == null ? [cidrsubnet(var.vpc_cidr, (local.vpc_bits > 19 ? 26 : 25) - local.vpc_bits, 0)] : var.public_subnets
  intra_subnets          = var.intra_subnets == null ? (local.spoke ? [] : [cidrsubnet(var.vpc_cidr, (local.vpc_bits > 19 ? 26 : 25) - local.vpc_bits, 1)]) : var.intra_subnets
  private_subnets        = var.private_subnets == null ? [local.small ? cidrsubnet(var.vpc_cidr, 1, 1) : cidrsubnet(var.vpc_cidr, 2, 1)] : var.private_subnets
  database_subnets       = var.database_subnets == null ? (local.spoke ? [local.small ? cidrsubnet(var.vpc_cidr, 26 - local.vpc_bits, 1) : cidrsubnet(cidrsubnet(var.vpc_cidr, 2, 2), 1, 0)] : (local.vpc_bits > 19 ? [] : [cidrsubnet(cidrsubnet(var.vpc_cidr, 2, 2), 1, 0)])) : var.database_subnets
  public_agc_subnets     = var.public_agc_subnets == null ? try([local.small ? cidrsubnet(var.vpc_cidr, 24 - local.vpc_bits, 1) : cidrsubnet(local.delegated_block, 24 - local.delegated_bits, 0)], []) : var.public_agc_subnets
  aks_subnets            = var.aks_subnets == null ? try([local.small ? cidrsubnet(var.vpc_cidr, 27 - local.vpc_bits, 4) : cidrsubnet(cidrsubnet(local.delegated_block, 24 - local.delegated_bits, local.vpc_bits > 19 ? 1 : 2), local.vpc_bits > 19 ? 3 : 2, 0)], []) : var.aks_subnets
  container_apps_subnets = var.container_apps_subnets == null ? try([local.small ? cidrsubnet(var.vpc_cidr, 27 - local.vpc_bits, 5) : cidrsubnet(cidrsubnet(local.delegated_block, 24 - local.delegated_bits, local.vpc_bits > 19 ? 1 : 2), local.vpc_bits > 19 ? 3 : 2, 1)], []) : var.container_apps_subnets
  private_agc_subnets    = var.private_agc_subnets == null ? (local.spoke || local.vpc_bits > 21 ? [] : [local.vpc_bits > 19 ? cidrsubnet(var.vpc_cidr, 24 - local.vpc_bits, 2) : cidrsubnet(local.delegated_block, 24 - local.delegated_bits, 1)]) : var.private_agc_subnets
  control_agc_subnets    = var.control_agc_subnets == null ? (local.spoke ? try([local.small ? cidrsubnet(var.vpc_cidr, 24 - local.vpc_bits, 2) : cidrsubnet(cidrsubnet(var.vpc_cidr, 3, 1), 21 - local.vpc_bits, 0)], []) : []) : var.control_agc_subnets
  service_agc_subnets    = var.service_agc_subnets == null ? (local.spoke ? try([local.small ? cidrsubnet(var.vpc_cidr, 24 - local.vpc_bits, 3) : cidrsubnet(cidrsubnet(var.vpc_cidr, 3, 1), 21 - local.vpc_bits, 1)], []) : []) : var.service_agc_subnets
  control_subnets        = var.control_subnets == null ? (local.spoke ? try([cidrsubnet(var.vpc_cidr, 28 - local.vpc_bits, local.small ? 12 : (local.vpc_bits > 19 ? 4 : 8))], []) : []) : var.control_subnets
  service_subnets        = var.service_subnets == null ? (local.spoke ? try([cidrsubnet(var.vpc_cidr, 28 - local.vpc_bits, local.small ? 13 : (local.vpc_bits > 19 ? 5 : 9))], []) : []) : var.service_subnets

  private_names        = [for i, cidr in local.private_subnets : try(var.private_subnet_names[i], "${var.prefix}-${local.spoke ? "compute" : "private"}-${i}")]
  public_names         = [for i, cidr in local.public_subnets : try(var.public_subnet_names[i], "${var.prefix}-public-${i}")]
  intra_names          = [for i, cidr in local.intra_subnets : try(var.intra_subnet_names[i], "${var.prefix}-intra-${i}")]
  database_names       = [for i, cidr in local.database_subnets : try(var.database_subnet_names[i], "${var.prefix}-database-${i}")]
  public_agc_names     = [for i, cidr in local.public_agc_subnets : try(var.public_agc_subnet_names[i], "${var.prefix}-public-agc-${i}")]
  aks_names            = [for i, cidr in local.aks_subnets : try(var.aks_subnet_names[i], "${var.prefix}-aks-${i}")]
  container_apps_names = [for i, cidr in local.container_apps_subnets : try(var.container_apps_subnet_names[i], "${var.prefix}-container-apps-${i}")]
  private_agc_names    = [for i, cidr in local.private_agc_subnets : try(var.private_agc_subnet_names[i], "${var.prefix}-private-agc-${i}")]
  control_agc_names    = [for i, cidr in local.control_agc_subnets : try(var.control_agc_subnet_names[i], "${var.prefix}-control-agc-${i}")]
  service_agc_names    = [for i, cidr in local.service_agc_subnets : try(var.service_agc_subnet_names[i], "${var.prefix}-service-agc-${i}")]
  control_names        = [for i, cidr in local.control_subnets : try(var.control_subnet_names[i], "${var.prefix}-control-${i}")]
  service_names        = [for i, cidr in local.service_subnets : try(var.service_subnet_names[i], "${var.prefix}-service-${i}")]
  custom_names         = { for key, subnet in var.custom_subnets : key => coalesce(subnet.name, "${var.prefix}-${key}") }
  subnet_names         = concat(local.private_names, local.public_names, local.intra_names, local.database_names, local.public_agc_names, local.aks_names, local.container_apps_names, local.private_agc_names, local.control_agc_names, local.service_agc_names, local.control_names, local.service_names, values(local.custom_names))

  vpc_id   = one(concat(azurerm_virtual_network.this[*].id, data.azurerm_virtual_network.existing[*].id))
  vpc_name = one(concat(azurerm_virtual_network.this[*].name, data.azurerm_virtual_network.existing[*].name))

  public_agc_nsg = var.public_agc_allowed_source_addresses != null || length(var.public_agc_allowed_source_service_tags) > 0

  flow_log_storage_account_id = try(coalesce(var.flow_log_storage_account_id, one(azurerm_storage_account.flow_log[*].id)), "")

  # Plan time validations
  all_subnets = concat(flatten([for type, cidrs in {
    private        = local.private_subnets
    public         = local.public_subnets
    intra          = local.intra_subnets
    database       = local.database_subnets
    public_agc     = local.public_agc_subnets
    aks            = local.aks_subnets
    container_apps = local.container_apps_subnets
    private_agc    = local.private_agc_subnets
    control_agc    = local.control_agc_subnets
    service_agc    = local.service_agc_subnets
    control        = local.control_subnets
    service        = local.service_subnets
  } : [for i, cidr in cidrs : { name = "${type}-${i}", cidr = cidr }]]), [for key, subnet in var.custom_subnets : { name = "custom-${key}", cidr = subnet.cidr }])
  subnet_ranges = [for s in concat([{ name = "vpc", cidr = var.vpc_cidr }], local.all_subnets) : merge(s, {
    start = sum([for i, octet in split(".", cidrhost(s.cidr, 0)) : tonumber(octet) * pow(256, 3 - i)])
    size  = pow(2, 32 - tonumber(split("/", s.cidr)[1]))
  })]
  vpc_range = local.subnet_ranges[0]
  agc_cidrs = concat(local.public_agc_subnets, local.private_agc_subnets, local.control_agc_subnets, local.service_agc_subnets, [for key, subnet in var.custom_subnets : subnet.cidr if subnet.delegation == "Microsoft.ServiceNetworking/trafficControllers"])
  subnets_outside_vpc = [for s in slice(local.subnet_ranges, 1, length(local.subnet_ranges)) : "${s.name} ${s.cidr}"
  if s.start < local.vpc_range.start || s.start + s.size > local.vpc_range.start + local.vpc_range.size]
  subnet_overlaps = flatten([for i, a in slice(local.subnet_ranges, 1, length(local.subnet_ranges)) : [
    for j, b in slice(local.subnet_ranges, 1, length(local.subnet_ranges)) : "${a.name} ${a.cidr} / ${b.name} ${b.cidr}"
    if j > i && a.start < b.start + b.size && b.start < a.start + a.size
  ]])

  tags = merge(var.tags, {
    Terraform  = "true"
    Prefix     = var.prefix
    created-by = "entigo-infralib"
  })
}

resource "terraform_data" "checks" {
  lifecycle {
    precondition {
      condition     = var.create_vpc || var.vpc_name != ""
      error_message = "create_vpc = false needs vpc_name, the existing VNet in resource_group_name."
    }
    precondition {
      condition     = length(local.subnets_outside_vpc) == 0
      error_message = "Subnets outside the VNet address space ${var.vpc_cidr}: ${join(", ", local.subnets_outside_vpc)}."
    }
    precondition {
      condition     = var.egress_next_hop_ip == null || !var.enable_nat_gateway
      error_message = "egress_next_hop_ip needs enable_nat_gateway = false: the 0.0.0.0/0 route to the appliance bypasses the NAT gateway."
    }
    precondition {
      condition     = local.vpc_bits <= 22 || (var.public_agc_subnets != null && var.aks_subnets != null && var.container_apps_subnets != null)
      error_message = "vpc_cidr is smaller than /22: set public_agc_subnets, aks_subnets and container_apps_subnets explicitly (or [])."
    }
    precondition {
      condition     = !local.spoke || local.vpc_bits <= 21 || (var.control_agc_subnets != null && var.service_agc_subnets != null && var.private_subnets != null && var.database_subnets != null)
      error_message = "subnet_split_mode spoke smaller than /21: set control_agc_subnets, service_agc_subnets, private_subnets and database_subnets explicitly (no room for the control-agc and service-agc /24s)."
    }
    precondition {
      condition     = !local.spoke || (length(local.control_agc_subnets) > 0 && length(local.service_agc_subnets) > 0)
      error_message = "subnet_split_mode spoke needs at least one control-agc and one service-agc subnet."
    }
    precondition {
      condition     = alltrue([for cidr in local.agc_cidrs : tonumber(split("/", cidr)[1]) == 24])
      error_message = "Application Gateway for Containers subnets (public-agc, private-agc, control-agc, service-agc and custom subnets delegated to Microsoft.ServiceNetworking/trafficControllers) must be exactly /24: ${join(", ", local.agc_cidrs)}."
    }
    precondition {
      condition     = length(distinct(local.subnet_names)) == length(local.subnet_names)
      error_message = "Subnet names must be unique: ${join(", ", [for n in distinct(local.subnet_names) : n if length([for m in local.subnet_names : m if m == n]) > 1])}."
    }
    precondition {
      condition     = alltrue([for key, subnet in var.custom_subnets : !(subnet.nat_gateway && subnet.route_table)])
      error_message = "custom_subnets nat_gateway and route_table exclude each other: the egress route table and an own route table can't both be associated."
    }
    precondition {
      condition     = length(local.subnet_overlaps) == 0
      error_message = "Overlapping subnets: ${join(", ", local.subnet_overlaps)}. The automatic split does not shift when a subnet list is set, so give the overlapping lists explicitly too."
    }
  }
}

resource "azurerm_virtual_network" "this" {
  count               = var.create_vpc ? 1 : 0
  name                = var.vpc_name != "" ? var.vpc_name : var.prefix
  location            = var.location
  resource_group_name = var.resource_group_name
  address_space       = [var.vpc_cidr]
  tags                = local.tags
}

data "azurerm_virtual_network" "existing" {
  count               = var.create_vpc ? 0 : 1
  name                = var.vpc_name
  resource_group_name = var.resource_group_name
}

resource "azurerm_subnet" "private" {
  count                = length(local.private_subnets)
  name                 = local.private_names[count.index]
  resource_group_name  = var.resource_group_name
  virtual_network_name = local.vpc_name
  address_prefixes     = [local.private_subnets[count.index]]
  default_outbound_access_enabled = false

  dynamic "service_endpoint" {
    for_each = var.private_subnet_service_endpoints
    content {
      service = service_endpoint.value
    }
  }
}

resource "azurerm_subnet" "public" {
  count                           = length(local.public_subnets)
  name                            = local.public_names[count.index]
  resource_group_name             = var.resource_group_name
  virtual_network_name            = local.vpc_name
  address_prefixes                = [local.public_subnets[count.index]]
  default_outbound_access_enabled = false
}

resource "azurerm_subnet" "intra" {
  count                           = length(local.intra_subnets)
  name                            = local.intra_names[count.index]
  resource_group_name             = var.resource_group_name
  virtual_network_name            = local.vpc_name
  address_prefixes                = [local.intra_subnets[count.index]]
  default_outbound_access_enabled = false
}

resource "azurerm_subnet" "database" {
  count                           = length(local.database_subnets)
  name                            = local.database_names[count.index]
  resource_group_name             = var.resource_group_name
  virtual_network_name            = local.vpc_name
  address_prefixes                = [local.database_subnets[count.index]]
  default_outbound_access_enabled = false
}

resource "azurerm_subnet" "public_agc" {
  count                           = length(local.public_agc_subnets)
  name                            = local.public_agc_names[count.index]
  resource_group_name             = var.resource_group_name
  virtual_network_name            = local.vpc_name
  address_prefixes                = [local.public_agc_subnets[count.index]]
  default_outbound_access_enabled = false

  delegation {
    name = "agc-delegation"

    service_delegation {
      name    = "Microsoft.ServiceNetworking/trafficControllers"
      actions = ["Microsoft.Network/virtualNetworks/subnets/join/action"]
    }
  }
}

resource "azurerm_route_table" "public_agc" {
  count                         = length(local.public_agc_subnets) > 0 && !var.public_agc_bgp_route_propagation_enabled ? 1 : 0
  name                          = "${var.prefix}-public-agc"
  location                      = var.location
  resource_group_name           = var.resource_group_name
  bgp_route_propagation_enabled = false
  tags                          = local.tags
}

resource "azurerm_subnet_route_table_association" "public_agc" {
  count          = var.public_agc_bgp_route_propagation_enabled ? 0 : length(local.public_agc_subnets)
  subnet_id      = azurerm_subnet.public_agc[count.index].id
  route_table_id = azurerm_route_table.public_agc[0].id
}

resource "azurerm_network_security_group" "public_agc" {
  count               = length(local.public_agc_subnets) > 0 && local.public_agc_nsg ? 1 : 0
  name                = "${var.prefix}-public-agc"
  location            = var.location
  resource_group_name = var.resource_group_name
  tags                = local.tags

  dynamic "security_rule" {
    for_each = var.public_agc_allowed_source_addresses != null ? [1] : []
    content {
      name                       = "allow-https"
      priority                   = 100
      direction                  = "Inbound"
      access                     = "Allow"
      protocol                   = "Tcp"
      source_port_range          = "*"
      source_address_prefixes    = var.public_agc_allowed_source_addresses
      destination_port_ranges    = ["80", "443"]
      destination_address_prefix = "*"
    }
  }

  dynamic "security_rule" {
    for_each = var.public_agc_allowed_source_service_tags
    content {
      name                       = "allow-https-${security_rule.value}"
      priority                   = 101 + security_rule.key
      direction                  = "Inbound"
      access                     = "Allow"
      protocol                   = "Tcp"
      source_port_range          = "*"
      source_address_prefix      = security_rule.value
      destination_port_ranges    = ["80", "443"]
      destination_address_prefix = "*"
    }
  }
}

resource "azurerm_subnet_network_security_group_association" "public_agc" {
  count                     = local.public_agc_nsg ? length(local.public_agc_subnets) : 0
  subnet_id                 = azurerm_subnet.public_agc[count.index].id
  network_security_group_id = azurerm_network_security_group.public_agc[0].id
}

resource "azurerm_subnet" "private_agc" {
  count                           = length(local.private_agc_subnets)
  name                            = local.private_agc_names[count.index]
  resource_group_name             = var.resource_group_name
  virtual_network_name            = local.vpc_name
  address_prefixes                = [local.private_agc_subnets[count.index]]
  default_outbound_access_enabled = false

  delegation {
    name = "agc-delegation"

    service_delegation {
      name    = "Microsoft.ServiceNetworking/trafficControllers"
      actions = ["Microsoft.Network/virtualNetworks/subnets/join/action"]
    }
  }
}

resource "azurerm_subnet" "aks" {
  count                           = length(local.aks_subnets)
  name                            = local.aks_names[count.index]
  resource_group_name             = var.resource_group_name
  virtual_network_name            = local.vpc_name
  address_prefixes                = [local.aks_subnets[count.index]]
  default_outbound_access_enabled = false

  delegation {
    name = "aks-apiserver-delegation"

    service_delegation {
      name    = "Microsoft.ContainerService/managedClusters"
      actions = ["Microsoft.Network/virtualNetworks/subnets/join/action"]
    }
  }
}

resource "azurerm_subnet" "container_apps" {
  count                           = length(local.container_apps_subnets)
  name                            = local.container_apps_names[count.index]
  resource_group_name             = var.resource_group_name
  virtual_network_name            = local.vpc_name
  address_prefixes                = [local.container_apps_subnets[count.index]]
  default_outbound_access_enabled = false

  dynamic "service_endpoint" {
    for_each = var.container_apps_subnet_service_endpoints
    content {
      service = service_endpoint.value
    }
  }

  delegation {
    name = "container-apps-delegation"

    service_delegation {
      name    = "Microsoft.App/environments"
      actions = ["Microsoft.Network/virtualNetworks/subnets/join/action"]
    }
  }
}

resource "azurerm_log_analytics_workspace" "container_apps" {
  count               = length(local.container_apps_subnets) > 0 ? 1 : 0
  name                = "${var.prefix}-container-apps"
  location            = var.location
  resource_group_name = var.resource_group_name
  sku                 = "PerGB2018"
  retention_in_days   = 30
  tags                = local.tags
}

resource "azurerm_container_app_environment" "container_apps" {
  count                              = length(local.container_apps_subnets)
  name                               = azurerm_subnet.container_apps[count.index].name
  location                           = var.location
  resource_group_name                = var.resource_group_name
  infrastructure_subnet_id           = azurerm_subnet.container_apps[count.index].id
  infrastructure_resource_group_name = try(var.container_apps_resource_group_names[count.index], "${azurerm_subnet.container_apps[count.index].name}-${var.location}")
  internal_load_balancer_enabled     = true
  zone_redundancy_enabled            = var.container_apps_zone_redundancy_enabled
  logs_destination                   = "log-analytics"
  log_analytics_workspace_id         = azurerm_log_analytics_workspace.container_apps[0].id
  tags                               = local.tags

  workload_profile {
    name                  = "Consumption"
    workload_profile_type = "Consumption"
  }

  # azurerm 5.7.0 delete ends with a polling error although the delete succeeded, re-run the destroy:
  # https://github.com/hashicorp/terraform-provider-azurerm/issues/33433
  timeouts {
    delete = "60m"
  }

  depends_on = [
    azurerm_subnet_nat_gateway_association.container_apps,
    azurerm_nat_gateway_public_ip_association.this,
    azurerm_subnet_route_table_association.egress_container_apps,
  ]
}

# Application Gateway for Containers associations of the azure/agc private gateways: no NAT gateway or egress route, the backends answer from the node subnet
resource "azurerm_subnet" "control_agc" {
  count                           = length(local.control_agc_subnets)
  name                            = local.control_agc_names[count.index]
  resource_group_name             = var.resource_group_name
  virtual_network_name            = local.vpc_name
  address_prefixes                = [local.control_agc_subnets[count.index]]
  default_outbound_access_enabled = false

  delegation {
    name = "agc-delegation"

    service_delegation {
      name    = "Microsoft.ServiceNetworking/trafficControllers"
      actions = ["Microsoft.Network/virtualNetworks/subnets/join/action"]
    }
  }
}

resource "azurerm_subnet" "service_agc" {
  count                           = length(local.service_agc_subnets)
  name                            = local.service_agc_names[count.index]
  resource_group_name             = var.resource_group_name
  virtual_network_name            = local.vpc_name
  address_prefixes                = [local.service_agc_subnets[count.index]]
  default_outbound_access_enabled = false

  delegation {
    name = "agc-delegation"

    service_delegation {
      name    = "Microsoft.ServiceNetworking/trafficControllers"
      actions = ["Microsoft.Network/virtualNetworks/subnets/join/action"]
    }
  }
}

# Private endpoints of the azure/agc private frontends, the clients' IPs of the control and service gateways; network
# policies on, so NSGs and route tables apply to the private endpoints
resource "azurerm_subnet" "control" {
  count                             = length(local.control_subnets)
  name                              = local.control_names[count.index]
  resource_group_name               = var.resource_group_name
  virtual_network_name              = local.vpc_name
  address_prefixes                  = [local.control_subnets[count.index]]
  default_outbound_access_enabled   = false
  private_endpoint_network_policies = "Enabled"
}

resource "azurerm_subnet" "service" {
  count                             = length(local.service_subnets)
  name                              = local.service_names[count.index]
  resource_group_name               = var.resource_group_name
  virtual_network_name              = local.vpc_name
  address_prefixes                  = [local.service_subnets[count.index]]
  default_outbound_access_enabled   = false
  private_endpoint_network_policies = "Enabled"
}

resource "azurerm_subnet" "custom" {
  for_each                        = var.custom_subnets
  name                            = local.custom_names[each.key]
  resource_group_name             = var.resource_group_name
  virtual_network_name            = local.vpc_name
  address_prefixes                = [each.value.cidr]
  default_outbound_access_enabled = false

  dynamic "delegation" {
    for_each = each.value.delegation == null ? [] : [each.value.delegation]
    content {
      name = "${each.key}-delegation"

      service_delegation {
        name    = delegation.value
        actions = each.value.delegation_actions
      }
    }
  }
}

# Empty NSG and route table that the delegated service manages, e.g. SQL Managed Instance requires both
resource "azurerm_network_security_group" "custom" {
  for_each            = { for key, subnet in var.custom_subnets : key => subnet if subnet.network_security_group }
  name                = azurerm_subnet.custom[each.key].name
  location            = var.location
  resource_group_name = var.resource_group_name
  tags                = local.tags

  lifecycle {
    ignore_changes = [security_rule]
  }
}

resource "azurerm_subnet_network_security_group_association" "custom" {
  for_each                  = azurerm_network_security_group.custom
  subnet_id                 = azurerm_subnet.custom[each.key].id
  network_security_group_id = each.value.id
}

resource "azurerm_route_table" "custom" {
  for_each            = { for key, subnet in var.custom_subnets : key => subnet if subnet.route_table }
  name                = azurerm_subnet.custom[each.key].name
  location            = var.location
  resource_group_name = var.resource_group_name
  tags                = local.tags

  lifecycle {
    ignore_changes = [route]
  }
}

resource "azurerm_subnet_route_table_association" "custom" {
  for_each       = azurerm_route_table.custom
  subnet_id      = azurerm_subnet.custom[each.key].id
  route_table_id = each.value.id
}

# Egress like the private subnets: the NAT gateway, or the egress route with egress_next_hop_ip
resource "azurerm_subnet_nat_gateway_association" "custom" {
  for_each       = { for key, subnet in var.custom_subnets : key => subnet if subnet.nat_gateway && var.enable_nat_gateway }
  subnet_id      = azurerm_subnet.custom[each.key].id
  nat_gateway_id = azurerm_nat_gateway.this[0].id
}

resource "azurerm_subnet_route_table_association" "egress_custom" {
  for_each       = { for key, subnet in var.custom_subnets : key => subnet if subnet.nat_gateway && var.egress_next_hop_ip != null }
  subnet_id      = azurerm_subnet.custom[each.key].id
  route_table_id = azurerm_route_table.egress[0].id
}

resource "azurerm_public_ip" "nat" {
  count               = var.enable_nat_gateway ? var.nat_static_ip_count : 0
  name                = count.index == 0 ? "${var.prefix}-nat" : "${var.prefix}-nat-${count.index}"
  location            = var.location
  resource_group_name = var.resource_group_name
  allocation_method   = "Static"
  sku                 = var.nat_gateway_sku
  tags                = local.tags
}

resource "azurerm_nat_gateway" "this" {
  count                   = var.enable_nat_gateway ? 1 : 0
  name                    = var.prefix
  location                = var.location
  resource_group_name     = var.resource_group_name
  sku_name                = var.nat_gateway_sku
  idle_timeout_in_minutes = var.nat_idle_timeout_minutes
  tags                    = local.tags
}

resource "azurerm_nat_gateway_public_ip_association" "this" {
  count                = var.enable_nat_gateway ? var.nat_static_ip_count : 0
  nat_gateway_id       = azurerm_nat_gateway.this[0].id
  public_ip_address_id = azurerm_public_ip.nat[count.index].id
}

resource "azurerm_subnet_nat_gateway_association" "private" {
  count          = var.enable_nat_gateway ? length(local.private_subnets) : 0
  subnet_id      = azurerm_subnet.private[count.index].id
  nat_gateway_id = azurerm_nat_gateway.this[0].id
}

resource "azurerm_subnet_nat_gateway_association" "container_apps" {
  count          = var.enable_nat_gateway ? length(local.container_apps_subnets) : 0
  subnet_id      = azurerm_subnet.container_apps[count.index].id
  nat_gateway_id = azurerm_nat_gateway.this[0].id
}

# Egress through a firewall/NVA instead of the NAT gateway
resource "azurerm_route_table" "egress" {
  count               = var.egress_next_hop_ip != null ? 1 : 0
  name                = "${var.prefix}-egress"
  location            = var.location
  resource_group_name = var.resource_group_name
  tags                = local.tags

  route {
    name                   = "default"
    address_prefix         = "0.0.0.0/0"
    next_hop_type          = "VirtualAppliance"
    next_hop_in_ip_address = var.egress_next_hop_ip
  }
}

resource "azurerm_subnet_route_table_association" "egress_private" {
  count          = var.egress_next_hop_ip != null ? length(local.private_subnets) : 0
  subnet_id      = azurerm_subnet.private[count.index].id
  route_table_id = azurerm_route_table.egress[0].id
}

resource "azurerm_subnet_route_table_association" "egress_container_apps" {
  count          = var.egress_next_hop_ip != null ? length(local.container_apps_subnets) : 0
  subnet_id      = azurerm_subnet.container_apps[count.index].id
  route_table_id = azurerm_route_table.egress[0].id
}

# VNet flow logs to a dedicated storage account with Microsoft-managed keys: rotating a customer-managed key of the
# storage account stops the flow logs until they are disabled and enabled again:
# https://learn.microsoft.com/azure/network-watcher/vnet-flow-logs-overview#storage-account
resource "azurerm_storage_account" "flow_log" {
  count                           = var.enable_flow_log && var.flow_log_storage_account_id == null ? 1 : 0
  name                            = "${substr(replace(lower(var.prefix), "/[^a-z0-9]/", ""), 0, 14)}fl${var.unique_suffix}"
  resource_group_name             = var.resource_group_name
  location                        = var.location
  account_kind                    = "StorageV2"
  account_tier                    = "Standard"
  account_replication_type        = "LRS"
  min_tls_version                 = "TLS1_2"
  shared_access_key_enabled       = false
  default_to_oauth_authentication = true
  allow_nested_items_to_be_public = false
  tags                            = local.tags

  network_rules {
    default_action             = "Deny"
    bypass                     = ["AzureServices", "Logging", "Metrics"]
    virtual_network_subnet_ids = azurerm_subnet.private[*].id
  }
  depends_on = [azurerm_subnet_nat_gateway_association.private, azurerm_subnet_route_table_association.egress_private]
}

resource "azurerm_log_analytics_workspace" "flow_log" {
  count               = var.enable_flow_log && var.flow_log_traffic_analytics_enabled ? 1 : 0
  name                = "${var.prefix}-flow-log"
  location            = var.location
  resource_group_name = var.resource_group_name
  sku                 = "PerGB2018"
  retention_in_days   = 30
  tags                = local.tags
}

resource "azurerm_network_watcher_flow_log" "this" {
  count                = var.enable_flow_log ? 1 : 0
  name                 = var.prefix
  network_watcher_name = var.network_watcher_name != "" ? var.network_watcher_name : "NetworkWatcher_${var.location}"
  resource_group_name  = var.network_watcher_resource_group_name
  location             = var.location
  target_resource_id   = local.vpc_id
  storage_account_id   = local.flow_log_storage_account_id
  enabled              = true
  version              = 2
  tags                 = local.tags

  retention_policy {
    enabled = true
    days    = var.flow_log_retention_days
  }

  dynamic "traffic_analytics" {
    for_each = var.flow_log_traffic_analytics_enabled ? [1] : []
    content {
      enabled               = true
      workspace_id          = azurerm_log_analytics_workspace.flow_log[0].workspace_id
      workspace_region      = var.location
      workspace_resource_id = azurerm_log_analytics_workspace.flow_log[0].id
      interval_in_minutes   = 10
    }
  }
}
