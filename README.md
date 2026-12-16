<img src="docs/logo.svg" alt="syno" width="180">

[![Test](https://github.com/babarot/syno/actions/workflows/test.yaml/badge.svg)](https://github.com/babarot/syno/actions/workflows/test.yaml)

Understand your Synology NAS with a CLI for people and an MCP server for AI agents.

syno reads how your NAS is set up and running through the DSM Web API, without opening the DSM web UI or connecting over SSH: system health, storage, containers, packages, shared folders, users and scheduled tasks, how the NAS can be reached from outside, and its logs. Each of these commands has an MCP tool that gives an AI agent the same JSON, and leaves out fields that can hold secrets, such as passwords and the scripts of tasks. syno also finds a NAS on the network without logging in, the way [Synology's Web Assistant](https://finds.synology.com/) does, runs a health check you can call from cron, and can start or stop containers and wake the NAS.

```console
$ syno discover
NAME   IP             MAC                 DSM                         SOURCE
nas    192.168.1.10   90:09:d0:12:34:56   https://192.168.1.10:5001   mdns,arp

$ syno doctor
✓ pools               1 pool healthy
! volumes             /volume1 88% used
✓ disks               4 disks healthy
✓ disk-temperature    hottest disk is 38°C
! scrubbing           Pool 1 has no scrubbing schedule
✓ system-temperature  52°C, no warning from DSM
✓ reboot              no reboot pending
✓ dsm-update          DSM is up to date
✓ security-advisor    no findings in 31 checks (home checklist), last scan 3 days ago
✓ notifications       a destination is set for push
✓ ups                 no UPS is used
✓ recent-errors       no error in the last 7 days (30 notifications kept, the oldest 74 days ago)
✓ backup              Local Copy 1 last succeeded 7 hours ago, next 2026/12/03 03:00 (integrity checks are not looked at)
- baseline            no baseline saved (syno baseline save makes one)
✓ certificates        2 certificates valid, next expiry in 64 days

12 ok, 2 warn, 1 skip
```

syno is not affiliated with or endorsed by Synology Inc. Synology and DSM are trademarks of Synology Inc.

## Install

Archives for macOS and Linux (arm64 and x86_64) are on the [releases page](https://github.com/babarot/syno/releases).

With Go:

```bash
go install github.com/babarot/syno@latest
```

With Nix, from [babarot/nur-packages](https://github.com/babarot/nur-packages):

```bash
nix profile install github:babarot/nur-packages#syno
```

## Verifying a release

Each archive of a release, and its checksums file, comes with a [build provenance attestation](https://docs.github.com/en/actions/security-for-github-actions/using-artifact-attestations/using-artifact-attestations-to-establish-provenance-for-builds) made by the release workflow. Check that an archive you downloaded was built by that workflow from this repository with the [GitHub CLI](https://cli.github.com/manual/gh_attestation_verify):

```bash
gh attestation verify syno_linux_amd64.tar.gz \
  --repo babarot/syno \
  --signer-workflow babarot/syno/.github/workflows/release.yaml \
  --source-ref refs/heads/main
```

A checksum taken from the same release only shows that the download matches that release; the attestation also shows that the archive was built by this repository's release workflow, not uploaded from somewhere else. Releases before the first one with attestations have none.

## Quick start

```bash
syno discover   # find the NAS on the local network
syno login      # log in once and save it as a profile
syno status     # system, pools, volumes and disks
syno doctor     # health checks, with an exit status for monitoring
syno dashboard  # the same on a web page, refreshed while it is open
```

Storage information needs an account in the administrators group.

## Commands

### discover

Finds Synology NAS on the local network without logging in. Candidates come from mDNS, from the ARP table (Synology's MAC address prefixes) and, with `--scan`, from a sweep of the local /24 networks for the DSM ports 5000 and 5001. Each candidate is then checked for a DSM Web API.

```bash
syno discover
syno discover --scan --json
```

### login

Logs in to DSM, then saves the NAS and the account as a profile and the password in the OS keyring. Without `--host`, the NAS is found with `discover`. Before the password is sent, the server certificate is checked; see [Security](#security).

```bash
syno login
syno login --host https://192.168.1.10:5001 -u admin --profile home
```

When the account uses 2FA, syno asks for a code once and saves the device token DSM issues, so later commands do not ask again.

Commands share one DSM session per profile instead of logging in each time, which saves about a third of a second per command. When DSM no longer accepts the session, the next command logs in again with the saved password. `syno logout` ends the session; the password stays saved.

A profile keeps the address it was logged in with, so an IP address handed out by DHCP can go stale. When the NAS answers mDNS (`syno discover` shows `mdns` under SOURCE), log in with its name instead, which is the NAME column with `.local` added. Give the existing profile name to update that profile; syno asks once more about the certificate, since the URL is new.

```bash
syno login --host https://nas.local:5001 --profile home
```

The same name works for ssh, scp and rsync with an entry in `~/.ssh/config`:

```
Host nas
  HostName nas.local
  User admin
```

The Linux release binaries cannot resolve `.local` names. On Linux, use a name from your local DNS or DDNS, or reserve the address in the router's DHCP settings.

### profile

```bash
syno profile list           # the current profile is marked with *
syno profile use office
syno profile remove office  # also removes its password from the keyring
```

`remove` keeps the keyring items when another profile uses the same URL and account.

Every command that logs in uses the profile given by `--profile` (`-p`), then `SYNO_PROFILE`, then the current profile.

### status

Shows the system, CPU and memory usage, storage pools, volumes and disks. `Drive bays` counts the bays of the NAS itself, without M.2 slots and expansion units, and names the empty ones. `SCRUBBED` is when data scrubbing last finished on the pool, and says so when it has no schedule; while it or another task such as replacing a drive runs, `STATUS` shows how far it has got, and the time left when DSM estimates it. `READ` and `WRITE` are what the volume reads and writes per second at the moment, which DSM measures every few seconds; `--json` also has how busy each volume and disk is. For each disk, `LIFE` is the life left that DSM estimates, which it does for most SSDs and not for HDDs, `POWER-ON` is how long the disk has run, from SMART, and `LISTED` is whether the disk is on Synology's compatibility list for the model. `--json` prints the same as JSON with sizes in bytes, and `--raw` prints the API responses as they are.

```console
$ syno status
SYSTEM
  Host          https://192.168.1.10:5001
  Model         DS923+
  Serial        0000ABCDE0000
  DSM           DSM 7.2.2-72806 Update 4
  Uptime        12d 3h 4m
  Temperature   52°C
  CPU           4%
  Memory        21% of 3.8 GB
  Drive bays    4 of 4 used

POOL     STATUS   TYPE   DISKS   USED      TOTAL     USE%   SCRUBBED
Pool 1   normal   SHR    4       19.1 TB   21.8 TB   88%    20d ago

VOLUME     STATUS   FS      POOL     USED      TOTAL     USE%   READ       WRITE
/volume1   normal   btrfs   Pool 1   18.6 TB   21.1 TB   88%    1.2 MB/s   64.0 KB/s

DISK      MODEL                        SIZE     STATUS   SMART    TEMP   LIFE   POWER-ON   LISTED   POOL
Drive 1   WDC WD80EFZZ-68BTXN0         7.3 TB   normal   normal   37°C   -      2.7y       yes      Pool 1
...
```

### doctor

Runs health checks and reports each as ok, warn, fail, unknown or skip. `syno doctor --list` shows every check:

| Check | What it looks at |
|-------|------------------|
| `pools` | Failed or missing disks, and DSM's status of each storage pool; a running data scrubbing, or a task DSM does not flag such as replacing a drive, is not a problem |
| `volumes` | Usage against the thresholds, and DSM's status of each volume |
| `disks` | Disk status, SMART, the remaining life DSM estimates and uncorrectable sectors |
| `disk-temperature` | Disk temperatures against the thresholds |
| `scrubbing` | Whether data scrubbing is scheduled and when it last ran, or how far a running one has got |
| `system-temperature` | DSM's own temperature warning |
| `reboot` | A reboot pending to finish an update |
| `dsm-update` | A newer DSM (the NAS asks Synology's update server) |
| `package-update` | Security updates of the installed packages in Package Center. Other updates are only counted |
| `security-advisor` | The checks of the last Security Advisor scan that did not pass, the age of the scan, and whether its checklist enables at least half the checks of DSM's home checklist, since "no findings" means little when almost nothing is checked |
| `notifications` | Whether DSM has somewhere to send notifications: mail on with a recipient in a notification profile, push on with a paired device, a webhook, or SMS on with a number. Unknown when a channel cannot be read and none is ready |
| `ups` | A UPS DSM watches that is not connected, runs on battery or is low. Ok when no UPS is used; a status syno does not know is unknown |
| `recent-errors` | Error notifications of DSM's notification center in the last 7 days, by their key, category and time; `syno notification` shows their text. Unknown when DSM keeps so few notifications that the 7 days are not all there |
| `backup` | Hyper Backup tasks whose last run failed or was partial, whose last success is older than `backup_age_days`, whose scheduled run was missed or schedule is off, or whose settings changed since the last backup. Skipped without Hyper Backup tasks; other backup apps are not checked |
| `baseline` | Changes since the baseline saved with `syno baseline save`: fails on a new administrator or root script, warns on other changes, unknown for parts it could not compare. Skipped without a baseline |
| `certificates` | Broken, expired and expiring certificates |
| `containers` | Running containers that are unhealthy or keep restarting. Stopped ones are only counted. Skipped without Container Manager |

```bash
syno doctor --skip dsm-update   # turn checks off
syno doctor --only volumes,disks
syno doctor --json
```

The exit status follows the Nagios plugin convention, so `syno doctor` can be used from cron or a monitoring system as it is:

| Exit status | Meaning |
|-------------|---------|
| 0 | Every check is ok or skipped |
| 1 | At least one check warns |
| 2 | At least one check fails |
| 3 | A check could not run, the NAS could not be reached, or the settings are invalid |

### container

Lists the containers of Container Manager with their state, health check and Docker Compose project. Stopped containers are listed too, unlike `docker ps`, so that a container that went down after a deploy is not missed. Environment variables are never read or printed.

```console
$ syno container list
NAME          STATE     HEALTH      PROJECT   IMAGE                   STATUS
web-app-1     running   healthy     web       example/app:latest      Up 2 days
web-db-1      exited    unhealthy   web       postgres:16             Exited (1) 3 hours ago
proxy         running   -           -         nginx:latest            Up 5 days
```

```bash
syno container list --running
syno container list --project web --json
```

`--usage` adds the CPU and memory each running container uses, as `docker stats` shows them: 100% CPU is one core, and memory leaves out the page cache. CPU needs two samples of the stats, so it takes a second or two longer.

```console
$ syno container list --running --usage
NAME        STATE     HEALTH    PROJECT   IMAGE                CPU    MEM       STATUS
web-app-1   running   healthy   web       example/app:latest   4.2%   31.5 MB   Up 2 days
proxy       running   -         -         nginx:latest         0.1%   4.5 MB    Up 5 days
```

`start`, `stop` and `restart` act on containers, one after another in the order given. syno asks before changing anything, and `--yes` skips the question, as scripts and AI agents need. Each action takes a few seconds. Starting a running container or stopping a stopped one does nothing. When a container fails to start, syno shows the reason Docker gave, which DSM does not, and leaves the rest alone.

```console
$ syno container restart web-app-1
Restart web-app-1 on https://192.168.1.10:5001? [y/N] y
Restarting web-app-1 ... done in 5.1s, running.

$ syno container start old-job --yes
Starting old-job ... failed.
Error: start old-job: network 3d0e823bc093 not found (SYNO.Docker.Container.start: error (code 1301))
```

### package

Lists the installed packages with the latest version in Package Center. LATEST shows the newer version when there is one, marked `(security)` for a security update, `-` when the package is up to date, and `?` when Package Center does not know the package, as with third-party ones. Nothing is updated.

```console
$ syno package list
ID            NAME            VERSION        LATEST                     STATUS
FileStation   File Station    1.4.2-1575     -                          running
git           Git             2.53.0-40      ?                          running
MariaDB10     MariaDB 10      10.11.6-1369   10.11.11-1551 (security)   stop
WebStation    Web Station     4.2.3-0522     4.3.1-0530                 running
```

```bash
syno package list --outdated
syno package list --json
```

### share

Lists the shared folders by the space they use, the largest first, to see what fills a volume. FLAGS shows `hidden`, `encrypted`, `read-only`, `usb` and `recycle-bin` where they apply.

```console
$ syno share list
NAME     VOLUME     USED       FLAGS
media    /volume1   8.4 TB     recycle-bin
homes    /volume1   120.0 GB
photo    /volume1   96.5 GB
docker   /volume1   0 B        hidden
```

`--recycle` also sums what each recycle bin holds, the space emptying it would free. The NAS sums the files one by one, about 5,000 a second, so a recycle bin with many files takes a while; syno gives up after 2 minutes.

```console
$ syno share list --recycle
NAME     VOLUME     USED       RECYCLE BIN   FLAGS
media    /volume1   8.4 TB     150.2 GB      recycle-bin
homes    /volume1   120.0 GB   -
```

```bash
syno share list --json
```

### account

Lists who can sign in and what runs on the NAS: the local users with whether each is disabled, an administrator and using 2FA, who DSM requires to use 2FA, and the tasks of Task Scheduler with the user each runs as and when it runs next. A task that runs a user-defined script as root shows `(script)` after `root`.

```console
$ syno account list
USERS
NAME      STATUS     ADMIN   2FA   EMAIL
admin     disabled   yes     no    -
alice     active     yes     yes   alice@example.com
guest     disabled   no      no    -

ADMINISTRATORS  admin, alice
2FA REQUIRED    none

TASKS
NAME     TYPE           RUN AS          ENABLED   NEXT RUN
backup   script         root (script)   yes       2026-12-02 03:00
cleanup  event_script   root (script)   yes       bootup
```

`--json` adds the schedule, the triggering event and the mail notification of each task. The script a task runs is not shown, since it can hold secrets; open the task in DSM to read it. Users of a directory such as LDAP are not listed. A part that DSM does not answer shows the error in its place, and the rest is still shown; in JSON its list is `null`, which is not the same as empty.

```bash
syno account list --json
```

### access

Shows how the NAS can be reached, on the LAN and from outside: QuickConnect and the services it exposes, UPnP and the port forwarding DSM set up on the router, DDNS host names, reverse proxy rules, SSH and Telnet, the system services that run (SMB, NFS, AFP and FTP with their main settings), the firewall, auto block, account protection, and the addresses of the NAS. An IPv6 address marked `(global)` can be reached from the internet unless the router blocks it.

```console
$ syno access
QuickConnect       off
  ID               mynas
  relay            on
  services         mobile_apps, dsm_portal
  UPnP             on (cloudstation)
Router             not set up in DSM
  forwarding       none (unverified)
DDNS               none
Reverse proxy      1
  app              https://app.example.com:443 -> http://localhost:3001
SSH                on, port 22
Telnet             off
Firewall           off (profile default)
Auto block         on, after 10 failed sign-ins within 5 minutes
Services           chronyd, nfs-server, pkg-synosamba-smbd, rsyncd, snmpd (static)
  SMB              on, protocol 1 to 3 (DSM's numbers)
  NFS              on, v4 too
  AFP              off
  FTP              off
Account protection off
Addresses
  eth0             192.168.1.10, 2001:db8:1:2::10 (global), fe80::10

The NAS cannot see the router: ports forwarded on it by hand, its firewall for IPv6, and whether the NAS can actually be reached from the internet. Check those on the router, or by connecting from outside. A service on the LAN can be reached from outside too, when the router forwards its port or does not block connections to a global IPv6 address of the NAS.
```

The provider credentials of DDNS and the custom headers of reverse proxy rules are not shown. SMB versions are shown as DSM's numbers, since how they map to SMB1, SMB2 and SMB3 has not been checked. DDNS records and port forwarding rules are marked unverified, since their fields have not been checked against a NAS that has them.

```bash
syno access --json
```

### log

Summarizes the log lines of a period and shows the newest of them. `--type connection` (the default) reads the connection log: each line gets a kind (`sign-in`, `sign-in-failed`, `share-access`, `connect-failed` or `other`) and the class of the address it came from (`lan`, `link-local`, `loopback`, `nas-prefix` for the NAS's own IPv6 prefix, `cgnat`, `public` or `unknown`). The summary counts every line of the period, not only those shown.

```console
$ syno log --since 2026-11-19 --until 2026-11-30 --limit 3
Connection log, 2026-11-19T00:00:00+09:00 to 2026-11-30T00:00:00+09:00: 916 lines; the log starts at 2026/09/13 02:04:03

KIND       sign-in 16, share-access 19, connect-failed 881
USER       SYSTEM 881, alice 29, bob 6
CLASS      lan 914, nas-prefix 2

SOURCE                     CLASS        LINES
192.168.1.26               lan          881
laptop(192.168.1.37)       lan          27
192.168.1.46               lan          4
2001:db8:1:2::50           nas-prefix   2

LINES   PATTERN
881     Host [X] failed to connect via [X] due to [X].
19      User [X] from [X] via [X] accessed shared folder [X].
11      User [X] from [X] signed in to [X] successfully via [X].
5       User [X] from [X] logged in successfully via [X].

TIME                  USER     KIND             CLASS   MESSAGE
2026/11/29 22:55:41   SYSTEM   connect-failed   lan     Host [192.168.1.26] failed to connect via [SMB] due to [SMB1 not permitted].
2026/11/29 22:55:41   SYSTEM   connect-failed   lan     Host [192.168.1.26] failed to connect via [SMB] due to [SMB1 not permitted].
2026/11/29 22:55:40   SYSTEM   connect-failed   lan     Host [192.168.1.26] failed to connect via [SMB] due to [SMB1 not permitted].
```

`--kind` shows only lines of some kinds, such as `--kind sign-in,sign-in-failed`. `--type system` reads the system log, which records tasks and users created, updates and restarts, `--type login` lists the sign-ins Security Advisor found unusual, and `--type current` lists the clients connected now or recently with the class of their address. `--since` and `--until` take a date, a time, or a duration back from now such as `24h` or `7d`; the period defaults to the last 7 days. DSM keeps only so many lines, so the output says where the log starts.

The lines hold text anyone can type at a sign-in page, and an AI agent may read the output of the command as well as that of `syno_logs`. Both therefore show a user name that is not a local user as `unknown-user`, a connection log line that matches no known template as `(unparsed line)`, and cut user agents to 200 characters. `--raw` shows the lines as DSM wrote them; run it yourself rather than through an agent. A class of `lan` does not prove a connection came from inside: VPN clients, tunnels and reverse proxies make outside clients look local.

```bash
syno log --json
```

### notification

Shows what DSM's notification center has told, as text, the newest first: low space, DSM and package updates, drives detected or replaced, scrubbing, containers that stopped unexpectedly and the like.

```console
$ syno notification --limit 4
30 notifications kept, the oldest from 2026-09-19 15:11:59

TIME                  LEVEL   CATEGORY            MESSAGE
2026-11-29 01:42:40   info    System              DSM update is ready to be installed on nas.
2026-11-27 23:21:17   info    Package Center      OAuth Service has been updated automatically.
2026-11-21 02:28:39   error   Container Manager   Container web-1 stopped unexpectedly. Go to Container Manager for more information
2026-10-26 11:35:38   warn    Storage             Volume 1 on nas is running out of available capacity.
```

DSM keeps only its latest notifications (30 on DSM 7.2.2), so the output says how many there are and when the oldest is from. `--level warn` shows warnings and errors, and `--since` and `--until` take the same forms as in `syno log`.

A notification can carry text that someone other than DSM or the NAS's administrators chose, such as a script's message. A value is shown only when its placeholder is of a kind DSM fills itself (dates, sizes, IDs, versions, addresses, names the administrators give) and the value has that kind's shape; others are shown as `[X]`, a user name that is not a local user as `unknown-user`, and a notification without a known template as `(unrendered notification)`, in the command as in `syno_notifications`. This keeps out text typed by outsiders and the messages of programs that notify under their own keys; a program on the NAS that deliberately uses one of DSM's keys can still put a short line where a name goes. `--raw` shows everything as DSM wrote it; run it yourself rather than through an agent.

```bash
syno notification --json
```

### backup

Shows the tasks of Hyper Backup: what each backs up and where, the result of its last run, when it last succeeded, when it runs next, and whether its settings changed since the last backup.

```console
$ syno backup
NAME           LAST RESULT   LAST SUCCESS          NEXT RUN           SOURCES             TARGET
Local Copy 1   done          2026/12/02 03:02:55   2026/12/03 03:00   homes, DNS Server   share:nas_1

Only Hyper Backup tasks are listed: Active Backup, USB Copy, Cloud Sync and snapshots are not, so no task here does not mean nothing is backed up. Integrity checks are not looked at.
```

The credentials of the destinations are not read. `syno doctor`'s `backup` check judges the same tasks.

```bash
syno backup --json
```

### baseline

Tells what changed since the baseline you saved: who can sign in, the administrators, the tasks and the scripts they run, and how the NAS can be reached. The baseline is what you checked and accepted, not a recommended configuration.

```console
$ syno baseline save            # save the state now; later, accept changes by saving again
$ syno baseline diff
Changes since the baseline saved 2026-12-02 11:50:

✗ administrators
    + {"name":"mallory"}

! terminal
    - {"ssh":false,"ssh_port":22,"telnet":false}
    + {"ssh":true,"ssh_port":22,"telnet":false}
$ syno baseline show            # when it was saved, of which NAS, records per part
```

A new administrator, or an enabled user-defined script that runs as root (added, enabled, changed to root, or with its script changed), fails; other additions and changes warn; removals are only listed. `syno doctor`'s `baseline` check reports the same, and is skipped until a baseline is saved.

Each part is compared as a whole set of records, so a record added under an existing name and a change of state both show. A part that could not be read, that the baseline lacks or that changed shape in a newer syno is not compared and is reported as such; a baseline of another NAS (its serial number differs) is not compared at all. `save` refuses when a part cannot be read, unless `--partial`.

The baseline is kept per profile under `~/.config/syno/baseline/`, readable by you only. It holds user names and a SHA-256 fingerprint of each task's script, never the script, and no email address. `save` asks before replacing a baseline unless `--yes` is given; run it yourself after checking the changes, not through an agent.

### wake

Starts the NAS with a Wake-on-LAN magic packet, broadcast on the local network. No login is needed. `syno login` saves the MAC addresses of the NAS in the profile for this, since they cannot be asked for while the NAS is off; for a profile saved before, the ARP table of this machine or `--mac` is used.

```bash
syno wake
syno wake --wait                    # wait until DSM answers (up to --timeout, 5m)
syno wake --mac 00:11:32:12:34:56
```

Wake-on-LAN has to be on in DSM (Control Panel > Hardware & Power); `syno login` says so when it is off. The packet does not cross routers or VPNs, so run `syno wake` on the same network as the NAS.

### dashboard

Serves a web page on `127.0.0.1` with the health checks, CPU and memory, storage, disks, shared folders, recycle bins, containers and updates of the NAS, each refreshed at its own pace: CPU and memory every 5 seconds, containers every 30 seconds, storage every minute, the checks and shared folders every 5 minutes, and recycle bins and updates hourly. The page only reads. `syno dash` is short for it.

```console
$ syno dashboard
Dashboard: http://127.0.0.1:52817/?token=3f9c...
Stop with Ctrl-C.
```

It opens the URL in a browser unless `--no-open` is given, and listens on any free port unless `--port` is given. The page shows every profile, one tab each, or only the one given by `--profile`. The NAS is asked only while a page is open and in front, with one session per profile, so several open pages cost no more than one. Two things run only when the page opens and then hourly, each with a button to run it at once: the checks for DSM and package updates, which make the NAS ask Synology's servers, and the sums of the recycle bins, which make the NAS read every file in them.

### api

Calls any DSM Web API with the saved account and prints the `data` field of the response as JSON. DSM has hundreds of APIs and few are documented, so this is the way to look around. The path and the latest version of each API come from `SYNO.API.Info`.

```bash
syno api --list storage                   # the APIs the NAS provides (no login needed)
syno api SYNO.Core.System info
syno api SYNO.Core.Share list -f additional='["share_quota"]'
```

For APIs that take JSON parameters, `-f` values that are not valid JSON are sent as JSON strings, so `-f name=homes` works as well as `-f 'name="homes"'`. A value that is valid JSON is sent as it is: quote a number the API expects as a string, as in `-f 'id="123"'`.

### mcp

Runs an MCP server over stdio, so that an AI assistant such as Claude Code can answer questions like "how much space is left?" or "is any container down?". The tools only read, and give the same JSON as the commands:

| Tool | Same as |
|------|---------|
| `syno_status` | `syno status --json` |
| `syno_doctor` | `syno doctor --json`, with `skip` and `only` |
| `syno_containers` | `syno container list --json`, with `running`, `project` and `usage` |
| `syno_packages` | `syno package list --json`, with `outdated` |
| `syno_shares` | `syno share list --json`, with `recycle` |
| `syno_accounts` | `syno account list --json` |
| `syno_access` | `syno access --json` |
| `syno_notifications` | `syno notification --json`, with `since`, `until`, `level` and `limit` (default 100); always masks |
| `syno_logs` | `syno log --json`, with `type`, `since`, `until`, `keyword`, `kinds` and `limit` (default 100); always hides unknown user names |
| `syno_api_list` | `syno api --list --json`, with `filter`, under `apis` next to `host` |
| `syno_api` | `syno api`, under `data` next to `host`; only with `--allow-api` |

`syno_api` lets the assistant answer what the other tools do not cover, such as backups, and is off unless the server is started with `--allow-api`. Even DSM methods that only read can return secrets, such as the environment variables of containers or the passwords in notification, DDNS and backup settings, and what a tool returns is sent to the provider of the AI. Turn it on only if you accept that. `syno_api` then calls only the methods whose name says they read (`list`, `get`, `info`, `load_info`, `query`, `status`, and ones starting with `get_`, `list_` or `load_`), which lowers the chance of changing the NAS without ruling it out.

Each tool call uses the profile given by `--profile` or `SYNO_PROFILE`, or else the current profile at the time of the call, and every answer has the `host` it came from. The server starts without a profile too; its tools then answer that `syno login` is needed, and work once you have logged in. Register one server per NAS:

```bash
claude mcp add syno -- syno mcp
claude mcp add syno-office -- syno mcp --profile office
claude mcp add syno -- syno mcp --allow-api   # also offer syno_api
```

## Agent skill

[`skills/syno`](skills/syno/SKILL.md) is an [Agent Skill](https://agentskills.io) that teaches an AI agent to answer questions about the NAS with syno: which command to start from, how to look for a DSM API when no command covers the question, and when to ask you to log in. It works with or without `syno mcp`. Install syno first, then the skill:

```bash
gh skill install babarot/syno syno --agent claude-code --scope user
npx skills add babarot/syno -g
```

In Claude Code, the plugin installs the skill and registers `syno mcp` (without `--allow-api`) in one step:

```
/plugin install syno --marketplace babarot/syno
```

The release archives carry the skill too, and the Nix package installs it in `share/skills/syno`, so that Home Manager can link it with the binary of the same release:

```nix
home.file.".claude/skills/syno".source = "${syno}/share/skills/syno";
```

## Configuration

syno keeps two files in `~/.config/syno` (or `$XDG_CONFIG_HOME/syno`):

| File | Written by | Holds |
|------|------------|-------|
| `profiles.yaml` | syno | Profiles: the DSM URL, the account and the TLS pin |
| `config.yaml` | You | Settings; syno only reads this file, so your comments stay |

`config.yaml` holds the doctor settings. Leave out what you do not want to change:

```yaml
doctor:
  skip: [dsm-update]
  thresholds:
    volume_usage: {warn: 85, fail: 95}       # percent
    disk_temperature: {warn: 50, fail: 60}   # Celsius
    scrub_age_days: 90
    backup_age_days: 7
    security_scan_age_days: 30
    cert_expiry_days: 30
    renewable_cert_expiry_days: 14           # certificates DSM renews, such as Let's Encrypt
```

Unknown keys are errors, so a typo does not go unnoticed. `--skip` adds to `doctor.skip`, and `--only` ignores it.

## Security

- Passwords, 2FA device tokens and the shared DSM session are kept in the OS keyring: the Keychain on macOS and the Secret Service on Linux. On a machine without a keyring, set `SYNO_PASSWORD`; each command then logs in and logs out as it ends.
- The server certificate is verified. A NAS often has a certificate the system does not trust, such as DSM's self-signed one, or one for a domain name while you connect by IP address. In that case `syno login` shows the certificate and asks whether to pin its public key, as SSH does with host keys. Later commands then accept only that key, and fail if it changes. `--trust-pin` accepts a known pin without asking.
- To avoid pinning, connect with a host name that has a valid certificate, for example `syno login --host https://nas.example.com:5001`.
- `syno login` refuses plain HTTP unless `--allow-http` is given, since the password would be sent in clear text.
- `syno dashboard` listens on `127.0.0.1` only, and answers only requests for that host and port, which stops pages of other sites from reaching it through DNS rebinding. The URL it prints carries a random token, which the page trades for an `HttpOnly`, `SameSite=Strict` cookie, so a user or program on the machine that has not seen the URL cannot read the page. The page offers no way to call other DSM APIs, and shows no serial numbers.
- The commands and MCP tools other than `syno api` and `syno_api` return only the fields syno decodes, and leave out those that can hold secrets, such as the script a scheduled task runs or the credentials of a DDNS provider. They do return personal data such as user names, email addresses and the addresses in logs, which `syno mcp` sends to the provider of the AI.
- `discover` and `api --list` do not verify certificates. They only read `SYNO.API.Info`, which needs no login, and send no credentials.

## Compatibility

syno has been tested with a DS923+ on DSM 7.2.2. Most of the DSM Web APIs it uses are not documented by Synology, and their responses may change between DSM versions. `syno status --raw` and `syno api` help to see what a NAS actually returns.

## Development

```bash
mise run build   # ./syno
mise run test    # gofmt, go vet and go test with the race detector
mise run lint    # golangci-lint and go mod tidy
mise run vuln    # govulncheck
```

## License

[MIT](LICENSE)
