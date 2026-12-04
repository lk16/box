# Task: three fixes, one commit each

This file is the whole brief. Delete it in the last commit (see "Commits" below).

Read `CLAUDE.md`, then `docs/goal.md`, `docs/style.md` and `docs/sandbox.md` before changing code.
You are running inside a box sandbox: the network allows `api.anthropic.com` only, `pre-commit`
cannot run, `go test -race` cannot run, and `sbx` must not be run (`docs/sandbox.md`). Everything
below about `sbx` was checked on the host against sbx v0.55.0, so take it as given rather than
trying to verify it here.

## Fix 1: a secret can name the header sbx puts it in

### Why

`secret_hosts` maps a variable to the one host its value may go to, and box stores each one with
`sbx secret set-custom --sandbox <name> --host <host> --env <NAME>` (`StoreCommand` in
`internal/session/secrets.go`). sbx then swaps the placeholder for the real value only in the
headers named by `--header`. Without `--header` it uses its setting
`secret.custom.defaultHeaders`, which defaults to `Authorization`, `X-Api-Key`, `Api-Key`,
`X-Auth-Token`, `Private-Token`, `X-Goog-Api-Key` and `DD-API-KEY`, and no others.

SigNoz reads its key from a header of its own, `SIGNOZ-API-KEY`. In a sandbox the placeholder
reaches SigNoz unchanged and every authenticated call answers `401`, while GitLab and Sentry, which
use default headers, work. Running
`sbx secret set-custom --sandbox <name> --placeholder <placeholder> --header SIGNOZ-API-KEY` on a
live sandbox fixed it. `docs/secrets.md` uses exactly this SigNoz case as its example.

### What to build

A `secret_hosts` value may be either of two forms. Both may appear in one object:

```json
{
  "secret_hosts": {
    "GITLAB_TOKEN": "gitlab.com",
    "SIGNOZ_API_KEY": { "host": "signoz.example.com", "header": "SIGNOZ-API-KEY" }
  }
}
```

- A string is the host, exactly as today, and the secret is stored without `--header`, so sbx's
  defaults apply. Every existing config must keep working unchanged.
- An object has `host`, which is required and is checked the way the string is today, and
  `header`, which is optional. When `header` is given, `StoreCommand` adds `--header <header>`.
  Any other key, a non-string value or an empty `header` is an error that names the variable,
  in the style of the existing errors in `ToSecret`.
- Validate the header name as an HTTP token (RFC 9110 `tchar`s, non-empty). Do not lowercase it
  or rewrite it in any other way.
- Add `Header string` to `config.Secret`. `ToSecrets` cannot keep using `asPairs` for this key,
  because `asPairs` accepts text only. Parse the object here and leave `asPairs` unchanged for its
  other callers.
- `box config` (`formatSecret` in `internal/config/format.go`) shows the header when one is set,
  for example `SIGNOZ_API_KEY->signoz.example.com (SIGNOZ-API-KEY)`, and nothing extra otherwise.
- `DropSecrets` removes by host, which stays correct, so leave it alone.
- Raise `SbxMinimum` (`internal/config/names.go`) to `0.55.0`. That is the release `--header` was
  verified on, and fix 2 needs 0.54 or later anyway. Update the docs and tests that name 0.38.0
  as the floor, and give the reason in `docs/goal.md` where it explains the floor today.

Tests: both forms, a mix of the two, each rejection, the `--header` argument appearing in
`StoreCommand` only when a header is set, and `box config`'s output. Follow the existing tests in
`internal/config/secrets_test.go` and `internal/session/secrets_test.go`.

Docs: `docs/secrets.md` must explain the header and use the object form for SigNoz. Today it shows
SigNoz in the plain form, which is the broken case. Also update `docs/settings.md` (the
`secret_hosts` row) and `docs/goal.md` wherever it describes `secret_hosts`. Note in `secrets.md`
that an older box refuses the object form, so every user of a config that adopts it needs this
box release.

## Fix 2: `box gen` writes a v3 kit

### Why

Since sbx v0.54 the built-in `claude` agent kit is a v3 kit, and sbx refuses to compose it with a
v1 or v2 mixin: `cannot mix v3 kits with v1/v2 kits in one sandbox`. `box gen` still writes a
`schemaVersion: "2"` starter (`StarterKitSpec` in `internal/config/prompts.go`), so every project
it sets up today fails at create.

v3 has no `name` field. sbx names a kit after its directory, so when a group passes its members'
kits alongside its own, every kit at `.box/kit` collides: `duplicate kit name kit`.

### The v3 format

This is a real v3 mixin that works with sbx v0.55. It was migrated from v2 by hand in another
repository, and its commit message read: "v3 is a BuildKit frontend (`# syntax=docker/sandbox-kit:3`)
with no name field; `permissions.network` becomes `network-policy@2` `runtime.allow` and
`setup.startup` becomes `lifecycle@1` `startup`."

```yaml
# syntax=docker/sandbox-kit:3
schemaVersion: "3"
kind: mixin
# v3 has no name field: a kit is named by the reference it is used by.
displayName: example network policy
description: The agent's own API calls and nothing else

capabilities:
  - type: com.docker.sandbox/network-policy@2
    config:
      runtime:
        allow:
          - api.anthropic.com:443

  - type: com.docker.sandbox/lifecycle@1
    config:
      startup:
        - command: ["sudo", "rm", "-f", "/usr/local/bin/clipboard-bridge"]
          description: Remove the clipboard bridge
```

The `# syntax=` line must be the first line of the file. Decoding is strict, so an unknown key
fails, including `name`. Docker's own reference documents v2 in detail, but v3 only in outline
(https://docs.docker.com/ai/sandboxes/customize/kits-v2/ has a v2-to-v3 table, and
https://docs.docker.com/ai/sandboxes/customize/author/ the v3 overview). You cannot reach either
from here, and the example above is what has been checked. Do not add fields beyond it.

### What to build

- `StarterKitSpec` becomes the v3 form: the `# syntax=` line first, then the existing comment
  saying the file is a starting point, then `schemaVersion: "3"`, `kind: mixin`, no `name`, the
  `displayName` and `description` as today, and one `network-policy@2` capability allowing
  `api.anthropic.com:443`. Write no lifecycle entry. The starter has none today.
- `box gen` writes the kit to `.box/<base name>-network-policy/spec.yaml`, where `<base name>` is
  the `config.DefaultBaseName` it already uses for `displayName`, and points `kit` at that
  directory, so a group and its members never share a kit name. `KitDir` and `KitSpecFile` are
  constants today, so they become functions of the base name or move into `setup`. Check every
  caller, `help.go` included: `KitHelp` and `KitFileHelp` name the path.
- Keep gen's rule that it never overwrites what exists. If `.box/config.json` already exists,
  gen does not rewrite `kit`, so it must not write a new kit directory that nothing points at.
  Either write the starter kit only when gen also wrote the config, or write it where the existing
  config's `kit` points, if that spec is missing. Pick one, test it, and say which in `docs/goal.md`.
- box's own `.sbx/kit/spec.yaml` is already v3 (commit c60e0b5). Its header comment names
  `.box/kit/spec.yaml` as the starter's path, so change that comment to the new path.

Tests: `BuildKitSpec` renders a spec whose first line is the `# syntax=` line, which contains
`schemaVersion: "3"` and no `name:` line, and which carries the project's name in `displayName`.
Also test that gen writes the kit to the named directory and that `kit` in the written config
points there, and the rule you chose for an existing config. Update `setup_test.go` and
`members_test.go` wherever they assume `.box/kit`.

Docs: replace every `.box/kit` path in `README.md`, `docs/settings.md`, `docs/goal.md`,
`docs/groups.md` and `docs/troubleshooting.md` (grep for it). Say in `docs/groups.md` why each kit
needs its own directory name. Update the `troubleshooting.md` row about old sbx versions to the
new floor.

## Fix 3

<!-- Added from another session. Replace this section before running. -->

## Commits

- Run `./check.sh` before starting, and again before every commit. Commit only when it passes.
  It runs `go fmt`, `go vet`, `go mod tidy`, `golangci-lint --fix` and `go test`, everything
  `pre-commit` would run plus the tests. If `--fix` changed files, review the changes and include
  them in the same commit.
- One commit per fix, in order, each one passing on its own. Each commit carries its own tests and
  docs, and its message says why, the way this repository's history does (`git log`).
- Do not add dependencies. box imports only the standard library (`CLAUDE.md`).
- The last commit deletes this `prompt.md`, and nothing in the final tree may refer to it.
- Do not push. Changes come back as a branch.
