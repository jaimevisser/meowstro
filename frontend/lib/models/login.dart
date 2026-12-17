import 'package:meowstro/models/json.dart';

class LoginAction {
  /// open_url | device_code | paste_code | install
  final String type, url, code, prompt, hint;
  final bool paste;
  const LoginAction({required this.type, this.url = '', this.code = '', this.prompt = '', this.hint = '', this.paste = false});
  factory LoginAction.fromJson(Json j) => LoginAction(
        type: jStr(j['type']),
        url: jStr(j['url']),
        code: jStr(j['code']),
        prompt: jStr(j['prompt']),
        hint: jStr(j['hint']),
        paste: j['paste'] == true || jStr(j['type']) == 'paste_code',
      );
}

class Login {
  final String id, provider, method, label, accountId, state, step, message, error, ws;
  final LoginAction? action;
  const Login({required this.id, this.provider = '', this.method = '', this.label = '', this.accountId = '', this.state = 'starting', this.step = '', this.message = '', this.error = '', this.ws = '', this.action});
  factory Login.fromJson(Json j) => Login(
        id: jStr(j['id']),
        provider: jStr(j['provider']),
        method: jStr(j['method']),
        label: jStr(j['label']),
        accountId: jStr(j['account_id']),
        state: jStr(j['state'], 'starting'),
        step: jStr(j['step']),
        message: jStr(j['message']),
        error: jStr(j['error']),
        ws: jStr(j['ws']),
        action: j['action'] is Map ? LoginAction.fromJson(jMap(j['action'])) : null,
      );
  bool get terminal => state == 'done' || state == 'failed' || state == 'cancelled';
}
