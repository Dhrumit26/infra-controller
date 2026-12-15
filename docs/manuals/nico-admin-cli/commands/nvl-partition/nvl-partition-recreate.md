# `nico-admin-cli nvl-partition recreate`

*[Hardware commands](../../hardware.md) › [nvl-partition](./nvl-partition.md) › **recreate***

## NAME

nico-admin-cli-nvl-partition-recreate - Recreate a partition so it gets
its logical partition's current multicast groups limit (disruptive)

## SYNOPSIS

```text
nico-admin-cli nvl-partition recreate <--id> <--confirm>
[-h|--help]
```

## DESCRIPTION

Recreate a partition so it gets its logical partition's current
multicast groups limit (disruptive). The partition monitor removes the
partition's GPUs from it and creates a new partition at the limit for
its hosts' rack, or GPU chassis for hosts without a rack ID (see
`logical-partition set-multicast-limit`). A partition spanning several
racks gets the limit of the lowest rack ID that has one. Changing the
limit of a rack that sorts after that one leaves the recreated
partition's limit unchanged, while its GPUs still lose NVLink
connectivity until the new partition is created; setting a limit on a
rack that sorts before it changes the limit.

## OPTIONS

`--id <ID>`

ID of the physical NVLink partition

`--confirm`

Confirm the disruption: the partition's GPUs lose NVLink connectivity
until the partition monitor has created the new partition. If the NVLink
domain can't grant the logical partition's limit, no new partition is
created until the limit is lowered

`-h, --help`

Print help (see a summary with '-h')

## Examples

```sh
nico-admin-cli nvl-partition recreate --id 12345678-1234-5678-90ab-cdef01234567 --confirm
```

---

**Related:** [Hardware commands](../../hardware.md) · [CLI reference index](../../README.md)
