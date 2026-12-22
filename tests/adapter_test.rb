# frozen_string_literal: true

require 'minitest/autorun'
require 'tmpdir'
require 'open3'
require_relative '../root/usr/share/tsubasa/adapter'

class AdapterTest < Minitest::Test
  SCRIPT = File.expand_path('../root/usr/share/tsubasa/adapter.rb', __dir__)
  PARENT = %q{  节点 选择 '" ; $(exit 1) #{raise} .*  }
  PORT = '10808'
  NODE = 'TS · 自建 VPS'

  def setup
    @dir = Dir.mktmpdir
    @source = File.join(@dir, 'original.yaml')
    @output = File.join(@dir, 'candidate.yaml')
    @groups = [
      { 'name' => PARENT, 'type' => 'select', 'proxies' => %w[old speed DIRECT], 'use' => ['sub'] },
      { 'name' => 'speed', 'type' => 'url-test', 'proxies' => ['old'] },
      { 'name' => 'GLOBAL', 'type' => 'select', 'proxies' => ['old'] },
      { 'name' => 'provider only', 'type' => 'select', 'use' => ['sub'] },
      { 'name' => 'other', 'type' => 'select', 'proxies' => ['REJECT'] }
    ]
    @config = {
      'proxy-groups' => @groups, 'proxy-providers' => { 'sub' => { 'type' => 'file' } },
      'proxies' => [{ 'name' => 'old', 'type' => 'socks5', 'password' => 'sensitive-001' }],
      'rules' => ["MATCH,#{PARENT}"], 'dns' => { 'enable' => true }, 'ipv6' => false
    }
    save
  end

  def teardown
    FileUtils.remove_entry(@dir)
  end

  def save(text = YAML.dump(@config))
    File.binwrite(@source, text)
  end

  def cli(*args)
    stdout, stderr, status = Open3.capture3(RbConfig.ruby, SCRIPT, *args, binmode: true)
    [stdout.force_encoding('UTF-8'), stderr.strip, status.success?]
  end

  def inject(parent = PARENT, port = PORT)
    Adapter.run('inject', @source, @output, parent, port)
  end

  def rejected(code, *args)
    original = File.binread(@source)
    err = assert_raises(Adapter::Error) { inject(*args) }
    assert_equal code, err.message
    assert_equal original, File.binread(@source)
    refute File.exist?(@output)
  end

  def test_cli_exact_names_and_full_round_trip
    original = File.binread(@source)
    assert_equal ["#{PARENT}\nother\n", '', true], cli('groups', @source)
    assert_equal ["changed\n", '', true], cli('inject', @source, @output, PARENT, PORT)
    assert_equal original, File.binread(@source)
    assert_equal ["verified\n", '', true], cli('verify', @output, PARENT, PORT)
    assert_equal ["#{PARENT}\nother\n", '', true], cli('groups', @output)
    candidate = YAML.safe_load(File.read(@output))
    assert_equal({ 'name' => NODE, 'type' => 'socks5', 'server' => '127.0.0.1',
                   'port' => 10_808, 'udp' => false }, candidate['proxies'].pop)
    assert_equal({ 'name' => 'Tsubasa', 'type' => 'select', 'proxies' => [NODE] },
                 candidate['proxy-groups'].pop)
    assert_equal 'Tsubasa', candidate['proxy-groups'].first['proxies'].pop
    assert_equal @config, candidate
    stripped = File.join(@dir, 'clean.yaml')
    assert_equal ["stripped\n", '', true], cli('strip', @output, stripped, PARENT, PORT)
    assert_equal @config, YAML.safe_load(File.read(stripped))
    assert_equal original, File.binread(@source)
  end

  def test_replay_and_ownership
    inject
    2.times do |i|
      path = File.join(@dir, "repeat-#{i}")
      assert_equal 'changed', Adapter.run('inject', @source, path, PARENT, PORT)
      assert_equal File.binread(@output), File.binread(path)
    end
    path = File.join(@dir, 'refused')
    assert_equal ['', 'name_conflict', false], cli('inject', @output, path, PARENT, PORT)
    assert_equal ['', 'name_conflict', false], cli('verify', @output, PARENT, '10809')
    candidate = YAML.safe_load(File.read(@output))
    candidate['proxies'].last['udp'] = true
    save(YAML.dump(candidate))
    assert_equal ['', 'name_conflict', false], cli('strip', @source, path, PARENT, PORT)
    refute File.exist?(path)
  end

  def test_parent_port_and_type
    [PARENT.strip, 'missing', 'GLOBAL', 'speed', 'provider only'].each { |n| rejected('parent_unavailable', n) }
    ['0', '-1', '65536', '22; exit', "1234\n"].each { |port| rejected('invalid_port', PARENT, port) }
    ["a\nb", "a\rb", "a\tb", "a\u2028b"].each { |n| rejected('invalid_name', n) }
    @groups.first['name'] = "line\nbreak"
    save
    assert_equal ['', 'invalid_name', false], cli('groups', @source)
  end

  def test_conflicts_references_and_cycles
    [NODE, 'Tsubasa', 'old', 'speed'].each do |name|
      @groups.last['name'] = name
      save
      rejected('name_conflict')
    end
    @groups.last['name'] = 'other'
    @groups.last['proxies'] = ['absent']
    save
    rejected('invalid_reference')
    @groups.last['proxies'] = ['other']
    save
    rejected('reference_cycle')
    @groups.last['proxies'] = ['speed']
    @groups[1]['proxies'] = ['other']
    save
    rejected('reference_cycle')
  end

  def test_implicit_inclusion_and_missing_providers
    %w[include-all include-all-proxies].each do |key|
      @groups[1][key] = true
      save
      assert_equal ['auto_include', PARENT, 'other'], Adapter.run('inspect_groups', @source)
      rejected('auto_include')
      @groups[1].delete(key)
    end
    @config.delete('proxy-providers')
    save
    rejected('invalid_reference')
  end

  def test_isolated_inclusion_preserves_filters_and_member_order
    @config.delete('proxy-providers')
    @groups.first.delete('use')
    @groups.delete_at(3)
    @groups[1]['include-all'] = true
    @groups[1]['filter'] = 'old|test'
    @groups[2]['include-all-proxies'] = true
    @groups[2]['exclude-filter'] = '(?i)some|^other$'
    save
    assert_equal ['isolate:2', PARENT, 'other'], Adapter.run('inspect_groups', @source)
    rejected('auto_include')
    assert_equal ['isolated', 'speed', 'GLOBAL'], Adapter.run('inject_isolated', @source, @output, PARENT, PORT)
    candidate = YAML.safe_load(File.read(@output))
    groups = candidate['proxy-groups']
    assert_equal ['speed', 'GLOBAL'], Adapter.run('verify_scope', @output, PARENT, PORT)
    assert_equal Adapter::EXCLUDE, groups[1]['exclude-filter']
    assert_equal 'old|test', groups[1]['filter']
    assert_equal Adapter::EXCLUDE + '|(?i)some|^other$', groups[2]['exclude-filter']
    assert_equal 'verified', Adapter.run('verify', @output, PARENT, PORT)
    clean = File.join(@dir, 'clean.yaml')
    Adapter.run('strip', @output, clean, PARENT, PORT)
    assert_equal @config, YAML.safe_load(File.read(clean))
    groups[1].delete('exclude-filter')
    save(YAML.dump(candidate))
    assert_equal ['', 'auto_include', false], cli('verify', @source, PARENT, PORT)
  end

  def test_cannot_force_unsupported_isolation_or_claim_an_existing_filter
    @groups[1]['include-all'] = true
    save
    assert_equal ['', 'auto_include', false], cli('inject_isolated', @source, @output, PARENT, PORT)
    @config.delete('proxy-providers')
    @groups.first.delete('use')
    @groups.delete_at(3)
    [true, '', ['pattern'], "line\nbreak"].each do |bad|
      @groups[1]['exclude-filter'] = bad
      save
      assert_equal 'auto_include', Adapter.run('inspect_groups', @source).first
    end
    @groups[1]['exclude-filter'] = Adapter::EXCLUDE
    save
    assert_equal ['', 'name_conflict', false], cli('inject_isolated', @source, @output, PARENT, PORT)
    @groups.first['include-all'] = true
    save
    rejected('parent_unavailable')
    refute File.exist?(@output)
  end

  def test_malformed_input_is_not_echoed
    ["invalid: [sensitive-001", "a: 1\na: 2", "a: &x []\nb: *x", "---\na: 1\n---\nb: 2",
     'a: !ruby/object:Object {}'].each do |text|
      save(text)
      rejected('invalid_yaml')
    end
    save('invalid: [sensitive-001')
    assert_equal ['', 'invalid_yaml', false], cli('groups', @source)
  end

  def test_missing_proxy_list_and_preservation_of_plain_scalar_text
    save(<<~YAML)
      proxy-groups: [{name: choices, type: select, proxies: [DIRECT]}]
      password: 00123
      secret: OFF
    YAML
    inject('choices')
    result = File.read(@output)
    assert_includes result, 'password: 00123'
    assert_includes result, 'secret: OFF'
    assert_equal 'verified', Adapter.run('verify', @output, 'choices', PORT)
  end

  def test_dns_aliases_survive_without_sharing_editable_lists
    save(<<~YAML)
      dns:
        nameserver: &servers [1.1.1.1, 9.9.9.9]
        fallback: *servers
      proxy-groups: [{name: choices, type: select, proxies: [DIRECT]}]
    YAML
    assert_equal ['choices'], Adapter.run('groups', @source)
    inject('choices')
    assert_equal 'verified', Adapter.run('verify', @output, 'choices', PORT)
    dns = YAML.safe_load(File.read(@output), aliases: true).fetch('dns')
    assert_same dns.fetch('nameserver'), dns.fetch('fallback')
    assert_equal %w[1.1.1.1 9.9.9.9], dns.fetch('fallback')
    File.delete(@output)
    ["dns: {a: *missing}", "dns: {a: &x [*x]}", "dns: {a: &x [DIRECT]}\nother: *x",
     "dns: {a: &x [DIRECT], b: &x [REJECT]}", "other: &x [DIRECT]\ndns: {a: *x}",
     "dns: {a: &x [DIRECT]}\nproxy-groups: [{name: choices, type: select, proxies: *x}]"].each do |text|
      save(text)
      rejected('invalid_yaml', 'choices')
    end
  end

  def test_never_overwrites_an_existing_file
    original = File.binread(@source)
    assert_equal ['', 'write_failed', false], cli('inject', @source, @source, PARENT, PORT)
    assert_equal original, File.binread(@source)
  end
end
