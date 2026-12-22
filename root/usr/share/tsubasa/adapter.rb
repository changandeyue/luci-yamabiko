# frozen_string_literal: true

require 'yaml'

class Adapter
  class Error < StandardError; end

  GROUP = 'Tsubasa'
  NODE = 'TS · 自建 VPS'
  EXCLUDE = '^TS · 自建 VPS$'
  BUILTINS = %w[DIRECT REJECT REJECT-DROP PASS COMPATIBLE GLOBAL].freeze
  ARITY = { 'groups' => 1, 'inspect_groups' => 1, 'inject' => 4, 'inject_isolated' => 4, 'verify' => 3, 'verify_scope' => 3, 'strip' => 4 }.freeze

  def self.run(command = nil, *args)
    raise Error, 'usage' unless ARITY[command] == args.size

    source = args.shift
    begin
      adapter = new(File.binread(source).force_encoding('UTF-8'))
    rescue SystemCallError, IOError
      raise Error, 'read_failed'
    end
    return adapter.groups if command == 'groups'
    return [adapter.policy, *adapter.groups] if command == 'inspect_groups'

    output = args.shift unless %w[verify verify_scope].include?(command)
    result = adapter.change(command == 'verify_scope' ? 'verify' : command, *args)
    return adapter.automatic.keys if command == 'verify_scope'
    return 'verified' unless output

    begin
      File.open(output, File::WRONLY | File::CREAT | File::EXCL, 0o600) do |file|
        file.binmode.write(result)
      end
    rescue SystemCallError, IOError
      raise Error, 'write_failed'
    end
    return ['isolated', *adapter.automatic.keys] if command == 'inject_isolated' && !adapter.automatic.empty?

    command == 'strip' ? 'stripped' : 'changed'
  rescue Psych::Exception, EncodingError, SystemStackError
    raise Error, 'invalid_yaml'
  end

  def initialize(text)
    raise Error, 'invalid_yaml' unless text.valid_encoding?

    @stream = Psych.parse_stream(text)
    raise Error, 'invalid_yaml' unless @stream.children.size == 1

    @nodes = {}.compare_by_identity
    @anchors = {}
    @config = decode(@stream.children.first.root)
    raise Error, 'invalid_config' unless @config.is_a?(Hash)

    @groups = index(list(@config, 'proxy-groups'))
    @proxies = index(list(@config, 'proxies'))
    raise Error, 'name_conflict' unless (@groups.keys & @proxies.keys).empty?
  end

  def groups
    @groups.keys.select { |name| eligible?(name) }
  end

  def automatic
    @automatic ||= @groups.select { |_, g| g['include-all'] || g['include-all-proxies'] }
  end

  # Limit isolation to static, fully enumerable configs. Provider membership
  # can change after validation and may introduce a colliding proxy name.
  def policy
    return 'ok' if automatic.empty?
    return 'auto_include' unless @config.fetch('proxy-providers', {}) == {} && !@proxies.empty?
    return 'auto_include' if automatic.size > 128

    automatic.each_value do |g|
      return 'auto_include' unless %w[select url-test].include?(g['type']) && list(g, 'use').empty?
      return 'auto_include' if g.key?('exclude-type')
      %w[include-all include-all-proxies].each do |key|
        return 'auto_include' unless [true, false].include?(g.fetch(key, false))
      end
      next unless g.key?('exclude-filter')

      value = g['exclude-filter']
      return 'auto_include' unless value.is_a?(String) && !value.empty? && !/[[:cntrl:]]/.match?(value)
    end
    "isolate:#{automatic.size}"
  end

  def change(command, parent, port)
    name!(parent)
    raise Error, 'invalid_port' unless /\A[0-9]{1,5}\z/.match?(port) && port.to_i.between?(1, 65_535)

    node = { 'name' => NODE, 'type' => 'socks5', 'server' => '127.0.0.1',
             'port' => port.to_i, 'udp' => false }
    child = { 'name' => GROUP, 'type' => 'select', 'proxies' => [NODE] }
    if %w[inject inject_isolated].include?(command)
      raise Error, 'name_conflict' if [NODE, GROUP].any? { |n| @groups.key?(n) || @proxies.key?(n) }
      raise Error, 'parent_unavailable' unless eligible?(parent)
      raise Error, 'auto_include' if command == 'inject' && !automatic.empty?
      isolate(:add)

      validate_references
      unless @config.key?('proxies')
        @nodes.fetch(@config).concat(fragment('proxies' => []).children)
        @config['proxies'] = decode(@nodes.fetch(@config).last)
      end
      @nodes.fetch(@config['proxies']) << fragment(node)
      @nodes.fetch(@config['proxy-groups']) << fragment(child)
      @nodes.fetch(@groups[parent]['proxies']) << fragment(GROUP)
    else
      # Ownership is checked by the caller. Shape alone is never permission to edit.
      members = @groups.dig(parent, 'proxies')
      unless eligible?(parent) && members.size > 1 && members.last == GROUP &&
             @proxies[NODE] == node && @groups[GROUP] == child &&
             @proxies.keys.last == NODE && @groups.keys.last == GROUP &&
             @groups.values.flat_map { |g| list(g, 'proxies') }.count(GROUP) == 1 &&
             @groups.values.flat_map { |g| list(g, 'proxies') }.count(NODE) == 1
        raise Error, 'name_conflict'
      end
      validate_references
      isolate(command == 'verify' ? :verify : :remove)
      return if command == 'verify'

      @nodes.fetch(members).pop
      @nodes.fetch(@config['proxy-groups']).pop
      @nodes.fetch(@config['proxies']).pop
    end
    @stream.yaml
  end

  private

  # Preserve include-all, positive filters and explicit member order. Prepend
  # one exact alternative; never run user regexes through Ruby or rewrite them.
  # Strip is only used on a private preview copy, after ownership checks.
  def isolate(action)
    raise Error, 'auto_include' if policy == 'auto_include'

    automatic.each_value do |group|
      entries = @nodes.fetch(group)
      index = entries.each_slice(2).find_index { |key, _| key.value == 'exclude-filter' }
      original = group['exclude-filter']
      prefixed = original == EXCLUDE || original&.start_with?(EXCLUDE + '|')
      if action == :add
        raise Error, 'name_conflict' if prefixed

        if index
          entries[index * 2 + 1] = fragment(EXCLUDE + '|' + original)
        else
          entries.concat(fragment('exclude-filter' => EXCLUDE).children)
        end
      else
        raise Error, 'auto_include' unless prefixed && original != EXCLUDE + '|'
        next if action == :verify

        if original == EXCLUDE
          entries.slice!(index * 2, 2)
        else
          entries[index * 2 + 1] = fragment(original.delete_prefix(EXCLUDE + '|'))
        end
      end
    end
  end

  # Project only plain data; never instantiate YAML objects or rewrite arbitrary
  # credentials, rule values, etc. via Ruby's YAML 1.1 implicit type coercions.
  def decode(node, depth = 0, dns = false)
    raise Error, 'invalid_yaml' unless node && depth < 128 && [nil, '!'].include?(node.tag)

    # OpenClash reuses lists of resolvers within dns. Preserve their AST nodes
    # without expanding aliases. No shared data may reach an editable group.
    if node.alias?
      raise Error, 'invalid_yaml' unless dns && @anchors[node.anchor] == :dns_list

      return nil
    end
    if node.anchor
      raise Error, 'invalid_yaml' if @anchors.key?(node.anchor)

      @anchors[node.anchor] = :other
    end
    case node
    when Psych::Nodes::Scalar
      return true if node.plain && node.value == 'true'
      return false if node.plain && node.value == 'false'
      return node.value.to_i if node.plain && /\A[0-9]{1,5}\z/.match?(node.value)

      return node.value
    when Psych::Nodes::Mapping
      value = {}
      node.children.each_slice(2) do |key, item|
        unless key.scalar? && !key.tag && !key.anchor && key.value != '<<' && !value.key?(key.value)
          raise Error, 'invalid_yaml'
        end
        value[key.value] = decode(item, depth + 1, dns || (depth.zero? && key.value == 'dns'))
      end
    when Psych::Nodes::Sequence
      value = node.children.map { |item| decode(item, depth + 1, dns) }
      @anchors[node.anchor] = :dns_list if dns && node.anchor && node.children.all?(&:scalar?)
    else
      raise Error, 'invalid_yaml'
    end
    @nodes[value] = node.children
    value
  end

  def fragment(value)
    Psych.parse(YAML.dump(value)).root
  end

  def name!(name)
    unless name.is_a?(String) && name.valid_encoding? && !name.strip.empty? && !/[\p{Cc}\p{Zl}\p{Zp}]/.match?(name)
      raise Error, 'invalid_name'
    end
    name
  end

  def list(object, key)
    items = object.fetch(key, [])
    raise Error, 'invalid_config' unless items.is_a?(Array)

    items
  end

  def index(items)
    items.each_with_object({}) do |item, names|
      raise Error, 'invalid_config' unless item.is_a?(Hash)

      name = name!(item['name'])
      raise Error, 'name_conflict' if names.key?(name)

      names[name] = item
    end
  end

  def eligible?(name)
    group = @groups[name]
    group && !['GLOBAL', GROUP].include?(name) && group['type'] == 'select' &&
      !automatic.key?(name) && !group.key?('filter') && !group.key?('exclude-filter') &&
      !group.key?('exclude-type') && !list(group, 'proxies').empty?
  end

  def validate_references
    providers = @config.fetch('proxy-providers', {})
    raise Error, 'invalid_config' unless providers.is_a?(Hash)

    incoming = @groups.keys.to_h { |n| [n, 0] }
    @groups.each_value do |group|
      list(group, 'use').each do |provider|
        raise Error, 'invalid_reference' unless providers.key?(name!(provider))
      end
      list(group, 'proxies').each do |member|
        name!(member)
        if @groups.key?(member)
          incoming[member] += 1
        elsif !@proxies.key?(member) && !BUILTINS.include?(member)
          raise Error, 'invalid_reference'
        end
      end
    end

    # Iterative topological sort also catches cycles outside the selected group.
    ready = incoming.keys.select { |name| incoming[name].zero? }
    until ready.empty?
      name = ready.pop
      list(@groups[name], 'proxies').each do |member|
        next unless incoming.key?(member)

        incoming[member] -= 1
        ready << member if incoming[member].zero?
      end
    end
    raise Error, 'reference_cycle' unless incoming.values.all?(&:zero?)
  end
end

if $PROGRAM_NAME == __FILE__
  begin
    STDOUT.binmode.puts Adapter.run(*ARGV.map { |arg| arg.dup.force_encoding('UTF-8') })
  rescue Adapter::Error => e
    warn e.message
    exit 1
  rescue StandardError, SystemStackError
    # Never echo parser exceptions: the generated configuration contains secrets.
    warn 'invalid_config'
    exit 1
  end
end
