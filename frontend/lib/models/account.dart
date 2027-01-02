import 'package:meowstro/models/json.dart';

/// An account on one node. [status] is what that node stores (ready, logged_out, error, token_pending, cli_missing);
/// [readiness] folds it for the UI (ready, needs_sign_in, token_pending, cli_missing); [hint] is the install hint or
/// why it is not ready ('' when ready). Each node writes its own row and the rows sync, so every node lists them all.
class AccountNode {
  final String nodeId, nodeName, status;
  final String _readiness;
  final String hint;
  // ignore: prefer_initializing_formals (a named parameter cannot be private)
  const AccountNode(this.nodeId, this.nodeName, this.status, {String readiness = '', this.hint = ''}) : _readiness = readiness;
  factory AccountNode.fromJson(Json j) =>
      AccountNode(jStr(j['node_id']), jStr(j['node_name']), jStr(j['status']), readiness: jStr(j['readiness']), hint: jStr(j['hint']));

  /// [readiness] as sent, or derived from [status] for an older node that does not send it.
  String get readiness => _readiness.isNotEmpty
      ? _readiness
      : switch (status) {
          'ready' || 'token_pending' || 'cli_missing' => status,
          _ => 'needs_sign_in',
        };
}

class Account {
  final String id, provider, protocol, label, command, credentialKind;

  /// The Claude account's meter node: the one node with a browser login, which reads the usage meter for every node
  /// ('' = none; docs/providers.md "Credential portability").
  final String meterNodeId;
  final List<AccountNode> nodes;
  const Account({
    required this.id,
    required this.provider,
    this.protocol = '',
    required this.label,
    this.command = '',
    this.credentialKind = 'token',
    this.meterNodeId = '',
    this.nodes = const [],
  });
  factory Account.fromJson(Json j) => Account(
        id: jStr(j['id']),
        provider: jStr(j['provider']),
        protocol: jStr(j['protocol']),
        label: jStr(j['label']),
        command: jStr(j['command']),
        credentialKind: jStr(j['credential_kind'], 'token'),
        meterNodeId: jStr(j['meter_node_id']),
        nodes: jList(j['nodes'], AccountNode.fromJson),
      );
}

class LoginMethod {
  final String id, name, description;
  final bool isDefault;
  const LoginMethod({required this.id, this.name = '', this.description = '', this.isDefault = false});
  factory LoginMethod.fromJson(Json j) => LoginMethod(id: jStr(j['id']), name: jStr(j['name'], jStr(j['id'])), description: jStr(j['description']), isDefault: j['default'] == true);
}

class ModelOption {
  /// Empty id = the provider default.
  final String id, name;
  const ModelOption(this.id, this.name);
  factory ModelOption.fromJson(Json j) => ModelOption(jStr(j['id']), jStr(j['name'], jStr(j['id'])));
}

/// Outcome of POST /providers/{id}/install.
class InstallResult {
  final bool ok;
  final String output, error;
  final ProviderInfo provider;
  const InstallResult({required this.ok, this.output = '', this.error = '', required this.provider});
  factory InstallResult.fromJson(Json j) => InstallResult(ok: j['ok'] == true, output: jStr(j['output']), error: jStr(j['error']), provider: ProviderInfo.fromJson(jMap(j['provider'])));
}

class ProviderInfo {
  final String id, name, description, cliPath, installHint, installCommand;
  final bool dev, installed;
  final List<LoginMethod> methods;
  final List<ModelOption> models, efforts, contexts;
  /// kind ('agent' | 'purrvisor') -> {model, effort, context_size}
  final Map<String, Map<String, String>> defaults;
  const ProviderInfo({required this.id, this.name = '', this.description = '', this.dev = false, this.installed = true, this.cliPath = '', this.installHint = '', this.installCommand = '', this.methods = const [], this.models = const [], this.efforts = const [], this.contexts = const [], this.defaults = const {}});
  factory ProviderInfo.fromJson(Json j) => ProviderInfo(
        id: jStr(j['id']),
        name: jStr(j['name'], jStr(j['id'])),
        description: jStr(j['description']),
        dev: j['dev'] == true,
        installed: j['installed'] != false,
        cliPath: jStr(j['cli_path']),
        installHint: jStr(j['install_hint']),
        installCommand: jStr(j['install_command']),
        methods: jList(j['methods'], LoginMethod.fromJson),
        models: jList(j['models'], ModelOption.fromJson),
        efforts: jList(j['efforts'], ModelOption.fromJson),
        contexts: jList(j['contexts'], ModelOption.fromJson),
        defaults: {
          for (final e in jMap(j['defaults']).entries) e.key: {for (final f in jMap(e.value).entries) f.key: jStr(f.value)}
        },
      );

  LoginMethod? get defaultMethod => methods.isEmpty ? null : (methods.where((m) => m.isDefault).firstOrNull ?? methods.first);
  /// Default for [kind] and [field] (model | effort | context_size); empty when unset.
  String defaultFor(String kind, String field) => defaults[kind]?[field] ?? '';
  List<LoginMethod> get otherMethods => methods.where((m) => m != defaultMethod).toList();
}
