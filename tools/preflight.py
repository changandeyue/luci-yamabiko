"""Read-only OpenWrt checks. Pass the script via stdin, not through shell quoting."""
import argparse
import subprocess

CHECKS = r'''
set -eu
. /etc/openwrt_release
echo "$DISTRIB_ID $DISTRIB_RELEASE $DISTRIB_TARGET"
set -- $SSH_CONNECTION
echo '--- SSH return path ---'
ip route get "$1"
echo '--- Packages ---'
opkg print-architecture
opkg list-installed | grep -E '^(rpcd|ubus|uci|procd|luci-base|luci-app-openclash|yamabiko|luci-app-tsubasa) - '
df -h /overlay
if command -v ruby >/dev/null; then
    ruby -ryaml -e 'puts [RUBY_VERSION, Psych::VERSION, Psych.parse_stream("a: b").respond_to?(:yaml)].join(" ")' || echo 'Ruby YAML unavailable'
fi
uci -q get rpcd.@rpcd[0].timeout || echo 'rpcd timeout: default'
if ubus call service list '{"name":"rpcd"}' | grep -q '"command"'; then echo 'procd command field: present'; fi
echo '--- Local service ---'
listeners=$(netstat -lnt)
if echo "$listeners" | grep -q ':10808[[:space:]]'; then echo 'TCP 10808: in use'; else echo 'TCP 10808: no listener'; fi
objects=$(ubus list)
if echo "$objects" | grep -qx tsubasa; then echo 'tsubasa: registered'; else echo 'tsubasa: not registered'; fi
for path in /etc/config/tsubasa /usr/bin/yamabiko /usr/libexec/rpcd/tsubasa /etc/init.d/tsubasa; do
    if [ -e "$path" ]; then echo "present: $path"; else echo "absent: $path"; fi
done
'''

if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('router', help='SSH destination, for example root@router.lan')
    args = parser.parse_args()
    subprocess.run(['ssh', '-T', '-o', 'BatchMode=yes', '-o', 'StrictHostKeyChecking=yes',
                    '-o', 'ClearAllForwardings=yes', '-o', 'ConnectTimeout=6', '--', args.router,
                    'sh', '-s'], input=CHECKS.encode('ascii'), check=True)
