<img src="assets/logo.svg" alt="spm logo" width="96" height="96" align="right">

# SPM

**A simple, cross-platform manager for native system services.**

SPM provides a unified command-line interface for managing native system services across Windows, Linux, and macOS.

It works with each operating system's native service manager:

- **Linux:** systemd
- **macOS:** launchd
- **Windows:** Windows Services

SPM aims to make service management consistent, simple, and intuitive across platforms.

### Built for coding agents

Coding agents such as Claude Code, Codex, and Cursor often start dev servers and
workers with `&` or `nohup`. Those processes die or become orphans when the
session ends, and their output is lost. With spm, an agent starts them as real
native services instead: they keep running, restart on crash and at login, and
their logs stay readable through `spm logs` or the built-in MCP server.

```bash
claude plugin marketplace add eyvant/spm && claude plugin install spm@eyvant-spm
codex mcp add spm -- spm mcp
```

[![Install in Cursor](https://cursor.com/deeplink/mcp-install-dark.svg)](https://cursor.com/en/install-mcp?name=spm&config=eyJjb21tYW5kIjoic3BtIiwiYXJncyI6WyJtY3AiXX0=)
[![Install in VS Code](https://img.shields.io/badge/VS_Code-Install_MCP_server-0098FF?logo=visualstudiocode)](https://insiders.vscode.dev/redirect/mcp/install?name=spm&config=%7B%22command%22%3A%22spm%22%2C%22args%22%3A%5B%22mcp%22%5D%7D)

Install spm itself first (see [Install](#install)). See
[Agent and MCP integration](#agent-and-mcp-integration) for every client.

Under the hood, Linux uses systemd and journald, macOS uses launchd LaunchAgents or LaunchDaemons, and Windows uses per-user supervisors with Startup integration or native SCM services for system scope.

> User services do not require elevation. Use `--system` explicitly when a service must run at the machine level.

## Install

Install the latest release on Linux or macOS:

```bash
curl -fsSL https://raw.githubusercontent.com/eyvant/spm/main/install.sh | sh
```

The installer verifies the release checksum, installs `spm` to `~/.local/bin`, and installs completion for the shell named by `$SHELL` when it is Bash, Zsh, or Fish. Make sure `~/.local/bin` is in `PATH`.

Choose a completion shell explicitly, or skip completion installation:

```bash
curl -fsSL https://raw.githubusercontent.com/eyvant/spm/main/install.sh | sh -s -- --completion bash
curl -fsSL https://raw.githubusercontent.com/eyvant/spm/main/install.sh | sh -s -- --no-completion
```

The `SPM_COMPLETION` environment variable also accepts `auto`, `bash`, `zsh`, `fish`, or `none`.

On Windows, run PowerShell:

```powershell
irm https://github.com/eyvant/spm/releases/latest/download/install.ps1 | iex
```

The Windows installer verifies the release checksum, installs `spm.exe` under
`%LOCALAPPDATA%\Programs\spm`, adds it to the user `PATH`, and installs dynamic
PowerShell completion. Use `install.ps1 -NoCompletion` or `-NoPath` when needed.

Uninstall SPM on Linux or macOS:

```bash
curl -fsSL https://raw.githubusercontent.com/eyvant/spm/main/install.sh | sh -s -- --uninstall
```

Uninstall SPM on Windows:

```powershell
& ([scriptblock]::Create((irm https://github.com/eyvant/spm/releases/latest/download/install.ps1))) -Uninstall
```

The uninstallers remove the executable, installed shell completion, and—on
Windows—the PowerShell profile entry and user `PATH` entry. They do not delete
managed services or their data. If services still exist, uninstall stops and
asks you to delete them first (`spm delete all --yes`, and `sudo spm --system
delete all --yes` when applicable); use `--force` or `-Force` only when you
intentionally want to leave those services behind.

Install a specific version:

```bash
curl -fsSL https://raw.githubusercontent.com/eyvant/spm/main/install.sh | \
  sh -s -- --version v0.1.0
```

### Upgrading

Run the installer again; it works while services are running.

`spm` itself is only the command-line tool. Background work is done by two
small runtimes installed next to it:

| Runtime | Platforms | Runs |
| --- | --- | --- |
| `spm-supervisor` | Windows, macOS, Linux | every service and its log files on Windows and macOS; on Linux, where systemd runs services, only the log files of services started with `--log file` |
| `spm-scheduler` | Windows, macOS | the scheduler daemon and every scheduled-job run |

Release builds of the runtimes are reproducible, and the installer replaces a
runtime only when its file differs from the installed one. Most upgrades
therefore replace just the CLI and restart nothing; a runtime changes when its
code, a dependency or the Go toolchain release changes. `spm-supervisor
version` and `spm-scheduler version` print the start of the file's SHA-256.
When a runtime does change:

- **`spm-scheduler`:** the scheduler daemon is restarted. Services are not
  touched, and a job that is running finishes normally; its next run uses the
  new version.
- **`spm-supervisor`:** each running service moves to the new supervisor
  without being stopped, and its output keeps flowing into the same log. On
  Windows the old supervisor detaches and leaves the process running, and the
  new one adopts it and its output pipe, keeping its start time and restart
  count. On macOS the supervisor replaces itself with the new binary in place:
  launchd sees the same process, and the service stays its child. For system
  services the installer asks for Administrator approval or `sudo` once.

  An upgrade never restarts a service on its own. A service that cannot be
  handed over (for example one still running on the supervisor from spm 0.3.6
  or earlier) keeps running on its current supervisor, and the installer
  reports it with the commands that move it over when a short interruption
  suits you: `spm stop <name>` then `spm run <name>`. If the new supervisor
  fails to start, the previous one takes the service back. Pass
  `-RestartServices` to restart services that cannot be handed over instead.

On macOS, system services and jobs need `sudo`. Linux needs only
`spm-supervisor`, and only for services started with `--log file`; replacing
it restarts nothing, because running services keep the copy they started with.
Pass `-NoRestart` (Windows) or `--no-restart` (macOS) to keep running processes
on the previous runtime until you restart them yourself; on macOS this applies
to the scheduler only, since moving a service to a new supervisor does not
restart it.

Or install from source with Go 1.27 or later (the runtimes must sit next to
`spm`, which `go install` does):

```bash
go install github.com/eyvant/spm/cmd/...@latest
```

Verify the installation:

```bash
spm version
spm doctor
```

## Start your first service

From the directory containing your application:

```bash
spm start ./my-server --name my-server
```

On Linux, that one command:

1. Creates a native systemd user service.
2. Uses the current directory as its working directory.
3. Starts the process immediately.
4. Enables it to start again with the user manager.
5. Restarts it if it exits.
6. Keeps stdout and stderr in rotating log files (`--log journal` sends them
   to journald instead).

On Windows it creates an equivalent user service: a detached supervisor owns
the process and its restart policy, a hidden Startup shortcut launches enabled
services at logon, and logs are written below `%APPDATA%\spm\services\NAME`.

On macOS it creates a LaunchAgent in `~/Library/LaunchAgents` that runs the
command through `spm-supervisor`; logs and saved configuration live under the
user's Application Support directory. See [Logs](#logs) for what is written
where.

## User and system services

The default scope is per-user on all platforms:

- Linux: runs under the systemd user manager and stores units in
  `~/.config/systemd/user`.
- Windows: runs as the current account, stores state in `%APPDATA%\spm`, and
  starts when that user logs on.
- macOS: runs as the current account through a LaunchAgent and starts at login.

`--system` selects machine-wide services:

- Linux: requires root and stores units in `/etc/systemd/system`.
- Windows: requires an Administrator terminal, stores state in
  `%ProgramData%\spm`, and starts at boot without a user login. The default
  account is `LocalSystem`. Each service gets a private supervisor executable
  and data directory so its account does not depend on an administrator's
  profile or gain access to another service's configuration.
- macOS: requires root, installs a LaunchDaemon in `/Library/LaunchDaemons`,
  stores state in `/Library/Application Support/spm`, and starts at boot.

Windows system services can select an account:

```powershell
spm --system start --user LocalService --name api .\api.exe
spm --system start --user NetworkService --name proxy .\proxy.exe
spm --system start --user 'DOMAIN\svc-api' --name api .\api.exe
spm --system start --user 'DOMAIN\svc-api$' --name api .\api.exe
spm --system start --user 'NT SERVICE\spm-api' --name api .\api.exe
```

Aliases for `SYSTEM`, `LocalSystem`, `LocalService`, and `NetworkService` are
accepted, as are group Managed Service Accounts (gMSA, ending in `$`) and
`NT SERVICE\...` virtual accounts. For a regular local or domain user, spm
grants `SeServiceLogonRight`, prompts securely, and passes the credential
directly to SCM; spm never writes it to its configuration. System services are
visible in `services.msc`. spm restricts `%ProgramData%\spm` ACLs to
Administrators, SYSTEM, and the selected
service account. `--group` is Unix-specific and rejected on Windows.

Check it:

```bash
spm list
spm logs my-server -f
spm show my-server
```

Manage it later from any directory:

```bash
spm restart my-server
spm stop my-server
spm start my-server
spm delete my-server
```

Start several registered services in order with `spm start api worker`, or use
`spm start all` to start every registered service. Each service uses its saved
configuration. `spm run` accepts the same selectors and only runs registered
services.

Commands that accept service lists also accept `all` by itself. Service names
are processed once in the order given. Batch lifecycle commands continue
after individual failures and return a nonzero exit code if any target failed.

For services that must survive logout and start after a reboot, run this once:

```bash
spm startup
```

spm detects whether user lingering is already enabled and only prints a reminder when action is needed.

### Namespaces

An application that ships its own spm to run its daemon can keep that daemon
apart from the spm its user installed. `--namespace NAME`, or the
`SPM_NAMESPACE` environment variable, selects a namespace of 1 to 32
lowercase letters and digits, starting with a letter:

```bash
spm --namespace myapp start --name agent ./agent
spm --namespace myapp list
spm --namespace myapp logs agent
```

Each namespace keeps its own services. Two namespaces may both have a service
called `agent`, and `list`, `all`, `delete all`, and runtime upgrades see only
their own. A namespace stores its records in `spm_NAME` instead of `spm`
(`~/.config/spm_NAME`, `%APPDATA%\spm_NAME`,
`~/Library/Application Support/spm_NAME`, and the system equivalents), its
Linux log files likewise (`~/.local/state/spm_NAME`, `/var/log/spm_NAME`), and
its native names start with `spm_NAME-` instead of `spm-`: systemd units,
Windows logon shortcuts, scheduled tasks, and Service Control Manager
services. Its launchd labels start with `com.eyvant.spm_NAME.`. Without a
namespace spm keeps the names it has always used.

The application should run its own copy of spm and the `spm-supervisor` and
`spm-scheduler` runtimes beside it, from a directory that is not on `PATH`,
so a runtime upgrade of either installation never moves the other's
services.

## Common examples

### Node.js

```bash
spm start app.js --name api
```

Put application arguments after `--`:

```bash
spm start app.js --name api -- --port 3000
```

`spm start app.js worker.js` starts two scripts. With multiple scripts, any
arguments after `--` are passed to each script, and `--name` requires a single
target.

`spm schedule` takes one script or command per task and uses the same
argument separator, for example `spm schedule --interval 1h cleanup.sh -- --dry-run`.

### Python, Ruby, shell, and custom interpreters

```bash
spm start worker.py --name worker
spm start server.rb --name web
spm start cleanup.sh --name cleanup
spm start worker.ps1 --name windows-worker
spm start worker.ts --name typescript-worker --interpreter bun
```

spm recognizes `.js`, `.mjs`, `.cjs`, `.py`, `.rb`, `.sh`, and `.ps1`.
PowerShell scripts use Windows PowerShell on Windows and `pwsh` on Linux or
macOS. Use `--interpreter` to override the default or handle another type.

### Native commands and application arguments

Put the executable before `--` and its arguments after it:

```bash
spm start --name proxy /opt/proxy/bin/proxy -- --port 8080 --verbose
```

Everything after `--` belongs to the application, even when an argument has the same name as an spm option:

```bash
spm start --name public-api ./server -- --name internal-api --port 3000
```

### Working directory and environment

```bash
spm start app.js \
  --name api \
  --cwd /opt/api \
  --env NODE_ENV=production \
  --env-file /opt/api/.env \
  --restart always \
  --restart-sec 5s
```

Use `--env-file` for secrets. Values passed with `--env` are stored in the generated unit and saved configuration.

## Which command should I use?

| Goal | Command |
| --- | --- |
| Keep a process running | `spm start` |
| Run a job on a schedule and let it exit | `spm schedule` |
| Restart a long-running service periodically | `spm start --cron-restart` |
| Run a service as root or another system user | `sudo spm --system start` |
| Manage several services from a file | `spm apply spm.toml` |

The distinction between `start` and `schedule` is important: use `start` for servers and workers, and `schedule` for backups, checks, synchronization jobs, and other commands that finish.

## Everyday commands

| Command | Purpose |
| --- | --- |
| `spm list` | List managed services |
| `spm list --watch` | Continuously refresh CPU, memory, and status |
| `spm show NAME` | Show an spm configuration and runtime summary |
| `spm status NAME` | Show native `systemctl status` output |
| `spm logs NAME -f` | Follow logs |
| `spm restart NAME` | Restart using the current unit |
| `spm restart --update NAME` | Regenerate the unit from saved configuration, then restart |
| `spm stop NAME` | Stop now, but keep boot enablement |
| `spm disable NAME` | Stop and disable boot startup |
| `spm enable NAME` | Enable and start |
| `spm delete NAME` | Stop and remove the service and companion units |
| `spm cat NAME` | Print the generated unit and drop-ins |
| `spm edit NAME` | Open a persistent systemd drop-in editor |

Lifecycle commands accept several names or `all`:

```bash
spm restart api worker
spm stop all
spm delete all --yes
```

`all` only selects units created by spm. Deleting all services requires `--yes`.

### Logs

```bash
spm logs api                 # last 100 entries
spm logs api -n 20           # last 20 entries
spm logs api -f              # follow
spm logs api worker -f       # merge several services
spm logs                     # merge all spm services
spm logs api --grep 'error|warn'
spm logs api --since 1h --boot --output json   # --log journal services
```

`--grep` takes a regular expression and ignores case unless the pattern has
an uppercase letter, so `--grep error` also finds `ERROR`, while
`--grep ERROR` finds only `ERROR`. It works the same on Linux, Windows and
macOS.

`spm logs` shows what the services wrote. `--spm` shows what spm recorded about
them instead: when each run started, how it ended and with which exit code,
restarts, scheduled runs, and supervisor upgrades. Use it when a service
stopped or restarted and its own output does not say why.

```bash
spm logs --spm api           # starts, exits and exit codes of api
spm logs --spm               # the same for every service, one name per line
spm logs --scheduler         # the spm scheduler itself (Windows, macOS)
```

On Linux `--spm` selects systemd's own messages about the unit from the
journal. There is no spm scheduler on Linux; systemd timers run scheduled jobs.

#### Where output goes: `--log`

By default (`--log file`) spm keeps a service's output in rotating files on
every platform. Two options set the rotation, on Linux, Windows and macOS
alike:

```bash
spm start app.js --name api --log-max-size 50M --log-backups 3
```

`--log-max-size` (default `10M`, at least `4K`) is the size at which the file
rotates, and `--log-backups` (default `5`, up to 1000) is how many rotated
files (`.1` through `.N`) are kept, so a service never uses more than about
`SIZE × (BACKUPS + 1)`, and in practice much less: every rotated file but the
newest is compressed, in the background, so writing does not wait for it,
each platform its own way:

- Linux and macOS: gzip, as `.2.gz` through `.N.gz`; `zcat` or `zless` read
  them.
- Windows: in place, with the NTFS compression `compact /exe:lzx` uses. The
  files keep their names (`.2` through `.N`) and read as plain text in any
  program; Explorer shows the room they take as "Size on disk". On a file
  system that cannot (ReFS, FAT, a network share) they become `.N.zip`,
  which Explorer opens.

`.1` stays plain, so that `spm logs --follow` can read the end of the file
that just rotated. `spm logs` reads every form alike.
Lowering `--log-backups` removes the extra files at the next rotation.

On Linux the log files are in `~/.local/state/spm/services/NAME/` (or
`$XDG_STATE_HOME/spm/services/NAME/`) for user services and
`/var/log/spm/NAME/` for system services; each instance of an `--instances`
service writes its own `service-N.log`. The unit runs the command through
`spm-supervisor systemd`, which starts a small log writer and then replaces
itself with the command, so systemd still supervises the command itself:
its PID, `Type=notify`, `$MAINPID`, stop signals and exit status are the
command's own. Nothing reaches journald or syslog, and no root access is
needed to limit how much a user service writes.

`--log journal` (Linux only) sends the output to journald, as spm did before
`--log` existed. journald then decides how much is kept for all services
together, through `SystemMaxUse=` in `journald.conf`, which needs root, and on
many distributions it forwards every line to syslog as well. `--log-max-size`
and `--log-backups` do not apply to it. `spm logs --since`, `--until`,
`--boot` and `--output` read the journal, so they need `--log journal`.
Services created before `--log` existed keep the journal until they are
changed with `spm set NAME --log file --now`; `spm set all --log file --now`
changes every service, leaves alone those that already write files, and
keeps stopped services stopped.

On Windows and macOS spm keeps three kinds of log files in the data directory
(`%APPDATA%\spm`, `%ProgramData%\spm`, `~/Library/Application Support/spm` or
`/Library/Application Support/spm`):

| File | Contents | Written by |
| --- | --- | --- |
| `services/NAME/service.log` | the service's stdout and stderr, as written | `spm-supervisor`, or `spm-scheduler` for a scheduled job |
| `services/NAME/spm.log` | timestamped records of starts, exits, restarts, scheduled runs and supervisor upgrades | `spm-supervisor`, `spm-scheduler` |
| `scheduler.log` | the scheduler daemon's own timestamped log | `spm-scheduler` |

`service.log` rotates as `--log-max-size` and `--log-backups` say; the
other files rotate at 10 MiB and keep five backups (`.1` through `.5`,
compressed as above).
Rotation happens while data is written, also during a long-running service or
scheduled run, because the service writes into a pipe and spm writes the file.
`spm status NAME` shows both paths of a service.

If a service's `spm-supervisor` is killed, the service ends with it, which
counts as an abnormal end: with `--restart always` or one of the on-failure
policies the service is started again and `spm.log` records why, while with
`--restart on-success` or `no` it stays stopped. On macOS launchd starts a new
supervisor, which first stops a service process the killed one left running.
On Windows, system services come back through the Service Control Manager's
recovery actions. Enabled user services come back within a minute through the
`spm-user-recovery` scheduled task, which spm registers while an enabled user
service exists. Until then, `spm list` and `spm status` warn and `spm doctor`
fails.

### Change an existing service

Repeat the original start command with `--force`:

```bash
spm start app.js --name api --env NODE_ENV=production --force
```

Settings omitted from a `--force` update are normally inherited. Clear them explicitly when needed:

```bash
spm start app.js --name api --force --clear-env
spm start app.js --name api --force --no-cron-restart
spm start app.js --name api --force --no-max-memory
```

Small changes can also use `set` and `unset`. They save the change and
rewrite the units without touching the processes: a running service keeps
the old config until it is restarted, and a stopped one stays stopped.
`--now` restarts the services that run. Changing `--instances` needs
`--now`, or use `spm scale`.

```bash
spm set api --env NODE_ENV=production --restart-sec 5s --now
spm unset api --env OLD_KEY      # applies at the next spm restart api
spm set all --log file --now     # every service; unchanged ones are left alone
```

spm keeps previous saved configurations:

```bash
spm history api
spm rollback api
spm rollback api --revision 2
spm clone api api-test
```

## Scheduled jobs

Create a oneshot job that runs every 30 minutes:

```bash
spm schedule --name checker \
  --cron "*/30 * * * *" \
  --persistent \
  node -- ./scripts/check.js
```

Run it once immediately without waiting for the timer:

```bash
spm run checker
```

Or run immediately while creating the schedule:

```bash
spm schedule --name checker --cron "*/30 * * * *" \
  --run-now node -- ./scripts/check.js
```

Interval timers are also supported:

```bash
spm schedule --name cache-sync \
  --on-boot 5min \
  --interval 30min \
  --randomized-delay 2min \
  ./sync-cache
```

`--persistent` catches up a missed calendar run after downtime. `--randomized-delay` helps avoid many hosts starting the same job together. Use `--timezone Asia/Singapore` with `--cron` when the server's local timezone is not appropriate.

Scheduling is available on Linux, Windows, and macOS. Portable cron expressions
use either five fields (`minute hour day month weekday`) or six fields (`second
minute hour day month weekday`) and support numbers, `*`, lists, ranges, and
steps. Windows and macOS use one on-demand scheduler per user/system scope; it
sleeps until the nearest occurrence and asks Task Scheduler or launchd to run
the task under its declared account. Linux continues to use native systemd
timers. Five-field expressions remain compatible and run at second zero.

If the scheduler process is killed, Task Scheduler starts it again within a
minute on Windows, and launchd does so on macOS. On Windows, `spm list` and
`spm doctor` report a scheduler that is not running, and `spm run` or
`spm restart` on a scheduled job starts it.

For example, this six-field expression runs every day at `04:00:30`:

```bash
spm schedule --name precise --cron "30 0 4 * * *" ./job
```

### Periodically restart a long-running service

This is different from a scheduled job:

```bash
spm start server.js --name api \
  --cron-restart "0 4 * * *" \
  --timezone Asia/Singapore
```

spm creates and manages a companion systemd timer. Cron expressions use five
fields or six fields with leading seconds. Generated systemd calendar
expressions are validated before installation.

## System services

User mode is the default and does not need sudo. Use system mode only when the process needs system-level privileges, ownership, or dependencies:

```bash
sudo spm --system start /opt/api/server --name api
sudo spm --system status api
sudo spm --system logs api -f
sudo spm --system restart api
```

Run a system service as a non-root account:

```bash
sudo spm --system start /opt/api/server \
  --name api \
  --user www-data \
  --group www-data
```

The executable, working directory, environment file, and writable paths must be accessible to that account. spm resolves relative commands using the target user's home directory and search paths.

Important rules:

- Put global `--system` before the command.
- Keep using `--system` for every later operation on that service.
- User and system services are separate namespaces and may have the same name.
- Do not run `sudo spm` without `--system`; that targets root's user manager instead of the system manager.

User units live in `~/.config/systemd/user`. System units live in `/etc/systemd/system`.

## Declarative configuration

Use `spm.toml` when several services should be reviewed and applied together:

```toml
schema = 1

[[services]]
name = "api"
command = ["node", "app.js", "--port", "3000"] # common defaults
restart = "always"
restart_sec = "3s"

[services.linux]
cwd = "/opt/api"
max_memory = "512M"

[services.windows]
cwd = "C:\\apps\\api"

[services.macos]
cwd = "/Applications/api"

[[services]]
name = "worker"
cwd = "/opt/worker"
script = "worker.py"
args = ["--queue", "default"]
interpreter = "python3"
enable = false

[[services]]
name = "database"
command = ["./database"]

[[services]]
name = "frontend"
command = ["./frontend"]
requires = ["database"]
after = ["database"]

[[services]]
name = "backup"
command = ["./backup", "--incremental"]
schedule = "0 2 * * *"
timezone = "Asia/Singapore"
persistent = true
```

Common values apply everywhere. `[services.linux]`, `[services.windows]`, and
`[services.macos]` only override fields that genuinely differ. All platform
blocks are syntax-checked, while each host applies its own block. Dependencies
use the same `after`, `wants`, and `requires` fields: systemd receives native
dependencies; when spm starts services, Windows and macOS use ordered spm
orchestration. Their native boot/login managers may activate enabled jobs in
parallel, so applications should still tolerate concurrent machine startup.

For a service, `enable` defaults to `true` and controls whether `spm apply`
starts it. With `enable = false`, apply installs or updates the configuration,
stops any existing instance, and turns off boot/login startup. You can still
start it manually with `spm start NAME`. Set `autostart = false` on an enabled
service to start it on apply without starting it at boot or login. For scheduled
jobs, either setting to `false` leaves the timer inactive.
If an existing file used `enable = false` to start a service only for the
current session, change it to `autostart = false`.

Use `[services.<platform>.properties]` for native settings. Put these
tables after the service's common settings. For example:

```toml
[[services]]
name = "worker"
command = ["node", "worker.js"]

[services.linux.properties]
CPUQuota = "50%"

[services.windows.properties]
cpu_rate = 2500

[services.macos.properties.soft_resource_limits]
NumberOfFiles = 1024

[services.macos.properties.hard_resource_limits]
NumberOfFiles = 4096
```

Linux passes quoted property values to systemd. For directives that accept
multiple assignments, use an array of values under the same key, such as
`ReadWritePaths = ["/srv/one", "/srv/two"]`.

Windows passes `cpu_rate` directly to the Job Object CPU hard cap. The native
range is 1–10000, in hundredths of a percent of the CPU capacity available to
the job. For example, 2500 means 25% on Windows.

On macOS the tables become launchd's `SoftResourceLimits` and
`HardResourceLimits` dictionaries. They accept native nonnegative integer
values for `Core`, `CPU`, `Data`, `FileSize`, `MemoryLock`, `NumberOfFiles`,
`NumberOfProcesses`, `ResidentSetSize`, and `Stack`. `CPU` is cumulative
CPU time in seconds per process. System launch daemons can affect system-wide
limits when setting `NumberOfFiles` or `NumberOfProcesses`. These tables
configure long-running services.

The common UI remains the default. Platform-native details stay available
through an explicit escape hatch:

```text
spm native systemd status api       # Linux
spm native windows inspect api      # Windows
spm native launchd print api        # macOS
```

Preview and apply:

```bash
spm validate spm.toml
spm diff spm.toml
spm apply --dry-run spm.toml
spm apply spm.toml
```

Export existing services:

```bash
spm export all > spm.toml
```

Apply is declarative for services present in the file: omitted optional settings return to defaults. Services not listed in the file are not deleted. The file's directory is the default working directory.

## Readiness and health checks

Wait for an application to become ready during `spm start`:

```bash
spm start --name api \
  --wait-http http://127.0.0.1:3000/health \
  --wait-timeout 30s \
  node -- server.js
```

HTTP, TCP, and command readiness probes are available through `--wait-http`, `--wait-tcp`, and `--wait-command`. They run in the invoking spm process and do not create background services.

Add a periodic health check:

```bash
spm start --name api \
  --health-http http://127.0.0.1:3000/health \
  --health-interval 30s \
  --health-timeout 5s \
  --health-retries 3 \
  --health-action restart \
  node -- server.js
```

Inspect health state and logs:

```bash
spm health api
spm logs api --health
```

Periodic checks use short-lived systemd oneshot units and timers; spm still does not run a daemon. The default action is `none`, which only records failures. Available actions are `none`, `restart`, and `stop`.

## Resource limits and security

Resource options map directly to systemd cgroup controls:

```bash
spm start --name api \
  --max-memory 512M \
  --max-cpu 200% \
  --max-tasks 100 \
  --open-files 65535 \
  node -- server.js
```

For services, `--max-memory` and `max_memory` use the same size syntax.
Linux sets a cgroup hard limit. If the kernel kills the process, its restart
policy determines whether it starts again. Windows, including Windows Server,
sets a Job Object limit on total committed memory for the service and its
descendants. A request that exceeds the limit fails. On macOS, spm samples
the main process's resident memory every 30 seconds and restarts the service
if the sample exceeds the threshold. This restart is independent of the
policy for ordinary process exits.

Apply a security preset:

```bash
spm start --name api --sandbox basic node -- server.js
spm security api
```

`basic` protects the home directory and system paths. `strict` adds kernel, module, and SUID restrictions. The working directory remains writable. User-mode sandboxing requires unprivileged user namespaces; run `spm doctor` to check support.

Advanced systemd settings are available without editing a unit:

```bash
spm start --name api \
  --after network-online.target \
  --requires redis.service \
  --exec-start-pre '/usr/bin/test -f /opt/api/config.json' \
  --exec-reload '/bin/kill -HUP $MAINPID' \
  --property Nice=5 \
  node -- server.js

spm reload api
```

Core properties controlled by spm, such as `ExecStart`, `WorkingDirectory`, `Environment`, `Restart`, and `User`, cannot be overridden with `--property`.

## Multiple instances

Run several fork-mode instances with a systemd template unit:

```bash
spm start server.js --name api --instances 4 \
  --env 'PORT=300{{instance}}'

spm scale api 8
spm restart api
spm logs api -f
```

Each instance receives `SPM_INSTANCE` and `NODE_APP_INSTANCE`. `{{instance}}` is replaced in arguments, environment values, and PID files. Restarts are rolling and scaling leaves unchanged instances running.

This is not PM2 cluster mode: instances do not share a listening socket. Give each instance a different port behind a load balancer, or make the application use `SO_REUSEPORT`. Instances cannot currently be combined with schedules, cron restart, readiness probes, or health checks.

## Optional: mise integration

If a project uses mise, add `--mise` to run the application through `mise exec --`:

```bash
cd /opt/my-app
mise install
spm start --name api --mise node -- app.js --port 3000
```

The shorter script form works too:

```bash
spm start app.js --name api --mise
```

spm does not pin the resolved Node.js or other tool binary. Tool versions and `[env]` from `mise.toml` are reevaluated whenever the service starts. After changing a version, use a normal restart:

```bash
mise use node@24
spm restart api
```

Use `--no-mise` with `--force` to remove an inherited mise setting. In system mode with `--user`, spm finds mise from the target user's home directory and search paths instead of root's environment.

Snap normally launches mise through `snap run`, which can move child processes out of the service cgroup. spm detects a classic Snap installation and invokes its internal mise executable directly, preserving process cleanup, resource accounting, limits, and unit-scoped logs.

mise support is optional. spm does not install mise or any language runtime.

## Native systemd access

spm creates ordinary systemd units, so native tools continue to work:

```bash
systemctl --user status spm-api.service
journalctl --user --unit spm-api.service --follow   # --log journal services
systemctl --user cat spm-api.service
```

`spm status` intentionally shows native systemctl output. `spm show` and `spm describe` show the friendlier spm summary. `spm cat` prints the final unit, while `spm edit` stores manual changes in a drop-in that survives `spm start --force`.

Existing simple units can be imported:

```bash
spm import /etc/systemd/system/api.service --name api
```

spm refuses unit semantics it cannot preserve safely, such as socket activation and oneshot services.

Saved normalized configurations use mode `0600` and live in:

```text
~/.config/spm/services/<name>.json
/etc/spm/services/<name>.json    # system mode
```

## PM2 command map

| PM2 | spm |
| --- | --- |
| `pm2 start index.js --name api` | `spm start index.js --name api` |
| `pm2 start api worker` | `spm start api worker` |
| `pm2 ls` | `spm list` |
| `pm2 show api` | `spm show api` |
| `pm2 logs api` | `spm logs api -f` |
| `pm2 restart api` | `spm restart api` |
| `pm2 reload api` | `spm reload api` |
| `pm2 stop api` | `spm stop api` |
| `pm2 delete api` | `spm delete api` |
| `pm2 sendSignal SIGUSR2 api` | `spm signal SIGUSR2 api` |
| `pm2 jlist` | `spm list --json` |
| `pm2 monit` | `spm list --watch` |
| `pm2 start app.js -i 4` in fork mode | `spm start app.js -i 4` |
| `pm2 scale api 8` | `spm scale api 8` |
| `pm2 startup` | `spm startup` |
| `pm2 save` | Not needed; spm enables services when they are created. |
| PM2 ecosystem file | `spm import pm2 ecosystem.config.js -o spm.toml`, then `spm apply spm.toml` |

## Migrating from PM2 or Supervisor

`spm import pm2` and `spm import supervisor` convert another process manager's
configuration into [declarative](#declarative-configuration) `spm.toml`
entries. They work on Linux, macOS, and Windows and install nothing, so you can
review the result before switching over:

```bash
spm import pm2 ecosystem.config.js --env production -o spm.toml   # ecosystem file
spm import pm2 -o spm.toml                    # running processes (pm2 jlist, else ~/.pm2/dump.pm2)
spm import supervisor /etc/supervisor/supervisord.conf -o spm.toml
spm import supervisor -o spm.toml            # find supervisord.conf the way supervisord does
spm validate spm.toml
pm2 delete all        # or: supervisorctl stop all
spm apply spm.toml
```

- **pm2** reads `ecosystem.config.js`, `.cjs`, and `.mjs` files through `node`,
  as well as ecosystem JSON, `pm2 jlist` output, and `dump.pm2`. It maps
  `script`, `args`, `interpreter`, `interpreter_args`/`node_args`, `cwd`, `env`
  (plus `env_<NAME>` with `--env NAME`), `instances`, `autorestart`,
  `restart_delay`, `max_restarts`, `max_memory_restart`, and `cron_restart`.
  When it reads live state, it drops the shell environment that pm2 inherited,
  and it imports stopped apps as disabled. pm2's own modules, such as
  `pm2-logrotate`, are skipped and listed. Shell session variables pm2
  inherited (`PWD`, `SSH_*`, `XDG_*`, `TERM`, and so on) are dropped too.
  pm2 options written after the script's arguments, such as
  `--max-memory-restart 500M`, reach the script instead of pm2; the import
  moves them into the matching setting and notes it.
  `max_memory_restart` becomes `max_memory` on every platform. Linux and
  Windows apply native memory limits. macOS periodically checks resident
  memory and restarts the service when it exceeds the threshold.
- **supervisor** reads every `[program:x]` section and follows `[include]`.
  Without a path it searches where supervisord does, in the same order:
  `../etc/supervisord.conf` and `../supervisord.conf` next to the
  `supervisord` executable, `./supervisord.conf`, `./etc/supervisord.conf`,
  `/etc/supervisord.conf`, then `/etc/supervisor/supervisord.conf`. It prints
  the file it chose.
  It maps `command`, `directory`, `environment`, `autostart`, `autorestart`,
  `startretries`, `user`, `numprocs`, `stopsignal`, and `stopwaitsecs`, and
  expands `%(program_name)s`, `%(here)s`, and `%(ENV_X)s`. Supervisor's
  `autostart = false` becomes `enable = false`. Supervisor has no native
  per-program memory or CPU quotas. Limits set outside its config, such as in
  the supervisord systemd unit, need to be migrated separately.

Settings with no spm equivalent, such as watch mode, cluster load-balancing,
and log file paths, are listed in `# NOTE:` comments above each service. So are
settings the current platform does not support, which are dropped: on macOS and
Windows that includes instances, `cron_restart`, and start
limits. `user` and `group` are kept only with `spm --system import ...`.
Without `-o`, the declarations are printed to stdout.

## Agent and MCP integration

`spm` includes a local stdio MCP server so Codex and other MCP clients can
inspect and manage services through focused, structured tools:

```bash
spm mcp
```

The repository also ships an agent skill,
[`plugins/spm/skills/spm/SKILL.md`](plugins/spm/skills/spm/SKILL.md), that
teaches an agent to start long-lived processes with spm instead of `&` or
`nohup`, to check them with bounded log reads, and to ask before deleting or
using `--system`. Any agent that reads `SKILL.md` files can use it; copy the
`spm` directory into the agent's skills folder (for example
`~/.claude/skills/` or `~/.codex/skills/`).

### Claude Code plugin

The plugin bundles the MCP server and the skill:

```bash
claude plugin marketplace add eyvant/spm
claude plugin install spm@eyvant-spm
```

Inside a session, `/plugin marketplace add eyvant/spm` does the same. The
plugin runs the `spm` on your `PATH`, so install spm first.

### Codex

Add it to Codex after installing `spm`:

```bash
codex mcp add spm -- spm mcp
```

Or add the server directly to `~/.codex/config.toml` (or a trusted project's
`.codex/config.toml`):

```toml
[mcp_servers.spm]
command = "spm"
args = ["mcp"]
default_tools_approval_mode = "writes"
```

Restart the Codex client after changing its configuration. The server exposes
read-only tools for listing, inspecting, diagnostics, and bounded log reads,
plus focused write tools for creating and controlling services. The
`spm_run_cli` escape hatch covers all other non-interactive CLI functionality,
including schedules, signals, scaling, configuration revisions, declarative
apply/diff, import/export, health, and native inspection. Interactive editors
and unbounded `logs --follow` or `list --watch` calls are intentionally rejected
because an MCP tool call must finish. The general CLI tool and service deletion
are marked destructive so MCP hosts can request approval. Machine-wide calls
use the tool's `system` option and remain subject to normal platform privilege
checks.

With `spm_run_cli`, use the same argument order as the CLI, for example
`["schedule", "--interval", "1h", "./cleanup.sh", "--", "--dry-run"]`.
With `spm_create_service`, use a command array such as
`["./server", "--port", "3000"]`.

### Claude Code without the plugin

```bash
claude mcp add spm -- spm mcp
```

Run `/mcp` inside Claude Code to verify that the server is connected and its
tools are available.

### Cursor and VS Code

Use the install buttons in [Built for coding agents](#built-for-coding-agents),
or add `{"command": "spm", "args": ["mcp"]}` as a stdio server named `spm` in
`.cursor/mcp.json` or VS Code's `mcp.json` (under `servers`).

### Claude Desktop

For Claude Desktop, add the following entry to
`claude_desktop_config.json` and fully restart the app:

```json
{
  "mcpServers": {
    "spm": {
      "command": "spm",
      "args": ["mcp"]
    }
  }
}
```

Claude Desktop may start with a minimal `PATH`. If it cannot find `spm`, replace
the command with the absolute path to `spm` or `spm.exe`. On Windows the config
file is normally `%APPDATA%\Claude\claude_desktop_config.json`; on macOS it is
`~/Library/Application Support/Claude/claude_desktop_config.json`.

Secrets should stay in an environment file referenced by `env_file`; do not put
secret values directly in MCP tool arguments.

## Shell completion

Bash:

```bash
mkdir -p ~/.local/share/bash-completion/completions
spm completion bash > ~/.local/share/bash-completion/completions/spm.bash
```

Zsh:

```zsh
mkdir -p ~/.zfunc
spm completion zsh > ~/.zfunc/_spm
fpath=(~/.zfunc $fpath)
autoload -Uz compinit && compinit
```

Fish:

```fish
mkdir -p ~/.config/fish/completions
spm completion fish > ~/.config/fish/completions/spm.fish
```

Completion understands subcommands, options, enum values, and managed service names. It switches to system services when `--system` is present.

PowerShell:

```powershell
spm completion powershell | Out-String | Invoke-Expression
```

## Troubleshooting

Start with:

```bash
spm doctor
spm status NAME
spm logs NAME -n 100
```

For system mode:

```bash
sudo spm --system doctor
sudo spm --system status NAME
```

`doctor` checks systemd features, manager access, `XDG_RUNTIME_DIR`, lingering, journald, unit permissions, mise, user namespaces, and whether the spm executable path is stable. `FAIL` returns a non-zero exit status; `WARN` reports a risk without failing.

Every command also has focused help:

```bash
spm --help
spm start --help
spm schedule --help
spm logs --help
```

## Build and test

```bash
go test -race ./...
go vet ./...
go build -o spm ./cmd/spm
```

Release builds inject the version with ldflags:

```bash
go build \
  -ldflags "-X github.com/eyvant/spm/internal/app.version=0.1.0" \
  -o spm ./cmd/spm
```

GitHub Actions runs tests, vet, builds, and real lifecycle integration tests on
Ubuntu, Windows Server, and macOS runners. Every platform exercises user and
system scopes, lifecycle operations, logs, restart behavior, dependencies, and
declarative validate/apply/diff. Linux additionally verifies native systemd
units and timers, Windows verifies Startup shortcuts, SCM dependencies and
service accounts, and macOS verifies LaunchAgents and LaunchDaemons. Releases
include Linux, Windows, and macOS archives.

## License

spm is available under the [MIT License](LICENSE).

## Current limitations

- Linux requires systemd. Windows 10/11 and Windows Server use the per-user
  Startup folder and the Service Control Manager. macOS uses launchd.
- Windows currently supports the core lifecycle, logs, restart policies,
  readiness checks, user/system scopes, and selectable system accounts.
  Health timers, instances, resource limits, and systemd unit import remain
  Linux-specific. Scheduled system tasks on Windows currently use SYSTEM,
  LocalService, or NetworkService. macOS supports the common lifecycle, logs,
  declarations, restart policies, readiness checks, dependencies, and both
  LaunchAgent and LaunchDaemon scopes.
- On Windows and macOS, `spm logs` reads spm's own log files and supports
  service names, `--lines`, `--follow`, `--grep`, `--spm` and `--scheduler`,
  but not `--since`, `--until`, `--boot` or `--output`.
- Cross-platform schedules use native activation plus shared SPM semantics;
  see [the scheduling design](docs/cross-platform-scheduling.md).
- PM2 cluster-mode socket sharing, watch mode, deployment, and remote management are not implemented.
- `--instances` provides fork-mode instances, not PM2 cluster mode.
- spm does not install language runtimes or runtime managers.
