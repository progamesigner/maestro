# Maestro

Maestro lets you run several coding agents in [herdr](https://github.com/herdrdev).
They share a message board and a task list. Mention a player with `@name` to
send it work. You can coordinate the players yourself or let one of them
conduct the ensemble.

The first release, **0.1.0**, includes the Maestro panel and the `baton` CLI
for Linux and macOS on amd64 and arm64.

## Install from source

You need Go 1.27.5, Git, make and herdr with herdr-core. Make sure your login
shell can find `hc` and the agents you want to run, such as `claude` or `codex`.

```sh
make install
mkdir -p ~/.local/bin
cp mod/bin/baton-$(go env GOOS)-$(go env GOARCH) ~/.local/bin/baton
```

Add `~/.local/bin` to your login shell’s PATH and run `baton doctor`.

## Start a session

Open a herdr terminal in your repository. By default, agents share your
checkout and Maestro installs Git hooks to protect files that a player
has reserved. Review the [sandbox settings](docs/guide.md#agents-in-a-sandbox)
before starting an agent.

```sh
baton init --conductor claude --title "Checkout" --goal "Review the cart"
baton cue "@conductor Check how the cart handles an empty order"
baton status
baton read
```

The conductor can add players, up to four including itself by default.
Watch the panel or run `baton read` for questions addressed to `@you`.

For a decision, a player can offer choices with
`baton cue --option "Use a flag" --option "Wait" --recommend 1 -- @you Ship?`.
Press the option number in Focus or run `baton answer 10 1` for post #10.

The courier flags claimed tasks after 30 quiet minutes. Check Needs you
or `baton status` to ask for an update or reassign the task. If tracking
is off after an upgrade, restart the courier with the latest baton.

To set a reminder aside, select it and press `s`, then `1`, `2` or `3` for
15 minutes, an hour or a day. Blocked players stay visible.

Once you've saved the work, run `baton close --cleanup --stop`. It asks
before stopping agents it started and prints any worktree cleanup commands.

## Learn more

- [User guide](docs/guide.md) covers worktrees, leases, troubleshooting and cleanup.
- [Command reference](docs/cli.md) lists flags, environment variables and exit codes.
- [Development](docs/development.md) explains how to build and test Maestro.
- [Architecture](docs/design.md) and [panel design](docs/panel.md) describe storage, delivery and the [JSON contract](docs/snapshot.schema.json).

## License

Maestro is available under the [MIT License](LICENSE).
