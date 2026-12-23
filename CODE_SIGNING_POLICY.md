# Code signing policy

Free code signing provided by [SignPath.io](https://about.signpath.io), certificate by [SignPath Foundation](https://signpath.org).

Status: **applied for, not yet active.** Until this line says otherwise, releases are not code-signed.

## What is signed

Only the Windows executable `blacktunnel-windows-amd64.exe`, built by the release workflow
(`.github/workflows/release.yml`) on GitHub-hosted runners from a tagged commit of this repository.
Nothing built outside that workflow is signed.

## Team roles

| Role | Members |
|---|---|
| Committers and reviewers | `captain-projects-creator` |
| Approvers | `captain-projects-creator` |

Every signing request is approved manually by an approver in SignPath. All team members use multi-factor
authentication for GitHub and SignPath.

## Release process

1. A version tag (`vX.Y.Z`) is pushed.
2. The workflow runs `go vet` and `go test`, then `scripts/build-cli.sh`, which is reproducible.
3. The unsigned Windows exe is uploaded as a workflow artifact and submitted to SignPath.
4. An approver approves the signing request.
5. The workflow verifies the signature (`Get-AuthenticodeSignature` must report `Valid`, with a timestamp)
   and publishes the release with SHA-256 checksums, `BUILDINFO` and `UNSIGNED-SHA256SUMS`.

## Privacy policy

This program will not transfer any information to other networked systems unless specifically requested by
the user or the person installing or operating it. When you run `blacktunnel login` or `blacktunnel http`,
it connects to the BLACKTUNNEL gateway you configured (by default `wss://connect.blacktunnel.online`) to
authenticate your token and carry the traffic of the tunnel you started. See
https://blacktunnel.online/security/ for what the service records.
