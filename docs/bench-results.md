# ED2 Delivery 1 — experiment results

- command: `ed2bench --seed 42 --tmp /tmp`
- seed: 42, scale: 1
- go: go1.24.7, linux/amd64, 4 CPUs
- date: 2026-10-19

## 1. Throughput by key distribution

50000 keys, 200000 PUTs then 200000 GETs per distribution, values 256 B, fsync every 1000 writes.

| distribution | PUT ops/s | GET ops/s |
|---|---:|---:|
| uniform | 302249 | 310489 |
| sequential | 271574 | 707359 |
| reverse | 304690 | 556152 |
| zipf | 329424 | 575763 |
| hotspot | 292962 | 632391 |

## 2. fsync policy (ADR 0002)

| fsync policy | PUT ops/s |
|---|---:|
| every write | 3306 |
| every 100 writes | 116359 |
| every 1000 writes | 345289 |
| only on close | 469475 |

## 3. Recovery time vs. log size

1 KiB values over 100k keys; time for `Open` to scan the log and rebuild the index.

| log size | records | recovery time | MB/s |
|---:|---:|---:|---:|
| 65 MiB | 65536 | 0.04 s | 1464 |
| 260 MiB | 262144 | 0.22 s | 1200 |
| 1041 MiB | 1048576 | 0.84 s | 1238 |

## 4. RAM and disk

| scenario | keys live | values written | disk | live heap |
|---|---:|---:|---:|---:|
| load only, 128 B values | 1000000 | 1000000 | 138 MiB | 80.0 MiB |
| load only, 64 KiB values | 4000 | 4000 | 250 MiB | 0.5 MiB |
| 100x overwrite of 10k keys | 10000 | 1000000 | 138 MiB | 0.7 MiB |
| overwrite + delete all | 0 | 1000000 | 138 MiB | 0.7 MiB |

The last two rows show the known limitation: without compaction the log keeps every overwritten value and tombstone (see docs/REPORT.md).
