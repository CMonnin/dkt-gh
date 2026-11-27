# dkt-gh

A [dkt](https://github.com/CMonnin/dkt) inbox plugin for GitHub notifications. It lists your unread notifications in dkt's inbox, and marks them done on GitHub when you turn one into a task or dismiss it.

## Install

```
go install github.com/CMonnin/dkt-gh/cmd/dkt-gh@latest
```

Put `dkt-gh` on your `PATH` next to `dkt`, then enable it in dkt's `config.toml`:

```toml
inbox = ["gh"]
```

## Auth

dkt-gh uses the first of `GH_TOKEN`, `GITHUB_TOKEN` and `gh auth token`. Fine-grained personal access tokens can't read notifications: use `gh auth login`, or a classic token with the `notifications` scope.

## Groups

Optional: `$DKT_CONFIG_DIR/plugins/gh/config.toml`. Groups are shown top to bottom. A notification goes in the first group that lists its reason. Reasons no group lists go in the first group with `reasons = []`, or in the last group if there's none. Without the file:

```toml
[[group]]
name    = "Needs you"
reasons = ["review_requested", "assign", "mention", "team_mention"]

[[group]]
name    = "Your stuff"
reasons = ["author", "comment"]

[[group]]
name    = "FYI"
reasons = []

[[group]]
name    = "CI"
reasons = ["ci_activity"]
```

## Commands

dkt runs these itself; they also work by hand, as `dkt gh …`.

| Command | Does |
|---|---|
| `inbox [--cursor C]` | Prints unread notifications in dkt's plugin protocol. |
| `act <id> d` | Marks the notification done. |
| `act <id> u` | Unsubscribes from the thread, then marks it done. |
| `linked <id> <task-id>` | Marks the notification done: it's a dkt task now. |
| `version` | Prints the version. |

The protocol is described in dkt's `docs/reference/plugin-protocol.md`.
