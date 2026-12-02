<div align="center">

<img src="/img/logo.png">

<p>
    <a href="https://github.com/Lifailon/lazyjournal"><img title="Go version" src="https://img.shields.io/github/go-mod/go-version/lifailon/lazyjournal?logo=go"></a>
    <!--
    <a href="https://github.com/Lifailon/lazyjournal/wiki"><img title="Go coverage" src="https://raw.githubusercontent.com/wiki/Lifailon/lazyjournal/coverage.svg"></a>
    -->
    <a href="https://codecov.io/gh/Lifailon/lazyjournal"><img title="Codecov" src="https://img.shields.io/codecov/c/github/Lifailon/lazyjournal?label=Coverage&logo=codecov"></a>
    <a href="https://github.com/Lifailon/lazyjournal/releases/latest"><img title="GitHub Release" src="https://img.shields.io/github/v/release/Lifailon/lazyjournal?&label=GitHub+Release&logo=github&color=white"></a>
    <a href="https://hub.docker.com/r/lifailon/lazyjournal"><img title="Docker Hub" src="https://img.shields.io/docker/v/lifailon/lazyjournal/latest?logo=docker&color=blue&label=Docker+Hub"></a>
<br>
    <a href="https://tracker.debian.org/pkg/lazyjournal"><img title="Debian" src="https://img.shields.io/debian/v/lazyjournal/testing?logo=Debian&color=orange&label=Debian"></a>
    <!--
    <a href="https://launchpad.net/~lifailon/+archive/ubuntu/lazyjournal"><img title="Ubuntu Launchpad PPA" src="https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fapi.launchpad.net%2F1.0%2F~lifailon%2F%2Barchive%2Fubuntu%2Flazyjournal%3Fws.op%3DgetPublishedSources%26distro_series%3Dhttps%3A%2F%2Fapi.launchpad.net%2F1.0%2Fubuntu%2Fjammy%26status%3DPublished&query=entries[0].source_package_version&label=PPA&logo=ubuntu&color=orange"></a>
    -->
    <a href="https://formulae.brew.sh/formula/lazyjournal"><img title="Homebrew" src="https://img.shields.io/homebrew/v/lazyjournal?logo=homebrew&color=yellow&label=Homebrew"></a>
    <a href="https://anaconda.org/conda-forge/lazyjournal"><img title="Conda Forge" src="https://img.shields.io/conda/vn/conda-forge/lazyjournal?logo=anaconda&color=green&label=Conda"></a>
    <a href="https://aur.archlinux.org/packages/lazyjournal"><img title="Arch Linux" src="https://img.shields.io/aur/version/lazyjournal?logo=arch-linux&color=blue&label=AUR"></a>
</p>

Terminal user interface for searching and viewing logs from `journald`, `auditd`, the file system, Docker and Podman containers, Compose stacks, and Kubernetes pods. It supports log highlighting and several filtering modes.

Written in Go with the [awesome-gocui](https://github.com/awesome-gocui/gocui) library (a fork of [gocui](https://github.com/jroimartin/gocui)). Inspired by [lazydocker](https://github.com/jesseduffield/lazydocker) and [lazygit](https://github.com/jesseduffield/lazygit).

Choose your preferred installation method:

[Go](#go) • 
[Unix-like](#unix-like) • 
[APT](#apt-debian--ubuntu) • 
[Homebrew](#homebrew-macos--linux) ·
[Conda](#conda-cross-platform) • 
[Arch Linux](#arch-linux) • 
[Nix](#temporary-shell-nix) • 
[Docker](#docker-debian-based) • 
[Windows](#windows)

![Regex filtering](/img/fuzzy.png)

</div>

> [!NOTE]
> You can try it out on the [Killercoda](https://killercoda.com/lazyjournal/scenario/playground) playground.

## Features

- Zero-config setup — one executable, no dependencies required.
- Optional web interface when running in a Docker container.
- Centralized search across all log sources with a single filter.
- Streaming output of new events, similar to `tail -f`.
- List of all `systemd` units (including disabled ones) with their current state.
- All system and user journals via `journalctl` (the tool for reading [journald](https://github.com/systemd/systemd/tree/main/src/journal) logs).
- List of system boots for kernel log output.
- Audit rules from `auditd`, filterable by key and viewable in `interpret` format.
- File system logs such as Apache, Nginx, `syslog`, `messages`, and other files in `/var/log`.
- All log files used by running processes (file descriptors), as well as custom paths.
- Archived logs rotated with `gz`, `xz`, and `bz2`, and Packet Capture files (`pcap`).
- Apple System Logs (`asl`).
- Windows Event Logs via PowerShell and `wevtutil`, as well as application logs from the Windows file system.
- Docker and Swarm logs from the file system or stream, with built-in timestamps and stream filtering.
- Logs from all containers in Docker Compose stacks, merged and sorted by time.
- Podman logs without a running daemon or socket.
- Kubernetes pod logs (requires a configured `kubeconfig`).
- `k3s` pod and container logs from the file system on any node, including workers.
- Search and analyze logs from remote hosts in a single interface using [rsyslog](https://www.rsyslog.com).
- Remote access over SSH.
- Switch Docker and Kubernetes contexts and namespaces in the interface.

### Filtering

Supports four filtering modes:

- **Exact** (default) — an exact search for the specified substring, using the `Contains` method from the `strings` package.
- **Fuzzy** (like `AND` in SQL) — searches for all specified words (separated by spaces) anywhere in a string.
- **Regex** (like `grep`) — search with support for regular expressions, based on the built-in [regexp](https://pkg.go.dev/regexp) library. If the regular expression has a syntax error, the input field is highlighted in red.
- **Date** — filtering by date (`since` and/or `until`) for `journald` logs, as well as Docker and Podman containers (streaming mode only), using the left and right arrow keys. This mode can be combined with other filtering modes and can improve loading performance for large logs. Change the UTC offset with the `-T/--timezone-filter` flag or the `timezoneFilter` configuration parameter (default: `+00:00`). Press `delete` (default) to disable date-based filtering. The current filter mode is displayed at the bottom of the interface.

In all filtering modes, a global ignore-case search can be enabled with `Ctrl+I`. In addition to text-based filtering, `journald` logs can be filtered by priority (`Ctrl+P`, `-J/--journal-priority`, or `journalPriority`) and by system boot period (`Ctrl+B`, `-b/--journal-boot`, or `journalBootPeriod`).

### Highlighting

The project features built-in log highlighting with several color groups:

- **Custom** — URLs, HTTP request methods and response status codes, double quotes and braces for JSON, file paths, and processes on Unix-like systems.
- **Yellow** — warnings and known names (host name and system users).
- **Green** — keywords indicating success.
- **Red** — keywords indicating errors.
- **Blue** — statuses and actions (e.g. restart, update).
- **Light blue** — numbers (date, time, timestamp, bytes, versions, percentage, integers, IP and MAC addresses).

A full list of keywords can be found in the [color.log](/color.log) file (used for testing only).

You can disable highlighting with `Ctrl+W`. This is useful when the terminal already provides built-in highlighting (for example, [WindTerm](https://github.com/kingToolbox/WindTerm)).

## Installation

Prebuilt binaries are available on the GitHub [releases](https://github.com/Lifailon/lazyjournal/releases) page.

### Go

Install on any supported operating system (Linux, macOS, Windows, etc.) using the [Go toolchain](https://pkg.go.dev/github.com/Lifailon/lazyjournal):

```bash
go install github.com/Lifailon/lazyjournal@0.8.8
```

### Unix-like

Install or update to the latest release on Linux, macOS, or a BSD-based system:

```bash
curl -sSL https://raw.githubusercontent.com/Lifailon/lazyjournal/main/scripts/install.sh | bash
```

This command runs a script that downloads the latest binary for your operating system and architecture from the GitHub releases page into the current user's home directory, placing it in `~/.local/bin/lazyjournal` (the default location for user executables), downloads the default configuration file to `~/.config/lazyjournal/config.yml`, and grants execute permissions to the binary.

### APT (Debian / Ubuntu)

The `lazyjournal` package is now officially available in the [Debian repositories](https://tracker.debian.org/pkg/lazyjournal) (testing and unstable), so install it with:

```bash
sudo apt update && sudo apt install lazyjournal
lazyjournal -h
lazyjournal
```

<!-- 
To install and remove packages on an Ubuntu system, you can use the `apt` package manager from the [PPA](https://launchpad.net/~lifailon/+archive/ubuntu/lazyjournal) repository:

```bash
sudo add-apt-repository -y ppa:lifailon/lazyjournal
sudo apt update
sudo apt install -y lazyjournal
```
-->

Or download the `deb` package from the GitHub releases page for installation on any Debian-based system, while `lazyjournal` gradually makes its way into the distribution repositories.

```bash
curl -sSL https://github.com/Lifailon/lazyjournal/releases/download/0.8.8/lazyjournal-0.8.8-$(dpkg --print-architecture).deb -o ./lazyjournal.deb
sudo apt install -y ./lazyjournal.deb && rm ./lazyjournal.deb
```

### Homebrew (macOS / Linux)

Run the following command to install `lazyjournal` on macOS or Linux using [Homebrew](https://formulae.brew.sh/formula/lazyjournal):

```bash
brew install lazyjournal
```

### Conda (Cross-platform)

If you use package managers like [Conda](https://github.com/conda/conda) or [Mamba](https://github.com/mamba-org/mamba), install `lazyjournal` from [conda-forge](https://anaconda.org/conda-forge/lazyjournal):

```bash
conda install -c conda-forge lazyjournal
mamba install -c conda-forge lazyjournal
```

You can also install `lazyjournal` user-globally using [Pixi](https://github.com/prefix-dev/pixi):

```bash
pixi global install lazyjournal
```

### Arch Linux

If you are an Arch Linux user, you can also install `lazyjournal` from the [AUR](https://aur.archlinux.org/packages/lazyjournal):

```bash
paru -S lazyjournal
```

### Temporary shell (Nix)

To run `lazyjournal` in a temporary environment without a permanent installation, install [Nix](https://nixos.org/download) and launch it from [Nixpkgs](https://search.nixos.org/packages?channel=unstable&query=lazyjournal#show=lazyjournal):

```bash
nix-shell -p lazyjournal
```

### Docker (Debian-based)

Download the [compose](/docker/debian/docker-compose.yml) file and run the container using the image from [Docker Hub](https://hub.docker.com/r/lifailon/lazyjournal):

```bash
mkdir lazyjournal && cd lazyjournal
curl -sSL https://raw.githubusercontent.com/Lifailon/lazyjournal/refs/heads/main/docker/debian/docker-compose.yml -o docker-compose.yml

# Run container with auto-remove on exit
docker compose run --rm lazyjournal --version
docker compose run --rm lazyjournal

# Or attach to the always-running service
docker compose up -d
docker attach lazyjournal
```

The image comes with the packages required by the application pre-installed. Read-only access to the host log sources is pre-configured in the compose file.

To access Kubernetes logs, forward your configuration into the container. If you use a local cluster (e.g. `k3s`), change the cluster server address in the configuration to the host's address on the local network.

### Web mode (ttyd)

The Debian-based image includes [ttyd](https://github.com/tsl0922/ttyd) for browser access. Enable it with the following environment variables (see [docker-compose.override.yml](/docker/debian/docker-compose.override.yml) for a ready-to-use example):

```env
# Enable web mode
TTYD=true
PORT=5555
# Theme and font size (default values)
BACKGROUND=#1e1e2e
FOREGROUND=#cdd6f4
FONT_SIZE=14
# Credentials for basic authentication (optional)
USERNAME=admin
PASSWORD=admin
# Enable SSL (certificates must be mounted into the container, e.g. ./certs:/certs)
CERT=/certs/lazyjournal.crt
KEY=/certs/lazyjournal.key
```

Mouse control is supported by default (it can be disabled with `-m` or in the configuration) for selecting windows and log entries from a list, as well as for scrolling lists and logs.

### Windows

Install in your PowerShell console:

```powershell
irm https://raw.githubusercontent.com/Lifailon/lazyjournal/main/scripts/install.ps1 | iex
```

The following directories are used to search for logs in the file system:

- `Program Files`
- `ProgramData`
- `Windows\Logs`
- A custom path (defaults to the current user's home directory, which includes `AppData`, `Documents`, etc.)

Automatic detection of the following encodings is supported:

- `UTF-8`
- `UTF-16 with BOM`
- `UTF-16 without BOM`
- `Windows-1251` (fallback encoding)

## Usage

Run the interface:

```bash
lazyjournal
```

Show all available flags:

```bash
lazyjournal -h
```

`lazyjournal` is a viewer, not a log collector. To access logs, the corresponding tools must already be installed: [docker-cli](https://github.com/docker/cli), [docker-compose](https://github.com/docker/compose), [podman](https://github.com/containers/podman), and [kubectl](https://github.com/kubernetes/kubectl).

> [!NOTE]
> For debugging, pass the `-l`/`--logging` flag at startup to log executed commands to `lazyjournal.log` (every command and its flags are recorded, so you can verify them manually in the console).

Access to system and container logs may require elevated privileges. For example, without read permission on `/var/lib/docker/containers`, a user can only read logs from the moment the container runtime started, not the archived logs from container creation. However, streaming mode is faster than parsing JSON log files from the file system.

To copy text, hold `Alt+Shift` while selecting, or press `Shift+C` to copy the visible text from the log window to the clipboard via OSC 52 (if supported by your terminal).

### Configuration

Hotkeys, interface settings, and flag defaults can be overridden in the [config.yml](/config.yml) file (see issues [#23](https://github.com/Lifailon/lazyjournal/issues/23), [#27](https://github.com/Lifailon/lazyjournal/issues/27), and [#37](https://github.com/Lifailon/lazyjournal/issues/37)). The configuration file can be located in:

1. The current working directory from which the program was launched (highest priority)
2. The directory containing the executable file
3. `/etc/lazyjournal/config.yml` (added in issue [#71](https://github.com/Lifailon/lazyjournal/issues/71))
4. `~/.config/lazyjournal/config.yml`

Run `lazyjournal -g` to print the resolved configuration path and the active values.

### Remote mode (ssh)

Access logs on a remote system by passing standard `ssh` options as a single quoted argument:

```bash
lazyjournal --ssh "lifailon@192.168.3.101"
# Passing arguments
lazyjournal --ssh "lifailon@192.168.3.101 -p 2121 -o Compression=yes"
# If sudo is supported without a password prompt
lazyjournal --ssh "lifailon@192.168.3.101 sudo"
```

You can also list hosts in the configuration and switch between them in the interface with `F2`:

```yaml
ssh:
  hosts:
    - lifailon@192.168.3.101
    - lifailon@192.168.3.105 -p 2121 -o Compression=yes
    - lifailon@192.168.3.106 -o StrictHostKeyChecking=no -o ConnectTimeout=5
```

> [!IMPORTANT]
> SSH-key authentication is recommended because every remote action would otherwise prompt for a password. If you need password-based access, reuse the connection with `ControlMaster`/`ControlPersist` in `~/.ssh/config`:

```sshconfig
Host *
  # Keep the connection open for 1 hour
  ControlMaster auto
  ControlPath ~/.ssh/%r@%h:%p
  ControlPersist 1h
  # Avoid errors when connecting to a host for the first time
  StrictHostKeyChecking no
```

### Command-line mode (cli)

Highlighting and filtering are supported in command-line mode with piped input:

```bash
# Add an alias to your shell profile (optional)
echo "alias lj=lazyjournal" >> "$HOME/.bashrc" && source "$HOME/.bashrc"

# Highlight output from standard input
cat /var/log/syslog | lj -c

# Exact search mode
cat /var/log/syslog | lj -e "error"
# Fuzzy search mode
cat /var/log/syslog | lj -f "error docker"
# Regular expression (regex) mode
cat /var/log/syslog | lj -r "error|fail|fatal"

# Highlighting and ignore-case search are supported with any filtering mode
cat /var/log/syslog | lj -r "error|fail|fatal" -c -i
```

## Build

Clone the repository and use [Go](https://go.dev/dl/) `1.27` or newer to build the binary:

```bash
git clone https://github.com/Lifailon/lazyjournal
cd lazyjournal
go build .
```

> [!NOTE]
> Builds and tests is automated using GitHub Actions A detailed coverage report for Linux, macOS, and Windows is available on the [Wiki](https://github.com/Lifailon/lazyjournal/wiki) page.

## Contributing

Since this is my first Go project, there may be some bad practices, BUT I want to make `lazyjournal` better, and any contribution is appreciated.

- If you would like to add a new feature, please first [open an issue](https://github.com/Lifailon/lazyjournal/issues) to discuss it.
- If you have found a problem and are able to fix it yourself, please submit a [Pull Request](https://github.com/Lifailon/lazyjournal/pulls).
- Please do not report security vulnerabilities in public issues. See [SECURITY.md](SECURITY.md) for the private reporting process.

Thanks to everyone who contributed:

- [Matteo Giordano](https://github.com/malteo) — maintaining the AUR package.
- [Ueno M.](https://github.com/eunos-1128) — maintaining the Homebrew and Conda packages.
- [Fierro Viejo](https://github.com/fierroviejo) — maintaining the Debian package.
- [Leah Amelia Chen](https://github.com/pluiedev) — maintaining the Nix package.

## Mentions

Spreading the word about the project is the best way to contribute to its development, as it can attract users with new ideas as well as other developers. If you have shared the project on social media, you can mention it in an [issue](https://github.com/Lifailon/lazyjournal/issues) or add a link to the post via a [PR](https://github.com/Lifailon/lazyjournal/pulls).

Mentions of the project on social media:

- [Habr](https://habr.com/ru/articles/899750)
- [The Terminal Index](https://cli.masoko.net/tools/lazyjournal)
- [Linux News](https://linuxnews.de/lazyjournal-vereinfacht-den-zugriff-auf-log-dateien)
- [Product Hunt](https://www.producthunt.com/products/lazyjournal)
- [Medium](https://lifailon.medium.com/lazyjournal-a-terminal-user-interface-for-logs-de73ae96d042)
- [Dev.to](https://dev.to/lifailon/lazyjournal-a-terminal-user-interface-for-logs-1n2j)

The project is also included in lists of awesome tools:

- [Awesome Go](https://github.com/avelino/awesome-go?tab=readme-ov-file#logging)
- [Awesome TUIs](https://github.com/rothgar/awesome-tuis?tab=readme-ov-file#development)
- [Awesome Docker](https://github.com/veggiemonk/awesome-docker?tab=readme-ov-file#terminal)

Please take a look at the other useful projects in these repositories.

## Alternatives

- [Lnav](https://github.com/tstack/lnav) — The Logfile Navigator is a log file viewer for the terminal.
- [Toolong](https://github.com/Textualize/toolong) — A terminal application to view, tail, merge, and search log files.
- [Nerdlog](https://github.com/dimonomid/nerdlog) — A remote, multi-host TUI syslog viewer with a timeline histogram and no central server.
- [Gonzo](https://github.com/control-theory/gonzo) — A log analysis terminal UI with beautiful charts and AI-powered insights.
- [Dozzle](https://github.com/amir20/dozzle) — A small, lightweight application with a web-based interface for monitoring Docker logs.

## License

This project is licensed under the **MIT License**. See the [LICENSE](LICENSE) file for details.

Copyright (C) 2024 Lifailon (Alex Kup)
