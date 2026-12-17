# 0001 - Platform versions

Status: accepted (Phase 0)
Date: 2026-12-17
Host: Arch Linux, fish shell, Docker-compatible runtime, 12 GB RAM

Pin one compatible set and record it here. Do not mix examples from different releases.

| Component | Version | How installed |
|---|---|---|
| Go | go1.27.3 linux/amd64 | system (`/usr/bin/go`) |
| kubectl | v1.38.0 (client) | binary from dl.k8s.io into `~/.local/bin` |
| Kind | v0.33.0 | binary from GitHub releases into `~/.local/bin` |
| Kubernetes (Kind node) | v1.37.0 (`kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5`) | pulled by Kind |
| Kubebuilder | v4.16.0 (built against Kubernetes 1.37.0) | `go install sigs.k8s.io/kubebuilder/v4@latest`, copied to `~/.local/bin` |
| setup-envtest | latest at install time | `go install sigs.k8s.io/controller-runtime/tools/setup-envtest@latest`, copied to `~/.local/bin` |
| Docker (container runtime) | 29.9.2 | system |
| Git | 2.56.0 | system |
| Enforcing CNI | Calico v3.33.1 (kindnet does not enforce NetworkPolicy) | manifest from the Calico release, applied to Kind |

## Notes

- `pacman` mirrors were returning 404 for package files, so `kubectl` and `kind` were installed as user-space binaries instead of forcing a system upgrade.
- Client/server skew: kubectl v1.38 client against a v1.37 API server is one minor version - supported.
- `~/.local/bin` is the install location because `~/go/bin` is not on PATH.
- The Kind node image is pinned in `hack/kind-config.yaml`.
