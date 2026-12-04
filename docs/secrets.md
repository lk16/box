# Secrets

An HTTP API the agent reads from — GitLab, Sentry, SigNoz — wants a token. `secret_hosts` says
which variable carries which token, and the one host it may be sent to:

```json
{
  "secret_hosts": {
    "GITLAB_TOKEN": "gitlab.com",
    "SIGNOZ_API_KEY": { "host": "signoz.example.com", "header": "SIGNOZ-API-KEY" }
  }
}
```

The sandbox sees a placeholder in each variable; `sbx` swaps the real value in on its way to that
host and nowhere else, so the value never enters the sandbox. The kit has to allow the host as well,
or the request is a 403 before any token is needed.

## The header the value goes in

`sbx` only swaps the placeholder for the real value in the headers it was told to look at. Told
nothing, it uses its own `secret.custom.defaultHeaders` setting, which covers `Authorization`,
`X-Api-Key`, `Api-Key`, `X-Auth-Token`, `Private-Token`, `X-Goog-Api-Key` and `DD-API-KEY`, and
nothing else. GitLab and Sentry are in there, so a bare host is all they need.

An API that reads its key from a header of its own is not: SigNoz wants `SIGNOZ-API-KEY`, and
without naming it the placeholder reaches SigNoz unchanged and every authenticated call answers
`401`. So a value may also be an object, where `host` is the host as before and `header` names the
one header `sbx` swaps the value into:

```json
{ "host": "signoz.example.com", "header": "SIGNOZ-API-KEY" }
```

The header is passed on exactly as written, so spell it the way the API documents it. It has to be
an HTTP header name, `host` is still required, and any other key in the object is an error naming
the variable. Leaving `header` out is the same as writing the host on its own.

A box older than this release has no object form at all: it refuses the config outright, saying
the value is not text. So everyone working on a project whose config adopts the object form needs
this box release or newer.

## The values file

The values live on your machine, in a file `BOX_SECRETS_FILE` points at:

```sh
export BOX_SECRETS_FILE=~/.secrets/box.env
```

```
# one NAME=value line per secret
GITLAB_TOKEN=glpat-xxxxxxxxxxxx
SIGNOZ_API_KEY=xxxxxxxx
```

It comes from the environment and from nowhere else, and box reads it only when the config declares
`secret_hosts`. The format is docker's `--env-file`, so the same
file works with `docker run --env-file`: blank lines and `#` lines are skipped, and the value is
everything after the first `=`, quotes included. box refuses a line docker would keep quotes from,
a line that is not `NAME=value`, and a declared name the file has no value for, naming the line
number but never the value. Names the config does not declare are ignored, so one file can serve
several projects.

**Keep that file outside every repository and every mount.** The sandbox can read the whole
repository — sbx mounts it at `/run/sandbox/source`, ignored files and all — and every mount you
give it, so box refuses to start when that file, symlinks resolved, sits inside one.

Secrets are scoped to the sandbox and dropped when it is removed. A sandbox box keeps because it
holds uncommitted work keeps its secrets too. `CLAUDE_CODE_OAUTH_TOKEN` and `api.anthropic.com`
cannot be declared: sbx's proxy owns that host and replaces any custom secret sent to it. The Claude
login is sbx's own, as the [README](../README.md#get-started) describes.

A value reaches sbx on stdin, never on a command line, so it does not land in the shell history or
in the process list.
