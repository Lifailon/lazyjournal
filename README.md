<div align="center">

<img src="/img/logo.png">

<p>
    <a href="https://github.com/Lifailon/lazyjournal"><img title="Go version"src="https://img.shields.io/github/go-mod/go-version/lifailon/lazyjournal?logo=go"></a>
    <!--
    <a href="https://github.com/Lifailon/lazyjournal/wiki"><img title="Go coverage"src="https://raw.githubusercontent.com/wiki/Lifailon/lazyjournal/coverage.svg"></a>
    -->
    <a href="https://codecov.io/gh/Lifailon/lazyjournal"><img title="Codecov"src="https://img.shields.io/codecov/c/github/Lifailon/lazyjournal?label=Coverage&logo=codecov"></a>
<br>
    <a href="https://formulae.brew. sh/formula/lazyjournal"><img title="Homebrew" src="https://img.shields.io/debian/v/lazyjournal/testing?logo=Debian&color=gray&label=Debian"></a>
    <!--
    <a href="https://launchpad.net/~lifailon/+archive/ubuntu/lazyjournal"><img title="Ubuntu Launchpad PPA" src="https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fapi.launchpad.net%2F1.0%2F~lifailon%2F%2Barchive%2Fubuntu%2Flazyjournal%3Fws.op%3DgetPublishedSources%26distro_series%3Dhttps%3A%2F%2Fapi.launchpad.net%2F1.0%2Fubuntu%2Fjammy%26status%3DPublished&query=entries[0].source_package_version&label=PPA&logo=ubuntu&color=orange"></a>
    -->
    <a href="https://formulae.brew.sh/formula/lazyjournal"><img title="Homebrew" src="https://img.shields.io/homebrew/v/lazyjournal?logo=homebrew&color=yellow&label=Homebrew"></a>
<br>
    <a href="https://anaconda.org/conda-forge/lazyjournal"><img title="Conda Forge" src="https://img.shields.io/conda/vn/conda-forge/lazyjournal?logo=anaconda&color=green&label=Conda"></a>
    <a href="https://aur.archlinux.org/packages/lazyjournal"><img title="Arch Linux" src="https://img.shields.io/aur/version/lazyjournal?logo=arch-linux&color=blue&label=AUR"></a>
    <a href="https://hub.docker.com/r/lifailon/lazyjournal"><img title="Docker Hub" src="https://img.shields.io/docker/v/lifailon/lazyjournal/latest?logo=docker&color=blue&label=Docker+Hub"></a>
</p>

</div>

Terminal user interface for viewing logs from `journald`, `auditd`, file system, Docker and Podman containers, Compose stacks and Kubernetes pods with support for log highlighting and several filtering modes. Written in Go with the [awesome-gocui](https://github.com/awesome-gocui/gocui) (fork [gocui](https://github.com/jroimartin/gocui)) library.

This tool is inspired by and made with love for [LazyDocker](https://github.com/jesseduffield/lazydocker) and [LazyGit](https://github.com/jesseduffield/lazygit) ❤️

<div align="center">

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

- Simple installation, to run download one executable file without dependencies and settings.
- It is possible to launch the interface in a Web browser when running in a Docker container.
- Centralized search for the required journal by filtering all lists (log sources).
- Streaming output of new events from the selected journal (like `tail`).
- List of all services (including disabled unit files) with current state from `systemd` to access their logs.
- View all system and user journals via `journalctl` (tool for reading logs from [journald](https://github.com/systemd/systemd/tree/main/src/journal)).
- List of all system boots for kernel log output.
- List of audit rules from `auditd` for filtering by keys and viewing in `interpret` format.
- File system logs such as for `Apache` or `Nginx`, as well as `syslog`, `messages`, etc. from `/var/log`.
- Finds a list of all logs used by processes (file descriptors) as well as those located in a custom path.
- Reading archive logs truncated during rotation (`gz`, `xz` and `bz2` formats) and Packet Capture (`pcap` format).
- Apple System Logs support (`asl` format).
- Windows Event Logs via `PowerShell` and `wevtutil`, as well as application logs from Windows file system.
- Docker and Swarm logs from the file system or stream, including built-in timestamps and filtering by stream.
- Logs of all containers in Docker Compose stacks, sorted by time for all entries.
- Podman logs, without the need to run a background process (socket).
- Kubernetes pods logs (you must first configure the cluster connection in `kubeconfig`).
- Logs of [k3s](https://github.com/k3s-io/k3s) pods and containers from the file system on any nodes (including workers).
- Search and analyze all logs from remote hosts in one interface using [rsyslog](https://www.rsyslog.com) configuration.
- Access to logs on remote systems via the `ssh` protocol.
- Supports context and namespace switching interface for Docker and Kubernetes.

### Filtering

Supports 4 filtering modes:

- **Exact** (default) - an exact search for the specified substring (using the `Contains` method from the `strings` package).
- **Fuzzy** (like `AND` in SQL) - searches for all specified words (separated by spaces) anywhere within a string.
- **Regex** (like `grep`) - search with support for regular expressions, based on the built-in [regexp](https://pkg.go.dev/regexp) library (if there is a syntax error in the regular expression, the input field will be highlighted in red).
- **Date** - filtering by date (`since` and/or `until`) for journald logs, as well as Docker and Podman containers (only supported in streaming mode) using the left and right arrow keys. This mode can be used in combination with other filtering modes and can improve loading performance for large logs. Changing the UTC offset is supported using the `-T/--timezone-filter` flag or the `timezoneFilter` configuration parameter (default: `+00:00`). Use the `delete` (default) key to disable date-based filtering (the current filter mode is displayed at the bottom of the interface).

In all filtering modes, a global ignore case search can be enabled using the `Ctrl+I` hotkey. In addition to text-based filtering, `journald` logs can be filtered by priority (`Ctrl+P`, `-J/--journal-priority`, or `journalPriority`) and by system boot period (`Ctrl+B`, `-b/--journal-boot`, or `journalBootPeriod`).

### Highlighting

The project features built-in log highlighting, which supports several color groups:

- **Custom** - URLs, HTTP request methods and response status codes, double quotes and braces for json, file paths and processes in UNIX.
- **Yellow** - warnings and known names (host name and system users).
- **Green** - keywords indicating success.
- **Red** - keywords indicating error.
- **Blue** - statuses and actions (restart, update, etc).
- **Light blue** - numbers (date, time, timestamp, bytes, versions, percentage, integers, IP and MAC addresses).

A full list of all keywords can be found in the [color.log](/color.log) file (used for testing only).

> [!NOTE]
> If you have suggestions for improving log highlighting (e.g. adding new keywords), you can open an [issue](https://github.com/Lifailon/lazyjournal/issues) for a new feature.

You can disable output highlighting using the `Ctrl+W` keyboard shortcut. This can be useful in cases where the terminal already includes a built-in highlighting feature (for example, in [WindTerm](https://github.com/kingToolbox/WindTerm)).

## Install

Binaries are available for download on the GitHub [releases](https://github.com/Lifailon/lazyjournal/releases) page.

### Go

You can install it on any operating system (Linux, macOS, Windows, etc.) using the [Go toolchain](https://pkg.go.dev/github.com/Lifailon/lazyjournal):

```bash
go install github.com/Lifailon/lazyjournal@0.8.8
```

### Unix-like

Run the command in your console to quickly install or update to the latest version from the GitHub releases page on Linux, macOS, or BSD-based systems:

```bash
curl -sSL https://raw.githubusercontent.com/Lifailon/lazyjournal/main/scripts/install.sh | bash
```

This command will run a script that downloads the latest binary for your operating system and architecture from the GitHub repository into the current user's home directory (along with other executable files, defaulting to `~/.local/bin/lazyjournal`) and the configuration file (defaulting to `~/.config/lazyjournal/config.yml`), and grants execute permissions to the binary.

### APT (Debian / Ubuntu)

The `lazyjournal` package is now officially available in the [Debian repositories](https://tracker.debian.org/pkg/lazyjournal) (testing and unstable), so to install it, just run:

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

Or download the `deb` package from the GitHub releases page for installation on any Debian-based system, while lazyjournal gradually makes its way into the distribution repositories.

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

If you use package managers like [Conda](https://github.com/conda/conda) or [Mamba](https://github.com/mamba-org/mamba), you can install `lazyjournal` from [Conda-forge](https://anaconda.org/conda-forge/lazyjournal):

```bash
conda install -c conda-forge lazyjournal
mamba install -c conda-forge lazyjournal
```

You can install `lazyjournal` user-globally using [Pixi](https://github.com/prefix-dev/pixi):

```bash
pixi global install lazyjournal
```

### Arch Linux

If you are an Arch Linux user, you can also install `lazyjournal` from the [AUR](https://aur.archlinux.org/packages/lazyjournal):

```bash
paru -S lazyjournal
```

### Temporary shell (Nix)

To run `lazyjournal` in a temporary environment without a permanent installation, install [Nix](https://nixos.org/download) and launch it from [Nixpkgs](https://search.nixos.org/packages?channel=26.05&query=lazyjournal#show=lazyjournal):

```bash
nix-shell -p lazyjournal
```

### Docker (Debian-based)

Download the [docker-compose](/docker/debian/docker-compose.yml) file and run the container using the image from [Docker Hub](https://hub.docker.com/r/lifailon/lazyjournal):

```bash
mkdir lazyjournal && cd lazyjournal
curl -sSL https://raw.githubusercontent.com/Lifailon/lazyjournal/refs/heads/main/docker/debian/docker-compose.yml -o docker-compose.yml

docker-compose run --rm lazyjournal --version
docker-compose run --rm lazyjournal

docker-compose up -d
docker attach lazyjournal
```

The image comes pre-installed with the packages required for the application to run. Read-only access rights are pre-configured in the compose file to support all log sources from the host system.

To access Kubernetes logs, you need to forward the configuration to the container. If you're using a local cluster (e.g. k3s), change the cluster server address in the configuration to the host address on the local network.

### Web mode (ttyd)

The container image comes with [ttyd](https://github.com/tsl0922/ttyd) pre-installed. To access the interface in a web browser, configure the following environment variables:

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

### Windows

Use the following command to quickly install in your PowerShell console:

```PowerShell
irm https://raw.githubusercontent.com/Lifailon/lazyjournal/main/scripts/install.ps1 | iex
```

The following directories are used to search for logs in the file system:

- `Program Files`
- `ProgramData`
- `Windows\Logs`
- Custom path (defaults to the current user home directory, which includes `AppData`, `Documents`, etc.)

To read logs, automatic detection of the following encodings is supported:

- `UTF-8`
- `UTF-16 with BOM`
- `UTF-16 without BOM`
- `Windows-1251` by default

## Usage

You can start the interface from anywhere: `lazyjournal` or use `lazyjournal -h` for help on available flags.

The application is an interface for viewing logs with the ability to filter them for analysis. Therefore, to access the logs themselves, it is necessary that such programs as [docker-cli](https://github.com/docker/cli), [docker-compose](https://github.com/docker/compose), [podman](https://github.com/containers/podman) and [kubectl](https://github.com/kubernetes/kubectl) are already installed on your system. To write executed commands to a log file, use the `-l/--logging` flag when starting the application.

Access to all system logs and containers may require elevated privileges for the current user. For example, if a user does not have read permission to the directory `/var/lib/docker/containers`, they will not be able to access all archived logs from the moment the container is started, but only from the moment the containerization system is started, so the process of reading logs is different. However, reading in streaming mode is faster than parsing json logs from the file system.

### Configuration

Hotkeys, interface settings and application flag values can be overridden using the [config](/config.yml) file (see [#23](https://github.com/Lifailon/lazyjournal/issues/23), [#27](https://github.com/Lifailon/lazyjournal/issues/27) and [#37](https://github.com/Lifailon/lazyjournal/issues/37) issues). The configuration file can be located in the current directory from which the program was launched (this option has the highest priority), next to the executable file, as well as at the path `/etc/lazyjournal/config.yml` or `~/.config/lazyjournal/config.yml`.

Mouse control is supported (but can also be disabled with the `-m` flag or configuration) for selecting window and the log from list, as well as lists and logs scrolling. To copy text, use the `Alt+Shift` key combination while selecting.

### Remote mode (ssh)

Supports access to logs on a remote system using standard `ssh` arguments to configure the connection (passed as a single quoted parameter).

```bash
lazyjournal --ssh "lifailon@192.168.3.101"
# Passing arguments
lazyjournal --ssh "lifailon@192.168.3.101 -p 2121 -o Compression=yes"
# If sudo is supported without entering a password
lazyjournal --ssh "lifailon@192.168.3.101 sudo"
```

You can also pass a list of hosts to the lazyjournal configuration and switch between them in the interface (use the `F2` key to invoke ssh manager):

```yaml
ssh:
  hosts:
    - lifailon@192.168.3.101
    - lifailon@192.168.3.105 -p 2121 -o Compression=yes
    - lifailon@192.168.3.106 -o StrictHostKeyChecking=no -o ConnectTimeout=5
```

Remote access is only possible using an ssh key (since each function call requires a password). However, password-based access is possible by configuring password storage for a long period of time in the `~/.ssh/config` file:

```sshconfig
Host *
  # Keep the connection open for 1 hour
  ControlMaster auto
  ControlPath ~/.ssh/%r@%h:%p
  ControlPersist 1h
  # Avoid errors when checking the key of a host you have not connected to before
  StrictHostKeyChecking no
```

### Command-line mode (cli)

Output highlighting and filtering are supported in command line mode:

```bash
# Add an alias to your shell profile (optional)
echo "alias lj=lazyjournal" >> "$HOME/.bashrc" && source "$HOME/.bashrc"

# Highlight output from standard input
cat /var/log/syslog | lj -c

# Filtering in exact search mode
cat /var/log/syslog | lj -e "error"
# Filtering in fuzzy search mode
cat /var/log/syslog | lj -f "error docker"
# Filtering using regular expressions (regex)
cat /var/log/syslog | lj -r "error|fail|fatal"

# Highlighting and ignore case are supported with any filtering mode
cat /var/log/syslog | lj -r "error|fail|fatal" -c -i
```

## Build

Clone the repository and use Go to build the binary file:

```bash
git clone https://github.com/Lifailon/lazyjournal
cd lazyjournal
go build .
```

> [!NOTE]
> Build and testing is automated using CI Actions. A detailed test coverage report for Linux, macOS and Windows systems is available on the [Wiki](https://github.com/Lifailon/lazyjournal/wiki) page.

## Contributing

Since this is my first Go project, there may be some bad practices, BUT I want to make `lazyjournal` better. Any contribution will be appreciated!

If you would like to add a new feature, please first [open an issue](https://github.com/Lifailon/lazyjournal/issues) to discuss it. If you have found a problem and are able to fix it yourself, please submit a [Pull Request](https://github.com/Lifailon/lazyjournal/pulls).

Thanks to all participants for their contributions:

- [Matteo Giordano](https://github.com/malteo) for upload and update the package in `AUR`.
- [Ueno M.](https://github.com/eunos-1128) for upload and update the package in `Homebrew` and `Conda`.
- [Fierro Viejo](https://github.com/fierroviejo) for upload and update the package in `Debian`.
- [Leah Amelia Chen](https://github.com/pluiedev) maintainer of the package for `NixOS`.

## Mentions

Spreading the word about a project is the best way to contribute to its development, as it can attract users with new ideas as well as other developers. If you have shared the project on social media, you can mention this in an [issue](https://github.com/Lifailon/lazyjournal/issues) or add a link to the post via a [PR](https://github.com/Lifailon/lazyjournal/pulls).

Mentions of the project on social media:

- [Habr](https://habr.com/ru/articles/899750)
- [The Terminal Index](https://cli.masoko.net/tools/lazyjournal)
- [Linux News](https://linuxnews.de/lazyjournal-vereinfacht-den-zugriff-auf-log-dateien)
- [Product Hunt](https://www.producthunt.com/products/lazyjournal)
- [Medium](https://lifailon.medium.com/lazyjournal-a-terminal-user-interface-for-logs-de73ae96d042)
- [Dev.to](https://dev.to/lifailon/lazyjournal-a-terminal-user-interface-for-logs-1n2j)

The project is also included in a list of awesome tools:

- [Awesome Go](https://github.com/avelino/awesome-go?tab=readme-ov-file#logging)
- [Awesome TUIs](https://github.com/rothgar/awesome-tuis?tab=readme-ov-file#development)
- [Awesome Docker](https://github.com/veggiemonk/awesome-docker?tab=readme-ov-file#terminal)

Please take a look at other useful projects on the pages of these repositories.

## Alternatives

- [Lnav](https://github.com/tstack/lnav) - The Logfile Navigator is a log file viewer for the terminal.
- [Toolong](https://github.com/Textualize/toolong) - A terminal application to view, tail, merge, and search log files.
- [Nerdlog](https://github.com/dimonomid/nerdlog) - A remote, multi-host TUI syslog viewer with timeline histogram and no central server.
- [Gonzo](https://github.com/control-theory/gonzo) - A log analysis terminal UI with beautiful charts and AI-powered insights.
- [Dozzle](https://github.com/amir20/dozzle) - A small lightweight application with a Web based interface to monitor Docker logs.

## License

This project is licensed under the **MIT License**. See the [LICENSE](LICENSE) file for details.

Copyright (C) 2024 Lifailon (Alex Kup)
