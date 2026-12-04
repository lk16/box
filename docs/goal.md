# Goal

box runs Claude Code inside a disposable Docker sandbox (`sbx`) so an agent can work on a
repository under CPU, memory and disk limits, without touching the host working tree.

One run does this:

1. Load settings from the command line, `.box/config.json` and `.box/mounts.json`, with the
   command line taking priority.
2. Pick the first free `<base>-<n>` sandbox name, checking both running sandboxes and leftover
   `refs/sandboxes/*` git refs.
3. Create the sandbox with `--clone`, so the agent commits into an in-container clone. The disk
   limits reach `sbx` as `DOCKER_SANDBOXES_ROOT_SIZE` and `DOCKER_SANDBOXES_DOCKER_SIZE` on its
   environment rather than as flags, so box overrides either one the user already exported.
4. Run the agent with the base prompt appended to its system prompt, followed by the project's own
   `prompt_file` when one is configured, plus the model when one is set. The Claude login is sbx's
   own, from a `/login` inside `sbx run claude`, so box neither reads nor stores one.
5. On exit, fetch committed work back to the host, put it on a branch a headless Claude names,
   and remove the sandbox — unless the sandbox still has uncommitted changes, in which case it is
   kept and recovery steps are printed.

A group session does the same for several repositories at once: `repos` names the members, each one
is fetched and bundled into the sandbox as a clone of its own before the agent starts, and each one
gets its committed work back at the end.

`box run` does that. Every command starts with a word, so nothing happens by accident when a flag
is mistyped. The others all exit without creating a sandbox: `box config` prints the settings in
effect, `box gen` writes a starter `.box/` directory, `box mount-prompt` prints the prompt that has
an agent on this host fill in the mounts `.box/mounts.json` still leaves as placeholders,
`box self-update` installs the published release over the running one, and `box version` names the
release that is running.

## Constraints

[README.md](../README.md) and the pages it links to are where what box does is written down, for
the people who use it. This file says why, and is the authority when the two disagree. So a rule
the README spells out — the settings table, the mount contract, what a run hands back — is here as
the reason for it rather than as a second copy of the mechanics, which is how the two came to
disagree about a timeout once.

### Shape

- Standard library only. `go.mod` has no `require` block, so `go install` fetches one module and
  nothing else, and there is no dependency that can go unmaintained under a tool people install to
  run an agent with their own credentials. Where the standard library genuinely has no answer, box
  writes the few lines itself and says why in `docs/` — see [terminals.md](terminals.md).
- Installation is one `go install` line, with a ready-built binary on the release page as the
  second way for machines without Go. That is what decides how updating works: a binary cannot
  compare its own bytes with a published copy, so the check compares releases instead. See
  [updates.md](updates.md).
- One installed copy serves every project, so everything resolves relative to the current working
  directory and nothing relative to the binary's own location.
- Everything that touches the outside world — processes, the terminal, the network, the clock —
  goes through an interface in `internal/system`. That is what lets the tests fake `sbx` rather
  than run it, and it is why no package below `cmd/` reaches for `os/exec` or `net/http` itself.
- Linux and macOS. Nothing else is supported, and the one platform-specific file says so.
- Every sandbox is created with `--skills=off`. `sbx` otherwise mounts one skills directory
  read-write into every sandbox it makes, so a file one run writes there is read by the next, and a
  skill an agent plants is loaded by every later run on the machine. A sandbox writes to the host
  only where a mount asked for it, so a write path nobody asked for is one box does not pass on.
- This is a small project. Add a setting or an abstraction only when something needs it.

### Settings

- Settings come from flags or `.box/config.json` in the current directory, flags first.
- `config` takes the same flags as `run` and resolves the same settings, so it answers "what would
  run do" and validates the project's files without creating anything. `gen` and `mount-prompt`
  work on those files instead of reading settings, so they reject every flag.
- Everything box writes to a project lives under `.box/`, apart from the `.gitignore` lines it
  needs, so a project has one box footprint rather than a scatter of dotfiles at its root. It
  reads two things from outside it: the `prompt_file` at whatever path names it, and the `kit`.
- Unknown keys in `.box/config.json` are an error, so typos surface immediately.
- `kit` and `model` have no defaults and are errors when missing. A missing network policy or an
  unnamed model would otherwise be decided silently by `sbx` or by the sandbox's own Claude
  install, which is not this host's.
- `template` is optional where those two are not, because what `sbx` picks unasked is an image for
  the agent it is launching, which is neither a policy nobody chose nor a foreign model. So an
  unset template passes no flag at all and the create command stays what it was. It is set when the
  project needs a toolchain the agent image has no way to install under its own kit, and the answer
  is a derived image rather than a mounted sysroot: one `apt-get` on sbx's own base matches its
  glibc exactly and leaves `LD_LIBRARY_PATH` alone, where a mounted toolchain's library directory
  shadows the image's OpenSSL and curl and breaks TLS for everything. box names the image and
  nothing more — it never builds or loads one, and never checks that one exists, since `sbx` owns
  that and fails clearly at create time.
- `kit` must name a directory when it names anything on disk, since `sbx` reads a non-directory as
  a zip artifact and fails with a message about zip files. A `kit` that is not on disk is a
  reference `sbx` resolves itself and is left alone.
- `mcp` names servers the user registered with `sbx mcp add`, and box passes the names on as
  `--static-mcp` and nothing more, the way it names a template. Registering one starts a process on
  this host holding the user's own access to a database or a cluster, which is the machine owner's
  call rather than a project's, and box neither registers, checks nor starts one: an unknown name is
  a failed create, which box already reports. That list is committed while the access behind a
  server is one user's, so a user may leave names out of a run, with `--without-mcp` or with
  `BOX_WITHOUT_MCP` for every run on this machine. box still never asks sbx what is registered: it
  passes on the configured names minus the ones it was told to drop, and a name nobody dropped is
  still a failed create, which is what catches a typo and a setup nobody did. Dropping a name the
  project never configured is no error, since one variable serves every project here, and the typo
  in it is caught by the server it meant to drop staying in. The names are a JSON list, and one
  holding a comma is refused, since sbx takes them all as one comma-separated argument and would
  split it in two.
- Settings come from the working directory's `.box/`, but `sbx create --clone` is given the
  repository root, since it refuses a path that is not a repository of its own. So a folder below
  the root is a place to keep settings, and the sandbox still gets the whole repository. The
  sandbox base name follows the working directory too, so sibling folders name their own sandboxes.
  The agent starts at the root, which is the path `sbx create` was given, so one generated line
  names the folder the session was started from; the dirty check and the recovery lines address
  that same root.

### Mounts

- Mounts are declared and supplied separately, because what a project needs is the same everywhere
  and where it sits is not. The two must match exactly, rather than a missing path being skipped,
  since a mount that is quietly absent becomes a failure inside the sandbox with nothing pointing
  back here, and a name nobody declared is a typo.
- box reads every JSON object in sorted key order, so mounts reach `sbx` sorted by name and the
  arguments do not depend on how anyone ordered a file. Order carries no meaning: each mount is
  its own subtree in the sandbox.
- `:rw` belongs on the path in `.box/mounts.json` and never in the declaration. Whoever owns the
  machine decides what the agent may write to; a description may ask for write access, but
  nothing enforces it. Read-only is the default everywhere, so write access to the host is always
  something that was asked for.
- `~/.box/deps` — `$XDG_DATA_HOME/box/deps` when that is set — holds what this machine cannot
  supply, such as a Linux toolchain on macOS, since the sandbox runs Linux whatever the host runs
  and a build that exists only to be mounted belongs to the machine, not to any project. It sits
  outside every repository deliberately: `sbx create --clone` wipes the in-container workspace
  before cloning into it, and a mount nested inside the workspace turns that wipe into a deadlock,
  EROFS on every file with a mountpoint that cannot be removed. The agent answering `mount-prompt`
  creates it; box never downloads into it. A dependency reaches the sandbox by being mounted, not
  by sitting in the project, because the container gets a clone and a clone holds no ignored files.
  The host repository is another matter: sbx mounts it read-only at `/run/sandbox/source`, ignored
  files included, so a project directory is no place for a secret even when git never sees it.
- Refuse to run while `.box/mounts.json` or `.box/repos.json` exists and `git check-ignore` says it
  is not ignored, since either would carry a machine's paths into every clone.
- `mount-prompt` prints to stdout, and the user hands the prompt to an interactive agent session
  themselves. The agent runs commands on the host and edits a file that points at the user's own
  directories, so the tool calls and the diff belong in front of them to approve. It offers the
  deps directory as the third outcome, after finding a path and giving up, and tells the agent
  never to point a mount inside the project. It asks about every declared mount without a path,
  whether the key is absent or holds the placeholder, so it follows a declaration directly.
  Printing nothing on stdout when every mount has a path keeps a second run from asking for done
  work; it says so on stderr, so stdout stays nothing but a prompt to hand over.

### Secrets

- `BOX_SECRETS_FILE` names the values behind `secret_hosts` and comes from the environment and from
  nowhere else, so a shared project config can never point at someone else's credentials: the config
  says which variable may reach which host, which is the same everywhere, and the file holding the
  values is this machine's alone.
- That file may not sit inside the repository box runs in or inside any mount, symlinks
  resolved. The sandbox reads the whole repository at `/run/sandbox/source` and every mount at its
  own path, so a secret kept there is a secret the agent can read for itself, and no scoping by
  host would help.
- The values file follows docker's `--env-file` rules, since the same file is what a `docker run`
  on this host would read. That means the value is everything after the first `=`, verbatim, so box
  refuses a quoted value rather than handing the quotes to sbx as part of it, and refuses a line
  docker would reject outright. A rejected line is named by its number and never by its content.
  Names the config does not declare are ignored, so one file can serve several projects.
- A secret is scoped to the sandbox and dropped with it, and `CLAUDE_CODE_OAUTH_TOKEN` and
  `api.anthropic.com` are refused as declarations: sbx's proxy owns that host and replaces any
  custom secret sent to it, so a project declaring either would get a secret that never arrives.
- A value reaches sbx on stdin and lives in the sandbox as a placeholder sbx swaps in at its own
  proxy, so the real value never enters the sandbox and never appears on a command line.
- A declared secret is a host, or an object naming that host and the one header sbx swaps the value
  into. sbx swaps a placeholder only in the headers it was told to look at, and told nothing it uses
  its own defaults, which cover `Authorization` and six others and no more. So an API reading its
  key from a header of its own — SigNoz from `SIGNOZ-API-KEY` — gets the placeholder verbatim and
  answers 401, with nothing on this side to say why. The header is passed on exactly as written,
  since the swap matches a name the API chose rather than one box may normalise. The plain host
  stays the whole of the common case, so every config written before this keeps working unchanged.
- The sandbox scope reaches `sbx secret` as `--sandbox`, never as a positional argument. sbx 0.38
  deprecates the positional form, and dropping a secret throws its output away, so the day sbx
  removes it a token would outlive its sandbox without a word, scoped to a name box hands out again.
- Store the secret *before* `sbx create`. `sbx` injects the placeholder env var into the sandbox at
  creation time, so a secret stored afterwards leaves its variable unset in the sandbox.

### The prompt

- The base prompt lives in `internal/config/prompts.go` and holds only what is true of every
  sandbox. Anything about one project belongs in that project's `prompt_file`, and anything about
  one machine or one host operating system belongs nowhere: the sandbox is Linux, but where a host
  directory is mounted is not something the prompt can assert.
- It tells the agent it is unattended while `box run` opens an *interactive* session, and both are
  deliberate. The session is interactive so the user can watch what the agent does and step in; the
  prompt tells it to assume and keep going because the user may well walk away, and an agent
  waiting on a question they never see wastes the whole run.

### What comes back

- Never remove a sandbox that holds uncommitted work. Its refs are left as they are too, since the
  run is not over: the work is fetched again once the sandbox is clean.
- A `refs/sandboxes/*` ref is where the fetch lands, not where work is left. A ref holding commits
  becomes a branch named by `claude -p`, and is dropped once that branch exists; a ref holding
  nothing new is dropped without one, since there is nothing to name.
- Naming a branch is a courtesy, so every way it can fail — no `claude` on `PATH`, a non-zero exit,
  ten seconds of silence, an empty answer, a name git refuses, a ref git cannot read — keeps the
  ref instead. The work is already fetched, and a kept ref is what the user had before.
- The branch name is the last line `claude` printed, kebab-cased and cut to five words, so a model
  that answers with a sentence still produces a name rather than an error. A name the repository
  already has takes a `-2`, `-3` suffix, since a fetched commit must never overwrite a branch.
- A failed `sbx create` is reported, not raised. `sbx` has already said why, there is no sandbox to
  clean up or keep, and the stored secret is dropped again, so a failure leaves nothing behind.

### Checks before anything is created

- A directory git does not read as a repository, or a repository with no commits, is an error
  naming what to do about it. `sbx create --clone` clones the working directory, so neither gives
  the agent anything to work from, and the second leaves every fetched ref with no HEAD to settle
  against.
- `sbx`, `git` and `claude` are checked on `PATH` before anything else, since nothing box does works
  without them and a missing one would otherwise surface as whichever call reached it first.
- The `sbx` on `PATH` must be 0.55.0 or newer, read from `sbx version` before a command creates or
  writes anything, since a declared secret may name the header its value is swapped into and
  `--header` is the flag 0.55.0 was verified on, and because the kits box writes are v3. A version
  line box cannot read is left alone: it is no evidence of an old sbx, and stopping on it would
  break a working machine over a change in how `sbx` spells its release. The diagnose check comes
  after it, since an old sbx need not print the diagnose JSON that check reads.
- One `sbx diagnose --json` serves every check box reads from it, and what it cannot read stops the
  command. A report box cannot parse is no evidence that anything passed, and reading empty output
  as "no mismatch" is exactly how the check sat there doing nothing while a v0.54.0 daemon answered
  a v0.55.0 client. The exit code does not decide it, since diagnose prints a report and exits
  non-zero when the daemon is down, which is no error in itself: `sbx` starts a daemon when it
  needs one.
- That one call has a deadline, because `sbx` reads the Docker login from the OS keychain and a
  locked one never answers — a `box run` that hangs with nothing on screen. 20 seconds is far more
  than the second a healthy diagnose takes, so only a client that is really stuck reaches it. box
  names the keychain in general and reads nothing but the report: `sbx` picks the keychain itself,
  so gnome-keyring, D-Bus and sbx's own log files are none of box's business on either platform.
- The report's `Authentication` check stops the command the way a version mismatch does, quoting
  what `sbx` said. A logged-out or locked-out `sbx` creates no sandbox, and box is already holding
  the answer. A check that passed, one that was skipped and one the report does not hold are all
  fine, since box reads a report `sbx` owns and may rename or drop a check of its own.
- A project with no `.box/config.json` at all is an error naming `box gen`, before any setting is
  mentioned. "kit is not set" answers the wrong question for someone who has not set box up yet.

### box gen

- `box gen` writes a starter kit at `.box/<base name>-network-policy/spec.yaml` and points `kit` at
  it, since a hand-written network policy is the biggest step in setting box up and "the agent's own
  API calls and nothing else" is where most projects start. It says in the file that it is a
  starting point, and holds only the few fields box is sure of, because the schema is sbx's and can
  drift. It is a v3 kit: since sbx 0.54 the built-in `claude` kit is v3, and sbx refuses to compose
  a v3 kit with a v1 or v2 mixin, so a v2 starter fails at create. v3 has no `name` field — sbx
  names a kit after its directory — which is why the directory carries the project's base name
  rather than being `kit`: a group passes its members' kits alongside its own, and two kits both at
  `.box/kit` are one duplicate name.
- The starter kit is written only where gen also wrote the config. gen never rewrites a `kit` that
  is already set, so a kit directory written beside a kept config would be one nothing points at.
- `box gen` never changes a value that is already there, so re-running it cannot lose a config or
  a path someone filled in. It adds declared mount names the file is missing, as placeholders it
  warns about, which is how a machine picks up a mount declared after it was set up; a group's
  members get the same in `.box/repos.json`, as empty paths that are an error until filled in. It
  takes no flags, since it writes defaults to edit rather than settings that were chosen, and it
  appends the mounts and repos files to `.gitignore` in every project, group or not.
- It writes a single project's settings and never the keys only a group needs, so a config it
  writes today still runs on a box from before groups existed. It asks one question first — one
  project or a group — and only where a config is missing and stdin is a terminal, so it still
  takes no flags and a script still gets today's defaults without answering anything. An input that
  ends without an answer writes nothing at all, since guessing at that point is how a folder ends
  up set up as the wrong thing.

### Groups

A group session is one sandbox working on several repositories: the one box runs in, plus the
members `repos` names.

- Members reach the sandbox as bundles. `sbx create --clone` clones the first path it is given
  and mounts every other one as it is, and a mount would hand over everything a member holds,
  ignored files included. A bundle carries committed history and nothing else, which is exactly
  what a clone is made from, so a member is never mounted and a mount holding one is refused.
- box fetches every member before it bundles one, and refuses a base the fetch did not produce.
  Current data is the whole point of the session, and a fetch writes the `origin/*` refs and
  nothing else, so the user's own checkout, index and branches are left exactly as they were.
- The fetches run at once, since each one waits on a network rather than on this machine. None of
  them owns the terminal, so none can ask anything and none prints over another: what each one
  said is kept and reported by member name in sorted order, once they are all in. A fetch
  that failed is asked again on its own with the terminal, which is where ssh still gets to ask
  for a passphrase. See [fetching.md](fetching.md).
- Each member names the branch its clone starts from, because `origin/HEAD` is written when a
  clone is made and goes stale, and guessing `main` for a repository living on `develop` would
  start every session in the wrong place.
- A member is declared by a name, its branch and its `git_origin`, and the gitignored
  `.box/repos.json` gives each name its path on this machine, the way mounts are declared and
  supplied. A name with no path, an empty one or one nobody declared is an error, since a member
  quietly left out is a question the agent cannot answer, and `box gen` writes an empty path only
  because the path is the one thing it cannot know. A message about a member's path gives the full
  path, since a relative one written from inside `.box/` is easy to count one `..` wrong.
- A `null` path is the one way to run without a member, and only a person writes it: a machine that
  does not have a repository the group declares says so once, rather than a teammate editing the
  shared config every time. Such a member is left out of everything the run creates, and nothing of
  its own is read, since there is no path to read it from. It is not quiet about it either — box
  names it on stderr and the agent is told it is declared and absent, so the difference between
  "left out on purpose" and "forgotten" never reaches the agent as a puzzle.
  `box gen` writes the empty path that is an error and never a `null`, since the file it is filling
  in cannot say what this machine has; it keeps a `null` a person wrote.
- Before anything is created, each path's `origin` has to match its `git_origin` once both are
  reduced to host and path. The user, the port, the scheme and a trailing `.git` say how one
  teammate reaches a repository rather than which one it is, so every spelling of it must agree,
  while a different host or path is some other repository, and fetching that would hand the agent
  the wrong code. The path keeps its case, since not every host ignores it.
- Two members with one `git_origin` are refused. Two worktrees of one repository share its refs,
  so both clones' work would be fetched onto the same `refs/sandboxes/*` names and one would
  overwrite the other.
- A clone's `origin` is the `git_origin` the config names rather than the host's URL, so it names
  the project the same way for everyone and never carries a credential the host's URL may hold.
- A member counts new commits against every `origin/*` branch, where the repository box runs in
  keeps counting against `HEAD`. The host checkout of a member is whatever the user left it on,
  so `HEAD..` there would name commits the sandbox never made; the repository box runs in is
  cloned from that same checkout, so comparing with `HEAD` is what keeps unpushed local commits
  from getting a branch of their own.
- A member's clone sits at the member's own host path inside the sandbox, so a tool that prints
  a path names something the user recognises, and so two members can never collide.
- A member's own `.box/config.json` is read for the three things a sandbox has to hold for it:
  what it needs mounted, the hosts its work reaches, and what an agent has to know about it. Its
  mounts follow the same declare-and-supply contract, checked in the member itself, and every
  message names the member so a group of ten says which one is at fault. Its kit is passed
  alongside the group's, since two kits are one allowlist, and its prompt comes after the section
  naming the members, headed with the path its clone sits at.
- Everything else in a member's config is ignored, its own `repos`, `secret_hosts` and `mcp`
  included, so a group never nests and reading one is never recursive. A `template` is the one
  exception and an error: a sandbox runs one image, so the group's has to cover every member.
- Mounts reach sbx in one order: the group's own, then each member's, sorted by member name,
  then the `--mount` flags, which are this run's rather than anyone's settings. The same
  spec twice is passed once, since two groups sharing a member would otherwise ask for one path
  twice, and one path asked for read-only in one place and writable in another is an error: only
  one of the two can hold, and picking either silently would surprise whoever asked for the other.
- Every repository a run can leave work in is read when a sandbox name is picked, and every one
  of them is fetched, checked for uncommitted work and settled before anything is removed. A
  sandbox is only ever removed when all of them came back clean.
