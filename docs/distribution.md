# package distribution

[development](development.md) · [architecture](architecture.md) · [package manager](lua/packages.md)

wraith's default packages live in their own repositories: the manager, Shroud, in `erdajt/shroud.wraith`, the agents extension in `erdajt/agents.wraith`, the running strip, the page of jobs and the task tools in `erdajt/tasks.wraith`, the status line in `erdajt/statusline.wraith`, the shells in `erdajt/rift.wraith` and the others named in [plugins](plugins.md). for each, wraith distributes a full git bundle of a selected commit, its license and an entry in a strict [manifest](../internal/distribution/assets/manifest.json). the bundle is a generated release artifact. edit Lua in the package repository, then export a new pin. do not maintain another editable copy inside wraith.

## startup

wraith prepares every pinned package before evaluating `init.lua`. git is required; network access is not. what the [first configuration](configuration.md#the-first-configuration) lists is no part of this: Shroud fetches it like any package. its texts are in `internal/distribution/assets/config`. checkouts live at `~/.local/share/wraith/bootstrap/objects/NAME/COMMIT`, or below your configured data directory. subsequent starts verify and reuse that checkout. startup does not update the selected revision.

verification checks the manifest, host API interval, artifact size and checksum, self-contained bundle reference, literal git tree, source URL, commit, license and entry module. files must match the selected tree, including executable bits. untracked, ignored or changed files cause an error. bootstrap does not reset or discard modified sources.

installation stages under the destination filesystem, synchronizes files and publishes without replacing another process's checkout. cancellation and interrupted staging cannot publish an incomplete tree. an existing valid pin remains usable without the seed. a Shroud bootstrap error is shown through the configuration error path; the application retains its YAML configuration. another package that cannot be prepared is left out and named in the startup notice.

Shroud's namespaces bind to its checkout. the other packages are reported to it through `wraith.plugins.official()` and it declares them as local sources ahead of your own, as [packages wraith ships](plugins.md#packages-wraith-ships) describes.

`require("shroud")` and `require("wraith.manager")` resolve to the same module. selected namespaces bind to the verified checkout, including nested imports. this protects source selection from accidental module shadowing. Lua remains trusted user code with filesystem and process access.

## update a pin

commit and review the package source first. use a full commit id from that repository:

```sh
go run ./cmd/wraith-bundle \
  --source /path/to/shroud.wraith \
  --output internal/distribution/assets \
  --name shroud \
  --repository https://github.com/erdajt/shroud.wraith.git \
  --module shroud \
  --commit FULL_COMMIT_ID
```

the exporter rejects dirty or shallow source checkouts. it exports only the selected commit's ancestry, with no prerequisite bundle. the output names the package, commit and SHA-256 digest. concurrent imports serialize manifest publication without dropping other package pins.

the manifest records the source URL, git object format, commit, artifact path, checksum, size, Lua entry module, host API range and license path. defaults use API 2; explicit `--api-min` and `--api-max` flags select another supported interval. hashes identify the exported bytes; byte-for-byte reproducibility across different git versions is not promised.

`"required": true` in an entry says that nothing is sent to a model without that package, and `"gates"` names the checks it has to register. they are written by hand once, and the exporter keeps them. a required package that cannot be prepared, is left out, does not load or lacks one of its checks stops sending with that reason; only `enabled = false` in the declaration turns it off. `approval` is required, with the gate of the same name.

review the manifest and source change together. publish the package commit before publishing a host release that selects it. remove superseded, unreferenced bundle files after updating the manifest so they are not embedded in the binary.

## verify a candidate

```sh
go test -race ./internal/distribution ./cmd/wraith-bundle ./internal/plugin
```

distribution tests export real repositories, verify their raw trees and install the resulting bundles. manager tests use the shipped pin through the same installation path before loading user configuration. they do not read a sibling checkout or fall back to embedded Lua source. pin a candidate using the exporter before running these tests against a changed package. `TestShroudPackageContracts` also runs the selected package's `tests/*.lua` assertions, each in a fresh runtime with isolated configuration and storage. the suite logs the candidate commit and fails if its contracts are missing. these scripts never run during application startup.

the generic plugin runtime can accept explicit package roots without installing Shroud. this separates the Lua host from its default manager. CLI startup and configuration reload select the distribution pin explicitly.
