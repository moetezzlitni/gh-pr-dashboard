# ADR 0001: Use GitHub REST API with GitHub CLI authentication

- Status: accepted
- Date: 2026-12-07

## Context

The dashboard needs to find pull requests, summarize checks, fetch patches, and submit review-level actions. The project should avoid asking users to copy tokens into configuration or maintain a second authentication flow.

## Decision

Use GitHub's REST API with the token returned by `gh auth token`. Keep the request layer small and use Go's standard `net/http` package. Run check lookups concurrently with a fixed limit.

## Consequences

- Users sign in once with GitHub CLI and can reuse its repository permissions.
- The app can support its current features without a generated API client.
- GitHub.com is supported first; enterprise-host selection and API host discovery remain future work.
- Search results and check runs are bounded to avoid unbounded API calls.

