# Installing Monitor

The operator's guide: which commands to type to get a hub host and a node running. What the
result is guaranteed to look like — every path, mode and refusal — is
[specs/deployment.md](specs/deployment.md), and why it looks that way is
[ADR 0019](decisions/0019-deployment-layout.md) and
[ADR 0020](decisions/0020-agent-reads-its-environment-file.md). This file does not repeat
either.

Every name below is synthetic ([ADR 0007](decisions/0007-public-repository.md)):
`hub.example.com` is the hub, `server-b` a Debian node, `laptop-a` a macOS one. Substitute
your own — and keep them out of this repository.

What you need: `ssh`/`sudo` access to each machine. Section 0 needs nothing else. The manual
path below also needs a checkout of this repository — it carries the verifier and the key a
release is checked with — and the Go toolchain `go.mod` names if you build the binaries
yourself. One Debian host runs the hub; every node, Debian or macOS, runs the agent — except a
service node, which the hub collects itself ([Watching Google Drive](#watching-google-drive)).

## 0. The short way: one command

A tagged release carries its own installer, so a machine that can reach GitHub needs neither
this checkout nor a Go toolchain ([specs/installer.md](specs/installer.md)):

```sh
# the hub host
curl -fsSL https://raw.githubusercontent.com/pravbeseda/monitor/main/deploy/monitor-install.sh \
    | sudo sh -s -- hub

# a node, upgrading one that is already installed
curl -fsSL https://raw.githubusercontent.com/pravbeseda/monitor/main/deploy/monitor-install.sh \
    | sudo sh -s -- agent --hub https://hub.example.com --node server-b
```

The run downloads the newest release, checks its signature against the key it carries, and
hands over to the installer inside that release. Re-running it is how a machine is upgraded.

**A hub's first run stops before starting the service.** `hub.yaml` and `hub.env` describe
one installation and have no defaults, so the run installs everything else, writes
`/etc/monitor/hub.yaml.example` and `hub.env.example` beside where they belong, and prints
the two `install` commands that turn them into the real files. Fill those in — step 2 below
says what goes in them — and run the same command again.

**A first install of a node needs its token, and the one-line form cannot carry one**: piping
the script into `sh` uses up stdin, which is the only route a token may take. Download the
script instead, check the key it carries, and run it with the token piped in.

The key must be this project's:

```
c3f2428af516bf02bb789d78d139b0e135faae2ef715cb32f0865bdf3a11f122
```

That fingerprint changes only when the key is rotated, which is why it is worth checking and
a hash of the script itself is not. Everything below rests on it: whoever serves the script
chooses the key inside it, so a value that does not match means stopping, not retrying.

```sh
home=$(sudo -H sh -c 'printf %s "$HOME"')   # /root on Debian, /var/root on macOS
sudo install -d -m 0700 "$home/monitor"
sudo curl -fsSLo "$home/monitor/install.sh" \
    https://raw.githubusercontent.com/pravbeseda/monitor/main/deploy/monitor-install.sh
sudo sed -n '/BEGIN PUBLIC KEY/,/END PUBLIC KEY/p' "$home/monitor/install.sh" \
    | sed "s/^[[:space:]]*//; s/^release_key='//; s/'$//" \
    | openssl pkey -pubin -outform DER | openssl dgst -sha256

read -rs token                              # paste the node's token; it is not echoed
printf %s "$token" | sudo sh "$home/monitor/install.sh" agent \
    --hub https://hub.example.com --node server-b
unset token
sudo rm -r "$home/monitor"
```

A directory only root can write is deliberate: a script downloaded into a shared one can be
replaced between the check and the `sudo` that runs it.

The rest of this guide is the manual path: it needs no release, and it is what recovers a
machine the installer cannot ([ADR 0022](decisions/0022-updates-are-pulled.md)).

## 1. Get the binaries

A tag publishes them, signed; what a release contains and how it is checked is
[specs/release.md](specs/release.md). Download what a machine needs into a scratch directory
— not into this checkout, which is a git working tree — together with the manifest and its
signature:

```sh
version=1.2.3
base=https://github.com/pravbeseda/monitor/releases/download/v$version
mkdir -p ~/monitor-release && cd ~/monitor-release
curl -fLO "$base/monitor-agent-$version-linux-amd64"
curl -fLO "$base/monitor-hub-$version-linux-amd64"
curl -fLO "$base/SHA256SUMS"
curl -fLO "$base/SHA256SUMS.sig"
```

The agent comes as `linux-amd64`, `linux-arm64` and `darwin-arm64`, the hub as `linux-amd64`
and `linux-arm64`; download the ones your machines need. Intel Macs are not supported
([ADR 0050](decisions/0050-macos-means-apple-silicon.md)).

Check every binary **before renaming it**, since the manifest names the asset it published.
The verifier and the key live in this checkout:

```sh
cd /path/to/monitor
./deploy/verify-release.sh ~/monitor-release/monitor-agent-$version-linux-amd64
./deploy/verify-release.sh ~/monitor-release/monitor-hub-$version-linux-amd64
```

The exit status is the verdict. A binary that does not verify is not installed, whatever the
reason: the signature covers the manifest, and the manifest covers each asset's name and its
digest.

Only then give them the names the rest of this guide uses. `dist/` in the checkout is
ignored by git, so a verified binary can wait there without dirtying the tree:

```sh
mkdir -p /path/to/monitor/dist
mv ~/monitor-release/monitor-agent-$version-linux-amd64 /path/to/monitor/dist/monitor-agent
mv ~/monitor-release/monitor-hub-$version-linux-amd64 /path/to/monitor/dist/monitor-hub
chmod +x /path/to/monitor/dist/monitor-agent /path/to/monitor/dist/monitor-hub
```

A downloaded file arrives without its executable bit; the installs below set the mode they
need, but `--version` and `scp` want it set here.

`--version` answers which version a binary is, if it is one for this machine's platform:

```sh
./dist/monitor-hub --version    # monitor-hub 1.2.3
```

### Building by hand instead

Still supported, and it is what recovers a machine when a release cannot be reached
([ADR 0022](decisions/0022-updates-are-pulled.md)). From the checkout, cross-compile for a
Debian node:

```sh
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o dist/monitor-agent ./cmd/agent
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o dist/monitor-hub ./cmd/hub
```

Use `GOARCH=arm64` for an arm server. The hub cross-compiles because its SQLite driver needs
no cgo ([ADR 0005](decisions/0005-poc-stack.md)).

**The macOS agent must be built on an Apple Silicon Mac.** Its disk sensor is cgo
([ADR 0014](decisions/0014-macos-available-space.md)), so `GOOS=darwin` from Linux is not an
option, and an Intel Mac is not supported
([ADR 0050](decisions/0050-macos-means-apple-silicon.md)):

```sh
go build -o dist/monitor-agent ./cmd/agent
```

A binary built this way reports the development version rather than a release version —
`./dist/monitor-agent --version` says so, and so does the hub's page `/debug`, beside the name of
a node running it.

## 2. Set up the hub host

These are the steps `install-hub.sh` takes for you in section 0; done by hand they are the
recovery path. Copy what the host needs:

```sh
scp dist/monitor-hub config.example.yaml deploy/hub.env.example \
    deploy/systemd/monitor-hub.service hub.example.com:
```

Then, on the host, create the unprivileged account the hub runs as and its directories:

```sh
sudo adduser --system --group --no-create-home monitor
sudo mkdir -p /etc/monitor /var/lib/monitor
sudo chown monitor:monitor /var/lib/monitor
sudo chmod 0700 /var/lib/monitor
```

`/etc/monitor` stays owned by root — if this host is also a node, `install-agent.sh` refuses
to write into a directory that is not. The files inside carry the ownership instead:

```sh
sudo install -o root -g root -m 0755 monitor-hub /usr/local/bin/monitor-hub
sudo install -o monitor -g monitor -m 0640 config.example.yaml /etc/monitor/hub.yaml
sudo install -o monitor -g monitor -m 0600 hub.env.example /etc/monitor/hub.env
```

`agent.env` and `hub.env` look alike and are not read alike: systemd reads `hub.env` and
ignores a line it cannot parse, `;` comments included, while the agent reads `agent.env`
itself and refuses the whole file over one such line
([ADR 0020](decisions/0020-agent-reads-its-environment-file.md)). Edit `agent.env` as plain
`KEY=VALUE` lines and `#` comments only — an `export` prefix works in neither file.

Now edit both. `hub.yaml` is the product configuration — nodes, classes, digest, notifier
([specs/hub-config.md](specs/hub-config.md)); thresholds are not in it, they are set on the
hub's own `/thresholds` page once a series is reporting
([specs/thresholds.md](specs/thresholds.md),
[ADR 0032](decisions/0032-thresholds-are-set-in-the-interface.md)). `hub.env` holds only
secrets: one token per node, named by that node's `token_env`, plus the Telegram credentials
when the channel is `telegram` and the Google Drive ones when a service node watches Drive.
Delete the example's `cloud` node unless it does: with placeholder credentials it would fall
silent three hours after the start. Generate a token per node, long and random:

```sh
openssl rand -base64 32
```

Install the unit and start the service:

```sh
sudo install -o root -g root -m 0644 monitor-hub.service \
    /etc/systemd/system/monitor-hub.service
sudo systemctl daemon-reload
sudo systemctl enable --now monitor-hub.service
systemctl status monitor-hub.service
```

A healthy start writes one line to the journal —
`monitor-hub <version> listening on 127.0.0.1:8080 (nodes: 3, notify: log)` — and the page
answers on the host itself: `curl -s localhost:8080/ | head`. When that port is already taken
on the host, set `MONITOR_LISTEN` in `hub.env` to another loopback address, for example
`MONITOR_LISTEN=127.0.0.1:8090`, and restart the service: the logged line names the address
in force, and the reverse proxy has to be pointed at the same one. The hub binds to loopback only,
so nothing reaches it from outside except through the nginx vhost (see
[The proxy in front of the hub](#the-proxy-in-front-of-the-hub)).

## 3. Install a node

`install-agent.sh` reads the service definition from beside itself, so copy the whole
`deploy/` directory along with the binary:

```sh
scp -r dist/monitor-agent deploy server-b:
```

The token goes in on **stdin**, because `sudo` resets the environment by default and
`MONITOR_TOKEN` would not survive the call; as an argument it would be visible in `ps` to
every local account and would land in shell history, so the script does not accept one there.
On the node:

```sh
read -rs token        # paste the node's token; bash and zsh keep it off the screen
printf %s "$token" | sudo ./deploy/install-agent.sh \
    --binary ./monitor-agent --hub https://hub.example.com --node server-b
unset token
```

**`--hub` names the hub, not the host it runs on.** Every agent keeps that one address, so it
decides what moving the hub costs: a name of the hub's own, like `hub.example.com`, follows
it with one DNS record, while the host's own name means re-installing every node
([Restore on another host](#restore-on-another-host)).

Copy the binary and `deploy/` together: the service definitions pass `--env-file`, which an
agent built before them does not know, and the install would report success on a service that
exits every time it starts.

The macOS node is the same command with its own name (`--node laptop-a`) and its own
binary — the `darwin-arm64` asset, verified and renamed the same way. The script picks
systemd or launchd from the system it is running on. It prints every path it wrote and the
command that shows the service's state.

To see what a run would write without touching the machine, stage it under a prefix — this
registers no service and needs no root:

```sh
DESTDIR=/tmp/staged ./deploy/install-agent.sh \
    --binary ./monitor-agent --hub https://hub.example.com --node server-b
```

## 4. Verify

On Debian:

```sh
systemctl status monitor-agent.service
journalctl -u monitor-agent.service -f
```

On macOS, where launchd has no journal, the log is a file readable by root only:

```sh
sudo launchctl print system/io.github.pravbeseda.monitor-agent
sudo tail -f /var/log/monitor-agent.log
```

A healthy first minute: the service is active, the log opens with
`monitor-agent <version>: node server-b reporting to https://hub.example.com`, the first tick
runs immediately rather than after an interval, and no `tick failed` line repeats. Within a
base tick the node and its volumes appear on the hub's `/debug` page.

Two failures look different from a service problem and are worth knowing:

- **No token in the environment file** — the agent exits at startup naming `MONITOR_TOKEN`,
  and the supervisor keeps restarting it, so the message keeps coming — every five seconds on
  Debian, every ten or so on macOS, where launchd sets the throttle. Re-run the install with
  the token.
- **A wrong token** — the service stays happily up. The hub refuses the batches, so the node
  never appears with fresh values and eventually turns silent. Check `hub.env` on the hub
  host against what you installed on the node.

## 5. Upgrade a node, rotate its token

Both are a re-run of the same script, and `--hub` and `--node` are given every time.

An upgrade — download and verify a new binary as in step 1 (or build one), copy it over, and
run without a token:

```sh
sudo ./deploy/install-agent.sh \
    --binary ./monitor-agent --hub https://hub.example.com --node server-b < /dev/null
```

`< /dev/null` is what says "no new token, keep the stored one". Without it a run whose stdin
is a pipe rather than a terminal — `ssh node 'sudo ./install-agent.sh …'`, a CI job — waits
for a token that is never coming.

A rotation is the same run with the new token piped in, exactly as in step 3.

On a node with the update timer below, the hub's `agent_target` is what chooses the version: an
agent installed by hand is replaced at the next run by whatever the hub names for that node.

A re-run **replaces** the binary, the service definition, `MONITOR_HUB` and `MONITOR_NODE`
from the flags, and the token when one is supplied. It **keeps** the stored token when none
is, and every other line of a hand-edited environment file. It ends by restarting the
service, so the run is done when the service is back up.

Rotating a token is two-sided: the hub reads `hub.env` when it starts, so change the node's
variable there and restart it too.

```sh
sudo systemctl restart monitor-hub.service
```

### Upgrading the hub

Section 0 is one command for this. By hand it is a new binary in place and a restart, and
usually nothing in `hub.yaml` changes — the one release that does is the next subsection.
Verify it first as in step 1, then, from the checkout:

```sh
scp dist/monitor-hub hub.example.com:
ssh hub.example.com
sudo install -o root -g root -m 0755 monitor-hub /usr/local/bin/monitor-hub
sudo systemctl restart monitor-hub.service
```

The hub accepts measurements from an agent older than itself, so it can be upgraded on its
own ([ADR 0022](decisions/0022-updates-are-pulled.md)).

On a hub host with the update timer below, the target is what chooses the version: a hub
installed by hand is replaced at the next run by whatever the target names.

### Upgrading past the threshold change

One upgrade is not just a binary. From the release that carries
[ADR 0032](decisions/0032-thresholds-are-set-in-the-interface.md), no threshold lives in
`hub.yaml` any more: what a series is judged by is entered on the hub's `/thresholds` page
and stored with the measurements. The old numbers are **not migrated**, and until they are
entered again nothing alerts. Do it in this order:

1. **Pin the target to the version now running**, so the hourly timer does not land the
   upgrade while you are halfway through. A host without the timer skips this and step 4.

   ```sh
   monitor-hub --version                                          # monitor-hub 1.2.3
   printf '1.2.3\n' | sudo tee /etc/monitor/hub.target >/dev/null
   ```

2. **Write down the thresholds the file still carries.** Copy the `rules:` and `volumes:`
   blocks of `/etc/monitor/hub.yaml` somewhere off the host: they are the only record of
   what each volume was judged by, and step 6 asks for numbers in their place.

   ```sh
   sudo cat /etc/monitor/hub.yaml
   ```

3. **Delete `rules:` and `volumes:` from `hub.yaml`.** The new hub starts with them still
   in place and logs a warning naming each, but that tolerance lasts one release only
   ([specs/hub-config.md](specs/hub-config.md#startup)); left in the file they become a hub
   that refuses to start later, on an upgrade nobody is watching.

4. **Let the upgrade land.** With the timer, point the target back where it was and run it
   now rather than within the hour; by hand, it is the four commands above.

   ```sh
   printf 'latest\n' | sudo tee /etc/monitor/hub.target >/dev/null
   sudo systemctl start monitor-hub-update.service
   ```

5. **Confirm it came back up.** The journal's listening line names the new version, and no
   warning about `rules` or `volumes` appears once step 3 is done.

   ```sh
   systemctl status monitor-hub.service
   sudo journalctl -u monitor-hub.service -n 20
   ```

6. **Give every volume its levels again**, from the settings each value on the hub's `/debug` page
   opens ([specs/thresholds.md](specs/thresholds.md)). A volume is **two** series — one in
   bytes, `disk.free_bytes`, one in percent, `disk.free_pct` — configured separately, each
   with a direction (`below`, for free space) and a warning and a critical value; either
   value may be left empty, and a series with neither never alerts. Setting only the one
   that matters for that volume is a legitimate answer.

7. **Check `agent_target` is set** in `hub.yaml`, at the top level, per class or per node,
   so every node reaches this release too. An agent older than it does not name the sensor
   behind a measurement, and staleness is measured against that name
   ([ADR 0033](decisions/0033-a-subject-is-a-series.md)), so every series of a node left
   behind is aged by the longest interval among the sensors that node runs rather than by
   its own ([ADR 0034](decisions/0034-a-series-without-a-sensor-still-ages.md)): marked, or
   hidden when removable, later than it should be rather than never.

### New sensors and a file that names its own profile

The release that brings the [host sensors](specs/host-sensors.md) — `load`, `memory`,
`uptime` and `systemd` — adds them to the compiled-in profiles of `laptop` and `server`, and
the one that brings [`timemachine`](specs/timemachine-sensor.md) adds it to `laptop`, and the
one that brings [`backup`](specs/backup-sensor.md) adds it to both; a node
that takes its profile from code starts collecting them once its agent has updated.
**A class whose `profile` is written in `hub.yaml` keeps exactly that list**: a profile in the
file replaces the compiled-in one ([hub-config.md](specs/hub-config.md#resolution)). A file
copied from an older example says `profile: [disk]` and never runs the new sensors; delete
the line to take the compiled-in profile, or list the sensors wanted, and restart the hub.

### Keeping the hub upgraded unattended

A timer on the hub host runs a kept copy of `monitor-install.sh` once an hour, and the hub
follows the version `/etc/monitor/hub.target` names
([ADR 0024](decisions/0024-the-hub-follows-a-target-with-a-kept-install-script.md),
[specs/installer.md](specs/installer.md#following-a-target)). No release touches the kept
script, its units or the target: they are placed once, like this, or by the host's
provisioning. Place them only once the newest release's installer takes `--digest`, the first
release after [ADR 0025](decisions/0025-the-hub-checks-hourly-and-downloads-a-binary-to-install-it.md):
until then every hourly run fails, because the newest installer refuses the hand-over.

Download and check the script with the first lines of section 0's block — up to and including
the fingerprint check, into `"$home/monitor"` — and fetch the two units beside it:

```sh
for unit in monitor-hub-update.service monitor-hub-update.timer; do
    sudo curl -fsSLo "$home/monitor/$unit" \
        "https://raw.githubusercontent.com/pravbeseda/monitor/main/deploy/systemd/$unit"
done
sudo install -d -o root -g root -m 0755 /usr/local/libexec/monitor
sudo install -o root -g root -m 0755 "$home/monitor/install.sh" \
    /usr/local/libexec/monitor/monitor-install.sh
sudo install -o root -g root -m 0644 "$home/monitor/monitor-hub-update.service" \
    "$home/monitor/monitor-hub-update.timer" /etc/systemd/system/
printf 'latest\n' | sudo tee /etc/monitor/hub.target >/dev/null
sudo chmod 0644 /etc/monitor/hub.target
sudo rm -r "$home/monitor"
sudo systemctl daemon-reload
sudo systemctl enable --now monitor-hub-update.timer
```

Then one run now rather than within the hour, and what it did:

```sh
sudo systemctl start monitor-hub-update.service
sudo journalctl -u monitor-hub-update.service -n 20
```

**The target** is `latest` or one version. Pinning or rolling back is writing a version into
it — `printf '1.2.3\n' | sudo tee /etc/monitor/hub.target >/dev/null` — and it takes effect
at the next run, or at once with the `systemctl start` above. It goes
back no further than the first release whose installer takes `--digest`
([ADR 0025](decisions/0025-the-hub-checks-hourly-and-downloads-a-binary-to-install-it.md));
below that is the manual path. A hub refuses a key it does not know, so before going back past
the release that brought a key, take the key out of `hub.yaml`.
A merge that should not reach the hub carries `release:none`
([specs/release.md](specs/release.md#tagging-a-merge)).

**Replacing the kept script** is the same `install` of a freshly downloaded and checked copy.
That is what a rotated signing key needs, and a fix to the script itself: no release carries
one to it.

**Stop the timer first** after a leaked key, and before stopping the hub for maintenance — the
next run installs a stopped hub again and starts it, and so does one still downloading, which
stopping the timer alone leaves running. `enable --now` turns the timer back on.

```sh
sudo systemctl disable --now monitor-hub-update.timer
sudo systemctl stop monitor-hub-update.service
```

### Keeping a node upgraded unattended

The same kept script runs on a node, from a timer of its own, and installs the version the hub
names for that node ([ADR 0028](decisions/0028-agents-follow-a-target-the-hub-serves.md),
[specs/installer.md](specs/installer.md#answering-a-follow-run-for-the-agent)). Three things
come first:

1. **The hub names a target.** `agent_target` in `hub.yaml` — `latest` or a version, at the
   top, per class or per node ([specs/hub-config.md](specs/hub-config.md)) — and a restart of
   the hub. With none, a node's run installs nothing and says so.
2. **The hub is reachable for it.** The proxy passes `/api/v1/agent/` through like ingest
   ([nginx-requirements.md](nginx-requirements.md), requirement 4), and the node's
   `MONITOR_HUB` is `https://`, or `http://` to loopback on the hub's own host: the run sends
   the token nowhere else.
3. **The releases can answer.** The hub and the newest release carry this change; an older hub
   answers `404`, an older installer refuses the hand-over, and every run fails until both are
   there.

The node keeps reading its hub, name and token from `agent.env`, so it is installed by hand
once, as in step 3 or section 0. Then download and check the script with the first lines of
section 0's block — up to and including the fingerprint check, into `"$home/monitor"`. On a
host that already keeps a copy for its hub timer, this replaces it: an older copy refuses
`agent --follow-target`.

A Debian node:

```sh
for unit in monitor-agent-update.service monitor-agent-update.timer; do
    sudo curl -fsSLo "$home/monitor/$unit" \
        "https://raw.githubusercontent.com/pravbeseda/monitor/main/deploy/systemd/$unit"
done
sudo install -d -o root -g root -m 0755 /usr/local/libexec/monitor
sudo install -o root -g root -m 0755 "$home/monitor/install.sh" \
    /usr/local/libexec/monitor/monitor-install.sh
sudo install -o root -g root -m 0644 "$home/monitor/monitor-agent-update.service" \
    "$home/monitor/monitor-agent-update.timer" /etc/systemd/system/
sudo rm -r "$home/monitor"
sudo systemctl daemon-reload
sudo systemctl enable --now monitor-agent-update.timer
sudo systemctl start monitor-agent-update.service
sudo journalctl -u monitor-agent-update.service -n 20
```

A macOS node. The log is created root-only before the daemon is loaded, because launchd would
create it readable by everyone, and loading the daemon runs it once:

```sh
plist=io.github.pravbeseda.monitor-agent-update.plist
sudo curl -fsSLo "$home/monitor/$plist" \
    "https://raw.githubusercontent.com/pravbeseda/monitor/main/deploy/launchd/$plist"
sudo install -d -o root -g wheel -m 0755 /usr/local/libexec/monitor
sudo install -o root -g wheel -m 0755 "$home/monitor/install.sh" \
    /usr/local/libexec/monitor/monitor-install.sh
sudo install -o root -g wheel -m 0600 /dev/null /var/log/monitor-agent-update.log
sudo install -o root -g wheel -m 0644 "$home/monitor/$plist" /Library/LaunchDaemons/
sudo rm -r "$home/monitor"
sudo launchctl bootstrap system "/Library/LaunchDaemons/$plist"
sudo tail -n 20 /var/log/monitor-agent-update.log
```

**Pinning a node, a class or the fleet** is an `agent_target` edit and a hub restart; every
node takes it within the hour. **Stop the timer first** before stopping an agent on purpose, or
after a leaked key:

```sh
sudo systemctl disable --now monitor-agent-update.timer                        # Debian
sudo systemctl stop monitor-agent-update.service                               # Debian
sudo launchctl bootout system/io.github.pravbeseda.monitor-agent-update        # macOS
```

## 6. Uninstall

Deliberately not a mode of the script — it is these commands
([specs/deployment.md](specs/deployment.md#out-of-scope)).

A Debian node — its update timer first, when it has one, or the timer could install the agent
again in between:

```sh
sudo systemctl disable --now monitor-agent-update.timer
sudo systemctl stop monitor-agent-update.service
sudo rm /etc/systemd/system/monitor-agent-update.service \
    /etc/systemd/system/monitor-agent-update.timer
sudo rm -r /usr/local/libexec/monitor       # unless the hub's timer on this host uses it
sudo systemctl disable --now monitor-agent.service
sudo rm /etc/systemd/system/monitor-agent.service /usr/local/bin/monitor-agent \
    /etc/monitor/agent.env
sudo systemctl daemon-reload
```

A macOS node, the same way:

```sh
sudo launchctl bootout system/io.github.pravbeseda.monitor-agent-update
sudo rm /Library/LaunchDaemons/io.github.pravbeseda.monitor-agent-update.plist \
    /var/log/monitor-agent-update.log
sudo rm -r /usr/local/libexec/monitor
sudo launchctl bootout system/io.github.pravbeseda.monitor-agent
sudo rm /Library/LaunchDaemons/io.github.pravbeseda.monitor-agent.plist \
    /usr/local/bin/monitor-agent /usr/local/etc/monitor/agent.env /var/log/monitor-agent.log
```

Then take the node out of the hub: remove its entry from `hub.yaml` and its token from
`hub.env`, and restart the hub. Its history stays, listed under "All series" as a node the
configuration no longer names; the link on its line there leads to the page that deletes it for good
([specs/node-removal.md](specs/node-removal.md)).

The hub host, the same way — its update timer first, when it has one, or the timer could
install the hub again in between:

```sh
sudo systemctl disable --now monitor-hub-update.timer
sudo systemctl stop monitor-hub-update.service
sudo rm /etc/systemd/system/monitor-hub-update.service /etc/systemd/system/monitor-hub-update.timer \
    /etc/monitor/hub.target
sudo rm -r /usr/local/libexec/monitor
sudo systemctl disable --now monitor-hub.service
sudo rm /etc/systemd/system/monitor-hub.service /usr/local/bin/monitor-hub
sudo systemctl daemon-reload
```

That leaves the configuration and the measurements — `/etc/monitor/hub.yaml`,
`/etc/monitor/hub.env` and `/var/lib/monitor` — standing. Removing them is a separate,
deliberate step: the database is the whole history.

## Restore on another host

A lost hub host is rebuilt from three things: `hub.yaml` and `hub.env`, which describe the
installation, and a snapshot of the database, which holds the history and the thresholds.
How that snapshot is taken and kept off the host is
[hub-backup-requirements.md](hub-backup-requirements.md). The hub stays stopped until its
database is the snapshot: one that starts on an empty database takes the agents' buffered
measurements into a file about to be replaced. Address the new host by its own name until
step 4 moves the hub's.

1. Install the hub as in [section 0](#0-the-short-way-one-command) — its first run only,
   since step 3 brings the configuration — or [section 2](#2-set-up-the-hub-host), up to
   its `daemon-reload` and without its `enable --now`, at the version the old host's `hub.target` named —
   `hub --version X.Y.Z` in section 0's command — or the newest when it named `latest` or
   there was none. A hub opens a database any older hub wrote and refuses one a newer hub
   wrote, naming both schema versions, so a target older than what is installed would leave
   the hub refusing to start. Then make sure the hub is not running, whatever the path:

   ```sh
   sudo systemctl disable --now monitor-hub.service
   ```

2. Put the snapshot in place, removing the `-wal` and `-shm` files of whatever database was
   there before, which would otherwise be read as part of this one:

   ```sh
   sudo rm -f /var/lib/monitor/monitor.db-wal /var/lib/monitor/monitor.db-shm
   sudo install -o monitor -g monitor -m 0600 monitor.db /var/lib/monitor/monitor.db
   ```

3. Put `hub.yaml` and `hub.env` back with the owners and modes of section 2. When the old
   host kept the hub upgraded unattended, place the kept script, the two units and
   `hub.target` as [that section](#keeping-the-hub-upgraded-unattended) does, with the old
   target's value instead of `latest`, and stop before its `enable --now`.
4. Give the new host the proxy and a certificate for the hub's name
   ([The proxy in front of the hub](#the-proxy-in-front-of-the-hub)), and point that name's
   DNS record at it. Until the hub starts, agents are answered with an error and keep their
   measurements for the next tick.
5. Start the hub, and its update timer when step 3 placed one:

   ```sh
   sudo systemctl enable --now monitor-hub.service
   sudo systemctl enable --now monitor-hub-update.timer
   ```

   When the hub host is also a node, install its agent again as in
   [section 3](#3-install-a-node), with `--hub` the hub's own loopback address
   ([hub-host-node-requirements.md](hub-host-node-requirements.md), requirement 4).

The other nodes need nothing when their `--hub` named the hub rather than the host
([section 3](#3-install-a-node)): their tokens are the same, and each agent delivers what it
collected while the hub was away — up to the 10 000 measurements its buffer holds, oldest
dropped first, and nothing when it restarted in the meantime
([specs/agent.md](specs/agent.md#delivering)). What is lost is what the old hub stored after
its last snapshot. The restored hub counts the time since that snapshot as its own outage,
so no node is announced silent for it; a node is, when it does not reach the new hub within
its `silence_after` of the start ([specs/evaluation.md](specs/evaluation.md#node-silence)) —
the reason the name moves before the hub starts.

Check the result. On `/debug` every node turns fresh within a base tick once the DNS change
reaches it, and the page does not say that nothing here is being judged yet — said after a
restore, it means a database without its thresholds.

**Without `hub.env`** every node needs a new token: generate one per node, write them into
the new `hub.env`, and re-install each node with its own ([section 5](#5-upgrade-a-node-rotate-its-token))
— a visit to every machine that `ssh` does not reach. **Without the database** the hub runs,
with no history and no thresholds: every series reports and none has a level until it is
set again on `/thresholds`.

## Watching Google Drive

A Google account's free space is a series of a service node, which the hub collects itself
([services.md](specs/services.md)). Nothing is installed on any machine; the hub needs an
OAuth client of your own and a refresh token for the account, once.

1. In the Google Cloud console, create a project and enable the **Google Drive API** in it.
   Without it every collection logs `accessNotConfigured`.
2. Configure the consent screen: user type **External**, and add the scope
   `https://www.googleapis.com/auth/drive.appdata`. It is non-sensitive, so no verification
   is asked. Where a homepage, a privacy policy and terms of service are asked for, give the
   pages the hub serves from [`public/`](../public/): `https://hub.example.com/public/`,
   `/public/privacy.html` and `/public/terms.html`, with the hub's domain among the authorized
   domains. The proxy lets them through without its credential
   ([requirement 4](nginx-requirements.md)). Then **publish the app to
   production**: in Testing, Google expires its refresh tokens after seven days.
3. Create an OAuth client of type **Web application** with the authorized redirect URI
   `https://developers.google.com/oauthplayground`.
4. In the [OAuth Playground](https://developers.google.com/oauthplayground), open the
   settings, tick **Use your own OAuth credentials**, enter the client's id and secret, and
   keep the access type **Offline**. Authorize the scope from step 2 with the account to
   watch — past the "unverified app" warning, and without limiting the access in time — then
   exchange the code for tokens and copy the **refresh token**.
5. Add the three values to `hub.env`, and the node to `hub.yaml`:

   ```sh
   MONITOR_GDRIVE_CLIENT_ID=replace-me
   MONITOR_GDRIVE_CLIENT_SECRET=replace-me
   MONITOR_GDRIVE_REFRESH_TOKEN=replace-me
   ```

   ```yaml
   nodes:
     cloud:
       class: service
       sensors:
         gdrive: { enabled: true }
   ```

6. Restart the hub. `gdrive.free_bytes` and `gdrive.free_pct` appear under `cloud` on
   `/debug` within seconds; set a threshold on the first to be told before the account fills.

When Google stops answering the hub, `cloud` falls silent three hours later. The journal says
why, naming the credential to replace:

| The journal says | Do |
|---|---|
| `invalid_grant` | repeat step 4 and replace `MONITOR_GDRIVE_REFRESH_TOKEN` — the token was revoked, went unused for six months, or came from an app still in Testing |
| `unauthorized_client` | repeat step 4 with the Playground's own-credentials box ticked, and replace `MONITOR_GDRIVE_REFRESH_TOKEN` |
| `invalid_client` | check `MONITOR_GDRIVE_CLIENT_ID` and `MONITOR_GDRIVE_CLIENT_SECRET` against the console |
| `accessNotConfigured` | enable the Drive API, step 1 |

## Watching web sites

A site is read from its access log by the agent of the node that serves it, and its series
stand under one `sites` node ([spec](specs/site-traffic.md)).

1. Keep the log in nginx's `combined` format. To have the response time too, end the format
   with `rt=$request_time`, as in
   `log_format timed '$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" rt=$request_time';`
2. List each site in `hub.yaml` with its host — a node that runs an agent — and its log:

   ```yaml
   nodes:
     sites:
       class: sites
       sites:
         blog-a: { host: server-b, log: /var/log/nginx/blog-a.access.log }
   ```

3. Restart the hub. The host receives its sites within a base tick; the first collection
   reads back the last day from the log and its rotated files, and the `site.*` series appear
   under `sites` on `/debug` from the collection after.

A host whose rotated logs reach back less than a day — `dateext` names, or rotation by
size — says so in its journal, and `site.pageviews_24h` holds what they reach.

## The proxy in front of the hub

This guide stops at the hub's loopback port. The nginx vhost that terminates TLS, passes
ingest and the public pages through and holds authentication on the web page is not installed from here: it is
applied from the Ansible repository that owns the hub host
([ADR 0023](decisions/0023-proxy-holds-the-web-perimeter.md)). What it has to do — including
guarding the threshold form's write path — is [nginx-requirements.md](nginx-requirements.md).
Without it the hub answers on its own host only, and nothing outside, the page or a node,
reaches it.
