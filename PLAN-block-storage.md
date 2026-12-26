# Implementation Plan: Block Storage Volumes, `dev-vps ai`, custom SSH key name

Build/test: `go build ./...` and `go test ./...`.

Order: foundations (key naming, types, provider API, state), then volume format/mount, then volume command, then create/destroy lifecycle, then `ai` command, then docs. Each phase ships independently.

## Design

### SSH key name
- Default name: `dev-vps-pub-key-<user>-<machine>-<dd-mm-yyyy-HH-MM-SS>`, e.g. `dev-vps-pub-key-z-mypc-26-12-2026-15-10-42`.
- `<user>` and `<machine>` come from the public key comment (`user@machine`) in `~/.dev-vps/.ssh/*.pub`. If the comment is missing or malformed, fall back to `os/user` and `os.Hostname()`.
- Pure helper `sshutil.DefaultKeyName(pubContent string, now time.Time) string` (clock injected so tests are deterministic).
- `dev-vps ssh create --key-name <name>` overrides it. `dev-vps create` currently hardcodes `"dev-vps-key"`; it should use the same default (plus `--ssh-key-name`).
- DigitalOcean dedupes keys by fingerprint, so a new name for an already-registered key will not rename it. See risks.

### Volume model
- Provider interface gets volume methods; DigitalOcean implements them with `godo.Storage` and `StorageActions` (attach, detach, resize).
- `provider.VolumeInfo`: `ID, Name, Region, SizeGB, DropletIDs, FilesystemType, CreatedAt`.
- Volumes are region-bound: a volume can only attach to a droplet in the same region.
- Volumes are tagged `dev-vps` so `volume list` only shows managed ones.
- State: `ServerRecord` gains `VolumeIDs []string` (json `volume_ids,omitempty`), so older state files still load.

### Volume format and mount
- Two closed enums in `pkg/types`:
  - `VolumeMountMode`: `auto` (format if needed, mount, persist in `/etc/fstab`) or `manual` (attach a raw device; the user formats and mounts it).
  - `VolumeFilesystem`: `ext4` or `xfs`. Only used with `auto`.
- Size in GB is always required: asked interactively when creating a new volume, or given with `--size` / `--new-volume-size`. Validated as 1 to 16000 before any API call.
- `auto` mode:
  - New volume: created with DO `filesystem_type` set, so DO formats it.
  - Mount runs over SSH using an embedded, idempotent script (`pkg/volume/mount.sh` via `go:embed`, run through the existing `ssh` executor). The script waits for `/dev/disk/by-id/scsi-0DO_Volume_<name>`, runs `mkfs` only if the device has no filesystem, creates `/mnt/<name>`, mounts it, and adds an fstab entry with `defaults,nofail,discard` if one is missing.
  - The same script is used for `create`, `volume attach`, and `volume mount`, so behavior does not depend on DO's attach-at-boot auto-mount.
  - Existing volume that already has a filesystem: never reformat. If `--fs` differs from the existing filesystem, warn and mount it as is.
- `manual` mode: create the volume without `filesystem_type`, attach it, and print the device path plus example `mkfs` / `mount` / fstab commands.
- Unmount: an embedded `unmount.sh` removes the fstab entry and unmounts before `volume detach`.

### Commands
```
dev-vps volume create --name N --size GB --region R [--mount auto|manual] [--fs ext4|xfs]
dev-vps volume list
dev-vps volume attach <volume> <server> [--mount auto|manual] [--fs ext4|xfs]
dev-vps volume mount <volume> [server] [--fs ext4|xfs]   # format if empty, then mount
dev-vps volume detach <volume> [server]                  # unmounts first
dev-vps volume resize <volume> --size GB                 # grow only
dev-vps volume delete <volume> [-y]                      # refuses while attached
dev-vps create ... --volume <name-or-id> | --new-volume-size GB [--new-volume-name N] | --no-volume
                   [--volume-mount auto|manual] [--volume-fs ext4|xfs]
dev-vps destroy ... [--delete-volumes]
dev-vps ai [name-or-id] [--json]
dev-vps ssh create [--key-name N]
```
Defaults: `--mount auto`, `--fs ext4`.

## Phases

### Phase 1: Default and custom SSH key name [STATUS: DONE]
- Goal: `dev-vps ssh create` registers the key under a generated or user-chosen name.
- Tasks:
  - [x] Add `DefaultKeyName` in `pkg/sshutil` (file `key_name.go`) plus parsing of `user@machine` from the pub key comment, with fallbacks.
  - [x] Add `--key-name` flag to `ssh create` in `cmd/dev-vps/ssh.go`; pass it to `EnsureSSHKey`.
  - [x] Replace the hardcoded `"dev-vps-key"` in `cmd/dev-vps/create.go` with the default name and add `--ssh-key-name`.
  - [x] Tests in `pkg/sshutil/key_name_test.go`: comment parsing, missing comment fallback, `dd-mm-yyyy-HH-MM-SS` format, spaces/invalid chars sanitized to `-`.
  - [x] Update `cmd/dev-vps/commands_test.go` for the flag.
- Done when: tests pass; `dev-vps ssh create` prints the generated name; `--key-name foo` is sent to the provider.

### Phase 2: Volume types and provider layer [STATUS: DONE]
- Goal: enums, provider abstraction, and DigitalOcean implementation for volumes, with no CLI yet.
- Tasks:
  - [x] Add `VolumeMountMode` and `VolumeFilesystem` enums with parse/validate helpers in `pkg/types` (one file each), plus tests.
  - [x] Add `pkg/provider/volume.go` with `VolumeInfo`, `CreateVolumeRequest` (`Name, Region, SizeGB, FilesystemType` where empty means unformatted), and `ErrVolumeNotFound`.
  - [x] Extend the `Provider` interface: `CreateVolume`, `ListVolumes`, `GetVolume` (by name or ID), `AttachVolume`, `DetachVolume`, `ResizeVolume`, `DeleteVolume`. Attach/detach/resize wait for the action to finish.
  - [x] Implement in `pkg/provider/digitalocean/volume.go`, following the style of `firewall.go`.
  - [x] Add `Volumes []string` to `CreateServerRequest` and wire it into `CreateServer`.
  - [x] Update any fake or mock providers in existing tests so they compile.
  - [x] Tests in `volume_test.go` using the existing `WithBaseURL` httptest approach: create with and without `filesystem_type`, list filtered by tag, attach, detach, resize, delete, region mismatch error, not found.
- Done when: `go build ./... && go test ./...` pass; every volume method is covered with an httptest server.

### Phase 3: State tracking for volumes [STATUS: DONE]
- Goal: record which volumes belong to which server.
- Tasks:
  - [x] Add `VolumeIDs` to `ServerRecord` in `pkg/config/state.go`.
  - [x] Add state helpers `AddVolumeToServer` and `RemoveVolumeFromServer`.
  - [x] Tests for the helpers and for loading an old state file without the field.
- Done when: tests pass; old `state.json` loads unchanged.

### Phase 4: Remote format and mount over SSH [STATUS: TODO]
- Goal: reusable, idempotent format/mount/unmount of a volume on a server.
- Tasks:
  - [ ] Add `pkg/volume/mount.sh` and `pkg/volume/unmount.sh` (header comment with purpose and usage, runnable standalone with `<volume_name> <fs>` args), embedded via `go:embed`.
  - [ ] Add `pkg/volume/mounter.go`: `Mount(ctx, target, volumeName, fs)` and `Unmount(...)` that pipe the script to `ssh ... bash -s -- <args>` through an injectable executor. Wait for SSH to be reachable, with a timeout.
  - [ ] Add `pkg/volume/manual_hint.go` to build the manual-mode instructions (device path, `mkfs`, `mount`, fstab line).
  - [ ] Tests: executor receives the correct script and args; fs enum validated; hint text for ext4 and xfs. Script logic tested with `shellcheck` if available (non-blocking).
- Done when: tests pass; running `mount.sh` twice on a server is a no-op the second time (manual check).

### Phase 5: `dev-vps volume` command group [STATUS: TODO]
- Goal: manage volumes standalone.
- Tasks:
  - [ ] Add `cmd/dev-vps/volume.go` (group) and one file per subcommand: `volume_create.go`, `volume_list.go`, `volume_attach.go`, `volume_mount.go`, `volume_detach.go`, `volume_resize.go`, `volume_delete.go`. Register in `main.go`.
  - [ ] Interactive fallbacks using `pkg/ui` when args are omitted: name, region, size in GB (`PromptText` with integer validation), mount mode (`auto` / `manual`), filesystem (`ext4` / `xfs`, only for `auto`), volume, and server. Add `SelectVolume`, `SelectMountMode`, `SelectFilesystem`.
  - [ ] `volume attach` checks the region matches, then runs `Mount` (auto) or prints the manual hint.
  - [ ] `volume detach` runs `Unmount` first; if SSH fails, warn and ask before detaching anyway (`-y` skips).
  - [ ] `volume delete` asks for confirmation unless `-y`, and refuses while attached.
  - [ ] `volume list` shows name, region, size, filesystem (or `unformatted`), and attached server.
  - [ ] Tests in `cmd/dev-vps/volume_test.go` using the existing `providerFactory` override pattern and a fake mounter.
- Done when: all subcommands work against a fake provider and fake mounter in tests; `dev-vps volume --help` lists them.

### Phase 6: Volumes in `create` and `destroy` [STATUS: TODO]
- Goal: create or attach a volume while creating a server, and keep volumes safe on destroy.
- Tasks:
  - [ ] Add `create` flags: `--volume <name-or-id>`, `--new-volume-size <GB>`, `--new-volume-name`, `--no-volume`, `--volume-mount auto|manual`, `--volume-fs ext4|xfs`.
  - [ ] Interactive step in `create` after region is chosen:
    1. Choose "No volume", "Create new volume", or "Attach existing" (existing list filtered to the chosen region and to unattached volumes).
    2. For a new volume, ask for size in GB and name (default `<server>-data`).
    3. Ask for mount mode, then filesystem if `auto`. For an existing volume that already has a filesystem, skip the filesystem question and show the existing one.
    Skipped when any volume flag is given or the terminal is non-interactive (default: no volume).
  - [ ] Validate flag conflicts (`--volume` with `--new-volume-size`, `--no-volume` with any volume flag, `--volume-fs` with `--volume-mount manual`) and region match before creating the droplet.
  - [ ] Create a new volume first, pass the IDs through `CreateServerRequest.Volumes`, and save `VolumeIDs` in state.
  - [ ] After the droplet is active: `auto` runs `Mount` over SSH and prints the mount path; `manual` prints the hint. A mount failure is a warning, not a create failure, and prints the `dev-vps volume mount` command to retry.
  - [ ] If droplet creation fails after a new volume was created, report it and tell the user how to delete it. Do not delete it silently.
  - [ ] `destroy`: delete nothing by default. DO detaches volumes automatically when the droplet is deleted, so the data survives. Print the surviving volume names after destroy.
  - [ ] `destroy --delete-volumes`: after the droplet is gone, delete its volumes; the confirmation prompt text lists them. Non-interactive mode still requires `-y`.
  - [ ] Tests: each flag path, conflict errors, mount called for `auto` and not for `manual`, mount failure is non-fatal, destroy default keeps volumes, destroy with flag deletes them.
- Done when: tests pass; destroy without the flag never calls `DeleteVolume`.

### Phase 7: `dev-vps ai` context command [STATUS: TODO]
- Goal: one command that prints the environment context for an AI agent.
- Tasks:
  - [ ] Add `cmd/dev-vps/ai.go`. Fetch servers live from the API (as `list` does) and fall back to state if the API call fails, noting this in the output.
  - [ ] Default output is Markdown for LLMs: per server name, ID, status, region, size, public IP, private IP, SSH user, absolute private key path, public key path, attached volumes with mount path and filesystem, firewall rules, and a ready-to-run `ssh -i <key> root@<ip>` line. Also list the useful `dev-vps` commands.
  - [ ] `--json` flag for machine-readable output; optional `[name-or-id]` to limit to one server.
  - [ ] Never print private key contents, only paths.
  - [ ] Output with no servers states that none exist and how to run `dev-vps create`.
  - [ ] Tests: golden-style output checks for the Markdown and JSON, no key contents leaked, no-server case.
- Done when: `dev-vps ai` prints accurate context; tests pass.

### Phase 8: Docs [STATUS: TODO]
- Goal: document the features.
- Tasks:
  - [ ] README: volume commands, mount modes and filesystems, create flags, destroy `--delete-volumes`, `ai` command, `ssh create --key-name`.
  - [ ] Tick the items in `TODO.md`.
- Done when: README examples match the real `--help` output.

## Unknowns, risks, assumptions
- Assumption: only DigitalOcean is implemented, so the volume interface follows DO semantics (region-bound, tag-based, device at `/dev/disk/by-id/scsi-0DO_Volume_<name>`).
- Risk: `auto` mount needs SSH access to the server as root. Right after `create`, cloud-init may still be running; the mounter retries until SSH responds or times out.
- Risk: DO rejects a key whose fingerprint already exists under another name, so a custom name only takes effect for new keys. Phase 1 reuses the existing key and prints its actual registered name.
- Assumption: date format is `dd-mm-yyyy-HH-MM-SS` in local time.
- Assumption: non-interactive `create` without volume flags creates no volume.
- Assumption: `ai` reads live API data and shows paths only, never secrets.
- Safety: `auto` never reformats a volume that already has a filesystem.
- Token scope: the DO token needs block storage read and write scope; Phase 5 should give a clear error on 403.
