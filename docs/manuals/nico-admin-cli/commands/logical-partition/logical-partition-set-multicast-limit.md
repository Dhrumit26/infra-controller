# `nico-admin-cli logical-partition set-multicast-limit`

*[Network commands](../../network.md) › [logical-partition](./logical-partition.md) › **set-multicast-limit***

## NAME

nico-admin-cli-logical-partition-set-multicast-limit - Set the multicast
groups limit for new physical partitions

## SYNOPSIS

```text
nico-admin-cli logical-partition set-multicast-limit <--id>
[--rack] [--chassis-serial] [--limit] [--clear]
[-h|--help]
```

## DESCRIPTION

Set the multicast groups limit for new physical partitions of a logical
partition on one rack, or on one GPU chassis for hosts without a rack
ID. A host with a rack ID uses its rack's limit, never its chassis's; a
host whose rack or chassis has no limit gets the default. A physical
partition spanning several racks (a multi-rack NVLink domain) gets the
limit of the lowest rack ID that has one, racks before chassis serials.
Changing the limit of a rack that sorts after that one doesn't change
it; setting a limit on a rack that sorts before it does. Running
partitions keep their limit until recreated with `nvl-partition
recreate`.

## OPTIONS

`--id <ID>`

ID of the logical partition

`--rack <RACK>`

Rack whose physical partitions of this logical partition the limit
applies to. Use it for hosts that have a rack ID. Setting a limit fails
with NotFound unless the rack has a rack record or a machine in it

`--chassis-serial <CHASSIS_SERIAL>`

GPU chassis serial whose physical partitions of this logical partition
the limit applies to. Use it for hosts without a rack ID; hosts with one
use their rack's limit. Setting a limit fails with NotFound unless the
chassis has an NMX-C endpoint

`--limit <LIMIT>`

Multicast groups limit for physical partitions created from now on: a
multiple of 4, at most 1024. Running partitions keep their limit until
recreated with `nvl-partition recreate`

`--clear`

Remove the limit, so new physical partitions there get the default
limit. Works whether or not NICo still knows the rack or chassis

`-h, --help`

Print help (see a summary with '-h')

## Examples

```sh
nico-admin-cli logical-partition set-multicast-limit --id 12345678-1234-5678-90ab-cdef01234567 --rack rack-01 --limit 1020
nico-admin-cli logical-partition set-multicast-limit --id 12345678-1234-5678-90ab-cdef01234567 --chassis-serial 1821220000001 --limit 1020
nico-admin-cli logical-partition set-multicast-limit --id 12345678-1234-5678-90ab-cdef01234567 --rack rack-01 --clear
```

---

**Related:** [Network commands](../../network.md) · [CLI reference index](../../README.md)
