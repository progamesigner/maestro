# Snapshot v2 performance

This comparison uses commit `93f036a` as the baseline and the snapshot
version 2 code as the candidate. Both ran on Linux amd64 with Go 1.27.5 and one Go CPU.
The [benchmarks](../internal/ensemble/bench_test.go) use an in-memory core.
They exclude external processes, the network and panel rendering.

The first ten rows show medians from five runs per build. Each benchmark
ran for 500 ms per sample. The last two rows use one run of 100 iterations
per build to keep the number of tasks identical. The table reports time
and bytes allocated per operation. Negative changes mean lower cost.

| Benchmark | Baseline µs | v2 µs | Time change | Baseline bytes | v2 bytes | Allocation change |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Snapshot/posts=100 | 398.5 | 310.0 | -22.2% | 141,397 | 58,924 | -58.3% |
| Snapshot/posts=10000 | 635.1 | 503.4 | -20.7% | 196,051 | 80,757 | -58.8% |
| ReadPost/posts=100 | 217.4 | 187.6 | -13.7% | 48,175 | 21,267 | -55.9% |
| ReadPost/posts=10000 | 449.6 | 368.4 | -18.1% | 102,780 | 43,096 | -58.1% |
| PostsSince/posts=100 | 225.0 | 193.2 | -14.1% | 53,528 | 23,139 | -56.8% |
| PostsSince/posts=10000 | 451.5 | 368.8 | -18.3% | 108,134 | 44,968 | -58.4% |
| Deliver/posts=100 | 671.1 | 540.4 | -19.5% | 117,156 | 57,935 | -50.5% |
| Deliver/posts=10000 | 676.5 | 533.3 | -21.2% | 123,881 | 58,589 | -52.7% |
| Token/posts=100 | 34.0 | 31.0 | -8.7% | 2,969 | 2,488 | -16.2% |
| Token/posts=10000 | 36.9 | 31.7 | -14.2% | 2,985 | 2,488 | -16.6% |
| TaskDone/tasks=100 | 2,444.2 | 2,048.9 | -16.2% | 373,760 | 237,992 | -36.3% |
| TaskDone/tasks=3000 | 4,090.2 | 3,457.5 | -15.5% | 646,370 | 415,684 | -35.7% |

For a separate peak memory check, each test process ran the first ten
cases with 100 iterations per case. Linux `wait4` reported median peak
resident memory of 12,128 KiB for the baseline and 11,452 KiB for v2
over five processes each. This includes the Go test harness.

Timing varies with host load. Use the [development commands](development.md#performance-checks)
to repeat the comparison. The baseline package has a different path.
