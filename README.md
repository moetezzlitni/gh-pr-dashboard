# gh-pr-dashboard

> Review GitHub pull requests without leaving your terminal.

`gh-pr-dashboard` brings your requested reviews, your open pull requests, and their CI checks into one keyboard-driven view. It uses the GitHub CLI's existing login, so there are no tokens to copy or config files to maintain.

![Build status](https://github.com/moetezzlitni/gh-pr-dashboard/actions/workflows/ci.yml/badge.svg?branch=main)

## Why

Switching between repositories to find reviews and check statuses interrupts review work. This dashboard gives you one place to scan your queue, inspect a patch, and leave a review.

## Features

- **Two queues:** pull requests waiting for your review and pull requests you opened.
- **CI summary:** passing, running, failing, or no checks for each pull request.
- **Patch view:** open the unified diff in the terminal with added and removed lines highlighted.
- **Review actions:** approve, request changes, or leave a review comment. The app asks you to confirm before it submits anything.
- **Browser handoff:** open the selected pull request in your browser when you need full GitHub context.
- **Search:** filter the current queue by repository, title, or author.

## Preview

```text
gh-pr-dashboard  Review requested  ·  My PRs: tab

› moetezzlitni/Nebula  Fix camera controls on touch screens
  #42 · @moetezzlitni · passing · updated 2h ago
  acme/api  Add retry handling for provider timeouts
  #108 · @sam-dev · running · updated 4h ago

enter: details  ·  o: browser  ·  ctrl+r: refresh  ·  tab: switch queue  ·  q: quit
```

## Install

### Requirements

- Go 1.24 or newer.
- [GitHub CLI](https://cli.github.com/) installed and authenticated with access to the repositories you review.

Authenticate once:

```sh
gh auth login
```

Then install the command:

```sh
go install github.com/moetezzlitni/gh-pr-dashboard/cmd/gh-pr-dashboard@latest
```

Run it:

```sh
gh-pr-dashboard
```

For local development:

```sh
git clone https://github.com/moetezzlitni/gh-pr-dashboard.git
cd gh-pr-dashboard
go run ./cmd/gh-pr-dashboard
```

## Keys

| Key | Action |
| --- | --- |
| `↑` / `↓`, `j` / `k` | Move through pull requests |
| `/` | Filter the current queue |
| `tab` | Switch between requested reviews and your PRs |
| `enter` | Show pull request details |
| `d` | Load and scroll the patch |
| `a` | Start an approval, then confirm with `y` |
| `x` | Write a change request, then confirm before sending |
| `c` | Write a review comment, then confirm before sending |
| `o` | Open the pull request in your browser |
| `ctrl+r` | Refresh both queues |
| `esc` | Return to the previous view or cancel an action |
| `q` | Quit |

## How it works

The app asks `gh auth token` for the token managed by GitHub CLI, then calls GitHub's REST API directly. It searches for the two queues, fetches each pull request's head commit and check runs, and requests a diff only when you open it. Check lookups run concurrently with a small limit.

```mermaid
flowchart LR
    User --> TUI[Bubble Tea dashboard]
    TUI --> CLI[GitHub CLI token]
    CLI --> API[GitHub REST API]
    API --> Q1[Review requested queue]
    API --> Q2[My open pull requests]
    API --> Checks[Commit check runs]
    TUI --> Review[Confirmed review submission]
```

Tokens are not written to disk or printed by the app. Review actions use the permissions already granted to GitHub CLI; the app displays a confirmation prompt before sending each review.

## Development

```sh
go test ./...
go vet ./...
go build ./cmd/gh-pr-dashboard
```

GitHub Actions runs formatting checks, tests, vet, and a build on pushes and pull requests to `main`.

## Current scope

- GitHub.com is supported. GitHub Enterprise hosts are not supported yet.
- Each queue loads up to 50 recently updated pull requests.
- Check summaries use the first 100 check runs for each head commit.
- Review actions require a GitHub CLI login that can access the repository and submit reviews.
- Approval, change requests, and comments are review-level actions; inline diff comments are not available yet.

## Contributing

Bug reports, feature ideas, and pull requests are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md) and the [Code of Conduct](CODE_OF_CONDUCT.md).

## License

MIT. See [LICENSE](LICENSE).

