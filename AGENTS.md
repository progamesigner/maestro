# Working on Maestro

Maestro lets one person lead several coding agents in herdr. The agents share a board of posts and tasks, everyone uses the `baton` CLI, and a panel shows the person what needs them. Read README.md for what it promises, then docs/design.md for how a post is stored and delivered.

## What good work looks like here

- A post or a task is often the only record of what one agent asked of another, so losing one, or typing it into the wrong terminal, is the worst failure. When you touch a write or delivery, work out what a crash or a second `baton` halfway through would leave behind. A post may arrive twice, but it must arrive.
- The person can always see and take over. Agents and the courier run in ordinary herdr terminals. Maestro never types into an agent that waits on a prompt and never answers one, and whatever the conductor may do, the person may do too.
- A sender's name is only what the sender claims. Treat stored text as untrusted wherever it is printed, typed into a terminal or drawn in the panel.
- Maestro writes hooks, worktrees, labels and the panel's folder into other people's setups. Each has a command that removes only what Maestro added, listed under "Cleaning up" in docs/guide.md.
- Agents read `baton`'s output in the middle of a task, so a message says what happened and what to run next.

## How to know a change is right

- CI runs `gofmt -l .`, `go vet ./...`, `go test -race -count=3 ./...`, `node --test 'mod/test/*.test.js'` and `make dist`. `make test` runs the middle three once.
- For a bug, first write a test that fails because of it. Delivery, leases and the log have property tests beside the code, and a new race belongs there.
- Unit tests use an in-memory copy of herdr-core. When you rely on something the core does, check a real one with `go test -tags e2e ./e2e`, which CI does not run. Each of those tests starts a core in its own `HC_SESSION` with temporary HOME and XDG folders, and fails if a process outlives it. Do the same by hand, so the person's running session is never touched and nothing stays on the machine.
- `baton`'s JSON is a contract with the panel. The tests hold docs/snapshot.schema.json, testdata/snapshot.json and the fixtures in mod/dev to each other, so change them together.

## Writing the documentation

- When a person or an agent would see a difference, update the page in docs/ in the same change. The table in README.md lists the pages by task.
- Say what Maestro does not guarantee as plainly as what it does. Leases catch an agent's mistakes and cannot stop one that means to get around them.
- Examples use invented names, repositories and posts.
