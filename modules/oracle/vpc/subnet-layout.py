#!/usr/bin/env python3
"""Prints oracle/vpc subnet inputs that keep a VCN's reserved ranges free.

    ./subnet-layout.py 10.65.16.0/20 --mode spoke --reserved 10.65.31.0/24

How it places them, and how to read --explain, is in README.md. default_layout copies the
default ranges in main.tf, so it changes with them.
"""

import argparse
import ipaddress
import sys


def cidrsubnet(net, newbits, num):
    """Terraform's cidrsubnet."""
    prefix = net.prefixlen + newbits
    size = 2 ** (32 - prefix)
    return ipaddress.ip_network((int(net.network_address) + num * size, prefix))


def default_layout(vcn, spoke):
    """Each role's default range and the half of the VCN it stays in, as oracle/vpc places them."""
    first, second = cidrsubnet(vcn, 1, 0), cidrsubnet(vcn, 1, 1)
    if spoke:
        control_bits = (22 if vcn.prefixlen <= 19 else 23) - vcn.prefixlen
        return {
            "control": (cidrsubnet(cidrsubnet(first, 2, 0), control_bits, 1), first),
            "public": (cidrsubnet(first, 2, 1), first),
            "service": (cidrsubnet(first, 2, 2), first),
            "database": (cidrsubnet(first, 2, 3), first),
            "private": (cidrsubnet(second, 2, 0), second),
            "pod": (cidrsubnet(second, 1, 1), second),
        }
    return {
        "private": (cidrsubnet(first, 2, 0), first),
        "pod": (cidrsubnet(first, 1, 1), first),
        "public": (cidrsubnet(second, 2, 0), second),
        "intra": (cidrsubnet(second, 2, 1), second),
        "database": (cidrsubnet(second, 2, 2), second),
    }


def place(layout, reserved):
    taken = list(reserved)
    placed = {}
    for name, (default, half) in sorted(layout.items(), key=lambda item: item[1][0].prefixlen):
        candidates = [default, *half.subnets(new_prefix=default.prefixlen)]
        free = next((c for c in candidates if not any(c.overlaps(t) for t in taken)), None)
        if free is None:
            sys.exit(f"no room for {name} /{default.prefixlen} in {half}")
        placed[name] = free
        taken.append(free)
    return placed


COLUMN = 10


def ruler(half, items):
    """One row of the map: the half in eight columns, each showing what lies in it. A name in
    brackets fills its columns; a name in parentheses takes only part of its column."""
    cells = []
    for col in half.subnets(new_prefix=half.prefixlen + 3):
        whole = [name for name, net in items if col.subnet_of(net)]
        part = [name for name, net in items if net.subnet_of(col)]
        cells.append(whole[0] if whole else "(" + "+".join(part) + ")" if part else "free")
    row, i = "", 0
    while i < len(cells):
        j = i
        while j + 1 < len(cells) and cells[j + 1] == cells[i] and not cells[i].startswith("("):
            j += 1
        width = (j - i + 1) * COLUMN
        row += cells[i].center(width) if cells[i].startswith("(") else "[" + cells[i].center(width - 2) + "]"
        i = j + 1
    return row


def explain(vcn, spoke, layout, placed, reserved):
    print(f"VCN {vcn} ({vcn.num_addresses} addresses), {'spoke' if spoke else 'default'} mode, "
          f"reserved: {', '.join(map(str, reserved)) or 'none'}")
    for half in vcn.subnets(prefixlen_diff=1):
        names = [name for name, (_, h) in layout.items() if h == half]
        res = [("reserved", r) for r in reserved if r.overlaps(half)]
        print(f"\n{half} ({', '.join(names)})")
        header = "".join(".".join(str(col.network_address).split(".")[2:]).center(COLUMN)
                         for col in half.subnets(new_prefix=half.prefixlen + 3))
        print(f"{'':10}{header}")
        if res:
            print(f"{'reserved:':10}{ruler(half, res)}")
        print(f"{'default:':10}{ruler(half, [(n, layout[n][0]) for n in names])}")
        print(f"{'placed:':10}{ruler(half, [(n, placed[n]) for n in names] + res)}")
        for name in names:
            default, net = layout[name][0], placed[name]
            size = f"{net.num_addresses} addresses" + (f", about {net.num_addresses // 32} nodes" if name == "pod" else "")
            hit = [str(r) for r in reserved if default.overlaps(r)]
            took = [o for o in names if o != name and default.overlaps(placed[o])]
            why = ("kept its default" if net == default else
                   f"moved: its default {default} overlaps reserved {', '.join(hit)}" if hit else
                   f"moved: {', '.join(took)} took its default {default}")
            print(f"  {name + '_subnets':18}{str(net):18}{size:34}{why}")
    print()


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("vcn", type=ipaddress.ip_network, help="the VCN's CIDR, such as 10.65.16.0/20")
    parser.add_argument("--mode", choices=["default", "spoke"], default="default", help="subnet_split_mode")
    parser.add_argument("--reserved", type=ipaddress.ip_network, action="append", default=[],
                        help="a range to leave free; repeat for several")
    parser.add_argument("--explain", action="store_true", help="also print a map of both layouts")
    args = parser.parse_args()

    # oracle/vpc's own layout breaks below a /22: a /23 fails its control range, and a spoke
    # /24 overlaps control and service.
    if args.vcn.prefixlen > 22:
        sys.exit(f"the VCN {args.vcn} is smaller than the /22 oracle/vpc's layout needs")

    for r in args.reserved:
        if not r.subnet_of(args.vcn):
            sys.exit(f"reserved range {r} is outside the VCN {args.vcn}")

    layout = default_layout(args.vcn, args.mode == "spoke")
    placed = place(layout, args.reserved)
    if args.explain:
        explain(args.vcn, args.mode == "spoke", layout, placed, args.reserved)
    for name, (default, _) in layout.items():
        if placed[name] != default:
            print(f'{name}_subnets: ["{placed[name]}"]')


if __name__ == "__main__":
    main()
