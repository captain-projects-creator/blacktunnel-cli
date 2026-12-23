# BLACKTUNNEL CLI

`blacktunnel` gives a web app running on your computer a public HTTPS URL:

```text
$ blacktunnel http 5173
BLACKTUNNEL

Starting tunnel...

Local:
http://localhost:5173

Public:
https://abc12345-t.blacktunnel.online

Status:
ONLINE

Press CTRL+C to stop.
```

Visitors reach BLACKTUNNEL's gateway, and this agent forwards each request to your local port over one
encrypted connection. WebSockets and Vite hot reload work. Only loopback destinations (`localhost`,
`127.0.0.1`, `::1`) are allowed.

This repository is the open-source **client** (Apache-2.0). The hosted service it connects to
(`wss://connect.blacktunnel.online`) is operated by BLACKTUNNEL; you need a free account and an auth token
from https://app.blacktunnel.online.

## Install

Download a release from https://blacktunnel.online/download/ or from
https://github.com/captain-projects-creator/blacktunnel-cli/releases.
Each release lists SHA-256 checksums. Windows releases are Authenticode-signed once code signing is active
(see [CODE_SIGNING_POLICY.md](CODE_SIGNING_POLICY.md)); check with
`Get-AuthenticodeSignature .\blacktunnel-windows-amd64.exe`.

```bash
blacktunnel login          # paste your auth token (hidden input)
blacktunnel http 5173      # share a port
blacktunnel list           # tunnels started on this machine
blacktunnel stop --all
blacktunnel help
```

Docs: https://blacktunnel.online/docs/

## Code signing

Windows releases are to be code-signed through the SignPath Foundation program:
Free code signing provided by [SignPath.io](https://about.signpath.io), certificate by [SignPath Foundation](https://signpath.org).
**Status: applied for. Current releases are not code-signed.** See [CODE_SIGNING_POLICY.md](CODE_SIGNING_POLICY.md).

## Build from source

Requires the Go version in `cli/go.mod`. Build from a clone (the Go module path is `github.com/blacktunnel/cli`,
so `go install` by repository URL is not supported).

```bash
cd cli && go vet ./... && go test ./... && cd ..
scripts/build-cli.sh 0.1.0 dist      # all five targets + BUILDINFO + UNSIGNED-SHA256SUMS
```

## Reproducible builds

Builds use `-trimpath -buildvcs=false` and no cgo, so the same source, version and Go toolchain give
byte-identical binaries. To check a release, rebuild it with the values from its `BUILDINFO`:

```bash
BLACKTUNNEL_COPYRIGHT_YEAR=<copyright_year> BLACKTUNNEL_DEFAULT_GATEWAY=<default_gateway> \
  scripts/build-cli.sh <version> rebuilt
diff rebuilt/UNSIGNED-SHA256SUMS <release>/UNSIGNED-SHA256SUMS
```

`UNSIGNED-SHA256SUMS` holds the hashes **before** signing; the published Windows exe differs only by its signature.

## Layout

| Path | What |
|---|---|
| `cli/` | the agent (Go module `github.com/blacktunnel/cli`) |
| `gateway/pkg/protocol` | wire protocol shared with the gateway |
| `gateway/pkg/wsmux` | stream multiplexing (yamux) over WebSocket |
| `scripts/build-cli.sh` | release build |
| `.github/workflows/` | CI, and the release pipeline that signs through SignPath |

## Security

Report vulnerabilities privately: see [SECURITY.md](SECURITY.md).

## License

Apache License 2.0, see [LICENSE](LICENSE). Third-party modules keep their own licenses (see [NOTICE](NOTICE)).
