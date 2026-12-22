"""Read-only OpenClash rehearsal over SSH. No deployment, file changes, restarts or controller access."""
import argparse
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]
ADAPTER = ROOT / 'root/usr/share/tsubasa/adapter.rb'

# Only fixed labels and counts leave the device. Never print YAML, group names,
# endpoints, controller credentials or raw parser errors. Do not run Mihomo -t
# here: an active profile could trigger provider downloads or cache writes.
CHECKS = r'''
set -eu
if [ -f /etc/tsubasa/link.json ]; then echo 'link-intent: present (use LuCI to inspect an existing link)'; fi
if [ -x /usr/libexec/tsubasa-hook ] && grep -qFx '[ ! -x /usr/libexec/tsubasa-hook ] || /usr/libexec/tsubasa-hook "$1"' /etc/openclash/custom/openclash_custom_overwrite.sh; then
    echo 'hook: line and executable present (not executed)'
else echo 'hook: not confirmed'; fi
if [ -s /tmp/yaml_openclash_ruby_parse ]; then echo 'pending asynchronous overwrite'; fi
state=$(ubus call service list '{"name":"tsubasa"}')
if echo "$state" | jsonfilter -e '@.tsubasa.instances.main' | grep -q .; then
    echo 'client: registered (stop before first link)'
else echo 'client: not registered'; fi
for chain in openclash_output openclash_mangle_output; do
    if nft -n -a list chain inet fw4 "$chain" >/dev/null 2>&1; then echo "$chain: present"; else echo "$chain: not found"; fi
done
host=$(uci -q get tsubasa.main.host || :)
port=$(uci -q get tsubasa.main.port || :)
uid=$(id -u tsubasa 2>/dev/null || :)
wan=$(ubus call network.interface.wan status | jsonfilter -e '@.l3_device' || :)
case "$host:$port:$uid" in
    *[!0-9.:]*|:*|*::*|*:) echo 'route: missing settings or non-IPv4 endpoint';;
    *) for proto in tcp udp; do
        if [ -n "$wan" ] && ip -4 route get "$host" uid "$uid" ipproto "$proto" dport "$port" 2>/dev/null | awk -v dev="$wan" 'NR==1 && $2=="via" && $4=="dev" && $5==dev {found=1} END{exit !found}'; then
            echo "$proto: route via WAN gateway"
        else echo "$proto: route not confirmed"; fi
    done;;
esac
ruby -EUTF-8 - <<'TSUBASA_RUBY'
'''

REHEARSE = r'''
begin
  source = `uci -q get openclash.config.config_path`.chomp
  name = File.basename(source)
  raise unless source == '/etc/openclash/config/' + name && name.match?(/\.ya?ml\z/)
  path = '/etc/openclash/' + name
  raise unless File.lstat(path).file? && File.size(path).between?(1, 16 * 1024 * 1024)
  port = `uci -q get tsubasa.main.listen`.chomp
  raise unless /\A[0-9]{1,5}\z/.match?(port) && port.to_i.between?(1024, 65535)
  original = File.binread(path).force_encoding('UTF-8')
  adapter = Adapter.new(original)
  puts "groups: #{adapter.groups.size} eligible, #{adapter.automatic.size} automatic; policy: #{adapter.policy}"
  raise Adapter::Error, 'parent_unavailable' unless adapter.groups.include?(parent)
  before = adapter.instance_variable_get(:@config)
  members = adapter.instance_variable_get(:@groups).fetch(parent).fetch('proxies')
  puts "parent: #{members.size} explicit members"
  candidate = adapter.change('inject_isolated', parent, port)
  test = Adapter.new(candidate)
  test.change('verify', parent, port)
  raise unless test.instance_variable_get(:@groups).fetch(parent).fetch('proxies') == members + [Adapter::GROUP]
  # Exercise a subsequent YAML parse/dump like OpenClash's provider pass.
  reloaded = Adapter.new(YAML.dump(YAML.safe_load(candidate, aliases: true)))
  reloaded.change('verify', parent, port)
  raise unless reloaded.automatic.keys.sort == adapter.automatic.keys.sort
  restored = Adapter.new(test.change('strip', parent, port))
  raise unless restored.instance_variable_get(:@config) == before
  raise unless File.binread(path) == original.b
  puts 'in-memory inject, verify, parent order, reverse comparison and unchanged file: PASS'
  puts 'NOT tested: Mihomo load/runtime, nft rule installation, remote connectivity or restart'
rescue Adapter::Error => e
  puts "blocked: #{e.message}"
  exit 2
rescue StandardError, SystemStackError
  puts 'blocked: local settings, generated file or round-trip validation failed'
  exit 2
end
TSUBASA_RUBY
'''


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('router')
    parser.add_argument('--parent', required=True, help='exact name of the intended parent selector')
    args = parser.parse_args()
    adapter, marker, _ = ADAPTER.read_text(encoding='utf8').partition('if $PROGRAM_NAME == __FILE__')
    if not marker or not 0 < len(args.parent.encode()) <= 512:
        parser.error('unsupported adapter or invalid parent length')
    # Never interpolate user input in a shell command or a Ruby source literal.
    parent = "parent = ['%s'].pack('H*').force_encoding('UTF-8')\n" % args.parent.encode().hex()
    script = CHECKS + adapter + parent + REHEARSE
    result = subprocess.run(['ssh', '-T', '-o', 'BatchMode=yes', '-o', 'StrictHostKeyChecking=yes',
                             '-o', 'ClearAllForwardings=yes', '-o', 'ConnectTimeout=6', '--', args.router,
                             'sh', '-s'], input=script.encode('utf8'), timeout=30)
    return result.returncode


if __name__ == '__main__':
    raise SystemExit(main())
