echo -e "\033[32mInstalling k3s (lightweight Kubernetes cluster) in background...\033[0m"
curl -sfL https://get.k3s.io | INSTALL_K3S_EXEC="--disable=traefik --disable=servicelb" sh - > /tmp/k3s-install.log 2>&1 &
K3S_PID=$!

echo -e "\033[32mInstalling Docker Socket Proxy in the Podman...\033[0m"
podman run -d -p 2375:2375 --name docker-socket-haproxy \
    -v /var/run/docker.sock:/var/run/docker.sock \
    lifailon/docker-socket-proxy:amd64
while true; do
    curl -s http://localhost:2375/_ping > /dev/null
    sleep 2
done &

echo -e "\033[32mInstalling docker compose...\033[0m"
version=$(curl -s https://api.github.com/repos/docker/compose/releases/latest | jq -r .tag_name)
curl -sSL "https://github.com/docker/compose/releases/download/$version/docker-compose-$(uname -s)-$(uname -m)" -o /usr/bin/docker-compose
chmod +x /usr/bin/docker-compose
mkdir -p $HOME/.docker/cli-plugins
cp /usr/bin/docker-compose $HOME/.docker/cli-plugins/docker-compose
docker compose version

echo -e "\033[32mInstalling prometheus and logporter (lightweight alternative to cAdvisor) in the compose stack...\033[0m"
curl -sSL https://raw.githubusercontent.com/Lifailon/lazyjournal/refs/heads/main/playground/prometheus.yml -o prometheus.yml
curl -sSL https://raw.githubusercontent.com/Lifailon/lazyjournal/refs/heads/main/playground/docker-compose.yml -o docker-compose.yml
sudo chmod 644 prometheus.yml
docker compose -p prometheus-stack up -d

echo -e "\033[32mCreate test log file for custom path...\033[0m"
mkdir -p /etc
curl -sSL https://raw.githubusercontent.com/Lifailon/lazyjournal/refs/heads/main/color.log -o /etc/color.log

echo -e "\033[32mInstalling lazyjournal binary from the GitHub repository...\033[0m"
curl -sS https://raw.githubusercontent.com/Lifailon/lazyjournal/main/scripts/install.sh | bash
export PATH="$PATH:$HOME/.local/bin"

echo -e "\033[32mWaiting k3s installation...\033[0m"
wait $K3S_PID || {
    echo -e "\033[31mK3s installation failed\033[0m"
    cat /tmp/k3s-install.log
}

echo -e "\033[32mWaiting for k3s pods to be ready...\033[0m"
until kubectl wait --for=condition=Ready pod --all -A --field-selector=status.phase!=Succeeded --timeout=90s 2>/dev/null; do
    sleep 1
done

lazyjournal -p /etc -t 5000 -u 5