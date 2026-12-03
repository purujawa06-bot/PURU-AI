---
name: PURU Workflow
description: Implement, fix, release, and monitor PURU-AI changes. Use when asked to work on this repo, ship a fix/feature, push a release, or monitor GitHub Actions/GHCR.
---

# PURU-AI Workflow

## Default execution rule

When the user asks to implement/fix/release in this repo:

- **Do not run local tests/checks/builds** (`go test`, `go vet`, `go build`, cross-builds) unless the user explicitly asks.
- **Use GitHub Actions as verification**. Rely on the Release workflow's `verify` job.
- `gofmt -s -w .` is allowed for formatting touched Go files.
- Do not push version tags unless the user asked to release, or the task explicitly includes release.

## Implement

1. Read relevant code, follow `AGENTS.md` and existing patterns.
2. Make focused changes; preserve backward compatibility for config/history/goal state.
3. `gofmt -s -w .` on changed Go files.
4. Commit with a clear message.

## Release

1. Confirm latest tag: `git tag --sort=-v:refname | head -5`.
2. Bump patch/minor appropriately (usually patch for fixes).
3. Push `main`, create tag `vX.Y.Z`, push tag:
   ```bash
   git push origin main
   git tag vX.Y.Z
   git push origin vX.Y.Z
   ```
4. If a release tag must be moved after a fix, use `git tag -fa vX.Y.Z -m "vX.Y.Z" && git push origin vX.Y.Z --force` only when necessary.

## Monitor

1. Find run:
   ```bash
   gh run list --workflow release.yml --limit 3
   ```
2. Watch until complete:
   ```bash
   gh run watch <run-id> --exit-status
   ```
3. Report job conclusions (verify, build-binaries, docker, github-release, npm-publish).
4. Confirm GHCR image/digest from docker job logs:
   ```bash
   gh run view <run-id> --json jobs --jq '.jobs[] | select(.name=="docker") | .databaseId'
   gh run view <run-id> --job <docker-job-id> --log | grep -i "ghcr.io\\|digest\\|vX.Y.Z"
   ```

## Reporting evidence

When reporting completion, include:
- Commit SHA(s) and tag.
- Release run URL and job statuses.
- GHCR image tags and digest.
- Any failure, fix commit, and rerun.