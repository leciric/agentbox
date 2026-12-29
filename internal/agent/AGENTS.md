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

# Making a machine

`machine.go` makes an agent's machine, and says why its steps are in the order they are: Incus takes a
second for each proxy device it adds to a running machine, and runs nothing in one that is starting.
`timedincus_test.go` is a fake Incus with those rules and a real PC's delays, and

```bash
AGENTBOX_CREATE_TIMELINE=1 go test ./internal/agent -run TestCreateTimeline -v
```

prints where the time of a create goes on it, as `agentbox trace creates` does on a real one. A step
that is slow, or that the first turn doesn't need, belongs in `finishLater`.
