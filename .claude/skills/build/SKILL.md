---
name: build
description: Build the infrastructure agent binaries for the current OS or cross-compile for Linux, macOS, and Windows. Use for /build or when checking that a change compiles on every platform.
---

# Build

```bash
make compile                                   # all cmd/ packages, current OS
make dist-for-os GOOS=linux GOARCH=amd64       # binaries in dist/
make debug-for-os GOOS=linux                   # with debug symbols
```

Binaries: `newrelic-infra` (agent), `newrelic-infra-service` (parent service), `newrelic-infra-ctl` (troubleshooting).

## Check every platform compiles (fast, ~20s per OS)

Platform files (`_linux.go`, `_darwin.go`, `_windows.go`, `_<os>_<arch>.go`) are only compiled for their target. After touching platform code or shared types they use:

```bash
for os in linux darwin; do            # add windows when you touched *_windows.go
  GOOS=$os GOARCH=amd64 go test -tags=slow -exec=/usr/bin/true -run '^$' ./pkg/... ./cmd/... ./internal/... ./test/... || echo "FAILED: $os"
done
```

That also compiles the tests without running them. Use `GOARCH=amd64` for Windows: some files are `_windows_amd64.go` only.

## Notes

- Dependencies are Go modules; `vendor/` is gitignored. Ask before `go get` (it changes `go.mod`).
- Version info is injected via `-ldflags` in `build/build.mk`; don't hard-code it.
- Windows version resources: regenerate with `go generate ./cmd/...`, don't hand-edit.
