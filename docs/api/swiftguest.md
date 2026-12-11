# SwiftGuest

A SwiftGuest is **one VM instance**. It boots via disk boot (using SwiftImage), kernel boot (using SwiftKernel), or a blank root disk (UEFI firmware on an empty disk, for guests that install their own OS). The `imageRef`, `kernelRef` and `blankRootDisk` fields are mutually exclusive. GPU passthrough is available via `gpuProfileRef` (combinable with `imageRef` but not `kernelRef`).

**API:** `swift.kubeswift.io/v1alpha1` · **Short name:** `sg`

## Operator workflow

### Disk boot

1. Ensure SwiftImage exists and is `phase=Ready` (import can take 5–15 min).
2. Apply `config/rbac/` in the namespace (required for swiftletd status patching).
3. Create SwiftGuest with `imageRef`; controller creates pod; swiftletd launches Cloud Hypervisor.

### Kernel boot

1. Label nodes with `kubeswift.io/kernel-node=true`.
2. Ensure SwiftKernel exists and is `phase=Ready`.
3. Apply `config/rbac/` in the namespace.
4. Create SwiftGuest with `kernelRef`; controller creates pod with hostPath volume and nodeSelector.

### Blank root disk boot

1. Make sure the guest can reach a network boot server (DHCP + PXE/iPXE), or attach an installer another way.
2. Create SwiftGuest with `blankRootDisk: {}`; the controller creates an empty root disk PVC, prepares it with a one-shot Job, then starts the launcher.
3. The firmware finds no bootable disk and falls through to PXE on the guest's NICs. Once the OS is installed, the guest boots it from the disk.

### GPU boot

1. Label GPU nodes with `kubeswift.io/gpu-node=true` and deploy Discovery DaemonSet.
2. Create SwiftGPUProfile describing GPU requirements.
3. Create SwiftGuest with `imageRef` + `gpuProfileRef`.
4. SwiftGPU controller allocates GPUs (sets `GPUAllocated=True`), then SwiftGuest controller creates pod with VFIO devices.

## Spec

| Field | Required | Description |
|-------|----------|-------------|
| `imageRef.name` | Yes* | SwiftImage name (same namespace) — disk boot |
| `kernelRef.name` | Yes* | SwiftKernel name (same namespace) — kernel boot |
| `blankRootDisk` | Yes* | Boot UEFI firmware from a new, empty root disk (`{}`). Size from the class `rootDisk.size`, PVC settings from `storage`; with no storage class set, the cluster default class is used |
| `boot.device` | No | `Disk` (default) or `Network`: the first boot device at the next launcher start. See **Boot device and reboot policy** |
| `boot.rebootPolicy` | No | `Reset` (default) resets the VM in place on a guest reboot; `Terminate` ends the launcher and starts a new one from the current spec |
| `kernelCmdline` | No | Kernel command line override (kernel boot only); overrides SwiftKernel default |
| `guestClassRef.name` | Yes | SwiftGuestClass name (cluster-scoped) |
| `seedProfileRef.name` | No | SwiftSeedProfile for cloud-init (disk boot only) |
| `gpuProfileRef.name` | No | SwiftGPUProfile for GPU passthrough. Valid with `imageRef` only (not `kernelRef`). |
| `dataDiskRef.name` | No | Singular shorthand: one SwiftImage attached as a secondary VM disk. Equivalent to a single `dataDiskRefs[]` `imageRef` entry named `data`. |
| `dataDiskRefs[]` | No | Secondary data disks (blank, image-backed, or attached PVC). See **[Data disks](data-disks.md)**. |
| `runPolicy` | No | `Running` (default), `Stopped`, `RestartOnFailure`, `Always` |

*Exactly one of `imageRef`, `kernelRef`, `cloneFromSnapshot` or `blankRootDisk` must be set. `gpuProfileRef` can combine with `imageRef` but not `kernelRef` or `blankRootDisk`. `blankRootDisk` cannot use a `sharedBaseDisk` class. Data disks are independent and work with any boot path.

> **For an empty volume, use a blank data disk — not an OS image.** The #1
> data-disk case ("give me a blank 100Gi volume for my database") is a
> `dataDiskRefs[].blank` entry: the controller provisions a guest-owned, sized,
> Block PVC and the guest formats it. Do **not** point an *image-backed* data
> disk (`dataDiskRef` / `dataDiskRefs[].imageRef`) at a bootable OS image: its
> partition/filesystem UUIDs collide with the root disk's and the guest mounts a
> mix of partitions from both, corrupting the boot. Full reference (blank,
> image-backed, attached-PVC, device-letter caveat): **[Data disks](data-disks.md)**.

### Disk boot example

```yaml
apiVersion: swift.kubeswift.io/v1alpha1
kind: SwiftGuest
metadata:
  name: my-guest
  namespace: default
spec:
  imageRef:
    name: ubuntu-noble
  guestClassRef:
    name: default
  seedProfileRef:
    name: minimal
  runPolicy: Running
```

### Kernel boot example

```yaml
apiVersion: swift.kubeswift.io/v1alpha1
kind: SwiftGuest
metadata:
  name: faas-test
  namespace: default
spec:
  kernelRef:
    name: faas-minimal
  guestClassRef:
    name: default
  kernelCmdline: "console=ttyS0 root=/dev/ram0 rdinit=/init"
  runPolicy: Running
```

### Blank root disk example

```yaml
apiVersion: swift.kubeswift.io/v1alpha1
kind: SwiftGuest
metadata:
  name: pxe-host
  namespace: default
spec:
  blankRootDisk: {}
  guestClassRef:
    name: default
  storage:
    volumeMode: Filesystem
  interfaces:
  - name: provisioning
    networkRef:
      name: provisioning
    mac: "52:54:00:00:10:01"
  runPolicy: Running
```

### Boot device and reboot policy

`spec.boot` controls the UEFI firmware boot of a disk-boot guest on Cloud Hypervisor (`imageRef` or `blankRootDisk`;
not with `kernelRef`, `cloneFromSnapshot` or GPU passthrough). The launcher reads it when it starts.

- `device: Disk` (default): the firmware boots the root disk and falls through to PXE on the NICs when the disk has no
  OS, so a `blankRootDisk` guest PXE boots without any setting.
- `device: Network`: the launcher attaches a small read-only iPXE disk ahead of the root disk, so iPXE runs first even
  when the root disk holds an OS. iPXE DHCPs on the guest's NICs and chains whatever the network serves. x86_64 only.
- `rebootPolicy: Terminate`: a guest-initiated reboot ends the launcher instead of resetting the VM in place, and the
  controller starts a new launcher right away (no backoff, no `restartCount`, a `Rebooted` event). The reboot then
  picks up spec changes, which is how a one-shot network boot works: set `device: Network`, start the guest, set it
  back to `Disk`, and the guest's next reboot boots the disk. A reboot whose Cloud Hypervisor event is lost resets in
  place as with `Reset`.

`status.boot.device` is the boot device the current launcher started with.

```yaml
spec:
  blankRootDisk: {}
  boot:
    device: Network
    rebootPolicy: Terminate
```

When iPXE gets no boot script, the firmware shows its boot menu instead of falling through to the root disk.

### External network

When a guest's bridge interfaces all ride NADs and none sets `primary: true`, KubeSwift does not manage its network:
the launcher runs no DHCP or NAT for it, and the networks it is attached to serve its addresses (for example an
external DHCP/PXE server, as in the example above).

- `NetworkReady` is `Unknown` with reason `ExternalNetwork`: KubeSwift does not discover the guest's IP, so
  `status.network` has no address.
- `spec.network.ports` is rejected: ports need a KubeSwift-managed primary NIC.
- Prefer a NAD **without IPAM**. A NAD with IPAM still gets an in-pod dnsmasq that hands the NAD's address to the
  guest, which races an external DHCP server on the same network.
- Marking a NAD interface `primary: true` is different: that is primary-on-NAD, which needs IPAM and keeps the in-pod
  DHCP.

### GPU boot example

```yaml
apiVersion: swift.kubeswift.io/v1alpha1
kind: SwiftGuest
metadata:
  name: gpu-test
  namespace: default
spec:
  imageRef:
    name: ubuntu-noble-qemu
  gpuProfileRef:
    name: a100-pcie-single
  guestClassRef:
    name: default
  seedProfileRef:
    name: minimal
  runPolicy: Running
```

### Data disk example

```yaml
apiVersion: swift.kubeswift.io/v1alpha1
kind: SwiftGuest
metadata:
  name: datadisk-test
  namespace: default
spec:
  imageRef:
    name: ubuntu-noble
  dataDiskRef:
    name: data-disk
  guestClassRef:
    name: default
  seedProfileRef:
    name: minimal
  runPolicy: Running
```

## Run Policies

| Policy | Behavior |
|--------|----------|
| `Running` | Start VM and keep running. Default. |
| `Stopped` | Do not start VM. If running, stop it. |
| `RestartOnFailure` | Restart VM if it exits with a non-zero exit code. Uses exponential backoff: 10s → 20s → 40s → 80s → 160s → max 300s. |
| `Always` | Restart VM on any exit (success or failure). Same backoff as RestartOnFailure. |

## Status

| Field | Description |
|-------|-------------|
| `phase` | Pending, Scheduling, Running, Stopped, Failed |
| `conditions` | Resolved, PodScheduled, GuestRunning, GPUAllocated |
| `nodeName` | Node where the guest pod runs |
| `podRef` | Reference to the guest pod |
| `runtime.pid` | Hypervisor process PID |
| `runtime.hypervisor` | `cloud-hypervisor` or `qemu` |
| `console.serialSocket` | Path to serial socket for console access |
| `network.primaryIP` | Guest IP discovered from DHCP lease (disk boot only). Not unique across guests when `primaryIPScope` is `Pod` |
| `network.primaryIPScope` | `Pod`: `primaryIP` is the launcher's private nat address, reachable only from inside the launcher pod. `Network`: it is on a network outside the pod (multi-node NAD primary, OVN-Kubernetes primary UDN) |
| `network.podIP` | IP of the launcher pod running the guest; a nat guest's `spec.network.ports` are reachable on it |
| `network.interfaces` | List of {name, ip} for all guest interfaces |
| `gpu.devices` | List of allocated GPU PCI addresses (when `gpuProfileRef` set) |
| `gpu.partitionId` | Fabric Manager partition ID (-1 = none) |
| `gpu.numaNodes` | NUMA node IDs the GPUs are attached to |
| `gpu.hypervisor` | Resolved hypervisor for GPU path |
| `gpu.nodeName` | Node where GPUs were allocated |
| `restartCount` | Number of times the guest has been restarted |
| `lastRestartTime` | Timestamp of last restart |

**Phase meanings:** `Pending` = waiting on a missing or not-Ready reference (`Resolved=False`) or unschedulable; `Scheduling` = pod pending; `Running` = VM up; `Stopped` = VM stopped; `Failed` = a `Failed` image or kernel or an invalid spec, a pod error, or a VM error.

**What belongs to one run:** `GuestRunning`, `NetworkReady`, `EgressReady`,
`PortsProgrammed`, `PodScheduled`, `network.primaryIP` (with its scope) and
`network.podIP` describe a single launcher, and are cleared when the guest is
stopped, when its launcher exits, and when a new launcher starts. So a stopped
guest never reads as running, and a restarting one never reports the address
the previous run held — a `kubectl wait` on those conditions waits for the run
in front of it.

## Example

```bash
kubectl apply -f config/samples/disk-boot/swiftguest-sample.yaml
kubectl get swiftguest sample -w
```

## Prerequisites

- For disk boot: SwiftImage `phase=Ready` before creating SwiftGuest
- For kernel boot: SwiftKernel `phase=Ready` and nodes labeled `kubeswift.io/kernel-node=true`
- `kubectl apply -k config/rbac -n <namespace>`
- Worker nodes with KVM; run [preflight](../operator/worker-node-preflight.md)

[SwiftGuestClass](swiftguestclass.md) · [SwiftImage](swiftimage.md) · [SwiftSeedProfile](swiftseedprofile.md) · [SwiftKernel](swiftkernel.md) · [SwiftGPUProfile](swiftgpuprofile.md) · [SwiftGPUNode](swiftgpunode.md) · [Lifecycle](../architecture/lifecycle.md)
