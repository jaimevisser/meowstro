import 'dart:convert';

import 'package:meowstro/models/models.dart';

/// The env var name rule of the vault (docs/api.md "Vault"): upper case, digits and underscores, starting with a letter.
final _envName = RegExp(r'^[A-Z][A-Z0-9_]*$');

/// Longest name the node accepts.
const secretNameMax = 64;

/// Largest value the node accepts (64 KiB).
const secretValueMax = 64 * 1024;

/// Why a name cannot be used, or null when it is fine. Reserved names are the node's call (it answers 400 with the sentence).
String? secretNameError(String name) {
  if (name.isEmpty) {
    return 'Give the variable a name, like STRIPE_API_KEY.';
  }
  if (name.length > secretNameMax) {
    return 'Keep the name to $secretNameMax characters or fewer.';
  }
  if (!_envName.hasMatch(name)) {
    return 'Use capitals, digits and _ only, starting with a letter (like STRIPE_API_KEY).';
  }
  return null;
}

/// Why a value cannot be stored, or null. An empty value is not an error: it means "no value" on create and "keep" on edit.
String? secretValueError(String value) =>
    utf8.encode(value).length > secretValueMax
    ? 'The value is larger than 64 KiB.'
    : null;

/// The masked value shown in a row: never the value itself.
String maskedValue(bool hasValue) => hasValue ? '•••• set' : 'not set';

/// The scope pill text.
String scopeText(String projectId) => projectId.isEmpty ? 'global' : 'project';

/// The note under the vault heading: how cats get secrets; a project's secret overrides a global one of the same name.
const vaultNote =
    'Cats fetch these when a command needs them (`meowstro secret run NAME -- cmd`), so only that command gets the value; every fetch is logged. Ask waits for you to allow it; Auto puts it in every process\'s environment at start. A project secret overrides a global one with the same name. Values are stored on this node and never shown again.';

/// The delivery modes, in the order the picker shows them.
const secretModes = ['on_demand', 'ask', 'auto'];

/// Short label of a mode (pill and picker).
String modeLabel(String mode) => switch (mode) {
  'on_demand' => 'On demand',
  'ask' => 'Ask me',
  'auto' => 'Auto',
  _ => mode,
};

/// One line explaining a mode (picker help).
String modeHelp(String mode) => switch (mode) {
  'on_demand' => 'Cats fetch it with `meowstro secret` when a command needs it; only that command gets it. Logged.',
  'ask' => 'Like on demand, but each fetch waits for you to allow it (a Hairball). No answer in 5 minutes denies it.',
  'auto' => 'Put in every cat process\'s environment at start, as before. Every child process inherits it; changes apply from the next turn.',
  _ => '',
};

/// Body of `POST /secrets`: the value is left out when empty.
Map<String, dynamic> createSecretBody({
  required String name,
  required String description,
  required bool expose,
  required String value,
  String mode = 'on_demand',
  bool kittens = true,
}) => {
  'name': name,
  'description': description.trim(),
  'expose': expose,
  'mode': mode,
  'kittens': kittens,
  if (value.isNotEmpty) 'value': value,
};

/// Body of `PUT /secrets/{id}`: only the fields that are being changed. An empty [value] keeps the stored one.
Map<String, dynamic> updateSecretBody({
  String? description,
  bool? expose,
  String? mode,
  bool? kittens,
  String value = '',
}) => {
  'description': ?description?.trim(),
  'expose': ?expose,
  'mode': ?mode,
  'kittens': ?kittens,
  if (value.isNotEmpty) 'value': value,
};

/// Why a fetch was refused, in words (access log). Codes from docs/api.md "On-demand secrets".
String denialText(String why) => switch (why) {
  'unknown' => 'no such secret for that cat',
  'scope' => 'cat of another project',
  'not_exposed' => 'not exposed',
  'kittens' => 'kittens not allowed',
  'no_value' => 'no value on this node',
  'refused' => 'you denied it',
  'timeout' => 'no answer in time',
  'abandoned' => 'the command went away before you answered',
  'changed' => 'changed while asking',
  _ => why,
};

/// One access-log line without the time: "Keyring · granted (asked) · deploy it".
String accessLine(VaultAccess a) {
  final who = a.agentName.isEmpty ? 'a cat' : a.agentName;
  final what = a.granted
      ? (a.asked ? 'granted after asking' : 'granted')
      : 'denied: ${denialText(a.why)}${a.asked && !const ['refused', 'timeout', 'abandoned'].contains(a.why) ? ' (asked)' : ''}';
  return [who, what, if (a.reason.isNotEmpty) '"${a.reason}"'].join(' · ');
}
