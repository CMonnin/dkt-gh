# dkt-gh

A [dkt](https://github.com/CMonnin/dkt) inbox plugin for GitHub. It lists your unread notifications in dkt's inbox, and marks them done on GitHub when you turn one into a task or dismiss it. It also lists open work you owe (issues and PRs assigned to you, review requests, and your own open issues and PRs) until each is a dkt task or hidden.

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

## Owed work

Also in `config.toml`:

```toml
owed = ["assigned", "review_requested", "authored_prs", "authored_issues"]  # the default
owed_poll_s = 300
```

| List | Search |
|---|---|
| `assigned` | `is:open archived:false assignee:@me` |
| `review_requested` | `is:open is:pr archived:false user-review-requested:@me` |
| `authored_prs` | `is:open is:pr archived:false author:@me` |
| `authored_issues` | `is:open is:issue archived:false author:@me` |

GitHub's search API has no ETag and allows 30 requests a minute, so results are cached in `plugins/gh/owed.json` and refreshed every `owed_poll_s` seconds. If a search fails, the last results are used. `owed = []` turns owed work off.

Owed items can't be dismissed: they come back while they're open. Make them a task, or hide them in dkt (`h`). An owed item with an unread notification shows once.

## Commands

dkt runs these itself; they also work by hand, as `dkt gh …`.

| Command | Does |
|---|---|
| `inbox [--cursor C]` | Prints unread notifications in dkt's plugin protocol. |
| `act <id> d` | Marks the notification done. Refuses owed work (`open:` IDs). |
| `act <id> u` | Unsubscribes from the thread, then marks it done. |
| `linked <id> <task-id>` | Marks the notification done: it's a dkt task now. Does nothing for owed work. |
| `version` | Prints the version. |

The protocol is described in dkt's `docs/reference/plugin-protocol.md`.
