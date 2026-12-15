# Development

`baton` uses only the Go standard library and builds as a static binary for Linux and macOS:

```sh
CGO_ENABLED=0 go build ./cmd/baton
make test       # go vet, go test -race, and the panel's node tests
```

The panel's own tests run with `node --test 'mod/test/*.test.js'`. `mod/dev/fake-baton` stands in for `baton` while you work on the panel: link it as `mods/maestro/bin/baton`, then `fake-baton use busy|needs|longpost|overflow|hostile|empty` picks a fixture, `fake-baton say NAME "@you …"` posts as a player, and `fake-baton log` lists the actions the panel ran.

[docs/design.md](design.md) explains how `baton` stores the ensemble and talks to herdr-core, and how the tests run.

## Performance checks

Run each version on the same machine with an idle CPU. The benchmarks use an
in-memory core and report time, allocated bytes, allocation count and document
bytes read per operation. They exclude terminal startup and panel rendering.

```sh
go test ./internal/ensemble -run '^$' -bench 'Snapshot|ReadPost|PostsSince|Deliver|Token' -benchmem -cpu 1 -benchtime 500ms -count 5
go test ./internal/ensemble -run '^$' -bench TaskDone -benchmem -cpu 1 -benchtime 100x
```

See the [v2 benchmark results](performance.md) for a comparison with the previous version.

Use the same iteration count for task comparisons. Each iteration adds a task,
finishes it and reads a snapshot, so the data set grows during the test.

## End-to-end tests

```sh
go test -tags e2e ./e2e
```

The suite builds `baton` and a stand-in agent (`e2e/fakeagent`) once. Each test starts a herdr-core in its own `HC_SESSION`, with HOME and XDG folders in a temporary directory, and stops that core when the test ends. It then fails if any process of that core is still running. Every hc, baton and git call has a time limit, and each run first removes what an earlier, killed run left behind. The tests skip when `hc` is not on PATH. The core needs to create terminals, so the tests cannot run inside a sandbox that forbids that (such as an agent's bubblewrap sandbox).

The stand-in reports the OSC 7501 status written in its control file, such as `idle` or `blocked kind=permission msg=run npm test`. It works for a short turn on each input and echoes each line it gets as `> line`. `baton add --spawn` starts it under the names claude, codex, agy and pi: the test's login profile puts those names first on the core's PATH, so a real agent never starts.

To add a case, start from `ensemble(t)` in `e2e/baton_test.go`, or use the helpers in `e2e/harness_test.go`: `Start`, `Agent`, `Spawn` and `Set` for agents and their status; `Do`, `Try` and `Go` (in the background) for baton; `WaitScreen`, `WaitStatus` and `WaitState` to wait without sleeping; `Get` and `API` to ask the core directly; and `Repo` and `Git` for a repository. `TestCoreMatchesFake` checks the real core against what the in-memory fake assumes.
