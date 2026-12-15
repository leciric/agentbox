# Testing against a real daemon

An agent's own machine has no Incus, so image builds, devices and networking can only be unit-tested
there, against fakes. **Nesting** gives an agent a real Incus of its own:

- `agentbox image build --incus` adds Incus to the base image (`image.Components.Incus`), off by default.
- A project turns it on with `PATCH /v1/projects/<name>` (`Project.Nesting`), in the app under the
  project's Settings, "Testing AgentBox itself"; refused unless the base image has Incus.
- New agents of that project get it set up (`agent.Manager.EnsureNesting`,
  `internal/agent/nesting.go`): a `dir` storage pool and the bridge `10.88.8.1/24`, which can't clash
  with the host's 10.8.8.0/24. No `/dev/kvm`: containers only.
- Inside, `go test -tags integration ./internal/incus/...`, `sudo agentbox host setup` (idempotent),
  and `agentbox image build` then `agentbox create` work as on a real host.
