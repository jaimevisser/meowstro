import 'dart:convert';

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

/// The note under the vault heading: cats get the secrets as env vars; a project's secret overrides a global one of the same name.
const vaultNote =
    'Cats get these as environment variables in their turns, tasks and terminals. A project secret overrides a global one with the same name. Values are stored on this node and never shown again.';

/// Body of `POST /secrets`: the value is left out when empty.
Map<String, dynamic> createSecretBody({
  required String name,
  required String description,
  required bool expose,
  required String value,
}) => {
  'name': name,
  'description': description.trim(),
  'expose': expose,
  if (value.isNotEmpty) 'value': value,
};

/// Body of `PUT /secrets/{id}`: only the fields that are being changed. An empty [value] keeps the stored one.
Map<String, dynamic> updateSecretBody({
  String? description,
  bool? expose,
  String value = '',
}) => {
  'description': ?description?.trim(),
  'expose': ?expose,
  if (value.isNotEmpty) 'value': value,
};
