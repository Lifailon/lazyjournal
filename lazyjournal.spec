%global debug_package %{nil}

Name:           lazyjournal
Version:        ${VERSION}
Release:        1%{?dist}
Summary:        TUI for searching and viewing logs from journald, auditd, the file system, Docker and Podman containers, Compose stacks, and Kubernetes pods
License:        MIT
URL:            https://github.com/Lifailon/lazyjournal
Source0:        https://github.com/Lifailon/lazyjournal/archive/refs/tags/%{version}.tar.gz#/lazyjournal-%{version}.tar.gz
Source1:        https://github.com/Lifailon/lazyjournal/releases/download/%{version}/lazyjournal-%{version}-vendor.tar.gz

BuildRequires:  golang

%description
%{summary}.

%prep
%setup -q -n lazyjournal-%{version}
tar -xzf %{SOURCE1}

%build
export CGO_ENABLED=0
export GOTOOLCHAIN=local
go build -mod=vendor -trimpath -ldflags="-s -w" -o lazyjournal .

%install
install -Dpm0755 lazyjournal %{buildroot}%{_bindir}/lazyjournal
install -Dpm0644 config.yml %{buildroot}%{_sysconfdir}/lazyjournal/config.yml

%files
%license LICENSE
%doc README.md
%{_bindir}/lazyjournal
%config(noreplace) %{_sysconfdir}/lazyjournal/config.yml

%changelog
* Tue Dec 15 2026 Alex Kup - 0.8.9-1
- Initial package
