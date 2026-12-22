# Only run via tools/router_test.py inside the private PID/network namespace.
[ "$$" = 1 ] && [ "$PWD" = /tmp ] && [ ! -e /sys ] || exit 1
umask 022
mkdir -p /var/run/ubus /var/lock /var/opkg-lists /usr/lib/rpcd /usr/share/rpcd/acl.d
ip link set lo up
ip addr add 192.0.2.1/32 dev lo
if [ -x ./peer ]; then
    chmod 755 ./probe
    TSUBASA_PASSWORD=dummy-pass ./peer -mode server -listen 192.0.2.1:15300 -tun-addr 10.9.0.1/24 >peer.log 2>&1 &
fi
ubusd &
sleep 1
procd -S &
sleep 1
/etc/init.d/rpcd start
sleep 1

fail() { echo "FAIL: $*" >&2; exit 1; }
call() { ubus -t 20 call tsubasa "$@"; }
field() { jsonfilter -s "$1" -e "@.$2"; }
expect() {
    actual=$(field "$1" "$2") || fail "missing $2"
    [ "$actual" = "$3" ] || fail "$2 expected $3 got $actual"
}
action() { expect "$(call service "{\"action\":\"$1\"}")" ok true; }
check_running() {
    sleep 1
    st=$(call status)
    expect "$st" running true
    expect "$st" pending false
    if [ -x ./peer ]; then
        expect "$st" socks true
        expect "$st" port 10808
    fi
}
opkg install ./yamabiko_1.0.0-rc.2.5-1_x86_64.ipk
if [ -f previous.ipk ]; then opkg install ./previous.ipk; else opkg install ./luci-app-tsubasa_*.ipk; fi
sleep 1
id tsubasa
st=$(call status)
expect "$st" version 1.0.0-rc.2.5
expect "$st" running false
expect "$st" boot false
expect "$st" openclash false
expect "$(call save '{"config":{"host":"192.0.2.1","port":"15300","listen":"10808"},"password":"dummy-pass","revision":"","apply":true}')" saved true
check_running
rev=$(field "$st" revision)
if [ -f previous.ipk ]; then
    opkg install ./luci-app-tsubasa_*.ipk
    check_running
    expect "$st" revision "$rev"
    echo 'Upgrade preserved active node'
fi
expect "$st" credential true
[ "$(uci -q get tsubasa.main.revision)" = "$rev" ] || fail UCI
if echo "$st" | grep -q dummy-pass || grep -q dummy-pass /etc/config/tsubasa; then fail secret; fi
ls -l /etc/tsubasa/"$rev" | grep -q '^-rw------- .*root ' || fail secret-permissions
ls -l /var/run/tsubasa/yamabiko.toml | grep -q '^-r-------- .*tsubasa ' || fail runtime-permissions
if [ -x ./peer ]; then
    ./probe
    # Service crash recovery, not an endpoint reconnect test. Only the PID
    # visible in this test's private /proc can be signalled here.
    pid=$(pidof yamabiko)
    kill -KILL "$pid"
    sleep 1
    st=$(call status)
    expect "$st" registered true
    expect "$st" running false
    sleep 10
    check_running
    [ "$(pidof yamabiko)" != "$pid" ] || fail respawn
    echo 'Crash backoff and respawn passed'
else
    echo 'SKIP: no cached tunnel peer'
fi
# Keep a second listener open while testing port validation. BusyBox nc on
# OpenWrt need not support -l, so use the test helper when available.
if [ -x ./probe ]; then
    ./probe occupy &
    holder=$!
    sleep 1
    kill -0 "$holder" || fail listener
    call save "{\"revision\":\"$rev\",\"config\":{\"host\":\"192.0.2.1\",\"port\":\"15300\",\"listen\":\"10809\"}}" | grep -q '回环端口不可用' || fail port-conflict
    kill "$holder"
    wait "$holder" 2>/dev/null || :
fi
call save "{\"revision\":\"$rev\",\"config\":{\"host\":\"192.0.2.2\",\"port\":\"15300\",\"listen\":\"10808\"}}" | grep -q '须填写凭据' || fail reused-credential
expect "$(call status)" revision "$rev"
echo 'Rejected edits preserved original revision'
action enable
expect "$(call status)" boot true
action disable
expect "$(call status)" boot false
expect "$(call save "{\"revision\":\"$rev\",\"config\":{\"host\":\"192.0.2.1\",\"port\":\"15300\",\"listen\":\"10809\"}}")" saved true
st=$(call status)
expect "$st" pending true
next=$(field "$st" revision)
expect "$(call save "{\"revision\":\"$next\",\"config\":{\"host\":\"192.0.2.1\",\"port\":\"15300\",\"listen\":\"10809\"}}")" unchanged true
preview=$(call rollbackPreview "{\"revision\":\"$next\"}")
expect "$preview" config.listen 10808
if echo "$preview" | grep -Eq "dummy-pass|$rev"; then fail preview-leak; fi
call rollbackPreview "{\"revision\":\"$rev\"}" | grep -q '"error"' || fail stale-preview
expect "$(call status)" revision "$next"
expect "$(call rollback "{\"revision\":\"$next\"}")" saved true
expect "$(call status)" config.listen 10808
action restart
check_running
action stop
sleep 1
expect "$(call status)" registered false
[ ! -f /var/run/tsubasa/yamabiko.toml ] || fail stop-cleanup
action start
check_running
rev2=$(field "$st" revision)
echo 'Autostart toggle, save, rollback, restart, stop and start passed'
if [ -x ./mihomo ]; then
    mkdir -p /etc/openclash/config
    mv ./mihomo /etc/openclash/clash
    touch /etc/init.d/openclash
    cat >/etc/config/openclash <<'EOF'
config openclash 'config'
    option config_path '/etc/openclash/config/fixture.yaml'
    option router_self_proxy '1'
EOF
    cat >/etc/openclash/fixture.yaml <<'EOF'
dns:
  enable: false
  nameserver: &dns [1.1.1.1, 9.9.9.9]
  fallback: *dns
  fallback-filter: {geoip: false}
proxies: []
proxy-groups:
  - {name: 节点选择, type: select, proxies: [DIRECT, REJECT]}
rules: ["MATCH,节点选择"]
EOF
    cp /etc/openclash/fixture.yaml /etc/openclash/config/fixture.yaml
    st=$(call clashInfo)
    expect "$st" installed true
    expect "$st" ready false
    expect "$st" 'groups[0]' 节点选择
    expect "$st" selfProxy 1
    echo "$st" | grep -q '公网 IPv4' || fail reserved-address
    st=$(call clashPreview '{"parent":"节点选择"}')
    if echo "$st" | grep -q '"error"'; then
        echo "$st"
        ruby -EUTF-8 /usr/share/tsubasa/adapter.rb inject /etc/openclash/fixture.yaml /tmp/candidate.yaml 节点选择 10808
        /etc/openclash/clash -t -d /etc/openclash -f /tmp/candidate.yaml
        fail preview
    fi
    expect "$st" ready false
    echo "$st" | grep -q 'socks5://127.0.0.1:10808' || fail preview
    # A static automatic group can be isolated without changing the source.
    sed -i 's/^proxies: \[\]/proxies: [{name: old, type: socks5, server: 127.0.0.1, port: 10809}]/; /^proxy-groups:/a\  - {name: auto, type: select, include-all: true}' /etc/openclash/fixture.yaml
    expect "$(call clashInfo)" isolationCount 1
    st=$(call clashPreview '{"parent":"节点选择"}')
    expect "$st" isolationCount 1
    expect "$st" ready false
    echo "$st" | grep -q exclude-filter || fail isolated-preview
    if grep -q 'exclude-filter' /etc/openclash/fixture.yaml; then fail changed-generated; fi
    cp /etc/openclash/config/fixture.yaml /etc/openclash/fixture.yaml
    sed -i 's/type: select/type: select, include-all: true/' /etc/openclash/fixture.yaml
    call clashInfo | grep -q include-all || fail include-all
    # The only parent now automatically includes all nodes. No static proxies
    # exist in this fixture, so neither isolation nor parent selection is safe.
    call clashPreview '{"parent":"节点选择"}' | grep -q '"error"' || fail unsafe-preview
    if grep -q Tsubasa /etc/openclash/config/fixture.yaml || [ -e /etc/tsubasa/link.json ]; then fail changed-original; fi
    echo 'OpenClash fixture: DNS aliases, real Mihomo preview and safety checks passed'
fi
expect "$(call coreInfo)" ready false
call coreInstall '{"current":"1.0.0-rc.2.5","target":"301.01"}' | grep -q '"error"' || fail running-upgrade
expect "$(call status)" version 1.0.0-rc.2.5
action stop
sleep 1
# Both fixture IPKs are already present. Fetch must reuse them without network.
call coreFetch '{"target":"other"}' | grep -q '"error"' || fail unexpected-core
expect "$(call coreFetch '{"target":"301.01"}')" ok true
expect "$(call coreInfo)" ready false
ci=$(call coreInfo '{"target":"301.01"}')
expect "$ci" ready true
expect "$(call coreInstall '{"current":"1.0.0-rc.2.5","target":"301.01"}')" ok true
expect "$(call status)" version 301.01
expect "$(call status)" compatible true
expect "$(call status)" registered false
action start
check_running
if [ -x ./peer ]; then ./probe; fi
action stop
sleep 1
expect "$(call coreInstall '{"current":"301.01","target":"1.0.0-rc.2.5"}')" ok true
expect "$(call status)" version 1.0.0-rc.2.5
expect "$(call status)" revision "$rev2"
echo 'Core upgrade, SOCKS client and downgrade passed'
expect "$(call profile "{\"revision\":\"$rev2\",\"action\":\"current\",\"name\":\"original\"}")" ok true
lib=$(call library)
if echo "$lib" | grep -q dummy-pass; then fail library-leak; fi
first=$(field "$lib" 'nodes[0].id')
gen=$(field "$lib" generation)
expect "$(call profile "{\"revision\":\"$rev2\",\"generation\":\"$gen\",\"action\":\"add\",\"name\":\"backup\",\"config\":{\"host\":\"192.0.2.2\",\"port\":\"15300\"},\"password\":\"fake-secret\"}")" ok true
lib=$(call library)
if echo "$lib" | grep -Eq 'dummy-pass|fake-secret'; then fail library-leak; fi
second=$(field "$lib" 'nodes[1].id')
call profile "{\"revision\":\"$rev2\",\"generation\":\"$gen\",\"action\":\"select\",\"id\":\"$second\"}" | grep -q '"error"' || fail stale-library
gen=$(field "$lib" generation)
# A stopped client must reject a confirmation for a previous process even
# if the saved configuration and library generation still match.
call profile "{\"revision\":\"$rev2\",\"generation\":\"$gen\",\"action\":\"select\",\"id\":\"$second\",\"apply\":true,\"instance\":\"old-instance\"}" | grep -q '"error"' || fail stale-instance
expect "$(call status)" revision "$rev2"
expect "$(call status)" registered false
expect "$(call library)" generation "$gen"
expect "$(call profile "{\"revision\":\"$rev2\",\"generation\":\"$gen\",\"action\":\"select\",\"id\":\"$second\"}")" saved true
st=$(call status)
expect "$st" config.host 192.0.2.2
expect "$st" config.listen 10808
expect "$st" running false
rev3=$(field "$st" revision)
expect "$(call profile "{\"revision\":\"$rev3\",\"generation\":\"$gen\",\"action\":\"select\",\"id\":\"$first\"}")" saved true
st=$(call status)
expect "$st" config.host 192.0.2.1
rev2=$(field "$st" revision)
action start
check_running
echo 'Profile save, stale rejection and switch passed'
opkg remove luci-app-tsubasa
sleep 1
[ -f /etc/tsubasa/"$rev2" ] && [ -f /etc/config/tsubasa ] || fail lost-config
if pidof yamabiko || ubus list | grep -qx tsubasa; then fail uninstall; fi
opkg install ./luci-app-tsubasa_*.ipk
sleep 1
expect "$(call status)" revision "$rev2"
call purge "{\"revision\":\"$rev\"}" | grep -q '"error"' || fail stale-purge
call purge "{\"revision\":\"$rev2\"}" | grep -q '"error"' || fail stale-library-purge
expect "$(call purge "{\"revision\":\"$rev2\",\"generation\":\"$gen\"}")" ok true
[ ! -e /etc/config/tsubasa ] && [ -z "$(ls -A /etc/tsubasa)" ] || fail purge
opkg remove luci-app-tsubasa
opkg remove yamabiko
[ ! -e /usr/bin/yamabiko ] || fail core-removal
echo 'Reinstall, stale revision guard, purge and uninstall passed'
