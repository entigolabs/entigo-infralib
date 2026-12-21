## Opinionated module for an OCI VCN and its subnets ##

Creates the subnets a deployment runs in - `private`, `pod`, `public`, `intra` and `database` -
carved from `vpc_cidr` unless listed explicitly. By default it also creates the VCN itself, an
internet, NAT and service gateway, and one route table per tier: `public` to the internet
gateway, `private` and `pod` to the NAT and service gateways, `intra` and `database` to the
service gateway only.

### `subnet_split_mode: spoke` gives each role its own range ###

In a hub-and-spoke network the hub firewall tells traffic apart only by the address range it
is sent to. In default mode the internal load balancer and the nodes share the `private`
subnet, so a network allowed to reach applications can also reach the platform tools.

`subnet_split_mode: spoke` splits the range the way `modules/aws/vpc` does:

| Range                 | Subnets             | Holds                                            |
| --------------------- | ------------------- | ------------------------------------------------ |
| first eighth, a slice | `control`           | the internal load balancer, the Kubernetes API   |
| second eighth         | `public`            | the external load balancer                       |
| third eighth          | `service`           | the service load balancer                        |
| fourth eighth         | `database`          | databases                                        |
| second half           | `compute` and `pod` | nodes, in a quarter of it, and pods, in its half |

The `control` slice is a `/25` up to a `/19` VCN and a `/26` from a `/20`, as in
`modules/aws/vpc`. The rest of the first eighth is left free. There is no `intra` subnet.

Any role can be placed by hand instead: `private_subnets` (the nodes), `pod_subnets`,
`public_subnets`, `database_subnets`, `control_subnets` and `service_subnets` each take a list
of CIDRs, with matching `*_subnet_names`. A role left unset keeps its range from the table. The
plan fails when a subnet lies outside the VCN or overlaps another of the module's subnets or a
range in `reserved_cidrs`; other subnets in the VCN are checked only by OCI at apply.

Size the pod subnet for the most nodes the cluster will ever run. Each node reserves 31 pod
addresses, its `max_pods_per_node`, so a `/23` holds about 16 nodes, a `/22` about 32 and a
`/19` about 260. EU Sovereign Cloud does not offer adding a second IPv4 range to a subnet, so
a pod subnet that runs out there cannot grow that way.

Choose the mode when the environment is built. Changing it later moves every subnet to a new
range, and the new ranges overlap the old ones while nodes, load balancers and the Kubernetes
API endpoint still use them, so the change needs the network and cluster rebuilt.

The `control_subnets`, `service_subnets` and `compute_subnets` outputs, with their singular
`_subnet_id` and `_subnets_cidr_blocks` forms, name the subnets per role in both modes. In
default mode all three are the `private` subnet, unless `control_subnets` or `service_subnets`
is listed. `compute_subnets` is the node subnet, and the pods are in `pod_subnets` inside the
same range.

### `subnet-layout.py` places the subnets around reserved ranges ###

List the ranges the network team already holds in the VCN in `reserved_cidrs`. `subnet-layout.py`
takes the VCN's CIDR, the mode and those ranges, and prints the `*_subnets` inputs for the roles
that have to move; roles that keep their default range are not printed. `--explain` also prints
a map of the default and placed layouts:

```
$ ./subnet-layout.py 10.0.0.0/20 --mode spoke --reserved 10.0.15.0/24 --explain
...
10.0.8.0/21 (private, pod)
             8.0       9.0       10.0      11.0      12.0      13.0      14.0      15.0
reserved: [                                free                                ][reserved]
default:  [     private      ][       free       ][                 pod                  ]
placed:   [                 pod                  ][     private      ][  free  ][reserved]
  private_subnets   10.0.12.0/23      512 addresses                     moved: pod took its default 10.0.8.0/23
  pod_subnets       10.0.8.0/22       1024 addresses, about 32 nodes    moved: its default 10.0.12.0/22 overlaps reserved 10.0.15.0/24

private_subnets: ["10.0.12.0/23"]
pod_subnets: ["10.0.8.0/22"]
```

To read the map:

- **`/n` is a size.** A `/24` is 256 addresses, and each step up halves it: a `/23` is 512, a
  `/22` 1024.
- **Ranges nest like a ruler.** A `/20` splits into two `/21`, each of those into two `/22`, and so
  on. A range starts on a multiple of its own size, so a `/22` here starts at `.8` or `.12`, never
  at `.10`.
- **Ranges cannot overlap.** Moving a role means finding a free slot of its size on that ruler.

Each row splits one half of the VCN into eight columns. A name in brackets fills its columns; a
name in parentheses takes only part of its column.

The script places the roles this way:

1. Start from the default range of each role.
2. Take the roles largest first.
3. Keep a role on its default range when that overlaps neither a reserved range nor a role
   already placed.
4. Otherwise put it on the first free range of its own size, aligned on that size, in the same
   half of the VCN, where the hub's firewall rules expect it.
5. When no such range is free, stop with `no room for <role> /<size> in <half>`.

### With `vcn_id`, the module creates only subnets ###

Setting `vcn_id` puts the subnets into a VCN that already exists, typically one a central network
team owns in its own compartment and routes through a hub. The module then reads the VCN and:

- takes `vpc_cidr` from the VCN's first CIDR block, so the subnet layout follows the VCN;
- creates the subnets in the VCN's compartment, or in `network_compartment_id` when set;
- creates no gateways and no route tables, so every subnet uses the VCN's default route table;
- prohibits public IPs in the `public` tier, since without an internet gateway they carry no
  traffic.

Every one of those choices can be turned back on: `enable_internet_gateway`,
`enable_nat_gateway`, `enable_service_gateway`, `create_route_tables` and
`public_subnets_allow_public_ip`. A gateway requires `create_route_tables`, and the internet
gateway also requires `public_subnets_allow_public_ip`; preconditions reject the combinations
where nothing would route to the gateway. In both modes the subnets use the VCN's default
security list and DHCP options.

When the VCN cannot be read, the plan fails with `VCN <id> returned no CIDR blocks`. Check
`vcn_id`, and that the identity running the plan can read VCNs in the VCN's compartment.

### The network compartment needs a policy ###

With the subnets in another compartment, three kinds of resource principal in the deployment's
compartment act on them, and the network compartment's owner has to allow each. Resource
principals cannot be members of a group, so the statements match them by
`request.principal.type` and by the compartment they run in.

Replace `<network-compartment-ocid>` with the VCN's compartment and `<workload-compartment-ocid>`
with the compartment the deployment runs in:

```
Allow any-user to read   virtual-network-family in compartment id <network-compartment-ocid> where all { request.principal.type = 'devopsbuildpipeline', request.principal.compartment.id = '<workload-compartment-ocid>' }
Allow any-user to read   dns                    in compartment id <network-compartment-ocid> where all { request.principal.type = 'devopsbuildpipeline', request.principal.compartment.id = '<workload-compartment-ocid>' }
Allow any-user to manage subnets                in compartment id <network-compartment-ocid> where all { request.principal.type = 'devopsbuildpipeline', request.principal.compartment.id = '<workload-compartment-ocid>' }
Allow any-user to manage vcns                   in compartment id <network-compartment-ocid> where all { request.principal.type = 'devopsbuildpipeline', request.principal.compartment.id = '<workload-compartment-ocid>', any { request.operation = 'CreateSubnet', request.operation = 'UpdateSubnet', request.operation = 'DeleteSubnet', request.operation = 'CreateNetworkSecurityGroup', request.operation = 'DeleteNetworkSecurityGroup' } }
Allow any-user to manage route-tables           in compartment id <network-compartment-ocid> where all { request.principal.type = 'devopsbuildpipeline', request.principal.compartment.id = '<workload-compartment-ocid>', any { request.operation = 'CreateSubnet', request.operation = 'UpdateSubnet', request.operation = 'DeleteSubnet' } }
Allow any-user to manage security-lists         in compartment id <network-compartment-ocid> where all { request.principal.type = 'devopsbuildpipeline', request.principal.compartment.id = '<workload-compartment-ocid>', any { request.operation = 'CreateSubnet', request.operation = 'UpdateSubnet', request.operation = 'DeleteSubnet' } }
Allow any-user to manage dhcp-options           in compartment id <network-compartment-ocid> where all { request.principal.type = 'devopsbuildpipeline', request.principal.compartment.id = '<workload-compartment-ocid>', any { request.operation = 'CreateSubnet', request.operation = 'UpdateSubnet', request.operation = 'DeleteSubnet' } }
Allow any-user to use    vnics                  in compartment id <network-compartment-ocid> where all { request.principal.type = 'devopsbuildpipeline', request.principal.compartment.id = '<workload-compartment-ocid>' }
Allow any-user to use    private-ips            in compartment id <network-compartment-ocid> where all { request.principal.type = 'devopsbuildpipeline', request.principal.compartment.id = '<workload-compartment-ocid>' }

Allow any-user to use    private-ips            in compartment id <network-compartment-ocid> where all { request.principal.type = 'cluster', request.principal.compartment.id = '<workload-compartment-ocid>' }

Allow any-user to use    subnets                in compartment id <network-compartment-ocid> where all { request.principal.type = 'workload', request.principal.namespace = 'native-ingress-controller-system', request.principal.service_account = 'oci-native-ingress-controller', request.principal.compartment.id = '<workload-compartment-ocid>' }
Allow any-user to use    vnics                  in compartment id <network-compartment-ocid> where all { request.principal.type = 'workload', request.principal.namespace = 'native-ingress-controller-system', request.principal.service_account = 'oci-native-ingress-controller', request.principal.compartment.id = '<workload-compartment-ocid>' }
Allow any-user to use    private-ips            in compartment id <network-compartment-ocid> where all { request.principal.type = 'workload', request.principal.namespace = 'native-ingress-controller-system', request.principal.service_account = 'oci-native-ingress-controller', request.principal.compartment.id = '<workload-compartment-ocid>' }
```

**Build pipelines**, the first nine, run the Terraform steps:

- `read virtual-network-family` lets `oracle/oke` create the cluster. `CreateCluster` returns
  `404 NotAuthorizedOrNotFound` with only `read vcns` or `inspect vcns`.
- `read dns` lets `oracle/dns` find the VCN's resolver, whose default view holds the private zones.
- Creating a subnet, or one of `oracle/oke`'s network security groups, in a VCN is authorised
  against the VCN as well, and a subnet also against the route table, security list and DHCP
  options it uses. The `manage` statements on those resources are limited to exactly those
  operations, so they grant no way to change the VCN or its routing.
- `use vnics` and `use private-ips` let them place network interfaces in the subnets.

**The cluster**, the tenth, allocates pod IPs in the `pod` subnet.

**The ingress controller**, the last three, places the internal and service load balancers in
the `control` and `service` subnets. The statements name the namespace and service account of
`modules/k8s/oci-native-ingress-controller`: they follow its `deploymentNamespace` value and the
`oci-native-ingress-controller` service account in `templates/policy.yaml`.

The deployment also needs outbound access through the hub to the region's Oracle services, for
nodes to register with the cluster, and to the container registries its applications pull from.
