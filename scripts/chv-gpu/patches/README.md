# Patches

Applied by the Dockerfile in name order, each directory to its project. Every Linux VM runs the
Cloud Hypervisor they make, with "GPU for agents" on or off.

## vhost/: rust-vmm's vhost crates at vhost-user-backend-v0.23.0 (vhost 0.17.0), as Cloud Hypervisor v54.2 uses them

Spectrum OS's `vhost.patch` (50.0-spectrum0), rebased from vhost-user-backend-v0.20.0:

- `0001-vhost_user-add-get_size-to-MsgHeader.patch`: applied as is.
- `0002-vhost-fix-receiving-reply-payloads.patch`: applied as is.
- `0003-vhost_user-add-shared-memory-region-support.patch`: crosvm's non-standard shared-memory
  messages: `GET_SHARED_MEMORY_REGIONS` (front end, 1004), `SHMEM_MAP` and `SHMEM_UNMAP` (back
  end, 1000 and 1001). v0.22 has since standardised its own `SHMEM_MAP`/`SHMEM_UNMAP` (9 and 10,
  with a different body, `VhostUserMMap`) and `GET_SHMEM_CONFIG` (44), which crosvm 18bc84d0
  doesn't speak. Those are left as they are; crosvm's are added beside them, renamed
  `CROSVM_SHMEM_MAP`/`CROSVM_SHMEM_UNMAP` and handled by new `crosvm_shmem_map`/`crosvm_shmem_unmap`
  methods. Only crosvm's always get a reply, as the patch had it.
- `0004-vhost_user-add-protocol-flag-for-shmem.patch`: the protocol bit (`0x8000_0000`) after
  v0.23's (`GPA_ADDRESSES`, and `SHMEM`, which v0.23 moved to bit 22).

Nothing in Cloud Hypervisor sends or accepts any of these but the GPU device, which only exists
with `--gpu`.

## cloud-hypervisor/: Cloud Hypervisor v54.2

Spectrum OS's `cloud-hypervisor.patch` (50.0-spectrum0), rebased from v50.0, and one backport:

- `0001-build-use-local-vhost.patch`: points the workspace at the patched vhost crates;
  `default-features = false` kept, as v54 has it.
- `0002-virtio-devices-add-a-GPU-device.patch`: `--gpu socket=…`, `ch-remote add-gpu`,
  `/vm.add-gpu`, and the vhost-user GPU device with its 8 GiB shared-memory BAR. Rebased onto
  v54's APIs: `GpuConfig` takes the flattened `PciDeviceCommonConfig` (`id`, `pci_segment`,
  `pci_device_id`) and Landlock rules as v54's `FsConfig` does; the device follows v54's
  `vhost_user/fs.rs` (`ActivationContext`, `VhostUserCommon` holding `VirtioCommon`,
  `spawn_worker`, `reset`, `connect_vhost_user` with the exit event, `ACCESS_PLATFORM` offered to
  the guest only); it is added beside the generic vhost-user device wherever both register; and
  `ActivateError::VhostUserGpuSetup` gets its own message, which had taken `CreateSeccompFilter`'s.
  Beyond the GPU, it changes `VirtioSharedMemoryList::region_list` from a `Vec` to a `BTreeMap`
  keyed by shmid, read only by the PCI transport and set only by the GPU device (virtio-fs's cache
  is always `None` in v54).
  The GPU worker's seccomp filter is ours: the patchset's had no `timerfd_create` and
  `timerfd_settime`, which reconnecting to the backend has taken since v52, so crosvm exiting under
  a running VM ended Cloud Hypervisor with SIGSYS, and every agent with it. With them the VM runs
  on without its GPU. `worker_filter_allows_reconnecting`, in `gpu.rs`, connects under the filter.
- `0003-vmm-vm-Don-t-hold-the-config-lock-while-resizing-mem.patch`: upstream's 70482f82
  (cloud-hypervisor#9201), as is: a memory resize and a device eject could deadlock, and
  AgentBox resizes the VM's memory all the time. It's in v55.0; drop it when moving there.

Spectrum's backport of upstream 57e766bd (no double activation with 2+ vCPUs, issue #7766) isn't
needed: it has been upstream since v52.0.

The binary is built as upstream's `cloud-hypervisor-static` is (`--all --release --features
mshv`, musl), with `CH_EXTRA_VERSION=agentbox-<hash of the build's inputs>`: it says `v54.2.0-agentbox-<hash>`.
`test/chv_args_test.sh` runs it and upstream's own v54.2 on AgentBox's VM's command line without
the GPU and checks they say the same.

## crosvm/: crosvm 18bc84d0, the commit Spectrum tested the patchset with

- `0001-gpu-render-node-parameter.patch`: ours, not upstream (crosvm's main has no equivalent). A
  `render-node` key in `device gpu --params`, added as a GPU path for rutabaga, which hands its fd
  to virglrenderer (`get_drm_fd`). Without it virglrenderer renders GL on the first
  `/dev/dri/renderD*` that `readdir` returns: on a machine with an integrated and a discrete GPU,
  the integrated one. crosvm runs with `"surfaceless": false` too, since a surfaceless EGL
  display is Mesa's default device whatever the fd.

- `0002-vhost-user-gpu-poll-the-renderer.patch`: ours, not upstream (crosvm's main doesn't have it
  either). The vhost-user GPU backend never polled virglrenderer's poll descriptor, which the
  in-process device does (`WorkerToken::VirtioGpuPoll`). With async fence callbacks, a fence while
  a GL query is pending waits for that poll, so the first fence after a query never signalled, and
  no fence after it did either. The patch adds a platform worker that calls `event_poll` whenever the
  descriptor is readable, on the backend's executor thread as the control queue's worker runs.

## virglrenderer/: virglrenderer 1.2.0

- `0001-venus-render-node.patch`: ours. `VKR_RENDER_NODE` in the render server's environment (it
  inherits crosvm's) holds Venus to that render node's GPU: the instance lists only the physical
  devices whose `VK_EXT_physical_device_drm` render node it is, and `vkEnumeratePhysicalDeviceGroups`
  only the groups made wholly of those, since a group with another device in it fails vkr's lookup of
  its handles. When no device matches (a driver without the extension), the filter is off and the
  render server logs it. Mesa's device-select layer can't do this in the render server: there it
  makes `vkEnumeratePhysicalDeviceGroups` fail.

## rutabaga_gfx/: the crates.io crate rutabaga_gfx 0.1.75, which crosvm renders with

Fetched at the version and checksum crosvm's Cargo.lock pins, then used from a path, with cargo
offline from there.

- `0001-accept-render-node-gpu-paths.patch`: ours. `is_valid_gpu_path` checked
  `Path::starts_with("/dev/dri/renderD")`, which compares whole components, so no render node was
  ever accepted and `get_drm_fd` always fell back to virglrenderer's own pick. The patch compares
  the path as a string (with a unit test the build runs, `test/render-node-path.sh`), and logs the
  path it takes (`virglrenderer: using GPU path …`), or that there was none. Confirmed on the
  user's RX 6750 XT: GL and Venus both on it.

## Moving to a newer Cloud Hypervisor

1. Clone it and rust-vmm/vhost at the tags it uses (its `Cargo.toml`). Apply each series to the tag
   it's for now and `git rebase --onto` the new one: `git am -3` on the new tag has no blobs to
   merge with. v50 → v53 had 55 conflict hunks in the GPU commit, nearly all of them a new
   upstream device (the generic vhost-user one) registered where the GPU one is; v53 → v54 had 6, in
   import lists and error enums. Both changed the devices' API, which means porting `gpu.rs` after
   `git diff <old> <new> -- virtio-devices/src/vhost_user/fs.rs`, its seccomp filter included
   (`seccomp_filters.rs`), and adding `gpu` wherever `VmConfig`'s vhost-user devices are listed.
2. `cargo clippy`, and `cargo test -p vmm -p virtio-devices -p cloud-hypervisor` (the tests that
   need `/dev/kvm` fail without it, as upstream's do).
3. Read the release notes of every version in between for changed defaults and removed options, and
   compare `vmm/src/config.rs`'s parsers for the options `chArgs` gives. A default that AgentBox
   needs goes on the command line by name, and the build pinned until then must take it too: `main`
   runs that one until the pin moves. v54 turned off nested virtualization and the network card's
   offloads, and refuses a disk with no `image_type`. v55 needs a host kernel of 6.8 or newer,
   which Debian 12 (6.1) and Ubuntu 22.04 (5.15) don't have.
4. `git format-patch` into these directories, bump `CHV_VERSION` in `versions.env`, run `build.sh`
   and `test/chv_args_test.sh` here, and `try.sh` on a machine with KVM and a GPU. Merged, the
   Cloud Hypervisor workflow publishes the build and opens the pull request that pins it.
5. Watch upstream for the GPU: if crosvm moves to the standard vhost-user shared-memory messages,
   or Cloud Hypervisor grows them, `vhost/0003` and most of `0002` can go.

LICENSES/ holds the licences Spectrum's patches carry (Apache-2.0, and Google's BSD-3-Clause
for the parts from crosvm).
